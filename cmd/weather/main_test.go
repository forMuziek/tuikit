package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/weather"
)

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
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// fake gives every point the same weather for the hour before, this one and
// the next: 3 °C, 1.2 mm of light rain, 5 m/s from the west.
func fake(t *testing.T) *httptest.Server {
	now := time.Now().Truncate(time.Hour).Unix()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var locs []string
		for range strings.Split(r.URL.Query().Get("latitude"), ",") {
			locs = append(locs, fmt.Sprintf(`{"hourly":{"time":[%d,%d,%d],
				"temperature_2m":[3,3,3],"precipitation":[1.2,1.2,1.2],"snowfall":[0,0,0],
				"wind_speed_10m":[5,5,5],"wind_direction_10m":[270,270,270],"wind_gusts_10m":[9,9,9],
				"cloud_cover":[80,80,80],"relative_humidity_2m":[70,70,70],"surface_pressure":[1013,1013,1013],
				"weather_code":[61,61,61]}}`, now-3600, now, now+3600))
		}
		fmt.Fprint(w, "["+strings.Join(locs, ",")+"]")
	}))
}

func TestApp(t *testing.T) {
	srv := fake(t)
	defer srv.Close()
	m := newModel("")
	m.client = weather.Client{Base: srv.URL, HTTP: srv.Client()}
	var app tea.Model = tui.New(m.tree())
	send := func(msgs ...tea.Msg) {
		queue := msgs
		for len(queue) > 0 {
			var cmd tea.Cmd
			app, cmd = app.Update(queue[0])
			queue = append(queue[1:], drain(cmd)...)
		}
	}
	screen := func(step string, want ...string) {
		t.Helper()
		out := ansi.Strip(app.View().Content)
		t.Logf("%s:\n%s", step, out)
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q", step, w)
			}
		}
	}

	send(drain(app.Init())...)
	send(tea.WindowSizeMsg{Width: 140, Height: 44})
	screen("first run", "Temperature · ", "(now)", "updated ", "Rīga", "Towns", "cloud",
		"Light rain", "3.0 °C", "1.2 mm", "5 m/s from W", "70 %", "1013 hPa", "Temperature at Rīga, °C", "→ 5", "Temperature, °C", "<-20")

	send(tea.KeyPressMsg{Code: '1', Text: "1"})
	screen("precipitation", "Precipitation · ", "Precipitation at Rīga, mm/h")

	send(tea.KeyPressMsg{Code: tea.KeyRight})
	screen("an hour ahead", "(+1 h)")

	order := townOrder()
	next := weather.Towns[order[(slices.Index(order, 0)+1)%len(order)]].Name
	send(tea.KeyPressMsg{Code: 'c', Text: "c"})
	screen("next town in the list", "Precipitation at "+next)

	send(tea.KeyPressMsg{Code: ' ', Text: " "})
	screen("playing", "▶ Precipitation · ")
	send(tea.KeyPressMsg{Code: ' ', Text: " "})

	send(tea.KeyPressMsg{Code: '4', Text: "4"})
	screen("gusts", "Gusts · ", "gust", "Gusts at "+next+", m/s", "→ 9")

	send(tea.KeyPressMsg{Code: 'u', Text: "u"})
	screen("km/h", "Gusts at "+next+", km/h", "→ 32", "18 km/h from W", "32 km/h")

	typed := func(s string) {
		send(tea.KeyPressMsg{Code: '/', Text: "/"})
		for _, r := range s {
			send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		send(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	typed("liepaja")
	screen("found by name", "Gusts at Liepāja")
	typed("56,95 24,1")
	screen("found by coordinates", "Gusts at 56.95°N 24.10°E")

	send(tea.KeyPressMsg{Code: '1', Text: "1"})
	screen("precipitation legend", "Precipitation, mm/h", "rain", "snow")

	send(tea.KeyPressMsg{Code: 's', Text: "s"})
	if out := ansi.Strip(app.View().Content); strings.Contains(out, "Towns") {
		t.Errorf("s left the side panel up:\n%s", out)
	}
	screen("side panel hidden", "Precipitation, mm/h")
}

func TestParseLatLon(t *testing.T) {
	for _, c := range []struct {
		q        string
		lat, lon float64
		ok       bool
	}{
		{"56.95, 24.1", 56.95, 24.1, true},
		{"56.95 24.1", 56.95, 24.1, true},
		{"56.95,24.1", 56.95, 24.1, true},
		{"56,95 24,1", 56.95, 24.1, true},
		{"56,95; 24,1", 56.95, 24.1, true},
		{"56,95,24,1", 56.95, 24.1, true},
		{"Rīga", 0, 0, false},
		{"Jūrmala centrs", 0, 0, false},
	} {
		p, ok := parseLatLon(c.q)
		if ok != c.ok || ok && (p.Lat != c.lat || p.Lon != c.lon) {
			t.Errorf("%q: %v %v, want %v %v,%v", c.q, p, ok, c.ok, c.lat, c.lon)
		}
	}
}

func TestNoticeBeforeForecast(t *testing.T) {
	m := newModel("")
	if m.view.Notice == nil || !strings.Contains(m.view.Notice.Text, "Fetching") {
		t.Fatalf("no fetching notice before the first forecast: %+v", m.view.Notice)
	}
	m.err = fmt.Errorf("no network")
	m.sync()
	if m.view.Notice == nil || !strings.Contains(m.view.Notice.Text, "no network") {
		t.Errorf("a failed first fetch is not on the map: %+v", m.view.Notice)
	}
}

func TestViewRemembered(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "forecast.gob")
	m := newModel(cache)
	if m.layer != tempLayer || m.selName != "Rīga" {
		t.Fatalf("first run opens on %d at %q, want temperature at Rīga", m.layer, m.selName)
	}
	m.layer = cloudLayer
	m.selectTown(2)
	m.save()
	again := newModel(cache)
	if again.layer != cloudLayer || again.selName != weather.Towns[2].Name {
		t.Errorf("reopened on %d at %q, want %d at %q", again.layer, again.selName, cloudLayer, weather.Towns[2].Name)
	}

	m.town, m.sel, m.selName = -1, weather.LatLon{Lat: 57.1, Lon: 25.3}, ""
	m.arrows, m.labels, m.kmh, m.hideSide = true, 1, true, true
	m.save()
	again = newModel(cache)
	if again.town != -1 || again.sel != m.sel {
		t.Errorf("a point that is no town reopened as %d %v", again.town, again.sel)
	}
	if !again.arrows || again.labels != 1 || !again.kmh || !again.hideSide {
		t.Errorf("preferences not kept: arrows %v labels %d kmh %v hideSide %v",
			again.arrows, again.labels, again.kmh, again.hideSide)
	}
}

func TestJumpRejectsNaN(t *testing.T) {
	m := newModel("")
	before := m.sel
	m.jump("nan, nan")
	if m.sel != before || m.town != 0 {
		t.Errorf("nan, nan moved the selection to %v", m.sel)
	}
}

// Every action must reach the palette: a group split in two loses its second
// half there.
func TestCommandsGrouped(t *testing.T) {
	m := newModel("")
	seen := map[string]bool{}
	n := 0
	for _, g := range m.Commands() {
		if seen[g.Name] {
			t.Errorf("group %q appears twice", g.Name)
		}
		seen[g.Name] = true
		n += len(g.Commands)
	}
	if n != len(m.actions) {
		t.Errorf("%d commands for %d actions", n, len(m.actions))
	}
}

func TestTownOrder(t *testing.T) {
	order := townOrder()
	if len(order) != len(weather.Towns) {
		t.Fatalf("%d towns in the list, want %d", len(order), len(weather.Towns))
	}
	for k := 1; k < len(order); k++ {
		a, b := weather.Towns[order[k-1]].Name, weather.Towns[order[k]].Name
		if sortKey(a) > sortKey(b) {
			t.Errorf("%s before %s", a, b)
		}
	}
	if sortKey("Ēdole") > sortKey("Zilupe") {
		t.Error("Ē sorts after Z")
	}
}
