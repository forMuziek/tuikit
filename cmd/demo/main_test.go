package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
)

func TestHeadless(t *testing.T) {
	var m tea.Model = tui.New(Tree())
	run := func(msg tea.Msg) {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		for cmd != nil {
			out := cmd()
			if b, ok := out.(tea.BatchMsg); ok {
				for _, c := range b {
					if c != nil {
						m, _ = m.Update(c())
					}
				}
				break
			}
			m, cmd = m.Update(out)
		}
	}
	m.Init()
	run(tea.WindowSizeMsg{Width: 90, Height: 10})
	run(tea.KeyPressMsg{Code: tea.KeyDown})
	run(tea.KeyPressMsg{Code: tea.KeyTab})
	run(tea.KeyPressMsg{Code: tea.KeyDown})
	run(tea.KeyPressMsg{Code: tea.KeyDown})
	run(tea.KeyPressMsg{Code: tea.KeyEnter})
	out := m.View().Content
	if w, h := lipgloss.Width(out), lipgloss.Height(out); w != 90 || h != 10 {
		t.Errorf("size %dx%d, want 90x10", w, h)
	}
	t.Log("\n" + out)
}
