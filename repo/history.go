package repo

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// ForcePush pushes the current branch over its upstream, as a rebase or a
// reset needs. --force-with-lease refuses when the upstream moved since the
// last fetch (someone pushed); --force-if-includes also when that fetch's
// commits were never looked at, as an autofetch leaves them.
func ForcePush(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "push", "--force-with-lease", "--force-if-includes")
}

// CherryPick applies a commit's change on top of the current branch; a merge
// commit's against its first parent.
func CherryPick(ctx context.Context, dir string, c Commit) (string, error) {
	args := []string{"cherry-pick"}
	if c.Parents > 1 {
		args = append(args, "-m", "1")
	}
	return Git(ctx, dir, append(args, c.Hash)...)
}

// Revert makes a commit undoing c's change, with git's message.
func Revert(ctx context.Context, dir string, c Commit) (string, error) {
	args := []string{"revert", "--no-edit"}
	if c.Parents > 1 {
		args = append(args, "-m", "1")
	}
	return Git(ctx, dir, append(args, c.Hash)...)
}

// ResetMode is what a reset does with the work of the commits it takes off.
type ResetMode string

const (
	ResetSoft  ResetMode = "soft"  // kept, staged
	ResetMixed ResetMode = "mixed" // kept, as unstaged changes
	ResetHard  ResetMode = "hard"  // gone, with every uncommitted change
)

// Reset moves the current branch to hash.
func Reset(ctx context.Context, dir, hash string, mode ResetMode) (string, error) {
	return Git(ctx, dir, "reset", "--"+string(mode), hash)
}

// Count is git rev-list --count of revs ("a..b", "^c").
func Count(ctx context.Context, dir string, revs ...string) (int, error) {
	out, err := Git(ctx, dir, append(append([]string{"rev-list", "--count"}, revs...), "--")...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// StashEntry is one entry of the stash list.
type StashEntry struct {
	Ref     string // stash@{0}
	Hash    string
	Message string // "WIP on main: 1a2b3c4 subject" or the message given
	Date    time.Time
}

// Stashes lists the stash, newest first.
func Stashes(ctx context.Context, dir string) ([]StashEntry, error) {
	out, err := Git(ctx, dir, "stash", "list", "--format=%gd%x00%h%x00%gs%x00%ct")
	if err != nil {
		return nil, err
	}
	var ss []StashEntry
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\x00")
		if len(f) != 4 {
			continue
		}
		unix, _ := strconv.ParseInt(f[3], 10, 64)
		ss = append(ss, StashEntry{Ref: f[0], Hash: f[1], Message: f[2], Date: time.Unix(unix, 0)})
	}
	return ss, nil
}

// StashShow gives a stash's change as a diff, its untracked files included.
func StashShow(ctx context.Context, dir, ref string) (string, error) {
	out, err := Git(ctx, dir, "stash", "show", "--no-color", "--no-ext-diff", "--include-untracked", "--stat", "--patch", ref)
	if len(out) > diffLimit {
		out = out[:diffLimit] + "\n… cut at 512 KB"
	}
	return out, err
}

// StashApply puts a stash's change back, keeping the stash.
func StashApply(ctx context.Context, dir, ref string) (string, error) {
	return Git(ctx, dir, "stash", "apply", ref)
}

// StashPopRef puts a stash's change back and drops it; on a conflict git
// keeps it.
func StashPopRef(ctx context.Context, dir, ref string) (string, error) {
	return Git(ctx, dir, "stash", "pop", ref)
}

func StashDrop(ctx context.Context, dir, ref string) (string, error) {
	return Git(ctx, dir, "stash", "drop", ref)
}

// IsAncestor says whether commit a is in the history of b.
func IsAncestor(ctx context.Context, dir, a, b string) bool {
	_, err := Git(ctx, dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}
