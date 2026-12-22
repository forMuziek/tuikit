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

// historyOp runs a history key on the selected commit: p cherry-picks it
// onto the current branch, u reverts it, x resets the current branch to it.
func (s *Shell) historyOp(ctx *tui.Ctx, key string) tea.Cmd {
	c, ok := s.history.Selected()
	if !ok || s.hPath == "" {
		return nil
	}
	path, st := s.hPath, s.stat[s.hPath]
	switch {
	case st.Doing != "":
		return s.bar.Say(capital(doingText(st)) + " is stopped here: > goes on with it, < aborts it")
	case st.Branch == "":
		return s.bar.Say("Detached HEAD: switch to a branch first")
	}
	cur, short := st.Branch, c.Hash+" "+quoted(c.Subject)
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	onBranch := repo.IsAncestor(gctx, path, c.Hash, "HEAD")
	merge := ""
	if c.Parents > 1 {
		merge = " (a merge: taken against its first parent)"
	}
	switch key {
	case "p":
		if onBranch {
			return s.bar.Say(c.Hash + " is already on " + cur + ": pick from another branch's history (b, select it, L)")
		}
		s.bar.Confirm(ctx, "Cherry-pick "+short+" onto "+cur+"?"+merge, func(*tui.Ctx) tea.Cmd {
			return s.stoppable(path, "Picking "+c.Hash+"…", func(string) string { return "Picked " + c.Hash + " onto " + cur },
				func(ctx context.Context) (string, error) { return repo.CherryPick(ctx, path, c.Commit) })
		})
	case "u":
		if !onBranch {
			return s.bar.Say("Revert undoes a commit of the current branch, and " + c.Hash + " is not on " + cur)
		}
		s.bar.Confirm(ctx, "Revert "+short+"? A new commit on "+cur+" undoes its change."+merge, func(*tui.Ctx) tea.Cmd {
			return s.stoppable(path, "Reverting "+c.Hash+"…", func(string) string { return "Reverted " + c.Hash + " on " + cur },
				func(ctx context.Context) (string, error) { return repo.Revert(ctx, path, c.Commit) })
		})
	case "x":
		return s.askReset(ctx, path, st, c.Commit, onBranch)
	}
	return nil
}

// askReset asks how to reset the current branch to c, saying what comes off
// it and whether any of that was pushed.
func (s *Shell) askReset(ctx *tui.Ctx, path string, st repo.Status, c repo.Commit, onBranch bool) tea.Cmd {
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cur := st.Branch
	off, err := repo.Count(gctx, path, c.Hash+"..HEAD")
	if err != nil {
		return s.bar.Say("Failed: " + err.Error())
	}
	var what string
	switch {
	case !onBranch:
		what = fmt.Sprintf(", not on %s (jumps there, −%d)", cur, off)
	case off == 0:
		if st.Files == 0 {
			return s.bar.Say(cur + " is at " + c.Hash + " already")
		}
		reset := func(mode repo.ResetMode) func(*tui.Ctx) tea.Cmd {
			return func(*tui.Ctx) tea.Cmd {
				return s.op(path, "Resetting "+cur+"…", fmt.Sprintf("Reset %s to %s (%s)", cur, c.Hash, mode),
					func(ctx context.Context) (string, error) { return repo.Reset(ctx, path, c.Hash, mode) })
			}
		}
		s.bar.Choose(ctx, "Reset "+cur+" to HEAD: m mixed unstages · h hard discards tracked changes",
			map[string]func(*tui.Ctx) tea.Cmd{"m": reset(repo.ResetMixed), "h": reset(repo.ResetHard)})
		return nil
	default:
		what = fmt.Sprintf(", −%d %s", off, plural(off, "commit", "commits"))
	}
	if st.Upstream != "" {
		local, err := repo.Count(gctx, path, c.Hash+"..HEAD", "^"+st.Upstream)
		if pushed := off - local; err == nil && pushed > 0 {
			what += fmt.Sprintf(", %d pushed", pushed)
		}
	}
	hard := "h hard discards"
	if st.Files > 0 {
		hard += " (uncommitted too)"
	}
	reset := func(mode repo.ResetMode) func(*tui.Ctx) tea.Cmd {
		return func(*tui.Ctx) tea.Cmd {
			return s.op(path, "Resetting "+cur+"…", fmt.Sprintf("Reset %s to %s (%s)", cur, c.Hash, mode),
				func(ctx context.Context) (string, error) { return repo.Reset(ctx, path, c.Hash, mode) })
		}
	}
	// Short: the choices must fit the status line.
	s.bar.Choose(ctx, "Reset "+cur+" to "+c.Hash+what+": s soft keeps staged · m mixed keeps as changes · "+hard,
		map[string]func(*tui.Ctx) tea.Cmd{"s": reset(repo.ResetSoft), "m": reset(repo.ResetMixed), "h": reset(repo.ResetHard)})
	return nil
}

// pickReset opens a searchable list of recent commits on the current branch
// (with branch/remote refs like origin/master visible) to reset to.
func (s *Shell) pickReset(ctx *tui.Ctx, path string) tea.Cmd {
	st := s.stat[path]
	switch {
	case st.Doing != "":
		return s.bar.Say(capital(doingText(st)) + " is stopped here: > goes on with it, < aborts it")
	case st.Branch == "":
		return s.bar.Say("Detached HEAD: switch to a branch first")
	}
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	es, err := repo.History(gctx, path, "HEAD", 50)
	if err != nil {
		return s.bar.Say("Reading history failed: " + err.Error())
	}
	if len(es) == 0 {
		return s.bar.Say("No commits yet")
	}
	var items []widget.MenuItem
	add := func(e repo.LogEntry, onBranch bool) {
		label := e.Hash + " " + e.Subject
		if e.Refs != "" {
			label += " (" + e.Refs + ")"
		}
		c := e.Commit
		items = append(items, widget.MenuItem{
			Label: label,
			Key:   ago(e.Date),
			Do:    func(ctx *tui.Ctx) tea.Cmd { return s.askReset(ctx, path, s.stat[path], c, onBranch) },
		})
	}
	// If upstream diverged (not in HEAD's recent commits), put it first so
	// resetting to remote head is still one pick away.
	if st.Upstream != "" {
		hasUp := false
		for _, e := range es {
			for r := range strings.SplitSeq(e.Refs, ", ") {
				if r == st.Upstream {
					hasUp = true
					break
				}
			}
			if hasUp {
				break
			}
		}
		if !hasUp {
			if up, err := repo.History(gctx, path, st.Upstream, 1); err == nil && len(up) > 0 {
				if up[0].Refs == "" {
					up[0].Refs = st.Upstream
				}
				add(up[0], repo.IsAncestor(gctx, path, up[0].Hash, "HEAD"))
			}
		}
	}
	for _, e := range es {
		add(e, true)
	}
	s.menu.SetItems(items)
	s.menuBox.Title = "Reset " + st.Branch + " to"
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
	return nil
}

// resetBranch resets the current branch to the branch selected in the
// branches pane.
func (s *Shell) resetBranch(ctx *tui.Ctx) tea.Cmd {
	x, ok := s.branches.Selected()
	if !ok || s.brPath == "" {
		return nil
	}
	path := s.brPath
	st := s.stat[path]
	switch {
	case st.Doing != "":
		return s.bar.Say(capital(doingText(st)) + " is stopped here: > goes on with it, < aborts it")
	case st.Branch == "":
		return s.bar.Say("Detached HEAD: switch to a branch first")
	}
	ref := x.Ref
	if x.Local && (!x.Remote || x.Ahead > 0 && !x.Current) {
		ref = x.Name
	}
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	es, err := repo.History(gctx, path, ref, 1)
	if err != nil || len(es) == 0 {
		if err != nil {
			return s.bar.Say("Failed: " + err.Error())
		}
		return s.bar.Say("No commits on " + ref)
	}
	onBranch := repo.IsAncestor(gctx, path, es[0].Hash, "HEAD")
	return s.askReset(ctx, path, st, es[0].Commit, onBranch)
}

// forcePush pushes the current branch over its upstream after asking, the
// question saying what it replaces; harder for the mainline or a protected
// branch.
func (s *Shell) forcePush(ctx *tui.Ctx, path, name string, st repo.Status, main string, protected bool) tea.Cmd {
	branch := st.Branch
	switch {
	case branch == "":
		return s.bar.Say("Detached HEAD: switch to a branch to push")
	case st.Upstream == "":
		return s.bar.Say(branch + " has no upstream: P pushes it, no force needed")
	case st.Behind == 0:
		return s.bar.Say(st.Upstream + " has nothing " + branch + " lacks: P pushes, no force needed")
	}
	q := fmt.Sprintf("%s and %s have diverged (↑%d ↓%d), as after a rebase or reset. Force push, replacing the %d %s only on %s?",
		branch, st.Upstream, st.Ahead, st.Behind, st.Behind, plural(st.Behind, "commit", "commits"), st.Upstream)
	switch {
	case branch == main:
		q = branch + " is the mainline of " + name + ", which others build on. " + q
	case protected:
		q = branch + " is protected in this workspace. " + q
	}
	s.bar.Confirm(ctx, q, func(*tui.Ctx) tea.Cmd {
		return s.op(path, "Force pushing "+branch+"…", "Force pushed "+branch+" over "+st.Upstream, func(ctx context.Context) (string, error) {
			out, err := repo.ForcePush(ctx, path)
			if err != nil && (strings.Contains(out, "stale info") || strings.Contains(out, "fetch first")) {
				return out, fmt.Errorf("refused: %s has commits your last fetch did not bring or you have not seen; f fetches, then look", st.Upstream)
			}
			return out, err
		})
	})
	return nil
}

func quoted(subject string) string {
	if r := []rune(subject); len(r) > 50 {
		subject = string(r[:49]) + "…"
	}
	return "“" + subject + "”"
}
