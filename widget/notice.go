package widget

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

type Level int

const (
	Info Level = iota
	Warning
	Error
)

// levels name each box and colour its border with an ANSI palette slot, so
// the terminal theme decides the shade.
var levels = [...]struct {
	title  string
	colour string
}{
	Info:    {"Info", "4"},
	Warning: {"Warning", "3"},
	Error:   {"Error", "1"},
}

// Notice is a boxed message titled and coloured by its level. Other components
// draw it inline with View; as a node of its own it sizes itself by Measure.
type Notice struct {
	Level Level
	Text  string
	// Detail is a faint last line that survives when Text has to be cut.
	Detail string
}

var detailStyle = lipgloss.NewStyle().Faint(true)

// View draws the notice w cells wide, Text wrapped inside; with Detail, at most
// maxLines lines in all. Text that does not fit ends in "…".
func (n Notice) View(w, maxLines int) string {
	if w < 8 {
		return ""
	}
	lv := levels[n.Level]
	line := lipgloss.NewStyle().Foreground(lipgloss.Color(lv.colour))
	b := lipgloss.RoundedBorder()
	title := line.Bold(true).Render(lv.title)
	top := line.Render(b.TopLeft+b.Top) + " " + title + " " +
		line.Render(strings.Repeat(b.Top, max(0, w-5-lipgloss.Width(lv.title)))+b.TopRight)
	inner := w - 4
	room := max(1, maxLines)
	if n.Detail != "" {
		room = max(1, room-1)
	}
	text := strings.Split(ansi.Wrap(n.Text, inner, ""), "\n")
	if len(text) > room {
		text = text[:room]
		text[room-1] = ansi.Truncate(text[room-1], inner-1, "") + "…"
	}
	if n.Detail != "" {
		text = append(text, detailStyle.Render(ansi.Truncate(n.Detail, inner, "…")))
	}
	out := []string{top}
	for _, t := range text {
		pad := strings.Repeat(" ", max(0, inner-lipgloss.Width(t)))
		out = append(out, line.Render(b.Left)+" "+t+pad+" "+line.Render(b.Right))
	}
	out = append(out, line.Render(b.BottomLeft+strings.Repeat(b.Bottom, w-2)+b.BottomRight))
	return strings.Join(out, "\n")
}

func (Notice) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

func (n Notice) Render(_ *tui.Ctx, w, h int) string { return n.View(w, h-2) }

func (n Notice) Measure(maxW, maxH int) (int, int) {
	return maxW, min(maxH, lipgloss.Height(n.View(maxW, maxH-2)))
}
