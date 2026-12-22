package tui

import (
	"fmt"
	"image/color"

	tea "charm.land/bubbletea/v2"
)

// Component mutates itself in Update rather than returning a new model: the tree
// owns the components, so the Elm-style return value would only be type-asserted
// and stored back.
type Component interface {
	Update(ctx *Ctx, msg tea.Msg) tea.Cmd
	// Render draws into the content box the layout assigned; overflow is clipped.
	Render(ctx *Ctx, w, h int) string
}

type Initer interface{ Init() tea.Cmd }

type Focusable interface{ Focusable() bool }

// Unstepped is a focusable component Tab and the arrows pass over: it is
// focused only by a click or Ctx.Focus (a shell, whose own keys would keep
// it).
type Unstepped interface{ Unstepped() bool }

// Scroller reports what part of its content the last Render showed: the first
// row, how many rows fit, and how many there are. A bordered node draws a
// scroll thumb in its right edge from it when not everything fits.
type Scroller interface {
	Scroll() (offset, visible, total int)
}

// Marker is a Scroller with places worth finding, such as the changes in a
// diff: rows of its content, marked in the scrollbar track.
type Marker interface {
	Marks() []int
}

// Arranger adjusts its children's Style for the size it was given, just
// before they are laid out: the hook for layouts that change with the terminal
// size or with focus.
type Arranger interface{ Arrange(ctx *Ctx, w, h int) }

// Titler gives a title that changes with the component's state, such as the
// name of what it is showing.
type Titler interface{ Title() string }

// Measurer gives a preferred size for Auto width or height.
type Measurer interface {
	Measure(maxW, maxH int) (w, h int)
}

type Ctx struct {
	app     *App
	node    *Node
	stopped bool
}

func (c *Ctx) Node() *Node { return c.node }

func (c *Ctx) Focused() bool { return c.app.focused == c.node }

// FocusedID is the ID of the focused node, empty when it has none.
func (c *Ctx) FocusedID() string {
	if c.app.focused == nil {
		return ""
	}
	return c.app.focused.ID
}

// Changed says a Hover changed what the node draws. Without it a Hover
// does not redraw the screen: the pointer moves over many cells, few of
// which change anything.
func (c *Ctx) Changed() { c.app.still = false }

// Colors returns the terminal's reported foreground and background colours
// (from OSC 10/11), or nil when unknown.
func (c *Ctx) Colors() (fg, bg color.Color) { return c.app.fg, c.app.bg }

// HoverSGR is the escape sequence that sets the background of a row under
// the pointer: the terminal's own background with a tenth of its foreground
// mixed in, so it follows the theme, lighter on a dark one and darker on a
// light one. A terminal that does not say its colours gets the palette's
// bright black.
func (c *Ctx) HoverSGR() string {
	if c.app.fg == nil || c.app.bg == nil {
		return "\x1b[100m"
	}
	fr, fg, fb, _ := c.app.fg.RGBA()
	br, bg, bb, _ := c.app.bg.RGBA()
	mix := func(f, b uint32) uint32 { return (f*hoverMix + b*(100-hoverMix)) / 100 >> 8 }
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", mix(fr, br), mix(fg, bg), mix(fb, bb))
}

// hoverMix is the share of the foreground, in percent, in a hovered row's
// background.
const hoverMix = 10

// Stop keeps a key or mouse event from bubbling to the parent.
func (c *Ctx) Stop() { c.stopped = true }

// FocusedNode is the focused node, to give focus back to with FocusNode.
func (c *Ctx) FocusedNode() *Node { return c.app.focused }

func (c *Ctx) FocusNode(n *Node) {
	if n != nil {
		c.app.focused = n
	}
}

func (c *Ctx) Focus(id string) {
	if n := c.app.byID[id]; n != nil {
		c.app.focused = n
	}
}

// FocusMsg and BlurMsg go to a node when it gains or loses focus, after the
// update that moved it.
type (
	FocusMsg struct{}
	BlurMsg  struct{}
)

// Targeted is delivered only to the node with ID To.
type Targeted struct {
	To  string
	Msg tea.Msg
}

func Send(id string, msg tea.Msg) tea.Cmd {
	return func() tea.Msg { return Targeted{id, msg} }
}

// Box is a plain container.
type Box struct{}

func (*Box) Update(*Ctx, tea.Msg) tea.Cmd { return nil }
func (*Box) Render(*Ctx, int, int) string { return "" }

// Command is an action offered in a command palette.
type Command struct {
	Label string
	// Key is the shortcut shown beside the label, if the action has one.
	Key string
	Do  func(ctx *Ctx) tea.Cmd
}

// CommandGroup is commands under one heading.
type CommandGroup struct {
	Name     string
	Commands []Command
}

// Commander offers commands for the palette while it or something inside it
// has focus: a pane its own, the app its global ones.
type Commander interface {
	Commands() []CommandGroup
}

// Commands gathers what the focused node and its ancestors offer, the most
// specific first: what a palette shows, scoped to where the user is.
// A group named as one already gathered is left out: a pane may offer one
// of the app's groups as its own, first.
func (c *Ctx) Commands() []CommandGroup {
	var out []CommandGroup
	seen := map[string]bool{}
	for n := c.app.focused; n != nil; n = n.Parent {
		if cm, ok := n.Component.(Commander); ok {
			for _, g := range cm.Commands() {
				if len(g.Commands) > 0 && !seen[g.Name] {
					seen[g.Name] = true
					out = append(out, g)
				}
			}
		}
	}
	return out
}

// Exact is a component whose Render fills its content box exactly: h lines,
// each w cells wide. The layout then uses the text as it is instead of
// measuring and padding it, which for long coloured output (pictures) is
// most of the cost of drawing a frame.
type Exact interface {
	Exact() bool
}
