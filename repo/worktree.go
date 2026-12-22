package repo

import (
	"context"
	"path/filepath"
	"strings"
)

// Worktree is one working tree returned by git worktree list --porcelain.
type Worktree struct {
	Path     string
	Head     string
	Branch   string // short branch name; empty when detached
	Detached bool
	Bare     bool
	Locked   bool
	Prunable bool
	Main     bool // true for the primary working tree
}

// Name is the worktree's branch name, or its folder name when detached.
func (w Worktree) Name() string {
	if w.Branch != "" {
		return w.Branch
	}
	return filepath.Base(w.Path)
}

// Matches says whether w matches a workspace worktree filter (by branch name
// or folder basename).
func (w Worktree) Matches(name string) bool {
	return w.Branch == name || filepath.Base(w.Path) == name
}

// Worktrees lists all working trees attached to the repository at dir, the
// main one first.
func Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := Git(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(out), nil
}

func parseWorktrees(out string) []Worktree {
	var wts []Worktree
	var cur *Worktree
	flush := func() {
		if cur != nil && cur.Path != "" {
			cur.Main = len(wts) == 0
			wts = append(wts, *cur)
		}
		cur = nil
	}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			flush()
			continue
		}
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			flush()
			cur = &Worktree{Path: filepath.Clean(filepath.FromSlash(p))}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "detached":
			cur.Detached = true
		case line == "bare":
			cur.Bare = true
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.Locked = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		}
	}
	flush()
	return wts
}

// AddWorktree creates a linked worktree at wtPath. If branch already exists
// locally it is checked out there; otherwise a new branch is created at from
// (HEAD when empty).
func AddWorktree(ctx context.Context, dir, wtPath, branch, from string) (string, error) {
	if _, err := Git(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return Git(ctx, dir, "worktree", "add", wtPath, branch)
	}
	args := []string{"worktree", "add", "-b", branch, wtPath}
	if from != "" {
		args = append(args, from)
	}
	return Git(ctx, dir, args...)
}

// RemoveWorktree deletes a linked worktree; force removes one with uncommitted
// changes.
func RemoveWorktree(ctx context.Context, dir, wtPath string, force bool) (string, error) {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, wtPath)
	return Git(ctx, dir, args...)
}

// PruneWorktrees clears stale worktree metadata whose directories are gone.
func PruneWorktrees(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "worktree", "prune")
}
