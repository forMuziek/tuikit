package widget

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

func testFieldMap(paints *int) *FieldMap {
	return &FieldMap{
		South: 55.5, West: 20.5, North: 58.25, East: 28.5,
		Paint: func(p LatLon) int {
			*paints++
			if p.Lat > 57.5 { // north of Rīga's row, which these tests read unpainted
				return 21
			}
			return -1
		},
		Arrow:  func(LatLon) (float64, bool, bool) { return 45, false, true },
		Lines:  [][]LatLon{{{56, 21}, {57.5, 27}}},
		Places: []Place{{Name: "Rīga", LatLon: LatLon{56.95, 24.1}}},
		Labels: true,
		Note:   func(Place) string { return "3°" },
		Key:    "a",
	}
}

func checkExact(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%d lines, want %d", len(lines), h)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Errorf("line %d is %d wide, want %d (Exact): %q", i, got, w, ansi.Strip(l))
		}
	}
}

func TestFieldMapRender(t *testing.T) {
	var paints int
	m := testFieldMap(&paints)
	out := m.Render(nil, 40, 10)
	checkExact(t, out, 40, 10)
	plain := ansi.Strip(out)
	for _, want := range []string{"• Rīga 3°", "↗"} {
		if !strings.Contains(plain, want) {
			t.Errorf("no %q in\n%s", want, plain)
		}
	}
	if !strings.Contains(out, "•\x1b[0m Rīga") {
		t.Error("an ordinary place's name is bold")
	}

	before := paints
	if m.Render(nil, 40, 10) != out || paints != before {
		t.Error("same Key and size drew again")
	}
	m.Key = "b"
	m.Render(nil, 40, 10)
	if paints == before {
		t.Error("a new Key did not draw again")
	}
}

func TestFieldMapStrong(t *testing.T) {
	var paints int
	m := testFieldMap(&paints)
	m.Places[0].Strong = true
	if out := m.Render(nil, 40, 10); !strings.Contains(out, "\x1b[0;1m• Rīga 3°") {
		t.Errorf("a strong place's name is not bold: %q", out)
	}
}

func TestFieldMapWater(t *testing.T) {
	m := &FieldMap{South: 55.5, West: 20.5, North: 58.25, East: 28.5,
		Paint: func(LatLon) int { return -1 },
		Water: func(p LatLon) bool { return p.Lon < 22 },
	}
	out := m.Render(nil, 40, 10)
	checkExact(t, out, 40, 10)
	plain := strings.Split(ansi.Strip(out), "\n")
	var west, east bool
	for _, l := range plain {
		r := []rune(l)
		west = west || strings.ContainsRune(string(r[:5]), '·')
		east = east || strings.ContainsRune(string(r[20:]), '·')
	}
	if !west || east {
		t.Errorf("stipple: west %v, east %v; want only west\n%s", west, east, strings.Join(plain, "\n"))
	}
}

func TestFieldMapNotice(t *testing.T) {
	var paints int
	m := testFieldMap(&paints)
	m.Notice = &Notice{Level: Info, Text: "Fetching the forecast"}
	out := m.Render(nil, 60, 16)
	checkExact(t, out, 60, 16)
	if !strings.Contains(ansi.Strip(out), "Fetching the forecast") {
		t.Errorf("no notice in\n%s", ansi.Strip(out))
	}
	m.Notice = nil
	if strings.Contains(ansi.Strip(m.Render(nil, 60, 16)), "Fetching") {
		t.Error("the notice stayed after it was cleared")
	}
}

// Moving within a cell must not redraw the screen: the pointer reports many
// motions per cell.
func TestFieldMapHover(t *testing.T) {
	var paints, hovers int
	m := testFieldMap(&paints)
	m.OnHover = func(*tui.Ctx, LatLon, bool) tea.Cmd { hovers++; return nil }
	app := tui.New(tui.El(m))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	app.View()

	app.Update(tea.MouseMotionMsg{X: 20, Y: 5})
	if app.Still() || hovers != 1 {
		t.Errorf("first hover: still %v, %d calls", app.Still(), hovers)
	}
	app.Update(tea.MouseMotionMsg{X: 20, Y: 5})
	if !app.Still() || hovers != 1 {
		t.Errorf("same cell: still %v, %d calls", app.Still(), hovers)
	}
	app.Update(tea.MouseMotionMsg{X: 21, Y: 5})
	if app.Still() || hovers != 2 {
		t.Errorf("next cell: still %v, %d calls", app.Still(), hovers)
	}
}
