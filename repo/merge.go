package repo

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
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
// stay as git made them: Git sets GIT_EDITOR=true.
func Continue(ctx context.Context, dir, doing string) (string, error) {
	return Git(ctx, dir, doing, "--continue")
}

// ContinueWithMessage writes msg into git's prepared commit message file for
// doing and runs git <doing> --continue.
func ContinueWithMessage(ctx context.Context, dir, doing, msg string) (string, error) {
	if msg != "" {
		if p, err := doingMsgPath(ctx, dir, doing); err == nil && p != "" {
			if err := os.WriteFile(p, []byte(msg), 0o644); err != nil {
				return "", err
			}
		}
	}
	return Continue(ctx, dir, doing)
}

func doingMsgPath(ctx context.Context, dir, doing string) (string, error) {
	resolve := func(name string) (string, error) {
		out, err := Git(ctx, dir, "rev-parse", "--git-path", name)
		if err != nil {
			return "", err
		}
		p := strings.TrimSpace(out)
		if p != "" && !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		return p, nil
	}
	if doing == DoingRebase {
		for _, pair := range [][2]string{{"rebase-merge", "rebase-merge/message"}, {"rebase-apply", "rebase-apply/msg"}} {
			d, err := resolve(pair[0])
			if err == nil {
				if _, err := os.Stat(d); err == nil {
					return resolve(pair[1])
				}
			}
		}
		return "", nil
	}
	return resolve("MERGE_MSG")
}

// Abort puts the branch back as it was before the merge or rebase began.
func Abort(ctx context.Context, dir, doing string) (string, error) {
	return Git(ctx, dir, doing, "--abort")
}

// cleanGitMsg strips git's # comment lines (such as "# Conflicts:") from a
// prepared commit message file.
func cleanGitMsg(raw string) string {
	var out []string
	for line := range strings.Lines(strings.ReplaceAll(raw, "\r\n", "\n")) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// readDoing looks for the files git keeps while stopped in a merge, rebase,
// cherry-pick or revert; paths are rev-parse --git-path answers. For a rebase
// it also gives the branch being rebased, its commit message, and step counts.
func readDoing(dir string, paths map[string]string) (doing, branch, msg string, step, total int) {
	full := func(name string) string {
		p := paths[name]
		if p != "" && !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		return p
	}
	exists := func(name string) bool {
		p := full(name)
		if p == "" {
			return false
		}
		_, err := os.Stat(p)
		return err == nil
	}
	readInt := func(p string) int {
		b, _ := os.ReadFile(p)
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	for _, spec := range []struct {
		dir, msg, step, total string
	}{
		{"rebase-merge", "message", "msgnum", "end"},
		{"rebase-apply", "msg", "next", "last"},
	} {
		// rebase-apply is also git am's, which leaves "applying" in it.
		if !exists(spec.dir) || spec.dir == "rebase-apply" && exists("rebase-apply/applying") {
			continue
		}
		p := full(spec.dir)
		head, _ := os.ReadFile(filepath.Join(p, "head-name"))
		m, _ := os.ReadFile(filepath.Join(p, spec.msg))
		return DoingRebase,
			strings.TrimPrefix(strings.TrimSpace(string(head)), "refs/heads/"),
			cleanGitMsg(string(m)),
			readInt(filepath.Join(p, spec.step)),
			readInt(filepath.Join(p, spec.total))
	}
	readMergeMsg := func() string {
		if p := full("MERGE_MSG"); p != "" {
			b, _ := os.ReadFile(p)
			return cleanGitMsg(string(b))
		}
		return ""
	}
	switch {
	case exists("MERGE_HEAD"):
		return DoingMerge, "", readMergeMsg(), 0, 0
	case exists("CHERRY_PICK_HEAD"):
		return DoingCherryPick, "", readMergeMsg(), 0, 0
	case exists("REVERT_HEAD"):
		return DoingRevert, "", readMergeMsg(), 0, 0
	}
	return "", "", "", 0, 0
}

// IsFastForward says whether Merge's output was a fast-forward.
func IsFastForward(out string) bool { return strings.Contains(out, "Fast-forward") }

// IsUpToDate says whether Merge's output found nothing to merge.
func IsUpToDate(out string) bool { return strings.Contains(out, "Already up to date") }
