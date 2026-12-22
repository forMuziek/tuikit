package main

import (
	"fmt"
	"math"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/weather"
	"tui/widget"
)

// townList is the towns, each an index into weather.Towns, under a column
// header that stays put while they scroll.
type townList struct {
	*widget.List[int]
	m *model
}

func (t *townList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Click:
		msg.Y--
		return t.List.Update(ctx, msg)
	case tui.Hover:
		msg.Y--
		t.List.Hover(ctx, msg)
		return nil
	}
	return t.List.Update(ctx, msg)
}

func (t *townList) Render(ctx *tui.Ctx, w, h int) string {
	if h < 2 {
		return t.List.Render(ctx, w, h)
	}
	return t.m.townHeader(w) + "\n" + t.List.Render(ctx, w, h-1)
}

// The towns list keeps the same columns on every layer, so a row reads the
// same way whatever the map shows; the layer's own column is bold.
const nameW = 11

var townCols = [...]struct {
	head  string
	w     int
	layer layer
}{
	{"°C", 4, tempLayer},
	{"mm", 5, precipLayer},
	{"m/s", 5, windLayer},
	{"cloud", 5, cloudLayer},
}

// townOrder is the towns by name. weather.Towns is in order of size, which
// the map's labels need; a list is read by name, and its rows must not move
// while the hours play.
func townOrder() []int {
	order := make([]int, len(weather.Towns))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return strings.Compare(sortKey(weather.Towns[a].Name), sortKey(weather.Towns[b].Name))
	})
	return order
}

var plainLetters = strings.NewReplacer(
	"ā", "a", "č", "c", "ē", "e", "ģ", "g", "ī", "i", "ķ", "k", "ļ", "l", "ņ", "n", "š", "s", "ū", "u", "ž", "z",
	"Ā", "A", "Č", "C", "Ē", "E", "Ģ", "G", "Ī", "I", "Ķ", "K", "Ļ", "L", "Ņ", "N", "Š", "S", "Ū", "U", "Ž", "Z",
)

// sortKey puts Latvian letters beside their plain ones: byte order would put
// Ēdole after Zilupe.
func sortKey(name string) string { return strings.ToLower(plainLetters.Replace(name)) }

// colLayer is the layer a column shows: the wind column shows gusts while
// the map does, so the map's layer always has its column.
func (m *model) colLayer(l layer) layer {
	if l == windLayer && m.layer == gustsLayer {
		return gustsLayer
	}
	return l
}

func (m *model) townHeader(w int) string {
	line := strings.Repeat(" ", nameW)
	for _, c := range townCols {
		head := c.head
		switch m.colLayer(c.layer) {
		case gustsLayer:
			head = "gust"
		case windLayer:
			head = unitFor(windLayer, m.kmh)
		}
		line += " " + pad(head, c.w)
	}
	return faint.Render(ansi.Truncate(line, w, ""))
}

func pad(s string, w int) string {
	return strings.Repeat(" ", max(0, w-lipgloss.Width(s))) + s
}

func (m *model) townRow(i, w int) string {
	t := weather.Towns[i]
	name := ansi.Truncate(t.Name, nameW, "…")
	line := name + strings.Repeat(" ", max(0, nameW-lipgloss.Width(name)))
	if m.grid == nil {
		return ansi.Truncate(line, w, "")
	}
	for _, c := range townCols {
		l := m.colLayer(c.layer)
		text, dim := m.townValue(l, t.LatLon)
		cell := pad(text, c.w)
		switch {
		case dim:
			cell = faint.Render(cell)
		case l == m.layer:
			cell = bold.Render(cell)
		}
		line += " " + cell
	}
	return ansi.Truncate(line, w, "")
}

// townValue is a town's value in a layer's column, and whether it is the
// nothing-to-see kind, drawn faint.
func (m *model) townValue(l layer, p weather.LatLon) (string, bool) {
	switch l {
	case tempLayer:
		if v := m.value(weather.Temp, p); !math.IsNaN(v) {
			return fmt.Sprintf("%+.0f", v), false
		}
	case precipLayer:
		v := m.value(weather.Precip, p)
		switch {
		case math.IsNaN(v):
		case v < 0.1:
			return "·", true
		default:
			return fmt.Sprintf("%.1f", v), false
		}
	case windLayer, gustsLayer:
		speed, to := m.grid.Wind(m.hour, p.Lat, p.Lon)
		v := speed
		if l == gustsLayer {
			v = m.value(weather.Gusts, p)
		}
		v *= factorFor(l, m.kmh)
		switch {
		case math.IsNaN(v):
		case math.IsNaN(to):
			return fmt.Sprintf("~ %.0f", v), false
		default:
			return widget.Arrow(to, speed >= 10) + " " + fmt.Sprintf("%.0f", v), false
		}
	case cloudLayer:
		if v := m.value(weather.Cloud, p); !math.IsNaN(v) {
			return fmt.Sprintf("%.0f%%", v), false
		}
	}
	return "–", true
}
