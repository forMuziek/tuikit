package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/repo"
)

func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, drain(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(300 * time.Millisecond): // note expiry timers
		return nil
	}
}

type driver struct {
	t     *testing.T
	m     tea.Model
	shell *Shell
}

// send handles msgs and what they lead to. Window sizes get the shell
// pane's rows on top, so the sizes the tests give are what the panes above it
// have.
func (d *driver) send(msgs ...tea.Msg) {
	for i, m := range msgs {
		if w, ok := m.(tea.WindowSizeMsg); ok {
			w.Height += shellRows
			msgs[i] = w
		}
	}
	queue := msgs
	for len(queue) > 0 {
		var cmd tea.Cmd
		d.m, cmd = d.m.Update(queue[0])
		queue = append(queue[1:], drain(cmd)...)
	}
}

func (d *driver) keys(keys ...any) {
	for _, k := range keys {
		switch k := k.(type) {
		case rune:
			d.send(tea.KeyPressMsg{Code: k})
		case string:
			for _, r := range k {
				d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

func (d *driver) screen(step string, want ...string) string {
	out := ansi.Strip(d.m.View().Content)
	d.t.Logf("%s:\n%s", step, out)
	for _, w := range want {
		neg := strings.HasPrefix(w, "!")
		if strings.Contains(out, strings.TrimPrefix(w, "!")) == neg {
			d.t.Errorf("%s: contains %q = %v", step, strings.TrimPrefix(w, "!"), neg)
		}
	}
	return out
}

func start(t *testing.T, cfgPath, cwd string) *driver {
	cfg, err := repo.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	s := &Shell{cfgPath: cfgPath, cfg: cfg, cwd: cwd}
	app := tui.New(tree(s, true))
	d := &driver{t: t, m: app, shell: s}
	d.send(drain(app.Init())...)
	d.send(tea.WindowSizeMsg{Width: 110, Height: 16})
	return d
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkspaces(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "api/.git", "api/vendor/lib/.git", "web/.git", "notes", "group/svc/.git")
	cfgPath := filepath.Join(t.TempDir(), "gitt.yaml")

	d := start(t, cfgPath, root)
	d.screen("picker", "Open", "Browse current directory", "Open a directory…", "New workspace…")

	d.keys(tea.KeyEscape)
	d.screen("browsing", "Browse", "api", "group/svc", "notes", "plain", "Browsing · 3 repos · 1 plain", "!vendor")

	// Entries sort as api, group/svc, notes, web: exclude notes.
	d.keys(tea.KeyHome, tea.KeyDown, tea.KeyDown, "x")
	d.screen("excluded", "Excluded notes", "notes", "excluded")

	d.keys("s")
	d.screen("save prompt", "Save as workspace: ")
	d.send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	d.keys("src", tea.KeyEnter)
	d.screen("nested asked", "Include nested repositories?", "[ ] api/vendor/lib")
	d.keys(tea.KeySpace, tea.KeyEnter)
	d.screen("saved", "Saved src with 1 nested", "┏━ src ━", "api/vendor/lib", "nested")

	cfg, _ := repo.LoadConfig(cfgPath)
	w, ok := cfg.Find("src")
	if !ok || w.Root != root || len(w.Nested) != 1 || len(w.Exclude) != 1 {
		t.Fatalf("saved workspace: %+v", cfg)
	}

	// A new listed workspace: add a plain directory, then git init it.
	d.keys("w")
	d.screen("picker again", "src")
	d.keys("New workspace", tea.KeyEnter)
	d.screen("name prompt", "New workspace: ")
	d.keys("work", tea.KeyEnter)
	d.screen("empty workspace", "Created work", "┏━ work ━", "This workspace is empty. a adds a directory.")
	d.keys("a")
	d.screen("dir picker", "Add "+filepath.ToSlash(root), "✓ Use this directory", "api/", "repo", "notes/", "group/")
	d.keys("no")
	d.screen("filtered", "notes/", "!api/", "!Use this directory")
	d.keys(tea.KeyEnter)
	d.screen("in notes", "Add "+filepath.ToSlash(filepath.Join(root, "notes")), "✓ Use this directory", "!api/")
	d.keys(tea.KeyLeft)
	d.screen("back up", "Add "+filepath.ToSlash(root), "api/")
	d.send(tea.PasteMsg{Content: filepath.Join(root, "notes")})
	d.keys(tea.KeyEnter, tea.KeyEnter)
	d.screen("added", "Added notes", "notes", "plain")
	d.keys("i")
	d.screen("init asked", "Run git init in")
	d.keys("y")
	d.screen("initialised", "Initialised notes", "!plain")
	if !repo.IsRepo(filepath.Join(root, "notes")) {
		t.Error("notes is not a repository after i, y")
	}
	d.keys("d")
	d.screen("remove asked", "Remove ", "nothing is deleted on disk")
	d.keys("n")
	d.screen("kept", "Cancelled", "notes")

	// Reopening lists both saved workspaces.
	d = start(t, cfgPath, root)
	d.screen("reopened", "src", "work", "1 dir")
}

func must(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := repo.Git(context.Background(), dir, args...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestFetch(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	remotes, ws := t.TempDir(), t.TempDir()
	origin, other := filepath.Join(remotes, "origin.git"), filepath.Join(remotes, "other")
	must(t, remotes, "init", "--bare", origin)
	must(t, remotes, "clone", origin, other)
	os.WriteFile(filepath.Join(other, "f"), []byte("1"), 0o644)
	must(t, other, "add", "f")
	must(t, other, "commit", "-m", "one")
	must(t, other, "push", "-u", "origin", "main")
	must(t, ws, "clone", origin, "app")
	must(t, ws, "clone", origin, "lib")
	os.WriteFile(filepath.Join(ws, "app", "f"), []byte("changed"), 0o644)
	must(t, ws, "init", "solo")
	os.WriteFile(filepath.Join(other, "f"), []byte("2"), 0o644)
	must(t, other, "commit", "-am", "two")
	must(t, other, "push")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.keys(tea.KeyEscape)
	d.screen("status", "±1", "never", "never fetched", "local", "f fetch")

	d.keys(tea.KeyHome, "f")
	d.screen("fetched app", "↓1 ±1", " now", "just now", "↓1 to pull", "1 changed", "Remotes  origin  "+origin)

	d.keys("A")
	d.screen("autofetch prompt", "Autofetch every: ")
	d.keys("15m", tea.KeyEnter)
	d.screen("autofetched lib", "Autofetch every 15m while browsing", "!never")
	d.keys(tea.KeyDown)
	d.screen("lib", "lib", "↓1 to pull", "clean")

	t.Setenv("SHELL", "sh")
	d.send(tea.WindowSizeMsg{Width: 200, Height: 16})
	ctrlTick := tea.KeyPressMsg{Code: '`', Mod: tea.ModCtrl}
	d.send(ctrlTick)
	d.screen("in the shell", "ctrl+` leaves the shell", "!q quit")
	d.send(ctrlTick)
	d.screen("out of the shell", "q quit", "!leaves the shell")
	d.keys(tea.KeyRight, tea.KeyRight, tea.KeyRight, tea.KeyTab, tea.KeyTab, tea.KeyTab, tea.KeyTab)
	d.screen("arrows and tab pass the shell", "!leaves the shell")
	d.shell.shells.closeAll()
}

func TestCommands(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "notes")
	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), root)
	d.keys(tea.KeyEscape)
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.screen("palette", "┏━ Commands ━", "type to search", "notes", "git init plain directory", "View", "!Repository")
	d.keys("init")
	d.screen("filtered", "git init plain directory", "!View")
	d.keys(tea.KeyEnter)
	d.screen("ran", "Run git init in")
	d.keys("n", "?")
	d.screen("reopened clear", "type to search", "git init plain directory", "View")
}

func TestReorder(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "a", "b", "c", "a/sub/.git")
	cfgPath := filepath.Join(t.TempDir(), "gitt.yaml")
	dir := func(n string) string { return filepath.Join(root, n) }
	cfg := repo.Config{}
	cfg.Put(repo.Workspace{Name: "work", Dirs: []string{dir("c"), dir("a"), dir("b")}, Nested: []string{filepath.Join(root, "a", "sub")}})
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}
	d := start(t, cfgPath, root)
	d.keys(tea.KeyDown, tea.KeyEnter)
	out := d.screen("user order", "┏━ work ━")
	if !(strings.Index(out, " c ") < strings.Index(out, " a ") && strings.Index(out, " a ") < strings.Index(out, "a/sub") && strings.Index(out, "a/sub") < strings.Index(out, " b ")) {
		t.Error("not in the order of dirs, nested after its holder")
	}

	d.keys(tea.KeyDown, "M")
	d.screen("move mode", "Moving a", "↕ a", "↕ a/sub", "esc puts back")
	d.keys(tea.KeyUp, "q")
	out = d.screen("moved up", "Moving a")
	if strings.Index(out, "↕ a ") > strings.Index(out, " c ") {
		t.Error("a not above c")
	}
	d.keys(tea.KeyEnter)
	d.screen("kept", "Order saved", "!↕")
	back, _ := repo.LoadConfig(cfgPath)
	if w, _ := back.Find("work"); !slices.Equal(w.Dirs, []string{dir("a"), dir("c"), dir("b")}) {
		t.Errorf("saved order %v", w.Dirs)
	}

	d.keys("M", tea.KeyDown, tea.KeyDown, tea.KeyEscape)
	d.screen("put back", "Order unchanged")
	back, _ = repo.LoadConfig(cfgPath)
	if w, _ := back.Find("work"); !slices.Equal(w.Dirs, []string{dir("a"), dir("c"), dir("b")}) {
		t.Errorf("order after esc %v", w.Dirs)
	}
}

func TestBranchPane(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	remotes, ws := t.TempDir(), t.TempDir()
	origin := filepath.Join(remotes, "origin.git")
	must(t, remotes, "init", "--bare", origin)
	must(t, ws, "clone", origin, "app")
	app := filepath.Join(ws, "app")
	commit := func(msg string) {
		os.WriteFile(filepath.Join(app, "f"), []byte(msg), 0o644)
		must(t, app, "add", "f")
		must(t, app, "commit", "-m", msg)
	}
	commit("start")
	must(t, app, "branch", "prod")
	commit("fix login")
	must(t, app, "branch", "dev")
	must(t, app, "switch", "-c", "spike")
	commit("try things")
	must(t, app, "switch", "main")
	must(t, app, "push", "origin", "main", "dev", "prod", "spike")
	must(t, app, "remote", "set-head", "origin", "main")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 16})
	d.keys(tea.KeyEscape)
	d.screen("three panes", "─ app · changes ─", "Clean", "Remotes")
	d.keys("b")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.screen("branches palette", "Branches", "Switch to branch", "Delete branch", "!Stage or unstage file")
	d.keys(tea.KeyEscape)
	d.screen("branches", "━ app · branches ━", "* main", "mainline", "dev", "✓", "prod", "1 missing", "spike", "+1")
	d.screen("mainline details", "main · checked out", "local and origin/main", "in sync", "this is it: origin/main",
		"History · L for all", "fix login · test", "start · test")
	d.keys(tea.KeyDown)
	d.screen("dev", "dev", "same as mainline", "comparing origin/dev")
	d.keys(tea.KeyDown)
	d.screen("prod", "1 mainline commit missing", "Missing from prod (1)", "fix login · test")
	d.keys(tea.KeyDown)
	d.screen("spike", "has all of mainline", "Only on spike (1)", "try things")
	d.keys("L")
	d.screen("history of a branch", "app · history of spike", "try things", "fix login", "start")
	d.keys(tea.KeyEscape, "b")
	d.keys(tea.KeyRight)
	d.screen("into details", "┏━ Details ━")
	d.keys(tea.KeyLeft, tea.KeyLeft)
	d.screen("back to repo", "Remotes  origin")

	d.send(tea.WindowSizeMsg{Width: 100, Height: 16})
	d.keys(tea.KeyEnter)
	d.screen("two panes", "━ app · branches ━", "!Remotes")
}

func TestChangesPane(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	ws := t.TempDir()
	app := filepath.Join(ws, "app")
	must(t, ws, "init", "app")
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("one\ntwo\n"), 0o644)
	must(t, app, "add", "a.txt")
	must(t, app, "commit", "-m", "start")
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("one\nTWO\n"), 0o644)
	os.WriteFile(filepath.Join(app, "b.txt"), []byte("new\n"), 0o644)
	os.WriteFile(filepath.Join(app, "c.txt"), []byte("staged\n"), 0o644)
	must(t, app, "add", "c.txt")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape, tea.KeyRight)
	d.screen("changes", "━ app · changes ━", "Staged (1)", "c.txt", "added", "Unstaged (1)", "a.txt", "modified",
		"Untracked (1)", "b.txt", "new", "Staged · added", "   1▎ staged")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.screen("changes palette", "Changes", "Stage all", "Diff", "Next change", "!Switch to branch", "!Delete branch")
	d.keys(tea.KeyEscape)
	d.keys(tea.KeyDown)
	d.screen("unstaged diff", "Unstaged · modified", "   1  one", "    ▎ two", "   2▎ TWO")
	d.keys("v")
	d.screen("hunks", "changes only", "2▎ TWO")
	d.keys("v")
	d.screen("unified", "git's +/- lines", "-two", "+TWO", "!2▎ TWO")
	d.keys("v")
	d.screen("whole again", "whole file", "2▎ TWO")
	d.keys(tea.KeyDown)
	d.screen("new file", "Untracked · new", "   1▎ new")
	d.keys(tea.KeyDown, tea.KeyUp, tea.KeyUp, tea.KeyUp)
	d.screen("top stays on a file", "Staged · added")

	// Discard asks and says what goes; n keeps it, y throws it away.
	d.keys(tea.KeyDown, "d")
	d.screen("discard asked", "Discard the unstaged changes to a.txt (staged ones stay)? Cannot be undone.")
	d.keys("n")
	d.screen("kept", "a.txt", "modified")
	d.keys("d", "y")
	d.screen("discarded", "!Unstaged (")
	if b, _ := os.ReadFile(filepath.Join(app, "a.txt")); string(b) != "one\ntwo\n" {
		t.Errorf("a.txt after discard: %q", b)
	}
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("one\nTWO\n"), 0o644)
	d.send(tea.FocusMsg{})
	d.keys(tea.KeyHome)

	d.keys(tea.KeySpace)
	d.screen("unstaged c", "!Staged (", "Unstaged (1)", "Untracked (2)")
	d.keys("C")
	d.screen("nothing staged", "Nothing staged")
	d.keys("+")
	d.screen("all staged", "Staged (3)", "!Unstaged", "!Untracked")
	d.keys("C")
	d.screen("editor", "Commit to main · 3 staged", "ctrl+enter commits")
	d.keys("Three files")
	d.keys(tea.KeyEscape)
	d.screen("draft kept", "!Commit to main")
	d.keys("C")
	d.screen("draft back", "Three files")
	d.screen("fields", "Message", "Description", "optional: why")
	d.keys(tea.KeyEnter, "Body.")
	d.screen("in description", "Body.")
	d.keys(tea.KeyUp, " now")
	d.keys(tea.KeyTab, tea.KeyEnter, "Second line.")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	d.screen("committed", "Three files now", "Clean")
	if out, _ := repo.Git(context.Background(), app, "log", "-1", "--format=%B"); out != "Three files now\n\nBody.\nSecond line." {
		t.Errorf("commit message %q", out)
	}

	os.WriteFile(filepath.Join(app, "d.txt"), nil, 0o644)
	d.send(tea.FocusMsg{})
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("stage all", tea.KeyEnter)
	d.screen("staged from palette", "┏━ app · changes ━", "Staged (1)")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("amend", tea.KeyEnter)
	d.screen("amend editor", "Amend last commit on main · 1 more staged", "Three files now", "Body.")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("amended", "Clean")
	if out, _ := repo.Git(context.Background(), app, "show", "--stat", "--format=%s", "HEAD"); !strings.Contains(out, "d.txt") || strings.Count(out, "Three files now") != 1 {
		t.Errorf("amended commit:\n%s", out)
	}
	if out, _ := repo.Git(context.Background(), app, "rev-list", "--count", "HEAD"); out != "2" {
		t.Errorf("%s commits after amend, want 2", out)
	}

	d.keys("L")
	d.screen("history", "━ app · history of main ━", "Three files now", "start", "Author   test", "Body.", "d.txt")
	d.keys(tea.KeyDown)
	d.screen("older commit", "start", "a.txt | 2 ++", "+one")
}

func TestBranchOps(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	remotes, ws := t.TempDir(), t.TempDir()
	origin := filepath.Join(remotes, "origin.git")
	must(t, remotes, "init", "--bare", origin)
	must(t, ws, "clone", origin, "app")
	app := filepath.Join(ws, "app")
	commit := func(msg string) {
		os.WriteFile(filepath.Join(app, "f"), []byte(msg), 0o644)
		must(t, app, "add", "f")
		must(t, app, "commit", "-m", msg)
	}
	commit("start")
	must(t, app, "push", "-u", "origin", "main")
	must(t, app, "remote", "set-head", "origin", "main")
	must(t, app, "branch", "done")
	must(t, app, "switch", "-c", "wip")
	commit("unfinished")
	must(t, app, "switch", "-c", "old", "main")
	must(t, app, "push", "origin", "old")
	must(t, app, "switch", "main")
	must(t, app, "branch", "-D", "old")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape, "b")
	pick := func(name string) {
		t.Helper()
		d.keys(tea.KeyHome)
		for range 10 {
			if x, _ := d.shell.branches.Selected(); x.Name == name {
				return
			}
			d.keys(tea.KeyDown)
		}
		t.Fatalf("no branch %s", name)
	}
	gone := func(ref string) bool {
		_, err := repo.Git(context.Background(), app, "rev-parse", "--verify", "--quiet", ref)
		return err != nil
	}

	pick("main")
	d.keys("d")
	d.screen("mainline kept", "is the mainline")
	pick("done")
	d.keys("d")
	d.screen("merged deleted at once", "Deleted done", "!Delete anyway")
	if !gone("refs/heads/done") {
		t.Error("done still there")
	}
	pick("wip")
	d.keys("d")
	d.screen("unmerged warns", "wip has 1 commit not on origin/main. Delete anyway?")
	d.keys("y")
	if !gone("refs/heads/wip") {
		t.Error("wip still there after yes")
	}
	pick("old")
	d.keys("d")
	d.screen("remote refused", "gitt does not delete remote branches", "!Delete")
	if gone("refs/remotes/origin/old") {
		t.Error("origin/old deleted")
	}

	pick("main")
	d.keys("n")
	d.screen("new branch prompt", "New branch from origin/main: ")
	d.keys("feature", tea.KeyEnter)
	d.screen("created", "Created and switched to feature", "* feature")
	commit("feature work")
	d.keys("P")
	d.screen("pushed", "Pushed feature to origin/feature, now its upstream")
	if gone("refs/remotes/origin/feature") {
		t.Error("feature not pushed")
	}
	pick("main")
	d.keys(tea.KeySpace)
	d.screen("switched", "Switched to main", "* main")
	d.keys("p")
	d.screen("pulled", "Pulled app")
	d.keys("f")
	d.screen("fetched", "Fetched app")
	d.keys("r")
	d.screen("refreshed", "Fetched app")

	must(t, app, "branch", "merged-a")
	must(t, app, "branch", "merged-b")
	must(t, app, "branch", "dev-local")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("protected", tea.KeyEnter)
	d.send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	d.keys("dev-local", tea.KeyEnter)
	d.keys("D")
	d.screen("clean asks", "Delete merged branches?", "[x] merged-a", "[x] merged-b", "!dev-local", "2 merged branches")
	d.keys(tea.KeyDown, tea.KeySpace, tea.KeyEnter)
	d.screen("cleaned", "Deleted 1 merged branch in 1 repo")
	if !gone("refs/heads/merged-a") || gone("refs/heads/merged-b") || gone("refs/heads/dev-local") {
		t.Error("clean deleted the wrong branches")
	}
	must(t, app, "branch", "-D", "merged-b")

	pick("main")
	d.keys(tea.KeySpace)
	commit("straight on main")
	d.send(tea.FocusMsg{})
	d.keys("P")
	d.screen("mainline asks", "main is the mainline of app. Push to it anyway?")
	d.keys("n")
	d.screen("not pushed", "Cancelled")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("protected", tea.KeyEnter)
	d.send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	d.keys("dev, test", tea.KeyEnter)
	d.screen("protected set", "Protected: dev, test, and each repo's mainline")
	must(t, app, "switch", "-c", "dev")
	d.send(tea.FocusMsg{})
	d.keys("P")
	d.screen("protected asks", "dev is protected in this workspace. Push to it anyway?")
	d.keys("y")
	d.screen("pushed after yes", "Pushed dev")
	if gone("refs/remotes/origin/dev") {
		t.Error("dev not pushed after yes")
	}
	must(t, app, "switch", "main")
	must(t, app, "reset", "-q", "--hard", "origin/main")

	must(t, app, "switch", "-c", "tracks-main", "--track", "origin/main")
	commit("on a branch tracking main")
	d.send(tea.FocusMsg{})
	d.keys("P")
	d.screen("pushed to own name", "Pushed tracks-main to origin/tracks-main, now its upstream")
}

func TestFilesPane(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	ws := t.TempDir()
	app := filepath.Join(ws, "app")
	must(t, ws, "init", "app")
	write := func(rel, body string) {
		p := filepath.Join(app, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	write(".gitignore", "build/\n*.log\n")
	write("README", "hello\nworld\n")
	write("src/main.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	must(t, app, "add", ".")
	must(t, app, "commit", "-m", "start")
	write("src/main.go", "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n")
	write("src/new.go", "package main\n")
	write("build/out/bin", "x")
	write("debug.log", "")
	os.MkdirAll(filepath.Join(ws, "notes"), 0o755)
	os.WriteFile(filepath.Join(ws, "notes", "todo.txt"), []byte("buy milk\n"), 0o644)

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 22})
	d.keys(tea.KeyEscape, "F")
	d.screen("tree", "━ app · files ━", "▸ build/", "ignored", "▸ src/", "•", ".gitignore", "README", "debug.log", "!.git/")
	d.keys(tea.KeyDown, tea.KeyRight)
	d.screen("src open", "▾ src/", "main.go", "modified", "new.go", "new")
	d.keys(tea.KeyRight)
	d.screen("into src", "src/main.go", "modified", "    ▎     println(\"hi\")", "   4▎     println(\"hello\")", "   3  func main() {")
	d.keys(tea.KeyLeft)
	d.screen("back to src", "folder with changes inside")
	d.keys(tea.KeyLeft)
	d.screen("src closed", "▸ src/", "!main.go")
	d.keys(tea.KeySpace)
	d.screen("space opens", "▾ src/", "main.go")
	d.keys(tea.KeySpace)
	d.screen("space closes", "▸ src/", "!main.go")
	d.keys(tea.KeyEnd)
	d.screen("readme", "README", "unchanged", "   1  hello", "   2  world")

	d.keys(tea.KeyEscape, tea.KeyDown)
	d.screen("plain folder", "─ notes · files ─", "todo.txt")
	d.keys("F", tea.KeyDown)
	d.screen("plain file", "todo.txt", "   1  buy milk", "!unchanged")
}

func TestBranchColumns(t *testing.T) {
	s := &Shell{}
	s.br = repo.Branches{Remote: "origin", Main: "origin/main"}
	s.branches = newBranchList(s)
	list := []repo.Branch{
		{Name: "a", Ref: "origin/a", Remote: true, Missing: 5},
		{Name: "b", Ref: "origin/b", Remote: true, Missing: 123, Extra: 1000},
	}
	s.branches.SetItems(list, nil)
	for _, x := range list {
		for i, c := range s.branchCols(x) {
			s.brWidths[i] = max(s.brWidths[i], len([]rune(ansi.Strip(c))))
		}
	}
	a := ansi.Strip(s.branches.Row(list[0], 60))
	b := ansi.Strip(s.branches.Row(list[1], 60))
	if strings.Index(a, "missing") != strings.Index(b, "missing") || len([]rune(a)) != len([]rune(b)) {
		t.Errorf("misaligned:\n%s\n%s", a, b)
	}
}

func TestMergeRebase(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	ws := t.TempDir()
	app := filepath.Join(ws, "app")
	must(t, ws, "init", "app")
	commit := func(text string) {
		os.WriteFile(filepath.Join(app, "f"), []byte(text+"\n"), 0o644)
		must(t, app, "add", "f")
		must(t, app, "commit", "-m", text)
	}
	commit("base")
	must(t, app, "switch", "-c", "feature")
	commit("feature")
	must(t, app, "switch", "main")
	commit("main")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape, "b")
	pick := func(name string) {
		t.Helper()
		d.keys(tea.KeyHome)
		for range 10 {
			if x, _ := d.shell.branches.Selected(); x.Name == name {
				return
			}
			d.keys(tea.KeyDown)
		}
		t.Fatalf("no branch %s", name)
	}

	pick("main")
	d.keys("m")
	d.screen("own branch refused", "main is checked out")
	pick("feature")
	d.keys("m")
	d.screen("asks", "Merge feature into main?")
	d.keys("y")
	d.screen("stopped", "Merging into main stopped at 1 conflict", "merging into main")
	d.keys(">")
	d.screen("continue refused while conflicted", "1 conflict left")
	d.keys("<")
	d.screen("abort asks", "Abort the merge?")
	d.keys("y")
	d.screen("aborted", "Aborted the merge", "!merging into main")
	if st, _ := repo.ReadStatus(context.Background(), app); st.Doing != "" || st.Files != 0 {
		t.Fatalf("after abort: %+v", st)
	}

	d.keys("m", "y")
	os.WriteFile(filepath.Join(app, "f"), []byte("both\n"), 0o644)
	must(t, app, "add", "f")
	d.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
	d.keys(">")
	d.screen("finished", "Finished the merge in app")
	if msg, _ := repo.Git(context.Background(), app, "log", "-1", "--format=%s"); msg != "Merge branch 'feature'" {
		t.Errorf("last commit %q", msg)
	}

	must(t, app, "switch", "feature")
	os.WriteFile(filepath.Join(app, "g"), []byte("g\n"), 0o644)
	must(t, app, "add", "g")
	must(t, app, "commit", "-m", "feature 2")
	d.keys("r")
	pick("main")
	d.keys("R")
	d.screen("rebase asks", "Rebase feature onto main?", "!force push")
	d.keys("y")
	d.screen("rebased", "Rebased feature onto main")
	if n, _ := repo.Git(context.Background(), app, "rev-list", "--count", "main..feature"); n != "1" {
		t.Errorf("%s commits on main, want 1", n)
	}

	// The repository's own menu: a right click on it in the list; rebase
	// and merge ask which branch.
	d.send(tea.MouseClickMsg{X: 3, Y: 1, Button: tea.MouseRight})
	d.screen("repo menu", "Push", "Pull (fast-forward only)", "Rebase feature onto…", "Merge into feature…", "Exclude or include")
	for range 20 {
		if it, _ := d.shell.popup.Menu.Selected(); it.Label == "Merge into feature…" {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys(tea.KeyEnter)
	d.screen("merge asks which", "Merge into feature ", "main", "mainline")
	d.keys("main", tea.KeyEnter)
	d.screen("merge picked", "Merge main into feature?")
	d.keys("y")
	d.screen("merged", "feature already has everything in main")
}

func TestResolveConflicts(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	ws := t.TempDir()
	app := filepath.Join(ws, "app")
	must(t, ws, "init", "app")
	f := filepath.Join(app, "f.go")
	write := func(name, text string) { os.WriteFile(filepath.Join(app, name), []byte(text), 0o644) }
	lines := func(a, b string) string {
		return "package f\n\n// " + a + "\nvar a = 1\n\nfunc x() {}\nfunc y() {}\nfunc z() {}\n\n// " + b + "\nvar b = 2\n"
	}
	write("f.go", lines("base a", "base b"))
	write("gone", "g\n")
	must(t, app, "add", ".")
	must(t, app, "commit", "-m", "base")
	must(t, app, "switch", "-c", "feature")
	write("f.go", lines("feature a", "feature b"))
	write("gone", "changed\n")
	must(t, app, "commit", "-am", "feature")
	must(t, app, "switch", "main")
	write("f.go", lines("main a", "main b"))
	must(t, app, "rm", "-q", "gone")
	must(t, app, "commit", "-am", "main")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 30})
	d.keys(tea.KeyEscape, "b")
	d.keys(tea.KeyHome)
	for range 5 {
		if x, _ := d.shell.branches.Selected(); x.Name == "feature" {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys("m", "y")
	d.screen("stopped", "stopped at 2 conflicts")
	d.keys("c")
	d.keys(tea.KeyHome)
	pick := func(name string) {
		t.Helper()
		for range 6 {
			if r, ok := d.shell.changes.Selected(); ok && r.header == "" && r.c.Path == name {
				return
			}
			d.keys(tea.KeyDown)
		}
		t.Fatalf("no change %s", name)
	}
	pick("f.go")
	d.screen("conflict view", "Conflicted · both changed", "1 HEAD · yours, main", "2 feature · merged in", "// main a", "// feature b", "end of conflict")

	d.keys("]", "]", "2")
	d.screen("second kept", "Conflict 2 of 2: kept the second side; 1 left")
	b, _ := os.ReadFile(f)
	if !strings.Contains(string(b), "// feature b") || strings.Contains(string(b), "// main b") || !strings.Contains(string(b), "<<<<<<< HEAD") {
		t.Fatalf("after 2 on the second block:\n%s", b)
	}
	d.keys("3")
	d.screen("both kept", "no conflict left in f.go, staged as resolved")
	b, _ = os.ReadFile(f)
	if strings.Contains(string(b), "<<<<<<<") || !strings.Contains(string(b), "// main a\n// feature a\n") {
		t.Fatalf("after 3:\n%s", b)
	}

	pick("gone")
	d.screen("no markers", "deleted on the first side", "No conflict markers")
	d.keys("3")
	d.screen("both refused", "only be kept block by block")
	d.keys("2")
	d.screen("asks", "Take the second (merged in) side's version")
	d.keys("y")
	d.screen("taken", "gone: took the second side's version")
	if b, _ := os.ReadFile(filepath.Join(app, "gone")); string(b) != "changed\n" {
		t.Errorf("gone is %q", b)
	}
	d.keys(">")
	d.screen("finished", "Finished the merge in app")
}

func TestRepoCommits(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	remotes, ws := t.TempDir(), t.TempDir()
	origin, other := filepath.Join(remotes, "origin.git"), filepath.Join(remotes, "other")
	must(t, remotes, "init", "--bare", origin)
	must(t, ws, "clone", origin, "app")
	app := filepath.Join(ws, "app")
	must(t, app, "commit", "--allow-empty", "-m", "first")
	must(t, app, "push", "-u", "origin", "main")
	must(t, remotes, "clone", origin, other)
	// Changes, not empty commits: two empty ones count as the same change,
	// cherry-picks of each other, and are left out of both lists.
	os.WriteFile(filepath.Join(other, "theirs"), []byte("1"), 0o644)
	must(t, other, "add", "theirs")
	must(t, other, "commit", "-m", "theirs to pull")
	must(t, other, "push")
	os.WriteFile(filepath.Join(app, "mine"), []byte("1"), 0o644)
	must(t, app, "add", "mine")
	must(t, app, "commit", "-m", "mine to push")
	must(t, app, "fetch")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 30})
	d.keys(tea.KeyEscape)
	d.screen("repo details", "Incoming from origin/main (1) · p pulls", "theirs to pull",
		"Outgoing to origin/main (1) · P pushes", "History of main · L for all", "mine to push", "first")
}

func TestShellPane(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("SHELL", "/bin/sh")
	ws := t.TempDir()
	must(t, ws, "init", "app")
	os.WriteFile(filepath.Join(ws, "app", "marker-file"), nil, 0o644)

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	defer d.shell.shells.closeAll()
	d.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	d.keys(tea.KeyEscape)
	d.screen("pane there from the start", "No shell in app yet: Ctrl+` starts one")
	toggle := func() { d.send(tea.KeyPressMsg{Code: '`', Mod: tea.ModCtrl}) }
	// The shell writes into its screen from its own goroutine, so the view
	// shows its output without the redraw messages the driver drops.
	waitFor := func(step, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(ansi.Strip(d.m.View().Content), want) {
			if time.Now().After(deadline) {
				d.screen(step)
				t.Fatalf("%s: no %q", step, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	toggle()
	if d.shell.shells.terms[filepath.Join(ws, "app")] == nil {
		t.Fatal("no shell started")
	}
	d.screen("opened", "Shell · app")
	d.keys("ls; echo q-$((1+1))")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor("ran in the repo", "q-2")
	d.screen("output", "marker-file")
	if got := d.shell.lastPane; got != "entries" {
		t.Errorf("lastPane %q", got)
	}
	// Keys gitt would take go to the shell while it is focused.
	d.keys("q")
	d.screen("q typed, not quit", "Shell · app")
	d.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	toggle()
	d.keys("c")
	d.screen("back in gitt: c is the changes view", "app · changes")
	toggle()
	d.keys("echo again-$((2+2))")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor("same shell again", "again-4")
	d.screen("one shell, output kept", "q-2", "again-4")
	toggle()
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("close this")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	d.screen("closed", "No shell in app yet")
	if len(d.shell.shells.terms) != 0 {
		t.Error("shell still kept after closing")
	}
}

func TestForceStashHistory(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	remotes, ws := t.TempDir(), t.TempDir()
	origin, other := filepath.Join(remotes, "origin.git"), filepath.Join(remotes, "other")
	must(t, remotes, "init", "--bare", origin)
	must(t, ws, "clone", origin, "app")
	app := filepath.Join(ws, "app")
	file := func(dir, name, text, msg string) {
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		must(t, dir, "add", name)
		must(t, dir, "commit", "-m", msg)
	}
	file(app, "f", "1\n", "start")
	must(t, app, "push", "-u", "origin", "main")
	must(t, app, "switch", "-c", "feature")
	file(app, "g", "g\n", "feature work")
	must(t, app, "push", "-u", "origin", "feature")
	must(t, remotes, "clone", origin, other)
	file(other, "h", "h\n", "main moves")
	must(t, other, "push")
	must(t, app, "fetch")
	must(t, app, "rebase", "origin/main")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 160, Height: 24})
	d.keys(tea.KeyEscape)

	// P on a rebased branch: diverged, so it offers the force push.
	d.keys("P")
	d.screen("asks to force", "feature and origin/feature have diverged (↑2 ↓1), as after a rebase or reset. Force push, replacing the 1 commit only on origin/feature?")
	d.keys("y")
	d.screen("forced", "Force pushed feature over origin/feature")
	if n, _ := repo.Count(context.Background(), app, "origin/feature..feature"); n != 0 {
		t.Errorf("%d commits not pushed", n)
	}

	// Stashes: two, apply the older, drop it, pop the other.
	os.WriteFile(filepath.Join(app, "f"), []byte("wip one\n"), 0o644)
	must(t, app, "stash", "push", "-m", "first wip")
	os.WriteFile(filepath.Join(app, "g"), []byte("wip two\n"), 0o644)
	must(t, app, "stash", "push", "-m", "second wip")
	d.keys("S")
	d.screen("stashes", "app · stashes", "stash@{0} On feature: second wip", "stash@{1} On feature: first wip", "+wip two")
	d.keys(tea.KeyDown, " ")
	d.screen("applied", "Applied stash@{1}; it stays in the stash")
	if b, _ := os.ReadFile(filepath.Join(app, "f")); string(b) != "wip one\n" {
		t.Errorf("f is %q", b)
	}
	d.keys("d")
	d.screen("drop asks", "Drop stash@{1} (On feature: first wip)? Its changes are gone.")
	d.keys("y")
	d.screen("dropped", "Dropped stash@{1}", "!first wip")
	must(t, app, "checkout", "--", "f")
	d.keys(tea.KeyHome, "p")
	d.screen("popped", "Popped stash@{0}", "Nothing stashed")
	must(t, app, "stash", "push", "-m", "keep aside")

	// History: revert the top commit, then reset it and its revert away.
	d.keys(tea.KeyEscape, "L")
	d.keys(tea.KeyHome)
	d.keys("p")
	d.screen("pick of own commit refused", "is already on feature")
	d.keys("u")
	d.screen("revert asks", "Revert", "“feature work”? A new commit on feature undoes its change.")
	d.keys("y")
	d.screen("reverted", "Reverted")
	if _, err := os.Stat(filepath.Join(app, "g")); !os.IsNotExist(err) {
		t.Error("g still there after the revert")
	}
	d.keys(tea.KeyHome)
	for range 2 {
		d.keys(tea.KeyDown)
	}
	d.keys("x")
	d.screen("reset asks", "Reset feature to", ", −2 commits, 1 pushed: s soft keeps staged · m mixed keeps as changes · h hard discards · any other key cancels")
	d.keys("h")
	d.screen("reset", "(hard)")
	if msg, _ := repo.Git(context.Background(), app, "log", "-1", "--format=%s"); msg != "main moves" {
		t.Errorf("HEAD is %q after the reset", msg)
	}
}

func TestRepoListShortcutsResetAndLocalUnpushed(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	must(t, root, "init", "--bare", bare)
	ws := filepath.Join(root, "ws")
	app := filepath.Join(ws, "app")
	other := filepath.Join(ws, "other")
	os.MkdirAll(app, 0o755)
	os.MkdirAll(other, 0o755)
	must(t, app, "init")
	must(t, app, "remote", "add", "origin", bare)
	commit := func(dir, file, body, msg string) {
		os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644)
		must(t, dir, "add", file)
		must(t, dir, "commit", "-m", msg)
	}
	commit(app, "a.txt", "v1\n", "initial")
	must(t, app, "push", "-u", "origin", "main")
	// Add a diverged branch with a cherry-pick to exercise background refinement.
	must(t, app, "branch", "release")
	commit(app, "b.txt", "fix b\n", "fix b")
	commit(app, "c.txt", "fix c\n", "fix c")
	must(t, app, "push", "origin", "main")
	must(t, app, "switch", "release")
	must(t, app, "cherry-pick", "-x", "main~1")
	commit(app, "r.txt", "rel only\n", "rel only")
	must(t, app, "push", "origin", "release")
	must(t, app, "switch", "main")

	must(t, other, "init")
	commit(other, "o.txt", "o\n", "other init")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape)
	d.screen("ready in entries", "┏━ Browse", "app", "main")

	// (c) + / - / C and Ctrl+P repo functions work right from the repo list,
	// and closing Commit returns focus to the repo list.
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("v2\n"), 0o644)
	d.send(tea.FocusMsg{})
	d.screen("dirty in repo list", "±1")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.screen("entries palette has stage & reset", "Stage all", "Unstage all", "Discard every change", "Reset main to…")
	d.keys(tea.KeyEscape)
	d.keys("+")
	d.screen("staged all from entries", "Staged all in app", "Staged (1)")
	d.keys("C")
	d.screen("commit from entries", "Commit to main · 1 staged")
	d.keys("accidental on main")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("committed and still focused in entries", "┏━ Browse", "↑1")

	// (b) Reset via Ctrl+P from repo list shows commits with origin/main visible.
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("reset main", tea.KeyEnter)
	d.screen("reset commit picker", "Reset main to", "accidental on main", "origin/main")
	d.keys(tea.KeyDown, tea.KeyEnter)
	d.screen("reset confirms", "Reset main to", "−1 commit", "s soft", "m mixed", "h hard")
	d.keys("h")
	d.screen("reset done", "Reset main to", "(hard)")
	if msg, _ := repo.Git(context.Background(), app, "log", "-1", "--format=%s"); msg != "fix c" {
		t.Errorf("HEAD after reset is %q, want fix c", msg)
	}

	// (d) Local-only branch with commits shows ↑N* in repo list and Unpushed in details.
	must(t, app, "switch", "--no-track", "-c", "local-wip", "origin/main")
	commit(app, "w.txt", "wip1\n", "wip one")
	commit(app, "w.txt", "wip2\n", "wip two")
	d.send(tea.FocusMsg{})
	d.screen("local unpushed indicator", "local-wip", "↑2*", "no upstream · ↑2 not pushed", "Unpushed (no upstream) (2)", "wip two")

	// (a) Branches pane loads fast, refines cherry-picks in background, and caches per repo.
	d.keys("b")
	d.screen("branches refined", "release", "1 missing", "+1")
	if !d.shell.brRefined[app] {
		t.Errorf("expected brRefined[%s] to be true", app)
	}
	d.keys(tea.KeyEscape, tea.KeyDown)
	d.screen("other repo branches", "other · branches")
	d.keys(tea.KeyUp)
	if d.shell.brPath != app {
		t.Errorf("expected cached branches for %s, got %s", app, d.shell.brPath)
	}
}

func TestWorktreesInGitt(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	wtsDir := filepath.Join(root, "wts")
	api := filepath.Join(ws, "api")
	web := filepath.Join(ws, "web")
	bareAPI := filepath.Join(root, "api.git")
	bareWeb := filepath.Join(root, "web.git")
	os.MkdirAll(api, 0o755)
	os.MkdirAll(web, 0o755)
	os.MkdirAll(wtsDir, 0o755)
	must(t, root, "init", "--bare", bareAPI)
	must(t, root, "init", "--bare", bareWeb)

	initRepo := func(dir, bare string) {
		must(t, dir, "init")
		must(t, dir, "remote", "add", "origin", bare)
		os.WriteFile(filepath.Join(dir, "main.txt"), []byte("base\n"), 0o644)
		must(t, dir, "add", "main.txt")
		must(t, dir, "commit", "-m", "init")
		must(t, dir, "push", "-u", "origin", "main")
	}
	initRepo(api, bareAPI)
	initRepo(web, bareWeb)

	// Two worktrees on api (feat-auth + agent-b) and one matching worktree on web (feat-auth).
	apiAuth := filepath.Join(wtsDir, "api-feat-auth")
	apiB := filepath.Join(wtsDir, "api-agent-b")
	webAuth := filepath.Join(wtsDir, "web-feat-auth")
	must(t, api, "worktree", "add", "-b", "feat-auth", apiAuth)
	must(t, api, "worktree", "add", "-b", "agent-b", apiB)
	must(t, web, "worktree", "add", "-b", "feat-auth", webAuth)

	// Commit + dirty file in api's feat-auth worktree; dirty file in web's feat-auth.
	os.WriteFile(filepath.Join(apiAuth, "auth.go"), []byte("package auth\n"), 0o644)
	must(t, apiAuth, "add", "auth.go")
	must(t, apiAuth, "commit", "-m", "add auth")
	os.WriteFile(filepath.Join(apiAuth, "wip.go"), []byte("package auth\n"), 0o644)
	os.WriteFile(filepath.Join(webAuth, "login.ts"), []byte("export {}\n"), 0o644)

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 22})
	d.keys(tea.KeyEscape)

	// Linked worktrees appear indented under their parent repos with wt, ↑1*, ±1.
	d.screen("worktrees listed", "api", "↳ api-feat-auth", "↳ api-agent-b", "web", "↳ web-feat-auth", "↑1*", "±1", "3 worktrees")

	// Arrow onto api's feat-auth worktree: details show linked parent, unpushed commit, and changes.
	for range 5 {
		if e, ok := d.shell.list.Selected(); ok && e.Path == filepath.Clean(apiAuth) {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.screen("worktree selected", "linked to api", "wip.go", "Unpushed (no upstream) (1)", "add auth")

	// Workspace-wide worktree filter narrows to feat-auth across both repos.
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("worktree filter", tea.KeyEnter)
	d.screen("filter menu", "Worktrees", "feat-auth", "2 repos", "agent-b", "1 repo")
	d.keys(tea.KeyEnter) // feat-auth is first (2 repos > 1 repo)
	d.screen("filtered to feat-auth", "Worktree filter: feat-auth", "api ↳ api-feat-auth", "web ↳ web-feat-auth", "!api-agent-b")

	// Clear filter back to full list.
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("worktree filter", tea.KeyEnter)
	d.screen("clear option", "Show all (clear worktree filter)")
	d.keys(tea.KeyEnter)
	d.screen("filter cleared", "Worktree filter cleared", "↳ api-agent-b")

	// Removing a dirty worktree warns about uncommitted changes and removes it on y.
	for range 6 {
		if e, ok := d.shell.list.Selected(); ok && e.Path == filepath.Clean(apiAuth) {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys("d")
	d.screen("dirty remove asks", "Remove worktree feat-auth with 1 uncommitted file?")
	d.keys("y")
	d.screen("worktree removed", "Removed worktree feat-auth", "!↳ api-feat-auth", "↳ api-agent-b")

	// Save and delete a workspace via Ctrl+P.
	d.keys("s", tea.KeyEnter)
	d.screen("saved workspace", "Saved ws")
	d.send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	d.keys("delete workspace", tea.KeyEnter)
	d.screen("delete workspace menu", "Delete workspace", "ws")
	d.keys(tea.KeyEnter)
	d.screen("delete workspace confirms", "Delete workspace ws? (nothing is deleted on disk)")
	d.keys("y")
	d.screen("workspace deleted", "Deleted workspace ws", "Browse")
	if _, ok := d.shell.cfg.Find("ws"); ok {
		t.Error("ws still in config after delete")
	}
}

func TestRebaseContinueWithMessage(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	app := filepath.Join(root, "app")
	os.MkdirAll(app, 0o755)
	must(t, app, "init")
	write := func(name, body, msg string) {
		os.WriteFile(filepath.Join(app, name), []byte(body), 0o644)
		must(t, app, "add", name)
		must(t, app, "commit", "-m", msg)
	}
	write("f", "base\n", "base")
	must(t, app, "switch", "-c", "feature")
	write("f", "feat-one\n", "feat conflicting commit")
	write("g", "second\n", "feat second commit")
	must(t, app, "switch", "main")
	write("f", "main-one\n", "main conflicting commit")
	must(t, app, "switch", "feature")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), root)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape)
	d.keys("b")
	for range 5 {
		if x, ok := d.shell.branches.Selected(); ok && x.Name == "main" {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys("R", "y")
	d.screen("rebase stopped", "Rebasing feature (1/2) stopped at 1 conflict")
	d.keys(tea.KeyEscape)
	d.screen("stopped details show commit msg", "rebasing feature (1/2)", "feat conflicting commit")

	// Resolve conflict in changes pane, then press C: commit box pre-fills the conflicting commit's message.
	d.keys("c")
	d.screen("conflicted file", "Conflicted (1)", "1 HEAD")
	d.keys("2")
	d.screen("resolved hint", "staged as resolved · > continues, C edits & continues")
	d.keys("C")
	d.screen("continue commit box prefilled", "Continue rebasing feature (1/2)", "feat conflicting commit", "ctrl+enter continues")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("rebase finished", "Finished the rebase in app")

	out, _ := repo.Git(context.Background(), app, "log", "-2", "--format=%s")
	if out != "feat second commit\nfeat conflicting commit" {
		t.Errorf("log after continue = %q", out)
	}
}

func TestStashPopConflict(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	app := filepath.Join(root, "app")
	os.MkdirAll(app, 0o755)
	must(t, app, "init")
	os.WriteFile(filepath.Join(app, "f"), []byte("base\n"), 0o644)
	must(t, app, "add", "f")
	must(t, app, "commit", "-m", "base")

	// Stash an edit, commit a conflicting edit on main, then pop in gitt.
	os.WriteFile(filepath.Join(app, "f"), []byte("stashed\n"), 0o644)
	must(t, app, "stash", "push")
	os.WriteFile(filepath.Join(app, "f"), []byte("pulled\n"), 0o644)
	must(t, app, "add", "f")
	must(t, app, "commit", "-m", "pulled")

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), root)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape)
	// Switch middle pane to branches first to verify stash pop conflict flips it to changes.
	d.keys("b", tea.KeyEscape)
	d.keys("Z")
	d.screen("stash pop conflict", "Stash pop hit 1 conflict (stash kept)", "app · changes", "Conflicted (1)", "main               !1 ±1")

	// Pressing n refuses immediately without opening the branch name prompt.
	d.keys("n")
	d.screen("new branch refused upfront", "Cannot create a branch with 1 conflict", "!New branch from")
}
