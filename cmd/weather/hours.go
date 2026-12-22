package main

import (
	"math"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/weather"
	"tui/widget"
)

// hours is the strip under the map: the selected point's value hour by hour
// in the layer's colours, the cursor on the hour the map shows. A click or a
// drag picks an hour.
type hours struct {
	widget.Bars
	caption string
}

func (s *hours) Title() string { return s.caption }

func (s *hours) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Click:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		ctx.Stop()
		return s.pick(ctx, msg.X)
	case tui.Drag:
		return s.pick(ctx, msg.X)
	}
	return s.Bars.Update(ctx, msg)
}

func (s *hours) pick(ctx *tui.Ctx, x int) tea.Cmd {
	i, ok := s.IndexAt(x)
	if !ok || i == s.Cursor || s.OnMove == nil {
		return nil
	}
	s.Cursor = i
	return s.OnMove(ctx, i)
}

// show sets the series for a layer, its values multiplied by factor into the
// units scale is in. Bars has no gaps, so a missing hour is drawn as 0.
func (s *hours) show(in layerInfo, scale widget.Scale, factor float64, times []time.Time, vals []float64) {
	for i, v := range vals {
		vals[i] = v * factor
		if math.IsNaN(v) {
			vals[i] = 0
		}
	}
	s.Values = vals
	s.Fit, s.Fill = !in.fromZero, in.v == weather.Precip
	s.Colour = func(v float64) string {
		if slot := scale.Slot(v); slot >= 0 {
			return strconv.Itoa(slot)
		}
		return "8"
	}
	digits := 0
	if in.v == weather.Precip {
		digits = 1
	}
	s.YLabel = func(v float64) string { return strconv.FormatFloat(v, 'f', digits, 64) }
	s.Label = func(i int) string {
		switch t := times[i].Local(); {
		case t.Hour() == 0:
			return t.Format("Mon")
		case t.Hour()%6 == 0:
			return t.Format("15")
		}
		return ""
	}
}
