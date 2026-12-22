package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

// shellKey toggles focus into the shell pane and back, as in VS Code.
const shellKey = "ctrl+`"

// shellRows is the shell pane's height, its border included.
const shellRows = 12

// shellHints are the status bar's hints while the shell has focus, where
// gitt's own keys go to the shell instead.
func shellHints(ctx *tui.Ctx) string {
	if ctx.FocusedID() == "shell" {
		return shellKey + " leaves the shell · shift+pgup/pgdown scroll back"
	}
	return "f fetch · ctrl+p commands · w workspaces · q quit"
}

// ShellPane is the bottom pane: a shell per repository, started the first
// time it is opened there, shown for the selected one.
type ShellPane struct {
	shell *Shell
	terms map[string]*widget.Terminal
}

func (*ShellPane) Focusable() bool { return true }
func (*ShellPane) Exact() bool     { return true }
func (*ShellPane) Unstepped() bool { return true }

func (p *ShellPane) current() (*widget.Terminal, repo.Entry) {
	e, ok := p.shell.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return nil, e
	}
	return p.terms[e.Path], e
}

func (p *ShellPane) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tui.Wheel:
		if t, _ := p.current(); t != nil {
			return t.Update(ctx, msg)
		}
		return nil
	}
	// Output and endings of every shell, the hidden ones too: each waits
	// for its next output only once its last is handled.
	var cmds []tea.Cmd
	for _, t := range p.terms {
		cmds = append(cmds, t.Update(ctx, msg))
	}
	return tea.Batch(cmds...)
}

func (p *ShellPane) Render(ctx *tui.Ctx, w, h int) string {
	t, e := p.current()
	if t != nil {
		p.shell.shellBox.Title = "Shell · " + p.shell.label(e)
		return t.Render(ctx, w, h)
	}
	p.shell.shellBox.Title = "Shell"
	hint := "Select a repository: its shell starts in it."
	if e.Kind == repo.Repo {
		hint = "No shell in " + p.shell.label(e) + " yet: Ctrl+` starts one."
	}
	lines := make([]string, h)
	lines[0] = faint.Render(hint)
	for i := range lines {
		lines[i] = padRight(lines[i], w)
	}
	return strings.Join(lines, "\n")
}

// closeAll stops every shell, when gitt ends.
func (p *ShellPane) closeAll() {
	for _, t := range p.terms {
		t.Close()
	}
}

// toggleShell moves focus into the selected repository's shell, opening the
// pane and starting the shell the first time (or again once it ended), and
// from the shell back to the pane last used.
func (s *Shell) toggleShell(ctx *tui.Ctx) tea.Cmd {
	if ctx.FocusedID() == "shell" {
		ctx.Focus(s.lastPane)
		return nil
	}
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return s.bar.Say("Select a repository: the shell starts in it")
	}
	s.shellBox.Style.Display = tui.DisplayFlex
	t := s.shells.terms[e.Path]
	if t == nil {
		t = &widget.Terminal{Dir: e.Path, Leave: []string{shellKey}}
		s.shells.terms[e.Path] = t
	}
	ctx.Focus("shell")
	if !t.Running() {
		t.Close()
		return t.Start()
	}
	return nil
}
