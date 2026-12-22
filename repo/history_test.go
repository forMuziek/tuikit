package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForcePushAfterRebase(t *testing.T) {
	gitEnv(t)
	_, a, b := cloned(t)
	ctx := context.Background()
	must(t, a, "switch", "-c", "feature")
	os.WriteFile(filepath.Join(a, "g"), []byte("g"), 0o644)
	must(t, a, "add", "g")
	must(t, a, "commit", "-m", "feature")
	must(t, a, "push", "-u", "origin", "feature")
	// main moves on; feature is rebased onto it, so it diverges from its push.
	os.WriteFile(filepath.Join(b, "f"), []byte("2"), 0o644)
	must(t, b, "commit", "-am", "main moves")
	must(t, b, "push")
	must(t, a, "fetch")
	if _, err := Rebase(ctx, a, "origin/main"); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, a, "", "feature"); err == nil {
		t.Fatal("plain push of a rebased branch succeeded")
	}
	if out, err := ForcePush(ctx, a); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if st := status(t, a); st.Ahead != 0 || st.Behind != 0 {
		t.Fatalf("after force push: %+v", st)
	}
	// Someone else pushes to feature after our last fetch: the lease refuses.
	must(t, b, "fetch")
	must(t, b, "switch", "feature")
	os.WriteFile(filepath.Join(b, "h"), []byte("h"), 0o644)
	must(t, b, "add", "h")
	must(t, b, "commit", "-m", "theirs")
	must(t, b, "push")
	must(t, a, "commit", "--amend", "-m", "feature, reworded")
	if _, err := ForcePush(ctx, a); err == nil {
		t.Fatal("force push over a commit never fetched succeeded")
	}
}

func TestPickRevertReset(t *testing.T) {
	dir := conflicting(t) // main and feature both changed f
	ctx := context.Background()
	os.WriteFile(filepath.Join(dir, "g"), []byte("g\n"), 0o644)
	must(t, dir, "add", "g")
	must(t, dir, "commit", "-m", "add g")
	hist, err := History(ctx, dir, "HEAD", 10)
	if err != nil || len(hist) != 3 || hist[0].Parents != 1 {
		t.Fatalf("%v %+v", err, hist)
	}
	if _, err := Revert(ctx, dir, hist[0].Commit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "g")); !os.IsNotExist(err) {
		t.Fatal("revert left g")
	}
	if msg, _ := Git(ctx, dir, "log", "-1", "--format=%s"); msg != `Revert "add g"` {
		t.Fatalf("revert message %q", msg)
	}
	n, _ := Count(ctx, dir, "HEAD~2..HEAD")
	if _, err := Reset(ctx, dir, hist[1].Hash, ResetMixed); err != nil || n != 2 {
		t.Fatal(err, n)
	}
	if st := status(t, dir); st.Files != 0 {
		// add g and its revert cancel out: nothing left as changes.
		t.Fatalf("after mixed reset: %+v", st)
	}
	fh, _ := History(ctx, dir, "feature", 1)
	if _, err := CherryPick(ctx, dir, fh[0].Commit); err == nil {
		t.Fatal("conflicting pick succeeded")
	}
	if st := status(t, dir); st.Doing != DoingCherryPick || st.Conflicts != 1 {
		t.Fatalf("stopped pick: %+v", st)
	}
	Abort(ctx, dir, DoingCherryPick)
}

func TestStashes(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	must(t, dir, "init")
	os.WriteFile(filepath.Join(dir, "f"), []byte("1\n"), 0o644)
	must(t, dir, "add", "f")
	must(t, dir, "commit", "-m", "one")
	ctx := context.Background()
	os.WriteFile(filepath.Join(dir, "f"), []byte("2\n"), 0o644)
	Stash(ctx, dir)
	os.WriteFile(filepath.Join(dir, "new"), []byte("n\n"), 0o644)
	Stash(ctx, dir)
	ss, err := Stashes(ctx, dir)
	if err != nil || len(ss) != 2 || ss[0].Ref != "stash@{0}" || !strings.HasPrefix(ss[0].Message, "WIP on main") {
		t.Fatalf("%v %+v", err, ss)
	}
	if d, _ := StashShow(ctx, dir, "stash@{0}"); !strings.Contains(d, "+n") {
		t.Fatalf("untracked file missing from the stash's diff:\n%s", d)
	}
	if _, err := StashApply(ctx, dir, "stash@{1}"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); string(b) != "2\n" {
		t.Fatalf("f %q", b)
	}
	if _, err := StashDrop(ctx, dir, "stash@{1}"); err != nil {
		t.Fatal(err)
	}
	if _, err := StashPopRef(ctx, dir, "stash@{0}"); err != nil {
		t.Fatal(err)
	}
	if ss, _ := Stashes(ctx, dir); len(ss) != 0 {
		t.Fatalf("left %+v", ss)
	}
}
