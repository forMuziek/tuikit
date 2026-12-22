package rss

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"codeberg.org/readeck/go-readability/v2"
)

var ErrNoArticle = errors.New("no article found on the page")

// Page downloads link and returns the main article as HTML, the way a reader
// view would: navigation, ads and comments stripped. auth is sent as for the
// feed; pass it only for links on the feed's own host.
func (f *Fetcher) Page(ctx context.Context, link, auth string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	setHeaders(req, auth)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %s", resp.Status)
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "" && !strings.Contains(mt, "html") {
		return "", fmt.Errorf("not a web page (%s)", mt)
	}
	art, err := readability.FromReader(io.LimitReader(resp.Body, maxBody), resp.Request.URL)
	if err != nil {
		return "", err
	}
	if art.Node == nil {
		return "", ErrNoArticle
	}
	var b strings.Builder
	if err := art.RenderHTML(&b); err != nil {
		return "", err
	}
	return b.String(), nil
}
