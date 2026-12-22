package widget

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
)

// Checklist asks which of several items to take: space ticks, enter confirms
// with the ticked ones, esc confirms with none. Meant for a floating node,
// like Menu, and swallows other keys the same way.
type Checklist[T any] struct {
	List[T]
	Label   func(T) string
	Checked []bool
	// OnDone hides the checklist and receives the ticked items.
	OnDone func(ctx *tui.Ctx, picked []T) tea.Cmd
}

// Reset shows items, all ticked when on is true.
func (c *Checklist[T]) Reset(items []T, on bool) {
	c.SetItems(items, nil)
	c.Checked = make([]bool, len(items))
	for i := range c.Checked {
		c.Checked[i] = on
	}
	c.Row = func(it T, w int) string {
		box := "[ ] "
		if i := slices.IndexFunc(c.Items, func(x T) bool { return c.Label(x) == c.Label(it) }); i >= 0 && c.Checked[i] {
			box = "[x] "
		}
		return Line(box+c.Label(it), "", w)
	}
}

func (c *Checklist[T]) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if m, ok := msg.(tui.Click); ok {
		// A click on the box ticks it; on the label it selects, and a
		// second click ticks (not Enter, which would close the list).
		i, ok := c.RowAt(m.Y)
		if !ok || m.Button != tea.MouseLeft {
			return nil
		}
		ctx.Stop()
		c.Select(i)
		if m.X < 4 || m.Count == 2 {
			c.Checked[i] = !c.Checked[i]
		}
		return nil
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return c.List.Update(ctx, msg)
	}
	switch k.String() {
	case "space":
		if len(c.Checked) > 0 {
			c.Checked[c.Index()] = !c.Checked[c.Index()]
		}
	case "enter", "esc":
		var picked []T
		for i, it := range c.Items {
			if k.String() == "enter" && c.Checked[i] {
				picked = append(picked, it)
			}
		}
		ctx.Stop()
		if c.OnDone != nil {
			return c.OnDone(ctx, picked)
		}
		return nil
	case "ctrl+c":
		return nil
	default:
		cmd := c.List.Update(ctx, msg)
		ctx.Stop()
		return cmd
	}
	ctx.Stop()
	return nil
}

func (c *Checklist[T]) Measure(maxW, maxH int) (int, int) {
	w := 0
	for _, it := range c.Items {
		w = max(w, lipgloss.Width(c.Label(it))+5)
	}
	return min(w, maxW), min(len(c.Items), maxH)
}
