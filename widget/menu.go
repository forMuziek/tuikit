package widget

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
)

type MenuItem struct {
	Label string
	// Key is the shortcut shown beside the label, if the action has one.
	Key string
	Do  func(ctx *tui.Ctx) tea.Cmd
	// Group heads the items that share it, in the order given; while
	// searching it shows beside each item instead.
	Group  string
	header bool
}

// Menu is a searchable list of actions, a command palette, meant for a
// floating node. Typing filters it; arrows, home and end (or ctrl+p, ctrl+n)
// move; enter closes it and runs the selected action; esc only closes. It
// swallows other keys so they do not reach the app behind it.
type Menu struct {
	List[MenuItem]
	// OnClose hides the menu and puts focus back; it runs before the action,
	// so an action may move focus elsewhere.
	OnClose func(ctx *tui.Ctx)
	// OnCancel runs after OnClose when the menu is left without a choice.
	OnCancel func(ctx *tui.Ctx) tea.Cmd
	// Plain leaves out the search line, for a menu at the pointer: a key
	// runs the item it is the shortcut of, other keys do nothing.
	Plain bool
	all   []MenuItem
	query Input
}

func NewMenu(items ...MenuItem) *Menu {
	m := &Menu{}
	m.query.Placeholder = "type to search"
	m.Skip = func(it MenuItem) bool { return it.header }
	m.Row = func(it MenuItem, w int) string {
		switch {
		case it.header:
			return lipgloss.NewStyle().Bold(true).Render(it.Label)
		case it.Group == "":
			return Line(it.Label, placeholderStyle.Render(it.Key), w)
		case m.query.Value() != "":
			return Line(it.Label, placeholderStyle.Render(it.Group+"  "+it.Key), w)
		}
		return Line("  "+it.Label, placeholderStyle.Render(it.Key), w)
	}
	m.OnEnter = func(ctx *tui.Ctx, it MenuItem) tea.Cmd {
		m.close(ctx)
		if it.Do == nil {
			return nil
		}
		return it.Do(ctx)
	}
	m.SetItems(items)
	return m
}

// SetGroups shows command groups, as a tui.Ctx gathers them for where the
// user is.
func (m *Menu) SetGroups(gs []tui.CommandGroup) {
	var items []MenuItem
	for _, g := range gs {
		for _, c := range g.Commands {
			items = append(items, MenuItem{Label: c.Label, Key: c.Key, Do: c.Do, Group: g.Name})
		}
	}
	m.SetItems(items)
}

// SetItems replaces the actions and clears the search.
func (m *Menu) SetItems(items []MenuItem) {
	m.all = items
	m.query.SetValue("")
	m.filter()
}

// filter keeps the items matching the search, best first: the exact
// shortcut, then labels starting with it, then a word starting with it, then
// containing it anywhere.
func (m *Menu) filter() {
	raw := strings.TrimSpace(m.query.Value())
	q := strings.ToLower(raw)
	if q == "" {
		var rows []MenuItem
		for i, it := range m.all {
			if it.Group != "" && (i == 0 || m.all[i-1].Group != it.Group) {
				rows = append(rows, MenuItem{Label: it.Group, header: true})
			}
			rows = append(rows, it)
		}
		m.List.SetItems(rows, nil)
		return
	}
	type hit struct {
		it   MenuItem
		rank int
	}
	var hits []hit
	for _, it := range m.all {
		label := strings.ToLower(it.Label)
		rank := 0
		switch {
		case it.Key == raw:
			rank = 1
		case strings.HasPrefix(label, q):
			rank = 2
		case strings.Contains(" "+label, " "+q):
			rank = 3
		case strings.Contains(label, q):
			rank = 4
		default:
			continue
		}
		hits = append(hits, hit{it, rank})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.rank - b.rank })
	items := make([]MenuItem, len(hits))
	for i, h := range hits {
		items[i] = h.it
	}
	m.List.SetItems(items, nil)
}

func (m *Menu) close(ctx *tui.Ctx) {
	if m.OnClose != nil {
		m.OnClose(ctx)
	}
}

func (m *Menu) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Click:
		// The list starts below the search line; one click runs a command,
		// as palettes do.
		if !m.Plain {
			msg.Y--
		}
		msg.Button, msg.Count = tea.MouseLeft, 2
		return m.List.Update(ctx, msg)
	case tui.Wheel:
		if !m.Plain {
			msg.Y--
		}
		return m.List.Update(ctx, msg)
	case tui.Hover:
		if !m.Plain {
			msg.Y--
		}
		m.List.Hover(ctx, msg)
		return nil
	case tui.Outside:
		return m.cancel(ctx)
	case tui.FocusMsg:
		m.SetItems(m.all)
		return nil
	case tea.PasteMsg:
		if ctx.Focused() {
			m.query.Update(ctx, msg)
			m.filter()
		}
		return nil
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			return nil
		}
		switch msg.String() {
		case "esc":
			ctx.Stop()
			return m.cancel(ctx)
		case "ctrl+c":
			return nil
		case "up", "down", "pgup", "pgdown", "home", "end", "enter":
			cmd := m.List.Update(ctx, msg)
			ctx.Stop()
			return cmd
		case "ctrl+p":
			m.List.Update(ctx, tea.KeyPressMsg{Code: tea.KeyUp})
		case "ctrl+n":
			m.List.Update(ctx, tea.KeyPressMsg{Code: tea.KeyDown})
		default:
			if m.Plain {
				ctx.Stop()
				for _, it := range m.Items {
					if !it.header && it.Key != "" && it.Key == msg.String() {
						return m.OnEnter(ctx, it)
					}
				}
				return nil
			}
			before := m.query.Value()
			m.query.Update(ctx, msg)
			if m.query.Value() != before {
				m.filter()
			}
		}
		ctx.Stop()
	}
	return nil
}

func (m *Menu) cancel(ctx *tui.Ctx) tea.Cmd {
	m.close(ctx)
	if m.OnCancel != nil {
		return m.OnCancel(ctx)
	}
	return nil
}

func (m *Menu) Render(ctx *tui.Ctx, w, h int) string {
	if m.Plain {
		return m.List.Render(ctx, w, h)
	}
	top := m.query.Render(ctx, w, 1)
	if h < 2 {
		return top
	}
	if len(m.Items) == 0 {
		return top + "\n" + placeholderStyle.Render("Nothing matches")
	}
	return top + "\n" + m.List.Render(ctx, w, h-1)
}

// Measure is the widest row (label, group and key while searching), and the
// search line plus one row per item and heading, so the box keeps its size
// while filtering.
func (m *Menu) Measure(maxW, maxH int) (int, int) {
	w, heads, search := 0, 0, 0
	if !m.Plain {
		w, search = lipgloss.Width(m.query.Placeholder)+1, 1
	}
	for i, it := range m.all {
		w = max(w, lipgloss.Width(it.Label)+lipgloss.Width(it.Group)+lipgloss.Width(it.Key)+5)
		if it.Group != "" && (i == 0 || m.all[i-1].Group != it.Group) {
			heads++
		}
	}
	return min(w, maxW), min(len(m.all)+heads+search, maxH)
}
