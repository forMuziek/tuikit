package host

import (
	"math"
	"slices"
	"strings"
)

type SplitDir string

const (
	SplitRow SplitDir = "row"
	SplitCol SplitDir = "column"
)

type NavDir int

const (
	NavLeft NavDir = iota
	NavRight
	NavUp
	NavDown
)

const (
	minRatio = 0.15
	maxRatio = 0.85
)

// SplitNode is either a leaf pane (First == nil && Second == nil) or a binary
// split dividing its box along Split at Ratio.
type SplitNode struct {
	ID     int
	Tool   string
	Args   []string
	Dir    string
	Split  SplitDir
	Ratio  float64
	First  *SplitNode
	Second *SplitNode
}

// PaneRect is a leaf pane's outer rectangle (including its border) inside the
// PaneArea content box.
type PaneRect struct {
	ID         int
	X, Y, W, H int
}

// Divider is the shared boundary between a branch's First and Second children,
// used for mouse drag hit-testing. Horizontal means a horizontal line (between
// top and bottom panes, i.e. SplitCol); Pos is its Y coordinate, Start..End X.
type Divider struct {
	Node       *SplitNode
	Horizontal bool
	Pos        int
	Start, End int
}

func NewLeaf(id int, tool string, args []string, dir string) *SplitNode {
	return &SplitNode{
		ID:   id,
		Tool: tool,
		Args: slices.Clone(args),
		Dir:  dir,
	}
}

func (n *SplitNode) IsLeaf() bool {
	return n != nil && n.First == nil && n.Second == nil
}

func (n *SplitNode) Find(id int) *SplitNode {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		if n.ID == id {
			return n
		}
		return nil
	}
	if f := n.First.Find(id); f != nil {
		return f
	}
	return n.Second.Find(id)
}

func (n *SplitNode) Leaves() []*SplitNode {
	var out []*SplitNode
	var walk func(*SplitNode)
	walk = func(cur *SplitNode) {
		if cur == nil {
			return
		}
		if cur.IsLeaf() {
			out = append(out, cur)
			return
		}
		walk(cur.First)
		walk(cur.Second)
	}
	walk(n)
	return out
}

func clampRatio(r float64) float64 {
	if r == 0 || math.IsNaN(r) {
		return 0.5
	}
	if r < minRatio {
		return minRatio
	}
	if r > maxRatio {
		return maxRatio
	}
	return r
}

// Layout partitions (0, 0, w, h) across all leaf panes with no gaps and
// returns every pane rect and internal split divider.
func (n *SplitNode) Layout(w, h int) ([]PaneRect, []Divider) {
	if n == nil || w <= 0 || h <= 0 {
		return nil, nil
	}
	var rects []PaneRect
	var divs []Divider
	var walk func(cur *SplitNode, x, y, cw, ch int)
	walk = func(cur *SplitNode, x, y, cw, ch int) {
		if cur == nil {
			return
		}
		if cur.IsLeaf() {
			rects = append(rects, PaneRect{ID: cur.ID, X: x, Y: y, W: cw, H: ch})
			return
		}
		r := clampRatio(cur.Ratio)
		if cur.Split == SplitCol {
			h1 := int(math.Round(float64(ch) * r))
			if ch >= 2 {
				h1 = max(1, min(ch-1, h1))
			}
			h2 := ch - h1
			divs = append(divs, Divider{Node: cur, Horizontal: true, Pos: y + h1, Start: x, End: x + cw})
			walk(cur.First, x, y, cw, h1)
			walk(cur.Second, x, y+h1, cw, h2)
			return
		}
		w1 := int(math.Round(float64(cw) * r))
		if cw >= 2 {
			w1 = max(1, min(cw-1, w1))
		}
		w2 := cw - w1
		divs = append(divs, Divider{Node: cur, Horizontal: false, Pos: x + w1, Start: y, End: y + ch})
		walk(cur.First, x, y, w1, ch)
		walk(cur.Second, x+w1, y, w2, ch)
	}
	walk(n, 0, 0, w, h)
	return rects, divs
}

// SplitPane replaces the targetID leaf in-place with a branch holding the original
// leaf as First and newLeaf as Second.
func (n *SplitNode) SplitPane(targetID int, dir SplitDir, newLeaf *SplitNode) bool {
	if n == nil || newLeaf == nil {
		return false
	}
	target := n.Find(targetID)
	if target == nil || !target.IsLeaf() {
		return false
	}
	if dir != SplitCol {
		dir = SplitRow
	}
	orig := &SplitNode{
		ID:   target.ID,
		Tool: target.Tool,
		Args: slices.Clone(target.Args),
		Dir:  target.Dir,
	}
	*target = SplitNode{
		Split:  dir,
		Ratio:  0.5,
		First:  orig,
		Second: newLeaf,
	}
	return true
}

// ClosePane removes targetID from root, promoting its sibling. It returns the
// updated root (nil when the last pane closed) and the ID of the nearest leaf
// to focus next.
func ClosePane(root *SplitNode, targetID int) (newRoot *SplitNode, nextFocusID int, ok bool) {
	if root == nil {
		return nil, 0, false
	}
	if root.IsLeaf() {
		if root.ID == targetID {
			return nil, 0, true
		}
		return root, root.ID, false
	}
	if root.First.IsLeaf() && root.First.ID == targetID {
		return root.Second, firstLeafID(root.Second), true
	}
	if root.Second.IsLeaf() && root.Second.ID == targetID {
		return root.First, lastLeafID(root.First), true
	}
	if nr, next, closed := ClosePane(root.First, targetID); closed {
		root.First = nr
		return root, next, true
	}
	if nr, next, closed := ClosePane(root.Second, targetID); closed {
		root.Second = nr
		return root, next, true
	}
	return root, 0, false
}

func firstLeafID(n *SplitNode) int {
	for n != nil && !n.IsLeaf() {
		n = n.First
	}
	if n == nil {
		return 0
	}
	return n.ID
}

func lastLeafID(n *SplitNode) int {
	for n != nil && !n.IsLeaf() {
		n = n.Second
	}
	if n == nil {
		return 0
	}
	return n.ID
}

// SetRatio updates a branch node's ratio clamped to [0.15, 0.85].
func (n *SplitNode) SetRatio(ratio float64) {
	if n == nil || n.IsLeaf() {
		return
	}
	n.Ratio = clampRatio(ratio)
}

// Resize adjusts the nearest ancestor split of targetID matching dir by delta
// (positive grows targetID's side, negative shrinks it).
func (n *SplitNode) Resize(targetID int, dir SplitDir, delta float64) bool {
	if n == nil || n.IsLeaf() {
		return false
	}
	var branch *SplitNode
	inSecond := false
	var walk func(cur *SplitNode) bool
	walk = func(cur *SplitNode) bool {
		if cur == nil {
			return false
		}
		if cur.IsLeaf() {
			return cur.ID == targetID
		}
		if walk(cur.First) {
			if branch == nil && cur.Split == dir {
				branch, inSecond = cur, false
			}
			return true
		}
		if walk(cur.Second) {
			if branch == nil && cur.Split == dir {
				branch, inSecond = cur, true
			}
			return true
		}
		return false
	}
	if !walk(n) || branch == nil {
		return false
	}
	d := delta
	if inSecond {
		d = -delta
	}
	branch.Ratio = clampRatio(clampRatio(branch.Ratio) + d)
	return true
}

// Swap exchanges two leaves in-place, preserving each leaf's ID so external
// ID -> *Terminal maps stay valid.
func (n *SplitNode) Swap(idA, idB int) bool {
	if n == nil || idA == idB {
		return false
	}
	a, b := n.Find(idA), n.Find(idB)
	if a == nil || b == nil || !a.IsLeaf() || !b.IsLeaf() {
		return false
	}
	*a, *b = *b, *a
	return true
}

// Rotate flips the parent branch of targetID between SplitRow and SplitCol.
func (n *SplitNode) Rotate(targetID int) bool {
	if n == nil || n.IsLeaf() {
		return false
	}
	var parent *SplitNode
	var walk func(cur, par *SplitNode) bool
	walk = func(cur, par *SplitNode) bool {
		if cur == nil {
			return false
		}
		if cur.IsLeaf() {
			if cur.ID == targetID {
				parent = par
				return true
			}
			return false
		}
		return walk(cur.First, cur) || walk(cur.Second, cur)
	}
	if !walk(n, nil) || parent == nil {
		return false
	}
	if parent.Split == SplitCol {
		parent.Split = SplitRow
	} else {
		parent.Split = SplitCol
	}
	return true
}

// Navigate returns the ID of the nearest pane in dir from fromID at size w×h,
// or fromID when no pane lies in that direction.
func (n *SplitNode) Navigate(fromID int, dir NavDir, w, h int) int {
	rects, _ := n.Layout(w, h)
	var from PaneRect
	found := false
	for _, r := range rects {
		if r.ID == fromID {
			from, found = r, true
			break
		}
	}
	if !found {
		return fromID
	}
	fcx, fcy := from.X*2+from.W, from.Y*2+from.H
	bestID, bestDist := fromID, math.MaxInt
	for _, r := range rects {
		if r.ID == fromID {
			continue
		}
		var primary, secondary int
		switch dir {
		case NavLeft:
			if r.X+r.W > from.X {
				continue
			}
			if r.Y+r.H <= from.Y || r.Y >= from.Y+from.H {
				continue
			}
			primary = from.X - (r.X + r.W)
			secondary = abs(r.Y*2+r.H - fcy)
		case NavRight:
			if r.X < from.X+from.W {
				continue
			}
			if r.Y+r.H <= from.Y || r.Y >= from.Y+from.H {
				continue
			}
			primary = r.X - (from.X + from.W)
			secondary = abs(r.Y*2+r.H - fcy)
		case NavUp:
			if r.Y+r.H > from.Y {
				continue
			}
			if r.X+r.W <= from.X || r.X >= from.X+from.W {
				continue
			}
			primary = from.Y - (r.Y + r.H)
			secondary = abs(r.X*2+r.W - fcx)
		case NavDown:
			if r.Y < from.Y+from.H {
				continue
			}
			if r.X+r.W <= from.X || r.X >= from.X+from.W {
				continue
			}
			primary = r.Y - (from.Y + from.H)
			secondary = abs(r.X*2+r.W - fcx)
		}
		dist := primary*10000 + secondary
		if dist < bestDist {
			bestDist, bestID = dist, r.ID
		}
	}
	return bestID
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// ToSpec converts the split tree to a serializable PaneSpec for tt.yaml.
func (n *SplitNode) ToSpec() *PaneSpec {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		return &PaneSpec{
			Tool: n.Tool,
			Args: slices.Clone(n.Args),
			Dir:  n.Dir,
		}
	}
	return &PaneSpec{
		Split:  string(n.Split),
		Ratio:  clampRatio(n.Ratio),
		First:  n.First.ToSpec(),
		Second: n.Second.ToSpec(),
	}
}

// FromSpec builds a live SplitNode tree from a saved PaneSpec, assigning
// sequential leaf IDs starting from *nextID (incrementing *nextID per leaf).
func FromSpec(spec *PaneSpec, nextID *int) *SplitNode {
	if spec == nil {
		return nil
	}
	if spec.First != nil && spec.Second != nil {
		dir := SplitRow
		if strings.EqualFold(spec.Split, string(SplitCol)) {
			dir = SplitCol
		}
		return &SplitNode{
			Split:  dir,
			Ratio:  clampRatio(spec.Ratio),
			First:  FromSpec(spec.First, nextID),
			Second: FromSpec(spec.Second, nextID),
		}
	}
	id := 1
	if nextID != nil {
		if *nextID <= 0 {
			*nextID = 1
		}
		id = *nextID
		*nextID++
	}
	return NewLeaf(id, spec.Tool, spec.Args, spec.Dir)
}

// UpsertLayout replaces an existing layout with the same Name (case-insensitive)
// or appends a new one.
func (c *Config) UpsertLayout(l Layout) {
	l.Name = strings.TrimSpace(l.Name)
	if l.Name == "" {
		return
	}
	for i := range c.Layouts {
		if strings.EqualFold(c.Layouts[i].Name, l.Name) {
			c.Layouts[i] = l
			return
		}
	}
	c.Layouts = append(c.Layouts, l)
}

func (c *Config) RemoveLayout(name string) bool {
	for i, l := range c.Layouts {
		if strings.EqualFold(l.Name, name) {
			c.Layouts = append(c.Layouts[:i], c.Layouts[i+1:]...)
			return true
		}
	}
	return false
}

func FindLayout(cfg Config, name string) (Layout, bool) {
	q := strings.TrimSpace(name)
	if q == "" {
		return Layout{}, false
	}
	for _, l := range cfg.Layouts {
		if strings.EqualFold(l.Name, q) {
			return l, true
		}
	}
	return Layout{}, false
}
