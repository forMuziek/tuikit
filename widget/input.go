package widget

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
)

var (
	cursorStyle      = lipgloss.NewStyle().Reverse(true)
	placeholderStyle = lipgloss.NewStyle().Faint(true)
)

// Input is a single-line text field with readline-style editing keys. Keys it
// does not use (tab, ctrl+c) bubble on.
type Input struct {
	Prompt      string
	Placeholder string
	// Mask, if set, is shown in place of every character: secrets.
	Mask     rune
	OnSubmit func(ctx *tui.Ctx, value string) tea.Cmd
	OnCancel func(ctx *tui.Ctx) tea.Cmd
	value    []rune
	pos, off int
}

func (*Input) Focusable() bool { return true }

func (in *Input) Value() string { return string(in.value) }

func (in *Input) SetValue(s string) {
	in.value = []rune(s)
	in.pos, in.off = len(in.value), 0
}

func (in *Input) insert(s string) {
	r := []rune(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s))
	in.value = append(in.value[:in.pos], append(r, in.value[in.pos:]...)...)
	in.pos += len(r)
}

func (in *Input) cut(from, to int) {
	in.value = append(in.value[:from], in.value[to:]...)
	in.pos = from
}

func (in *Input) wordLeft() int {
	i := in.pos
	for i > 0 && unicode.IsSpace(in.value[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(in.value[i-1]) {
		i--
	}
	return i
}

func (in *Input) wordRight() int {
	i := in.pos
	for i < len(in.value) && unicode.IsSpace(in.value[i]) {
		i++
	}
	for i < len(in.value) && !unicode.IsSpace(in.value[i]) {
		i++
	}
	return i
}

func (in *Input) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if !ctx.Focused() {
		return nil
	}
	switch m := msg.(type) {
	case tea.PasteMsg:
		in.insert(m.Content)
		return nil
	case tea.KeyPressMsg:
		switch m.String() {
		case "enter":
			ctx.Stop()
			if in.OnSubmit != nil {
				return in.OnSubmit(ctx, in.Value())
			}
			return nil
		case "esc":
			ctx.Stop()
			if in.OnCancel != nil {
				return in.OnCancel(ctx)
			}
			return nil
		case "left", "ctrl+b":
			in.pos = max(0, in.pos-1)
		case "right", "ctrl+f":
			in.pos = min(len(in.value), in.pos+1)
		case "home", "ctrl+a":
			in.pos = 0
		case "end", "ctrl+e":
			in.pos = len(in.value)
		case "ctrl+left", "alt+left", "alt+b":
			in.pos = in.wordLeft()
		case "ctrl+right", "alt+right", "alt+f":
			in.pos = in.wordRight()
		case "backspace", "ctrl+h":
			if in.pos > 0 {
				in.cut(in.pos-1, in.pos)
			}
		case "delete", "ctrl+d":
			if in.pos < len(in.value) {
				in.cut(in.pos, in.pos+1)
			}
		case "ctrl+w", "alt+backspace", "ctrl+backspace":
			in.cut(in.wordLeft(), in.pos)
		case "ctrl+u":
			in.cut(0, in.pos)
		case "ctrl+k":
			in.value = in.value[:in.pos]
		default:
			if m.Text == "" || m.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
				return nil
			}
			in.insert(m.Text)
		}
		ctx.Stop()
	}
	return nil
}

func (in *Input) Render(_ *tui.Ctx, w, _ int) string {
	room := w - lipgloss.Width(in.Prompt) - 1
	if room < 1 {
		return ""
	}
	if len(in.value) == 0 && in.Placeholder != "" {
		return in.Prompt + cursorStyle.Render(" ") + placeholderStyle.Render(in.Placeholder)
	}
	// Scroll sideways so the cursor stays in view; one cell is kept for the
	// cursor after the last character.
	if in.pos < in.off {
		in.off = in.pos
	}
	if in.pos >= in.off+room {
		in.off = in.pos - room + 1
	}
	shown := in.value
	if in.Mask != 0 {
		shown = []rune(strings.Repeat(string(in.Mask), len(in.value)))
	}
	end := min(len(shown), in.off+room)
	before := string(shown[in.off:in.pos])
	under, after := " ", ""
	if in.pos < len(shown) {
		under = string(shown[in.pos])
		after = string(shown[min(in.pos+1, end):end])
	}
	return in.Prompt + before + cursorStyle.Render(under) + after
}
