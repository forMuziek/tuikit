package repo

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// Pull fast-forwards only: a diverged branch is the user's call to merge or
// rebase, not something to do behind their back.
func Pull(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "pull", "--ff-only")
}

// Push pushes the current branch; with remote set it also makes that remote
// the upstream (push -u), for a branch that has none yet.
func Push(ctx context.Context, dir, remote, branch string) (string, error) {
	if remote != "" {
		return Git(ctx, dir, "push", "-u", remote, branch)
	}
	return Git(ctx, dir, "push")
}

func AddRemote(ctx context.Context, dir, name, url string) (string, error) {
	return Git(ctx, dir, "remote", "add", name, url)
}

// Switch checks out a branch; a name only on a remote becomes a local branch
// tracking it.
func Switch(ctx context.Context, dir, name string) (string, error) {
	return Git(ctx, dir, "switch", name)
}

// CreateBranch makes a branch at from and switches to it. --no-track: made
// from origin/main it would otherwise track origin/main, and its first push
// would be refused for not matching that upstream's name.
func CreateBranch(ctx context.Context, dir, name, from string) (string, error) {
	return Git(ctx, dir, "switch", "--no-track", "-c", name, from)
}

// Unmerged counts the commits on a local branch whose change main does not
// have, so commits cherry-picked onto main count as merged.
func Unmerged(ctx context.Context, dir, branch, main string) (int, error) {
	out, err := Git(ctx, dir, "rev-list", "--count", "--cherry-pick", "--right-only", main+"..."+"refs/heads/"+branch, "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// DeleteBranch deletes a local branch. -D, since whether it is merged is
// decided against mainline by the caller, not against HEAD as -d would.
func DeleteBranch(ctx context.Context, dir, name string) (string, error) {
	return Git(ctx, dir, "branch", "-D", name)
}

// Stash puts away every change, untracked files included.
func Stash(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "stash", "push", "--include-untracked")
}

func StashPop(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "stash", "pop")
}

// MergedBranches lists the local branches whose every change is on mainline
// (cherry-picks count), so deleting them loses nothing. Left out: the current
// branch, mainline, environment branches (envs, DefaultEnvs when empty) and
// the names in keep.
func MergedBranches(ctx context.Context, dir string, envs, keep []string) ([]string, error) {
	b, err := ReadBranchesFast(ctx, dir, envs)
	if err != nil || b.Main == "" {
		return nil, err
	}
	main := strings.TrimPrefix(b.Main, b.Remote+"/")
	var out []string
	for _, x := range b.List {
		if !x.Local || x.Current || x.Env || x.Name == main || x.Ref == b.Main || slices.Contains(keep, x.Name) {
			continue
		}
		n, err := Unmerged(ctx, dir, x.Name, b.Main)
		if err != nil {
			return out, err
		}
		if n == 0 {
			out = append(out, x.Name)
		}
	}
	return out, nil
}
