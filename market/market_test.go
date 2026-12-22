package market

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// fixtures serves the saved answers in testdata; Yahoo itself is never
// asked from tests.
func fixtures(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" || strings.HasPrefix(r.Header.Get("User-Agent"), "Go-http-client") {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		name := ""
		switch {
		case strings.HasPrefix(r.URL.Path, "/v8/finance/chart/"):
			sym := strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/")
			name = "testdata/chart-" + sym + "-" + r.URL.Query().Get("range") + ".json"
		case r.URL.Path == "/v1/finance/search":
			name = "testdata/search-" + r.URL.Query().Get("q") + ".json"
		}
		if r.URL.Query().Get("includePrePost") == "true" {
			if _, err := os.Stat(strings.TrimSuffix(name, ".json") + "-prepost.json"); err == nil {
				name = strings.TrimSuffix(name, ".json") + "-prepost.json"
			}
		}
		b, err := os.ReadFile(name)
		if err != nil {
			b, _ = os.ReadFile("testdata/chart-missing.json")
			w.WriteHeader(http.StatusNotFound)
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return &Client{Base: srv.URL}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestChart(t *testing.T) {
	c := fixtures(t)
	ctx := context.Background()
	q, err := c.Chart(ctx, "AAPL", Day)
	if err != nil {
		t.Fatal(err)
	}
	if q.Name != "Apple Inc." || q.Currency != "USD" || q.Type != "EQUITY" || !near(q.Price, 351.735) || q.Prev != 356.27 || len(q.Points) < 10 {
		t.Errorf("AAPL: %+v", q)
	}
	if abs, pct := q.Change(); !near(abs, -4.535) || math.Abs(pct+1.2729) > 0.001 {
		t.Errorf("change %v %v", abs, pct)
	}
	if len(q.Sessions) != 1 || q.Sessions[0].Open.UTC().Format("15:04") != "14:30" || q.Sessions[0].Close.UTC().Format("15:04") != "21:00" {
		t.Errorf("sessions %+v", q.Sessions)
	}
	if q.Points[0].T.UTC().Format("15:04") != "09:00" {
		t.Errorf("no pre-market: first point at %v", q.Points[0].T.UTC())
	}
	if btc, _ := c.Chart(ctx, "BTC-EUR", Day); len(btc.Sessions) != 0 {
		t.Errorf("a coin has sessions: %+v", btc.Sessions)
	}
	// Over a month the previous close is the one before the month.
	q, err = c.Chart(ctx, "GC=F", Ranges[3])
	if err != nil || q.Prev != 4181.1 || q.Type != "FUTURE" {
		t.Errorf("gold: %+v %v", q, err)
	}
	if _, err := c.Chart(ctx, "NOPE", Day); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestLastHour(t *testing.T) {
	c := fixtures(t)
	hour := Ranges[0]
	hour.Interval = "5m" // the fixture's spacing; the cut is what is tested
	day, _ := c.Chart(context.Background(), "BTC-EUR", Day)
	q, err := c.Chart(context.Background(), "BTC-EUR", hour)
	if err != nil {
		t.Fatal(err)
	}
	last := q.Points[len(q.Points)-1].T
	if first := q.Points[0].T; last.Sub(first) >= time.Hour || last.Sub(first) < 50*time.Minute {
		t.Errorf("an hour of points spans %v", last.Sub(first))
	}
	before := day.Points[len(day.Points)-len(q.Points)-1]
	if q.Prev != before.V {
		t.Errorf("prev %v, want the point before the hour %v", q.Prev, before.V)
	}
}

func TestRateAndSearch(t *testing.T) {
	c := fixtures(t)
	ctx := context.Background()
	if r, err := c.Rate(ctx, "eur", "usd"); err != nil || r != 1.0994 {
		t.Errorf("rate %v %v", r, err)
	}
	if r, _ := c.Rate(ctx, "EUR", "EUR"); r != 1 {
		t.Errorf("same currency %v", r)
	}
	if _, err := c.Rate(ctx, "XXX", "EUR"); err == nil || !strings.Contains(err.Error(), "no rate from XXX to EUR") {
		t.Errorf("unknown rate: %v", err)
	}
	found, err := c.Search(ctx, "bitcoin")
	if err != nil || len(found) == 0 || found[0].Symbol == "" || found[0].Name == "" {
		t.Errorf("search: %+v %v", found, err)
	}
}

func TestPence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"chart":{"result":[{"meta":{"currency":"GBp","symbol":"VOD.L","regularMarketPrice":72.5,"chartPreviousClose":70,"previousClose":70},"timestamp":[1,2],"indicators":{"quote":[{"close":[70,null]}]}}],"error":null}}`))
	}))
	defer srv.Close()
	q, err := (&Client{Base: srv.URL}).Chart(context.Background(), "VOD.L", Day)
	if err != nil || q.Currency != "GBP" || !near(q.Price, 0.725) || !near(q.Prev, 0.7) || len(q.Points) != 1 || !near(q.Points[0].V, 0.7) {
		t.Errorf("pence: %+v %v", q, err)
	}
}

func TestCache(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	at := time.Unix(1794854517, 0)
	if err := c.Save("GC=F", Day, Quote{Symbol: "GC=F", Price: 1}, at); err != nil {
		t.Fatal(err)
	}
	q, when, ok := c.Load("GC=F", Day)
	if !ok || q.Price != 1 || !when.Equal(at) {
		t.Errorf("load %+v %v %v", q, when, ok)
	}
	if _, _, ok := c.Load("GC=F", Ranges[3]); ok {
		t.Error("another range loaded")
	}
	c.Forget("GC=F")
	if _, _, ok := c.Load("GC=F", Day); ok {
		t.Error("forgotten chart loaded")
	}
}
