package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/market"
)

// fixtures serves market's saved Yahoo answers, and USD to EUR at 0.9;
// Yahoo itself is never asked from tests. down makes every answer a 500.
func fixtures(t *testing.T, down *atomic.Bool) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down != nil && down.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		dir := "../../market/testdata/"
		name := ""
		switch {
		case r.URL.Path == "/v8/finance/chart/USDEUR=X":
			w.Write([]byte(`{"chart":{"result":[{"meta":{"currency":"EUR","symbol":"USDEUR=X","instrumentType":"CURRENCY","regularMarketPrice":0.9,"chartPreviousClose":0.9}}],"error":null}}`))
			return
		case strings.HasPrefix(r.URL.Path, "/v8/finance/chart/"):
			name = "chart-" + strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/") + "-" + r.URL.Query().Get("range") + ".json"
		case r.URL.Path == "/v1/finance/search":
			name = "search-" + r.URL.Query().Get("q") + ".json"
		}
		if r.URL.Query().Get("includePrePost") == "true" {
			if _, err := os.Stat(dir + strings.TrimSuffix(name, ".json") + "-prepost.json"); err == nil {
				name = strings.TrimSuffix(name, ".json") + "-prepost.json"
			}
		}
		b, err := os.ReadFile(dir + name)
		if err != nil {
			b, _ = os.ReadFile(dir + "chart-missing.json")
			w.WriteHeader(http.StatusNotFound)
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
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
	case <-time.After(300 * time.Millisecond): // ticks
		return nil
	}
}

type driver struct {
	t     *testing.T
	m     tea.Model
	shell *Shell
}

func (d *driver) send(msgs ...tea.Msg) {
	queue := msgs
	for len(queue) > 0 {
		var cmd tea.Cmd
		d.m, cmd = d.m.Update(queue[0])
		queue = append(queue[1:], drain(cmd)...)
	}
}

func (d *driver) keys(keys ...any) {
	for _, k := range keys {
		switch k := k.(type) {
		case rune:
			d.send(tea.KeyPressMsg{Code: k})
		case string:
			for _, r := range k {
				d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

func (d *driver) screen(step string, want ...string) string {
	d.t.Helper()
	out := ansi.Strip(d.m.View().Content)
	d.t.Logf("%s:\n%s", step, out)
	for _, w := range want {
		neg := strings.HasPrefix(w, "!")
		if strings.Contains(out, strings.TrimPrefix(w, "!")) == neg {
			d.t.Errorf("%s: contains %q = %v", step, strings.TrimPrefix(w, "!"), neg)
		}
	}
	return out
}

// at is the fixtures' time, so they read as fresh.
var at = time.Unix(1794854600, 0)

func start(t *testing.T, cfg Config, cfgPath, cacheDir, base string) *driver {
	t.Helper()
	s := newShell(cfg, cfgPath, &market.Client{Base: base}, market.Cache{Dir: cacheDir}, func() time.Time { return at })
	app := tui.New(tree(s))
	d := &driver{t: t, m: app, shell: s}
	d.send(drain(app.Init())...)
	d.send(tea.WindowSizeMsg{Width: 140, Height: 24})
	return d
}

func TestWatchlist(t *testing.T) {
	time.Local = time.UTC
	dir := t.TempDir()
	cfgPath, cacheDir := filepath.Join(dir, "market.yaml"), filepath.Join(dir, "cache")
	var down atomic.Bool
	base := fixtures(t, &down)
	d := start(t, Config{Currency: "EUR", Symbols: []string{"BTC-EUR", "AAPL"}, Range: "1D"}, cfgPath, cacheDir, base)

	// Grouped by kind; AAPL in euros at 0.9 a dollar.
	out := d.screen("list", "Stocks", "Crypto", "Watchlist · EUR", "316.56", "▼  1.27%", "Bitcoin EUR")
	if strings.Index(out, "Stocks") > strings.Index(out, "Crypto") {
		t.Error("stocks not before crypto")
	}
	d.keys(tea.KeyHome)
	d.screen("details and chart", "Apple Inc. · AAPL · NasdaqGS · Stock", "351.74 USD", "≈ 316.56 EUR", "AAPL · 1D",
		"52 weeks 243.42 – 360.83", "Mon 16.11. 19:23", "15:00", "┊")
	d.keys("m")
	out = d.screen("candles", "AAPL · 1D ▼  1.27% · candles", "open 317.", "high", "low", "close 316.56 EUR")
	if c, _ := loadConfig(cfgPath); c.Chart != "candles" {
		t.Errorf("chart form not saved: %q", c.Chart)
	}
	if !strings.Contains(out, "█") || !strings.Contains(out, "│") {
		t.Error("no candle bodies or wicks drawn")
	}
	d.keys("m")
	d.screen("gains", "change per 5m", "+0.")
	d.keys("m", tea.KeyTab, tea.KeyRight)
	if id := d.m.(*tui.App); d.shell.chart.follow != true || id == nil {
		t.Error("tab or right moved the chart's cursor")
	}
	n := len(d.shell.chart.Values)
	d.keys("<")
	if g := d.shell.chart.Group(); d.shell.chart.Cursor != (n-1)/g*g-g || d.shell.chart.follow {
		t.Errorf("< put the cursor on %d of %d", d.shell.chart.Cursor, n)
	}
	d.keys(">")
	if !d.shell.chart.follow {
		t.Error("> back to the latest does not follow")
	}
	// The pointer over the chart moves the cursor; leaving puts it back.
	d.send(tea.MouseMotionMsg{X: 100, Y: 14})
	out = d.screen("hover", "!19:23  316.56 EUR")
	if d.shell.chart.follow || d.shell.chart.Cursor >= n-1 {
		t.Errorf("hover: cursor %d of %d", d.shell.chart.Cursor, n)
	}
	d.send(tea.MouseMotionMsg{X: 5, Y: 5})
	d.screen("hover out", "19:23  316.56 EUR")

	// Another range: no fixture for AAPL over a month, so its error.
	d.keys("4")
	d.screen("month", "AAPL · 1M", "no such symbol")
	if c, _ := loadConfig(cfgPath); c.Range != "1M" {
		t.Errorf("range not saved: %q", c.Range)
	}
	d.keys("2")

	// Each in its own currency.
	d.keys("c")
	for range 3 {
		d.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	d.keys(tea.KeyEnter)
	d.screen("own currencies", "Watchlist ", "351.74 USD", "!316.56")

	// Adding: search, pick, and the new symbol's failure shown in its row.
	d.keys("a", "bitcoin", tea.KeyEnter)
	d.screen("found", "Add to the watchlist", "BTC-USD  Bitcoin USD", "Cryptocurrency · CCC")
	d.keys(tea.KeyEnter)
	d.screen("added", "BTC-USD", "no such symbol")
	if c, _ := loadConfig(cfgPath); len(c.Symbols) != 3 || c.Symbols[2] != "BTC-USD" || c.Currency != "" {
		t.Errorf("config after adding: %+v", c)
	}
	d.keys("d", "y")
	d.screen("removed", "Took BTC-USD off", "!BTC-USD    ")

	// A restart with Yahoo down shows what was cached.
	down.Store(true)
	cfg, _ := loadConfig(cfgPath)
	at = at.Add(10 * time.Minute)
	d = start(t, cfg, cfgPath, cacheDir, base)
	d.keys(tea.KeyHome)
	d.screen("from the cache", "351.74 USD", "Bitcoin EUR", "read 10 min ago · last update failed")
}

// Symbols move within their group, never out of it.
func TestMove(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "market.yaml")
	d := start(t, Config{Symbols: []string{"X1", "X2", "AAPL"}}, cfgPath, filepath.Join(dir, "cache"), fixtures(t, nil))
	d.keys(tea.KeyEnd)
	if sym, _ := d.shell.selected(); sym != "X2" {
		t.Fatalf("selected %s, want the last, X2 (Other comes after Stocks)", sym)
	}
	d.keys("M", tea.KeyUp)
	d.screen("moving", "↕ X2", "Moving X2")
	if c, _ := loadConfig(cfgPath); len(c.Symbols) != 0 {
		t.Errorf("saved before enter: %v", c.Symbols)
	}
	d.keys(tea.KeyUp, tea.KeyEnter)
	if c, _ := loadConfig(cfgPath); strings.Join(c.Symbols, " ") != "AAPL X2 X1" {
		t.Errorf("after moving up, past its group's top: %v", c.Symbols)
	}
	d.keys("J")
	if c, _ := loadConfig(cfgPath); strings.Join(c.Symbols, " ") != "AAPL X1 X2" {
		t.Errorf("after J: %v", c.Symbols)
	}
	d.keys("K")
	d.keys("M", tea.KeyDown, tea.KeyEscape)
	d.screen("put back", "Order unchanged", "!↕")
	if strings.Join(d.shell.cfg.Symbols, " ") != "AAPL X2 X1" {
		t.Errorf("esc did not put back: %v", d.shell.cfg.Symbols)
	}
}

func TestRefreshSetting(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "market.yaml")
	d := start(t, Config{Symbols: []string{"AAPL"}}, cfgPath, filepath.Join(dir, "cache"), fixtures(t, nil))
	if d.shell.cfg.every() != 5*time.Minute {
		t.Errorf("default %v", d.shell.cfg.every())
	}
	// Within five minutes nothing is asked for again; past them it is.
	at = at.Add(4 * time.Minute)
	if d.shell.stale("AAPL", market.Day) {
		t.Error("stale after 4 minutes")
	}
	at = at.Add(2 * time.Minute)
	if !d.shell.stale("AAPL", market.Day) {
		t.Error("fresh after 6 minutes")
	}
	for in, want := range map[string]string{"10s": "At least 30s", "x": "not a time", "2": "every 2m", "90s": "every 1m30s"} {
		d.shell.setRefresh(in)
		d.screen("refresh "+in, want)
	}
	if c, _ := loadConfig(cfgPath); c.every() != 90*time.Second {
		t.Errorf("saved %q", c.Refresh)
	}
}

func TestPrice(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0.00", 3.14159: "3.14", 59068.43: "59,068.43", 1234567.891: "1,234,567.89",
		0.5: "0.5000", 0.0001234: "0.0001234", -1500: "-1,500.00",
	} {
		if got := price(v); got != want {
			t.Errorf("price(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestUpdating(t *testing.T) {
	dir := t.TempDir()
	d := start(t, Config{Symbols: []string{"AAPL"}}, filepath.Join(dir, "market.yaml"), filepath.Join(dir, "cache"), fixtures(t, nil))
	cmd := d.shell.fetch("AAPL", market.Ranges[2]) // not asked for yet
	d.screen("asking", " Updating 1 · ")
	d.send(drain(cmd)...)
	d.send(spinMsg{})
	d.screen("done", "!Updating")
	if d.shell.spinning {
		t.Error("spinner still turning with nothing asked for")
	}
}
