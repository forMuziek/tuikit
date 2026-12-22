package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conflicting makes a repo whose main and feature both changed f.
func conflicting(t *testing.T) string {
	gitEnv(t)
	dir := t.TempDir()
	must(t, dir, "init")
	write := func(s string) { os.WriteFile(filepath.Join(dir, "f"), []byte(s), 0o644) }
	write("base\n")
	must(t, dir, "add", "f")
	must(t, dir, "commit", "-m", "base")
	must(t, dir, "switch", "-c", "feature")
	write("feature\n")
	must(t, dir, "commit", "-am", "feature")
	must(t, dir, "switch", "main")
	write("main\n")
	must(t, dir, "commit", "-am", "main")
	return dir
}

func status(t *testing.T, dir string) Status {
	t.Helper()
	st, err := ReadStatus(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMergeConflictAbort(t *testing.T) {
	dir := conflicting(t)
	ctx := context.Background()
	if _, err := Merge(ctx, dir, "feature"); err == nil {
		t.Fatal("merge with a conflict succeeded")
	}
	if st := status(t, dir); st.Doing != DoingMerge || st.Conflicts != 1 || st.Branch != "main" {
		t.Fatalf("stopped merge: %+v", st)
	}
	if _, err := Abort(ctx, dir, DoingMerge); err != nil {
		t.Fatal(err)
	}
	if st := status(t, dir); st.Doing != "" || st.Files != 0 {
		t.Fatalf("after abort: %+v", st)
	}
}

func TestMergeContinue(t *testing.T) {
	dir := conflicting(t)
	ctx := context.Background()
	Merge(ctx, dir, "feature")
	os.WriteFile(filepath.Join(dir, "f"), []byte("both\n"), 0o644)
	must(t, dir, "add", "f")
	if _, err := Continue(ctx, dir, DoingMerge); err != nil {
		t.Fatal(err)
	}
	if st := status(t, dir); st.Doing != "" || st.Files != 0 {
		t.Fatalf("after continue: %+v", st)
	}
	if msg, _ := Git(ctx, dir, "log", "-1", "--format=%s"); msg != "Merge branch 'feature'" {
		t.Fatalf("merge commit message %q", msg)
	}
}

func TestRebaseConflictContinue(t *testing.T) {
	dir := conflicting(t)
	ctx := context.Background()
	must(t, dir, "switch", "feature")
	// Uncommitted work elsewhere rides along (--autostash).
	os.WriteFile(filepath.Join(dir, "g"), []byte("wip\n"), 0o644)
	must(t, dir, "add", "g")
	if _, err := Rebase(ctx, dir, "main"); err == nil {
		t.Fatal("rebase with a conflict succeeded")
	}
	if st := status(t, dir); st.Doing != DoingRebase || st.Rebasing != "feature" || st.Conflicts != 1 {
		t.Fatalf("stopped rebase: %+v", st)
	}
	os.WriteFile(filepath.Join(dir, "f"), []byte("both\n"), 0o644)
	must(t, dir, "add", "f")
	if _, err := Continue(ctx, dir, DoingRebase); err != nil {
		t.Fatal(err)
	}
	st := status(t, dir)
	if st.Doing != "" || st.Branch != "feature" || st.Staged != 1 {
		t.Fatalf("after continue (g staged again): %+v", st)
	}
	if n, _ := Git(ctx, dir, "rev-list", "--count", "main..feature"); n != "1" {
		t.Fatalf("%s commits on top of main, want 1", n)
	}
}

func TestMergeFastForward(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	must(t, dir, "init")
	must(t, dir, "commit", "--allow-empty", "-m", "one")
	must(t, dir, "switch", "-c", "feature")
	must(t, dir, "commit", "--allow-empty", "-m", "two")
	must(t, dir, "switch", "main")
	out, err := Merge(context.Background(), dir, "feature")
	if err != nil || !IsFastForward(out) {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestResolveBlocks(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	must(t, dir, "init")
	f := filepath.Join(dir, "f")
	write := func(s string) { os.WriteFile(f, []byte(s), 0o644) }
	write("a\nx\nb\ny\nc\n")
	must(t, dir, "add", "f")
	must(t, dir, "commit", "-m", "base")
	must(t, dir, "switch", "-c", "feature")
	write("a\nX2\nb\nY2\nc\n")
	must(t, dir, "commit", "-am", "feature")
	must(t, dir, "switch", "main")
	write("a\nX1\nb\nY1\nc\n")
	must(t, dir, "commit", "-am", "main")
	ctx := context.Background()
	Merge(ctx, dir, "feature")

	b, _ := os.ReadFile(f)
	// Git merges the two neighbouring changes into one block, or keeps two.
	cs := ParseConflicts(strings.Split(string(b), "\n"))
	if len(cs) == 0 || cs[0].OursLabel != "HEAD" || cs[0].TheirsLabel != "feature" {
		t.Fatalf("%+v in\n%s", cs, b)
	}
	for left := len(cs); left > 0; {
		var err error
		if left, err = ResolveBlock(ctx, dir, "f", 0, KeepBoth); err != nil {
			t.Fatal(err)
		}
	}
	b, _ = os.ReadFile(f)
	if strings.Contains(string(b), "<<<<<<<") || !strings.Contains(string(b), "X1\n") || !strings.Contains(string(b), "Y2\n") {
		t.Fatalf("resolved:\n%s", b)
	}
	if st := status(t, dir); st.Conflicts != 0 || st.Staged != 1 {
		t.Fatalf("not staged as resolved: %+v", st)
	}
}

func TestParseConflictsDiff3(t *testing.T) {
	lines := strings.Split("a\r\n<<<<<<< HEAD\r\nmine\r\n||||||| base\r\nold\r\n=======\r\ntheirs\r\n>>>>>>> abc123 (feature 2)\r\nz\r\n<<<<<<< unfinished\r\n", "\n")
	cs := ParseConflicts(lines)
	if len(cs) != 1 {
		t.Fatalf("%d blocks", len(cs))
	}
	c := cs[0]
	if c.Start != 1 || c.BaseAt != 3 || c.Mid != 5 || c.End != 7 || len(c.Ours) != 1 || len(c.Theirs) != 1 || c.TheirsLabel != "abc123 (feature 2)" {
		t.Fatalf("%+v", c)
	}
}

func TestTakeSide(t *testing.T) {
	gitEnv(t)
	dir := conflicting(t)
	ctx := context.Background()
	Merge(ctx, dir, "feature")
	if cs, _ := ReadChanges(ctx, dir); len(cs) != 1 || ConflictWords(cs[0]) != "both changed" {
		t.Fatalf("%+v", cs)
	}
	if err := TakeSide(ctx, dir, "f", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); string(b) != "feature\n" {
		t.Fatalf("f is %q", b)
	}
	if st := status(t, dir); st.Conflicts != 0 {
		t.Fatalf("%+v", st)
	}
}
