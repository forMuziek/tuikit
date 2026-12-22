package tui

type Node struct {
	Component Component
	ID        string
	// Title is drawn into the top border; a Titler component overrides it.
	Title    string
	Style    Style
	Children []*Node
	Parent   *Node
	rect     Rect
}

type Option func(*Node)

func El(c Component, opts ...Option) *Node {
	n := &Node{Component: c}
	for _, o := range opts {
		o(n)
	}
	return n
}

func ID(id string) Option { return func(n *Node) { n.ID = id } }

func Title(t string) Option { return func(n *Node) { n.Title = t } }

func With(f func(*Style)) Option { return func(n *Node) { f(&n.Style) } }

func Kids(children ...*Node) Option {
	return func(n *Node) {
		for _, c := range children {
			c.Parent = n
		}
		n.Children = append(n.Children, children...)
	}
}

func (n *Node) Rect() Rect { return n.rect }

func (n *Node) title() string {
	if t, ok := n.Component.(Titler); ok {
		if s := t.Title(); s != "" {
			return s
		}
	}
	return n.Title
}

func (n *Node) visible() bool { return n.Style.Display != DisplayNone }

// walkAll visits every node, hidden ones included, parents before children.
func (n *Node) walkAll(f func(*Node)) {
	f(n)
	for _, c := range n.Children {
		c.walkAll(f)
	}
}

// walk visits visible nodes depth-first, parents before children.
func (n *Node) walk(f func(*Node, int), depth int) {
	if !n.visible() {
		return
	}
	f(n, depth)
	for _, c := range n.Children {
		c.walk(f, depth+1)
	}
}
