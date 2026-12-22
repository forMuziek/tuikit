package tui

import (
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// focusColor is an ANSI palette slot (bright blue), so the terminal theme picks
// the actual colour.
var focusColor = lipgloss.Color("12")

// App is the root tea.Model. Keys go to the focused node, clicks to the deepest
// node under the pointer, both bubbling to the root until a Ctx.Stop; Targeted
// goes to one node; every other message is broadcast.
type App struct {
	root    *Node
	focused *Node
	byID    map[string]*Node
	w, h    int
	clicks  clickTrack
	pressed *Node // took the last Click, so gets the Drag and Release
	hovered *Node // stopped the last Hover, so gets the Hover{Out: true}
	// still: the message changed nothing on screen (a Hover nobody marked
	// Changed), so View hands back last instead of drawing again.
	still  bool
	last   *tea.View
	fg, bg color.Color
}

func New(root *Node) *App { return &App{root: root} }

func (a *App) Init() tea.Cmd {
	a.byID = map[string]*Node{}
	var cmds []tea.Cmd
	// Hidden nodes too: a popup starts hidden and must still be found by ID.
	a.root.walkAll(func(n *Node) {
		if n.ID != "" {
			a.byID[n.ID] = n
		}
		if i, ok := n.Component.(Initer); ok {
			cmds = append(cmds, i.Init())
		}
	})
	if f := a.focusable(); len(f) > 0 {
		a.focused = f[0]
		cmds = append(cmds, a.deliver(a.focused, FocusMsg{}))
	}
	cmds = append(cmds, tea.RequestBackgroundColor, tea.RequestForegroundColor)
	return tea.Batch(cmds...)
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	before := a.focused
	a.still = false
	cmd := a.update(msg)
	if a.focused != before {
		cmd = tea.Batch(cmd, a.deliver(before, BlurMsg{}), a.deliver(a.focused, FocusMsg{}))
	}
	return a, cmd
}

func (a *App) deliver(n *Node, msg tea.Msg) tea.Cmd {
	if n == nil {
		return nil
	}
	return n.Component.Update(&Ctx{app: a, node: n}, msg)
}

func (a *App) update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
	case tea.BackgroundColorMsg:
		a.bg = m.Color
	case tea.ForegroundColorMsg:
		a.fg = m.Color
	case tea.BlurMsg: // the terminal lost focus: the pointer is elsewhere
		a.unhover(nil)
	case tea.KeyPressMsg:
		from := a.focused
		if from == nil {
			from = a.root
		}
		cmd, stopped := a.bubble(from, msg)
		if stopped {
			return cmd
		}
		switch m.String() {
		case "ctrl+c":
			return tea.Quit
		case "tab":
			a.moveFocus(1)
		case "shift+tab":
			a.moveFocus(-1)
		case "right", "l":
			a.stepPane(1)
		case "left", "h":
			a.stepPane(-1)
		}
		return cmd
	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return a.mouse(msg)
	case Targeted:
		if n := a.byID[m.To]; n != nil {
			return n.Component.Update(&Ctx{app: a, node: n}, m.Msg)
		}
		return nil
	}
	var cmds []tea.Cmd
	a.root.walk(func(n *Node, _ int) {
		cmds = append(cmds, n.Component.Update(&Ctx{app: a, node: n}, msg))
	}, 0)
	return tea.Batch(cmds...)
}

func (a *App) bubble(n *Node, msg tea.Msg) (tea.Cmd, bool) {
	var cmds []tea.Cmd
	for ; n != nil; n = n.Parent {
		ctx := &Ctx{app: a, node: n}
		cmds = append(cmds, n.Component.Update(ctx, msg))
		if ctx.stopped {
			return tea.Batch(cmds...), true
		}
	}
	return tea.Batch(cmds...), false
}

// scope is the open popup, if any (the last visible floating node), else the
// root: focus and clicks are confined to it.
func (a *App) scope() *Node {
	scope := a.root
	a.root.walk(func(n *Node, _ int) {
		if n.Style.Float {
			scope = n
		}
	}, 0)
	return scope
}

func (n *Node) within(anc *Node) bool {
	for ; n != nil; n = n.Parent {
		if n == anc {
			return true
		}
	}
	return false
}

func (a *App) focusable() []*Node {
	var out []*Node
	a.scope().walk(func(n *Node, _ int) {
		if f, ok := n.Component.(Focusable); ok && f.Focusable() {
			out = append(out, n)
		}
	}, 0)
	return out
}

// stepped are the focusable nodes Tab and the arrows go through.
func (a *App) stepped() []*Node {
	var out []*Node
	for _, n := range a.focusable() {
		if u, ok := n.Component.(Unstepped); ok && u.Unstepped() {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (a *App) moveFocus(d int) {
	f := a.stepped()
	if len(f) == 0 {
		return
	}
	i := 0
	for j, n := range f {
		if n == a.focused {
			i = (j + d + len(f)) % len(f)
		}
	}
	a.focused = f[i]
}

// stepPane moves focus to the next or previous pane, without wrapping, for
// arrow keys nothing used. Panes are the bordered focusable nodes, so a
// prompt in a status line is not one.
func (a *App) stepPane(d int) {
	var panes []*Node
	for _, n := range a.stepped() {
		if n.Style.Border {
			panes = append(panes, n)
		}
	}
	for i, n := range panes {
		if n == a.focused && i+d >= 0 && i+d < len(panes) {
			a.focused = panes[i+d]
			return
		}
	}
}

func (a *App) hit(x, y int) *Node {
	var deepest *Node
	a.root.walk(func(n *Node, _ int) {
		if n.rect.contains(x, y) {
			deepest = n
		}
	}, 0)
	return deepest
}

// Focus shows in shape and weight, so it reads on any theme: the focused box
// is thick, palette blue and bold-titled; the others are rounded and faint.
var (
	focusBorder = lipgloss.ThickBorder()
	idleBorder  = lipgloss.RoundedBorder()
	focusLine   = lipgloss.NewStyle().Foreground(focusColor)
	idleLine    = lipgloss.NewStyle().Faint(true)
)

const thumbRune = "█"

// scrollThumb says which of track rows the thumb covers: its length is the
// visible share of the content, its place the scroll position. Nothing when
// everything fits or c does not scroll.
func scrollThumb(c Component, track int) func(int) string {
	none := func(int) string { return "" }
	s, ok := c.(Scroller)
	if !ok {
		return none
	}
	off, vis, total := s.Scroll()
	if total <= vis || vis <= 0 || track <= 0 {
		return none
	}
	size := max(1, track*vis/total)
	start := (track - size) * off / (total - vis)
	marked := map[int]bool{}
	if m, ok := c.(Marker); ok {
		for _, r := range m.Marks() {
			marked[min(track-1, r*track/total)] = true
		}
	}
	return func(row int) string {
		switch {
		case marked[row] && row >= start && row < start+size:
			return markInThumb
		case marked[row]:
			return markRune
		case row >= start && row < start+size:
			return thumbRune
		}
		return ""
	}
}

// markRune shows a Marker's place in the track; inside the thumb it is a
// notch, so both stay readable.
const (
	markRune    = "◆"
	markInThumb = "▒"
)

// frame draws the border around an already sized box of w-2 by h-2 cells,
// with the title, if any, set into the top edge: ╭─ Title ───╮. The border is
// drawn by hand because lipgloss can colour a border but not make it faint.
func frame(inner, title string, w, h int, focused bool, thumb func(row int) string) string {
	b, line := idleBorder, idleLine
	if focused {
		b, line = focusBorder, focusLine
	}
	top := line.Render(b.TopLeft + strings.Repeat(b.Top, w-2) + b.TopRight)
	if room := w - 6; title != "" && room >= 1 {
		title = ansi.Truncate(title, room, "…")
		if focused {
			title = lipgloss.NewStyle().Bold(true).Render(title)
		}
		fill := w - 5 - lipgloss.Width(title)
		top = line.Render(b.TopLeft+b.Top) + " " + title + " " + line.Render(strings.Repeat(b.Top, fill)+b.TopRight)
	}
	var out strings.Builder
	out.WriteString(top)
	left, right := line.Render(b.Left), line.Render(b.Right)
	for i, l := range strings.Split(inner, "\n")[:h-2] {
		r := right
		if t := thumb(i); t != "" {
			r = line.Render(t)
		}
		out.WriteString("\n" + left + l + r)
	}
	out.WriteString("\n" + line.Render(b.BottomLeft+strings.Repeat(b.Bottom, w-2)+b.BottomRight))
	return out.String()
}

// Still says the last message left the screen as it was.
func (a *App) Still() bool { return a.still }

func (a *App) View() tea.View {
	if a.still && a.last != nil {
		return *a.last
	}
	layout(a.root, Rect{0, 0, a.w, a.h}, func(n *Node, r Rect) {
		if ar, ok := n.Component.(Arranger); ok {
			ar.Arrange(&Ctx{app: a, node: n}, r.W, r.H)
		}
	})
	var layers []*lipgloss.Layer
	a.root.walk(func(n *Node, depth int) {
		r := n.rect
		if r.W <= 0 || r.H <= 0 {
			return
		}
		c := n.content()
		body := n.Component.Render(&Ctx{app: a, node: n}, c.W, c.H)
		w, h := r.W, r.H
		if n.Style.Border {
			w, h = w-2, h-2
		}
		if w <= 0 || h <= 0 {
			return
		}
		p := n.Style.Padding
		var out string
		if ex, ok := n.Component.(Exact); ok && ex.Exact() && p == (Edges{}) {
			out = body
		} else {
			out = lipgloss.NewStyle().
				Width(w).Height(h).MaxWidth(w).MaxHeight(h).
				Padding(p.Top, p.Right, p.Bottom, p.Left).
				Render(body)
		}
		if n.Style.Border {
			out = frame(out, n.title(), r.W, r.H, n == a.focused, scrollThumb(n.Component, r.H-2))
		}
		z := depth
		for p := n; p != nil; p = p.Parent {
			if p.Style.Float {
				z += 1000
				break
			}
		}
		layers = append(layers, lipgloss.NewLayer(out).X(r.X).Y(r.Y).Z(z))
	}, 0)
	v := tea.NewView(lipgloss.NewCompositor(layers...).Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.ReportFocus = true
	a.last = &v
	return v
}
