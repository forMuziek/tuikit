package widget

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
)

// Pos is a place in an Editor's text: a line and a character in it, from 0.
type Pos struct{ Row, Col int }

func (a Pos) before(b Pos) bool { return a.Row < b.Row || a.Row == b.Row && a.Col < b.Col }

// edit is one change, enough to undo and redo it: the text that was at At
// (Removed) and the text put there (Inserted), with where the cursor was
// before and after.
type edit struct {
	At                Pos
	Removed, Inserted string
	CursorBefore      Pos
	CursorAfter       Pos
	// typing marks a run of typed characters, merged into one undo step.
	typing bool
}

// Editor edits text with the keys VS Code has: arrows, Home/End, Ctrl+arrows
// by word, PgUp/PgDn, Shift with any of them to select, Ctrl+A; Ctrl+C/X/V
// (and with Shift) through the system clipboard; Ctrl+Z, Ctrl+Y and
// Ctrl+Shift+Z; Tab and Shift+Tab indent; Enter keeps the indentation.
// Ctrl+S runs OnSave and Esc OnClose. Lines are not wrapped; tabs show as
// four columns. Highlighting follows Language, a file name, and is redone a
// moment after typing stops.
type Editor struct {
	Language string
	OnSave   func(ctx *tui.Ctx) tea.Cmd
	OnClose  func(ctx *tui.Ctx) tea.Cmd

	lines  [][]rune
	cur    Pos
	anchor *Pos // the other end of the selection, nil when none
	goal   int  // the screen column up and down keep to
	top    int
	left   int // screen columns scrolled sideways
	shown  int // rows the last render had
	gutter int // columns the line numbers took in the last render
	// free: the wheel moved the view, which then need not show the cursor
	// until a key or click moves it.
	free bool

	undo, redo []edit
	version    int // changes made, less those undone
	saved      int // version at the last load or save

	clip string // what was last copied, for a Ctrl+V the terminal passes on

	code    []CodeLine
	stale   bool // the highlighting is behind the text
	waiting bool // a highlight tick is on its way
	id      int64
}

const tabWidth = 4

// highlightAfter is how long typing must pause before the highlighting is
// redone over the whole text.
var highlightAfter = 150 * time.Millisecond

type highlightTick struct{ id int64 }

var editorIDs int64

func (*Editor) Focusable() bool { return true }

// SetText replaces the text, the cursor at the start, history cleared, and
// counts as saved.
func (e *Editor) SetText(s string) {
	e.lines = nil
	for l := range strings.SplitSeq(s, "\n") {
		e.lines = append(e.lines, []rune(l))
	}
	e.cur, e.anchor, e.goal, e.top, e.left = Pos{}, nil, 0, 0, 0
	e.undo, e.redo, e.version, e.saved = nil, nil, 0, 0
	if e.id == 0 {
		editorIDs++
		e.id = editorIDs
	}
	e.code = Highlight(e.Language, s)
	e.stale = false
}

// Text is the text, lines joined by "\n".
func (e *Editor) Text() string {
	out := make([]string, len(e.lines))
	for i, l := range e.lines {
		out[i] = string(l)
	}
	return strings.Join(out, "\n")
}

// Modified says the text differs from the last SetText or MarkSaved, as far
// as the history tells (typing a character and deleting it again is a change
// and its undo, so it counts as unmodified only through Ctrl+Z).
func (e *Editor) Modified() bool { return e.version != e.saved }

// MarkSaved records the text as saved.
func (e *Editor) MarkSaved() { e.saved = e.version }

func (e *Editor) Cursor() Pos { return e.cur }

// Selection is the selected span, start before end; ok false when nothing
// is selected.
func (e *Editor) Selection() (from, to Pos, ok bool) {
	if e.anchor == nil || *e.anchor == e.cur {
		return Pos{}, Pos{}, false
	}
	if e.anchor.before(e.cur) {
		return *e.anchor, e.cur, true
	}
	return e.cur, *e.anchor, true
}

func (e *Editor) textBetween(from, to Pos) string {
	if from.Row == to.Row {
		return string(e.lines[from.Row][from.Col:to.Col])
	}
	var b strings.Builder
	b.WriteString(string(e.lines[from.Row][from.Col:]))
	for r := from.Row + 1; r < to.Row; r++ {
		b.WriteString("\n" + string(e.lines[r]))
	}
	b.WriteString("\n" + string(e.lines[to.Row][:to.Col]))
	return b.String()
}

// splice puts text in place of from..to and gives where it ends: the one
// change every edit goes through.
func (e *Editor) splice(from, to Pos, text string) Pos {
	head := append([]rune(nil), e.lines[from.Row][:from.Col]...)
	tail := append([]rune(nil), e.lines[to.Row][to.Col:]...)
	parts := strings.Split(text, "\n")
	repl := make([][]rune, len(parts))
	for i, p := range parts {
		repl[i] = []rune(p)
	}
	end := Pos{from.Row + len(parts) - 1, len(repl[len(repl)-1])}
	if len(parts) == 1 {
		end.Col += from.Col
	}
	repl[0] = append(head, repl[0]...)
	repl[len(repl)-1] = append(repl[len(repl)-1], tail...)
	e.lines = append(e.lines[:from.Row], append(repl, e.lines[to.Row+1:]...)...)
	e.stale = true
	return end
}

// change replaces from..to with text as one undoable step, the cursor
// after it.
func (e *Editor) change(from, to Pos, text string, typing bool) {
	ed := edit{At: from, Removed: e.textBetween(from, to), Inserted: text, CursorBefore: e.cur, typing: typing}
	end := e.splice(from, to, text)
	ed.CursorAfter = end
	e.cur, e.anchor = end, nil
	e.goal = e.screenCol(end)
	e.redo = nil
	if n := len(e.undo); typing && n > 0 && e.undo[n-1].typing && e.undo[n-1].CursorAfter == from &&
		e.undo[n-1].Removed == "" && ed.Removed == "" && !strings.ContainsRune(text, '\n') &&
		wordish(e.undo[n-1].Inserted) == wordish(text) {
		e.undo[n-1].Inserted += text
		e.undo[n-1].CursorAfter = end
		return // one step with the run of typing before it
	}
	e.undo = append(e.undo, ed)
	e.version++
}

// wordish says text is word characters, so a run of them undoes as one, a
// space or punctuation starting the next step, as editors do.
func wordish(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func (e *Editor) endOf(start Pos, text string) Pos {
	parts := strings.Split(text, "\n")
	if len(parts) == 1 {
		return Pos{start.Row, start.Col + len([]rune(text))}
	}
	return Pos{start.Row + len(parts) - 1, len([]rune(parts[len(parts)-1]))}
}

func (e *Editor) Undo() bool {
	n := len(e.undo)
	if n == 0 {
		return false
	}
	ed := e.undo[n-1]
	e.undo = e.undo[:n-1]
	e.splice(ed.At, e.endOf(ed.At, ed.Inserted), ed.Removed)
	e.cur, e.anchor = ed.CursorBefore, nil
	e.goal = e.screenCol(e.cur)
	e.redo = append(e.redo, ed)
	e.version--
	return true
}

func (e *Editor) Redo() bool {
	n := len(e.redo)
	if n == 0 {
		return false
	}
	ed := e.redo[n-1]
	e.redo = e.redo[:n-1]
	e.splice(ed.At, e.endOf(ed.At, ed.Removed), ed.Inserted)
	ed.typing = false
	e.cur, e.anchor = ed.CursorAfter, nil
	e.goal = e.screenCol(e.cur)
	e.undo = append(e.undo, ed)
	e.version++
	return true
}

// insert puts text where the cursor is, over the selection if any.
func (e *Editor) insert(text string, typing bool) {
	from, to, ok := e.Selection()
	if !ok {
		from, to = e.cur, e.cur
	}
	e.change(from, to, text, typing && !ok)
}

// indentUnit is what Tab inserts: a tab when the file indents with tabs,
// else as many spaces as its shallowest indented line (4 when none).
func (e *Editor) indentUnit() string {
	spaces := 0
	for _, l := range e.lines {
		if len(l) > 0 && l[0] == '\t' {
			return "\t"
		}
		n := 0
		for n < len(l) && l[n] == ' ' {
			n++
		}
		if n > 0 && n < len(l) && (spaces == 0 || n < spaces) {
			spaces = n
		}
	}
	if spaces < 2 || spaces > 8 {
		spaces = tabWidth
	}
	return strings.Repeat(" ", spaces)
}

func leading(l []rune) int {
	n := 0
	for n < len(l) && (l[n] == ' ' || l[n] == '\t') {
		n++
	}
	return n
}

// shift indents (or outdents) the lines from..to, the selection kept over
// them.
func (e *Editor) shift(fromRow, toRow int, out bool) {
	unit := e.indentUnit()
	var b strings.Builder
	for r := fromRow; r <= toRow; r++ {
		l := e.lines[r]
		switch {
		case !out && len(l) > 0:
			b.WriteString(unit + string(l))
		case out:
			cut := 0
			if len(l) > 0 && l[0] == '\t' {
				cut = 1
			} else {
				for cut < len(unit) && cut < len(l) && l[cut] == ' ' {
					cut++
				}
			}
			b.WriteString(string(l[cut:]))
		default:
			b.WriteString(string(l))
		}
		if r < toRow {
			b.WriteString("\n")
		}
	}
	text := b.String()
	if text == e.textBetween(Pos{fromRow, 0}, Pos{toRow, len(e.lines[toRow])}) {
		return
	}
	had := e.anchor != nil
	e.change(Pos{fromRow, 0}, Pos{toRow, len(e.lines[toRow])}, text, false)
	if had || fromRow != toRow {
		a := Pos{fromRow, 0}
		e.anchor, e.cur = &a, Pos{toRow, len(e.lines[toRow])}
	}
}

// screenCol is where a position shows, tabs expanded.
func (e *Editor) screenCol(p Pos) int {
	c := 0
	for _, r := range e.lines[p.Row][:min(p.Col, len(e.lines[p.Row]))] {
		if r == '\t' {
			c += tabWidth - c%tabWidth
		} else {
			c += max(1, ansi.StringWidth(string(r)))
		}
	}
	return c
}

// colAt is the character of line row at screen column sc, or the line's end.
func (e *Editor) colAt(row, sc int) int {
	c := 0
	for i, r := range e.lines[row] {
		w := max(1, ansi.StringWidth(string(r)))
		if r == '\t' {
			w = tabWidth - c%tabWidth
		}
		if c+w > sc {
			return i
		}
		c += w
	}
	return len(e.lines[row])
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func (e *Editor) wordLeft(p Pos) Pos {
	if p.Col == 0 {
		if p.Row == 0 {
			return p
		}
		return Pos{p.Row - 1, len(e.lines[p.Row-1])}
	}
	l, c := e.lines[p.Row], p.Col
	for c > 0 && unicode.IsSpace(l[c-1]) {
		c--
	}
	if c > 0 && isWord(l[c-1]) {
		for c > 0 && isWord(l[c-1]) {
			c--
		}
	} else if c > 0 {
		for c > 0 && !isWord(l[c-1]) && !unicode.IsSpace(l[c-1]) {
			c--
		}
	}
	return Pos{p.Row, c}
}

func (e *Editor) wordRight(p Pos) Pos {
	l := e.lines[p.Row]
	if p.Col == len(l) {
		if p.Row == len(e.lines)-1 {
			return p
		}
		return Pos{p.Row + 1, 0}
	}
	c := p.Col
	for c < len(l) && unicode.IsSpace(l[c]) {
		c++
	}
	if c < len(l) && isWord(l[c]) {
		for c < len(l) && isWord(l[c]) {
			c++
		}
	} else {
		for c < len(l) && !isWord(l[c]) && !unicode.IsSpace(l[c]) {
			c++
		}
	}
	return Pos{p.Row, c}
}

// move puts the cursor at p, extending the selection when selecting, else
// dropping it; keepGoal leaves the column up and down aim for.
func (e *Editor) move(p Pos, selecting, keepGoal bool) {
	if selecting && e.anchor == nil {
		a := e.cur
		e.anchor = &a
	}
	if !selecting {
		e.anchor = nil
	}
	e.cur = p
	if !keepGoal {
		e.goal = e.screenCol(p)
	}
}

func (e *Editor) highlightLater() tea.Cmd {
	if !e.stale || e.waiting {
		return nil
	}
	e.waiting = true
	id := e.id
	return tea.Tick(highlightAfter, func(time.Time) tea.Msg { return highlightTick{id} })
}

// copyText puts text on the system clipboard (OSC 52) and keeps it for a
// Ctrl+V that reaches the editor as a key.
func (e *Editor) copyText(text string) tea.Cmd {
	e.clip = text
	return tea.SetClipboard(text)
}

// selectedOrLine is the selection, or with none the cursor's whole line
// with its line break, as VS Code copies and cuts.
func (e *Editor) selectedOrLine() (from, to Pos, text string) {
	if from, to, ok := e.Selection(); ok {
		return from, to, e.textBetween(from, to)
	}
	r := e.cur.Row
	if r < len(e.lines)-1 {
		return Pos{r, 0}, Pos{r + 1, 0}, string(e.lines[r]) + "\n"
	}
	if r > 0 {
		return Pos{r - 1, len(e.lines[r-1])}, Pos{r, len(e.lines[r])}, string(e.lines[r]) + "\n"
	}
	return Pos{r, 0}, Pos{r, len(e.lines[r])}, string(e.lines[r]) + "\n"
}

func (e *Editor) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if e.lines == nil {
		e.SetText("")
	}
	switch m := msg.(type) {
	case highlightTick:
		if m.id == e.id {
			e.waiting = false
			if e.stale {
				e.code = Highlight(e.Language, e.Text())
				e.stale = false
			}
		}
		return nil
	case tea.PasteMsg:
		if !ctx.Focused() {
			return nil
		}
		ctx.Stop()
		e.free = false
		e.insert(strings.ReplaceAll(m.Content, "\r\n", "\n"), false)
		return e.highlightLater()
	case tui.Click:
		if m.Button == tea.MouseRight {
			// The cursor goes to the click, unless it is on the selection,
			// which the menu's Copy and Cut are for.
			ctx.Stop()
			p := e.posAt(m.X, m.Y)
			if from, to, ok := e.Selection(); !ok || p.before(from) || !p.before(to) {
				e.move(p, false, false)
			}
			return nil
		}
		if m.Button != tea.MouseLeft {
			return nil
		}
		ctx.Stop()
		e.free = false
		p := e.posAt(m.X, m.Y)
		switch m.Count {
		case 2:
			from, to := e.wordAt(p)
			e.anchor, e.cur = &from, to
		case 3:
			from, to := Pos{p.Row, 0}, Pos{p.Row, len(e.lines[p.Row])}
			if p.Row < len(e.lines)-1 {
				to = Pos{p.Row + 1, 0}
			}
			e.anchor, e.cur = &from, to
		default:
			e.move(p, m.Mod&tea.ModShift != 0, false)
		}
		return nil
	case tui.Drag:
		e.free = false
		e.move(e.posAt(m.X, m.Y), true, false)
		return nil
	case tui.Wheel:
		ctx.Stop()
		e.top = max(0, min(e.top+m.Delta, len(e.lines)-1))
		e.free = true
		return nil
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			return nil
		}
		return e.key(ctx, m)
	}
	return nil
}

// posAt is the text position at x, y of the editor's box.
func (e *Editor) posAt(x, y int) Pos {
	row := max(0, min(len(e.lines)-1, e.top+y))
	return Pos{row, e.colAt(row, max(0, e.left+x-e.gutter))}
}

// wordAt is the word around p, or the one character there when it is not
// a word's.
func (e *Editor) wordAt(p Pos) (Pos, Pos) {
	l := e.lines[p.Row]
	if p.Col >= len(l) {
		return p, p
	}
	if !isWord(l[p.Col]) {
		return p, Pos{p.Row, p.Col + 1}
	}
	a, b := p.Col, p.Col
	for a > 0 && isWord(l[a-1]) {
		a--
	}
	for b < len(l) && isWord(l[b]) {
		b++
	}
	return Pos{p.Row, a}, Pos{p.Row, b}
}

func (e *Editor) key(ctx *tui.Ctx, m tea.KeyPressMsg) tea.Cmd {
	e.free = false
	k := m.String()
	sel := strings.Contains(k, "shift+")
	base := strings.Replace(k, "shift+", "", 1)
	last := len(e.lines) - 1
	line := e.lines[e.cur.Row]
	page := max(1, e.shown-1)
	vertical := func(d int) {
		r := max(0, min(last, e.cur.Row+d))
		p := Pos{r, e.colAt(r, e.goal)}
		if r == e.cur.Row && d < 0 {
			p.Col = 0
		} else if r == e.cur.Row && d > 0 {
			p.Col = len(line)
		}
		e.move(p, sel, true)
	}
	var cmd tea.Cmd
	switch base {
	case "left":
		if from, _, ok := e.Selection(); ok && !sel {
			e.move(from, false, false)
			break
		}
		p := e.cur
		if p.Col > 0 {
			p.Col--
		} else if p.Row > 0 {
			p = Pos{p.Row - 1, len(e.lines[p.Row-1])}
		}
		e.move(p, sel, false)
	case "right":
		if _, to, ok := e.Selection(); ok && !sel {
			e.move(to, false, false)
			break
		}
		p := e.cur
		if p.Col < len(line) {
			p.Col++
		} else if p.Row < last {
			p = Pos{p.Row + 1, 0}
		}
		e.move(p, sel, false)
	case "up":
		vertical(-1)
	case "down":
		vertical(1)
	case "pgup":
		vertical(-page)
	case "pgdown":
		vertical(page)
	case "home":
		// The indentation first, then the line's start, as VS Code does.
		col := leading(line)
		if e.cur.Col == col {
			col = 0
		}
		e.move(Pos{e.cur.Row, col}, sel, false)
	case "end":
		e.move(Pos{e.cur.Row, len(line)}, sel, false)
	case "ctrl+home":
		e.move(Pos{}, sel, false)
	case "ctrl+end":
		e.move(Pos{last, len(e.lines[last])}, sel, false)
	case "ctrl+left", "alt+left", "alt+b":
		e.move(e.wordLeft(e.cur), sel, false)
	case "ctrl+right", "alt+right", "alt+f":
		e.move(e.wordRight(e.cur), sel, false)
	case "ctrl+a":
		a := Pos{}
		e.anchor = &a
		e.cur = Pos{last, len(e.lines[last])}
	case "ctrl+c":
		_, _, text := e.selectedOrLine()
		cmd = e.copyText(text)
	case "ctrl+x":
		from, to, text := e.selectedOrLine()
		cmd = e.copyText(text)
		e.anchor = nil
		e.change(from, to, "", false)
	case "ctrl+v":
		if e.clip != "" {
			e.insert(e.clip, false)
		}
	case "ctrl+z":
		if sel {
			e.Redo()
		} else {
			e.Undo()
		}
	case "ctrl+y":
		e.Redo()
	case "ctrl+s":
		ctx.Stop()
		if e.OnSave != nil {
			return e.OnSave(ctx)
		}
		return nil
	case "esc":
		ctx.Stop()
		if e.anchor != nil {
			e.anchor = nil
			return nil
		}
		if e.OnClose != nil {
			return e.OnClose(ctx)
		}
		return nil
	case "enter":
		if sel {
			return nil
		}
		indent := string(line[:min(leading(line), e.cur.Col)])
		e.insert("\n"+indent, false)
	case "tab":
		from, to, ok := e.Selection()
		switch {
		case sel:
			r0, r1 := e.cur.Row, e.cur.Row
			if ok {
				r0, r1 = from.Row, to.Row
				if to.Col == 0 && to.Row > from.Row {
					r1--
				}
			}
			e.shift(r0, r1, true)
		case ok && from.Row != to.Row:
			r1 := to.Row
			if to.Col == 0 {
				r1--
			}
			e.shift(from.Row, r1, false)
		default:
			e.insert(e.indentUnit(), false)
		}
	case "backspace":
		if sel {
			return nil
		}
		if from, to, ok := e.Selection(); ok {
			e.change(from, to, "", false)
			break
		}
		if e.cur.Col == 0 && e.cur.Row == 0 {
			break
		}
		from := Pos{e.cur.Row, e.cur.Col - 1}
		if e.cur.Col == 0 {
			from = Pos{e.cur.Row - 1, len(e.lines[e.cur.Row-1])}
		}
		e.change(from, e.cur, "", false)
	case "delete":
		if sel {
			return nil
		}
		if from, to, ok := e.Selection(); ok {
			e.change(from, to, "", false)
			break
		}
		to := Pos{e.cur.Row, e.cur.Col + 1}
		if e.cur.Col == len(line) {
			if e.cur.Row == last {
				break
			}
			to = Pos{e.cur.Row + 1, 0}
		}
		e.change(e.cur, to, "", false)
	case "ctrl+backspace", "alt+backspace", "ctrl+w":
		if from, to, ok := e.Selection(); ok {
			e.change(from, to, "", false)
		} else {
			e.change(e.wordLeft(e.cur), e.cur, "", false)
		}
	case "ctrl+delete", "alt+delete":
		if from, to, ok := e.Selection(); ok {
			e.change(from, to, "", false)
		} else {
			e.change(e.cur, e.wordRight(e.cur), "", false)
		}
	case "space":
		e.insert(" ", true)
	default:
		if m.Text == "" || m.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return nil // ctrl+p and the like are the app's
		}
		e.insert(m.Text, true)
	}
	ctx.Stop()
	return tea.Batch(cmd, e.highlightLater())
}

// Scroll reports the rows shown, for the pane's scrollbar.
func (e *Editor) Scroll() (offset, visible, total int) { return e.top, e.shown, len(e.lines) }

var (
	gutterStyle    = lipgloss.NewStyle().Faint(true)
	curGutterStyle = lipgloss.NewStyle().Bold(true)
	selectStyle    = lipgloss.NewStyle().Reverse(true)
)

func (e *Editor) Render(ctx *tui.Ctx, w, h int) string {
	if e.lines == nil {
		e.SetText("")
	}
	if w <= 0 || h <= 0 {
		return ""
	}
	e.shown = h
	if !e.free && e.cur.Row < e.top {
		e.top = e.cur.Row
	}
	if !e.free && e.cur.Row >= e.top+h {
		e.top = e.cur.Row - h + 1
	}
	e.top = max(0, min(e.top, len(e.lines)-1))
	digits := len(strconv.Itoa(len(e.lines)))
	gutter := digits + 2
	e.gutter = gutter
	room := max(1, w-gutter)
	if sc := e.screenCol(e.cur); !e.free && sc < e.left {
		e.left = sc
	} else if !e.free && sc >= e.left+room {
		e.left = sc - room + 1
	}
	from, to, selecting := e.Selection()
	focused := ctx.Focused()
	out := make([]string, 0, h)
	for row := e.top; row < min(len(e.lines), e.top+h); row++ {
		num := strconv.Itoa(row + 1)
		g := strings.Repeat(" ", digits-len(num)) + num + "  "
		if row == e.cur.Row {
			g = curGutterStyle.Render(g)
		} else {
			g = gutterStyle.Render(g)
		}
		out = append(out, g+e.renderLine(row, room, from, to, selecting, focused))
	}
	for len(out) < h {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// renderLine draws the visible part of a line: syntax colours, the
// selection reversed, the cursor a reversed cell. Runs of one look are drawn
// together: a style per character would cost a frame its speed.
func (e *Editor) renderLine(row, room int, from, to Pos, selecting, focused bool) string {
	l := e.lines[row]
	var code *CodeLine
	if row < len(e.code) && (!e.stale || sameRunes(e.code[row].Text, l)) && len(e.code[row].Text) == len(l) {
		code = &e.code[row]
	}
	const (
		lookCursor = -1
		lookSel    = -2
		lookPlain  = -3
	)
	look := func(i int) int {
		p := Pos{row, i}
		switch {
		case focused && row == e.cur.Row && i == e.cur.Col:
			return lookCursor
		case selecting && !p.before(from) && p.before(to):
			return lookSel
		case code != nil && i < len(l):
			return int(code.Class[i])
		}
		return lookPlain
	}
	var b strings.Builder
	var run strings.Builder
	runLook := lookPlain
	flush := func() {
		if run.Len() == 0 {
			return
		}
		switch {
		case runLook == lookCursor:
			b.WriteString(cursorStyle.Render(run.String()))
		case runLook == lookSel:
			b.WriteString(selectStyle.Render(run.String()))
		case runLook >= 0:
			b.WriteString(synStyles[uint8(runLook)].Render(run.String()))
		default:
			b.WriteString(run.String())
		}
		run.Reset()
	}
	add := func(text string, lk int) {
		if lk != runLook {
			flush()
			runLook = lk
		}
		run.WriteString(text)
	}
	sc, end := 0, e.left+room
	for i := 0; i < len(l) && sc < end; i++ {
		r := l[i]
		text, wd := string(r), max(1, ansi.StringWidth(string(r)))
		if r == '\t' {
			wd = tabWidth - sc%tabWidth
			text = strings.Repeat(" ", wd)
		}
		switch {
		case sc+wd <= e.left:
		case sc < e.left: // a wide character or tab cut at the left edge
			add(strings.Repeat(" ", sc+wd-e.left), look(i))
		case sc+wd > end:
			sc = end
			continue
		default:
			add(text, look(i))
		}
		sc += wd
	}
	// The cursor after the last character, or the selected line break.
	if sc >= e.left && sc < end {
		if lk := look(len(l)); lk == lookCursor || lk == lookSel && row < to.Row {
			add(" ", lk)
		}
	}
	flush()
	return b.String()
}

func sameRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Commands are the clipboard and undo actions, for a context menu or the
// palette of whatever shows the editor.
func (e *Editor) Commands() []tui.CommandGroup {
	press := func(label, key string, code rune, mod tea.KeyMod) tui.Command {
		return tui.Command{Label: label, Key: key, Do: func(ctx *tui.Ctx) tea.Cmd {
			return e.key(ctx, tea.KeyPressMsg{Code: code, Mod: mod})
		}}
	}
	cs := []tui.Command{}
	if _, _, ok := e.Selection(); ok {
		cs = append(cs, press("Cut", "ctrl+x", 'x', tea.ModCtrl), press("Copy", "ctrl+c", 'c', tea.ModCtrl))
	}
	if e.clip != "" {
		cs = append(cs, press("Paste", "ctrl+v", 'v', tea.ModCtrl))
	}
	cs = append(cs, press("Select all", "ctrl+a", 'a', tea.ModCtrl))
	if len(e.undo) > 0 {
		cs = append(cs, press("Undo", "ctrl+z", 'z', tea.ModCtrl))
	}
	if len(e.redo) > 0 {
		cs = append(cs, press("Redo", "ctrl+y", 'y', tea.ModCtrl))
	}
	return []tui.CommandGroup{{Name: "Edit", Commands: cs}}
}
