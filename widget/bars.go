package widget

import (
	"math"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
)

// Bars is a step line of values with a cursor, filling the width it gets:
// Braille dots, two per column and four per row, each column in the
// palette slot Colour picks for its values. Past two values per column,
// neighbours are averaged in groups of 2, 4, 8, 12 or 24 so time series stay
// on whole hours. Left and right move the cursor; at either end the key is
// left for the app.
type Bars struct {
	Values []float64
	// Colour gives a palette slot ("2", "196") for a value; nil draws plain.
	Colour func(v float64) string
	// Label gives the x-axis text under value i, or "" for none; labels
	// that would touch the previous one are left out.
	Label func(i int) string
	// YLabel writes the scale's numbers; the default is %.2f.
	YLabel func(v float64) string
	// Top and Bottom are the values at the chart's top and bottom edges,
	// widened to fit the values. Several charts given the same compare.
	Top, Bottom float64
	// Fit scales from Bottom (or the lowest value) instead of from zero:
	// prices, whose changes a scale from zero would flatten.
	Fit bool
	// Fill draws each value as a bar from zero instead of a line through
	// them: changes, up or down.
	Fill bool
	// Marks are value indexes marked by faint vertical lines, such as a
	// market's opening and closing.
	Marks []int
	// OHLC, when set, draws candles instead (see candles.go); Values are
	// then the closes, for the cursor and grouping.
	OHLC []OHLC
	// Guides are values marked by faint dotted lines and labelled on the
	// axis; zero is one whenever the scale goes below it.
	Guides []float64
	// Cursor and Now are value indexes: Now gets a dot under its bar, the
	// cursor a triangle. Now is -1 for none.
	Cursor int
	Now    int
	OnMove func(ctx *tui.Ctx, i int) tea.Cmd
	// Message is written across the middle of the chart. With no Values,
	// the chart is drawn empty for Count values (scale, guides, x-axis), so
	// a day without data looks like one with.
	Message string
	Count   int
	group   int
	// The last render's layout, for IndexAt.
	yw, nbars int
	colOf     func(int) int
}

// IndexAt is the value under column x of the box at the last render: the
// first of its group.
func (b *Bars) IndexAt(x int) (int, bool) {
	if b.colOf == nil || len(b.Values) == 0 || x < b.yw {
		return 0, false
	}
	x -= b.yw
	for i := b.nbars - 1; i >= 0; i-- {
		if b.colOf(i) <= x {
			return min(len(b.Values)-1, i*max(1, b.group)), true
		}
	}
	return 0, false
}

func (*Bars) Focusable() bool { return true }

// Group is how many values one bar stood for at the last render.
func (b *Bars) Group() int { return max(1, b.group) }

func (b *Bars) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() || len(b.Values) == 0 {
		return nil
	}
	g, n := max(1, b.group), len(b.Values)
	to := b.Cursor
	switch k.String() {
	case "left", "h":
		to = b.Cursor/g*g - g
	case "right", "l":
		to = b.Cursor/g*g + g
	case "home":
		to = 0
	case "end":
		to = (n - 1) / g * g
	default:
		return nil
	}
	if to < 0 || to >= n {
		return nil
	}
	ctx.Stop()
	if to == b.Cursor {
		return nil
	}
	b.Cursor = to
	if b.OnMove != nil {
		return b.OnMove(ctx, to)
	}
	return nil
}

func (b *Bars) yLabel(v float64) string {
	if b.YLabel != nil {
		return b.YLabel(v)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// groupFor is the smallest grouping that fits n values into width columns.
func groupFor(n, width int) int {
	for _, g := range []int{1, 2, 4, 8, 12, 24, 48, 96} {
		if (n+g-1)/g <= width {
			return g
		}
	}
	return (n + width - 1) / max(1, width)
}

func (b *Bars) Render(_ *tui.Ctx, w, h int) string {
	n := len(b.Values)
	if n == 0 {
		n = b.Count
	}
	if n == 0 || h < 3 {
		return ""
	}
	if len(b.OHLC) > 0 && len(b.OHLC) == len(b.Values) {
		return b.candles(w, h)
	}
	top, bottom := b.Top, min(0, b.Bottom)
	if b.Fit && len(b.Values) > 0 {
		top, bottom = b.Values[0], b.Values[0]
		if b.Top != 0 || b.Bottom != 0 {
			top, bottom = max(top, b.Top), min(bottom, b.Bottom)
		}
	}
	for _, v := range b.Values {
		top, bottom = max(top, v), min(bottom, v)
	}
	if top <= bottom {
		top = bottom + 1
	}
	// Labelled, first come first served per row: the guides, zero, the top,
	// and this chart's lowest value when negative. Room below zero kept for
	// other charts or for later is left unlabelled, so it reads as no price.
	guides := slices.Clone(b.Guides)
	if bottom < 0 && top > 0 {
		guides = append(guides, 0)
	}
	marked := append(slices.Clone(guides), top, 0)
	if b.Fit {
		marked = append(slices.Clone(guides), top, bottom)
	} else if low := slices.Min(append([]float64{0}, b.Values...)); low < 0 {
		marked = append(marked, low)
	}
	yw := 0
	for _, v := range marked {
		yw = max(yw, lipgloss.Width(b.yLabel(v)))
	}
	yw++
	avail := w - yw
	if avail < 1 {
		return ""
	}
	units := 2 * avail // dot columns
	g := groupFor(n, units)
	b.group = g
	bars := (n + g - 1) / g
	var vals []float64
	for i := range bars {
		if len(b.Values) == 0 {
			break
		}
		vals = append(vals, 0)
		sum, cnt := 0.0, 0
		for j := i * g; j < min(len(b.Values), (i+1)*g); j++ {
			sum += b.Values[j]
			cnt++
		}
		vals[i] = sum / float64(cnt)
	}
	rows := h - 2
	type cell struct {
		bit rune // Braille dots
		sum float64
		cnt int
	}
	grid := make([][]cell, rows)
	for r := range grid {
		grid[r] = make([]cell, avail)
	}
	// colOf is the column where value k starts: values share the width.
	colOf := func(k int) int { return (k*units + bars - 1) / bars / 2 }
	levels := rows * 4
	level := func(v float64) int { return int(math.Round((v - bottom) / (top - bottom) * float64(levels-1))) }
	dot := func(d, l int) (r, x int, bit rune) {
		return rows - 1 - l/4, d / 2, [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}[d%2][3-l%4]
	}
	prev := -1
	for d := range units {
		if len(vals) == 0 {
			break
		}
		v := vals[d*bars/units]
		lv := level(v)
		lo, hi := lv, lv
		switch {
		case b.Fill:
			z := max(0, min(levels-1, level(0)))
			lo, hi = min(lv, z), max(lv, z)
		case prev >= 0:
			lo, hi = min(lv, prev), max(lv, prev)
		}
		prev = lv
		x := d / 2
		for l := lo; l <= hi; l++ {
			r, x, bit := dot(d, l)
			grid[r][x].bit |= bit
		}
		for r := range rows {
			if grid[r][x].bit != 0 {
				grid[r][x].sum += v
				grid[r][x].cnt++
			}
		}
	}
	// Guides: a dot every fourth dot column, in cells the line leaves empty.
	guide := make([][]rune, rows)
	for r := range guide {
		guide[r] = make([]rune, avail)
	}
	for _, v := range guides {
		if v < bottom || v > top {
			continue
		}
		for d := 0; d < units; d += 4 {
			r, x, bit := dot(d, level(v))
			guide[r][x] |= bit
		}
	}
	rowLabel := make([]string, rows)
	for _, v := range marked {
		if v < bottom || v > top {
			continue
		}
		if r, _, _ := dot(0, level(v)); rowLabel[r] == "" {
			rowLabel[r] = b.yLabel(v)
		}
	}
	markX := b.markCols(avail, g, bars, colOf)
	msg := []rune(b.Message)
	if len(msg) > avail {
		msg = append(msg[:max(0, avail-1)], '…')
	}
	msgRow, msgAt := (rows-1)/2, (avail-len(msg))/2
	var out []string
	for r := range rows {
		var line strings.Builder
		yl := rowLabel[r]
		line.WriteString(strings.Repeat(" ", yw-1-lipgloss.Width(yl)) + placeholderStyle.Render(yl) + " ")
		for x, c := range grid[r] {
			ch := string(0x2800 + c.bit)
			switch {
			case len(msg) > 0 && r == msgRow && x >= msgAt-1 && x <= msgAt+len(msg):
				if x >= msgAt && x < msgAt+len(msg) {
					line.WriteRune(msg[x-msgAt])
				} else {
					line.WriteString(" ")
				}
			case c.bit == 0 && markX[x]:
				line.WriteString(placeholderStyle.Render("┊"))
			case c.bit == 0 && guide[r][x] != 0:
				line.WriteString(placeholderStyle.Render(string(0x2800 + guide[r][x])))
			case c.bit == 0:
				line.WriteString(" ")
			case b.Colour != nil:
				line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(b.Colour(c.sum / float64(c.cnt)))).Render(ch))
			default:
				line.WriteString(ch)
			}
		}
		out = append(out, line.String())
	}
	out = append(out, b.footer(yw, avail, bars, g, colOf)...)
	return strings.Join(out, "\n")
}

// markCols says which columns Marks fall in.
func (b *Bars) markCols(avail, g, bars int, colOf func(int) int) map[int]bool {
	out := map[int]bool{}
	for _, m := range b.Marks {
		if i := m / g; m >= 0 && i < bars && colOf(i) < avail {
			out[colOf(i)] = true
		}
	}
	return out
}

// footer is the line marking the cursor and now under the bars, and the
// x-axis labels.
func (b *Bars) footer(yw, avail, bars, g int, colOf func(int) int) []string {
	b.yw, b.nbars, b.colOf = yw, bars, colOf
	marks := []rune(strings.Repeat(" ", avail))
	if i := b.Now / g; b.Now >= 0 && i < bars && colOf(i) < avail {
		marks[colOf(i)] = '•'
	}
	if i := b.Cursor / g; len(b.Values) > 0 && i < bars && colOf(i) < avail {
		marks[colOf(i)] = '▲'
	}
	axis := []rune(strings.Repeat(" ", avail))
	next := 0
	if b.Label != nil {
		for i := range bars {
			l := []rune(b.Label(i * g))
			pos := colOf(i)
			if len(l) == 0 || pos < next || pos+len(l) > len(axis) {
				continue
			}
			copy(axis[pos:], l)
			next = pos + len(l) + 1
		}
	}
	return []string{strings.Repeat(" ", yw) + string(marks), strings.Repeat(" ", yw) + placeholderStyle.Render(string(axis))}
}
