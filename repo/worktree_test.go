package repo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWorktrees(t *testing.T) {
	gitEnv(t)
	_, a, _ := cloned(t)
	ctx := context.Background()

	wts, err := Worktrees(ctx, a)
	if err != nil || len(wts) != 1 || !wts[0].Main || wts[0].Branch != "main" {
		t.Fatalf("initial worktrees: %+v %v", wts, err)
	}

	wt1 := filepath.Join(t.TempDir(), "feat-auth")
	if _, err := AddWorktree(ctx, a, wt1, "feat-auth", ""); err != nil {
		t.Fatalf("add worktree: %v", err)
	}

	// Status works inside the linked worktree and counts uncommitted + unpushed commits.
	os.WriteFile(filepath.Join(wt1, "auth.txt"), []byte("ok\n"), 0o644)
	must(t, wt1, "add", "auth.txt")
	must(t, wt1, "commit", "-m", "add auth")
	os.WriteFile(filepath.Join(wt1, "wip.txt"), []byte("wip\n"), 0o644)

	st, err := ReadStatus(ctx, wt1)
	if err != nil || st.Branch != "feat-auth" || st.Unpushed != 1 || st.Files != 1 {
		t.Fatalf("worktree status: %+v %v", st, err)
	}

	wts, err = Worktrees(ctx, a)
	if err != nil || len(wts) != 2 {
		t.Fatalf("after add: %+v %v", wts, err)
	}
	if wts[1].Main || wts[1].Branch != "feat-auth" || wts[1].Path != filepath.Clean(wt1) || !wts[1].Matches("feat-auth") {
		t.Errorf("linked worktree: %+v", wts[1])
	}

	// Removing a dirty worktree requires force; force succeeds.
	if _, err := RemoveWorktree(ctx, a, wt1, false); err == nil {
		t.Error("expected dirty worktree remove without force to fail")
	}
	if _, err := RemoveWorktree(ctx, a, wt1, true); err != nil {
		t.Fatalf("force remove: %v", err)
	}
	wts, _ = Worktrees(ctx, a)
	if len(wts) != 1 {
		t.Fatalf("after remove: %+v", wts)
	}

	// Re-adding an existing branch checks it out without -b; deleting the dir makes it prunable.
	wt2 := filepath.Join(t.TempDir(), "feat-auth-2")
	if _, err := AddWorktree(ctx, a, wt2, "feat-auth", ""); err != nil {
		t.Fatalf("add existing branch: %v", err)
	}
	os.RemoveAll(wt2)
	wts, err = Worktrees(ctx, a)
	if err != nil || len(wts) != 2 || !wts[1].Prunable {
		t.Fatalf("prunable worktree: %+v %v", wts, err)
	}
	if _, err := PruneWorktrees(ctx, a); err != nil {
		t.Fatalf("prune: %v", err)
	}
	wts, _ = Worktrees(ctx, a)
	if len(wts) != 1 {
		t.Fatalf("after prune: %+v", wts)
	}
}
