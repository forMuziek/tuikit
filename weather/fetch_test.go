package weather

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientFetchConcurrentBatches(t *testing.T) {
	t0 := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC).Unix()
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if q.Get("cell_selection") != "nearest" || q.Get("wind_speed_unit") != "ms" {
			http.Error(w, "bad query params", http.StatusBadRequest)
			return
		}
		lats := strings.Split(q.Get("latitude"), ",")
		lons := strings.Split(q.Get("longitude"), ",")
		if len(lats) != len(lons) || len(lats) == 0 || len(lats) > batchSize {
			http.Error(w, "bad batch size", http.StatusBadRequest)
			return
		}
		resp := make([]map[string]any, len(lats))
		for i := range lats {
			resp[i] = map[string]any{
				"hourly": map[string]any{
					"time":                 []int64{t0, t0 + 3600},
					"temperature_2m":       []any{5.0 + float64(i)*0.1, nil},
					"precipitation":        []any{0.4, 0.0},
					"snowfall":             []any{0.0, 0.0},
					"wind_speed_10m":       []any{6.0, 4.0},
					"wind_direction_10m":   []any{270.0, 270.0},
					"wind_gusts_10m":       []any{10.0, 7.0},
					"cloud_cover":          []any{80.0, 50.0},
					"relative_humidity_2m": []any{85.0, 75.0},
					"surface_pressure":     []any{1012.0, 1013.0},
					"weather_code":         []any{61, nil},
				},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	c := Client{Base: srv.URL, HTTP: srv.Client()}
	g, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 batched requests for 252 points, got %d", calls.Load())
	}
	if len(g.Lats) != 12 || len(g.Lons) != 21 || len(g.Times) != 2 {
		t.Fatalf("grid dims = %dx%d, %d hours", len(g.Lats), len(g.Lons), len(g.Times))
	}
	if math.Abs(g.At(Temp, 0, g.Lats[0], g.Lons[0])-5.0) > 1e-4 {
		t.Fatalf("Temp[0][0] = %v, want 5.0", g.At(Temp, 0, g.Lats[0], g.Lons[0]))
	}
	if !math.IsNaN(g.At(Temp, 1, g.Lats[0], g.Lons[0])) {
		t.Fatalf("Temp[1][0] = %v, want NaN", g.At(Temp, 1, g.Lats[0], g.Lons[0]))
	}
	if got := g.WeatherCode(0, g.Lats[0], g.Lons[0]); got != 61 {
		t.Fatalf("WMO[0][0] = %d, want 61", got)
	}
	if got := g.WeatherCode(1, g.Lats[0], g.Lons[0]); got != -1 {
		t.Fatalf("WMO[1][0] = %d, want -1", got)
	}
	spd, to := g.Wind(0, g.Lats[0], g.Lons[0])
	if math.Abs(spd-6.0) > 1e-4 || math.Abs(to-90.0) > 1e-2 {
		t.Fatalf("Wind = (%v, %v), want (6, 90)", spd, to)
	}
}

func TestClientFetchAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":true,"reason":"rate limited"}`))
	}))
	defer srv.Close()

	_, err := (Client{Base: srv.URL, HTTP: srv.Client()}).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("Fetch error = %v, want rate limited", err)
	}
}
