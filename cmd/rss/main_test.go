package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/rss"
)

const feed = `<?xml version="1.0"?>
<rss version="2.0"><channel><title>Local news</title><link>https://example.com</link>
<item><title>Second post with a title long enough to need truncating in the list</title><guid>2</guid>
  <link>https://example.com/2</link><pubDate>Mon, 09 Nov 2026 18:00:00 +0000</pubDate>
  <description>&lt;p&gt;Hello &lt;b&gt;there&lt;/b&gt;.&lt;/p&gt;&lt;ul&gt;&lt;li&gt;one&lt;/li&gt;&lt;li&gt;two&lt;/li&gt;&lt;/ul&gt;</description></item>
<item><title>First post</title><guid>1</guid><link>https://example.com/1</link>
  <pubDate>Sun, 08 Nov 2026 18:00:00 +0000</pubDate><description>Older.</description></item>
</channel></rss>`

const page = `<html><head><title>First post</title></head><body>
<nav><a href="/">Home</a> <a href="/about">About</a></nav>
<article><h1>First post</h1>
<p>The full article text lives on the page, not in the feed. It runs on for a while so that the
extractor is confident this is the main content of the document and not a sidebar.</p>
<p>A second paragraph adds more of the same, long enough to clear readability's length threshold for
a candidate block, which wants a few hundred characters before it trusts a node.</p>
</article><footer>Copyright</footer></body></html>`

// run feeds msg through m and drains the resulting commands. Commands that do
// not return quickly (timers: the refresh tick, note expiry) are dropped.
func run(m tea.Model, msg tea.Msg) tea.Model {
	queue := []tea.Msg{msg}
	for len(queue) > 0 {
		var cmd tea.Cmd
		m, cmd = m.Update(queue[0])
		queue = append(queue[1:], drain(cmd)...)
	}
	return m
}

func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, drain(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(500 * time.Millisecond):
		return nil
	}
}

func TestApp(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(page))
		case "/2":
			http.NotFound(w, r)
		default:
			w.Write([]byte(strings.ReplaceAll(feed, "https://example.com", srv.URL)))
		}
	}))
	defer srv.Close()
	st, err := rss.Open(filepath.Join(t.TempDir(), "rss.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.AddFeed(srv.URL + "/a")
	st.AddFeed(srv.URL + "/b")

	app := tui.New(tree(&backend{st, rss.NewFetcher(st)}))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 130, Height: 14})
	screen := func(step string, keys ...rune) string {
		for _, k := range keys {
			m = run(m, tea.KeyPressMsg{Code: k})
		}
		out := ansi.Strip(m.View().Content)
		if w, h := lipgloss.Width(out), lipgloss.Height(out); w != 130 || h != 14 {
			t.Errorf("%s: size %dx%d", step, w, h)
		}
		t.Logf("%s:\n%s", step, out)
		return out
	}
	expect := func(out, step string, want bool, sub string) {
		if strings.Contains(out, sub) != want {
			t.Errorf("%s: contains %q = %v, want %v", step, sub, !want, want)
		}
	}

	out := screen("feeds only", tea.KeyDown, tea.KeyUp)
	expect(out, "feeds only", true, "All                      4")

	out = screen("browse items", tea.KeyEnter, tea.KeyDown, tea.KeyDown)
	expect(out, "browse items", true, "Older.")
	expect(out, "browse items", true, "enter to read")
	expect(out, "browse items", true, "All                      1")

	out = screen("enter in items", tea.KeyEnter)
	expect(out, "enter in items", true, "Older.")
	expect(out, "enter in items", false, "The full article text")
	expect(out, "enter in items", true, "All                      1")

	out = screen("tab around", tea.KeyTab, tea.KeyTab, tea.KeyTab)
	expect(out, "tab around", false, "The full article text")

	out = screen("enter in article", tea.KeyEnter)
	expect(out, "enter in article", true, "The full article text")
	expect(out, "enter in article", false, "About")
	expect(out, "enter in article", false, "Older.")

	out = screen("back to a loaded item", tea.KeyEscape, tea.KeyUp, tea.KeyDown)
	expect(out, "back to a loaded item", true, "The full article text")
	expect(out, "back to a loaded item", false, "enter to read")

	items, _ := st.Items(rss.Selection{})
	for _, it := range items {
		if it.Title == "First post" && it.Read && !strings.Contains(it.Page, "lives on the page") {
			t.Errorf("page not stored: %q", it.Page)
		}
	}

	out = screen("failed page", tea.KeyHome, tea.KeyEnter, tea.KeyEnter)
	expect(out, "failed page", true, "404")
	expect(out, "failed page", true, "Hello there.")
	expect(out, "failed page", true, "╭─ Feeds ─")
	expect(out, "failed page", true, "╭─ All ─")
	expect(out, "failed page", true, "┏━ Summary ━")

	// Typed q and r land in the prompt instead of quitting or refreshing.
	m = run(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	for _, r := range "qr" {
		m = run(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	out = screen("typing in prompt")
	expect(out, "typing in prompt", true, "Add feed: qr")
	m = run(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = run(m, tea.PasteMsg{Content: srv.URL + "/c"})
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	out = screen("feed added")
	expect(out, "feed added", true, "Name: Local news")

	m = run(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "Mine" {
		m = run(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	out = screen("feed named")
	expect(out, "feed named", true, "┃   Mine ")
	expect(out, "feed named", true, "Added Mine")
	if fs, _ := st.Feeds(); len(fs) != 3 {
		t.Errorf("feeds after adding: %d, want 3", len(fs))
	}

	// The items pane shows All, so Shift+A clears every feed.
	m = run(m, tea.KeyPressMsg{Code: 'a', ShiftedCode: 'A', Mod: tea.ModShift, Text: "A"})
	out = screen("all read")
	expect(out, "all read", true, "Marked ")
	expect(out, "all read", false, "• Second post")
	expect(out, "all read", false, "• First post")
	for _, f := range mustFeeds(t, st) {
		if f.Unread != 0 {
			t.Errorf("%s still has %d unread", f.URL, f.Unread)
		}
	}

	// Colour and group the last feed (Mine) from the feeds pane.
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	m = run(m, tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = run(m, tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = run(m, tea.KeyPressMsg{Code: 'e', Text: "e"})
	out = screen("edit name")
	expect(out, "edit name", true, "Name: Mine")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	out = screen("edit group")
	expect(out, "edit group", true, "Group: ")
	for _, r := range "Work" {
		m = run(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, r := range "abc" {
		m = run(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	out = screen("auth")
	expect(out, "auth", true, "Authorization header: •••")
	expect(out, "auth", false, "abc")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	out = screen("grouped")
	expect(out, "grouped", true, "┃ ▾ Work ")
	expect(out, "grouped", true, "┃   ● Mine ")
	for _, f := range mustFeeds(t, st) {
		if f.Name == "Mine" && (f.Color != 2 || f.Group != "Work") {
			t.Errorf("Mine: colour %d, group %q; want 2, Work", f.Color, f.Group)
		}
	}
	if raw := m.View().Content; !strings.Contains(raw, "\x1b[32m●") {
		t.Error("Mine's dot is not drawn in palette green")
	}
	for _, f := range mustFeeds(t, st) {
		if f.Name == "Mine" && f.Auth != "abc" {
			t.Errorf("Mine auth %q, want abc", f.Auth)
		}
	}

	out = screen("folded", tea.KeyUp, tea.KeySpace)
	expect(out, "folded", true, "▸ Work")
	expect(out, "folded", false, "● Mine")

	m = run(m, tea.KeyPressMsg{Code: 'e', Text: "e"})
	m = run(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = run(m, tea.PasteMsg{Content: "Job"})
	out = screen("group renamed", tea.KeyEnter)
	expect(out, "group renamed", true, "▸ Job")
	expect(out, "group renamed", true, "Renamed group Work to Job")

	// The menu: export, then import back what a removal took away.
	path := filepath.Join(t.TempDir(), "subs.opml")
	m = run(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	out = screen("menu")
	expect(out, "menu", true, "┏━ Commands ━")
	expect(out, "menu", true, "Export OPML…")
	m = run(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	out = screen("menu search")
	expect(out, "menu search", true, "Quit")
	expect(out, "menu search", false, "Export OPML…")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = run(m, tea.PasteMsg{Content: "opml"})
	out = screen("menu swallows q", tea.KeyDown, tea.KeyEnter)
	expect(out, "menu swallows q", true, "Export OPML to: rss.opml")
	m = run(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = run(m, tea.PasteMsg{Content: path})
	out = screen("exported", tea.KeyEnter)
	expect(out, "exported", true, "Exported 3 feeds")
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), `text="Job"`) || strings.Contains(string(b), "abc") {
		t.Errorf("export file (%v):\n%s", err, b)
	}

	out = screen("remove asked", tea.KeyHome, tea.KeyDown, 'd')
	expect(out, "remove asked", true, "Remove Local news and its items?")
	out = screen("kept", 'n')
	expect(out, "kept", true, "Kept Local news")
	m = run(m, tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = run(m, tea.KeyPressMsg{Code: 'y', Text: "y"})
	if n := len(mustFeeds(t, st)); n != 2 {
		t.Errorf("%d feeds after removing one, want 2", n)
	}

	m = run(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	m = run(m, tea.PasteMsg{Content: "imp"})
	m = run(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = run(m, tea.PasteMsg{Content: path})
	out = screen("imported", tea.KeyEnter)
	expect(out, "imported", true, "Imported 3 feeds")
	if n := len(mustFeeds(t, st)); n != 3 {
		t.Errorf("%d feeds after import, want 3", n)
	}
}

func TestNarrow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(feed)) }))
	defer srv.Close()
	st, err := rss.Open(filepath.Join(t.TempDir(), "rss.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.AddFeed(srv.URL + "/a")
	app := tui.New(tree(&backend{st, rss.NewFetcher(st)}))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	panes := func(width int, keys ...rune) string {
		m = run(m, tea.WindowSizeMsg{Width: width, Height: 10})
		for _, k := range keys {
			m = run(m, tea.KeyPressMsg{Code: k})
		}
		out := ansi.Strip(m.View().Content)
		if w := lipgloss.Width(out); w != width {
			t.Errorf("width %d, want %d", w, width)
		}
		top, _, _ := strings.Cut(out, "\n")
		var names []string
		for _, n := range []string{"Feeds", "All", "Summary"} {
			if strings.Contains(top, "─ "+n+" ─") || strings.Contains(top, "━ "+n+" ━") {
				names = append(names, n)
			}
		}
		t.Logf("%d cols: %v\n%s", width, names, out)
		return strings.Join(names, " ")
	}
	for _, c := range []struct {
		width int
		keys  []rune
		want  string
	}{
		{130, nil, "Feeds All Summary"},
		{100, nil, "Feeds All"},
		{100, []rune{tea.KeyTab}, "All Summary"},
		{60, nil, "All"},
		{60, []rune{tea.KeyTab}, "Summary"},
		{60, []rune{tea.KeyTab}, "Feeds"},
		{60, []rune{tea.KeyEnter}, "All"},
		{60, []rune{tea.KeyEscape}, "Feeds"},
	} {
		if got := panes(c.width, c.keys...); got != c.want {
			t.Errorf("%d cols after %v: panes %q, want %q", c.width, c.keys, got, c.want)
		}
	}
}

func mustFeeds(t *testing.T, st *rss.Store) []rss.Feed {
	fs, err := st.Feeds()
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

// Reopening the app must not hit feeds fetched within the interval; r must.
func TestReopenSkipsFreshFeeds(t *testing.T) {
	// Feeds are fetched concurrently, so the count must be atomic.
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Write([]byte(feed))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "rss.db")
	open := func() (tea.Model, *rss.Store) {
		st, err := rss.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		app := tui.New(tree(&backend{st, rss.NewFetcher(st)}))
		var m tea.Model = app
		for _, msg := range drain(app.Init()) {
			m = run(m, msg)
		}
		return run(m, tea.WindowSizeMsg{Width: 130, Height: 8}), st
	}
	st, _ := rss.Open(path)
	st.AddFeed(srv.URL + "/a")
	st.AddFeed(srv.URL + "/b")
	st.Close()

	m, st := open()
	if n := hits.Load(); n != 2 {
		t.Fatalf("first open: %d fetches, want 2", n)
	}
	st.Close()

	m, st = open()
	defer st.Close()
	if n := hits.Load(); n != 2 {
		t.Errorf("reopen: %d fetches, want still 2", n)
	}
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "Up to date") {
		t.Errorf("reopen status:\n%s", out)
	}
	m = run(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	if n := hits.Load(); n != 4 {
		t.Errorf("after r: %d fetches, want 4", n)
	}
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "Updated") {
		t.Errorf("after r status:\n%s", out)
	}
}

// The status line shows progress while a refresh runs.
func TestRefreshProgress(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-release
		}
		w.Write([]byte(feed))
	}))
	defer srv.Close()
	defer close(release)
	st, _ := rss.Open(filepath.Join(t.TempDir(), "rss.db"))
	defer st.Close()
	st.AddFeed(srv.URL + "/fast")
	st.AddFeed(srv.URL + "/slow")

	app := tui.New(tree(&backend{st, rss.NewFetcher(st)}))
	var m tea.Model = app
	m = run(m, tea.WindowSizeMsg{Width: 130, Height: 8})
	// Step by hand: the slow feed never finishes, so draining would stall.
	start := app.Init()
	var msgs []tea.Msg
	for _, msg := range drain(start) {
		msgs = append(msgs, msg)
	}
	for len(msgs) > 0 {
		var cmd tea.Cmd
		m, cmd = m.Update(msgs[0])
		msgs = append(msgs[1:], drain(cmd)...)
		if out := ansi.Strip(m.View().Content); strings.Contains(out, "Refreshing 1/2") {
			return
		}
	}
	t.Errorf("never showed progress:\n%s", ansi.Strip(m.View().Content))
}

// A feed whose last fetch failed explains itself above its items.
func TestFeedError(t *testing.T) {
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		w.Write([]byte(feed))
	}))
	defer srv.Close()
	st, _ := rss.Open(filepath.Join(t.TempDir(), "rss.db"))
	defer st.Close()
	id, _ := st.AddFeed(srv.URL + "/news")
	fe := rss.NewFetcher(st)
	ctx := context.Background()
	fe.Refresh(ctx, rss.Feed{ID: id, URL: srv.URL + "/news"})
	fail = true
	for range 2 {
		fs, _ := st.Feeds()
		fe.Refresh(ctx, fs[0])
	}

	app := tui.New(tree(&backend{st, fe}))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 130, Height: 10})
	m = run(m, tea.KeyPressMsg{Code: tea.KeyDown})
	out := ansi.Strip(m.View().Content)
	t.Log("\n" + out)
	if !strings.Contains(out, "╭─ Error ─") || !strings.Contains(out, "HTTP 403 Forbidden") ||
		!strings.Contains(out, "Failed 2× in a row") || !strings.Contains(out, "First post") {
		t.Errorf("no error banner above the items:\n%s", out)
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 11, 9, 18, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{20 * time.Second, "now"}, {5 * time.Minute, "5m"}, {59 * time.Minute, "59m"},
		{2 * time.Hour, "2h"}, {23 * time.Hour, "23h"}, {3 * 24 * time.Hour, "3d"}, {400 * 24 * time.Hour, "99d"},
	} {
		if got := ago(now.Add(-c.d), now); got != c.want {
			t.Errorf("ago(%s) = %q, want %q", c.d, got, c.want)
		}
	}
	if got := ago(time.Time{}, now); got != "–" {
		t.Errorf("never fetched = %q", got)
	}
}
