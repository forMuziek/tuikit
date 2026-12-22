package tui

import "github.com/charmbracelet/x/ansi"

type Rect struct{ X, Y, W, H int }

type Point struct{ X, Y int }

func (r Rect) contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// content is the box left for Render and for children once border and padding
// are taken off.
func (n *Node) content() Rect {
	r, p := n.rect, n.Style.Padding
	if n.Style.Border {
		p = Edges{p.Top + 1, p.Right + 1, p.Bottom + 1, p.Left + 1}
	}
	r.X += p.Left
	r.Y += p.Top
	r.W = max(0, r.W-p.Left-p.Right)
	r.H = max(0, r.H-p.Top-p.Bottom)
	return r
}

// floatRect centres a floating node in r, sized by its Width and Height, else
// by its Measure plus border and padding (wide enough for its title), else
// half of r.
func floatRect(f *Node, r Rect) Rect {
	w, h := resolve(f.Style.Width, r.W), resolve(f.Style.Height, r.H)
	if w < 0 || h < 0 {
		mw, mh := r.W/2, r.H/2
		if m, ok := f.Component.(Measurer); ok {
			p := f.Style.Padding
			bx, by := p.Left+p.Right, p.Top+p.Bottom
			if f.Style.Border {
				bx, by = bx+2, by+2
			}
			cw, ch := m.Measure(r.W-bx, r.H-by)
			mw, mh = cw+bx, ch+by
			if t := f.title(); t != "" && f.Style.Border {
				mw = max(mw, ansi.StringWidth(t)+6) // ╭─ title ─╮
			}
		}
		if w < 0 {
			w = mw
		}
		if h < 0 {
			h = mh
		}
	}
	w, h = min(w, r.W), min(h, r.H)
	if at := f.Style.At; at != nil {
		x := max(r.X, min(at.X, r.X+r.W-w))
		y := at.Y
		if y+h > r.Y+r.H {
			y = at.Y - h + 1 // opens upwards, its last row on the pointer
		}
		return Rect{x, max(r.Y, min(y, r.Y+r.H-h)), w, h}
	}
	return Rect{r.X + (r.W-w)/2, r.Y + (r.H-h)/2, w, h}
}

func resolve(s Size, avail int) int {
	switch s.Unit {
	case Cells:
		return s.N
	case Percent:
		return avail * s.N / 100
	}
	return -1
}

// layout is a single-line flexbox: main-axis sizes from Width/Height, Measure or
// zero, free space shared by Grow, cross axis stretched unless sized.
func layout(n *Node, r Rect, arrange func(*Node, Rect)) {
	n.rect = r
	arrange(n, r)
	in := n.content()
	var kids []*Node
	for _, c := range n.Children {
		switch {
		case !c.visible():
		case c.Style.Float:
			layout(c, floatRect(c, in), arrange)
		default:
			kids = append(kids, c)
		}
	}
	if len(kids) == 0 {
		return
	}
	row := n.Style.Direction == Row
	main, cross := in.H, in.W
	if row {
		main, cross = in.W, in.H
	}

	sizes := make([]int, len(kids))
	free, grow := main-n.Style.Gap*(len(kids)-1), 0
	for i, k := range kids {
		s := k.Style.Height
		if row {
			s = k.Style.Width
		}
		sz := resolve(s, main)
		if sz < 0 {
			sz = 0
			if m, ok := k.Component.(Measurer); ok {
				w, h := m.Measure(in.W, in.H)
				sz = h
				if row {
					sz = w
				}
			}
		}
		sizes[i] = sz
		free -= sz
		grow += k.Style.Grow
	}
	if free > 0 && grow > 0 {
		share, rest := free/grow, free%grow
		for i, k := range kids {
			add := share * k.Style.Grow
			if rest > 0 && k.Style.Grow > 0 {
				add++
				rest--
			}
			sizes[i] += add
		}
	}
	// Overflow takes cells off the last children first; no flex-shrink yet.
	for i := len(kids) - 1; free < 0 && i >= 0; i-- {
		cut := min(sizes[i], -free)
		sizes[i] -= cut
		free += cut
	}

	pos := 0
	for i, k := range kids {
		s := k.Style.Width
		if row {
			s = k.Style.Height
		}
		cs := resolve(s, cross)
		if cs < 0 {
			cs = cross
		}
		cr := Rect{in.X, in.Y + pos, min(cs, cross), sizes[i]}
		if row {
			cr = Rect{in.X + pos, in.Y, sizes[i], min(cs, cross)}
		}
		layout(k, cr, arrange)
		pos += sizes[i] + n.Style.Gap
	}
}
