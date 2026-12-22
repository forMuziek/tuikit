// Package widget holds reusable components for tui apps. Apps embed them and
// handle their own messages before delegating Update.
package widget

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// List shows one item per row with a cursor that scrolls into view.
type List[T any] struct {
	Items []T
	// Row draws an item in w cells; Line covers the usual text-left,
	// detail-right row.
	Row func(item T, w int) string
	// OnMove runs when the cursor lands on another item.
	OnMove func(ctx *tui.Ctx, item T) tea.Cmd
	// OnEnter runs on enter while the list is focused.
	OnEnter func(ctx *tui.Ctx, item T) tea.Cmd
	// Skip marks rows the cursor passes over, such as section headers.
	Skip func(item T) bool
	// Lines is how many lines each item's Row takes, joined by "\n"; 0 is 1.
	Lines  int
	i, off int
	shown  int // rows the last Render had
	// free: the wheel moved the view, which then need not show the cursor
	// until a key moves it.
	free bool
	// hover is one more than the line of the box under the pointer, 0 for
	// none; a line, not an item, so the highlight stays under the pointer
	// when the wheel moves the rows.
	hover int
}

func (*List[T]) Focusable() bool { return true }

func (l *List[T]) Index() int { return l.i }

func (l *List[T]) Scroll() (offset, visible, total int) { return l.off, l.shown, len(l.Items) }

func (l *List[T]) Selected() (T, bool) {
	if len(l.Items) == 0 {
		var zero T
		return zero, false
	}
	return l.Items[l.i], true
}

// SetItems replaces the items, keeping the cursor on the item same reports as
// equal to the old selection. A nil same puts the cursor back on the first row.
func (l *List[T]) SetItems(items []T, same func(a, b T) bool) {
	old, had := l.Selected()
	l.Items = items
	if same == nil || !had {
		l.i, l.off = 0, 0
	}
	l.free = false
	if same != nil && had {
		for i, it := range items {
			if same(old, it) {
				l.i = i
				break
			}
		}
	}
	l.i = max(0, min(l.i, len(items)-1))
	l.settle(1)
}

// Select puts the cursor on row i, or the nearest row it may rest on.
func (l *List[T]) Select(i int) {
	l.free = false
	l.i = max(0, min(i, len(l.Items)-1))
	l.settle(1)
}

// settle moves the cursor off skipped rows, in direction d first, then the
// other way at the end of the list.
func (l *List[T]) settle(d int) {
	if l.Skip == nil || len(l.Items) == 0 {
		return
	}
	for _, dir := range []int{d, -d} {
		for i := l.i; i >= 0 && i < len(l.Items); i += dir {
			if !l.Skip(l.Items[i]) {
				l.i = i
				return
			}
		}
	}
}

// RowAt is the item drawn at row y of the list, if any and not skipped.
func (l *List[T]) RowAt(y int) (int, bool) {
	if y < 0 {
		return 0, false
	}
	i := l.off + y/max(1, l.Lines)
	if i >= len(l.Items) || l.Skip != nil && l.Skip(l.Items[i]) {
		return 0, false
	}
	return i, true
}

// mouse selects the clicked row (a double click then acts as Enter) and
// scrolls on the wheel, focused or not.
func (l *List[T]) mouse(ctx *tui.Ctx, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tui.Click:
		i, ok := l.RowAt(m.Y)
		if !ok || m.Button != tea.MouseLeft && m.Button != tea.MouseRight {
			return nil, true
		}
		ctx.Stop()
		old := l.i
		l.i = i
		var cmds []tea.Cmd
		if i != old && l.OnMove != nil {
			cmds = append(cmds, l.OnMove(ctx, l.Items[i]))
		}
		if m.Count == 2 && m.Button == tea.MouseLeft {
			// As Enter, through the app, so whatever handles Enter in the
			// component built on the list does here too.
			cmds = append(cmds, func() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEnter} })
		}
		return tea.Batch(cmds...), true
	case tui.Wheel:
		ctx.Stop()
		l.off = max(0, min(l.off+m.Delta, len(l.Items)-max(1, l.shown)))
		l.free = true
		return nil, true
	case tui.Hover:
		l.Hover(ctx, m)
		return nil, true
	}
	return nil, false
}

// Hover moves the highlight under the pointer to line m.Y of the box, for
// a component that draws the list lower down to call with Y moved.
func (l *List[T]) Hover(ctx *tui.Ctx, m tui.Hover) {
	ctx.Stop()
	y := m.Y
	if _, ok := l.RowAt(y); m.Out || !ok {
		y = -1
	}
	if y != l.hoverLine() {
		l.hover = y + 1
		ctx.Changed()
	}
}

// hoverLine keeps the zero List without a hover.
func (l *List[T]) hoverLine() int { return l.hover - 1 }

// hovered is item i under the pointer, and not the selected one, whose
// reverse says more.
func (l *List[T]) hovered(i int) bool {
	y := l.hoverLine()
	return y >= 0 && i != l.i && i == l.off+y/max(1, l.Lines)
}

func (l *List[T]) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if cmd, ok := l.mouse(ctx, msg); ok {
		return cmd
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return nil
	}
	l.free = false
	old := l.i
	d := 1
	switch k.String() {
	case "enter":
		ctx.Stop()
		if it, ok := l.Selected(); ok && l.OnEnter != nil {
			return l.OnEnter(ctx, it)
		}
		return nil
	case "up", "k":
		l.i, d = l.i-1, -1
	case "down", "j":
		l.i++
	case "home", "g":
		l.i = 0
	case "end", "G":
		l.i, d = len(l.Items)-1, -1
	case "pgup":
		l.i, d = l.i-10, -1
	case "pgdown":
		l.i += 10
	default:
		return nil
	}
	ctx.Stop()
	l.i = max(0, min(l.i, len(l.Items)-1))
	l.settle(d)
	if l.i != old && l.OnMove != nil {
		return l.OnMove(ctx, l.Items[l.i])
	}
	return nil
}

func (l *List[T]) Render(ctx *tui.Ctx, w, h int) string {
	n, per := len(l.Items), max(1, l.Lines)
	fit := max(1, h/per)
	l.shown = fit
	if !l.free && l.i < l.off {
		l.off = l.i
	}
	if !l.free && l.i >= l.off+fit {
		l.off = l.i - fit + 1
	}
	l.off = max(0, min(l.off, n-fit))
	lines := make([]string, 0, h)
	for i := l.off; i < min(n, l.off+fit); i++ {
		row := strings.Split(l.Row(l.Items[i], w), "\n")
		for len(row) < per {
			row = append(row, "")
		}
		for _, line := range row[:per] {
			line = ansi.Truncate(line, w, "")
			switch {
			case i == l.i:
				line = selected(line + strings.Repeat(" ", max(0, w-lipgloss.Width(line))))
			case l.hovered(i):
				line = Hovered(ctx, line+strings.Repeat(" ", max(0, w-lipgloss.Width(line))))
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// Hovered draws a line as a list draws the row under the pointer: on the
// theme's background lightened (or darkened) a little, kept on after each
// reset inside it as selected does.
func Hovered(ctx *tui.Ctx, line string) string {
	bg := ctx.HoverSGR()
	line = strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+bg)
	line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+bg)
	return bg + line + "\x1b[m"
}

// selected reverses a row. Styled spans inside it end in a full reset, which
// would end the reverse too, so it is switched back on after each one. Faint
// is dropped: reversed, it turns into dim patches in the bar.
func selected(line string) string {
	const reverse = "\x1b[7m"
	line = strings.ReplaceAll(line, "\x1b[2m", "")
	line = strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+reverse)
	line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+reverse)
	return reverse + line + "\x1b[m"
}

// Line puts text on the left and detail on the right of w cells, truncating
// text to make room.
func Line(text, detail string, w int) string {
	dw := lipgloss.Width(detail)
	if dw > 0 {
		dw++
	}
	text = ansi.Truncate(text, max(0, w-dw), "…")
	return text + strings.Repeat(" ", max(0, w-lipgloss.Width(text)-lipgloss.Width(detail))) + detail
}

// Selected draws a line as a list draws its cursor's row: reversed.
func Selected(line string) string { return selected(line) }
