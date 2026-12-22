package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/widget"
)

type Text struct{ S string }

func (*Text) Update(*tui.Ctx, tea.Msg) tea.Cmd   { return nil }
func (t *Text) Render(*tui.Ctx, int, int) string { return t.S }
func (t *Text) Measure(maxW, _ int) (int, int)   { return min(len(t.S), maxW), 1 }

type Open struct{ Item string }

func list(target string, items ...string) *widget.List[string] {
	return &widget.List[string]{
		Items: items,
		Row:   func(s string, w int) string { return widget.Line(s, "", w) },
		OnEnter: func(_ *tui.Ctx, s string) tea.Cmd {
			return tui.Send(target, Open{s})
		},
	}
}

type Article struct{ body string }

func (a *Article) Update(_ *tui.Ctx, msg tea.Msg) tea.Cmd {
	if o, ok := msg.(Open); ok {
		a.body = "Opened: " + o.Item
	}
	return nil
}

func (a *Article) Render(*tui.Ctx, int, int) string { return a.body }

func Tree() *tui.Node {
	pane := func(f func(*tui.Style)) tui.Option {
		return tui.With(func(s *tui.Style) { s.Border = true; s.Padding = tui.Edges{Left: 1, Right: 1}; f(s) })
	}
	return tui.El(&tui.Box{}, tui.Kids(
		tui.El(&Text{"demo — tab to switch pane, enter to open, ctrl+c to quit"}),
		tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Direction = tui.Row; s.Grow = 1; s.Gap = 1 }), tui.Kids(
			tui.El(list("article", "Hacker News", "LWN", "Lobsters"),
				tui.ID("feeds"), pane(func(s *tui.Style) { s.Width = tui.C(24) })),
			tui.El(list("article", "Item one", "Item two", "Item three"),
				tui.ID("items"), pane(func(s *tui.Style) { s.Width = tui.Pct(35) })),
			tui.El(&Article{}, tui.ID("article"), pane(func(s *tui.Style) { s.Grow = 1 })),
		)),
	))
}

func main() {
	if _, err := tea.NewProgram(tui.New(Tree())).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
