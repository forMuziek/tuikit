package rss

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"
)

const (
	userAgent = "tui-rss/0.1"
	maxBody   = 10 << 20
)

// setHeaders identifies us and, for private feeds, sends auth. Go's client
// drops Authorization on redirects to another host, so it does not leak.
func setHeaders(req *http.Request, auth string) {
	req.Header.Set("User-Agent", userAgent)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
}

type Fetcher struct {
	Store  *Store
	Client *http.Client
	// Workers bounds concurrent fetches; several feeds often share one host.
	Workers int
}

func NewFetcher(s *Store) *Fetcher {
	return &Fetcher{Store: s, Client: &http.Client{Timeout: 20 * time.Second}, Workers: 6}
}

type Result struct {
	FeedID int64
	Added  int
	Err    error
}

// Due picks the feeds whose next fetch has come.
func Due(feeds []Feed, now time.Time) []Feed {
	var due []Feed
	for _, fd := range feeds {
		if !fd.NextFetch.After(now) {
			due = append(due, fd)
		}
	}
	return due
}

// RefreshAll fetches every feed; see RefreshFeeds.
func (f *Fetcher) RefreshAll(ctx context.Context) ([]Result, error) {
	feeds, err := f.Store.Feeds()
	if err != nil {
		return nil, err
	}
	return f.RefreshFeeds(ctx, feeds, nil), nil
}

// RefreshFeeds fetches feeds concurrently and returns one Result per feed, in
// no order. each, if set, is called as every feed finishes, from the fetching
// goroutines.
func (f *Fetcher) RefreshFeeds(ctx context.Context, feeds []Feed, each func(Result)) []Result {
	out := make([]Result, len(feeds))
	sem := make(chan struct{}, max(1, f.Workers))
	var wg sync.WaitGroup
	for i, fd := range feeds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			added, err := f.Refresh(ctx, fd)
			out[i] = Result{fd.ID, added, err}
			if each != nil {
				each(out[i])
			}
		}()
	}
	wg.Wait()
	return out
}

// Refresh fetches one feed and stores the outcome, the error included, so the
// UI can show a broken feed without having seen the failure itself.
func (f *Fetcher) Refresh(ctx context.Context, fd Feed) (int, error) {
	items, err := f.fetch(ctx, &fd)
	now := time.Now()
	fd.Fetched = now
	fd.Error = ""
	if err != nil {
		fd.Error = err.Error()
	}
	added, serr := f.Store.saveFetch(fd, items)
	if serr == nil {
		serr = f.schedule(fd, now, err)
	}
	if err != nil {
		return 0, err
	}
	return added, serr
}

func (f *Fetcher) fetch(ctx context.Context, fd *Feed) ([]Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fd.URL, nil)
	if err != nil {
		return nil, err
	}
	setHeaders(req, fd.Auth)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.5")
	if fd.ETag != "" {
		req.Header.Set("If-None-Match", fd.ETag)
	}
	if fd.LastModified != "" {
		req.Header.Set("If-Modified-Since", fd.LastModified)
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, &HTTPError{Status: resp.Status, Code: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	parsed, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if parsed.FeedType == "rss" {
		fd.TTL, fd.SkipHours, fd.SkipDays = rssHints(body)
	}
	fd.ETag = resp.Header.Get("ETag")
	fd.LastModified = resp.Header.Get("Last-Modified")
	if parsed.Title != "" {
		fd.Title = parsed.Title
	}
	fd.Site = parsed.Link
	items := make([]Item, 0, len(parsed.Items))
	for _, p := range parsed.Items {
		items = append(items, convert(p))
	}
	return items, nil
}

func convert(p *gofeed.Item) Item {
	it := Item{Title: p.Title, Link: p.Link, Content: p.Content, GUID: p.GUID}
	if it.Content == "" {
		it.Content = p.Description
	}
	switch {
	case p.PublishedParsed != nil:
		it.Published = *p.PublishedParsed
	case p.UpdatedParsed != nil:
		it.Published = *p.UpdatedParsed
	default:
		it.Published = time.Now()
	}
	if it.GUID == "" {
		it.GUID = it.Link
	}
	if it.GUID == "" {
		sum := sha1.Sum([]byte(it.Title + "\x00" + it.Content))
		it.GUID = "sha1:" + hex.EncodeToString(sum[:])
	}
	return it
}
