package weather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client queries Open-Meteo's forecast API. The zero value uses the public
// endpoint with a 30-second per-request timeout.
type Client struct {
	Base string
	HTTP *http.Client
}

const (
	userAgent = "tui-weather/0.1"
	maxBody   = 16 << 20
	// Open-Meteo takes multi-coordinate lists, but >100 points per call makes
	// long URLs and slow responses; the 252-point grid splits into 3 batches.
	batchSize = 100
)

var hourlyQuery = strings.Join(append(apiNames[:], "weather_code"), ",")

type location struct {
	times []time.Time
	vals  [NVars][]float32
	wmo   []int16
}

// Fetch asks Open-Meteo for yesterday, today and the next two days, hourly,
// across the 12×21 grid using concurrent batches.
func (c Client) Fetch(ctx context.Context) (*Grid, error) {
	g := newGrid()
	n := len(g.Lats) * len(g.Lons)
	nb := (n + batchSize - 1) / batchSize

	results := make([][]location, nb)
	errs := make([]error, nb)

	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for bi := range nb {
		start := bi * batchSize
		end := min(start+batchSize, n)
		wg.Add(1)
		go func(bi, start, end int) {
			defer wg.Done()
			lats := make([]string, 0, end-start)
			lons := make([]string, 0, end-start)
			for k := start; k < end; k++ {
				lats = append(lats, strconv.FormatFloat(g.Lats[k/len(g.Lons)], 'f', -1, 64))
				lons = append(lons, strconv.FormatFloat(g.Lons[k%len(g.Lons)], 'f', -1, 64))
			}
			locs, err := c.fetchBatch(batchCtx, lats, lons)
			if err != nil {
				errs[bi] = err
				cancel()
				return
			}
			if len(locs) != end-start {
				errs[bi] = fmt.Errorf("open-meteo: asked for %d points, got %d", end-start, len(locs))
				cancel()
				return
			}
			results[bi] = locs
		}(bi, start, end)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	for bi, locs := range results {
		start := bi * batchSize
		for i, l := range locs {
			if g.Times == nil {
				g.Times = l.times
				nh := len(l.times)
				for v := range NVars {
					g.Data[v] = make([][]float32, nh)
					for t := range nh {
						g.Data[v][t] = make([]float32, n)
						for k := range n {
							g.Data[v][t][k] = float32(math.NaN())
						}
					}
				}
				g.WMO = make([][]int16, nh)
				for t := range nh {
					g.WMO[t] = make([]int16, n)
					for k := range n {
						g.WMO[t][k] = -1
					}
				}
			}
			for v := range NVars {
				for t := range min(len(l.vals[v]), len(g.Times)) {
					g.Data[v][t][start+i] = l.vals[v][t]
				}
			}
			for t := range min(len(l.wmo), len(g.Times)) {
				g.WMO[t][start+i] = l.wmo[t]
			}
		}
	}
	if len(g.Times) == 0 {
		return nil, errors.New("open-meteo: no hourly data")
	}
	g.Fetched = time.Now()
	g.buildWindUV()
	return g, nil
}

func (c Client) fetchBatch(ctx context.Context, lats, lons []string) ([]location, error) {
	q := url.Values{}
	q.Set("latitude", strings.Join(lats, ","))
	q.Set("longitude", strings.Join(lons, ","))
	q.Set("hourly", hourlyQuery)
	q.Set("wind_speed_unit", "ms")
	q.Set("timeformat", "unixtime")
	q.Set("past_days", "1")
	q.Set("forecast_days", "3")
	// Default cell_selection picks a land cell near each point, giving the sea
	// the coast's weather.
	q.Set("cell_selection", "nearest")

	base := c.Base
	if base == "" {
		base = "https://api.open-meteo.com/v1/forecast"
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+sep+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(body, &e) == nil && e.Reason != "" {
			return nil, fmt.Errorf("open-meteo: %s", e.Reason)
		}
		return nil, fmt.Errorf("open-meteo: %s", resp.Status)
	}
	return parse(body)
}

func parse(body []byte) ([]location, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, errors.New("open-meteo: empty response")
	}
	var raws []json.RawMessage
	if body[0] == '[' {
		if err := json.Unmarshal(body, &raws); err != nil {
			return nil, fmt.Errorf("open-meteo: %w", err)
		}
	} else {
		raws = []json.RawMessage{body}
	}
	out := make([]location, len(raws))
	for i, raw := range raws {
		var l struct {
			Error  bool                       `json:"error"`
			Reason string                     `json:"reason"`
			Hourly map[string]json.RawMessage `json:"hourly"`
		}
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, fmt.Errorf("open-meteo: %w", err)
		}
		if l.Error {
			if l.Reason != "" {
				return nil, fmt.Errorf("open-meteo: %s", l.Reason)
			}
			return nil, errors.New("open-meteo: API error")
		}
		rawTime, ok := l.Hourly["time"]
		if !ok || len(rawTime) == 0 {
			return nil, errors.New("open-meteo: missing hourly times")
		}
		var stamps []int64
		if err := json.Unmarshal(rawTime, &stamps); err != nil {
			return nil, fmt.Errorf("open-meteo: hourly times: %w", err)
		}
		out[i].times = make([]time.Time, len(stamps))
		for t, s := range stamps {
			out[i].times[t] = time.Unix(s, 0).Local()
		}
		for v := range NVars {
			r, ok := l.Hourly[apiNames[v]]
			if !ok {
				continue
			}
			var vals []*float64
			if err := json.Unmarshal(r, &vals); err != nil {
				return nil, fmt.Errorf("open-meteo: %s: %w", apiNames[v], err)
			}
			out[i].vals[v] = make([]float32, len(vals))
			for t, p := range vals {
				out[i].vals[v][t] = float32(math.NaN())
				if p != nil {
					out[i].vals[v][t] = float32(*p)
				}
			}
		}
		if r, ok := l.Hourly["weather_code"]; ok {
			var codes []*int
			if err := json.Unmarshal(r, &codes); err != nil {
				return nil, fmt.Errorf("open-meteo: weather_code: %w", err)
			}
			out[i].wmo = make([]int16, len(codes))
			for t, p := range codes {
				out[i].wmo[t] = -1
				if p != nil {
					out[i].wmo[t] = int16(*p)
				}
			}
		}
	}
	return out, nil
}
