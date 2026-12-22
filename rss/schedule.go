package rss

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	gorss "github.com/mmcdole/gofeed/rss"
)

// Feeds are paced by how often they publish, not by their cache headers: real
// feeds behind CDNs send max-age=60 or max-age=604800 with no relation to
// their posting rate.
const (
	MinInterval     = 15 * time.Minute
	MaxInterval     = 24 * time.Hour
	DefaultInterval = time.Hour
	maxRetryAfter   = 7 * 24 * time.Hour
)

type HTTPError struct {
	Status     string
	Code       int
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string { return "HTTP " + e.Status }

// NeedsAuth reports whether err is the server refusing us without credentials.
func NeedsAuth(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && (he.Code == http.StatusUnauthorized || he.Code == http.StatusForbidden)
}

func retryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if s, err := strconv.Atoi(h); err == nil {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return t.Sub(now)
	}
	return 0
}

// rssHints reads <ttl>, <skipHours> and <skipDays>, which gofeed's universal
// Feed drops.
func rssHints(body []byte) (ttl time.Duration, hours []int, days []time.Weekday) {
	f, err := (&gorss.Parser{}).Parse(bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil
	}
	if n, err := strconv.Atoi(strings.TrimSpace(f.TTL)); err == nil && n > 0 {
		ttl = time.Duration(n) * time.Minute
	}
	for _, h := range f.SkipHours {
		if n, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && n >= 0 && n < 24 {
			hours = append(hours, n)
		}
	}
	for _, d := range f.SkipDays {
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			if strings.EqualFold(strings.TrimSpace(d), wd.String()) {
				days = append(days, wd)
			}
		}
	}
	return ttl, hours, days
}

// skip moves t past the hours (GMT) and days a feed asked not to be fetched in.
func skip(t time.Time, hours []int, days []time.Weekday) time.Time {
	for range 24 * 8 {
		u := t.UTC()
		if !slices.Contains(hours, u.Hour()) && !slices.Contains(days, u.Weekday()) {
			return t
		}
		t = u.Truncate(time.Hour).Add(time.Hour)
	}
	return t
}

// pace is half the median gap between a feed's recent posts (newest first),
// within [MinInterval, MaxInterval]. Equal times are dropped: undated items
// all carry the time they were first seen.
func pace(published []time.Time) time.Duration {
	var gaps []time.Duration
	for i := 1; i < len(published); i++ {
		if g := published[i-1].Sub(published[i]); g > 0 {
			gaps = append(gaps, g)
		}
	}
	if len(gaps) < 2 {
		return DefaultInterval
	}
	slices.Sort(gaps)
	return max(MinInterval, min(MaxInterval, gaps[len(gaps)/2]/2))
}

// schedule sets when fd is next due: by its posting pace after a success, or
// its <ttl> if that is longer, outside its skip hours and days;
// after a failure, doubling from MinInterval per failure in a row, or later if
// the server sent Retry-After.
func (f *Fetcher) schedule(fd Feed, now time.Time, fetchErr error) error {
	if fetchErr == nil {
		pub, err := f.Store.recentPublished(fd.ID, 10)
		if err != nil {
			return err
		}
		wait := min(MaxInterval, max(pace(pub), fd.TTL))
		return f.Store.setSchedule(fd.ID, skip(now.Add(wait), fd.SkipHours, fd.SkipDays), 0)
	}
	fails := fd.Fails + 1
	wait := min(MinInterval<<min(fails, 8), MaxInterval)
	var he *HTTPError
	if errors.As(fetchErr, &he) && he.RetryAfter > wait {
		wait = min(he.RetryAfter, maxRetryAfter)
	}
	return f.Store.setSchedule(fd.ID, now.Add(wait), fails)
}
