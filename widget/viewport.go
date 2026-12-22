package widget

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// Viewport shows text wrapped to its width and scrolls it while focused.
// Marked lines show in the scrollbar, and Jump scrolls to them.
type Viewport struct {
	content string
	lines   []string
	starts  []int // the wrapped row each content line starts at
	marks   []int // content lines
	width   int
	off     int
	shown   int // rows the last Render had
	// cur is the mark Jump went to, shown with ▶, and jumped the offset it
	// left: while the view has not moved since, the next jump goes on from
	// cur, even where the end of the text stops the scrolling.
	cur, jumped int
	// Hang, if set, gives how far a line's wrapped rows are indented, so
	// code under a line-number gutter wraps under the code, not the numbers.
	Hang func(line string) int
	// Fill, if set, gives an escape that starts a background to carry each
	// row of a line out to the full width (a shaded diff line); "" for none.
	Fill func(line string) string
}

func (*Viewport) Focusable() bool { return true }

func (v *Viewport) Scroll() (offset, visible, total int) { return v.off, v.shown, len(v.lines) }

// SetContent replaces the text and scrolls back to the top; the same text
// again changes nothing, so a refresh does not lose the place.
func (v *Viewport) SetContent(s string) {
	if s == v.content {
		return
	}
	v.content, v.lines, v.off, v.marks, v.cur = s, nil, 0, nil, -1
}

// Replace changes the text keeping the scroll position, for content that grew
// in place.
func (v *Viewport) Replace(s string) {
	v.content, v.lines, v.cur = s, nil, -1
}

// SetMarks sets the content lines shown in the scrollbar and jumped to.
func (v *Viewport) SetMarks(lines []int) { v.marks = lines }

// Marks are the marked lines as wrapped rows, for the scrollbar.
func (v *Viewport) Marks() []int {
	var rows []int
	for _, m := range v.marks {
		if m < len(v.starts) {
			rows = append(rows, v.starts[m])
		}
	}
	return rows
}

// Top is the content line at the top of the view.
func (v *Viewport) Top() int {
	for i := len(v.starts) - 1; i >= 0; i-- {
		if v.starts[i] <= v.off {
			return i
		}
	}
	return 0
}

// Jump goes to the next mark (d 1) or the previous one (d -1), placing it a
// third of the way down so what leads into it shows too, and marks it with ▶.
// It gives the mark's index, and false when there is none that way.
func (v *Viewport) Jump(d int) (int, bool) {
	rows := v.Marks()
	lead := max(2, v.shown/3)
	next := -1
	if v.cur >= 0 && v.off == v.jumped {
		next = v.cur + d
	} else {
		anchor := v.off + lead
		for i, r := range rows {
			if d > 0 && r > anchor && next < 0 {
				next = i
			}
			if d < 0 && r < anchor {
				next = i
			}
		}
		if next < 0 {
			next = len(rows)
		}
	}
	if next < 0 || next >= len(rows) {
		return v.cur, false
	}
	v.cur = next
	v.off = max(0, min(rows[next]-lead, len(v.lines)-v.shown))
	v.jumped = v.off
	return next, true
}

// Current is the mark the last Jump went to, while the view has not moved
// since.
func (v *Viewport) Current() (int, bool) {
	if v.cur >= 0 && v.off == v.jumped && v.cur < len(v.marks) {
		return v.cur, true
	}
	return 0, false
}

func (v *Viewport) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if w, ok := msg.(tui.Wheel); ok {
		ctx.Stop()
		v.off += w.Delta
		return nil
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return nil
	}
	switch k.String() {
	case "down", "j":
		v.off++
	case "up", "k":
		v.off--
	case "space", "pgdown":
		v.off += 10
	case "b", "pgup":
		v.off -= 10
	case "home", "g":
		v.off = 0
	case "end", "G":
		v.off = len(v.lines)
	default:
		return nil
	}
	ctx.Stop()
	return nil
}

func (v *Viewport) Render(_ *tui.Ctx, w, h int) string {
	if v.lines == nil || v.width != w {
		v.lines, v.starts = nil, nil
		for l := range strings.SplitSeq(v.content, "\n") {
			v.starts = append(v.starts, len(v.lines))
			h := 0
			if v.Hang != nil {
				h = v.Hang(l)
			}
			var rows []string
			if h <= 0 || h >= w || ansi.StringWidth(l) <= w {
				rows = strings.Split(ansi.Wrap(l, w, ""), "\n")
			} else {
				rows = append(rows, ansi.Truncate(l, w, ""))
				pad := strings.Repeat(" ", h)
				rest := strings.TrimLeft(ansi.TruncateLeft(l, w, ""), " ")
				for r := range strings.SplitSeq(ansi.Hardwrap(rest, w-h, true), "\n") {
					rows = append(rows, pad+r)
				}
			}
			if v.Fill != nil {
				if fill := v.Fill(l); fill != "" {
					for i, r := range rows {
						rows[i] = r + fill + strings.Repeat(" ", max(0, w-ansi.StringWidth(r))) + "\x1b[m"
					}
				}
			}
			v.lines = append(v.lines, rows...)
		}
		v.width = w
	}
	v.shown = h
	v.off = max(0, min(v.off, len(v.lines)-h))
	rows := slices.Clone(v.lines[v.off:min(len(v.lines), v.off+h)])
	if marks := v.Marks(); v.cur >= 0 && v.cur < len(marks) {
		if r := marks[v.cur] - v.off; r >= 0 && r < len(rows) {
			rows[r] = "▶" + ansi.TruncateLeft(rows[r], 1, "")
		}
	}
	return strings.Join(rows, "\n")
}
