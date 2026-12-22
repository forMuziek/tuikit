package widget

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	tea "charm.land/bubbletea/v2"
	"tui"
)

// benchImage is photo-like: gradients with texture, so edges and dithering
// have work to do.
func benchImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := 128 + 60*math.Sin(float64(x)/37) + 50*math.Cos(float64(y)/23) + float64((x*7+y*13)%17)
			img.Set(x, y, color.RGBA{uint8(v), uint8(255 - v), uint8(x * 255 / w), 255})
		}
	}
	return img
}

func BenchmarkPicture(b *testing.B) {
	sources := map[string]*image.RGBA{"photo": benchImage(1920, 1080), "frame": benchImage(400, 220)}
	for _, src := range []string{"photo", "frame"} {
		for mode := range PictureModes {
			for _, style := range []struct {
				name  string
				mono  bool
				edges int
			}{{"colour", false, EdgesOff}, {"bw", true, EdgesOff}, {"outlined", false, EdgesOutline}} {
				b.Run(fmt.Sprintf("%s/%s/%s", src, PictureModeNames[mode], style.name), func(b *testing.B) {
					p := &Picture{Image: sources[src], Mode: mode, Mono: style.mono, Edges: style.edges}
					for b.Loop() {
						p.key = "" // every round a fresh render, as each video frame is
						p.Render(nil, 200, 55)
					}
				})
			}
		}
	}
}

// BenchmarkPictureView is the whole path per frame: the picture inside an app
// with a border, laid out and composited by the framework, as view draws it.
func BenchmarkPictureView(b *testing.B) {
	frame := benchImage(400, 220)
	for mode := range PictureModes {
		for _, style := range []struct {
			name  string
			mono  bool
			edges int
		}{{"colour", false, EdgesOff}, {"bw", true, EdgesOff}} {
			b.Run(fmt.Sprintf("%s/%s", PictureModeNames[mode], style.name), func(b *testing.B) {
				p := &Picture{Image: frame, Mode: mode, Mono: style.mono, Edges: style.edges}
				app := tui.New(tui.El(p, tui.With(func(s *tui.Style) { s.Border = true })))
				app.Init()
				app.Update(tea.WindowSizeMsg{Width: 202, Height: 57})
				size := 0
				for b.Loop() {
					p.key = ""
					size = len(app.View().Content)
				}
				b.ReportMetric(float64(size)/1024, "KB/frame")
			})
		}
	}
}
