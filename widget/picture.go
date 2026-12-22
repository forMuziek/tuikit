package widget

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
)

// Picture modes: each draws the image with characters at the terminal's own
// font size, in the image's colours.
const (
	PictureASCII    = iota // a character per cell, picked by brightness
	PictureBlocks          // ▀ with two colours: two pixels per cell
	PictureBraille         // 2×4 dots per cell, one colour per cell
	PictureBraille2        // 2×4 dots, the brighter in one colour on the rest's as background
	PictureModes
)

var PictureModeNames = []string{"ASCII", "half blocks", "Braille", "Braille, two colours"}

// Edge styles, over any mode.
const (
	EdgesOff     = iota
	EdgesOutline // the picture with its outlines drawn in
	EdgesOnly    // the outlines alone
	EdgeStyles
)

var EdgeStyleNames = []string{"", "outlined", "edges only"}

// ramp runs from dark to bright: a cell gets the character whose ink matches
// its brightness.
const ramp = " .'`^\",:;Il!i><~+_-?][}{1)(|\\/tfjrxnuvczXYUJCLQ0OZmwqpdbkhao*#MW&8%B@$"

// Picture draws an image fitted into its box, keeping its proportions (a
// cell is about twice as tall as wide), centred. Its colours are the image's
// own, as 24-bit escapes: content, not styling, so the no-RGB rule for the UI
// does not reach it.
type Picture struct {
	Image image.Image
	Mode  int
	// Mono draws black and white: no colour codes at all, the terminal's own
	// text colour on its background. Bright parts are ink, which suits a dark
	// background; a light one shows a negative.
	Mono bool
	// Edges draws the outlines (EdgesOutline over the picture, EdgesOnly
	// alone): ASCII as | - / \ by their direction, half blocks and Braille as
	// thin lines of pixels, darkened in colour half blocks.
	Edges int
	// drawn is the image out was drawn from: held, not just its address in
	// the key, or a freed picture's address could come back for the next.
	drawn image.Image
	key   string
	out   string
	// rgba is Image as plain RGBA, made once per image, so sampling reads
	// bytes instead of converting a pixel per read (a JPEG decodes to YCbCr).
	rgba   *image.RGBA
	rgbaOf image.Image
}

// ToRGBA gives img as *image.RGBA, converting it when it is not one.
func ToRGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	b := img.Bounds()
	r := image.NewRGBA(b)
	draw.Draw(r, b, img, b.Min, draw.Src)
	return r
}

func (p *Picture) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

// Exact: Render pads the picture to its whole box, so the layout can use it
// as it is.
func (p *Picture) Exact() bool { return p.Image != nil }

func (p *Picture) Render(_ *tui.Ctx, w, h int) string {
	if p.Image == nil || w < 1 || h < 1 {
		return ""
	}
	key := fmt.Sprintf("%d %t %d %d %d", p.Mode, p.Mono, p.Edges, w, h)
	if key == p.key && p.drawn == p.Image {
		return p.out
	}
	b := p.Image.Bounds()
	iw, ih := float64(b.Dx()), float64(b.Dy())
	// Cells are 1:2, so cols/rows = 2·iw/ih fits the picture's shape.
	cols, rows := w, int(float64(w)*ih/iw/2+0.5)
	if rows > h {
		rows, cols = h, int(float64(h)*iw/ih*2+0.5)
	}
	cols, rows = max(1, min(cols, w)), max(1, min(rows, h))
	var lines []string
	pad := strings.Repeat(" ", (w-cols)/2)
	for range (h - rows) / 2 {
		lines = append(lines, "")
	}
	// sample averages the image over a fraction of its area, (x0,y0)-(x1,y1)
	// in 0..1.
	if p.rgbaOf != p.Image {
		p.rgba, p.rgbaOf = ToRGBA(p.Image), p.Image
	}
	src := p.rgba
	sample := func(x0, y0, x1, y1 float64) (r, g, bl float64) {
		px0, py0 := b.Min.X+int(x0*iw), b.Min.Y+int(y0*ih)
		px1, py1 := max(px0+1, b.Min.X+int(x1*iw)), max(py0+1, b.Min.Y+int(y1*ih))
		px1, py1 = min(px1, b.Max.X), min(py1, b.Max.Y)
		// Big cells: every pixel would be slow on a photo, a grid of 4×4
		// samples is plenty.
		sx, sy := max(1, (px1-px0)/4), max(1, (py1-py0)/4)
		var sr, sg, sb, n int
		for y := py0; y < py1; y += sy {
			row := src.Pix[src.PixOffset(px0, y):]
			for x := 0; x < px1-px0; x += sx {
				sr, sg, sb = sr+int(row[4*x]), sg+int(row[4*x+1]), sb+int(row[4*x+2])
				n++
			}
		}
		if n == 0 {
			return 0, 0, 0
		}
		return float64(sr) / float64(n), float64(sg) / float64(n), float64(sb) / float64(n)
	}
	fx, fy := 1/float64(cols), 1/float64(rows)
	if p.Edges == EdgesOnly {
		for _, l := range p.edges(cols, rows, sample) {
			lines = append(lines, pad+l)
		}
		return p.finish(key, lines, cols, w, h)
	}
	var eon [][]bool
	var eang [][]float64
	if p.Edges == EdgesOutline {
		eon, eang = p.edgeGrid(cols, rows, sample)
	}
	if p.Mono {
		for _, l := range p.mono(cols, rows, sample, eon, eang) {
			lines = append(lines, pad+l)
		}
		return p.finish(key, lines, cols, w, h)
	}
	for row := range rows {
		var line strings.Builder
		line.WriteString(pad)
		last := ""
		set := func(code string) {
			if code != last {
				line.WriteString(code)
				last = code
			}
		}
		for col := range cols {
			x0, y0 := float64(col)*fx, float64(row)*fy
			switch p.Mode {
			case PictureBlocks:
				tr, tg, tb := sample(x0, y0, x0+fx, y0+fy/2)
				br, bg, bb := sample(x0, y0+fy/2, x0+fx, y0+fy)
				// Outlines darken their pixels, like a drawn line.
				if eon != nil && eon[2*row][col] {
					tr, tg, tb = tr*outline, tg*outline, tb*outline
				}
				if eon != nil && eon[2*row+1][col] {
					br, bg, bb = br*outline, bg*outline, bb*outline
				}
				set(fmt.Sprintf("\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", int(tr), int(tg), int(tb), int(br), int(bg), int(bb)))
				line.WriteString("▀")
			case PictureBraille:
				// Ordered dithering: a dot is lit where its brightness passes
				// its place in a 2×4 Bayer pattern, so the share of lit dots
				// follows brightness; the colour carries the rest. Brightness
				// is the strongest channel, not luma, or saturated colours
				// (pure red is dim to the eye) would fade away.
				var cr, cg, cb float64
				var dots rune
				bits := [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
				bayer := [2][4]float64{{0, 6, 1, 7}, {4, 2, 5, 3}}
				for dx := range 2 {
					for dy := range 4 {
						r, g, bl := sample(x0+float64(dx)*fx/2, y0+float64(dy)*fy/4, x0+float64(dx+1)*fx/2, y0+float64(dy+1)*fy/4)
						cr, cg, cb = cr+r, cg+g, cb+bl
						if max(r, g, bl) > (bayer[dx][dy]+0.5)*256/8 || eon != nil && eon[4*row+dy][2*col+dx] {
							dots |= bits[dx][dy]
						}
					}
				}
				set(fmt.Sprintf("\x1b[38;2;%d;%d;%dm", int(cr/8), int(cg/8), int(cb/8)))
				line.WriteRune(0x2800 + dots)
			case PictureBraille2:
				// The cell's dots split around their average brightness: the
				// brighter lit in their average colour, the darker as the
				// background in theirs. Two colours per cell, as half blocks
				// have; an even cell is a block of its one colour.
				var px [2][4][3]float64
				var lum [2][4]float64
				var mean float64
				for dx := range 2 {
					for dy := range 4 {
						r, g, bl := sample(x0+float64(dx)*fx/2, y0+float64(dy)*fy/4, x0+float64(dx+1)*fx/2, y0+float64(dy+1)*fy/4)
						px[dx][dy] = [3]float64{r, g, bl}
						lum[dx][dy] = luma(r, g, bl)
						mean += lum[dx][dy] / 8
					}
				}
				// Where an outline crosses the cell, its dots are the drawn
				// group, darkened like a line; the rest is the background.
				edge := false
				if eon != nil {
					for dx := range 2 {
						for dy := range 4 {
							edge = edge || eon[4*row+dy][2*col+dx]
						}
					}
				}
				bits := [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
				var dots rune
				var fg, bgc [3]float64
				var nf, nb float64
				for dx := range 2 {
					for dy := range 4 {
						lit := lum[dx][dy] > mean+1
						if edge {
							lit = eon[4*row+dy][2*col+dx]
						}
						if lit {
							dots |= bits[dx][dy]
							nf++
							for i := range 3 {
								fg[i] += px[dx][dy][i]
							}
						} else {
							nb++
							for i := range 3 {
								bgc[i] += px[dx][dy][i]
							}
						}
					}
				}
				for i := range 3 {
					if nf > 0 {
						fg[i] /= nf
					}
					if nb > 0 {
						bgc[i] /= nb
					} else {
						bgc[i] = fg[i]
					}
					if nf == 0 {
						fg[i] = bgc[i]
					}
					if edge {
						fg[i] *= outline
					}
				}
				set(fmt.Sprintf("\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", int(fg[0]), int(fg[1]), int(fg[2]), int(bgc[0]), int(bgc[1]), int(bgc[2])))
				line.WriteRune(0x2800 + dots)
			default:
				r, g, bl := sample(x0, y0, x0+fx, y0+fy)
				ch := ramp[min(len(ramp)-1, int(luma(r, g, bl)/256*float64(len(ramp))))]
				if eon != nil && eon[row][col] {
					ch = edgeChar(true, eang[row][col])
				}
				set(fmt.Sprintf("\x1b[38;2;%d;%d;%dm", int(r), int(g), int(bl)))
				line.WriteByte(ch)
			}
		}
		line.WriteString("\x1b[m")
		lines = append(lines, line.String())
	}
	return p.finish(key, lines, cols, w, h)
}

// outline is how much an outline darkens a colour half block's pixel.
const outline = 0.25

// finish pads the drawn lines to the whole w×h box (Exact) and keeps them.
// Every picture line is (w-cols)/2 cells of margin and cols of picture.
func (p *Picture) finish(key string, lines []string, cols, w, h int) string {
	blank := strings.Repeat(" ", w)
	right := strings.Repeat(" ", max(0, w-cols-(w-cols)/2))
	for i, l := range lines {
		if l == "" {
			lines[i] = blank
		} else {
			lines[i] = l + right
		}
	}
	for len(lines) < h {
		lines = append(lines, blank)
	}
	p.key, p.out, p.drawn = key, strings.Join(lines[:h], "\n"), p.Image
	return p.out
}

// luma is perceived brightness, 0..255.
func luma(r, g, b float64) float64 { return 0.2126*r + 0.7152*g + 0.0722*b }

// mono draws black and white. ASCII picks from the brightness ramp, half
// blocks and Braille light whole pixels; either way brightness is first
// stretched to the picture's own darkest and brightest, so a dim or hazy
// picture still uses the full range. Pixels are dithered by error diffusion
// (Floyd–Steinberg): each pixel's rounding error goes on to its neighbours,
// which keeps grey tones and fine detail a plain threshold would lose.
func (p *Picture) mono(cols, rows int, sample func(x0, y0, x1, y1 float64) (r, g, b float64), eon [][]bool, eang [][]float64) []string {
	gw, gh := cols, rows
	switch p.Mode {
	case PictureBlocks:
		gh = rows * 2
	case PictureBraille, PictureBraille2:
		gw, gh = cols*2, rows*4
	}
	lum := make([][]float64, gh)
	lo, hi := 255.0, 0.0
	for y := range gh {
		lum[y] = make([]float64, gw)
		for x := range gw {
			r, g, b := sample(float64(x)/float64(gw), float64(y)/float64(gh), float64(x+1)/float64(gw), float64(y+1)/float64(gh))
			l := luma(r, g, b)
			lum[y][x] = l
			lo, hi = min(lo, l), max(hi, l)
		}
	}
	span := max(1, hi-lo)
	for y := range gh {
		for x := range gw {
			lum[y][x] = (lum[y][x] - lo) / span * 255
		}
	}
	out := make([]string, rows)
	if p.Mode == PictureASCII {
		for y := range rows {
			var b strings.Builder
			for x := range cols {
				if eon != nil && eon[y][x] {
					b.WriteByte(edgeChar(true, eang[y][x]))
					continue
				}
				b.WriteByte(ramp[min(len(ramp)-1, int(lum[y][x]/256*float64(len(ramp))))])
			}
			out[y] = b.String()
		}
		return out
	}
	on := make([][]bool, gh)
	for y := range gh {
		on[y] = make([]bool, gw)
		for x := range gw {
			old := lum[y][x]
			on[y][x] = old >= 128
			err := old
			if on[y][x] {
				err = old - 255
			}
			spread := func(dx, dy int, share float64) {
				if xx, yy := x+dx, y+dy; xx >= 0 && xx < gw && yy < gh {
					lum[yy][xx] += err * share
				}
			}
			spread(1, 0, 7.0/16)
			spread(-1, 1, 3.0/16)
			spread(0, 1, 5.0/16)
			spread(1, 1, 1.0/16)
		}
	}
	if eon != nil {
		for y := range gh {
			for x := range gw {
				on[y][x] = on[y][x] || eon[y][x]
			}
		}
	}
	for y := range rows {
		var b strings.Builder
		for x := range cols {
			if p.Mode == PictureBlocks {
				halfBlock(&b, on[2*y][x], on[2*y+1][x])
				continue
			}
			bits := [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
			var dots rune
			for dx := range 2 {
				for dy := range 4 {
					if on[4*y+dy][2*x+dx] {
						dots |= bits[dx][dy]
					}
				}
			}
			b.WriteRune(0x2800 + dots)
		}
		out[y] = b.String()
	}
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// edges draws the picture's outlines. Brightness is sampled at the mode's
// pixel grid (a cell for ASCII, 1×2 per cell for half blocks, 2×4 for
// Braille); Sobel gives each pixel how sharply brightness changes and which
// way; non-maximum suppression keeps only the crest of each change, so lines
// come out one pixel thin; the strong ones are drawn. ASCII
// draws an edge with the character along it, | - / \.
func (p *Picture) edges(cols, rows int, sample func(x0, y0, x1, y1 float64) (r, g, b float64)) []string {
	on, ang := p.edgeGrid(cols, rows, sample)
	return p.drawEdges(cols, rows, sample, on, ang)
}

// edgeGrid finds the outlines at the mode's pixel grid: which pixels are on
// an edge, and the direction of change across each.
func (p *Picture) edgeGrid(cols, rows int, sample func(x0, y0, x1, y1 float64) (r, g, b float64)) (on [][]bool, ang [][]float64) {
	gw, gh := cols, rows
	switch p.Mode {
	case PictureBlocks:
		gh = rows * 2
	case PictureBraille, PictureBraille2:
		gw, gh = cols*2, rows*4
	}
	lum := make([][]float64, gh)
	for y := range gh {
		lum[y] = make([]float64, gw)
		for x := range gw {
			r, g, b := sample(float64(x)/float64(gw), float64(y)/float64(gh), float64(x+1)/float64(gw), float64(y+1)/float64(gh))
			lum[y][x] = luma(r, g, b)
		}
	}
	at := func(x, y int) float64 { return lum[max(0, min(gh-1, y))][max(0, min(gw-1, x))] }
	// A grid pixel is as tall as it is wide only in Braille; elsewhere it is
	// twice as tall, so for the drawn angle its vertical change counts half.
	// Strength and the crest search stay in grid steps.
	aspect := 0.5
	if p.Mode == PictureBraille || p.Mode == PictureBraille2 {
		aspect = 1
	}
	mag := make([][]float64, gh)
	grid := make([][]float64, gh) // direction across the edge, in grid steps
	ang = make([][]float64, gh)   // the same, true to the picture
	for y := range gh {
		mag[y], grid[y], ang[y] = make([]float64, gw), make([]float64, gw), make([]float64, gw)
		for x := range gw {
			gx := at(x+1, y-1) + 2*at(x+1, y) + at(x+1, y+1) - at(x-1, y-1) - 2*at(x-1, y) - at(x-1, y+1)
			gy := at(x-1, y+1) + 2*at(x, y+1) + at(x+1, y+1) - at(x-1, y-1) - 2*at(x, y-1) - at(x+1, y-1)
			mag[y][x], grid[y][x], ang[y][x] = math.Hypot(gx, gy), math.Atan2(gy, gx), math.Atan2(gy*aspect, gx)
		}
	}
	// Keep a pixel only where it is the crest across the edge. A sharp step
	// is as strong on both sides; the tie goes one way only (> ahead, >=
	// behind), or every line would be drawn twice as thick.
	var crest []float64
	keep := make([][]bool, gh)
	for y := range gh {
		keep[y] = make([]bool, gw)
		for x := range gw {
			dx, dy := int(math.Round(math.Cos(grid[y][x]))), int(math.Round(math.Sin(grid[y][x])))
			m := mag[y][x]
			if m > 0 && m > magAt(mag, x+dx, y+dy) && m >= magAt(mag, x-dx, y-dy) {
				keep[y][x] = true
				crest = append(crest, m)
			}
		}
	}
	// Drawn: the strongest sixth, and anything at least half the strongest,
	// so a clean drawing with many equal edges keeps its slightly weaker ends.
	cut := 1.0
	if len(crest) > 0 {
		slices.Sort(crest)
		cut = max(1, min(crest[len(crest)*5/6], crest[len(crest)-1]/2))
	}
	on = make([][]bool, gh)
	for y := range gh {
		on[y] = make([]bool, gw)
		for x := range gw {
			on[y][x] = keep[y][x] && mag[y][x] >= cut
		}
	}
	return on, ang
}

func (p *Picture) drawEdges(cols, rows int, sample func(x0, y0, x1, y1 float64) (r, g, b float64), on [][]bool, ang [][]float64) []string {
	out := make([]string, rows)
	fx, fy := 1/float64(cols), 1/float64(rows)
	for y := range rows {
		var b strings.Builder
		last := ""
		ink := func(col int, lit bool) {
			code := "\x1b[m"
			if lit && !p.Mono {
				r, g, bl := sample(float64(col)*fx, float64(y)*fy, float64(col+1)*fx, float64(y+1)*fy)
				code = fmt.Sprintf("\x1b[38;2;%d;%d;%dm", int(r), int(g), int(bl))
			}
			if !p.Mono && code != last {
				b.WriteString(code)
				last = code
			}
		}
		for x := range cols {
			switch p.Mode {
			case PictureBlocks:
				top, bottom := on[2*y][x], on[2*y+1][x]
				ink(x, top || bottom)
				halfBlock(&b, top, bottom)
			case PictureBraille, PictureBraille2:
				bits := [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
				var dots rune
				for dx := range 2 {
					for dy := range 4 {
						if on[4*y+dy][2*x+dx] {
							dots |= bits[dx][dy]
						}
					}
				}
				ink(x, dots != 0)
				b.WriteRune(0x2800 + dots)
			default:
				ink(x, on[y][x])
				b.WriteByte(edgeChar(on[y][x], ang[y][x]))
			}
		}
		if !p.Mono {
			b.WriteString("\x1b[m")
		}
		out[y] = b.String()
	}
	return out
}

func magAt(mag [][]float64, x, y int) float64 {
	if y < 0 || y >= len(mag) || x < 0 || x >= len(mag[y]) {
		return 0
	}
	return mag[y][x]
}

// edgeChar draws an edge along its direction, square to the change: a change
// going right is a | edge, going down a - edge, the diagonals / and \.
func edgeChar(on bool, gradient float64) byte {
	if !on {
		return ' '
	}
	deg := math.Mod(gradient*180/math.Pi+360, 180)
	switch {
	case deg < 22.5 || deg >= 157.5:
		return '|'
	case deg < 67.5:
		return '/'
	case deg < 112.5:
		return '-'
	}
	return '\\'
}

// halfBlock draws a cell's two pixels as one of " ▀▄█". (Drawing ▄ and █ as
// reversed ▀ and space was tried for Windows terminals, which write block
// characters slowly: the reverse switching made it three times slower.)
func halfBlock(b *strings.Builder, top, bottom bool) {
	b.WriteString([2][2]string{{" ", "▄"}, {"▀", "█"}}[btoi(top)][btoi(bottom)])
}
