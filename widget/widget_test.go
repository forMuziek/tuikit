package widget

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// host puts c in a one-node app so it has focus and a Ctx.
func host(c tui.Component) *tui.App {
	app := tui.New(tui.El(c))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 20, Height: 3})
	return app
}

func press(app *tui.App, keys ...rune) {
	for _, k := range keys {
		app.Update(tea.KeyPressMsg{Code: k})
	}
}

func TestList(t *testing.T) {
	var moved []int
	l := &List[int]{
		Row:    func(n, w int) string { return Line(fmt.Sprint("item ", n), "", w) },
		OnMove: func(_ *tui.Ctx, n int) tea.Cmd { moved = append(moved, n); return nil },
	}
	l.SetItems([]int{1, 2, 3, 4, 5}, nil)
	app := host(l)

	press(app, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyDown)
	if got := ansi.Strip(app.View().Content); !strings.Contains(got, "item 5") || strings.Contains(got, "item 2") {
		t.Errorf("scrolled view:\n%s", got)
	}
	if fmt.Sprint(moved) != "[2 3 4 5]" {
		t.Errorf("OnMove saw %v; the move past the end should not fire", moved)
	}

	l.SetItems([]int{9, 5, 1}, func(a, b int) bool { return a == b })
	if it, _ := l.Selected(); it != 5 {
		t.Errorf("selection after reload = %d, want 5", it)
	}
	l.SetItems([]int{7}, func(a, b int) bool { return a == b })
	if it, _ := l.Selected(); it != 7 {
		t.Errorf("selection when old item is gone = %d, want 7", it)
	}
	l.SetItems(nil, nil)
	if _, ok := l.Selected(); ok {
		t.Error("empty list reports a selection")
	}
}

func TestListSkip(t *testing.T) {
	// Negative numbers are headers.
	l := &List[int]{Row: func(n, w int) string { return fmt.Sprint(n) }, Skip: func(n int) bool { return n < 0 }}
	l.SetItems([]int{-1, 1, 2, -2, 3}, nil)
	app := host(l)
	var got []int
	for _, k := range []rune{tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyUp, tea.KeyUp, tea.KeyUp} {
		press(app, k)
		it, _ := l.Selected()
		got = append(got, it)
	}
	if fmt.Sprint(got) != "[2 3 3 2 1 1]" {
		t.Errorf("cursor went %v, want [2 3 3 2 1 1]", got)
	}
}

func TestLine(t *testing.T) {
	for _, c := range []struct {
		text, detail string
		w            int
		want         string
	}{
		{"short", "12", 10, "short   12"},
		{"a long title", "12", 10, "a long… 12"},
		{"no detail", "", 6, "no de…"},
	} {
		if got := Line(c.text, c.detail, c.w); got != c.want {
			t.Errorf("Line(%q, %q, %d) = %q, want %q", c.text, c.detail, c.w, got, c.want)
		}
	}
}

func TestViewport(t *testing.T) {
	v := &Viewport{}
	v.SetContent("one two three four five six")
	app := host(v)
	press(app, tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyDown)
	got := ansi.Strip(app.View().Content)
	if lines := strings.Split(got, "\n"); len(lines) != 3 || !strings.Contains(got, "six") {
		t.Errorf("viewport:\n%s", got)
	}
}

func TestInput(t *testing.T) {
	var got string
	in := &Input{Prompt: "> ", OnSubmit: func(_ *tui.Ctx, v string) tea.Cmd { got = v; return nil }}
	app := host(in)
	typ := func(s string) {
		for _, r := range s {
			app.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	typ("hello world")
	app.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	typ("there")
	press(app, tea.KeyHome)
	typ("oh ")
	press(app, tea.KeyEnd, tea.KeyBackspace)
	app.Update(tea.PasteMsg{Content: "e\nX"})
	press(app, tea.KeyEnter)
	if got != "oh hello there X" {
		t.Errorf("submitted %q", got)
	}

	// Longer than the 20 cells: the view scrolls to keep the cursor visible.
	in.SetValue("abcdefghijklmnopqrstuvwxyz")
	if v := ansi.Strip(app.View().Content); !strings.HasPrefix(v, "> ") || !strings.Contains(v, "xyz") || strings.Contains(v, "abc") {
		t.Errorf("scrolled input %q", v)
	}
}

func TestScrollThumb(t *testing.T) {
	v := &Viewport{}
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	v.SetContent(strings.Join(lines, "\n"))
	app := tui.New(tui.El(v, tui.With(func(s *tui.Style) { s.Border = true })))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	right := func() string {
		var col []string
		for _, l := range strings.Split(ansi.Strip(app.View().Content), "\n") {
			r := []rune(l)
			col = append(col, string(r[len(r)-1]))
		}
		return strings.Join(col, "")
	}
	// 10 of 40 rows fit: a 2-row thumb (10 rows of track × 10/40), at the top.
	if got := right(); got != "┓██┃┃┃┃┃┃┃┃┛" {
		t.Errorf("at top: %q", got)
	}
	press(app, tea.KeyEnd)
	if got := right(); got != "┓┃┃┃┃┃┃┃┃██┛" {
		t.Errorf("at end: %q", got)
	}
	v.SetContent("short")
	if got := right(); strings.Contains(got, "█") {
		t.Errorf("thumb when everything fits: %q", got)
	}
}

func TestNotice(t *testing.T) {
	box := Notice{Level: Warning, Text: "disk is getting rather full now"}.View(20, 3)
	want := []string{
		"╭─ Warning ────────╮",
		"│ disk is getting  │",
		"│ rather full now  │",
		"╰──────────────────╯",
	}
	if got := ansi.Strip(box); got != strings.Join(want, "\n") {
		t.Errorf("notice:\n%s", got)
	}
	if !strings.Contains(box, "\x1b[33m") {
		t.Error("warning border is not palette yellow")
	}
}

func TestNoticeLongText(t *testing.T) {
	long := strings.Repeat("connection reset by peer while reading the body ", 6)
	box := ansi.Strip(Notice{Level: Error, Text: long, Detail: "Failed 3× in a row"}.View(30, 4))
	lines := strings.Split(box, "\n")
	if len(lines) != 6 {
		t.Fatalf("%d lines, want 6 (border, 3 text, detail, border):\n%s", len(lines), box)
	}
	if !strings.Contains(lines[3], "…") || !strings.Contains(lines[4], "Failed 3× in a row") {
		t.Errorf("long text not cut with … above the detail:\n%s", box)
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w != 30 {
			t.Errorf("line %q is %d wide, want 30", l, w)
		}
	}
}

func TestTextArea(t *testing.T) {
	var got string
	ta := &TextArea{OnSubmit: func(_ *tui.Ctx, v string) tea.Cmd { got = v; return nil }}
	app := host(ta)
	typ := func(s string) {
		for _, r := range s {
			app.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	typ("Fix login")
	press(app, tea.KeyEnter, tea.KeyEnter)
	typ("Body line")
	press(app, tea.KeyUp, tea.KeyUp, tea.KeyEnd)
	typ("!")
	press(app, tea.KeyDown, tea.KeyBackspace)
	app.Update(tea.PasteMsg{Content: "\r\npasted\nlines"})
	app.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if want := "Fix login!\npasted\nlines\nBody line"; got != want {
		t.Errorf("value %q, want %q", got, want)
	}
	if r, c := ta.Cursor(); r != 2 || c != 5 {
		t.Errorf("cursor %d,%d", r, c)
	}
}

func TestBars(t *testing.T) {
	b := &Bars{Values: []float64{0, 1, 2, 4}, Now: 1, Cursor: 2, Top: 4,
		Label: func(i int) string { return fmt.Sprint(i) }}
	app := tui.New(tui.El(b))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 13, Height: 6})
	got := ansi.Strip(app.View().Content)
	var lines []string
	for l := range strings.SplitSeq(got, "\n") {
		lines = append(lines, strings.TrimRight(l, " "))
	}
	want := []string{"4.00       ⡏⠉", "         ⣀⣀⡇", "       ⣀⣀⡇", "0.00 ⣀⣀⡇", "       • ▲", "     0 1 2 3"}
	if len(lines) < 6 || strings.Join(lines[:6], "\n") != strings.Join(want, "\n") {
		t.Errorf("chart:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	press(app, tea.KeyRight)
	if b.Cursor != 3 {
		t.Errorf("cursor %d after right", b.Cursor)
	}
	press(app, tea.KeyRight)
	if b.Cursor != 3 {
		t.Errorf("cursor moved past the end: %d", b.Cursor)
	}
}

func TestBarsBraille(t *testing.T) {
	// Eight values in four columns: two per column, as dots, one per value.
	b := &Bars{Values: []float64{0, 0, 4, 4, 4, 4, 0, 0}, Now: -1, Top: 4}
	app := tui.New(tui.El(b))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 9, Height: 3})
	got := strings.Split(ansi.Strip(app.View().Content), "\n")
	// One row, four dot heights: zeros on the bottom dot, fours on the top,
	// joined by a vertical stroke where the value jumps.
	if row := strings.TrimRight(got[0], " "); row != "4.00 ⣀⡏⠉⣇" {
		t.Errorf("row %q", row)
	}
	if b.Group() != 1 {
		t.Errorf("group %d, want every value kept", b.Group())
	}
}

func TestBarsGuides(t *testing.T) {
	// Room reserved to -1 shows no label; a guide at 2 and the zero line are
	// faint dots where the line is not.
	b := &Bars{Values: []float64{0, 0, 3, 3}, Now: -1, Top: 3, Bottom: -1, Guides: []float64{2}}
	app := tui.New(tui.El(b))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 13, Height: 6})
	var rows []string
	for l := range strings.SplitSeq(ansi.Strip(app.View().Content), "\n") {
		rows = append(rows, strings.TrimRight(l, " "))
	}
	labels := ""
	for _, r := range rows[:4] {
		labels += strings.TrimSpace(r[:min(4, len(r))]) + "|"
	}
	if labels != "3.00|2.00|0.00||" {
		t.Errorf("axis labels %q", labels)
	}
	if strings.Contains(strings.Join(rows, ""), "-1") {
		t.Error("reserved room labelled")
	}

	b.Values = []float64{-2, 0, 3, 3}
	app.Update(tea.WindowSizeMsg{Width: 13, Height: 6})
	if out := ansi.Strip(app.View().Content); !strings.Contains(out, "-2.00") {
		t.Errorf("bottom past the reserve not labelled:\n%s", out)
	}
}

func TestBarsEmpty(t *testing.T) {
	b := &Bars{Count: 8, Now: -1, Top: 4, Guides: []float64{2}, Message: "No data",
		Label: func(i int) string { return fmt.Sprint(i) }}
	app := tui.New(tui.El(b))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 21, Height: 6})
	out := ansi.Strip(app.View().Content)
	for _, want := range []string{"No data", "4.00", "2.00", "0 1 2 3", "⡀ ⡀ No data ⡀ ⡀"} {
		if !strings.Contains(out, want) {
			t.Errorf("empty chart lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "▲") {
		t.Errorf("cursor on an empty chart:\n%s", out)
	}
}

func TestBarsGroup(t *testing.T) {
	if g := groupFor(96, 50); g != 2 {
		t.Errorf("96 in 50: %d", g)
	}
	if g := groupFor(96, 30); g != 4 {
		t.Errorf("96 in 30: %d", g)
	}
}

func TestSelectedDropsFaint(t *testing.T) {
	faint := lipgloss.NewStyle().Faint(true)
	raw := faint.Render("main") + " x"
	got := selected(raw)
	t.Logf("%q -> %q", raw, got)
	if strings.Contains(got, "\x1b[2m") || strings.Contains(got, ";2m") || strings.Contains(got, "[2;") {
		t.Errorf("faint left in a selected row: %q", got)
	}
}

func TestViewportMarks(t *testing.T) {
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	v := &Viewport{}
	v.SetContent(strings.Join(lines, "\n"))
	v.SetMarks([]int{10, 30})
	app := tui.New(tui.El(v, tui.With(func(s *tui.Style) { s.Border = true })))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	out := ansi.Strip(app.View().Content)
	if strings.Count(out, "◆")+strings.Count(out, "▒") != 2 {
		t.Errorf("marks not in the scrollbar:\n%s", out)
	}
	// 10 rows shown: a mark lands 3 rows down, with ▶ on it.
	if i, ok := v.Jump(1); !ok || i != 0 || v.Top() != 7 {
		t.Errorf("jump to line 10: mark %d, top %d", i, v.Top())
	}
	if out := ansi.Strip(app.View().Content); !strings.Contains(out, "▶ine 10") {
		t.Errorf("no ▶ on the change:\n%s", out)
	}
	if i, ok := v.Jump(1); !ok || i != 1 || v.Top() != 27 {
		t.Errorf("second jump: mark %d, top %d", i, v.Top())
	}
	app.View()
	if _, ok := v.Jump(1); ok {
		t.Error("jumped past the last change")
	}
	if i, ok := v.Jump(-1); !ok || i != 0 || v.Top() != 7 {
		t.Errorf("jump back: mark %d, top %d", i, v.Top())
	}
	v.SetContent(strings.Join(lines, "\n"))
	if v.Top() != 7 {
		t.Error("setting the same content scrolled back to the top")
	}
}

func TestViewportHang(t *testing.T) {
	v := &Viewport{Hang: func(l string) int {
		if strings.HasPrefix(l, ">") {
			return 2
		}
		return 0
	}}
	v.SetContent("> abcdefghijklmnop\nplain words wrap normally here")
	app := tui.New(tui.El(v))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 10, Height: 8})
	var rows []string
	for l := range strings.SplitSeq(ansi.Strip(app.View().Content), "\n") {
		rows = append(rows, strings.TrimRight(l, " "))
	}
	if got := strings.Join(rows[:3], "|"); got != "> abcdefgh|  ijklmnop|plain" {
		t.Errorf("hung rows %q", got)
	}
}

func TestViewportJumpAtEnd(t *testing.T) {
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	v := &Viewport{}
	v.SetContent(strings.Join(lines, "\n"))
	v.SetMarks([]int{35, 37, 39})
	app := tui.New(tui.El(v))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 20, Height: 10})
	app.View()
	for want := range 3 {
		i, ok := v.Jump(1)
		out := ansi.Strip(app.View().Content)
		if !ok || i != want || !strings.Contains(out, fmt.Sprint("▶ine ", 35+2*want)) {
			t.Errorf("jump %d: mark %d ok %v\n%s", want, i, ok, out)
		}
	}
	if _, ok := v.Jump(1); ok {
		t.Error("jumped past the last change")
	}
}

func TestPicture(t *testing.T) {
	// 40×20 pixels: left half black, right half white, with a red square.
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{0, 0, 0, 255}
			if x >= 20 {
				c = color.RGBA{255, 255, 255, 255}
			}
			if x < 8 && y < 8 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	for mode := range PictureModes {
		p := &Picture{Image: img, Mode: mode}
		out := p.Render(nil, 20, 10)
		lines := strings.Split(ansi.Strip(out), "\n")
		// 40×20 at 1:2 cells is 20×5 cells, centred in 10 rows, the box filled.
		if len(lines) != 10 || ansi.StringWidth(lines[2]) != 20 || ansi.StringWidth(lines[9]) != 20 {
			t.Errorf("%s: %d lines, width %d:\n%s", PictureModeNames[mode], len(lines), ansi.StringWidth(lines[len(lines)-1]), ansi.Strip(out))
		}
		if !strings.Contains(out, "38;2;255;0;0") && !strings.Contains(out, "48;2;255;0;0") {
			t.Errorf("%s: red not drawn", PictureModeNames[mode])
		}
	}
	braille := ansi.Strip((&Picture{Image: img, Mode: PictureBraille}).Render(nil, 20, 10))
	if row := []rune(strings.Split(braille, "\n")[2]); row[0] != '⣿' || row[6] != '⠀' {
		t.Errorf("red square should be lit, black dark: %q", string(row))
	}
	ascii := ansi.Strip((&Picture{Image: img}).Render(nil, 20, 10))
	if row := strings.Split(ascii, "\n")[4]; row[0] != ' ' || row[19] != '$' {
		t.Errorf("black should be blank, white dense: %q", row)
	}
}

func TestFileTreeDrives(t *testing.T) {
	c, d := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(c, "photos", "2024"), 0o755)
	os.WriteFile(filepath.Join(c, "photos", "2024", "x.png"), nil, 0o644)
	was := listDrives
	listDrives = func() []string { return []string{c, d} }
	defer func() { listDrives = was }()

	tree := &FileTree{}
	tree.SetRoot("")
	if len(tree.Items) != 2 || !tree.Items[0].Dir || tree.Items[0].Path != c {
		t.Fatalf("drives listed as %+v", tree.Items)
	}
	if got := ansi.Strip(tree.Row(tree.Items[0], 80)); !strings.Contains(got, "▸ "+filepath.ToSlash(c)+"/") {
		t.Errorf("drive row %q does not name the drive", got)
	}
	if got := tree.Label(FileNode{Path: `C:\`, Rel: "C:"}); got != "C:" {
		t.Errorf("drive label %q, want C:", got)
	}
	if !tree.SelectPath(filepath.Join(c, "photos", "2024", "x.png")) {
		t.Fatal("path on a drive not found")
	}
	if n, _ := tree.Selected(); n.Path != filepath.Join(c, "photos", "2024", "x.png") || n.Depth != 3 {
		t.Errorf("selected %+v", n)
	}
	if tree.Up() {
		t.Error("went up from the drive list")
	}
}

func TestPictureRedrawsNewImage(t *testing.T) {
	solid := func(c color.Color) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 8, 4))
		for y := range 4 {
			for x := range 8 {
				img.Set(x, y, c)
			}
		}
		return img
	}
	p := &Picture{Image: solid(color.RGBA{255, 0, 0, 255})}
	p.Render(nil, 8, 4)
	p.Image = solid(color.RGBA{0, 0, 255, 255})
	if out := p.Render(nil, 8, 4); !strings.Contains(out, "38;2;0;0;255") {
		t.Errorf("same size and mode kept the old picture: %q", out)
	}
}

func TestPictureMono(t *testing.T) {
	// Left half dark grey, right half light grey: stretched to the full range,
	// so the left is blank and the right full, with no colour codes.
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			v := uint8(60)
			if x >= 20 {
				v = 190
			}
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	for mode := range PictureModes {
		out := (&Picture{Image: img, Mode: mode, Mono: true}).Render(nil, 20, 5)
		if strings.Contains(out, "38;") || strings.Contains(out, "48;") {
			t.Errorf("%s: colour codes in black and white", PictureModeNames[mode])
		}
		row := []rune(strings.Split(out, "\n")[2])
		full := map[int]rune{PictureASCII: '$', PictureBlocks: '█', PictureBraille: '⣿', PictureBraille2: '⣿'}[mode]
		if row[0] != ' ' && row[0] != '⠀' || row[19] != full {
			t.Errorf("%s: row %q", PictureModeNames[mode], string(row))
		}
	}
}

func TestPictureEdges(t *testing.T) {
	// A bright square on black: its outline, nothing inside or out, and in
	// ASCII the sides as | and the top and bottom as -.
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			c := color.RGBA{0, 0, 0, 255}
			if x >= 20 && x < 60 && y >= 10 && y < 30 {
				c = color.RGBA{255, 255, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	ascii := ansi.Strip((&Picture{Image: img, Edges: EdgesOnly, Mono: true}).Render(nil, 40, 10))
	if !strings.Contains(ascii, "|") || !strings.Contains(ascii, "--") || strings.ContainsAny(ascii, "$@") {
		t.Errorf("ascii edges:\n%s", ascii)
	}
	for _, row := range strings.Split(ascii, "\n")[3:7] {
		if strings.Count(row, "|") != 2 {
			t.Errorf("a side is missing on %q:\n%s", row, ascii)
		}
	}
	mid := strings.Split(ascii, "\n")[5]
	if strings.Count(mid, "|") != 2 || strings.TrimSpace(mid[strings.Index(mid, "|")+1:strings.LastIndex(mid, "|")]) != "" {
		t.Errorf("middle row should be two sides with nothing between: %q", mid)
	}
	for _, mode := range []int{PictureBlocks, PictureBraille} {
		out := (&Picture{Image: img, Mode: mode, Edges: EdgesOnly}).Render(nil, 40, 10)
		if !strings.Contains(out, "38;2;") {
			t.Errorf("%s edges not in colour", PictureModeNames[mode])
		}
		if full := strings.Count(ansi.Strip(out), "█") + strings.Count(ansi.Strip(out), "⣿"); full > 10 {
			t.Errorf("%s edges filled the shape (%d full cells):\n%s", PictureModeNames[mode], full, ansi.Strip(out))
		}
	}
}

func TestPictureOutlined(t *testing.T) {
	// A mid-grey square on black: the fill as ramp characters inside, the
	// outline as | and - around it.
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			c := color.RGBA{0, 0, 0, 255}
			if x >= 20 && x < 60 && y >= 10 && y < 30 {
				c = color.RGBA{150, 150, 150, 255}
			}
			img.Set(x, y, c)
		}
	}
	for _, mono := range []bool{false, true} {
		out := ansi.Strip((&Picture{Image: img, Edges: EdgesOutline, Mono: mono}).Render(nil, 40, 10))
		mid := strings.Split(out, "\n")[5]
		inside := strings.TrimSpace(mid[strings.Index(mid, "|")+1 : strings.LastIndex(mid, "|")])
		if strings.Count(mid, "|") != 2 || inside == "" || strings.ContainsAny(inside, "|-") {
			t.Errorf("mono %v: want fill between two sides, got %q:\n%s", mono, mid, out)
		}
	}
	blocks := (&Picture{Image: img, Mode: PictureBlocks, Edges: EdgesOutline}).Render(nil, 40, 10)
	if !strings.Contains(blocks, "38;2;37;37;37") && !strings.Contains(blocks, "48;2;37;37;37") {
		t.Errorf("outline not darkened in colour half blocks")
	}
}

func TestPictureBraille2(t *testing.T) {
	// A cell half white, half blue (left dots white, right dots blue): the
	// brighter dots lit in white on blue, two colours in one cell.
	img := image.NewRGBA(image.Rect(0, 0, 2, 4))
	for y := range 4 {
		img.Set(0, y, color.RGBA{255, 255, 255, 255})
		img.Set(1, y, color.RGBA{0, 0, 200, 255})
	}
	p := &Picture{Image: img, Mode: PictureBraille2}
	out := p.Render(nil, 1, 1)
	if !strings.Contains(out, "38;2;255;255;255;48;2;0;0;200") || !strings.Contains(out, "⡇") {
		t.Errorf("want white dots on blue: %q", out)
	}
}

func TestParents(t *testing.T) {
	for rel, want := range map[string]string{
		"C:/photos/2024/x.png": "C:/photos/2024 C:/photos C:",
		"C:":                   "",
		"a/b":                  "a",
		"/tmp/x":               "/tmp",
	} {
		if got := strings.Join(Parents(rel), " "); got != want {
			t.Errorf("Parents(%q) = %q, want %q", rel, got, want)
		}
	}
}

func TestHighlight(t *testing.T) {
	src := "package main\n\n// greet says hi\nfunc greet() string {\n\treturn \"hi\" /* two\nlines */\n}\n"
	lines := Highlight("x.go", src)
	if len(lines) != 8 {
		t.Fatalf("%d lines", len(lines))
	}
	classAt := func(line int, word string) uint8 {
		i := strings.Index(string(lines[line].Text), word)
		if i < 0 {
			t.Fatalf("no %q on line %d", word, line)
		}
		return lines[line].Class[len([]rune(string(lines[line].Text)[:i]))]
	}
	if classAt(2, "greet") != SynComment || classAt(0, "package") != SynKeyword ||
		classAt(4, `"hi"`) != SynString || classAt(5, "lines") != SynComment || classAt(3, "greet") != SynFunction {
		t.Errorf("classes wrong: %v", lines)
	}
	out := lines[2].Render(nil, MarkNone, false)
	if !strings.Contains(out, "\x1b[2;3m") && !strings.Contains(out, "\x1b[3;2m") {
		t.Errorf("comment not faint italic: %q", out)
	}
	marked := lines[4].Render([]Mark{0, 0, 0, 0, 0, 0, 0, 0, MarkAdded, MarkAdded, MarkAdded, MarkAdded}, MarkAdded, false)
	if !strings.Contains(marked, "48;5;28") || !strings.Contains(marked, "48;5;22") || !strings.Contains(ansi.Strip(marked), `    return "hi"`) {
		t.Errorf("marked line %q", marked)
	}
	if n := Highlight("x.go", "x := 42"); n[0].Class[5] != SynNumber {
		t.Errorf("42 classed %d, want a number", n[0].Class[5])
	}
	if plain := Highlight("notes.unknownext", "just text"); string(plain[0].Text) != "just text" {
		t.Errorf("unknown language: %v", plain)
	}
}

func TestViewportFill(t *testing.T) {
	v := &Viewport{Fill: func(l string) string {
		if strings.HasPrefix(l, "+") {
			return LineFill(MarkAdded)
		}
		return ""
	}}
	v.SetContent("+added line that wraps onto a second row\nplain")
	app := tui.New(tui.El(v))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	rows := strings.Split(app.View().Content, "\n")
	for i := range 2 {
		if !strings.Contains(rows[i], "48;5;22") || ansi.StringWidth(rows[i]) != 20 {
			t.Errorf("row %d not filled to the width: %q", i, rows[i])
		}
	}
	if strings.Contains(rows[3], "48;5;22") {
		t.Errorf("plain line shaded: %q", rows[3])
	}
}
