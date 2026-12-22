package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui/widget"
)

// Diff forms, cycled with v: the whole file with changes in place (default),
// only the changes with a little context around them, and git's +/- lines.
const (
	diffWhole = iota
	diffHunks
	diffUnified
	diffModes
)

var diffModeNames = []string{"whole file, changes in place", "changes only, with context (e shows more)", "git's +/- lines"}

// Palette slots only. The code is syntax highlighted (widget.Highlight); the
// diff sits around it: a gutter mark green for an added line, red for a
// removed one (drawn faint), yellow for a changed one, and inside a changed
// line the added or removed words on a green or red background.
var (
	addedText   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	changedMark = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Render("▎")
	addedMark   = addedText.Render("▎")
	removedMark = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("▎")
)

// hunkContext is how many unchanged lines the hunks form keeps around a
// change; gapStep how many more e reveals.
const (
	hunkContext = 3
	gapStep     = 10
)

// gutter matches the line-number gutter of the diff and file views: four
// places for the number, the change mark, a space.
var gutter = regexp.MustCompile(`^[ \d]{4}[ ▎] `)

// diffFill shades a diff line's rows to the full width: green behind an
// added or changed line, red behind a removed one, told by its gutter mark.
func diffFill(line string) string {
	switch {
	case strings.Contains(line, addedMark), strings.Contains(line, changedMark):
		return widget.LineFill(widget.MarkAdded)
	case strings.Contains(line, removedMark):
		return widget.LineFill(widget.MarkRemoved)
	}
	return ""
}

// gutterHang indents wrapped rows of a gutter line under its text.
func gutterHang(line string) int {
	if gutter.MatchString(ansi.Strip(line)) {
		return 6
	}
	return 0
}

var hunkStart = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)`)

// dline is one drawn line of a diff; change marks the lines of a change, and
// start the first of each run of them.
type dline struct {
	text          string
	change, start bool
}

// op is a line of a unified diff: ' ' kept, '-' removed, '+' added.
type op struct {
	kind byte
	text string
	no   int // its number in the new file; 0 for removed lines
}

// diffOps reads the body of a unified diff, or of a new file shown whole.
func diffOps(d string) []op {
	var ops []op
	no, body := 1, false
	for l := range strings.SplitSeq(d, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			if m := hunkStart.FindStringSubmatch(l); m != nil {
				no, _ = strconv.Atoi(m[1])
			}
			body = true
		case strings.HasPrefix(l, "new file, "):
			body = true
		case !body || strings.HasPrefix(l, `\`):
		case strings.HasPrefix(l, "-"):
			ops = append(ops, op{'-', l[1:], 0})
		case strings.HasPrefix(l, "+"):
			ops = append(ops, op{'+', l[1:], no})
			no++
		default:
			ops = append(ops, op{' ', strings.TrimPrefix(l, " "), no})
			no++
		}
	}
	return ops
}

// lastLines keeps the last drawing, which the details redraw often (status
// refreshes, e, jumps): highlighting a whole file each time would show.
var lastLines struct {
	name, d string
	lines   []dline
}

// diffLines draws a unified diff carrying the whole file as the file itself,
// syntax highlighted: numbered lines, unchanged ones plain. A changed line is
// shown exactly as it is now, what was added (words or spaces) on green; when
// anything was removed, the old line stands above it (faint, no number) with
// that on red. Lines sharing too little to pair stay a removed and an added
// line. The old and new files are rebuilt from the diff and each highlighted
// whole, so comments and strings across lines are right.
func diffLines(d, name string) []dline {
	if lastLines.name == name && lastLines.d == d {
		return lastLines.lines
	}
	ops := diffOps(d)
	var oldText, newText []string
	for _, o := range ops {
		if o.kind != '+' {
			oldText = append(oldText, o.text)
		}
		if o.kind != '-' {
			newText = append(newText, o.text)
		}
	}
	oldHL := widget.Highlight(name, strings.Join(oldText, "\n"))
	newHL := widget.Highlight(name, strings.Join(newText, "\n"))
	var out []dline
	inRun := false
	// line draws a numbered line; shade is its background, the space after
	// the gutter mark included so the shading starts there.
	line := func(n int, mark string, shade widget.Mark, text string, change bool) {
		num := "    "
		if n > 0 {
			num = fmt.Sprintf("%4d", n)
		}
		out = append(out, dline{faint.Render(num) + mark + widget.LineStyle(shade).Render(" ") + text, change, change && !inRun})
		inRun = change
	}
	oi, ni := 0, 0
	var removed, added []op
	var removedAt, addedAt []int
	flush := func() {
		pairs := min(len(removed), len(added))
		for i := range pairs {
			was, is := oldHL[removedAt[i]], newHL[addedAt[i]]
			if oldMarks, newMarks, cut, ok := wordDiff(string(was.Text), string(is.Text)); ok {
				if cut {
					line(0, removedMark, widget.MarkRemoved, was.Render(oldMarks, widget.MarkRemoved, true), true)
				}
				line(added[i].no, changedMark, widget.MarkAdded, is.Render(newMarks, widget.MarkAdded, false), true)
			} else {
				line(0, removedMark, widget.MarkRemoved, was.Render(nil, widget.MarkRemoved, true), true)
				line(added[i].no, addedMark, widget.MarkAdded, is.Render(nil, widget.MarkAdded, false), true)
			}
		}
		for i := range removed[pairs:] {
			line(0, removedMark, widget.MarkRemoved, oldHL[removedAt[pairs+i]].Render(nil, widget.MarkRemoved, true), true)
		}
		for i, a := range added[pairs:] {
			line(a.no, addedMark, widget.MarkAdded, newHL[addedAt[pairs+i]].Render(nil, widget.MarkAdded, false), true)
		}
		removed, added, removedAt, addedAt = nil, nil, nil, nil
	}
	at := func(hl []widget.CodeLine, i int) int { return min(i, len(hl)-1) }
	for _, o := range ops {
		switch o.kind {
		case '-':
			removed, removedAt = append(removed, o), append(removedAt, at(oldHL, oi))
			oi++
		case '+':
			added, addedAt = append(added, o), append(addedAt, at(newHL, ni))
			ni++
		default:
			flush()
			line(o.no, " ", widget.MarkNone, newHL[at(newHL, ni)].Render(nil, widget.MarkNone, false), false)
			oi++
			ni++
		}
	}
	flush()
	lastLines.name, lastLines.d, lastLines.lines = name, d, out
	return out
}

// renderDiff draws d in a form and gives the lines where changes start, for
// the scrollbar and for jumping. In the hunks form, expanded holds how many
// lines of each gap (by order) are shown past the context, and gaps gives
// the line of each gap's marker.
func renderDiff(d, name string, mode int, expanded map[int]int) (text string, marks, gaps []int) {
	if mode == diffUnified {
		text := colourDiff(d)
		return text, hunkMarks(text), nil
	}
	ls := diffLines(d, name)
	if len(ls) == 0 {
		return faint.Render(strings.TrimSpace(d)), nil, nil
	}
	var out []string
	add := func(l dline) {
		if l.start {
			marks = append(marks, len(out))
		}
		out = append(out, l.text)
	}
	if mode == diffWhole {
		for _, l := range ls {
			add(l)
		}
		return strings.Join(out, "\n"), marks, nil
	}
	keep := make([]bool, len(ls))
	for i, l := range ls {
		if l.change {
			for j := max(0, i-hunkContext); j <= min(len(ls)-1, i+hunkContext); j++ {
				keep[j] = true
			}
		}
	}
	gap := 0
	for i := 0; i < len(ls); {
		if keep[i] {
			add(ls[i])
			i++
			continue
		}
		end := i
		for end < len(ls) && !keep[end] {
			end++
		}
		shown := min(end-i, expanded[gap])
		for _, l := range ls[i : i+shown] {
			add(l)
		}
		if left := end - i - shown; left > 0 {
			gaps = append(gaps, len(out))
			out = append(out, faint.Render(fmt.Sprintf("     ··· %d unchanged %s · e shows %d more ···",
				left, plural(left, "line", "lines"), min(left, gapStep))))
		}
		gap++
		i = end
	}
	return strings.Join(out, "\n"), marks, gaps
}

// hunkMarks finds the hunk headers of a coloured unified diff.
func hunkMarks(text string) []int {
	var marks []int
	for i, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(ansi.Strip(l), "@@ ") {
			marks = append(marks, i)
		}
	}
	return marks
}

// token splits a line into words, single spaces and single other characters:
// spaces one by one, so a gap widened from 5 to 8 shows 3 added, not 8.
var token = regexp.MustCompile(`\w+|\s|[^\w\s]`)

func blank(t string) bool { return strings.TrimSpace(t) == "" }

// wordDiff compares a changed line by words and spaces: a Mark per
// character of each, removed ones in the old line, added ones in the new.
// cut says whether anything was removed, so the old line is worth showing;
// ok is false when too few words are shared to pair the lines.
func wordDiff(was, is string) (old, now []widget.Mark, cut, ok bool) {
	a, b := token.FindAllString(was, -1), token.FindAllString(is, -1)
	if len(a)*len(b) > 40000 {
		return nil, nil, false, false
	}
	// lcs[i][j] is the common length of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	mark := func(m []widget.Mark, t string, k widget.Mark) []widget.Mark {
		for range []rune(t) {
			m = append(m, k)
		}
		return m
	}
	shared, words := 0, 0
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			old, now = mark(old, a[i], widget.MarkNone), mark(now, b[j], widget.MarkNone)
			if !blank(a[i]) {
				shared++
			}
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			old = mark(old, a[i], widget.MarkRemoved)
			cut = true
			i++
		default:
			now = mark(now, b[j], widget.MarkAdded)
			j++
		}
	}
	for _, t := range a {
		if !blank(t) {
			words++
		}
	}
	for _, t := range b {
		if !blank(t) {
			words++
		}
	}
	if words > 0 && 4*shared < words {
		return nil, nil, false, false
	}
	return old, now, cut, true
}
