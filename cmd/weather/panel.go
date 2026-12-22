package main

import (
	"fmt"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/weather"
)

var (
	bold  = lipgloss.NewStyle().Bold(true)
	faint = lipgloss.NewStyle().Faint(true)
)

// legend is the layer's colour scale on one line above the hour strip, out of
// the side column so it stays when that is hidden.
type legend struct{ m *model }

func (*legend) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

func (l *legend) Title() string {
	return info[l.m.layer].name + ", " + unitFor(l.m.layer, l.m.kmh)
}

func (l *legend) Render(_ *tui.Ctx, w, _ int) string {
	m := l.m
	if m.layer != precipLayer {
		return scaleFor(m.layer, m.kmh).Bar(w)
	}
	const rainLabel, snowLabel = "rain ", "   snow "
	room := w - len(rainLabel) - len(snowLabel)
	rw := room * len(rainScale) / (len(rainScale) + len(snowScale))
	return faint.Render(rainLabel) + rainScale.Bar(rw) + faint.Render(snowLabel) + snowScale.Bar(room-rw)
}

// panel is the side column's top: the selected point's weather at the hour
// shown. It stays on the selected point; what is under the pointer goes to
// the status bar.
type panel struct{ m *model }

func (*panel) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

// Measure is the panel's height in the side column, border and padding
// included, which the layout leaves to the component.
func (p *panel) Measure(maxW, _ int) (int, int) {
	return maxW, strings.Count(p.Render(nil, maxW-4, 0), "\n") + 3
}

func (p *panel) Render(_ *tui.Ctx, w, _ int) string {
	m := p.m
	out := []string{bold.Render(m.where())}
	if m.selName != "" {
		out = append(out, faint.Render(latLon(m.sel)))
	}
	if m.grid == nil {
		return strings.Join(append(out, "", faint.Render("No forecast yet")), "\n")
	}
	g, s := m.grid, m.sel
	out = append(out, g.Times[m.hour].Local().Format("Mon 2 Jan 15:04")+m.fromNow(), "")
	row := func(label, value string) {
		out = append(out, ansi.Truncate(fmt.Sprintf("%-14s%s", label, value), w, "…"))
	}
	num := func(v float64, format string) string {
		if math.IsNaN(v) {
			return "–"
		}
		return fmt.Sprintf(format, v)
	}
	if code := g.WeatherCode(m.hour, s.Lat, s.Lon); code >= 0 {
		row("Conditions", weather.WMOText(code))
	}
	row("Temperature", num(g.At(weather.Temp, m.hour, s.Lat, s.Lon), "%.1f °C"))
	mm, cm := g.At(weather.Precip, m.hour, s.Lat, s.Lon), g.At(weather.Snow, m.hour, s.Lat, s.Lon)
	row("Precipitation", num(mm, "%.1f mm"))
	if cm >= 0.05 {
		row("  as snow", num(cm, "%.1f cm"))
	}
	f, unit := factorFor(windLayer, m.kmh), unitFor(windLayer, m.kmh)
	speed, to := g.Wind(m.hour, s.Lat, s.Lon)
	wind := num(speed*f, "%.0f "+unit)
	if !math.IsNaN(to) {
		wind += " from " + compassPoint(to+180)
	}
	row("Wind", wind)
	row("Gusts", num(g.At(weather.Gusts, m.hour, s.Lat, s.Lon)*f, "%.0f "+unit))
	row("Cloud cover", num(g.At(weather.Cloud, m.hour, s.Lat, s.Lon), "%.0f %%"))
	row("Humidity", num(g.At(weather.Humidity, m.hour, s.Lat, s.Lon), "%.0f %%"))
	row("Pressure", num(g.At(weather.Pressure, m.hour, s.Lat, s.Lon), "%.0f hPa"))
	status := "Open-Meteo, updated " + g.Fetched.Local().Format("15:04")
	if m.loading {
		status += " · fetching…"
	}
	out = append(out, "", faint.Render(status))
	return strings.Join(out, "\n")
}
