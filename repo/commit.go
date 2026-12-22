package repo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// HasHead reports whether the branch has a commit; before the first one
// there is nothing to unstage back to, and no history.
func HasHead(ctx context.Context, dir string) bool {
	_, err := Git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil
}

// Stage adds the change to the index; for a conflict that marks it resolved.
func Stage(ctx context.Context, dir string, c Change) error {
	_, err := Git(ctx, dir, "add", "-A", "--", c.Path)
	return err
}

// Unstage takes a staged change out of the index, keeping the work tree.
func Unstage(ctx context.Context, dir string, c Change) error {
	paths := []string{c.Path}
	if c.Orig != "" {
		paths = append(paths, c.Orig)
	}
	var err error
	if HasHead(ctx, dir) {
		_, err = Git(ctx, dir, append([]string{"restore", "--staged", "--"}, paths...)...)
	} else {
		_, err = Git(ctx, dir, append([]string{"rm", "--cached", "-q", "--"}, paths...)...)
	}
	return err
}

func StageAll(ctx context.Context, dir string) error {
	_, err := Git(ctx, dir, "add", "-A")
	return err
}

func UnstageAll(ctx context.Context, dir string) error {
	var err error
	if HasHead(ctx, dir) {
		_, err = Git(ctx, dir, "reset", "-q")
	} else {
		_, err = Git(ctx, dir, "rm", "-r", "--cached", "-q", ".")
	}
	return err
}

// CommitStaged commits the index with msg; amend replaces the last commit.
func CommitStaged(ctx context.Context, dir, msg string, amend bool) (string, error) {
	args := []string{"commit", "-F", "-"}
	if amend {
		args = append(args, "--amend")
	}
	return GitIn(ctx, dir, msg, args...)
}

// LastMessage is the message of the last commit, for amending.
func LastMessage(ctx context.Context, dir string) (string, error) {
	return Git(ctx, dir, "log", "-1", "--format=%B")
}

// HeadPushed reports whether the last commit is on a remote branch, where
// amending it would rewrite history others may have.
func HeadPushed(ctx context.Context, dir string) bool {
	out, err := Git(ctx, dir, "branch", "-r", "--contains", "HEAD")
	return err == nil && strings.TrimSpace(out) != ""
}

// Discard throws a change away; nothing of it can be got back. An unstaged
// change goes back to the staged version (staged work stays); a staged one,
// with any unstaged edits on top, back to the last commit; a file new to git,
// staged or not, is deleted; a staged rename is undone. Conflicts are refused:
// resolving or aborting the merge is the way out of those.
func Discard(ctx context.Context, dir string, c Change) error {
	abs := func(p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }
	switch {
	case c.Kind == Conflicted:
		return errors.New("a conflict is resolved or the merge aborted, not discarded")
	case c.Kind == Untracked:
		return os.Remove(abs(c.Path))
	case c.Kind == Unstaged:
		_, err := Git(ctx, dir, "restore", "--worktree", "--", c.Path)
		return err
	case c.Code == 'A' || !HasHead(ctx, dir):
		_, err := Git(ctx, dir, "rm", "-f", "-q", "--", c.Path)
		return err
	case c.Orig != "":
		if _, err := Git(ctx, dir, "restore", "--staged", "--worktree", "--source=HEAD", "--", c.Orig); err != nil {
			return err
		}
		_, err := Git(ctx, dir, "rm", "-f", "-q", "--", c.Path)
		return err
	}
	_, err := Git(ctx, dir, "restore", "--staged", "--worktree", "--source=HEAD", "--", c.Path)
	return err
}

// DiscardAll puts the whole work tree back to the last commit and deletes
// untracked files; ignored files are left alone.
func DiscardAll(ctx context.Context, dir string) error {
	if HasHead(ctx, dir) {
		if _, err := Git(ctx, dir, "reset", "-q", "--hard", "HEAD"); err != nil {
			return err
		}
	} else if _, err := Git(ctx, dir, "rm", "-r", "-f", "-q", "--cached", "."); err != nil && !strings.Contains(err.Error(), "did not match") {
		return err
	}
	_, err := Git(ctx, dir, "clean", "-f", "-d", "-q")
	return err
}
