package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

type worktreesMsg struct {
	path string
	wts  []repo.Worktree
}

func (s *Shell) loadWorktrees(path string) tea.Cmd {
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		wts, err := repo.Worktrees(ctx, path)
		if err != nil {
			return worktreesMsg{path: path}
		}
		var linked []repo.Worktree
		for _, wt := range wts {
			if !wt.Main && !wt.Bare {
				linked = append(linked, wt)
			}
		}
		return worktreesMsg{path: path, wts: linked}
	})
}

func (s *Shell) refreshWorktrees() tea.Cmd {
	var cmds []tea.Cmd
	for _, e := range s.baseEntries {
		if e.Kind == repo.Repo && !e.Excluded {
			cmds = append(cmds, s.loadWorktrees(e.Path))
		}
	}
	return tea.Batch(cmds...)
}

func (s *Shell) handleWorktrees(m worktreesMsg) tea.Cmd {
	if slices.Equal(s.worktrees[m.path], m.wts) {
		return nil
	}
	if len(m.wts) == 0 {
		delete(s.worktrees, m.path)
	} else {
		s.worktrees[m.path] = m.wts
	}
	s.rebuildEntries()
	var cmds []tea.Cmd
	for _, wt := range m.wts {
		if !wt.Prunable {
			cmds = append(cmds, s.status(wt.Path))
		}
	}
	return tea.Batch(cmds...)
}

func worktreeEntry(parent string, wt repo.Worktree) repo.Entry {
	kind := repo.Repo
	if wt.Prunable {
		kind = repo.Missing
	}
	return repo.Entry{
		Path:     wt.Path,
		Kind:     kind,
		Worktree: true,
		Parent:   parent,
		Prunable: wt.Prunable,
	}
}

func (s *Shell) rebuildEntries() {
	basePaths := map[string]bool{}
	for _, e := range s.baseEntries {
		basePaths[filepath.Clean(e.Path)] = true
	}
	var out []repo.Entry
	if s.wtFilter != "" {
		for _, e := range s.baseEntries {
			if e.Kind != repo.Repo || e.Excluded {
				continue
			}
			for _, wt := range s.worktrees[e.Path] {
				if wt.Matches(s.wtFilter) {
					out = append(out, worktreeEntry(e.Path, wt))
				}
			}
		}
		if len(out) == 0 {
			s.wtFilter = ""
		}
	}
	if s.wtFilter == "" {
		for _, e := range s.baseEntries {
			out = append(out, e)
			if s.wtHidden || e.Kind != repo.Repo || e.Excluded {
				continue
			}
			for _, wt := range s.worktrees[e.Path] {
				if !basePaths[wt.Path] {
					out = append(out, worktreeEntry(e.Path, wt))
				}
			}
		}
	}
	s.list.SetItems(out, func(a, b repo.Entry) bool { return a.Path == b.Path })
	s.showDetails()
}

func (s *Shell) worktreeName(e repo.Entry) string {
	for _, wt := range s.worktrees[e.Parent] {
		if wt.Path == e.Path {
			return wt.Name()
		}
	}
	return filepath.Base(e.Path)
}

func (s *Shell) worktreeRowName(e repo.Entry) string {
	name := filepath.Base(e.Path)
	if s.wtFilter != "" {
		return s.label(repo.Entry{Path: e.Parent}) + " ↳ " + name
	}
	return "  ↳ " + name
}

func (s *Shell) worktreeParent(path string) string {
	for parent, wts := range s.worktrees {
		for _, wt := range wts {
			if wt.Path == path {
				return parent
			}
		}
	}
	return path
}

func (s *Shell) pickWorktreeFilter(ctx *tui.Ctx) tea.Cmd {
	counts := map[string]int{}
	for _, e := range s.baseEntries {
		if e.Kind != repo.Repo || e.Excluded {
			continue
		}
		seen := map[string]bool{}
		for _, wt := range s.worktrees[e.Path] {
			n := wt.Name()
			if !seen[n] {
				seen[n] = true
				counts[n]++
			}
		}
	}
	if len(counts) == 0 && s.wtFilter == "" && !s.wtHidden {
		return s.bar.Say("No linked worktrees in this workspace")
	}
	var names []string
	for n := range counts {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := counts[b] - counts[a]; d != 0 {
			return d
		}
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	reloadSelected := func() tea.Cmd {
		e, ok := s.list.Selected()
		if !ok || e.Kind != repo.Repo {
			return nil
		}
		cmds := []tea.Cmd{s.loadChanges(), s.loadRepoLog(e.Path)}
		if s.mid == "branches" {
			cmds = append(cmds, s.loadBranches(false))
		}
		return tea.Batch(cmds...)
	}
	var items []widget.MenuItem
	if s.wtFilter != "" {
		items = append(items, widget.MenuItem{
			Label: "Show all (clear worktree filter)",
			Do: func(*tui.Ctx) tea.Cmd {
				s.wtFilter = ""
				s.rebuildEntries()
				return tea.Batch(s.bar.Say("Worktree filter cleared"), reloadSelected())
			},
		})
	}
	for _, n := range names {
		name := n
		c := counts[name]
		items = append(items, widget.MenuItem{
			Label: name,
			Key:   fmt.Sprintf("%d %s", c, plural(c, "repo", "repos")),
			Do: func(*tui.Ctx) tea.Cmd {
				s.wtFilter = name
				s.rebuildEntries()
				return tea.Batch(s.bar.Say("Worktree filter: "+name), reloadSelected())
			},
		})
	}
	toggle := "Hide worktrees in list"
	if s.wtHidden {
		toggle = "Show worktrees in list"
	}
	items = append(items, widget.MenuItem{
		Label: toggle,
		Do: func(*tui.Ctx) tea.Cmd {
			s.wtHidden = !s.wtHidden
			if s.wtHidden {
				s.wtFilter = ""
			}
			s.rebuildEntries()
			note := "Showing linked worktrees"
			if s.wtHidden {
				note = "Hiding linked worktrees"
			}
			return s.bar.Say(note)
		},
	})
	s.menu.SetItems(items)
	s.menuBox.Title = "Worktrees"
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
	return nil
}

func wtSlug(branch string) string {
	r := strings.NewReplacer("/", "-", "\\", "-", " ", "-", ":", "-")
	return r.Replace(strings.TrimSpace(branch))
}

func (s *Shell) addWorktree(ctx *tui.Ctx, parent string) tea.Cmd {
	s.bar.Ask(ctx, "Worktree branch (new or existing): ", "branch", "", 0, func(ctx *tui.Ctx, branch string) tea.Cmd {
		branch = strings.TrimSpace(branch)
		if branch == "" {
			return nil
		}
		defPath := filepath.Join(filepath.Dir(parent), filepath.Base(parent)+"-"+wtSlug(branch))
		s.bar.Ask(ctx, "Worktree path: ", "path", defPath, 0, func(_ *tui.Ctx, wtPath string) tea.Cmd {
			wtPath = strings.TrimSpace(wtPath)
			if wtPath == "" {
				return nil
			}
			return s.op(parent, "Adding worktree "+branch+"…", "Added worktree "+branch,
				func(ctx context.Context) (string, error) { return repo.AddWorktree(ctx, parent, wtPath, branch, "") })
		})
		return nil
	})
	return nil
}

func (s *Shell) removeWorktree(ctx *tui.Ctx, e repo.Entry) tea.Cmd {
	name := s.worktreeName(e)
	if e.Prunable {
		s.bar.Confirm(ctx, "Prune missing worktree "+name+"?", func(*tui.Ctx) tea.Cmd {
			return s.op(e.Parent, "Pruning worktrees…", "Pruned missing worktree "+name,
				func(ctx context.Context) (string, error) { return repo.PruneWorktrees(ctx, e.Parent) })
		})
		return nil
	}
	st := s.stat[e.Path]
	if st.Files > 0 {
		s.bar.Confirm(ctx, fmt.Sprintf("Remove worktree %s with %d uncommitted %s? Uncommitted changes will be lost.",
			name, st.Files, plural(st.Files, "file", "files")), func(*tui.Ctx) tea.Cmd {
			return s.op(e.Parent, "Removing worktree "+name+"…", "Removed worktree "+name,
				func(ctx context.Context) (string, error) { return repo.RemoveWorktree(ctx, e.Parent, e.Path, true) })
		})
		return nil
	}
	s.bar.Confirm(ctx, "Remove worktree "+name+"? The branch stays.", func(*tui.Ctx) tea.Cmd {
		return s.op(e.Parent, "Removing worktree "+name+"…", "Removed worktree "+name,
			func(ctx context.Context) (string, error) { return repo.RemoveWorktree(ctx, e.Parent, e.Path, false) })
	})
	return nil
}

func (s *Shell) pruneWorktrees(parent string) tea.Cmd {
	return s.op(parent, "Pruning worktrees…", "Pruned stale worktrees",
		func(ctx context.Context) (string, error) { return repo.PruneWorktrees(ctx, parent) })
}
