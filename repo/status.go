package repo

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Status struct {
	Branch   string // empty when detached
	Upstream string
	Ahead    int
	Behind   int
	// Unpushed counts commits on HEAD not on any remote, when the branch has
	// no upstream and the repository has a remote.
	Unpushed  int
	Staged    int
	Changed   int
	Untracked int
	Conflicts int
	// Files counts each changed path once, however many of the above it is in.
	Files   int
	Remotes []Remote
	// Fetched is when FETCH_HEAD was last written; zero if never.
	Fetched time.Time
	// Doing is what git stopped in the middle of (DoingMerge, DoingRebase…),
	// empty when nothing; Rebasing is the branch a rebase is on, DoingMsg is
	// git's prepared commit message, and RebaseStep/RebaseTotal count commits.
	Doing       string
	Rebasing    string
	DoingMsg    string
	RebaseStep  int
	RebaseTotal int
}

// ReadStatus runs git status, git remote and looks at FETCH_HEAD.
func ReadStatus(ctx context.Context, dir string) (Status, error) {
	var s Status
	out, err := Git(ctx, dir, "status", "--porcelain=v2", "--branch")
	if err != nil {
		return s, err
	}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "#":
			switch {
			case f[1] == "branch.head" && len(f) > 2 && f[2] != "(detached)":
				s.Branch = f[2]
			case f[1] == "branch.upstream" && len(f) > 2:
				s.Upstream = f[2]
			case f[1] == "branch.ab" && len(f) > 3:
				s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
				s.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
			}
		case "1", "2":
			s.Files++
			if f[1][0] != '.' {
				s.Staged++
			}
			if f[1][1] != '.' {
				s.Changed++
			}
		case "u":
			s.Files++
			s.Conflicts++
		case "?":
			s.Files++
			s.Untracked++
		}
	}
	if out, err := Git(ctx, dir, "remote", "-v"); err == nil {
		s.Remotes = parseRemotes(out)
	}
	if s.Branch != "" && s.Upstream == "" && len(s.Remotes) > 0 {
		if out, err := Git(ctx, dir, "rev-list", "--count", "HEAD", "--not", "--remotes"); err == nil {
			s.Unpushed, _ = strconv.Atoi(strings.TrimSpace(out))
		}
	}
	// Worktrees and submodules keep these outside dir/.git, so ask git.
	names := []string{"FETCH_HEAD", "MERGE_HEAD", "MERGE_MSG", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply",
		"rebase-apply/applying"}
	var args []string
	for _, n := range names {
		args = append(args, "--git-path", n)
	}
	if out, err := Git(ctx, dir, append([]string{"rev-parse"}, args...)...); err == nil {
		paths := map[string]string{}
		for i, p := range strings.Split(out, "\n") {
			if i < len(names) {
				paths[names[i]] = p
			}
		}
		if p := paths["FETCH_HEAD"]; p != "" {
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			if st, err := os.Stat(p); err == nil {
				s.Fetched = st.ModTime()
			}
		}
		s.Doing, s.Rebasing, s.DoingMsg, s.RebaseStep, s.RebaseTotal = readDoing(dir, paths)
	}
	return s, nil
}

type Remote struct {
	Name string
	URL  string
	// Push is set only when it differs from URL.
	Push string
}

// parseRemotes reads git remote -v: a fetch and a push line per remote.
func parseRemotes(out string) []Remote {
	var rs []Remote
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		u := redact(f[1])
		i := len(rs) - 1
		if i < 0 || rs[i].Name != f[0] {
			rs = append(rs, Remote{Name: f[0], URL: u})
			i++
		}
		if f[2] == "(push)" && u != rs[i].URL {
			rs[i].Push = u
		}
	}
	return rs
}

// redact hides a password or token written into a remote URL
// (https://user:token@host/...), which would otherwise sit on screen.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, ok := u.User.Password(); !ok {
		return raw
	}
	u.User = url.UserPassword(u.User.Username(), "xxx")
	return strings.Replace(u.String(), ":xxx@", ":***@", 1)
}

// Fetch fetches every remote and prunes remote branches deleted upstream, so
// branch lists never show what is already gone.
func Fetch(ctx context.Context, dir string) error {
	_, err := Git(ctx, dir, "fetch", "--all", "--prune")
	return err
}
