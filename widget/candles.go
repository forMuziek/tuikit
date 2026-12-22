package widget

import (
	"strings"

	"charm.land/lipgloss/v2"
)

type OHLC struct{ Open, High, Low, Close float64 }

// candleStep is the cells a candle takes: one for it, one gap.
const candleStep = 2

// candles draws Bars.OHLC as candlesticks, one per group of values (the
// first open, highest high, lowest low and last close): a body from open to
// close, green when it closed up and red when down, and a wick from low to
// high. A cell holds two levels, so bodies and wicks end on half cells:
// █ ▀ ▄ for body, │ ╵ ╷ for wick. Scaled to fit, like Fit.
func (b *Bars) candles(w, h int) string {
	n := len(b.OHLC)
	top, bottom := b.OHLC[0].High, b.OHLC[0].Low
	if b.Top != 0 || b.Bottom != 0 {
		top, bottom = max(top, b.Top), min(bottom, b.Bottom)
	}
	for _, c := range b.OHLC {
		top, bottom = max(top, c.High), min(bottom, c.Low)
	}
	if top <= bottom {
		top = bottom + 1
	}
	marked := append(append([]float64{}, b.Guides...), top, bottom)
	yw := 0
	for _, v := range marked {
		yw = max(yw, lipgloss.Width(b.yLabel(v)))
	}
	yw++
	avail := w - yw
	rows := h - 2
	if avail < 1 || rows < 1 {
		return ""
	}
	g := groupFor(n, max(1, avail/candleStep))
	b.group = g
	bars := (n + g - 1) / g
	sticks := make([]OHLC, bars)
	for i := range sticks {
		from, to := i*g, min(n, (i+1)*g)
		c := OHLC{b.OHLC[from].Open, b.OHLC[from].High, b.OHLC[from].Low, b.OHLC[to-1].Close}
		for _, x := range b.OHLC[from:to] {
			c.High, c.Low = max(c.High, x.High), min(c.Low, x.Low)
		}
		sticks[i] = c
	}
	colOf := func(k int) int { return k * avail / max(bars, (avail+candleStep-1)/candleStep) }
	levels := rows * 2
	level := func(v float64) int {
		return max(0, min(levels-1, int((v-bottom)/(top-bottom)*float64(levels-1)+0.5)))
	}
	grid := make([][]string, rows)
	for r := range grid {
		grid[r] = make([]string, avail)
	}
	for i, c := range sticks {
		x := colOf(i)
		if x >= avail {
			break
		}
		bLo, bHi := level(min(c.Open, c.Close)), level(max(c.Open, c.Close))
		wLo, wHi := level(c.Low), level(c.High)
		st := up
		if c.Close < c.Open {
			st = downStyle
		}
		for r := range rows {
			lo, hi := (rows-1-r)*2, (rows-1-r)*2+1 // the cell's lower and upper half
			in := func(l, a, z int) bool { return l >= a && l <= z }
			ch := ""
			switch ub, lb := in(hi, bLo, bHi), in(lo, bLo, bHi); {
			case ub && lb:
				ch = "█"
			case ub:
				ch = "▀"
			case lb:
				ch = "▄"
			default:
				switch uw, lw := in(hi, wLo, wHi), in(lo, wLo, wHi); {
				case uw && lw:
					ch = "│"
				case uw:
					ch = "╵"
				case lw:
					ch = "╷"
				}
			}
			if ch != "" {
				grid[r][x] = st.Render(ch)
			}
		}
	}
	rowLabel := make([]string, rows)
	guideRow := map[int]bool{}
	for k, v := range marked {
		if v < bottom || v > top {
			continue
		}
		r := rows - 1 - level(v)/2
		if rowLabel[r] == "" {
			rowLabel[r] = b.yLabel(v)
		}
		if k < len(b.Guides) {
			guideRow[r] = true
		}
	}
	marks := b.markCols(avail, g, bars, colOf)
	var out []string
	for r := range rows {
		var line strings.Builder
		yl := rowLabel[r]
		line.WriteString(strings.Repeat(" ", yw-1-lipgloss.Width(yl)) + placeholderStyle.Render(yl) + " ")
		for x, c := range grid[r] {
			switch {
			case c != "":
				line.WriteString(c)
			case marks[x]:
				line.WriteString(placeholderStyle.Render("┊"))
			case guideRow[r] && x%2 == 1:
				line.WriteString(placeholderStyle.Render("·"))
			default:
				line.WriteString(" ")
			}
		}
		out = append(out, line.String())
	}
	out = append(out, b.footer(yw, avail, bars, g, colOf)...)
	return strings.Join(out, "\n")
}

var (
	up        = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	downStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)
