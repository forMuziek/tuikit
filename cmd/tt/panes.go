package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/host"
	"tui/widget"
)

// focusLine is the framework's focus colour, an ANSI palette slot.
var focusLine = lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)

type paneExited struct{ id int }

// tab is one split tree of panes; active is the focused leaf's ID.
type tab struct {
	root   *host.SplitNode
	active int
	zoom   bool
}

// tabSpan is where a tab's label was drawn on the bar, for clicks; tab -1 is
// the Tools label.
type tabSpan struct{ from, to, tab int }

// drag is a divider being moved with the mouse.
type drag struct{ node *host.SplitNode }

// Workspace is the tabs and their panes, one node: the tree of panes changes
// at run time and the framework's node tree does not. Each pane is a
// widget.Terminal running a tool; keys go to the active one but the leader,
// which arms the workspace's own keys for one key (resize mode stays).
type Workspace struct {
	shell  *Shell
	leader string
	tabs   []*tab
	cur    int
	terms  map[int]*widget.Terminal
	names  map[int]string
	nextID int

	armed, resizing bool
	spans           []tabSpan
	moving          *drag
	w, h            int
}

func (*Workspace) Focusable() bool { return true }
func (*Workspace) Exact() bool     { return true }

func (ws *Workspace) tab() *tab {
	if ws.cur < 0 || ws.cur >= len(ws.tabs) {
		return nil
	}
	return ws.tabs[ws.cur]
}

func (ws *Workspace) activeTerm() *widget.Terminal {
	if t := ws.tab(); t != nil {
		return ws.terms[t.active]
	}
	return nil
}

// leaf makes a pane for a tool, its terminal started.
func (ws *Workspace) leaf(e host.Entry) (*host.SplitNode, tea.Cmd) {
	ws.nextID++
	n := &host.SplitNode{ID: ws.nextID, Tool: e.ID}
	return n, ws.start(n, e)
}

func (ws *Workspace) start(n *host.SplitNode, e host.Entry) tea.Cmd {
	cmd := e.Command()
	argv := append([]string{cmd.Path}, cmd.Args[1:]...)
	argv = append(argv, n.Args...)
	dir := cmd.Dir
	if n.Dir != "" {
		dir = n.Dir
	}
	id := n.ID
	t := &widget.Terminal{Command: argv, Dir: dir, Leave: []string{ws.leader}, Hosted: true}
	t.OnExit = func(error) tea.Cmd { return func() tea.Msg { return paneExited{id} } }
	ws.terms[id], ws.names[id] = t, e.DisplayName()
	return t.Start()
}

// entry finds the tool a pane runs.
func (ws *Workspace) entry(tool string) (host.Entry, error) {
	e, ok := host.Find(ws.shell.all, tool)
	switch {
	case !ok:
		return e, fmt.Errorf("no tool called %q", tool)
	case !e.Found:
		return e, fmt.Errorf("%s is not found: %s", e.DisplayName(), where(e))
	}
	return e, nil
}

// open starts e in a new tab and makes it current.
func (ws *Workspace) open(e host.Entry) tea.Cmd {
	n, cmd := ws.leaf(e)
	ws.tabs = append(ws.tabs, &tab{root: n, active: n.ID})
	return tea.Batch(cmd, ws.show(len(ws.tabs)-1))
}

// split puts e beside the active pane: dir host.SplitRow to the right,
// host.SplitCol below.
func (ws *Workspace) split(e host.Entry, dir host.SplitDir) tea.Cmd {
	t := ws.tab()
	if t == nil {
		return ws.open(e)
	}
	n, cmd := ws.leaf(e)
	if !t.root.SplitPane(t.active, dir, n) {
		ws.drop(n.ID)
		return ws.shell.bar.Say("Could not split here")
	}
	t.zoom = false
	return tea.Batch(cmd, ws.focus(n.ID))
}

// openLayout starts every pane of a saved layout, each tab after the open
// ones.
func (ws *Workspace) openLayout(l host.Layout) tea.Cmd {
	var cmds []tea.Cmd
	first := len(ws.tabs)
	for _, lt := range l.Tabs {
		if lt.Root == nil {
			continue
		}
		next := ws.nextID + 1 // FromSpec hands out next, then counts up
		root := host.FromSpec(lt.Root, &next)
		ws.nextID = next - 1
		t := &tab{root: root}
		for _, n := range root.Leaves() {
			e, err := ws.entry(n.Tool)
			if err != nil {
				cmds = append(cmds, ws.shell.bar.Say(l.Name+": "+err.Error()))
				ws.names[n.ID] = n.Tool
				ws.terms[n.ID] = &widget.Terminal{Leave: []string{ws.leader}}
				continue
			}
			cmds = append(cmds, ws.start(n, e))
			if t.active == 0 {
				t.active = n.ID
			}
		}
		if t.active == 0 {
			t.active = root.Leaves()[0].ID
		}
		ws.tabs = append(ws.tabs, t)
	}
	if len(ws.tabs) == first {
		return ws.shell.bar.Say(l.Name + " has no panes")
	}
	return tea.Batch(append(cmds, ws.show(first))...)
}

// layout is the open tabs as a layout to save.
func (ws *Workspace) layout(name string) host.Layout {
	l := host.Layout{Name: name}
	for _, t := range ws.tabs {
		l.Tabs = append(l.Tabs, host.Tab{Title: ws.names[t.active], Root: t.root.ToSpec()})
	}
	return l
}

func (ws *Workspace) show(i int) tea.Cmd {
	if old := ws.activeTerm(); old != nil {
		old.SetFocused(false)
	}
	ws.cur = i
	if t := ws.activeTerm(); t != nil {
		t.SetFocused(true)
	}
	return ws.shell.showWorkspace()
}

func (ws *Workspace) focus(id int) tea.Cmd {
	t := ws.tab()
	if t == nil || t.active == id {
		return nil
	}
	if old := ws.terms[t.active]; old != nil {
		old.SetFocused(false)
	}
	t.active = id
	if nt := ws.terms[id]; nt != nil {
		nt.SetFocused(true)
	}
	return nil
}

func (ws *Workspace) drop(id int) {
	if t := ws.terms[id]; t != nil {
		t.Close()
	}
	delete(ws.terms, id)
	delete(ws.names, id)
}

// close takes a pane out of its tab, the tab out when it was the last, and
// goes back to the tools when no tab is left.
func (ws *Workspace) close(id int) tea.Cmd {
	for i, t := range ws.tabs {
		if t.root.Find(id) == nil {
			continue
		}
		ws.drop(id)
		root, next, ok := host.ClosePane(t.root, id)
		if !ok {
			return nil
		}
		if root == nil {
			ws.tabs = append(ws.tabs[:i], ws.tabs[i+1:]...)
			if len(ws.tabs) == 0 {
				ws.cur = 0
				return ws.shell.showTools()
			}
			return ws.show(min(ws.cur, len(ws.tabs)-1))
		}
		t.root, t.zoom = root, false
		if t.active == id {
			t.active = -1
			if i == ws.cur {
				return ws.focus(next)
			}
			t.active = next
		}
		return nil
	}
	return nil
}

// closeAll ends every pane's program, when tt quits.
func (ws *Workspace) closeAll() {
	for id := range ws.terms {
		ws.drop(id)
	}
	ws.tabs = nil
}

func (ws *Workspace) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			return nil
		}
		ctx.Stop()
		return ws.key(ctx, m)
	case tea.PasteMsg:
		if ctx.Focused() {
			ctx.Stop()
			if t := ws.activeTerm(); t != nil {
				t.SendPaste(m.Content)
			}
		}
		return nil
	case paneExited:
		return ws.close(m.id)
	case tui.Click, tui.Drag, tui.Release, tui.Wheel, tui.Hover:
		return ws.mouse(ctx, msg)
	}
	var cmds []tea.Cmd
	for _, t := range ws.terms {
		cmds = append(cmds, t.Update(ctx, msg))
	}
	return tea.Batch(cmds...)
}

// leaderHints are the keys the leader arms, for the status bar.
func (ws *Workspace) leaderHints() string {
	if ws.resizing {
		return "resize: ←→↑↓ · enter or esc done"
	}
	return "←→↑↓ focus · HJKL swap · v split right · s split down · o rotate · r resize · z zoom · t new tab · " +
		"1-9 n p tabs · 0 tools · x close · S save layout · q quit · " + ws.leader + " sends it"
}

func (ws *Workspace) key(ctx *tui.Ctx, m tea.KeyPressMsg) tea.Cmd {
	t := ws.tab()
	key := m.String()
	if ws.resizing {
		step := map[string]struct {
			dir   host.SplitDir
			delta float64
		}{
			"left": {host.SplitRow, -0.05}, "right": {host.SplitRow, 0.05},
			"up": {host.SplitCol, -0.05}, "down": {host.SplitCol, 0.05},
			"h": {host.SplitRow, -0.05}, "l": {host.SplitRow, 0.05},
			"k": {host.SplitCol, -0.05}, "j": {host.SplitCol, 0.05},
		}
		if s, ok := step[key]; ok && t != nil {
			t.root.Resize(t.active, s.dir, s.delta)
			return nil
		}
		ws.resizing = false
		return nil
	}
	if !ws.armed {
		if key == ws.leader {
			ws.armed = true
			return nil
		}
		if at := ws.activeTerm(); at != nil {
			at.SendKey(m)
		}
		return nil
	}
	ws.armed = false
	nav := map[string]host.NavDir{
		"left": host.NavLeft, "right": host.NavRight, "up": host.NavUp, "down": host.NavDown,
		"h": host.NavLeft, "l": host.NavRight, "k": host.NavUp, "j": host.NavDown,
	}
	swap := map[string]host.NavDir{"H": host.NavLeft, "L": host.NavRight, "K": host.NavUp, "J": host.NavDown}
	switch {
	case key == ws.leader:
		if at := ws.activeTerm(); at != nil {
			at.SendLiteralKey(m)
		}
		return nil
	case key == "q":
		return tea.Quit
	case key == "0":
		return ws.shell.showTools()
	case key == "t":
		ws.shell.pickTool(ctx, "Open in a new tab", ws.open)
		return nil
	case key == "1" || key == "2" || key == "3" || key == "4" || key == "5" || key == "6" || key == "7" || key == "8" || key == "9":
		if i := int(key[0] - '1'); i < len(ws.tabs) {
			return ws.show(i)
		}
		return nil
	case key == "n" && len(ws.tabs) > 0:
		return ws.show((ws.cur + 1) % len(ws.tabs))
	case key == "p" && len(ws.tabs) > 0:
		return ws.show((ws.cur + len(ws.tabs) - 1) % len(ws.tabs))
	case t == nil:
		return nil
	}
	if d, ok := nav[key]; ok {
		return ws.focus(t.root.Navigate(t.active, d, ws.w, ws.h-1))
	}
	if d, ok := swap[key]; ok {
		if other := t.root.Navigate(t.active, d, ws.w, ws.h-1); other != t.active {
			t.root.Swap(t.active, other)
		}
		return nil
	}
	switch key {
	case "v":
		ws.shell.pickTool(ctx, "Open on the right", func(e host.Entry) tea.Cmd { return ws.split(e, host.SplitRow) })
	case "s":
		ws.shell.pickTool(ctx, "Open below", func(e host.Entry) tea.Cmd { return ws.split(e, host.SplitCol) })
	case "o":
		t.root.Rotate(t.active)
	case "r":
		ws.resizing = true
	case "z":
		t.zoom = !t.zoom
	case "x":
		return ws.close(t.active)
	case "S":
		ws.shell.saveLayout(ctx)
	}
	return nil
}

// rects are the panes of the current tab below the tab bar; one when zoomed.
func (ws *Workspace) rects() ([]host.PaneRect, []host.Divider) {
	t := ws.tab()
	if t == nil || ws.w <= 0 || ws.h <= 1 {
		return nil, nil
	}
	if t.zoom {
		return []host.PaneRect{{ID: t.active, W: ws.w, H: ws.h - 1}}, nil
	}
	return t.root.Layout(ws.w, ws.h-1)
}

// nodeRect is the box a split node covers: its leaves' boxes together.
func nodeRect(n *host.SplitNode, rs []host.PaneRect) (x0, y0, x1, y1 int) {
	x0, y0 = 1<<30, 1<<30
	for _, l := range n.Leaves() {
		for _, r := range rs {
			if r.ID == l.ID {
				x0, y0 = min(x0, r.X), min(y0, r.Y)
				x1, y1 = max(x1, r.X+r.W), max(y1, r.Y+r.H)
			}
		}
	}
	return
}

// mouse: the tab bar switches tabs; a pane's border next to another pane
// drags the split between them; a click on a pane other than the active one
// only makes it active; the rest goes to the program in the pane.
func (ws *Workspace) mouse(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	ctx.Stop()
	var x, y int
	switch m := msg.(type) {
	case tui.Click:
		x, y = m.X, m.Y
	case tui.Drag:
		x, y = m.X, m.Y
	case tui.Release:
		x, y = m.X, m.Y
	case tui.Wheel:
		x, y = m.X, m.Y
	case tui.Hover:
		x, y = m.X, m.Y
	}
	rs, ds := ws.rects()
	if ws.moving != nil {
		switch msg.(type) {
		case tui.Drag:
			x0, y0, x1, y1 := nodeRect(ws.moving.node, rs)
			if ws.moving.node.Split == host.SplitRow && x1 > x0 {
				ws.moving.node.SetRatio(float64(x-x0) / float64(x1-x0))
			} else if y1 > y0 {
				ws.moving.node.SetRatio(float64(y-1-y0) / float64(y1-y0))
			}
		case tui.Release:
			ws.moving = nil
		}
		return nil
	}
	if _, ok := msg.(tui.Click); ok {
		ctx.Focus(ctx.Node().ID)
		if y == 0 {
			for _, s := range ws.spans {
				if x >= s.from && x < s.to {
					if s.tab < 0 {
						return ws.shell.showTools()
					}
					return ws.show(s.tab)
				}
			}
			return nil
		}
		for _, d := range ds {
			if d.Start <= pos(d, x, y, false) && pos(d, x, y, false) < d.End {
				if p := pos(d, x, y, true); p == d.Pos || p == d.Pos-1 {
					ws.moving = &drag{node: d.Node}
					return nil
				}
			}
		}
		for _, r := range rs {
			if r.ID != ws.tab().active && inside(r, x, y-1) {
				return ws.focus(r.ID)
			}
		}
	}
	if y < 1 {
		return nil
	}
	for _, r := range rs {
		if !inside(r, x, y-1) {
			continue
		}
		if _, ok := msg.(tui.Wheel); !ok && r.ID != ws.tab().active {
			return nil
		}
		if t := ws.terms[r.ID]; t != nil {
			t.SendMouse(msg, x-r.X-1, y-1-r.Y-1)
		}
		return nil
	}
	return nil
}

// pos is the coordinate across a divider (along false) or along it, for its
// split's direction: side by side panes have an upright divider at x = Pos.
func pos(d host.Divider, x, y int, across bool) int {
	upright := d.Node.Split == host.SplitRow
	if upright == across {
		return x
	}
	return y - 1
}

func inside(r host.PaneRect, x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

func (ws *Workspace) Render(ctx *tui.Ctx, w, h int) string {
	ws.w, ws.h = w, h
	if h <= 0 || w <= 0 {
		return ""
	}
	lines := []string{ws.tabBar(w)}
	t := ws.tab()
	if t == nil {
		for len(lines) < h {
			lines = append(lines, strings.Repeat(" ", w))
		}
		return strings.Join(lines, "\n")
	}
	rs, _ := ws.rects()
	byID := map[int]host.PaneRect{}
	for _, r := range rs {
		byID[r.ID] = r
	}
	many := len(rs) > 1
	focused := ctx.Focused()
	var draw func(n *host.SplitNode) []string
	draw = func(n *host.SplitNode) []string {
		if t.zoom {
			n = t.root.Find(t.active)
		}
		if n.IsLeaf() {
			r := byID[n.ID]
			active := n.ID == t.active
			return ws.pane(ctx, n.ID, r.W, r.H, active && focused, many && !active)
		}
		a, b := draw(n.First), draw(n.Second)
		if n.Split == host.SplitRow {
			for i := range a {
				if i < len(b) {
					a[i] += b[i]
				}
			}
			return a
		}
		return append(a, b...)
	}
	lines = append(lines, draw(t.root)...)
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return strings.Join(lines[:h], "\n")
}

// pane draws one pane in its frame: the active one bold in the focus colour
// with a dot before its name, the others faint, their contents dimmed.
func (ws *Workspace) pane(ctx *tui.Ctx, id, w, h int, active, dim bool) []string {
	if w < 2 || h < 2 {
		out := make([]string, max(0, h))
		for i := range out {
			out[i] = strings.Repeat(" ", max(0, w))
		}
		return out
	}
	frame, title := faint, faint.Render(" "+ws.names[id]+" ")
	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	if active {
		frame, title = focusLine, focusLine.Render(" ● "+ws.names[id]+" ")
		tl, tr, bl, br, hz, vt = "┏", "┓", "┗", "┛", "━", "┃"
	}
	title = ansi.Truncate(title, w-2, "…")
	top := frame.Render(tl) + title + frame.Render(strings.Repeat(hz, max(0, w-2-lipgloss.Width(title)))+tr)
	var body []string
	if t := ws.terms[id]; t != nil {
		body = strings.Split(t.RenderPane(ctx, w-2, h-2, active, dim), "\n")
	}
	out := []string{top}
	side := frame.Render(vt)
	for i := range h - 2 {
		line := strings.Repeat(" ", w-2)
		if i < len(body) {
			line = body[i]
		}
		out = append(out, side+line+side)
	}
	return append(out, frame.Render(bl+strings.Repeat(hz, w-2)+br))
}

// tabBar is one label per tab, the current one reversed, then Tools.
func (ws *Workspace) tabBar(w int) string {
	ws.spans = ws.spans[:0]
	var b strings.Builder
	at := 0
	add := func(label string, i int, cur bool) {
		text := " " + label + " "
		if cur {
			text = widget.Selected(text)
		}
		b.WriteString(text)
		n := lipgloss.Width(text)
		ws.spans = append(ws.spans, tabSpan{at, at + n, i})
		at += n
	}
	for i, t := range ws.tabs {
		label := fmt.Sprintf("%d %s", i+1, ws.names[t.active])
		if n := len(t.root.Leaves()); n > 1 {
			label += fmt.Sprintf(" (%d)", n)
		}
		add(label, i, i == ws.cur)
	}
	add(faint.Render("Tools"), -1, false)
	line := b.String()
	return ansi.Truncate(line, w, "…") + strings.Repeat(" ", max(0, w-lipgloss.Width(line)))
}
