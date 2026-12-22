package rss

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const rssBody = `<?xml version="1.0"?>
<rss version="2.0"><channel>
<title>Test RSS</title><link>https://example.com</link>
<item><title>One</title><link>https://example.com/1</link><guid>g1</guid>
  <pubDate>Sun, 08 Nov 2026 18:00:00 +0000</pubDate><description>&lt;p&gt;first&lt;/p&gt;</description></item>
<item><title>No guid</title><link>https://example.com/2</link>
  <pubDate>Mon, 09 Nov 2026 18:00:00 +0000</pubDate><description>second</description></item>
</channel></rss>`

const atomBody = `<?xml version="1.0"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Test Atom</title>
<link href="https://example.org"/>
<entry><title>A1</title><id>urn:a1</id><link href="https://example.org/a1"/>
  <updated>2026-11-07T10:00:00Z</updated><content type="html">body</content></entry>
</feed>`

const page = `<html><head><title>Site</title>
<link rel="stylesheet" href="/s.css">
<link rel="alternate" type="application/atom+xml" href="/atom.xml">
</head><body></body></html>`

// server's handler runs on concurrent fetches, so hits is guarded.
type server struct {
	*httptest.Server
	rss  string
	mu   sync.Mutex
	hits map[string]int
}

func newServer(t *testing.T) *server {
	s := &server{rss: rssBody, hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		switch r.URL.Path {
		case "/rss.xml":
			etag := fmt.Sprintf(`"%x"`, sha1.Sum([]byte(s.rss)))
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			w.Write([]byte(s.rss))
		case "/atom.xml":
			w.Write([]byte(atomBody))
		case "/":
			w.Write([]byte(page))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func setup(t *testing.T) (*Store, *Fetcher) {
	st, err := Open(filepath.Join(t.TempDir(), "rss.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, NewFetcher(st)
}

func feedByID(t *testing.T, st *Store, id int64) Feed {
	fs, err := st.Feeds()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("feed %d missing", id)
	return Feed{}
}

func TestRefreshCycle(t *testing.T) {
	srv := newServer(t)
	st, fe := setup(t)
	ctx := context.Background()
	id, _ := st.AddFeed(srv.URL + "/rss.xml")
	atomID, _ := st.AddFeed(srv.URL + "/atom.xml")
	brokenID, _ := st.AddFeed(srv.URL + "/gone.xml")

	res, err := fe.RefreshAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	added := map[int64]int{}
	for _, r := range res {
		added[r.FeedID] = r.Added
	}
	if added[id] != 2 || added[atomID] != 1 || added[brokenID] != 0 {
		t.Fatalf("added = %v", added)
	}

	f := feedByID(t, st, id)
	if f.Title != "Test RSS" || f.ETag == "" || f.Unread != 2 {
		t.Fatalf("feed = %+v", f)
	}
	if b := feedByID(t, st, brokenID); !strings.Contains(b.Error, "404") {
		t.Fatalf("broken feed error = %q", b.Error)
	}

	items, _ := st.Items(Selection{Feed: id})
	if items[0].Title != "No guid" || items[0].GUID != "https://example.com/2" {
		t.Fatalf("newest item = %+v", items[0])
	}
	if items[1].Content != "<p>first</p>" {
		t.Fatalf("content = %q", items[1].Content)
	}
	st.SetRead(items[1].ID, true)

	// Unchanged: conditional GET answered 304.
	n, err := fe.Refresh(ctx, feedByID(t, st, id))
	if err != nil || n != 0 {
		t.Fatalf("304 refresh: n=%d err=%v", n, err)
	}

	// Edited item text plus one new item: read state survives the edit.
	srv.rss = strings.Replace(rssBody, "&lt;p&gt;first&lt;/p&gt;", "edited", 1)
	srv.rss = strings.Replace(srv.rss, "</channel>", `<item><title>Three</title><guid>g3</guid></item></channel>`, 1)
	n, err = fe.Refresh(ctx, feedByID(t, st, id))
	if err != nil || n != 1 {
		t.Fatalf("changed refresh: n=%d err=%v", n, err)
	}
	items, _ = st.Items(Selection{Feed: id})
	for _, it := range items {
		if it.GUID == "g1" && (!it.Read || it.Content != "edited") {
			t.Fatalf("g1 after edit = %+v", it)
		}
	}
	if f := feedByID(t, st, id); f.Unread != 2 || f.Error != "" {
		t.Fatalf("after edit feed = %+v", f)
	}
	if srv.hits["/rss.xml"] != 3 {
		t.Fatalf("rss hits = %d", srv.hits["/rss.xml"])
	}
}

func TestDiscover(t *testing.T) {
	srv := newServer(t)
	_, fe := setup(t)
	ctx := context.Background()
	for in, want := range map[string]string{
		srv.URL + "/":         srv.URL + "/atom.xml",
		srv.URL + "/rss.xml":  srv.URL + "/rss.xml",
		srv.URL + "/atom.xml": srv.URL + "/atom.xml",
	} {
		got, err := fe.Discover(ctx, in, "")
		if err != nil || got != want {
			t.Errorf("Discover(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := fe.Discover(ctx, srv.URL+"/nothing", ""); err != ErrNoFeed {
		t.Errorf("Discover(404 page) err = %v", err)
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":                                            "plain text",
		"<p>One <b>bold</b>word.</p><p>Two</p>":                 "One boldword.\n\nTwo",
		"<p>a &amp; b<br>c</p><script>x()</script>":             "a & b\nc",
		"<ul><li>x</li><li>y <a href=#>link</a></li></ul>after": "• x\n• y link\n\nafter",
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPace(t *testing.T) {
	at := func(mins ...int) []time.Time {
		base := time.Date(2026, 11, 9, 18, 0, 0, 0, time.UTC)
		var out []time.Time
		for _, m := range mins {
			out = append(out, base.Add(-time.Duration(m)*time.Minute))
		}
		return out
	}
	for _, c := range []struct {
		name string
		pub  []time.Time
		want time.Duration
	}{
		{"news site, posts every 20-40 min", at(0, 25, 50, 70, 110, 130), 12*time.Minute + 30*time.Second},
		{"hourly blog", at(0, 120, 240, 360), time.Hour},
		{"weekly", at(0, 7*24*60, 14*24*60), MaxInterval},
		{"too few items", at(0, 30), DefaultInterval},
		{"undated, all first seen together", at(0, 0, 0, 0), DefaultInterval},
	} {
		want := max(MinInterval, c.want)
		if got := pace(c.pub); got != want {
			t.Errorf("%s: pace = %s, want %s", c.name, got, want)
		}
	}
}

func TestScheduleAfterErrors(t *testing.T) {
	var status int
	var retry string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	st, fe := setup(t)
	id, _ := st.AddFeed(srv.URL)
	ctx := context.Background()
	wait := func() time.Duration {
		f := feedByID(t, st, id)
		return time.Until(f.NextFetch).Round(time.Minute)
	}

	status = http.StatusInternalServerError
	fe.Refresh(ctx, feedByID(t, st, id))
	if w := wait(); w != 30*time.Minute {
		t.Errorf("after 1 failure: next in %s, want 30m", w)
	}
	fe.Refresh(ctx, feedByID(t, st, id))
	if w := wait(); w != time.Hour {
		t.Errorf("after 2 failures: next in %s, want 1h", w)
	}
	status, retry = http.StatusTooManyRequests, "10800"
	fe.Refresh(ctx, feedByID(t, st, id))
	if w := wait(); w != 3*time.Hour {
		t.Errorf("429 with Retry-After 3h: next in %s, want 3h", w)
	}
	if fs := feedByID(t, st, id); fs.Fails != 3 {
		t.Errorf("fails = %d, want 3", fs.Fails)
	}
	if d := Due([]Feed{feedByID(t, st, id)}, time.Now()); len(d) != 0 {
		t.Error("feed is due before its next fetch")
	}
}

func TestFeedHintsSlowDown(t *testing.T) {
	body := strings.Replace(rssBody, "<title>Test RSS</title>",
		"<title>Test RSS</title><ttl>180</ttl><skipDays><day>Sunday</day></skipDays>", 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	st, fe := setup(t)
	id, _ := st.AddFeed(srv.URL)
	if _, err := fe.Refresh(context.Background(), Feed{ID: id, URL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	f := feedByID(t, st, id)
	if f.TTL != 3*time.Hour || len(f.SkipDays) != 1 || f.SkipDays[0] != time.Sunday {
		t.Fatalf("stored hints: ttl %s, skip days %v", f.TTL, f.SkipDays)
	}
	wait := time.Until(f.NextFetch)
	if wait < 3*time.Hour-time.Minute {
		t.Errorf("next fetch in %s, want at least the 3h ttl", wait)
	}
	if f.NextFetch.UTC().Weekday() == time.Sunday {
		t.Errorf("next fetch %s falls on a skipped Sunday", f.NextFetch.UTC())
	}
}

func TestSkip(t *testing.T) {
	sat2330 := time.Date(2026, 11, 14, 23, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		hours []int
		days  []time.Weekday
		want  time.Time
	}{
		{"nothing skipped", nil, nil, sat2330},
		{"skip 23 GMT", []int{23}, nil, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)},
		{"skip 23 and all Sunday", []int{23}, []time.Weekday{time.Sunday}, time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)},
	} {
		if got := skip(sat2330, c.hours, c.days); !got.Equal(c.want) {
			t.Errorf("%s: %s, want %s", c.name, got.UTC(), c.want)
		}
	}
}

func TestAuth(t *testing.T) {
	const token = "token s3cret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(rssBody))
	}))
	defer srv.Close()
	st, fe := setup(t)
	ctx := context.Background()

	if _, err := fe.Discover(ctx, srv.URL, ""); !NeedsAuth(err) {
		t.Fatalf("Discover without auth: %v, want NeedsAuth", err)
	}
	u, err := fe.Discover(ctx, srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := st.AddFeed(u)
	st.SetAuth(id, token)
	if n, err := fe.Refresh(ctx, feedByID(t, st, id)); err != nil || n != 2 {
		t.Fatalf("refresh with auth: %d, %v", n, err)
	}
	if _, err := fe.Page(ctx, srv.URL, ""); err == nil {
		t.Error("page without auth should fail")
	}
}

func TestGroups(t *testing.T) {
	st, _ := setup(t)
	a, _ := st.AddFeed("https://a.example/feed")
	b, _ := st.AddFeed("https://b.example/feed")
	st.SetGroup(a, "Work")
	st.SetGroup(b, "Work")
	st.SetCollapsed("Work", true)
	if err := st.RenameGroup("Work", "Job"); err != nil {
		t.Fatal(err)
	}
	for _, f := range mustFeeds(t, st) {
		if f.Group != "Job" {
			t.Errorf("%s in group %q, want Job", f.URL, f.Group)
		}
	}
	if c, _ := st.Collapsed(); !c["Job"] || c["Work"] {
		t.Errorf("collapsed after rename: %v", c)
	}
	st.SetCollapsed("Job", false)
	if c, _ := st.Collapsed(); len(c) != 0 {
		t.Errorf("collapsed after unfolding: %v", c)
	}
}

func TestOPMLRoundTrip(t *testing.T) {
	in := `<?xml version="1.0"?>
<opml version="1.0"><head><title>export</title></head><body>
  <outline text="Loose" type="rss" xmlUrl="https://loose.example/rss"/>
  <outline text="News">
    <outline text="BBC" title="BBC News" type="rss" xmlUrl="https://bbc.example/rss"/>
    <outline title="Guardian" type="rss" xmlUrl="https://guardian.example/rss"/>
  </outline>
</body></opml>`
	subs, err := ReadOPML(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []Subscription{
		{"https://loose.example/rss", "Loose", ""},
		{"https://bbc.example/rss", "BBC", "News"},
		{"https://guardian.example/rss", "Guardian", "News"},
	}
	if fmt.Sprint(subs) != fmt.Sprint(want) {
		t.Fatalf("read %v\nwant %v", subs, want)
	}

	st, _ := setup(t)
	for _, s := range subs {
		id, _ := st.AddFeed(s.URL)
		st.SetName(id, s.Name)
		st.SetGroup(id, s.Group)
		st.SetAuth(id, "token never-exported")
	}
	var out strings.Builder
	if err := WriteOPML(&out, mustFeeds(t, st)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "never-exported") {
		t.Error("auth header leaked into OPML")
	}
	back, err := ReadOPML(strings.NewReader(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(back) != fmt.Sprint(want) {
		t.Errorf("round trip %v\nwant %v\n%s", back, want, out.String())
	}
}

func mustFeeds(t *testing.T, st *Store) []Feed {
	fs, err := st.Feeds()
	if err != nil {
		t.Fatal(err)
	}
	return fs
}
