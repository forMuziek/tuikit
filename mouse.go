package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Click is a mouse button pressed over a node: X and Y inside its content
// box (where Render draws), Count 2 for a double click and 3 for a triple.
// It goes to the deepest node under the pointer and bubbles up until a
// Ctx.Stop, each node getting its own coordinates; the nearest focusable
// node takes focus first.
type Click struct {
	X, Y   int
	Button tea.MouseButton
	Mod    tea.KeyMod
	Count  int
}

// Drag is the pointer moving with a button held, sent only to the node that
// took the Click (the one that stopped it), in its coordinates, which may lie
// outside it.
type Drag struct{ X, Y int }

// Release ends a drag, to the same node.
type Release struct{ X, Y int }

// ContextMenu asks for a menu at the pointer, X and Y on the screen, after
// a right click on the focused node (the click has focused it and selected
// what it hit): Groups are the commands of the nearest Commander from there
// up, the same the palette lists first. It bubbles from the focused node; an
// app hands it to a widget.PopupMenu. Not sent while a popup is open, nor
// when there are no commands.
type ContextMenu struct {
	X, Y   int
	Groups []CommandGroup
}

// Hover is the pointer over a node with no button held, X and Y in its
// content box, bubbling from the deepest node under it until a Ctx.Stop.
// The node that stopped the last one gets Out when the pointer leaves it
// (to another node, out of the terminal, or behind a popup). A component
// that draws the hover calls Ctx.Changed when what it draws changes.
type Hover struct {
	X, Y int
	Out  bool
}

// Outside goes to the open popup when a click lands outside it, so it can
// close as a menu does.
type Outside struct{}

// Wheel is a scroll over a node, focused or not: Delta lines, negative up.
// It bubbles from the deepest node under the pointer until a Ctx.Stop.
type Wheel struct {
	X, Y  int
	Delta int
}

// wheelLines is how far one notch of the wheel scrolls.
const wheelLines = 3

// doubleClick is how close in time two clicks on one cell must be to count
// as a double click.
const doubleClick = 400 * time.Millisecond

type clickTrack struct {
	x, y  int
	at    time.Time
	count int
}

// relative is a screen point in n's content box.
func relative(n *Node, x, y int) (int, int) {
	c := n.content()
	return x - c.X, y - c.Y
}

func (a *App) mouse(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.MouseClickMsg:
		hit, scope := a.hit(m.X, m.Y), a.scope()
		if hit == nil || !hit.within(scope) {
			if scope != a.root {
				return a.deliver(scope, Outside{})
			}
			return nil
		}
		for n := hit; n != nil; n = n.Parent {
			if f, ok := n.Component.(Focusable); ok && f.Focusable() {
				a.focused = n
				break
			}
		}
		now := time.Now()
		if m.Button != tea.MouseLeft {
			a.clicks = clickTrack{count: 1}
		} else if m.X == a.clicks.x && m.Y == a.clicks.y && now.Sub(a.clicks.at) < doubleClick && a.clicks.count < 3 {
			a.clicks.count++
		} else {
			a.clicks.count = 1
		}
		a.clicks.x, a.clicks.y, a.clicks.at = m.X, m.Y, now
		a.pressed = nil
		var cmds []tea.Cmd
		for n := hit; n != nil; n = n.Parent {
			x, y := relative(n, m.X, m.Y)
			ctx := &Ctx{app: a, node: n}
			cmds = append(cmds, n.Component.Update(ctx, Click{x, y, m.Button, m.Mod, a.clicks.count}))
			if ctx.stopped {
				a.pressed = n
				break
			}
		}
		if m.Button == tea.MouseRight && scope == a.root {
			cmds = append(cmds, a.contextMenu(hit, m.X, m.Y))
		}
		return tea.Batch(cmds...)
	case tea.MouseMotionMsg:
		if a.pressed == nil {
			if m.Button != tea.MouseNone {
				return nil
			}
			return a.hover(m.X, m.Y)
		}
		x, y := relative(a.pressed, m.X, m.Y)
		return a.deliver(a.pressed, Drag{x, y})
	case tea.MouseReleaseMsg:
		n := a.pressed
		a.pressed = nil
		if n == nil {
			return nil
		}
		x, y := relative(n, m.X, m.Y)
		return a.deliver(n, Release{x, y})
	case tea.MouseWheelMsg:
		hit := a.hit(m.X, m.Y)
		if hit == nil || !hit.within(a.scope()) {
			return nil
		}
		d := wheelLines
		switch m.Button {
		case tea.MouseWheelUp:
			d = -wheelLines
		case tea.MouseWheelDown:
		default:
			return nil // sideways
		}
		var cmds []tea.Cmd
		for n := hit; n != nil; n = n.Parent {
			x, y := relative(n, m.X, m.Y)
			ctx := &Ctx{app: a, node: n}
			cmds = append(cmds, n.Component.Update(ctx, Wheel{x, y, d}))
			if ctx.stopped {
				break
			}
		}
		return tea.Batch(cmds...)
	}
	return nil
}

func (a *App) hover(x, y int) tea.Cmd {
	a.still = true
	hit := a.hit(x, y)
	var cmds []tea.Cmd
	var took *Node
	if hit != nil && hit.within(a.scope()) {
		for n := hit; n != nil; n = n.Parent {
			rx, ry := relative(n, x, y)
			ctx := &Ctx{app: a, node: n}
			cmds = append(cmds, n.Component.Update(ctx, Hover{X: rx, Y: ry}))
			if ctx.stopped {
				took = n
				break
			}
		}
	}
	return tea.Batch(append(cmds, a.unhover(took))...)
}

// unhover tells the hovered node the pointer left it for next.
func (a *App) unhover(next *Node) tea.Cmd {
	old := a.hovered
	a.hovered = next
	if old == nil || old == next {
		return nil
	}
	return a.deliver(old, Hover{Out: true})
}

func (a *App) contextMenu(hit *Node, x, y int) tea.Cmd {
	if a.focused == nil || !hit.within(a.focused) {
		return nil
	}
	for n := a.focused; n != nil; n = n.Parent {
		cm, ok := n.Component.(Commander)
		if !ok {
			continue
		}
		var gs []CommandGroup
		for _, g := range cm.Commands() {
			if len(g.Commands) > 0 {
				gs = append(gs, g)
			}
		}
		if len(gs) == 0 {
			return nil
		}
		cmd, _ := a.bubble(a.focused, ContextMenu{x, y, gs})
		return cmd
	}
	return nil
}
