package widget

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

type editorRig struct {
	t   *testing.T
	e   *Editor
	app *tui.App
	cmd tea.Cmd
}

func newEditorRig(t *testing.T, text string) *editorRig {
	e := &Editor{Language: "x.go"}
	e.SetText(text)
	app := tui.New(tui.El(e))
	app.Init()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 6})
	return &editorRig{t: t, e: e, app: app}
}

// key sends keys as tea names them ("ctrl+shift+left", "a", "enter").
func (r *editorRig) key(names ...string) {
	for _, n := range names {
		r.app.Update(keyMsg(n))
	}
}

func keyMsg(name string) tea.KeyPressMsg {
	var m tea.KeyPressMsg
	parts := strings.Split(name, "+")
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			m.Mod |= tea.ModCtrl
		case "shift":
			m.Mod |= tea.ModShift
		case "alt":
			m.Mod |= tea.ModAlt
		}
	}
	switch base := parts[len(parts)-1]; base {
	case "left":
		m.Code = tea.KeyLeft
	case "right":
		m.Code = tea.KeyRight
	case "up":
		m.Code = tea.KeyUp
	case "down":
		m.Code = tea.KeyDown
	case "home":
		m.Code = tea.KeyHome
	case "end":
		m.Code = tea.KeyEnd
	case "enter":
		m.Code = tea.KeyEnter
	case "tab":
		m.Code = tea.KeyTab
	case "backspace":
		m.Code = tea.KeyBackspace
	case "delete":
		m.Code = tea.KeyDelete
	case "esc":
		m.Code = tea.KeyEscape
	case "space":
		m.Code, m.Text = tea.KeySpace, " "
	default:
		m.Code = []rune(base)[0]
		if m.Mod == 0 {
			m.Text = base
		}
	}
	return m
}

func (r *editorRig) typ(s string) {
	for _, c := range s {
		if c == ' ' {
			r.key("space")
			continue
		}
		r.app.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
	}
}

func (r *editorRig) want(text string, cur Pos) {
	r.t.Helper()
	if got := r.e.Text(); got != text {
		r.t.Errorf("text %q, want %q", got, text)
	}
	if r.e.Cursor() != cur {
		r.t.Errorf("cursor %v, want %v", r.e.Cursor(), cur)
	}
}

func TestEditorTyping(t *testing.T) {
	r := newEditorRig(t, "func main() {\n}")
	r.key("end")
	r.key("enter")
	r.typ("x := 1")
	r.key("enter")
	r.typ("y")
	r.want("func main() {\nx := 1\ny\n}", Pos{2, 1})

	// Enter keeps the indentation; Home goes to it, then to the start.
	r = newEditorRig(t, "\tif x {")
	r.key("end", "enter")
	r.typ("go()")
	r.want("\tif x {\n\tgo()", Pos{1, 5})
	r.key("home")
	r.want("\tif x {\n\tgo()", Pos{1, 1})
	r.key("home")
	r.want("\tif x {\n\tgo()", Pos{1, 0})

	// Backspace joins lines; Delete at the end too.
	r.key("backspace")
	r.want("\tif x {\tgo()", Pos{0, 7})
	r.key("left", "delete")
	r.want("\tif x \tgo()", Pos{0, 6})
	if !r.e.Modified() {
		t.Error("not modified")
	}

	r = newEditorRig(t, "alpha beta gamma")
	r.key("alt+f", "alt+f")
	r.want("alpha beta gamma", Pos{0, 10})
	r.key("alt+b")
	r.want("alpha beta gamma", Pos{0, 6})
}

func TestEditorUndo(t *testing.T) {
	r := newEditorRig(t, "")
	r.typ("hello world")
	r.key("enter")
	r.typ("bye")
	r.want("hello world\nbye", Pos{1, 3})
	r.key("ctrl+z")
	r.want("hello world\n", Pos{1, 0})
	r.key("ctrl+z")
	r.want("hello world", Pos{0, 11})
	r.key("ctrl+z") // "world" was one step, the space another
	r.want("hello ", Pos{0, 6})
	r.key("ctrl+z", "ctrl+z")
	r.want("", Pos{0, 0})
	if r.e.Modified() {
		t.Error("modified after undoing everything")
	}
	r.key("ctrl+y", "ctrl+shift+z")
	r.want("hello ", Pos{0, 6})
	r.e.MarkSaved()
	r.typ("x")
	r.key("ctrl+z")
	if r.e.Modified() {
		t.Error("modified after undoing back to the save")
	}
}

func TestEditorSelection(t *testing.T) {
	r := newEditorRig(t, "alpha beta\ngamma")
	r.key("ctrl+shift+right")
	if from, to, ok := r.e.Selection(); !ok || from != (Pos{0, 0}) || to != (Pos{0, 5}) {
		t.Errorf("selection %v %v %v", from, to, ok)
	}
	r.typ("A")
	r.want("A beta\ngamma", Pos{0, 1})

	// Copy and cut go to the clipboard; with nothing selected, the line.
	r.key("shift+down", "ctrl+shift+c")
	if r.e.clip != " beta\ng" {
		t.Errorf("copied %q", r.e.clip)
	}
	r.key("ctrl+x")
	r.want("Aamma", Pos{0, 1})
	r.key("ctrl+v")
	r.want("A beta\ngamma", Pos{1, 1})
	r.key("ctrl+c")
	if r.e.clip != "gamma\n" {
		t.Errorf("line copied %q", r.e.clip)
	}
	r.key("up", "ctrl+x")
	r.want("gamma", Pos{0, 0})

	// A paste from the terminal replaces the selection.
	r.key("ctrl+a")
	r.app.Update(tea.PasteMsg{Content: "one\r\ntwo"})
	r.want("one\ntwo", Pos{1, 3})

	// Esc drops a selection before it leaves.
	closed := false
	r.e.OnClose = func(*tui.Ctx) tea.Cmd { closed = true; return nil }
	r.key("shift+left", "esc")
	if _, _, ok := r.e.Selection(); ok || closed {
		t.Errorf("esc: selection kept %v, closed %v", ok, closed)
	}
	r.key("esc")
	if !closed {
		t.Error("esc did not close")
	}
}

func TestEditorIndent(t *testing.T) {
	r := newEditorRig(t, "a:\n  b\n  c\nd")
	r.key("down", "down", "end")
	r.key("tab")
	r.want("a:\n  b\n  c  \nd", Pos{2, 5})
	r.key("ctrl+z", "up", "home", "home", "shift+down", "shift+down", "tab")
	r.want("a:\n    b\n    c\nd", Pos{2, 5})
	r.key("shift+tab", "shift+tab")
	r.want("a:\nb\nc\nd", Pos{2, 1})

	r = newEditorRig(t, "x\n\ty")
	r.key("tab")
	r.want("\tx\n\ty", Pos{0, 1})
}

func TestEditorMoves(t *testing.T) {
	r := newEditorRig(t, "long line here\nab\nanother long one")
	r.key("end", "down")
	r.want(r.e.Text(), Pos{1, 2})
	r.key("down") // back to the column it came from
	r.want(r.e.Text(), Pos{2, 14})
	r.key("ctrl+left", "ctrl+left")
	r.want(r.e.Text(), Pos{2, 8})
	r.key("ctrl+home")
	r.want(r.e.Text(), Pos{0, 0})
	r.key("ctrl+end")
	r.want(r.e.Text(), Pos{2, 16})
	r.key("ctrl+backspace")
	r.want("long line here\nab\nanother long ", Pos{2, 13})
}

func TestEditorRender(t *testing.T) {
	r := newEditorRig(t, "package main\n\tx := \"s\"")
	out := ansi.Strip(r.app.View().Content)
	if !strings.Contains(out, "1  package main") || !strings.Contains(out, "2      x := \"s\"") {
		t.Errorf("render:\n%s", out)
	}
	// Long lines scroll sideways with the cursor.
	r = newEditorRig(t, strings.Repeat("abcdefghij", 8))
	r.key("end")
	out = ansi.Strip(r.app.View().Content)
	if !strings.Contains(out, "ghij ") || strings.Contains(out, "1  abc") {
		t.Errorf("scrolled:\n%s", out)
	}
	// Typing marks the highlighting stale; the tick redoes it.
	r = newEditorRig(t, "x")
	r.typ("y")
	if !r.e.stale || !r.e.waiting {
		t.Error("highlighting not pending after typing")
	}
	r.app.Update(highlightTick{r.e.id})
	if r.e.stale || len(r.e.code) != 1 || string(r.e.code[0].Text) != "yx" {
		t.Errorf("highlighting not redone: %+v", r.e.code)
	}
}
