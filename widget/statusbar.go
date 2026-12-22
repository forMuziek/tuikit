package widget

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// NoteFor is how long a note from Say stays up.
var NoteFor = 8 * time.Second

type noteExpired struct {
	bar *StatusBar
	id  int
}

// StatusBar is a one-line bottom bar: the app's own line with key hints on the
// right, a passing note in its place after an action, or a prompt or a y/n
// question that takes focus until answered. Its node needs an ID, given as
// ID, so it can take focus.
type StatusBar struct {
	ID    string
	Hints string
	// HintsFor, when set, gives the hints instead, for the focus at hand.
	HintsFor func(ctx *tui.Ctx) string
	// Line gives the text shown when nothing else is; optional.
	Line func() string
	// OnClose runs when a prompt or question ends, to put focus back.
	OnClose func(ctx *tui.Ctx)
	input   Input
	asking  bool
	confirm string
	// choices are the keys that answer the question; for Confirm only y.
	choices map[string]func(ctx *tui.Ctx) tea.Cmd
	cancel  string // how the question says other keys decline
	note    string
	noteID  int
}

// Say shows text until NoteFor passes or another note replaces it, so a note
// never reads as the answer to a later action.
func (s *StatusBar) Say(text string) tea.Cmd {
	s.note = text
	s.noteID++
	id := s.noteID
	return tea.Tick(NoteFor, func(time.Time) tea.Msg { return noteExpired{s, id} })
}

// Ask opens a prompt; submit gets the trimmed value, esc just closes.
func (s *StatusBar) Ask(ctx *tui.Ctx, prompt, placeholder, value string, mask rune, submit func(ctx *tui.Ctx, v string) tea.Cmd) {
	s.confirm, s.asking = "", true
	s.input.Prompt, s.input.Placeholder, s.input.Mask = prompt, placeholder, mask
	s.input.SetValue(value)
	s.input.OnSubmit = func(ctx *tui.Ctx, v string) tea.Cmd {
		s.close(ctx)
		return submit(ctx, strings.TrimSpace(v))
	}
	s.input.OnCancel = func(ctx *tui.Ctx) tea.Cmd {
		s.close(ctx)
		return nil
	}
	ctx.Focus(s.ID)
}

// Confirm asks a y/n question: y runs yes, any other key declines.
func (s *StatusBar) Confirm(ctx *tui.Ctx, question string, yes func(ctx *tui.Ctx) tea.Cmd) {
	s.Choose(ctx, question, map[string]func(*tui.Ctx) tea.Cmd{"y": yes})
	s.cancel = " y to confirm, any other key to cancel"
}

// Choose asks a question answered by one key of choices, which the question
// names; any other key declines.
func (s *StatusBar) Choose(ctx *tui.Ctx, question string, choices map[string]func(ctx *tui.Ctx) tea.Cmd) {
	s.asking, s.confirm, s.choices, s.cancel = true, question, choices, " · any other key cancels"
	ctx.Focus(s.ID)
}

func (s *StatusBar) close(ctx *tui.Ctx) {
	s.asking, s.confirm = false, ""
	if s.OnClose != nil {
		s.OnClose(ctx)
	}
}

func (s *StatusBar) Focusable() bool { return s.asking }

func (s *StatusBar) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case noteExpired:
		if m.bar == s && m.id == s.noteID {
			s.note = ""
		}
		return nil
	case tea.KeyPressMsg:
		if s.confirm != "" && ctx.Focused() {
			ctx.Stop()
			do, ok := s.choices[m.String()]
			s.close(ctx)
			if ok {
				return do(ctx)
			}
			return s.Say("Cancelled")
		}
	}
	if !s.asking {
		return nil
	}
	return s.input.Update(ctx, msg)
}

func (*StatusBar) Measure(w, _ int) (int, int) { return w, 1 }

func (s *StatusBar) Render(ctx *tui.Ctx, w, h int) string {
	switch {
	case s.confirm != "":
		return ansi.Truncate(s.confirm+s.cancel, w, "…")
	case s.asking:
		return s.input.Render(ctx, w, h)
	}
	text := s.note
	if text == "" && s.Line != nil {
		text = s.Line()
	}
	hints := s.Hints
	if s.HintsFor != nil {
		hints = s.HintsFor(ctx)
	}
	hints = placeholderStyle.Render(hints)
	gap := w - lipgloss.Width(text) - lipgloss.Width(hints)
	if gap < 1 {
		return ansi.Truncate(text, w, "…")
	}
	return text + strings.Repeat(" ", gap) + hints
}
