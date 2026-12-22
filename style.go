package tui

// Style is the box the layout engine reads. Layout only: colours belong to the
// terminal's theme.
type Style struct {
	Display   Display
	Direction Direction
	Width     Size
	Height    Size
	Grow      int
	Gap       int
	Padding   Edges
	Border    bool
	// Float takes the node out of the flow and centres it over its parent's
	// content, drawn above everything else: popups. While one is visible,
	// focus and clicks stay inside it.
	Float bool
	// At puts a Float's top-left corner on that screen cell instead of
	// centring it, moved in as far as it takes to fit: a menu at the pointer.
	At *Point
}

type Display int

const (
	DisplayFlex Display = iota
	DisplayNone
)

type Direction int

const (
	Column Direction = iota
	Row
)

type Unit int

const (
	Auto Unit = iota
	Cells
	Percent
)

type Size struct {
	Unit Unit
	N    int
}

func C(n int) Size   { return Size{Cells, n} }
func Pct(n int) Size { return Size{Percent, n} }

type Edges struct{ Top, Right, Bottom, Left int }

func All(n int) Edges { return Edges{n, n, n, n} }
