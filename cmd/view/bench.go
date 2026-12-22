package main

import (
	"fmt"
	"image"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"tui/widget"
)

// benchFor is how long each mode plays.
const benchFor = 1500 * time.Millisecond

// bench plays every mode and style of a picture in the real terminal, then
// prints how many whole screens a second it took. Frames are written
// straight to the terminal, not through Bubble Tea's renderer (which merges
// frames and draws at most 60 a second, so counting there says nothing of
// the terminal): each is one complete screen, and the next is drawn only
// once the terminal has taken it. Drawing (our code) and writing (the
// terminal, and on Windows ConPTY behind it) are timed apart. The picture is
// slid a little each frame, so every frame differs, as video does.
func bench(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	w, h, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		return fmt.Errorf("-bench needs a terminal: %w", err)
	}
	// As decoded once, like a video frame: the slices below share its pixels.
	rgba := widget.ToRGBA(img)
	b := rgba.Bounds()
	frame := func(i int) image.Image {
		shift := i % 8 * b.Dx() / 100
		return rgba.SubImage(image.Rect(b.Min.X+shift, b.Min.Y, b.Max.X-8*b.Dx()/100+shift, b.Max.Y))
	}
	type result struct {
		name                  string
		perSec, kb, draw, out float64
	}
	var results []result
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l")
	defer os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
	styles := []struct {
		name  string
		mono  bool
		edges int
	}{{"", false, widget.EdgesOff}, {" B&W", true, widget.EdgesOff}, {" outlined", false, widget.EdgesOutline}, {" edges only", false, widget.EdgesOnly}}
	for mode := range widget.PictureModes {
		for _, st := range styles {
			p := &widget.Picture{Mode: mode, Mono: st.mono, Edges: st.edges}
			var n, bytes int
			var drawing, writing time.Duration
			end := time.Now().Add(benchFor)
			for i := 0; time.Now().Before(end); i++ {
				t0 := time.Now()
				p.Image = frame(i)
				screen := "\x1b[H" + strings.ReplaceAll(p.Render(nil, w, h), "\n", "\r\n")
				t1 := time.Now()
				os.Stdout.WriteString(screen)
				drawing += t1.Sub(t0)
				writing += time.Since(t1)
				n++
				bytes += len(screen)
			}
			secs := (drawing + writing).Seconds()
			results = append(results, result{widget.PictureModeNames[mode] + st.name, float64(n) / secs,
				float64(bytes) / 1024 / float64(n), drawing.Seconds() * 1000 / float64(n), writing.Seconds() * 1000 / float64(n)})
		}
	}
	os.Stdout.WriteString("\x1b[?25h\x1b[?1049l")
	fmt.Printf("%d×%d cells\n%-36s %9s %9s %8s %8s\n", w, h, "mode", "frames/s", "KB/frame", "draw ms", "term ms")
	for _, r := range results {
		fmt.Printf("%-36s %9.1f %9.0f %8.1f %8.1f\n", r.name, r.perSec, r.kb, r.draw, r.out)
	}
	return nil
}
