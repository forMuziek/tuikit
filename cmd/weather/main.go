// Command weather is a weather map of Latvia from Open-Meteo, radar-style:
// precipitation, temperature, wind and cloud, hour by hour from yesterday to
// two days ahead.
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/weather"
	"tui/widget"
)

func main() {
	cache := flag.String("cache", "", "forecast cache file (default: tui/weather in the user cache folder)")
	flag.Parse()
	path := *cache
	if path == "" {
		if p, err := weather.CachePath(); err == nil {
			path = p
		}
	}
	m := newModel(path)
	_, err := tea.NewProgram(tui.New(m.tree())).Run()
	// Here rather than on q: Ctrl+C quits in the framework, past the model.
	m.save()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// playEvery is the pace of the loop, an hour a frame.
const playEvery = 400 * time.Millisecond

// The loop plays from a few hours back to a day ahead, as a radar loop does,
// not the whole forecast.
const playBack, playAhead = 6, 24

// retryAfter is how long a failed fetch waits before the next try.
const retryAfter = 5 * time.Minute

type (
	cacheMsg struct{ grid *weather.Grid }
	fetchMsg struct {
		grid         *weather.Grid
		err, saveErr error
	}
	staleMsg struct{}
	playMsg  struct{ gen int }
)

type action struct {
	group, label string
	keys         []string
	do           func(ctx *tui.Ctx) tea.Cmd
}

// model is the root component: it holds the forecast and what is shown of it,
// and wires the map, hour strip, side panel and status bar to that.
type model struct {
	client    weather.Client
	cachePath string
	grid      *weather.Grid
	hour      int
	layer     layer
	arrows    bool
	labels    int // 0 names and values, 1 names, 2 dots only
	kmh       bool
	hideSide  bool
	playing   bool
	playGen   int
	town      int // in weather.Towns, -1 for a point that is none
	sel       weather.LatLon
	selName   string
	hover     *weather.LatLon
	loading   bool
	err       error
	actions   []action

	view        *widget.FieldMap
	strip       *hours
	towns       *townList
	status      *widget.StatusBar
	palette     *widget.Menu
	popup       *widget.PopupMenu
	paletteNode *tui.Node
	mapNode     *tui.Node
	townsNode   *tui.Node
	sideNode    *tui.Node
	stripNode   *tui.Node
	back        *tui.Node
	// series is what the strip's values were computed for: they change
	// with the point, layer or forecast, not with the hour.
	series string
}

func newModel(cachePath string) *model {
	m := &model{cachePath: cachePath}
	m.restore()
	var places []widget.Place
	for i, t := range weather.Towns {
		places = append(places, widget.Place{Name: t.Name, LatLon: widget.LatLon(t.LatLon), Strong: i == 0})
	}
	var coasts [][]widget.LatLon
	for _, c := range weather.Coasts {
		coasts = append(coasts, toWidget(c))
	}
	m.view = &widget.FieldMap{
		South: weather.South + 0.05, West: weather.West + 0.1, North: weather.North - 0.05, East: weather.East - 0.1,
		Paint:      m.paint,
		Water:      func(p widget.LatLon) bool { return weather.IsWater(p.Lat, p.Lon) },
		Lines:      [][]widget.LatLon{toWidget(weather.Border)},
		FaintLines: coasts,
		Places:     places,
		OnHover: func(_ *tui.Ctx, p widget.LatLon, in bool) tea.Cmd {
			m.hover = nil
			if in {
				ll := weather.LatLon(p)
				m.hover = &ll
			}
			return nil
		},
		OnClick: func(_ *tui.Ctx, p widget.LatLon) tea.Cmd {
			if i, km := weather.NearestTown(weather.LatLon(p)); km < 8 {
				m.selectTown(i)
				return nil
			}
			m.town, m.sel, m.selName = -1, weather.LatLon(p), ""
			m.sync()
			return nil
		},
	}
	m.strip = &hours{}
	m.strip.Now = -1
	m.strip.OnMove = func(_ *tui.Ctx, i int) tea.Cmd {
		m.hour = i
		m.sync()
		return nil
	}
	m.towns = &townList{List: &widget.List[int]{
		Row: m.townRow,
		OnMove: func(_ *tui.Ctx, i int) tea.Cmd {
			m.selectTown(i)
			return nil
		},
	}, m: m}
	m.towns.SetItems(townOrder(), nil)
	if m.town >= 0 {
		m.towns.Select(m.listPos(m.town))
	}
	m.status = &widget.StatusBar{ID: "status", Line: m.line,
		Hints: "1-5 layer · ←→ hour · space play · / find · w wind · tab pane · ctrl+p commands"}
	m.status.OnClose = func(ctx *tui.Ctx) {
		if m.back != nil {
			ctx.FocusNode(m.back)
		}
	}
	m.palette = widget.NewMenu()
	m.paletteNode = tui.El(m.palette, tui.ID("palette"), tui.Title("Commands"), tui.With(func(s *tui.Style) {
		s.Float, s.Border, s.Display, s.Width = true, true, tui.DisplayNone, tui.C(52)
	}))
	m.palette.OnClose = func(ctx *tui.Ctx) {
		m.paletteNode.Style.Display = tui.DisplayNone
		ctx.FocusNode(m.back)
	}
	m.popup = widget.NewPopupMenu("popup")
	m.actions = m.makeActions()
	m.sync()
	return m
}

func toWidget(ls []weather.LatLon) []widget.LatLon {
	out := make([]widget.LatLon, len(ls))
	for i, l := range ls {
		out[i] = widget.LatLon(l)
	}
	return out
}

func (m *model) tree() *tui.Node {
	m.townsNode = tui.El(m.towns, tui.ID("towns"), tui.Title("Towns"), tui.With(func(s *tui.Style) { s.Grow, s.Border = 1, true }))
	m.sideNode = tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Width = tui.C(38) }), tui.Kids(
		tui.El(&panel{m}, tui.ID("panel"), tui.Title("Point"), tui.With(func(s *tui.Style) {
			s.Border, s.Padding = true, tui.Edges{Left: 1, Right: 1}
		})),
		m.townsNode,
	))
	m.stripNode = tui.El(m.strip, tui.ID("hours"), tui.With(func(s *tui.Style) {
		s.Height, s.Border = tui.C(7), true
	}))
	m.mapNode = tui.El(m.view, tui.ID("map"), tui.Title("Map"), tui.With(func(s *tui.Style) { s.Grow, s.Border = 1, true }))
	return tui.El(m, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Direction, s.Grow = tui.Row, 1 }), tui.Kids(
			m.mapNode,
			m.sideNode,
		)),
		tui.El(&legend{m}, tui.ID("legend"), tui.With(func(s *tui.Style) {
			s.Height, s.Border, s.Padding = tui.C(3), true, tui.Edges{Left: 1, Right: 1}
		})),
		m.stripNode,
		tui.El(m.status, tui.ID("status"), tui.With(func(s *tui.Style) { s.Height = tui.C(1) })),
		m.paletteNode,
		m.popup.Node(),
	))
}

// Arrange gives the map the room on a small terminal: the side column goes
// first, then the hour strip shrinks to one row of bars (Bars needs three
// rows with its axis).
func (m *model) Arrange(_ *tui.Ctx, w, h int) {
	m.sideNode.Style.Display = tui.DisplayFlex
	if w < 96 || m.hideSide {
		m.sideNode.Style.Display = tui.DisplayNone
	}
	m.stripNode.Style.Height = tui.C(7)
	if h < 24 {
		m.stripNode.Style.Height = tui.C(5)
	}
}

func (m *model) makeActions() []action {
	setLayer := func(l layer) func(*tui.Ctx) tea.Cmd {
		return func(*tui.Ctx) tea.Cmd { m.layer = l; m.sync(); return nil }
	}
	step := func(d int) func(*tui.Ctx) tea.Cmd {
		return func(*tui.Ctx) tea.Cmd { m.step(d); return nil }
	}
	town := func(d int) func(*tui.Ctx) tea.Cmd {
		return func(*tui.Ctx) tea.Cmd { m.nextTown(d); return nil }
	}
	return []action{
		{"Layer", "Precipitation", []string{"1"}, setLayer(precipLayer)},
		{"Layer", "Temperature", []string{"2"}, setLayer(tempLayer)},
		{"Layer", "Wind", []string{"3"}, setLayer(windLayer)},
		{"Layer", "Gusts", []string{"4"}, setLayer(gustsLayer)},
		{"Layer", "Cloud cover", []string{"5"}, setLayer(cloudLayer)},
		{"Layer", "Next layer", []string{"m"}, func(*tui.Ctx) tea.Cmd { m.layer = (m.layer + 1) % layers; m.sync(); return nil }},
		{"Time", "Hour back", []string{"left", ","}, step(-1)},
		{"Time", "Hour ahead", []string{"right", "."}, step(1)},
		{"Time", "6 hours back", []string{"<"}, step(-6)},
		{"Time", "6 hours ahead", []string{">"}, step(6)},
		{"Time", "Day back", []string{"[", "pgup"}, step(-24)},
		{"Time", "Day ahead", []string{"]", "pgdown"}, step(24)},
		{"Time", "Now", []string{"n", "home"}, func(*tui.Ctx) tea.Cmd {
			if m.grid != nil {
				m.hour = m.grid.Hour(time.Now())
				m.sync()
			}
			return nil
		}},
		{"Time", "Play / pause", []string{"space", " ", "p"}, func(*tui.Ctx) tea.Cmd { return m.togglePlay() }},
		{"Map", "Wind arrows", []string{"w"}, func(*tui.Ctx) tea.Cmd { m.arrows = !m.arrows; m.sync(); return nil }},
		{"Map", "Town labels: values, names, dots", []string{"t"}, func(*tui.Ctx) tea.Cmd { m.labels = (m.labels + 1) % 3; m.sync(); return nil }},
		{"Map", "Wind in m/s or km/h", []string{"u"}, func(*tui.Ctx) tea.Cmd { m.kmh = !m.kmh; m.sync(); return nil }},
		{"Map", "Find a town or lat, lon", []string{"/"}, func(ctx *tui.Ctx) tea.Cmd { m.find(ctx); return nil }},
		{"Map", "Next town", []string{"c"}, town(1)},
		{"Map", "Previous town", []string{"C"}, town(-1)},
		{"Forecast", "Fetch again", []string{"r"}, func(*tui.Ctx) tea.Cmd { return m.fetch() }},
		// Commands groups by runs, and the palette keeps the first group of a
		// name, so a group's actions must stay together.
		{"App", "Side panel", []string{"s"}, func(ctx *tui.Ctx) tea.Cmd {
			m.hideSide = !m.hideSide
			if m.hideSide && ctx.FocusedNode() == m.townsNode {
				ctx.FocusNode(m.mapNode)
			}
			return nil
		}},
		{"App", "Quit", []string{"q"}, func(*tui.Ctx) tea.Cmd { return tea.Quit }},
	}
}

func (m *model) Commands() []tui.CommandGroup {
	var out []tui.CommandGroup
	for _, a := range m.actions {
		if len(out) == 0 || out[len(out)-1].Name != a.group {
			out = append(out, tui.CommandGroup{Name: a.group})
		}
		keys := slices.DeleteFunc(slices.Clone(a.keys), func(k string) bool { return k == " " })
		g := &out[len(out)-1]
		g.Commands = append(g.Commands, tui.Command{Label: a.label, Key: strings.Join(keys, " "), Do: a.do})
	}
	return out
}

func (m *model) Init() tea.Cmd {
	path := m.cachePath
	return func() tea.Msg {
		if path == "" {
			return cacheMsg{}
		}
		g, _ := weather.Load(path) // missing or unreadable: fetched anew
		return cacheMsg{g}
	}
}

func (m *model) fetch() tea.Cmd {
	if m.loading {
		return nil
	}
	m.loading = true
	path, client := m.cachePath, m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		g, err := client.Fetch(ctx)
		var saveErr error
		if err == nil && path != "" {
			saveErr = weather.Save(path, g)
		}
		return fetchMsg{g, err, saveErr}
	}
}

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(max(d, time.Second), func(time.Time) tea.Msg { return msg })
}

func (m *model) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case cacheMsg:
		if msg.grid == nil {
			return m.fetch()
		}
		m.setGrid(msg.grid)
		if msg.grid.Stale() {
			return m.fetch()
		}
		return after(time.Until(msg.grid.Fetched.Add(weather.MaxAge)), staleMsg{})
	case fetchMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err
			m.sync()
			return tea.Batch(m.status.Say("Fetch failed: "+msg.err.Error()), after(retryAfter, staleMsg{}))
		}
		m.err = nil
		m.setGrid(msg.grid)
		var say tea.Cmd
		if msg.saveErr != nil {
			say = m.status.Say("Could not cache the forecast: " + msg.saveErr.Error())
		}
		return tea.Batch(say, after(weather.MaxAge, staleMsg{}))
	case staleMsg:
		return m.fetch()
	case playMsg:
		if !m.playing || msg.gen != m.playGen || m.grid == nil {
			return nil
		}
		lo, hi := m.playWindow()
		if m.hour < lo || m.hour >= hi {
			m.hour = lo
		} else {
			m.hour++
		}
		m.sync()
		return m.tick()
	case tea.KeyPressMsg:
		k := msg.String()
		if k == "ctrl+p" || k == "?" {
			ctx.Stop()
			m.openPalette(ctx)
			return nil
		}
		for _, a := range m.actions {
			if slices.Contains(a.keys, k) {
				ctx.Stop()
				return a.do(ctx)
			}
		}
	case tui.Wheel:
		ctx.Stop()
		if msg.Delta < 0 {
			m.step(-1)
		} else {
			m.step(1)
		}
	case tui.ContextMenu:
		return m.popup.Open(ctx, msg)
	}
	return nil
}

func (*model) Render(*tui.Ctx, int, int) string { return "" }

func (m *model) openPalette(ctx *tui.Ctx) {
	m.back = ctx.FocusedNode()
	m.palette.SetGroups(ctx.Commands())
	m.paletteNode.Style.Display = tui.DisplayFlex
	ctx.FocusNode(m.paletteNode)
}

func (m *model) find(ctx *tui.Ctx) {
	m.back = ctx.FocusedNode()
	m.status.Ask(ctx, "/ ", "town, or lat lon", "", 0, func(_ *tui.Ctx, q string) tea.Cmd { return m.jump(q) })
}

// jump selects what was typed: a point by its coordinates, exactly, else a
// town by name.
func (m *model) jump(q string) tea.Cmd {
	if q == "" {
		return nil
	}
	if p, ok := parseLatLon(q); ok {
		// Written to be false for NaN, which ParseFloat accepts as "nan".
		if !(p.Lat >= weather.South && p.Lat <= weather.North && p.Lon >= weather.West && p.Lon <= weather.East) {
			return m.status.Say("Outside the map: " + q)
		}
		m.town, m.sel, m.selName = -1, p, ""
		m.sync()
		return nil
	}
	if c, ok := weather.FindCity(q); ok {
		for i, t := range weather.Towns {
			if t.Name == c.Name {
				m.selectTown(i)
				return nil
			}
		}
	}
	return m.status.Say("Not found: " + q)
}

// parseLatLon reads "56.95, 24.1", "56.95 24.1" and, since Latvian writes a
// decimal comma, "56,95 24,1" and "56,95,24,1".
func parseLatLon(q string) (weather.LatLon, bool) {
	var parts []string
	fields := strings.FieldsFunc(q, func(r rune) bool { return unicode.IsSpace(r) || r == ';' })
	commas := strings.Split(q, ",")
	switch {
	case len(fields) == 2:
		for _, f := range fields {
			parts = append(parts, strings.ReplaceAll(strings.TrimRight(f, ","), ",", "."))
		}
	case len(commas) == 2:
		parts = commas
	case len(commas) == 4:
		parts = []string{commas[0] + "." + commas[1], commas[2] + "." + commas[3]}
	default:
		return weather.LatLon{}, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return weather.LatLon{}, false
	}
	return weather.LatLon{Lat: lat, Lon: lon}, true
}

// playWindow is the hours the loop runs over, clamped to the forecast.
func (m *model) playWindow() (lo, hi int) {
	now := m.grid.Hour(time.Now())
	return max(0, now-playBack), min(len(m.grid.Times)-1, now+playAhead)
}

func (m *model) togglePlay() tea.Cmd {
	m.playing = !m.playing
	m.playGen++
	m.sync()
	if m.playing {
		return m.tick()
	}
	return nil
}

func (m *model) tick() tea.Cmd {
	gen := m.playGen
	return tea.Tick(playEvery, func(time.Time) tea.Msg { return playMsg{gen} })
}

func (m *model) step(d int) {
	if m.grid == nil {
		return
	}
	m.hour = max(0, min(len(m.grid.Times)-1, m.hour+d))
	m.sync()
}

// setGrid keeps the hour on screen across a refresh; the first forecast
// opens at the current hour.
func (m *model) setGrid(g *weather.Grid) {
	at := time.Now()
	if m.grid != nil && m.hour < len(m.grid.Times) {
		at = m.grid.Times[m.hour]
	}
	m.grid = g
	m.hour = g.Hour(at)
	m.sync()
}

func (m *model) value(v weather.Var, p weather.LatLon) float64 {
	if m.grid == nil {
		return math.NaN()
	}
	return m.grid.At(v, m.hour, p.Lat, p.Lon)
}

func (m *model) paint(p widget.LatLon) int {
	ll := weather.LatLon(p)
	if m.layer == precipLayer {
		return precipSlot(m.value(weather.Precip, ll), m.value(weather.Snow, ll))
	}
	in := info[m.layer]
	return in.scale.Slot(m.value(in.v, ll))
}

func (m *model) arrow(p widget.LatLon) (float64, bool, bool) {
	if m.grid == nil {
		return 0, false, false
	}
	speed, to := m.grid.Wind(m.hour, p.Lat, p.Lon)
	if math.IsNaN(speed) || math.IsNaN(to) || speed < 0.5 {
		return 0, false, false
	}
	return to, speed >= 10, true
}

func (m *model) selectTown(i int) {
	m.town = i
	m.sel, m.selName = weather.Towns[i].LatLon, weather.Towns[i].Name
	m.towns.Select(m.listPos(i))
	m.sync()
}

// listPos is where the town at i in weather.Towns sits in the towns list.
func (m *model) listPos(i int) int {
	if p := slices.Index(m.towns.Items, i); p >= 0 {
		return p
	}
	return 0
}

// nextTown moves d towns along the list, as it is read, wrapping round.
func (m *model) nextTown(d int) {
	items := m.towns.Items
	n := len(items)
	if n == 0 {
		return
	}
	pos := 0
	if m.town >= 0 {
		pos = m.listPos(m.town)
	}
	m.selectTown(items[((pos+d)%n+n)%n])
}

func (m *model) note(p widget.Place) string { return m.noteAt(weather.LatLon(p.LatLon)) }

// noteAt is a point's value in the layer shown, short enough to sit beside
// a town's name.
func (m *model) noteAt(p weather.LatLon) string {
	v := m.value(info[m.layer].v, p) * factorFor(m.layer, m.kmh)
	switch {
	case math.IsNaN(v):
		return ""
	case m.layer == tempLayer:
		return fmt.Sprintf("%.0f°", v)
	case m.layer == precipLayer && v < 0.1:
		return ""
	case m.layer == precipLayer:
		return fmt.Sprintf("%.1f", v)
	case m.layer == cloudLayer:
		return fmt.Sprintf("%.0f%%", v)
	}
	return fmt.Sprintf("%.0f", v)
}

// sync puts the model's state into the components.
func (m *model) sync() {
	in := info[m.layer]
	v := m.view
	sel := widget.LatLon(m.sel)
	v.Selected = &sel
	v.Labels = m.labels < 2
	v.Note = nil
	if m.labels == 0 {
		v.Note = m.note
	}
	v.Arrow = nil
	if m.arrows || isWind(m.layer) {
		v.Arrow = m.arrow
	}
	v.Key = fmt.Sprintf("%p %d %d %t %d %v %t", m.grid, m.hour, m.layer, v.Arrow != nil, m.labels, m.sel, m.kmh)
	st := m.strip
	if m.grid == nil {
		v.Caption = in.name + " · no forecast yet"
		v.Notice = &widget.Notice{Level: widget.Info, Text: "Fetching the forecast from Open-Meteo…"}
		if m.err != nil {
			v.Notice = &widget.Notice{Level: widget.Error, Text: "No forecast: " + m.err.Error(), Detail: "r tries again"}
		}
		st.Values, st.Count, st.Message, st.caption = nil, 72, "No forecast yet", "Hours"
		return
	}
	g := m.grid
	v.Notice = nil
	play := ""
	if m.playing {
		play = "▶ "
	}
	v.Caption = fmt.Sprintf("%s%s · %s%s · updated %s", play, in.name,
		g.Times[m.hour].Local().Format("Mon 2 Jan 15:04"), m.fromNow(), g.Fetched.Local().Format("15:04"))
	st.Cursor, st.Now, st.Message = m.hour, g.Hour(time.Now()), ""
	st.caption = fmt.Sprintf("%s at %s, %s", in.name, m.where(), unitFor(m.layer, m.kmh))
	if key := fmt.Sprintf("%p %d %v %t", g, m.layer, m.sel, m.kmh); key != m.series {
		m.series = key
		vals := make([]float64, len(g.Times))
		for i := range g.Times {
			vals[i] = g.At(in.v, i, m.sel.Lat, m.sel.Lon)
		}
		st.show(in, scaleFor(m.layer, m.kmh), factorFor(m.layer, m.kmh), g.Times, vals)
	}
}

func (m *model) fromNow() string {
	d := m.hour - m.grid.Hour(time.Now())
	switch {
	case d == 0:
		return " (now)"
	case d > 0:
		return fmt.Sprintf(" (+%d h)", d)
	}
	return fmt.Sprintf(" (−%d h)", -d)
}

func (m *model) where() string {
	if m.selName != "" {
		return m.selName
	}
	return latLon(m.sel)
}

func latLon(p weather.LatLon) string { return fmt.Sprintf("%.2f°N %.2f°E", p.Lat, p.Lon) }

// line is the status bar's own text: what is under the pointer, else how
// the forecast stands. Fetching and failing with no forecast at all are the
// map's notice.
func (m *model) line() string {
	switch {
	case m.hover != nil && m.grid != nil:
		return m.describe(*m.hover)
	case m.loading && m.grid != nil:
		return "Refreshing the forecast…"
	}
	return ""
}

func (m *model) describe(p weather.LatLon) string {
	parts := []string{latLon(p)}
	if i, km := weather.NearestTown(p); km < 25 {
		parts[0] += fmt.Sprintf(" (%.0f km from %s)", km, weather.Towns[i].Name)
	}
	if t := m.value(weather.Temp, p); !math.IsNaN(t) {
		parts = append(parts, fmt.Sprintf("%.1f °C", t))
	}
	mm, cm := m.value(weather.Precip, p), m.value(weather.Snow, p)
	switch {
	case math.IsNaN(mm):
	case mm < 0.1:
		parts = append(parts, "dry")
	case weather.SnowShare(cm, mm):
		parts = append(parts, fmt.Sprintf("snow %.1f mm/h", mm))
	default:
		parts = append(parts, fmt.Sprintf("rain %.1f mm/h", mm))
	}
	f, unit := factorFor(windLayer, m.kmh), unitFor(windLayer, m.kmh)
	switch speed, to := m.grid.Wind(m.hour, p.Lat, p.Lon); {
	case math.IsNaN(speed):
	case math.IsNaN(to):
		parts = append(parts, fmt.Sprintf("wind %.0f %s, variable", speed*f, unit))
	default:
		parts = append(parts, fmt.Sprintf("wind %.0f %s from %s", speed*f, unit, compassPoint(to+180)))
	}
	if g := m.value(weather.Gusts, p); !math.IsNaN(g) {
		parts = append(parts, fmt.Sprintf("gusts %.0f %s", g*f, unit))
	}
	return strings.Join(parts, " · ")
}
