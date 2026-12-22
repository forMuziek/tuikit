package widget

import (
	tea "charm.land/bubbletea/v2"
	"tui"
)

// PopupMenu is a context menu: a plain Menu that opens at the pointer on a
// right click. Put Node among the root's children, last so it draws on top,
// and hand Open the tui.ContextMenu that reaches the app.
type PopupMenu struct {
	Menu *Menu
	node *tui.Node
	back *tui.Node
}

func NewPopupMenu(id string) *PopupMenu {
	p := &PopupMenu{Menu: NewMenu()}
	p.Menu.Plain = true
	p.node = tui.El(p.Menu, tui.ID(id), tui.With(func(s *tui.Style) {
		s.Float, s.Border, s.Display = true, true, tui.DisplayNone
	}))
	p.Menu.OnClose = func(ctx *tui.Ctx) {
		p.node.Style.Display = tui.DisplayNone
		ctx.FocusNode(p.back)
	}
	return p
}

func (p *PopupMenu) Node() *tui.Node { return p.node }

func (p *PopupMenu) Open(ctx *tui.Ctx, m tui.ContextMenu) tea.Cmd {
	ctx.Stop()
	p.back = ctx.FocusedNode()
	p.Menu.SetGroups(m.Groups)
	p.node.Style.At = &tui.Point{X: m.X, Y: m.Y}
	p.node.Style.Display = tui.DisplayFlex
	ctx.FocusNode(p.node)
	return nil
}
