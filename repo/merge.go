package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// What git can stop in the middle of, waiting for conflicts to be resolved.
const (
	DoingMerge      = "merge"
	DoingRebase     = "rebase"
	DoingCherryPick = "cherry-pick"
	DoingRevert     = "revert"
)

// Merge merges ref into the current branch: a fast-forward when it can be,
// else a merge commit with git's own message. --autostash lets it run over
// uncommitted changes, put back afterwards.
func Merge(ctx context.Context, dir, ref string) (string, error) {
	return Git(ctx, dir, "merge", "--autostash", "--no-edit", ref)
}

// Rebase replays the current branch's own commits on top of onto.
func Rebase(ctx context.Context, dir, onto string) (string, error) {
	return Git(ctx, dir, "rebase", "--autostash", onto)
}

// Continue goes on with what git stopped in the middle of (doing, as read by
// ReadStatus), once its conflicts are resolved and staged. Commit messages
// stay as git made them: GitIn sets no editor.
func Continue(ctx context.Context, dir, doing string) (string, error) {
	return Git(ctx, dir, doing, "--continue")
}

// Abort puts the branch back as it was before the merge or rebase began.
func Abort(ctx context.Context, dir, doing string) (string, error) {
	return Git(ctx, dir, doing, "--abort")
}

// readDoing looks for the files git keeps while stopped in a merge, rebase,
// cherry-pick or revert; paths are rev-parse --git-path answers. For a rebase
// it also gives the branch being rebased (HEAD is detached meanwhile).
func readDoing(dir string, paths map[string]string) (doing, branch string) {
	exists := func(name string) bool {
		p := paths[name]
		if p == "" {
			return false
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		_, err := os.Stat(p)
		return err == nil
	}
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		// rebase-apply is also git am's, which leaves "applying" in it.
		if !exists(d) || d == "rebase-apply" && exists("rebase-apply/applying") {
			continue
		}
		p := paths[d]
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		head, _ := os.ReadFile(filepath.Join(p, "head-name"))
		return DoingRebase, strings.TrimPrefix(strings.TrimSpace(string(head)), "refs/heads/")
	}
	switch {
	case exists("MERGE_HEAD"):
		return DoingMerge, ""
	case exists("CHERRY_PICK_HEAD"):
		return DoingCherryPick, ""
	case exists("REVERT_HEAD"):
		return DoingRevert, ""
	}
	return "", ""
}

// IsFastForward says whether Merge's output was a fast-forward.
func IsFastForward(out string) bool { return strings.Contains(out, "Fast-forward") }

// IsUpToDate says whether Merge's output found nothing to merge.
func IsUpToDate(out string) bool { return strings.Contains(out, "Already up to date") }
