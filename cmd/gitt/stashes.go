package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

type (
	stashesMsg struct {
		path string
		ss   []repo.StashEntry
		err  error
	}
	stashDiffMsg struct {
		path, hash, text string
		err              error
	}
)

// StashList is the stashes view of the middle pane: the selected
// repository's stash, newest first.
type StashList struct {
	widget.List[repo.StashEntry]
	shell *Shell
}

func (l *StashList) Title() string {
	if e, ok := l.shell.list.Selected(); ok && e.Kind == repo.Repo {
		return l.shell.label(e) + " · stashes"
	}
	return "Stashes"
}

func newStashList(s *Shell) *StashList {
	l := &StashList{shell: s}
	l.Row = func(x repo.StashEntry, w int) string {
		return widget.Line(faint.Render(x.Ref)+" "+x.Message, faint.Render(ago(x.Date)), w)
	}
	l.OnMove = func(*tui.Ctx, repo.StashEntry) tea.Cmd {
		s.showDetails()
		return s.loadStashDiff()
	}
	l.OnEnter = func(ctx *tui.Ctx, _ repo.StashEntry) tea.Cmd {
		ctx.Focus("details")
		return nil
	}
	return l
}

func (l *StashList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.FocusMsg:
		l.shell.lastList, l.shell.lastPane = "stashes", "stashes"
		l.shell.showDetails()
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "esc", "h", "left":
			ctx.Stop()
			ctx.Focus("entries")
			return nil
		case "space", "p", "d":
			ctx.Stop()
			return l.shell.stashOp(ctx, m.String())
		}
	}
	return l.List.Update(ctx, msg)
}

func (l *StashList) Commands() []tui.CommandGroup {
	s := l.shell
	op := func(k string) func(*tui.Ctx) tea.Cmd { return func(ctx *tui.Ctx) tea.Cmd { return s.stashOp(ctx, k) } }
	return []tui.CommandGroup{{Name: "Stashes", Commands: []tui.Command{
		{Label: "Apply stash (keep it)", Key: "space", Do: op("space")},
		{Label: "Pop stash (apply and drop)", Key: "p", Do: op("p")},
		{Label: "Drop stash…", Key: "d", Do: op("d")},
		s.cmd("Stash all changes", "z"),
	}}}
}

// showStashes opens the stashes view.
func (s *Shell) showStashes(ctx *tui.Ctx) tea.Cmd {
	s.setMid("stashes")
	ctx.Focus("stashes")
	return s.loadStashes()
}

func (s *Shell) loadStashes() tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		s.stPath, s.stErr = "", nil
		s.stashes.SetItems(nil, nil)
		return nil
	}
	if e.Path != s.stPath {
		s.stPath, s.stErr = "", nil
		s.stashes.SetItems(nil, nil)
	}
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ss, err := repo.Stashes(ctx, e.Path)
		return stashesMsg{e.Path, ss, err}
	})
}

func (s *Shell) loadStashDiff() tea.Cmd {
	x, ok := s.stashes.Selected()
	if !ok {
		s.stDiff, s.stHash = "", ""
		s.showDetails()
		return nil
	}
	path := s.stPath
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// By hash: refs renumber as stashes come and go.
		text, err := repo.StashShow(ctx, path, x.Hash)
		return stashDiffMsg{path, x.Hash, text, err}
	})
}

func (s *Shell) stashMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case stashesMsg:
		if e, ok := s.list.Selected(); !ok || e.Path != m.path {
			return nil, true
		}
		s.stPath, s.stErr = m.path, m.err
		s.stashes.SetItems(m.ss, func(a, b repo.StashEntry) bool { return a.Hash == b.Hash })
		s.showDetails()
		return s.loadStashDiff(), true
	case stashDiffMsg:
		if x, ok := s.stashes.Selected(); !ok || m.path != s.stPath || m.hash != x.Hash {
			return nil, true
		}
		s.stDiff, s.stHash, s.stDiffErr = m.text, m.hash, m.err
		s.showDetails()
		return nil, true
	}
	return nil, false
}

func (s *Shell) stashDetails() string {
	x, ok := s.stashes.Selected()
	switch {
	case s.stErr != nil:
		return "Reading the stash failed:\n" + s.stErr.Error()
	case s.stPath == "":
		return faint.Render("Select a repository.")
	case !ok:
		return faint.Render("Nothing stashed. z stashes every change.")
	}
	var b strings.Builder
	b.WriteString(bold.Render(x.Ref) + faint.Render(" · "+x.Hash+", "+when(x.Date)) + "\n" + x.Message + "\n")
	b.WriteString(faint.Render("space applies (keeps it) · p pops · d drops") + "\n\n")
	switch {
	case s.stHash != x.Hash:
	case s.stDiffErr != nil:
		b.WriteString("Reading the diff failed:\n" + s.stDiffErr.Error())
	default:
		b.WriteString(colourDiff(s.stDiff))
	}
	return strings.TrimRight(b.String(), "\n")
}

// stashOp applies (space), pops (p) or drops (d, after asking) the selected
// stash, by its ref.
func (s *Shell) stashOp(ctx *tui.Ctx, key string) tea.Cmd {
	x, ok := s.stashes.Selected()
	if !ok || s.stPath == "" {
		return s.bar.Say("Nothing stashed")
	}
	path, ref := s.stPath, x.Ref
	switch key {
	case "space":
		return s.stashOpRun(path, "Applying "+ref+"…", "Applied "+ref+"; it stays in the stash (p pops instead)", "apply",
			func(ctx context.Context) (string, error) { return repo.StashApply(ctx, path, ref) })
	case "p":
		return s.stashOpRun(path, "Popping "+ref+"…", "Popped "+ref, "pop",
			func(ctx context.Context) (string, error) { return repo.StashPopRef(ctx, path, ref) })
	}
	s.bar.Confirm(ctx, fmt.Sprintf("Drop %s (%s)? Its changes are gone.", ref, x.Message), func(*tui.Ctx) tea.Cmd {
		return s.op(path, "Dropping "+ref+"…", "Dropped "+ref,
			func(ctx context.Context) (string, error) { return repo.StashDrop(ctx, path, ref) })
	})
	return nil
}
