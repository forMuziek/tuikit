package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/db"
	"tui/widget"
)

// rowLimit is how many rows of a result are fetched.
const rowLimit = 1000

// cellMax caps a column's width; a longer value is cut, and Enter shows the
// row whole.
const cellMax = 40

// Results shows the last run: a summary line, then the last result that has
// columns as a grid with a row cursor. ← → scroll by column; Enter shows the
// cursor's row as column-value lines (Enter or Esc goes back).
type Results struct {
	conn    string
	sql     string
	res     []db.Result
	err     error
	took    time.Duration
	running bool
	shown   bool // something has run
	notices []db.Notice
	// messages shows every notice in the text view, from m.
	messages bool

	grid       *db.Result
	width      []int
	row, top   int
	gridY      int // the first row's line, for clicks
	hover      int // one more than the line under the pointer, 0 for none
	col        int // first column shown
	record     bool
	text       widget.Viewport // errors and the record view
	shownRows  int
	shownCols  int // columns the last render fit
	lastHeight int
}

func (*Results) Focusable() bool { return true }

// inText says the text view is shown in place of the grid.
func (r *Results) inText() bool {
	return r.grid == nil || r.record || r.messages || r.err != nil && !errors.Is(r.err, db.ErrCut)
}

func (r *Results) Scroll() (offset, visible, total int) {
	if r.inText() {
		return r.text.Scroll()
	}
	return r.top, r.shownRows, len(r.grid.Rows)
}

func (r *Results) start(conn, sql string) {
	*r = Results{conn: conn, sql: sql, running: true, shown: true}
}

func (r *Results) finish(res []db.Result, err error, took time.Duration, notices []db.Notice) {
	r.res, r.err, r.took, r.running, r.notices = res, err, took, false, notices
	for i := len(res) - 1; i >= 0; i-- {
		if len(res[i].Columns) > 0 {
			r.grid = &res[i]
			break
		}
	}
	if r.grid != nil {
		r.width = make([]int, len(r.grid.Columns))
		for i, c := range r.grid.Columns {
			r.width[i] = min(cellMax, max(ansi.StringWidth(c), 4))
		}
		for _, row := range r.grid.Rows {
			for i, c := range row {
				r.width[i] = max(r.width[i], min(cellMax, ansi.StringWidth(cellText(c))))
			}
		}
	}
	if err != nil && !errors.Is(err, db.ErrCut) {
		r.text.SetContent(errorText(r.sql, err))
	}
}

// inlineNotices is how many notices show above the grid; more, and the
// last line says m shows them all.
const inlineNotices = 3

// noticeLine is a notice on one line: WARNING in bold, the rest faint.
func noticeLine(n db.Notice) string {
	sev := faint.Render(n.Severity + ": ")
	if n.Severity == "WARNING" {
		sev = bold.Render(n.Severity + ": ")
	}
	line := sev + strings.Join(strings.Fields(n.Message), " ")
	if n.Hint != "" {
		line += faint.Render(" · hint: " + n.Hint)
	}
	return line
}

// noticesText is every notice whole, with detail, hint and where it was
// raised.
func (r *Results) noticesText() string {
	var b strings.Builder
	head := fmt.Sprintf("%d %s · m goes back", len(r.notices), plural(len(r.notices), "message", "messages"))
	if len(r.notices) == db.MaxNotices {
		head = fmt.Sprintf("The first %d messages; more were not kept · m goes back", db.MaxNotices)
	}
	b.WriteString(faint.Render(head) + "\n\n")
	for _, n := range r.notices {
		b.WriteString(noticeLine(n) + "\n")
		if n.Detail != "" {
			b.WriteString("  " + n.Detail + "\n")
		}
		if n.Where != "" {
			b.WriteString("  " + faint.Render(firstLine(n.Where)) + "\n")
		}
	}
	return b.String()
}

// noticeLines are the notices shown above the grid or error.
func (r *Results) noticeLines() []string {
	var out []string
	if len(r.notices) <= inlineNotices {
		for _, n := range r.notices {
			out = append(out, noticeLine(n))
		}
		return out
	}
	for _, n := range r.notices[:inlineNotices-1] {
		out = append(out, noticeLine(n))
	}
	more := len(r.notices) - (inlineNotices - 1)
	return append(out, faint.Render(fmt.Sprintf("… and %d more %s · m shows them all", more, plural(more, "message", "messages"))))
}

// cellText is a value on one line: NULL spelled out, breaks and tabs shown
// as marks.
func cellText(c db.Cell) string {
	if c.Null {
		return "NULL"
	}
	return strings.NewReplacer("\r\n", "↵", "\n", "↵", "\t", "→").Replace(c.Text)
}

// errorText is Postgres's error with its detail and hint, and the line of
// sql it points at, marked.
func errorText(sql string, err error) string {
	pe, ok := db.PgError(err)
	if !ok {
		return err.Error()
	}
	var b strings.Builder
	b.WriteString(bold.Render(pe.Severity+": ") + pe.Message + faint.Render(" ("+pe.Code+")") + "\n")
	if pe.Detail != "" {
		b.WriteString(pe.Detail + "\n")
	}
	if pe.Hint != "" {
		b.WriteString(faint.Render("Hint: ") + pe.Hint + "\n")
	}
	if pe.Position > 0 {
		runes := []rune(sql)
		at := min(int(pe.Position)-1, len(runes))
		start := strings.LastIndex(string(runes[:at]), "\n") + 1
		line := string(runes[:at])[start:]
		rest := string(runes[at:])
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			rest = rest[:i]
		}
		n := strings.Count(string(runes[:at]), "\n") + 1
		b.WriteString(fmt.Sprintf("\nLine %d:\n%s%s\n%s^", n, line, rest, strings.Repeat(" ", ansi.StringWidth(line))))
	}
	return b.String()
}

func (r *Results) summary() string {
	if r.running {
		return "Running on " + r.conn + "… Ctrl+C cancels"
	}
	var tags []string
	for _, x := range r.res {
		if x.Tag != "" {
			tags = append(tags, x.Tag)
		}
	}
	s := strings.Join(tags, " · ")
	switch {
	case errors.Is(r.err, db.ErrCut):
		s += fmt.Sprintf("first %s rows, the query stopped there (LIMIT and OFFSET page further)", thousands(int64(len(r.grid.Rows))))
		if len(r.res) > 1 || strings.Count(r.sql, ";") > 1 {
			s += "; statements after it did not run"
		}
	case r.err != nil && len(tags) > 0:
		s += " · then the error below"
	case r.err != nil:
		s = "Failed"
	case s == "":
		s = "Done"
	}
	return s + faint.Render(" · "+took(r.took))
}

func took(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

func (r *Results) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if w, ok := msg.(tui.Wheel); ok {
		if r.inText() {
			return r.text.Update(ctx, msg)
		}
		ctx.Stop()
		r.row = max(0, min(r.row+w.Delta, len(r.grid.Rows)-1))
		return nil
	}
	if hv, ok := msg.(tui.Hover); ok {
		ctx.Stop()
		y := 0
		if !hv.Out && !r.inText() && !r.running && hv.Y >= r.gridY && r.top+hv.Y-r.gridY < len(r.grid.Rows) {
			y = hv.Y + 1
		}
		if y != r.hover {
			r.hover = y
			ctx.Changed()
		}
		return nil
	}
	if c, ok := msg.(tui.Click); ok && !r.inText() && !r.running {
		ctx.Stop()
		y := r.top + c.Y - r.gridY
		if c.Y < r.gridY || y >= len(r.grid.Rows) {
			return nil
		}
		r.row = y
		if c.Count == 2 {
			r.record = true
			r.text.SetContent(r.recordText())
		}
		return nil
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return nil
	}
	if k.String() == "m" && len(r.notices) > 0 {
		ctx.Stop()
		r.messages = !r.messages
		if r.messages {
			r.text.SetContent(r.noticesText())
		} else if r.err != nil && !errors.Is(r.err, db.ErrCut) {
			r.text.SetContent(errorText(r.sql, r.err))
		}
		return nil
	}
	if r.messages {
		if k.String() == "esc" {
			ctx.Stop()
			r.messages = false
			if r.err != nil && !errors.Is(r.err, db.ErrCut) {
				r.text.SetContent(errorText(r.sql, r.err))
			}
			return nil
		}
		return r.text.Update(ctx, msg)
	}
	if r.grid == nil || r.err != nil && !errors.Is(r.err, db.ErrCut) {
		return r.text.Update(ctx, msg)
	}
	if r.record {
		switch k.String() {
		case "enter", "esc":
			r.record = false
			ctx.Stop()
			return nil
		}
		return r.text.Update(ctx, msg)
	}
	n := len(r.grid.Rows)
	page := max(1, r.shownRows-1)
	switch k.String() {
	case "up", "k":
		r.row--
	case "down", "j":
		r.row++
	case "pgup":
		r.row -= page
	case "pgdown", "space":
		r.row += page
	case "home", "g":
		r.row = 0
	case "end", "G":
		r.row = n - 1
	case "left", "h":
		if r.col == 0 {
			return nil
		}
		r.col--
	case "right", "l":
		if r.col+r.shownCols >= len(r.grid.Columns) {
			return nil
		}
		r.col++
	case "enter":
		if n == 0 {
			return nil
		}
		r.record = true
		r.text.SetContent(r.recordText())
	default:
		return nil
	}
	ctx.Stop()
	r.row = max(0, min(r.row, n-1))
	return nil
}

// recordText is the cursor's row, a column per line, values whole.
func (r *Results) recordText() string {
	g := r.grid
	w := 0
	for _, c := range g.Columns {
		w = max(w, ansi.StringWidth(c))
	}
	var b strings.Builder
	b.WriteString(faint.Render(fmt.Sprintf("Row %d of %d · Enter or Esc goes back", r.row+1, len(g.Rows))) + "\n\n")
	for i, c := range g.Columns {
		v := g.Rows[r.row][i]
		val := v.Text
		if v.Null {
			val = faint.Render("NULL")
		}
		val = strings.ReplaceAll(val, "\n", "\n"+strings.Repeat(" ", w+2))
		b.WriteString(bold.Render(c) + strings.Repeat(" ", w-ansi.StringWidth(c)+2) + val + "\n")
	}
	return b.String()
}

func (r *Results) Render(ctx *tui.Ctx, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	lines := []string{ansi.Truncate(r.summary(), w, "…")}
	if !r.running && !r.messages {
		for _, l := range r.noticeLines() {
			lines = append(lines, ansi.Truncate(l, w, "…"))
		}
	}
	body := h - len(lines)
	switch {
	case r.running:
	case r.inText():
		if r.grid == nil && r.err == nil && !r.messages {
			break
		}
		lines = append(lines, "")
		lines = append(lines, strings.Split(r.text.Render(ctx, w, max(1, body-1)), "\n")...)
	default:
		r.gridY = len(lines) + 2
		lines = append(lines, r.gridLines(ctx, w, body)...)
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines[:h], "\n")
}

func (r *Results) gridLines(ctx *tui.Ctx, w, h int) []string {
	g := r.grid
	// The columns that fit from r.col, the last one cut if need be.
	var cols []int
	used := 0
	for i := r.col; i < len(g.Columns) && used < w; i++ {
		cols = append(cols, i)
		used += r.width[i] + 2
	}
	r.shownCols = len(cols)
	if used > w && len(cols) > 1 {
		r.shownCols--
	}
	cell := func(i int, text string, numeric bool) string {
		wd := r.width[i]
		text = ansi.Truncate(text, wd, "…")
		pad := strings.Repeat(" ", wd-ansi.StringWidth(text))
		if numeric {
			return pad + text
		}
		return text + pad
	}
	line := func(parts []string) string { return ansi.Truncate(strings.Join(parts, "  "), w, "") }
	var head, rule []string
	for _, i := range cols {
		head = append(head, bold.Render(cell(i, g.Columns[i], g.Numeric[i])))
		rule = append(rule, faint.Render(strings.Repeat("─", r.width[i])))
	}
	left := ""
	if r.col > 0 {
		left = faint.Render(fmt.Sprintf("← %d more columns", r.col))
	}
	if right := len(g.Columns) - r.col - r.shownCols; right > 0 {
		if left != "" {
			left += faint.Render(" · ")
		}
		left += faint.Render(fmt.Sprintf("%d more columns →", right))
	}
	out := []string{line(head), line(rule)}
	rows := h - 2
	if left != "" {
		rows--
	}
	rows = max(1, rows)
	r.shownRows = rows
	if len(g.Rows) == 0 {
		out = append(out, faint.Render("No rows"))
	}
	if r.row < r.top {
		r.top = r.row
	}
	if r.row >= r.top+rows {
		r.top = r.row - rows + 1
	}
	for y := r.top; y < min(len(g.Rows), r.top+rows); y++ {
		var parts []string
		for _, i := range cols {
			c := g.Rows[y][i]
			text := cell(i, cellText(c), g.Numeric[i] && !c.Null)
			if c.Null {
				text = faint.Render(text)
			}
			parts = append(parts, text)
		}
		l := line(parts)
		switch pad := strings.Repeat(" ", max(0, w-ansi.StringWidth(l))); {
		case y == r.row && ctx.Focused():
			l = widget.Selected(l + pad)
		case r.hover > 0 && y == r.top+r.hover-1-r.gridY:
			l = widget.Hovered(ctx, l+pad)
		}
		out = append(out, l)
	}
	for len(out) < h-1 && left != "" {
		out = append(out, "")
	}
	if left != "" {
		out = append(out[:min(len(out), h-1)], left)
	}
	return out
}
