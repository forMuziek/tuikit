package rss

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"
)

var ErrNoFeed = errors.New("no feed found at that address")

// Discover turns what a user pastes, a feed or a site, into a feed URL: the
// address itself if it parses as a feed, else the first
// <link rel="alternate"> feed the page declares. auth, if set, is sent as the
// Authorization header; a 401 or 403 comes back as an *HTTPError (NeedsAuth).
func (f *Fetcher) Discover(ctx context.Context, raw, auth string) (string, error) {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	setHeaders(req, auth)
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", &HTTPError{Status: resp.Status, Code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return "", err
	}
	final := resp.Request.URL
	if _, err := gofeed.NewParser().Parse(bytes.NewReader(body)); err == nil {
		return final.String(), nil
	}
	href := alternate(body)
	if href == "" {
		return "", ErrNoFeed
	}
	u, err := final.Parse(href)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func alternate(page []byte) string {
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.Data == "body" {
				return ""
			}
			if t.Data != "link" {
				continue
			}
			var rel, typ, href string
			for _, a := range t.Attr {
				switch a.Key {
				case "rel":
					rel = strings.ToLower(a.Val)
				case "type":
					typ = strings.ToLower(a.Val)
				case "href":
					href = a.Val
				}
			}
			if strings.Contains(rel, "alternate") && href != "" &&
				(strings.Contains(typ, "rss") || strings.Contains(typ, "atom")) {
				return href
			}
		}
	}
}
