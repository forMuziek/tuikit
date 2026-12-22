package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitEnv isolates git from the machine's config and gives commits an author.
func gitEnv(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func must(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := Git(context.Background(), dir, args...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Cloned makes a bare origin with one commit and two clones of it.
func cloned(t *testing.T) (origin, a, b string) {
	root := t.TempDir()
	origin, a, b = filepath.Join(root, "origin.git"), filepath.Join(root, "a"), filepath.Join(root, "b")
	must(t, root, "init", "--bare", origin)
	must(t, root, "clone", origin, a)
	os.WriteFile(filepath.Join(a, "f"), []byte("1"), 0o644)
	must(t, a, "add", "f")
	must(t, a, "commit", "-m", "one")
	must(t, a, "push", "-u", "origin", "main")
	must(t, root, "clone", origin, b)
	return
}

func TestStatusAndFetch(t *testing.T) {
	gitEnv(t)
	_, a, b := cloned(t)
	ctx := context.Background()

	os.WriteFile(filepath.Join(b, "f"), []byte("2"), 0o644)
	must(t, b, "commit", "-am", "two")
	must(t, b, "push")

	os.WriteFile(filepath.Join(a, "f"), []byte("local"), 0o644)
	os.WriteFile(filepath.Join(a, "new"), nil, 0o644)
	st, err := ReadStatus(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "main" || st.Upstream != "origin/main" || len(st.Remotes) != 1 || st.Remotes[0].Name != "origin" || st.Behind != 0 ||
		st.Changed != 1 || st.Untracked != 1 || st.Files != 2 || !st.Fetched.IsZero() {
		t.Fatalf("before fetch: %+v", st)
	}

	if err := Fetch(ctx, a); err != nil {
		t.Fatal(err)
	}
	st, _ = ReadStatus(ctx, a)
	if st.Behind != 1 || st.Ahead != 0 || st.Fetched.IsZero() {
		t.Fatalf("after fetch: %+v", st)
	}

	plain := t.TempDir()
	must(t, plain, "init")
	st, err = ReadStatus(ctx, plain)
	if err != nil || len(st.Remotes) != 0 || st.Branch != "main" || st.Upstream != "" {
		t.Fatalf("no remote: %+v %v", st, err)
	}
}

func TestParseRemotes(t *testing.T) {
	out := "origin\thttps://bob:s3cret@git.example/x.git (fetch)\norigin\thttps://bob:s3cret@git.example/x.git (push)\n" +
		"up\tgit@github.com:a/x.git (fetch)\nup\tno-push (push)\n"
	rs := parseRemotes(out)
	if len(rs) != 2 || rs[0].URL != "https://bob:***@git.example/x.git" || rs[0].Push != "" ||
		rs[1].URL != "git@github.com:a/x.git" || rs[1].Push != "no-push" {
		t.Fatalf("%+v", rs)
	}
}

func TestBranches(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	commit := func(msg string) {
		os.WriteFile(filepath.Join(a, "f"), []byte(msg), 0o644)
		must(t, a, "commit", "-am", msg)
	}
	must(t, a, "branch", "prod")
	must(t, a, "switch", "-c", "feature")
	commit("feature work")
	must(t, a, "switch", "main")
	commit("fix one")
	must(t, a, "branch", "dev")
	commit("fix two")
	must(t, a, "push", "origin", "main", "dev", "prod", "feature")

	must(t, a, "branch", "-D", "feature")
	must(t, a, "switch", "-c", "1.1")
	commit("unpushed")

	b, err := ReadBranches(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range b.List {
		got = append(got, fmt.Sprintf("%s %s -%d +%d local=%v remote=%v cur=%v env=%v", x.Name, x.Ref, x.Missing, x.Extra, x.Local, x.Remote, x.Current, x.Env))
	}
	want := []string{
		"1.1 1.1 -0 +1 local=true remote=false cur=true env=false",
		"main origin/main -0 +0 local=true remote=true cur=false env=false",
		"dev origin/dev -1 +0 local=true remote=true cur=false env=true",
		"prod origin/prod -2 +0 local=true remote=true cur=false env=true",
		"feature origin/feature -2 +1 local=false remote=true cur=false env=false",
	}
	if b.Main != "origin/main" || !slices.Equal(got, want) {
		t.Fatalf("main %q, branches\n%s\nwant\n%s", b.Main, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	must(t, a, "switch", "main")
	commit("local only fix")
	b, _ = ReadBranches(ctx, a, nil)
	if x := b.List[0]; x.Name != "main" || !x.Current || x.Ahead != 1 || x.Behind != 0 {
		t.Errorf("main ahead of origin: %+v", x)
	}

	cs, err := Log(ctx, a, "origin/prod", "origin/main", 50)
	if err != nil || len(cs) != 2 || cs[0].Subject != "fix two" || cs[1].Subject != "fix one" || cs[0].Author != "test" {
		t.Fatalf("log %+v %v", cs, err)
	}

	b, _ = ReadBranches(ctx, a, []string{"prod", "dev"})
	if b.List[1].Name != "prod" || b.List[2].Name != "dev" {
		t.Errorf("custom env order %v", b.List)
	}
}

func TestCherryPicks(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	write := func(name, msg string) {
		os.WriteFile(filepath.Join(a, name), []byte(msg), 0o644)
		must(t, a, "add", name)
		must(t, a, "commit", "-m", msg)
	}
	must(t, a, "branch", "release")
	write("x", "fix x")
	write("y", "fix y")
	must(t, a, "switch", "release")
	must(t, a, "cherry-pick", "-x", "main~1")
	write("z", "release only")
	must(t, a, "push", "origin", "main", "release")

	b, err := ReadBranches(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rel Branch
	for _, x := range b.List {
		if x.Name == "release" {
			rel = x
		}
	}
	if rel.Missing != 1 || rel.Extra != 1 || rel.Picked != 1 {
		t.Fatalf("release: %+v", rel)
	}
	missing, _ := Log(ctx, a, "origin/release", "origin/main", 50)
	extra, _ := Log(ctx, a, "origin/main", "origin/release", 50)
	if len(missing) != 1 || missing[0].Subject != "fix y" || len(extra) != 1 || extra[0].Subject != "release only" {
		t.Fatalf("missing %+v, extra %+v", missing, extra)
	}
}

func TestChanges(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(a, name)), 0o755)
		os.WriteFile(filepath.Join(a, name), []byte(body), 0o644)
	}
	write("g", "one\ntwo\n")
	must(t, a, "add", "g")
	must(t, a, "commit", "-m", "g")
	write("f", "staged\n")
	must(t, a, "add", "f")
	write("f", "staged then more\n")
	must(t, a, "mv", "g", "has space")
	write("new.txt", "hello\nworld\n")
	write("newdir/a", "x")

	cs, err := ReadChanges(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cs {
		got = append(got, fmt.Sprintf("%d %c %s<%s", c.Kind, c.Code, c.Path, c.Orig))
	}
	want := []string{"1 M f<", "1 R has space<g", "2 M f<", "3 ? new.txt<", "3 ? newdir/a<"}
	if !slices.Equal(got, want) {
		t.Fatalf("changes\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	d, err := Diff(ctx, a, cs[0], false)
	if err != nil || !strings.Contains(d, "+staged") || strings.Contains(d, "then more") {
		t.Errorf("staged diff: %v\n%s", err, d)
	}
	d, _ = Diff(ctx, a, cs[2], false)
	if !strings.Contains(d, "-staged") || !strings.Contains(d, "+staged then more") {
		t.Errorf("unstaged diff:\n%s", d)
	}
	d, _ = Diff(ctx, a, cs[1], false)
	if !strings.Contains(d, "rename from g") {
		t.Errorf("rename diff:\n%s", d)
	}
	d, _ = Diff(ctx, a, cs[3], false)
	if d != "new file, 2 lines\n+hello\n+world" {
		t.Errorf("new file:\n%q", d)
	}
}

func TestStageAndCommit(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(a, "f"), []byte("2"), 0o644)
	os.WriteFile(filepath.Join(a, "n"), []byte("new"), 0o644)
	kinds := func() string {
		cs, _ := ReadChanges(ctx, a)
		var out []string
		for _, c := range cs {
			out = append(out, fmt.Sprintf("%d%c %s", c.Kind, c.Code, c.Path))
		}
		return strings.Join(out, ", ")
	}
	if err := Stage(ctx, a, Change{Path: "n", Kind: Untracked}); err != nil {
		t.Fatal(err)
	}
	if got := kinds(); got != "1A n, 2M f" {
		t.Errorf("after staging n: %s", got)
	}
	Unstage(ctx, a, Change{Path: "n", Kind: Staged})
	if got := kinds(); got != "2M f, 3? n" {
		t.Errorf("after unstaging n: %s", got)
	}
	StageAll(ctx, a)
	if got := kinds(); got != "1M f, 1A n" {
		t.Errorf("after staging all: %s", got)
	}
	if HeadPushed(ctx, a) != true {
		t.Error("pushed head not seen as pushed")
	}
	if _, err := CommitStaged(ctx, a, "Two things\n\nBody.", false); err != nil {
		t.Fatal(err)
	}
	if HeadPushed(ctx, a) {
		t.Error("new commit seen as pushed")
	}
	if msg, _ := LastMessage(ctx, a); msg != "Two things\n\nBody." {
		t.Errorf("message %q", msg)
	}
	os.WriteFile(filepath.Join(a, "late"), nil, 0o644)
	StageAll(ctx, a)
	CommitStaged(ctx, a, "Two things, amended", true)
	if out, _ := Git(ctx, a, "log", "--format=%s"); out != "Two things, amended\none" {
		t.Errorf("log after amend:\n%s", out)
	}

	fresh := t.TempDir()
	must(t, fresh, "init")
	os.WriteFile(filepath.Join(fresh, "x"), nil, 0o644)
	StageAll(ctx, fresh)
	if err := UnstageAll(ctx, fresh); err != nil {
		t.Errorf("unstage before the first commit: %v", err)
	}
}

func TestOps(t *testing.T) {
	gitEnv(t)
	_, a, b := cloned(t)
	ctx := context.Background()
	commit := func(dir, msg string) {
		os.WriteFile(filepath.Join(dir, "f"), []byte(msg), 0o644)
		must(t, dir, "commit", "-am", msg)
	}
	if _, err := CreateBranch(ctx, a, "topic", "main"); err != nil {
		t.Fatal(err)
	}
	commit(a, "topic work")
	if n, _ := Unmerged(ctx, a, "topic", "origin/main"); n != 1 {
		t.Errorf("unmerged %d, want 1", n)
	}
	if _, err := Push(ctx, a, "origin", "topic"); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadStatus(ctx, a); st.Upstream != "origin/topic" {
		t.Errorf("upstream after push -u: %q", st.Upstream)
	}
	Switch(ctx, a, "main")
	if _, err := DeleteBranch(ctx, a, "topic"); err != nil {
		t.Fatal(err)
	}

	commit(b, "from b")
	must(t, b, "push")
	if _, err := Pull(ctx, a); err != nil {
		t.Fatalf("fast-forward pull: %v", err)
	}
	commit(b, "b again")
	must(t, b, "push")
	commit(a, "a diverges")
	if _, err := Pull(ctx, a); err == nil {
		t.Error("diverged pull did not refuse")
	}

	os.WriteFile(filepath.Join(a, "loose"), nil, 0o644)
	if _, err := Stash(ctx, a); err != nil {
		t.Fatal(err)
	}
	if cs, _ := ReadChanges(ctx, a); len(cs) != 0 {
		t.Errorf("changes after stash: %v", cs)
	}
	StashPop(ctx, a)
	if cs, _ := ReadChanges(ctx, a); len(cs) != 1 {
		t.Errorf("changes after pop: %v", cs)
	}
}

func TestMergedBranches(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	commit := func(msg string) {
		os.WriteFile(filepath.Join(a, "f"), []byte(msg), 0o644)
		must(t, a, "commit", "-am", msg)
	}
	for _, b := range []string{"done", "dev", "keepme"} {
		must(t, a, "branch", b)
	}
	must(t, a, "switch", "-c", "wip")
	commit("unfinished")
	must(t, a, "switch", "-c", "here", "main")
	got, err := MergedBranches(ctx, a, nil, []string{"keepme"})
	if err != nil || !slices.Equal(got, []string{"done"}) {
		t.Errorf("merged %v %v, want [done]", got, err)
	}
}

func TestHistory(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(a, "g"), []byte("new\n"), 0o644)
	must(t, a, "add", "g")
	must(t, a, "commit", "-m", "Add g", "-m", "Because.")
	es, err := History(ctx, a, "HEAD", 10)
	if err != nil || len(es) != 2 || es[0].Subject != "Add g" || !strings.Contains(es[0].Refs, "HEAD -> main") || !strings.Contains(es[1].Refs, "origin/main") {
		t.Fatalf("%+v %v", es, err)
	}
	s, err := Show(ctx, a, es[0].Hash)
	if err != nil || s.Message != "Add g\n\nBecause." || !strings.HasPrefix(s.Stat, " g | 1 +") || !strings.Contains(s.Patch, "+new") || s.Author != "test" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestWholeAndFiles(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(a, "long"), []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"), 0o644)
	must(t, a, "add", "long")
	must(t, a, "commit", "-m", "long")
	os.WriteFile(filepath.Join(a, "long"), []byte("1\n2\n3\n4\nfive\n6\n7\n8\n9\n10\n"), 0o644)
	c := Change{Path: "long", Kind: Unstaged, Code: 'M'}
	short, _ := Diff(ctx, a, c, false)
	whole, _ := Diff(ctx, a, c, true)
	if strings.Contains(short, "\n 1\n") || !strings.Contains(whole, "\n 1\n") || !strings.Contains(whole, "\n 10") {
		t.Errorf("short:\n%s\nwhole:\n%s", short, whole)
	}
	if d, _ := FileDiff(ctx, a, "long"); !strings.Contains(d, "+five") || !strings.Contains(d, "\n 10") {
		t.Errorf("file diff:\n%s", d)
	}
	if d, _ := FileDiff(ctx, a, "f"); d != "" {
		t.Errorf("unchanged file has a diff:\n%s", d)
	}
	os.WriteFile(filepath.Join(a, ".gitignore"), []byte("*.log\nbuild/\n"), 0o644)
	os.WriteFile(filepath.Join(a, "x.log"), nil, 0o644)
	os.MkdirAll(filepath.Join(a, "build", "deep"), 0o755)
	os.WriteFile(filepath.Join(a, "build", "deep", "out"), nil, 0o644)
	if ig, err := Ignored(ctx, a); err != nil || !slices.Equal(ig, []string{"build/", "x.log"}) {
		t.Errorf("ignored %v %v", ig, err)
	}
	if text, _, ok, _ := ReadFile(filepath.Join(a, "long")); !ok || !strings.HasPrefix(text, "1\n2") {
		t.Errorf("read %q %v", text, ok)
	}
	os.WriteFile(filepath.Join(a, "bin"), []byte{0, 1, 2}, 0o644)
	if _, _, ok, _ := ReadFile(filepath.Join(a, "bin")); ok {
		t.Error("binary read as text")
	}
}

func TestDiscard(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()
	write := func(name, body string) { os.WriteFile(filepath.Join(a, name), []byte(body), 0o644) }
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(a, name)); return string(b) }
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(a, name)); return err == nil }
	write("g", "g1")
	must(t, a, "add", "g")
	must(t, a, "commit", "-m", "g")

	// Unstaged on top of staged: discarding the unstaged keeps the staged.
	write("f", "staged")
	must(t, a, "add", "f")
	write("f", "staged and more")
	if err := Discard(ctx, a, Change{Path: "f", Kind: Unstaged, Code: 'M'}); err != nil || read("f") != "staged" {
		t.Errorf("unstaged: %q %v", read("f"), err)
	}
	// Staged: back to the last commit.
	if err := Discard(ctx, a, Change{Path: "f", Kind: Staged, Code: 'M'}); err != nil || read("f") != "1" {
		t.Errorf("staged: %q %v", read("f"), err)
	}
	// New files, staged and untracked, are deleted.
	write("new", "x")
	must(t, a, "add", "new")
	write("loose", "y")
	if err := Discard(ctx, a, Change{Path: "new", Kind: Staged, Code: 'A'}); err != nil || exists("new") {
		t.Errorf("staged new file: %v", err)
	}
	if err := Discard(ctx, a, Change{Path: "loose", Kind: Untracked, Code: '?'}); err != nil || exists("loose") {
		t.Errorf("untracked: %v", err)
	}
	// A staged rename is undone.
	must(t, a, "mv", "g", "h")
	if err := Discard(ctx, a, Change{Path: "h", Orig: "g", Kind: Staged, Code: 'R'}); err != nil || !exists("g") || exists("h") || read("g") != "g1" {
		t.Errorf("rename: g %v h %v %v", exists("g"), exists("h"), err)
	}
	if cs, _ := ReadChanges(ctx, a); len(cs) != 0 {
		t.Errorf("changes left: %+v", cs)
	}
	if err := Discard(ctx, a, Change{Path: "f", Kind: Conflicted}); err == nil {
		t.Error("a conflict was discarded")
	}

	// Everything, ignored files aside.
	write(".gitignore", "*.log\n")
	must(t, a, "add", ".gitignore")
	must(t, a, "commit", "-m", "ignore")
	write("f", "changed")
	write("loose", "y")
	write("keep.log", "z")
	os.MkdirAll(filepath.Join(a, "dir"), 0o755)
	write("dir/inside", "w")
	if err := DiscardAll(ctx, a); err != nil {
		t.Fatal(err)
	}
	if read("f") != "1" || exists("loose") || exists("dir") || !exists("keep.log") {
		t.Errorf("after discarding all: f %q loose %v dir %v keep.log %v", read("f"), exists("loose"), exists("dir"), exists("keep.log"))
	}
}

func TestUnpushedLocalBranch(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()

	// Tracked branch: Unpushed stays 0 (Ahead covers it).
	st, err := ReadStatus(ctx, a)
	if err != nil || st.Unpushed != 0 {
		t.Fatalf("tracked branch: %+v %v", st, err)
	}

	// Local-only branch off origin/main with no new commits: Unpushed is 0.
	must(t, a, "switch", "--no-track", "-c", "local-feat", "origin/main")
	st, err = ReadStatus(ctx, a)
	if err != nil || st.Upstream != "" || st.Unpushed != 0 {
		t.Fatalf("empty local branch: %+v %v", st, err)
	}

	// Commits on the local-only branch count as Unpushed and show in UnpushedLog.
	os.WriteFile(filepath.Join(a, "x"), []byte("one"), 0o644)
	must(t, a, "add", "x")
	must(t, a, "commit", "-m", "local one")
	os.WriteFile(filepath.Join(a, "x"), []byte("two"), 0o644)
	must(t, a, "add", "x")
	must(t, a, "commit", "-m", "local two")

	st, err = ReadStatus(ctx, a)
	if err != nil || st.Unpushed != 2 || st.Ahead != 0 {
		t.Fatalf("local branch with commits: %+v %v", st, err)
	}
	cs, err := UnpushedLog(ctx, a, 10)
	if err != nil || len(cs) != 2 || cs[0].Subject != "local two" || cs[1].Subject != "local one" {
		t.Fatalf("unpushed log: %+v %v", cs, err)
	}
}
