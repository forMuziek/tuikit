package widget

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
)

type LatLon struct{ Lat, Lon float64 }

type Place struct {
	Name string
	LatLon
	// Strong draws the name in bold, for the one place a reader looks for first.
	Strong bool
}

// FieldMap draws a field over a latitude/longitude box, north up, the way a
// weather radar does: each cell two pixels of colour (▀), outlines in Braille
// dots over them, arrows for a vector field, and named places. The box keeps
// its shape: longitude is shrunk by the cosine of the middle latitude.
//
// Colours are 256-colour palette slots from a Scale. Where Paint gives none
// the terminal's own background shows.
type FieldMap struct {
	South, West, North, East float64
	// Paint is the palette slot for a point, -1 for none.
	Paint func(p LatLon) int
	// Water marks unpainted cells over water with a faint stipple, so a dry
	// map still shows where the land ends. It is asked once per map size, so
	// its answer must not change.
	Water func(p LatLon) bool
	// Arrow is the direction an arrow at p points, degrees clockwise from
	// north, and whether it is drawn heavy; nil or !ok draws none.
	Arrow func(p LatLon) (deg float64, heavy, ok bool)
	// Lines are drawn as given; Faint ones stay in the back.
	Lines      [][]LatLon
	FaintLines [][]LatLon
	// Places are marked with a dot; with Labels named too, then Note. Earlier
	// places win where labels would collide.
	Places []Place
	Labels bool
	Note   func(p Place) string
	// Selected is marked with ◆.
	Selected *LatLon
	Caption  string
	// Notice is drawn boxed in the middle of the map.
	Notice *Notice
	// OnHover gets the point under the pointer, in false once it leaves.
	OnHover func(ctx *tui.Ctx, p LatLon, in bool) tea.Cmd
	// OnClick gets the point clicked or dragged over with the left button.
	OnClick func(ctx *tui.Ctx, p LatLon) tea.Cmd
	// Key stands for everything Paint, Arrow and Note read, which the map
	// cannot see into: with the same Key and size, Render gives its last
	// drawing again. Change it whenever what they return would.
	Key string

	ox, oy, cols, rows int
	drawn              string // Key and size out was drawn for
	out                string

	// water is Water for each cell, for the cols×rows it was asked at.
	water                []bool
	waterCols, waterRows int
	// hover is the cell under the pointer, so moving within one is no
	// change; hovering says there is one.
	hover    tui.Point
	hovering bool
}

func (*FieldMap) Focusable() bool { return true }

func (m *FieldMap) Title() string { return m.Caption }

func (*FieldMap) Exact() bool { return true }

func (m *FieldMap) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Hover:
		if m.OnHover == nil {
			return nil
		}
		ctx.Stop()
		p, in := m.point(msg.X, msg.Y)
		in = in && !msg.Out
		at := tui.Point{X: msg.X, Y: msg.Y}
		if in == m.hovering && (!in || at == m.hover) {
			return nil
		}
		m.hover, m.hovering = at, in
		ctx.Changed()
		return m.OnHover(ctx, p, in)
	case tui.Click:
		if msg.Button != tea.MouseLeft || m.OnClick == nil {
			return nil
		}
		if p, in := m.point(msg.X, msg.Y); in {
			ctx.Stop()
			return m.OnClick(ctx, p)
		}
	case tui.Drag:
		if p, in := m.point(msg.X, msg.Y); in && m.OnClick != nil {
			return m.OnClick(ctx, p)
		}
	}
	return nil
}

// fit sizes the map into w×h cells: a cell is about twice as tall as wide.
func (m *FieldMap) fit(w, h int) {
	mid := (m.South + m.North) / 2 * math.Pi / 180
	gw, gh := (m.East-m.West)*math.Cos(mid), m.North-m.South
	cols, rows := w, int(float64(w)*gh/gw/2+0.5)
	if rows > h {
		rows, cols = h, int(float64(h)*gw/gh*2+0.5)
	}
	m.cols, m.rows = max(1, min(cols, w)), max(1, min(rows, h))
	m.ox, m.oy = (w-m.cols)/2, (h-m.rows)/2
}

// at is the point at map cell coordinates, fractional.
func (m *FieldMap) at(x, y float64) LatLon {
	return LatLon{
		m.North - y/float64(m.rows)*(m.North-m.South),
		m.West + x/float64(m.cols)*(m.East-m.West),
	}
}

func (m *FieldMap) cellOf(p LatLon) (x, y float64) {
	return (p.Lon - m.West) / (m.East - m.West) * float64(m.cols),
		(m.North - p.Lat) / (m.North - m.South) * float64(m.rows)
}

// point is the place under a cell of the content box, as the last Render
// laid the map out.
func (m *FieldMap) point(x, y int) (LatLon, bool) {
	x, y = x-m.ox, y-m.oy
	if m.cols == 0 || x < 0 || y < 0 || x >= m.cols || y >= m.rows {
		return LatLon{}, false
	}
	return m.at(float64(x)+0.5, float64(y)+0.5), true
}

type mapCell struct {
	top, bottom int
	dots        rune
	faintDots   bool // every dot came from a faint line
	glyph       string
	bold        bool
	stipple     bool
	taken       bool // by a place or its label
	room        bool // kept clear around a label, so labels do not stack
}

func (m *FieldMap) paint(x, y float64) int {
	if m.Paint == nil {
		return -1
	}
	return m.Paint(m.at(x, y))
}

func (m *FieldMap) Render(_ *tui.Ctx, w, h int) string {
	if w < 1 || h < 1 {
		return ""
	}
	key := fmt.Sprintf("%s %d %d", m.Key, w, h)
	if m.Notice != nil {
		key += " " + m.Notice.Text + " " + m.Notice.Detail
	}
	if key == m.drawn {
		return m.out
	}
	m.fit(w, h)
	m.askWater()
	cells := make([][]mapCell, m.rows)
	for r := range cells {
		cells[r] = make([]mapCell, m.cols)
		for c := range cells[r] {
			x, y := float64(c)+0.5, float64(r)
			cl := &cells[r][c]
			cl.top, cl.bottom = m.paint(x, y+0.25), m.paint(x, y+0.75)
			cl.stipple = m.water != nil && cl.top < 0 && cl.bottom < 0 && m.water[r*m.cols+c]
		}
	}
	m.drawLines(cells, m.FaintLines, true)
	m.drawLines(cells, m.Lines, false)
	m.drawArrows(cells)
	m.drawPlaces(cells)
	if s := m.Selected; s != nil {
		x, y := m.cellOf(*s)
		if c, r := int(x), int(y); x >= 0 && y >= 0 && c < m.cols && r < m.rows {
			cells[r][c].glyph, cells[r][c].bold = "◆", true
		}
	}

	var box []string
	nx, ny, nw := 0, 0, 0
	if n := m.Notice; n != nil && m.cols >= 16 && m.rows >= 5 {
		nw = min(m.cols-4, 48)
		box = strings.Split(n.View(nw, max(1, m.rows-4)), "\n")
		nx, ny = (m.cols-nw)/2, max(0, (m.rows-len(box))/2)
	}

	blank := strings.Repeat(" ", w)
	left, right := strings.Repeat(" ", m.ox), strings.Repeat(" ", w-m.cols-m.ox)
	lines := make([]string, h)
	for i := range lines {
		r := i - m.oy
		switch {
		case r < 0 || r >= m.rows:
			lines[i] = blank
		case r >= ny && r < ny+len(box):
			lines[i] = left + mapRow(cells[r][:nx]) + box[r-ny] + mapRow(cells[r][nx+nw:]) + right
		default:
			lines[i] = left + mapRow(cells[r]) + right
		}
	}
	m.drawn, m.out = key, strings.Join(lines, "\n")
	return m.out
}

// askWater fills the stipple mask for the size the map was fitted to: every
// other cell, so the sea reads as dotted rather than grey.
func (m *FieldMap) askWater() {
	if m.Water == nil {
		m.water = nil
		return
	}
	if m.water != nil && m.waterCols == m.cols && m.waterRows == m.rows {
		return
	}
	m.water = make([]bool, m.cols*m.rows)
	for r := range m.rows {
		for c := range m.cols {
			if (r+c)%2 == 0 {
				m.water[r*m.cols+c] = m.Water(m.at(float64(c)+0.5, float64(r)+0.5))
			}
		}
	}
	m.waterCols, m.waterRows = m.cols, m.rows
}

var brailleBits = [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}

// drawLines rasterises outlines at Braille resolution, 2×4 dots a cell. Faint
// lines go first, so a cell a strong line also crosses is drawn strong.
func (m *FieldMap) drawLines(cells [][]mapCell, lines [][]LatLon, faint bool) {
	dot := func(px, py int) {
		if px >= 0 && py >= 0 && px < 2*m.cols && py < 4*m.rows {
			cl := &cells[py/4][px/2]
			cl.faintDots = faint && (cl.dots == 0 || cl.faintDots)
			cl.dots |= brailleBits[px%2][py%4]
		}
	}
	for _, line := range lines {
		for k := 1; k < len(line); k++ {
			x0, y0 := m.cellOf(line[k-1])
			x1, y1 := m.cellOf(line[k])
			x0, y0, x1, y1 = 2*x0, 4*y0, 2*x1, 4*y1
			n := int(math.Ceil(max(math.Abs(x1-x0), math.Abs(y1-y0)))) + 1
			for s := 0; s <= n; s++ {
				t := float64(s) / float64(n)
				dot(int(math.Floor(x0+(x1-x0)*t)), int(math.Floor(y0+(y1-y0)*t)))
			}
		}
	}
}

var (
	thinArrows  = [8]string{"↑", "↗", "→", "↘", "↓", "↙", "←", "↖"}
	heavyArrows = [8]string{"⇑", "⇗", "⇒", "⇘", "⇓", "⇙", "⇐", "⇖"}
)

// Arrow is the eight-way arrow for a direction in degrees clockwise from
// north, heavy for a strong vector.
func Arrow(deg float64, heavy bool) string {
	i := int(math.Mod(deg+22.5+720, 360)/45) % 8
	if heavy {
		return heavyArrows[i]
	}
	return thinArrows[i]
}

// drawArrows puts an arrow every 6 columns and 3 rows, about square on
// screen, shifted every other band so they do not form columns.
func (m *FieldMap) drawArrows(cells [][]mapCell) {
	if m.Arrow == nil {
		return
	}
	for r := 1; r < m.rows; r += 3 {
		for c := 2 + r/3%2*3; c < m.cols; c += 6 {
			deg, heavy, ok := m.Arrow(m.at(float64(c)+0.5, float64(r)+0.5))
			if !ok {
				continue
			}
			cells[r][c].glyph, cells[r][c].bold = Arrow(deg, heavy), heavy
		}
	}
}

func (m *FieldMap) drawPlaces(cells [][]mapCell) {
	for _, p := range m.Places {
		x, y := m.cellOf(p.LatLon)
		c, r := int(x), int(y)
		if x < 0 || y < 0 || c >= m.cols || r >= m.rows || cells[r][c].taken {
			continue
		}
		cells[r][c].glyph, cells[r][c].bold, cells[r][c].taken = "•", true, true
		if !m.Labels {
			continue
		}
		label := p.Name
		if m.Note != nil {
			if n := m.Note(p); n != "" {
				label += " " + n
			}
		}
		put := func(start int, text []rune) bool {
			if start < 0 || start+len(text) > m.cols {
				return false
			}
			for i := range text {
				if cl := cells[r][start+i]; cl.taken || cl.room {
					return false
				}
			}
			for i, ch := range text {
				cl := &cells[r][start+i]
				cl.glyph, cl.bold, cl.taken = string(ch), p.Strong, true
			}
			for _, rr := range []int{r - 1, r + 1} {
				if rr < 0 || rr >= m.rows {
					continue
				}
				for cc := max(0, start-1); cc < min(m.cols, start+len(text)+1); cc++ {
					cells[rr][cc].room = true
				}
			}
			return true
		}
		text := []rune(label)
		if !put(c+1, append([]rune{' '}, text...)) {
			put(c-len(text)-1, append(text, ' '))
		}
	}
}

// mapRow draws a row of cells, writing an escape only where the look changes.
// It starts from no attributes, so a row may be drawn in pieces.
func mapRow(cells []mapCell) string {
	var b strings.Builder
	last := ""
	set := func(code string) {
		if code != last {
			b.WriteString(code)
			last = code
		}
	}
	for _, c := range cells {
		glyph := c.glyph
		if glyph == "" && c.dots != 0 {
			glyph = string(0x2800 + c.dots)
		}
		if glyph == "" {
			switch {
			case c.top < 0 && c.bottom < 0 && c.stipple:
				set(mapSGR(-1, -1, "2"))
				b.WriteString("·")
			case c.top < 0 && c.bottom < 0:
				set(mapReset)
				b.WriteByte(' ')
			case c.top == c.bottom:
				set(mapSGR(-1, c.top))
				b.WriteByte(' ')
			case c.top < 0:
				set(mapSGR(c.bottom, -1))
				b.WriteString("▄")
			default:
				set(mapSGR(c.top, c.bottom))
				b.WriteString("▀")
			}
			continue
		}
		bg := c.bottom
		if bg < 0 {
			bg = c.top
		}
		fg := -1
		if bg >= 0 {
			fg = Contrast(bg)
		}
		var attrs []string
		switch {
		case c.bold:
			attrs = append(attrs, "1")
		case c.glyph == "" && c.faintDots:
			attrs = append(attrs, "2")
		}
		set(mapSGR(fg, bg, attrs...))
		b.WriteString(glyph)
	}
	if last != mapReset {
		b.WriteString(mapReset)
	}
	return b.String()
}

const mapReset = "\x1b[0m"

func mapSGR(fg, bg int, attrs ...string) string {
	parts := append([]string{"0"}, attrs...)
	if fg >= 0 {
		parts = append(parts, "38;5;"+strconv.Itoa(fg))
	}
	if bg >= 0 {
		parts = append(parts, "48;5;"+strconv.Itoa(bg))
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}
