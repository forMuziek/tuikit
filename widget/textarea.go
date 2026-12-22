package widget

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// TextArea is a multi-line text field with the same editing keys as Input.
// Enter breaks the line; ctrl+s submits and esc cancels, since terminals
// cannot be relied on to tell ctrl+enter from enter. Lines are not wrapped:
// the cursor's line scrolls sideways, the others are cut.
type TextArea struct {
	Placeholder string
	// Language, if set, is a file name whose extension picks the syntax
	// highlighting (".sql").
	Language  string
	OnSubmit  func(ctx *tui.Ctx, value string) tea.Cmd
	OnCancel  func(ctx *tui.Ctx) tea.Cmd
	lines     [][]rune
	row, col  int
	top, left int
	// mark is a span shown underlined and bold (an error's place) until
	// the text changes.
	mark struct{ row, col, n int }
}

// markStyle has no colour, so it reads on any theme and over the syntax
// colours it replaces.
var markStyle = lipgloss.NewStyle().Underline(true).Bold(true)

// Mark underlines n characters from column col of line row, until the text
// is edited or replaced. n 0 clears it.
func (t *TextArea) Mark(row, col, n int) {
	t.mark.row, t.mark.col, t.mark.n = row, col, n
}

// Marked says what Mark set, n 0 when nothing is marked.
func (t *TextArea) Marked() (row, col, n int) { return t.mark.row, t.mark.col, t.mark.n }

func (*TextArea) Focusable() bool { return true }

func (t *TextArea) Value() string {
	out := make([]string, len(t.lines))
	for i, l := range t.lines {
		out[i] = string(l)
	}
	return strings.Join(out, "\n")
}

// SetValue replaces the text and puts the cursor at its end.
func (t *TextArea) SetValue(s string) {
	t.lines = nil
	for l := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		t.lines = append(t.lines, []rune(l))
	}
	t.row = len(t.lines) - 1
	t.col = len(t.lines[t.row])
	t.top, t.left = 0, 0
	t.mark.n = 0
}

// Cursor is the cursor's line and column, from 0.
func (t *TextArea) Cursor() (row, col int) { return t.row, t.col }

func (t *TextArea) insert(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", "    ")
	for i, part := range strings.Split(s, "\n") {
		if i > 0 {
			t.newline()
		}
		r := []rune(part)
		line := t.lines[t.row]
		line = append(line[:t.col], append(r, line[t.col:]...)...)
		t.lines[t.row] = line
		t.col += len(r)
	}
}

func (t *TextArea) newline() {
	line := t.lines[t.row]
	rest := append([]rune(nil), line[t.col:]...)
	t.lines[t.row] = line[:t.col]
	t.lines = append(t.lines[:t.row+1], append([][]rune{rest}, t.lines[t.row+1:]...)...)
	t.row, t.col = t.row+1, 0
}

func (t *TextArea) backspace() {
	switch {
	case t.col > 0:
		line := t.lines[t.row]
		t.lines[t.row] = append(line[:t.col-1], line[t.col:]...)
		t.col--
	case t.row > 0:
		prev := t.lines[t.row-1]
		t.col = len(prev)
		t.lines[t.row-1] = append(prev, t.lines[t.row]...)
		t.lines = append(t.lines[:t.row], t.lines[t.row+1:]...)
		t.row--
	}
}

func (t *TextArea) delete() {
	line := t.lines[t.row]
	switch {
	case t.col < len(line):
		t.lines[t.row] = append(line[:t.col], line[t.col+1:]...)
	case t.row < len(t.lines)-1:
		t.lines[t.row] = append(line, t.lines[t.row+1]...)
		t.lines = append(t.lines[:t.row+1], t.lines[t.row+2:]...)
	}
}

func (t *TextArea) wordLeft() int {
	line, i := t.lines[t.row], t.col
	for i > 0 && unicode.IsSpace(line[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(line[i-1]) {
		i--
	}
	return i
}

func (t *TextArea) wordRight() int {
	line, i := t.lines[t.row], t.col
	for i < len(line) && unicode.IsSpace(line[i]) {
		i++
	}
	for i < len(line) && !unicode.IsSpace(line[i]) {
		i++
	}
	return i
}

func (t *TextArea) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if !ctx.Focused() {
		return nil
	}
	if t.lines == nil {
		t.SetValue("")
	}
	switch m := msg.(type) {
	case tui.Click:
		ctx.Stop()
		t.row = max(0, min(len(t.lines)-1, t.top+m.Y))
		t.col = max(0, min(len(t.lines[t.row]), t.left+m.X))
		return nil
	case tea.PasteMsg:
		t.insert(m.Content)
		t.mark.n = 0
		return nil
	case tea.KeyPressMsg:
		if t.mark.n > 0 {
			before := t.Value()
			defer func() {
				if t.Value() != before {
					t.mark.n = 0
				}
			}()
		}
		line := t.lines[t.row]
		switch m.String() {
		case "ctrl+s":
			ctx.Stop()
			if t.OnSubmit != nil {
				return t.OnSubmit(ctx, t.Value())
			}
			return nil
		case "esc":
			ctx.Stop()
			if t.OnCancel != nil {
				return t.OnCancel(ctx)
			}
			return nil
		case "ctrl+c", "tab", "shift+tab":
			return nil
		case "enter":
			t.newline()
		case "left", "ctrl+b":
			if t.col > 0 {
				t.col--
			} else if t.row > 0 {
				t.row--
				t.col = len(t.lines[t.row])
			}
		case "right", "ctrl+f":
			if t.col < len(line) {
				t.col++
			} else if t.row < len(t.lines)-1 {
				t.row, t.col = t.row+1, 0
			}
		case "up", "ctrl+p":
			if t.row > 0 {
				t.row--
				t.col = min(t.col, len(t.lines[t.row]))
			}
		case "down", "ctrl+n":
			if t.row < len(t.lines)-1 {
				t.row++
				t.col = min(t.col, len(t.lines[t.row]))
			}
		case "home", "ctrl+a":
			t.col = 0
		case "end", "ctrl+e":
			t.col = len(line)
		case "ctrl+home":
			t.row, t.col = 0, 0
		case "ctrl+end":
			t.row = len(t.lines) - 1
			t.col = len(t.lines[t.row])
		case "ctrl+left", "alt+left", "alt+b":
			t.col = t.wordLeft()
		case "ctrl+right", "alt+right", "alt+f":
			t.col = t.wordRight()
		case "backspace", "ctrl+h":
			t.backspace()
		case "delete", "ctrl+d":
			t.delete()
		case "ctrl+w", "alt+backspace", "ctrl+backspace":
			from := t.wordLeft()
			t.lines[t.row] = append(line[:from], line[t.col:]...)
			t.col = from
		case "ctrl+u":
			t.lines[t.row] = line[t.col:]
			t.col = 0
		case "ctrl+k":
			t.lines[t.row] = line[:t.col]
		default:
			if m.Text == "" || m.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
				return nil
			}
			t.insert(m.Text)
		}
		ctx.Stop()
	}
	return nil
}

func (t *TextArea) Render(_ *tui.Ctx, w, h int) string {
	if t.lines == nil {
		t.SetValue("")
	}
	if w < 2 || h < 1 {
		return ""
	}
	if len(t.lines) == 1 && len(t.lines[0]) == 0 && t.Placeholder != "" {
		return cursorStyle.Render(" ") + placeholderStyle.Render(ansi.Truncate(t.Placeholder, w-1, "…"))
	}
	if t.row < t.top {
		t.top = t.row
	}
	if t.row >= t.top+h {
		t.top = t.row - h + 1
	}
	room := w - 1 // a cell for the cursor after the last character
	if t.col < t.left {
		t.left = t.col
	}
	if t.col >= t.left+room {
		t.left = t.col - room + 1
	}
	code := make([]CodeLine, len(t.lines))
	if t.Language != "" {
		code = Highlight(t.Language, t.Value())
	}
	plain := func(i, from, to int) string {
		if from >= to {
			return ""
		}
		if i < len(code) && len(code[i].Text) == len(t.lines[i]) {
			return code[i].Span(from, to)
		}
		return string(t.lines[i][from:to])
	}
	// span draws from..to of line i, the marked part, if any, in markStyle.
	span := func(i, from, to int) string {
		if t.mark.n == 0 || i != t.mark.row {
			return plain(i, from, to)
		}
		ms, me := max(from, t.mark.col), min(to, t.mark.col+t.mark.n)
		if ms >= me {
			return plain(i, from, to)
		}
		return plain(i, from, ms) + markStyle.Render(string(t.lines[i][ms:me])) + plain(i, me, to)
	}
	var out []string
	for i := t.top; i < min(len(t.lines), t.top+h); i++ {
		line := t.lines[i]
		if i != t.row {
			out = append(out, ansi.Truncate(span(i, 0, min(len(line), w+1)), w, "…"))
			continue
		}
		end := min(len(line), t.left+room)
		under := " "
		if t.col < len(line) {
			under = string(line[t.col])
		}
		out = append(out, span(i, t.left, t.col)+cursorStyle.Render(under)+span(i, min(t.col+1, end), end))
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(strings.Join(out, "\n"))
}
