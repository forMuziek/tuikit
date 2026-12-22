package widget

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// boxed puts c in a bordered, padded pane beside another, so clicks must be
// turned into the pane's own coordinates.
func boxed(c tui.Component) *tui.App {
	app := tui.New(tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Direction = tui.Row }), tui.Kids(
		tui.El(&List[string]{Items: []string{"other"}, Row: func(s string, w int) string { return s }}, tui.ID("left"),
			tui.With(func(s *tui.Style) { s.Width = tui.C(10); s.Border = true })),
		tui.El(c, tui.ID("main"), tui.With(func(s *tui.Style) {
			s.Grow, s.Border = 1, true
			s.Padding = tui.Edges{Left: 1, Right: 1}
		})),
	)))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 50, Height: 8})
	app.View()
	return app
}

// The main pane's content starts at column 10 (left pane) + 1 (border) + 1
// (padding), row 1.
const ox, oy = 12, 1

func click(app *tui.App, x, y int, mod tea.KeyMod) tea.Cmd {
	_, cmd := app.Update(tea.MouseClickMsg{X: ox + x, Y: oy + y, Button: tea.MouseLeft, Mod: mod})
	return cmd
}

// run hands on what a command gives (a double click's Enter).
func run(app *tui.App, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch m := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range m {
			run(app, c)
		}
	case nil:
	default:
		app.Update(m)
	}
}

func TestListMouse(t *testing.T) {
	var items []string
	for i := range 20 {
		items = append(items, fmt.Sprintf("item %d", i))
	}
	var moved, entered string
	l := &List[string]{Items: items, Row: func(s string, w int) string { return Line(s, "", w) },
		OnMove:  func(_ *tui.Ctx, s string) tea.Cmd { moved = s; return nil },
		OnEnter: func(_ *tui.Ctx, s string) tea.Cmd { entered = s; return nil }}
	app := boxed(l)

	run(app, click(app, 3, 2, 0))
	if l.Index() != 2 || moved != "item 2" || entered != "" {
		t.Errorf("click: index %d, moved %q, entered %q", l.Index(), moved, entered)
	}
	run(app, click(app, 3, 2, 0))
	if entered != "item 2" {
		t.Errorf("double click entered %q", entered)
	}

	// The wheel scrolls the view, not the selection, and need not be focused.
	app.Update(tea.MouseClickMsg{X: 2, Y: 1, Button: tea.MouseLeft})
	app.Update(tea.MouseWheelMsg{X: ox + 1, Y: oy + 1, Button: tea.MouseWheelDown})
	app.View()
	if off, _, _ := l.Scroll(); off != 3 || l.Index() != 2 {
		t.Errorf("wheel: offset %d, index %d", off, l.Index())
	}
	run(app, click(app, 1, 0, 0))
	if l.Index() != 3 {
		t.Errorf("click after scrolling picked %d, want 3", l.Index())
	}
	// A key brings the cursor back into view.
	l.Select(0)
	app.View()
	if off, _, _ := l.Scroll(); off != 0 {
		t.Errorf("offset %d after selecting the first", off)
	}
}

func TestEditorMouse(t *testing.T) {
	e := &Editor{}
	e.SetText("alpha beta\n\tgamma delta\nend")
	app := boxed(e)
	// The gutter: "1" and two spaces.
	run(app, click(app, 3+6, 0, 0))
	if e.Cursor() != (Pos{0, 6}) {
		t.Errorf("click put the cursor at %v", e.Cursor())
	}
	// A tab is four columns: column 4 is the g of gamma.
	run(app, click(app, 3+4, 1, tea.ModShift))
	if from, to, ok := e.Selection(); !ok || from != (Pos{0, 6}) || to != (Pos{1, 1}) {
		t.Errorf("shift+click selected %v..%v %v", from, to, ok)
	}
	run(app, click(app, 3+8, 1, 0))
	run(app, click(app, 3+8, 1, 0))
	if from, to, ok := e.Selection(); !ok || e.textBetween(from, to) != "gamma" {
		t.Errorf("double click selected %v..%v", from, to)
	}
	run(app, click(app, 3+8, 1, 0))
	if from, to, _ := e.Selection(); e.textBetween(from, to) != "\tgamma delta\n" {
		t.Errorf("triple click selected %q", e.textBetween(from, to))
	}

	// Drag from a click: the selection follows, the click starts it.
	app.Update(tea.MouseClickMsg{X: ox + 3, Y: oy + 0, Button: tea.MouseLeft})
	app.Update(tea.MouseMotionMsg{X: ox + 3 + 3, Y: oy + 2, Button: tea.MouseLeft})
	app.Update(tea.MouseReleaseMsg{X: ox + 3 + 3, Y: oy + 2, Button: tea.MouseLeft})
	if from, to, _ := e.Selection(); e.textBetween(from, to) != "alpha beta\n\tgamma delta\nend" {
		t.Errorf("drag selected %q", e.textBetween(from, to))
	}
	// Motion after the release selects nothing more.
	app.Update(tea.MouseMotionMsg{X: ox + 3, Y: oy + 0})
	if e.Cursor() != (Pos{2, 3}) {
		t.Errorf("motion after release moved the cursor to %v", e.Cursor())
	}
	// A right click on the selection keeps it, for the menu's Copy; off
	// it, it moves the cursor.
	app.Update(tea.MouseClickMsg{X: ox + 3 + 2, Y: oy + 1, Button: tea.MouseRight})
	if _, _, ok := e.Selection(); !ok {
		t.Error("right click on the selection dropped it")
	}
	if g := e.Commands(); len(g) != 1 || g[0].Commands[0].Label != "Cut" {
		t.Errorf("commands %+v", g)
	}
	e.SetText("alpha beta\nend")
	app.Update(tea.MouseClickMsg{X: ox + 3 + 2, Y: oy + 1, Button: tea.MouseRight})
	if _, _, ok := e.Selection(); ok || e.Cursor() != (Pos{1, 2}) {
		t.Errorf("right click off a selection: cursor %v", e.Cursor())
	}
}

func TestFileTreeAndMenuMouse(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "src/a.go", "README")
	var opened string
	ft := &FileTree{OnOpen: func(_ *tui.Ctx, n FileNode) tea.Cmd { opened = n.Rel; return nil }}
	ft.SetRoot(dir)
	app := boxed(ft)
	run(app, click(app, 0, 0, 0)) // the ▸ of src/
	if !ft.IsOpen("src") {
		t.Fatal("click on ▸ did not open src")
	}
	run(app, click(app, 5, 1, 0))
	run(app, click(app, 5, 1, 0))
	if opened != "src/a.go" {
		t.Errorf("double click opened %q", opened)
	}

	ran := ""
	m := NewMenu(MenuItem{Label: "First", Do: func(*tui.Ctx) tea.Cmd { ran = "first"; return nil }},
		MenuItem{Label: "Second", Do: func(*tui.Ctx) tea.Cmd { ran = "second"; return nil }})
	m.OnClose = func(*tui.Ctx) {}
	app = boxed(m)
	run(app, click(app, 2, 0, 0)) // focuses it, as the apps open it focused
	run(app, click(app, 2, 2, 0)) // the search line, then First, Second
	if ran != "second" {
		t.Errorf("click ran %q", ran)
	}
}

func mkdirs(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := root + "/" + f
		if i := strings.LastIndex(p, "/"); i > len(root) {
			if err := mkdirAll(p[:i]); err != nil {
				t.Fatal(err)
			}
		}
		if err := writeFile(p, "x"); err != nil {
			t.Fatal(err)
		}
	}
}

func mkdirAll(p string) error        { return os.MkdirAll(p, 0o755) }
func writeFile(p, body string) error { return os.WriteFile(p, []byte(body), 0o644) }

// cmdList is a list whose commands name its selected row.
type cmdList struct {
	List[string]
	ran *string
}

func (l *cmdList) Commands() []tui.CommandGroup {
	it, _ := l.Selected()
	return []tui.CommandGroup{{Name: it, Commands: []tui.Command{
		{Label: "Open", Key: "o", Do: func(*tui.Ctx) tea.Cmd { *l.ran = "open " + it; return nil }},
		{Label: "Delete", Key: "d", Do: func(*tui.Ctx) tea.Cmd { *l.ran = "delete " + it; return nil }},
	}}}
}

type popupShell struct {
	tui.Box
	p *PopupMenu
}

func (s *popupShell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if m, ok := msg.(tui.ContextMenu); ok {
		return s.p.Open(ctx, m)
	}
	return nil
}

func TestContextMenu(t *testing.T) {
	ran := ""
	l := &cmdList{List: List[string]{Items: []string{"a", "b", "c"}, Row: func(s string, w int) string { return s }}, ran: &ran}
	p := NewPopupMenu("context")
	sh := &popupShell{p: p}
	app := tui.New(tui.El(sh, tui.Kids(
		tui.El(&List[string]{Items: []string{"other"}, Row: func(s string, w int) string { return s }}, tui.ID("left"),
			tui.With(func(s *tui.Style) { s.Height = tui.C(3); s.Border = true })),
		tui.El(l, tui.ID("main"), tui.With(func(s *tui.Style) { s.Grow, s.Border = 1, true })),
		p.Node(),
	)))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	app.View()
	right := func(x, y int) {
		_, cmd := app.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
		run(app, cmd)
		app.View()
	}
	// main's rows start at y 4: left is 3 high, then main's border.
	right(5, 5)
	if l.Index() != 1 || p.Node().Style.Display != tui.DisplayFlex {
		t.Fatalf("right click: index %d, menu shown %v", l.Index(), p.Node().Style.Display == tui.DisplayFlex)
	}
	if r := p.Node().Rect(); r.X != 5 || r.Y != 5 {
		t.Errorf("menu at %d,%d, want the pointer 5,5", r.X, r.Y)
	}
	if out := ansi.Strip(app.View().Content); !strings.Contains(out, "Delete") {
		t.Errorf("menu not drawn:\n%s", out)
	}
	app.Update(keyMsg("d"))
	if ran != "delete b" || p.Node().Style.Display != tui.DisplayNone {
		t.Errorf("key d: ran %q, menu shown %v", ran, p.Node().Style.Display == tui.DisplayFlex)
	}
	_, cmd := app.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	run(app, cmd)
	if l.Index() != 2 {
		t.Errorf("focus not back on the list: index %d", l.Index())
	}

	// Near the bottom right it opens up and to the left; a click outside closes it.
	right(38, 10)
	if r := p.Node().Rect(); r.X+r.W > 40 || r.Y+r.H != 11 {
		t.Errorf("menu at %+v, want inside the screen ending on the pointer's row", r)
	}
	app.Update(tea.MouseClickMsg{X: 1, Y: 1, Button: tea.MouseLeft})
	if p.Node().Style.Display != tui.DisplayNone {
		t.Error("click outside left the menu open")
	}
	// A click on an item runs it.
	right(5, 4)
	app.View()
	r := p.Node().Rect()
	run(app, click(app, r.X+3-ox, r.Y+2-oy, 0)) // the border, the heading, then Open
	if ran != "open a" {
		t.Errorf("click ran %q", ran)
	}
}

func TestHover(t *testing.T) {
	l := &List[string]{Items: []string{"a", "b", "c"}, Row: func(s string, w int) string { return s }}
	app := boxed(l)
	move := func(x, y int) string {
		app.Update(tea.MouseMotionMsg{X: x, Y: y})
		return app.View().Content
	}
	// No colours from the terminal: the palette's bright black.
	out := move(ox+1, oy+2)
	if !strings.Contains(out, "\x1b[100mc") {
		t.Errorf("hovered row not drawn: %q", out)
	}
	app.Update(tea.BackgroundColorMsg{Color: color.RGBA{0, 0, 0, 255}})
	app.Update(tea.ForegroundColorMsg{Color: color.RGBA{200, 100, 250, 255}})
	out = move(ox+1, oy+1)
	if !strings.Contains(out, "\x1b[48;2;20;10;25mb") || strings.Contains(out, "\x1b[48;2;20;10;25mc") {
		t.Errorf("hover not moved to b in the theme's colours: %q", out)
	}
	// Along the same row nothing changes, and the frame is not drawn again.
	app.Update(tea.MouseMotionMsg{X: ox + 3, Y: oy + 1})
	if !app.Still() {
		t.Error("motion within a row redrew")
	}
	// The selected row keeps its reverse; leaving the list clears the hover.
	out = move(ox+1, oy)
	if strings.Contains(out, "\x1b[48;2;") {
		t.Errorf("hover drawn on the selected row: %q", out)
	}
	move(ox+1, oy+1)
	if out = move(2, 1); strings.Contains(out, "\x1b[48;2;") {
		t.Errorf("hover left behind: %q", out)
	}
}
