package repo

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultEnvs are the branch names taken as environments when a workspace
// names none, in pipeline order.
var DefaultEnvs = []string{"dev", "develop", "development", "test", "testing", "qa", "uat", "stage", "staging",
	"preprod", "prod", "production"}

type Branch struct {
	Name string // "dev"; a remote branch without its remote
	// Ref is what mainline is compared with: the remote branch when there is
	// one, since that is what was pushed and deployed; else the local one.
	Ref     string
	Local   bool
	Remote  bool
	Current bool // checked out
	// Ahead and Behind compare the local branch with its upstream.
	Ahead  int
	Behind int
	// Gone: the upstream was deleted on the remote.
	Gone bool
	// Missing counts mainline commits the branch lacks; Extra its own
	// commits not on mainline.
	Missing int
	Extra   int
	// Picked counts mainline commits left out of Missing because the branch
	// has a cherry-picked copy (same change, other hash); those copies are
	// left out of Extra.
	Picked int
	Date   time.Time // last commit
	Env    bool
}

// Branches compares the local branches and those of one remote with the
// mainline. Remote state is as of the last fetch.
type Branches struct {
	Remote string
	Main   string // "origin/main"; empty when none was found
	List   []Branch
}

// ReadBranches lists local branches and those of origin (or the first
// remote), one row per name: the current branch first, then mainline,
// environment branches in the order of envs, and the rest, newest first. The mainline is
// origin/HEAD, else main, else master, remote before local.
func ReadBranches(ctx context.Context, dir string, envs []string) (Branches, error) {
	b, err := ReadBranchesFast(ctx, dir, envs)
	if err != nil {
		return b, err
	}
	for i := range b.List {
		x := &b.List[i]
		// Copies can only exist when both sides have commits; patch ids are
		// costly, so only then.
		if x.Missing > 0 && x.Extra > 0 {
			if m, e, err := BranchCherryPick(ctx, dir, b.Main, x.Ref); err == nil {
				x.Picked, x.Missing, x.Extra = x.Missing-m, m, e
			}
		}
	}
	return b, nil
}

// ReadBranchesFast is ReadBranches without the per-branch cherry-pick pass, so
// large repositories list immediately; callers refine diverged rows with
// BranchCherryPick in the background.
func ReadBranchesFast(ctx context.Context, dir string, envs []string) (Branches, error) {
	var b Branches
	remotes, err := Git(ctx, dir, "remote")
	if err != nil {
		return b, err
	}
	names := strings.Fields(remotes)
	switch {
	case slices.Contains(names, "origin"):
		b.Remote = "origin"
	case len(names) > 0:
		b.Remote = names[0]
	}
	patterns := []string{"refs/heads/"}
	if b.Remote != "" {
		patterns = append(patterns, "refs/remotes/"+b.Remote+"/")
		if ref, err := Git(ctx, dir, "symbolic-ref", "--short", "refs/remotes/"+b.Remote+"/HEAD"); err == nil {
			b.Main = ref
		}
	}
	const format = "%(refname)\t%(committerdate:unix)\t%(HEAD)\t%(upstream:track,nobracket)"
	list := func(extra string) ([][]string, error) {
		out, err := Git(ctx, dir, append([]string{"for-each-ref", "--format=" + format + extra}, patterns...)...)
		if err != nil {
			return nil, err
		}
		var rows [][]string
		for line := range strings.Lines(out) {
			rows = append(rows, strings.Split(strings.TrimRight(line, "\n"), "\t"))
		}
		return rows, nil
	}
	var rows [][]string
	if b.Main != "" {
		// %(ahead-behind:…) counts against mainline in the same call; git
		// 2.41 and later.
		if rows, err = list("\t%(ahead-behind:" + b.Main + ")"); err != nil {
			return b, fmt.Errorf("comparing branches needs git 2.41 or later: %w", err)
		}
	} else {
		if rows, err = list(""); err != nil {
			return b, err
		}
		if b.Main = findMain(rows, b.Remote); b.Main != "" {
			if rows, err = list("\t%(ahead-behind:" + b.Main + ")"); err != nil {
				return b, fmt.Errorf("comparing branches needs git 2.41 or later: %w", err)
			}
		}
	}
	if len(envs) == 0 {
		envs = DefaultEnvs
	}
	byName := map[string]*Branch{}
	var order []string
	for _, f := range rows {
		if len(f) < 4 {
			continue
		}
		ref, short, local := f[0], "", false
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			short, local = strings.TrimPrefix(ref, "refs/heads/"), true
		case strings.HasPrefix(ref, "refs/remotes/"+b.Remote+"/"):
			short = strings.TrimPrefix(ref, "refs/remotes/"+b.Remote+"/")
			if short == "HEAD" {
				continue
			}
		default:
			continue
		}
		x := byName[short]
		if x == nil {
			x = &Branch{Name: short, Env: slices.Contains(envs, short)}
			byName[short] = x
			order = append(order, short)
		}
		unix, _ := strconv.ParseInt(f[1], 10, 64)
		if t := time.Unix(unix, 0); t.After(x.Date) {
			x.Date = t
		}
		var extra, missing int
		if len(f) > 4 {
			if ab := strings.Fields(f[4]); len(ab) == 2 {
				extra, _ = strconv.Atoi(ab[0])
				missing, _ = strconv.Atoi(ab[1])
			}
		}
		if local {
			x.Local, x.Current = true, f[2] == "*"
			x.Ahead, x.Behind, x.Gone = parseTrack(f[3])
			if !x.Remote {
				x.Ref, x.Extra, x.Missing = short, extra, missing
			}
		} else {
			x.Remote = true
			x.Ref, x.Extra, x.Missing = b.Remote+"/"+short, extra, missing
		}
	}
	for _, n := range order {
		b.List = append(b.List, *byName[n])
	}
	rank := func(x Branch) int {
		switch {
		case x.Current:
			return 0
		case x.Ref == b.Main:
			return 1
		case x.Env:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(b.List, func(x, y Branch) int {
		if r := rank(x) - rank(y); r != 0 {
			return r
		}
		if x.Env {
			return slices.Index(envs, x.Name) - slices.Index(envs, y.Name)
		}
		return y.Date.Compare(x.Date)
	})
	return b, nil
}

// BranchCherryPick recounts commits unique to main and ref, excluding
// cherry-picked copies.
func BranchCherryPick(ctx context.Context, dir, main, ref string) (missing, extra int, err error) {
	out, err := Git(ctx, dir, "rev-list", "--left-right", "--count", "--cherry-pick", main+"..."+ref, "--")
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output: %q", out)
	}
	missing, _ = strconv.Atoi(f[0])
	extra, _ = strconv.Atoi(f[1])
	return missing, extra, nil
}

// Mainline is the name of the repository's main branch, without a remote:
// what origin/HEAD points at, else main, else master, remote before local;
// empty when none is found. ReadBranches finds the same, with more work.
func Mainline(ctx context.Context, dir string) string {
	remote := ""
	if out, err := Git(ctx, dir, "remote"); err == nil {
		names := strings.Fields(out)
		if slices.Contains(names, "origin") {
			remote = "origin"
		} else if len(names) > 0 {
			remote = names[0]
		}
	}
	has := func(ref string) bool {
		_, err := Git(ctx, dir, "rev-parse", "--verify", "--quiet", ref)
		return err == nil
	}
	if remote != "" {
		if ref, err := Git(ctx, dir, "symbolic-ref", "--short", "refs/remotes/"+remote+"/HEAD"); err == nil {
			return strings.TrimPrefix(ref, remote+"/")
		}
		for _, n := range []string{"main", "master"} {
			if has("refs/remotes/" + remote + "/" + n) {
				return n
			}
		}
	}
	for _, n := range []string{"main", "master"} {
		if has("refs/heads/" + n) {
			return n
		}
	}
	return ""
}

// findMain picks remote main or master, else local, from for-each-ref rows.
func findMain(rows [][]string, remote string) string {
	has := func(ref string) bool { return slices.ContainsFunc(rows, func(f []string) bool { return f[0] == ref }) }
	for _, n := range []string{"main", "master"} {
		if remote != "" && has("refs/remotes/"+remote+"/"+n) {
			return remote + "/" + n
		}
	}
	for _, n := range []string{"main", "master"} {
		if has("refs/heads/" + n) {
			return n
		}
	}
	return ""
}

// parseTrack reads %(upstream:track,nobracket): "ahead 2, behind 1", "gone".
func parseTrack(t string) (ahead, behind int, gone bool) {
	if t == "gone" {
		return 0, 0, true
	}
	for part := range strings.SplitSeq(t, ", ") {
		f := strings.Fields(part)
		if len(f) != 2 {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "ahead":
			ahead = n
		case "behind":
			behind = n
		}
	}
	return
}

type Commit struct {
	Hash    string
	Subject string
	Author  string
	Date    time.Time
	Parents int // more than one for a merge; set by History
}

// Log lists commits reachable from to but not from from, newest first, at
// most limit. Commits whose change from already has under another hash
// (cherry-picks) are left out.
func Log(ctx context.Context, dir, from, to string, limit int) ([]Commit, error) {
	out, err := Git(ctx, dir, "log", "--cherry-pick", "--right-only", fmt.Sprintf("--max-count=%d", limit),
		"--format=%h%x00%s%x00%an%x00%ct", from+"..."+to, "--")
	if err != nil {
		return nil, err
	}
	return parseCommits(out), nil
}

// UnpushedLog lists commits reachable from HEAD but not from any remote,
// newest first, at most limit.
func UnpushedLog(ctx context.Context, dir string, limit int) ([]Commit, error) {
	out, err := Git(ctx, dir, "log", fmt.Sprintf("--max-count=%d", limit),
		"--format=%h%x00%s%x00%an%x00%ct", "HEAD", "--not", "--remotes")
	if err != nil {
		return nil, err
	}
	return parseCommits(out), nil
}

func parseCommits(out string) []Commit {
	var cs []Commit
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\x00")
		if len(f) != 4 {
			continue
		}
		unix, _ := strconv.ParseInt(f[3], 10, 64)
		cs = append(cs, Commit{Hash: f[0], Subject: f[1], Author: f[2], Date: time.Unix(unix, 0)})
	}
	return cs
}

// LogEntry is a commit in a history: Refs are the branch and tag names on it,
// as git log %D writes them ("HEAD -> main, origin/main").
type LogEntry struct {
	Commit
	Refs string
}

// History lists the commits reachable from ref, newest first, at most limit.
func History(ctx context.Context, dir, ref string, limit int) ([]LogEntry, error) {
	out, err := Git(ctx, dir, "log", fmt.Sprintf("--max-count=%d", limit),
		"--format=%h%x00%s%x00%an%x00%ct%x00%D%x00%p", ref, "--")
	if err != nil {
		return nil, err
	}
	var es []LogEntry
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\x00")
		if len(f) != 6 {
			continue
		}
		unix, _ := strconv.ParseInt(f[3], 10, 64)
		es = append(es, LogEntry{Commit{Hash: f[0], Subject: f[1], Author: f[2], Date: time.Unix(unix, 0),
			Parents: len(strings.Fields(f[5]))}, f[4]})
	}
	return es, nil
}

// Shown is one commit in full: its message, the files it changed (git's
// --stat) and the diff.
type Shown struct {
	Hash, Author, Message, Stat, Patch string
	Date                               time.Time
}

// Show reads a commit. Merges show no diff, as git show does by default.
func Show(ctx context.Context, dir, hash string) (Shown, error) {
	var s Shown
	out, err := Git(ctx, dir, "show", "--no-color", "--no-ext-diff", "-M", "--stat", "--patch",
		"--format=%H%x00%an%x00%ct%x00%B%x00", hash, "--")
	if err != nil {
		return s, err
	}
	f := strings.SplitN(out, "\x00", 5)
	if len(f) != 5 {
		return s, fmt.Errorf("unexpected git show output")
	}
	unix, _ := strconv.ParseInt(f[2], 10, 64)
	s.Hash, s.Author, s.Date, s.Message = f[0], f[1], time.Unix(unix, 0), strings.TrimSpace(f[3])
	rest := strings.TrimPrefix(strings.TrimLeft(f[4], "\n"), "---\n")
	if i := strings.Index(rest, "\ndiff --git "); i >= 0 {
		s.Stat, s.Patch = strings.TrimRight(rest[:i], "\n "), rest[i+1:]
	} else {
		s.Stat = strings.TrimRight(rest, "\n ")
	}
	if len(s.Patch) > diffLimit {
		s.Patch = s.Patch[:diffLimit] + "\n… cut at 512 KB"
	}
	return s, nil
}
