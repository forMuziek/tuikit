package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

// The two sides of a conflict get their own gutter colour, palette slots the
// diff marks do not use, so they are not read as added or removed.
var (
	firstSide  = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	secondSide = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
)

type resolvedMsg struct {
	path, file string
	block      int // -1 for the whole file
	total      int
	left       int
	keep       repo.Keep
	err        error
}

// sideNames says what the two sides are in what git stopped in: for a
// rebase HEAD is the branch rebased onto, not the user's own.
func sideNames(st repo.Status) [2]string {
	switch st.Doing {
	case repo.DoingMerge:
		return [2]string{"yours, " + branchName(st), "merged in"}
	case repo.DoingRebase:
		return [2]string{"the branch rebased onto", st.Rebasing + "'s commit being replayed"}
	case repo.DoingCherryPick:
		return [2]string{"yours, " + branchName(st), "the commit picked"}
	case repo.DoingRevert:
		return [2]string{"yours, " + branchName(st), "the revert"}
	}
	return [2]string{}
}

// renderConflicts draws a conflicted file as it is in the work tree, each
// block's marker lines turned into headings: which side follows, and what it
// is. The file's own line numbers stay, so they match an editor's. marks are
// the blocks' first lines.
func renderConflicts(text, name string, names [2]string) (string, []int) {
	text = strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\r", "")
	lines := strings.Split(text, "\n")
	cs := repo.ParseConflicts(lines)
	code := widget.Highlight(name, text)
	role := make([]byte, len(lines))
	for _, c := range cs {
		role[c.Start], role[c.Mid], role[c.End] = '<', '=', '>'
		side := byte('1')
		for i := c.Start + 1; i < c.End; i++ {
			switch {
			case i == c.BaseAt:
				role[i], side = '|', 'b'
			case i == c.Mid:
				side = '2'
			default:
				role[i] = side
			}
		}
	}
	what := func(n int) string {
		if names[n] == "" {
			return ""
		}
		return faint.Render(" · " + names[n])
	}
	var out []string
	var marks []int
	labels := map[int][2]string{}
	for _, c := range cs {
		labels[c.Start] = [2]string{c.OursLabel, c.TheirsLabel}
		labels[c.Mid] = labels[c.Start]
	}
	for i := range lines {
		num := faint.Render(fmt.Sprintf("%4d", i+1))
		var cl widget.CodeLine
		if i < len(code) {
			cl = code[i]
		}
		switch role[i] {
		case '<':
			marks = append(marks, len(out))
			out = append(out, "    "+firstSide.Render("▎")+" "+bold.Render(firstSide.Render("1")+" "+labels[i][0])+what(0))
		case '|':
			out = append(out, "    "+faint.Render("▎ base, as it was before both"))
		case '=':
			out = append(out, "    "+secondSide.Render("▎")+" "+bold.Render(secondSide.Render("2")+" "+labels[i][1])+what(1))
		case '>':
			out = append(out, "    "+faint.Render("▎ end of conflict"))
		case '1':
			out = append(out, num+firstSide.Render("▎")+" "+cl.Render(nil, widget.MarkNone, false))
		case '2':
			out = append(out, num+secondSide.Render("▎")+" "+cl.Render(nil, widget.MarkNone, false))
		case 'b':
			out = append(out, num+faint.Render("▎")+" "+cl.Render(nil, widget.MarkNone, true))
		default:
			out = append(out, num+"  "+cl.Render(nil, widget.MarkNone, false))
		}
	}
	return strings.Join(out, "\n"), marks
}

// conflictDetails is the details of a conflicted file: how to resolve it,
// then the file with its blocks.
func (s *Shell) conflictDetails(b *strings.Builder, c repo.Change) {
	names := sideNames(s.stat[s.chPath])
	if s.diff == binaryFile || !strings.Contains(s.diff, "<<<<<<<") {
		first, second := "the first side's (HEAD)", "the second side's"
		if names[0] != "" {
			first, second = "the first side's ("+names[0]+")", "the second side's ("+names[1]+")"
		}
		fmt.Fprintf(b, "No conflict markers in the file to pick from.\n1 takes %s version of the whole file, 2 %s;\nspace marks it resolved as it is now.", first, second)
		return
	}
	b.WriteString(faint.Render("1 first side · 2 second · 3 both · ] [ next, previous") + "\n\n")
	off := strings.Count(b.String(), "\n")
	text, marks := renderConflicts(s.diff, c.Path, names)
	for _, m := range marks {
		s.marks = append(s.marks, m+off)
	}
	b.WriteString(text)
}

// binaryFile stands for a conflicted file's text when it is not text.
const binaryFile = "\x00binary"

// currentConflict is the block 1 2 3 act on: the one ] or [ went to, while
// the view has not moved since; else the first starting in view, else the
// last above it.
func (s *Shell) currentConflict() int {
	if i, ok := s.details.Current(); ok {
		return i
	}
	top := s.details.Top()
	for i, m := range s.marks {
		if m >= top {
			return i
		}
	}
	return len(s.marks) - 1
}

// resolve runs 1, 2 and 3 on the selected conflicted file: a side for the
// current block, or, in a file without markers, for the whole file.
func (s *Shell) resolve(ctx *tui.Ctx, key string) tea.Cmd {
	r, ok := s.changes.Selected()
	if s.lastList != "changes" || !ok || r.header != "" || r.c.Kind != repo.Conflicted {
		return s.bar.Say("1, 2 and 3 resolve a conflict: select a conflicted file in changes (c)")
	}
	path, c := s.chPath, r.c
	if s.loadedDiff != s.diffKey(c) {
		return nil
	}
	keep := map[string]repo.Keep{"1": repo.KeepOurs, "2": repo.KeepTheirs, "3": repo.KeepBoth}[key]
	if len(s.marks) == 0 {
		if keep == repo.KeepBoth {
			return s.bar.Say("Both sides can only be kept block by block; this file has no conflict markers")
		}
		return s.takeSide(ctx, keep == repo.KeepOurs)
	}
	i, total := s.currentConflict(), len(s.marks)
	return s.job(func() tea.Msg {
		gctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		left, err := repo.ResolveBlock(gctx, path, c.Path, i, keep)
		return resolvedMsg{path, c.Path, i, total, left, keep, err}
	})
}

// takeSide resolves the whole selected conflicted file with one side's
// version, after asking: edits made to it so far are lost.
func (s *Shell) takeSide(ctx *tui.Ctx, ours bool) tea.Cmd {
	r, ok := s.changes.Selected()
	if !ok || r.header != "" || r.c.Kind != repo.Conflicted {
		return s.bar.Say("Select a conflicted file in changes (c)")
	}
	path, c := s.chPath, r.c
	names := sideNames(s.stat[path])
	side, keep := "first", repo.KeepOurs
	if !ours {
		side, keep = "second", repo.KeepTheirs
	}
	if n := names[map[bool]int{true: 0, false: 1}[ours]]; n != "" {
		side += " (" + n + ")"
	}
	s.bar.Confirm(ctx, "Take the "+side+" side's version of the whole of "+c.Path+"? Edits to it are lost.", func(*tui.Ctx) tea.Cmd {
		return s.job(func() tea.Msg {
			gctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return resolvedMsg{path, c.Path, -1, 0, 0, keep, repo.TakeSide(gctx, path, c.Path, ours)}
		})
	})
	return nil
}

func (s *Shell) resolved(m resolvedMsg) tea.Cmd {
	if m.err != nil {
		first, _, _ := strings.Cut(m.err.Error(), "\n")
		return tea.Batch(s.bar.Say("Failed: "+first), s.status(m.path), s.loadDiff())
	}
	kept := map[repo.Keep]string{repo.KeepOurs: "the first side", repo.KeepTheirs: "the second side", repo.KeepBoth: "both sides"}[m.keep]
	var note string
	switch {
	case m.block < 0:
		note = m.file + ": took " + kept + "'s version; staged as resolved"
	case m.left == 0:
		note = fmt.Sprintf("Kept %s; no conflict left in %s, staged as resolved", kept, m.file)
		if st := s.stat[m.path]; st.Doing != "" && st.Conflicts <= 1 {
			note += " · > continues, C edits & continues"
		}
	default:
		note = fmt.Sprintf("Conflict %d of %d: kept %s; %d left, ] goes to the next", m.block+1, m.total, kept, m.left)
	}
	s.keepRow, s.keepScroll = s.changes.Index(), true
	return tea.Batch(s.bar.Say(note), s.status(m.path), s.loadDiff())
}

func (s *Shell) conflictCommands() tui.CommandGroup {
	return tui.CommandGroup{Name: "Conflict", Commands: []tui.Command{
		s.cmd("Keep the first side (HEAD) of this conflict", "1"),
		s.cmd("Keep the second side of this conflict", "2"),
		s.cmd("Keep both, first then second", "3"),
		{Label: "Take the first side for the whole file…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.takeSide(ctx, true) }},
		{Label: "Take the second side for the whole file…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.takeSide(ctx, false) }},
		{Label: "Mark resolved as it is now…", Key: "space", Do: func(ctx *tui.Ctx) tea.Cmd { return s.stageKey(ctx, "space") }},
		s.cmd("Next conflict", "]"),
		s.cmd("Previous conflict", "["),
	}}
}
