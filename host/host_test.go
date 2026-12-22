package host

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, err := LoadConfig(missing)
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if len(cfg.Tools) != 0 || len(cfg.Layouts) != 0 {
		t.Fatalf("expected empty config, got %+v", cfg)
	}

	path := filepath.Join(t.TempDir(), "nested", "tuitui.yaml")
	want := Config{
		Leader:     "ctrl+b",
		DimOpacity: 45,
		Dirs: []ToolDir{{
			Path:  `C:\work\bin`,
			Group: "work",
		}},
		Tools: []Tool{{
			ID:          "work-app",
			Name:        "Work App",
			Description: "Internal tool",
			Path:        `C:\work\app.exe`,
			Args:        []string{"--prod"},
			Dir:         `C:\work`,
			Group:       "work",
			Keys:        "ctrl+p palette",
		}},
		Layouts: []Layout{{
			Name:        "morning",
			Description: "Daily setup",
			Tabs: []Tab{{
				Title: "main",
				Root: &PaneSpec{
					Split: "row",
					Ratio: 0.4,
					First: &PaneSpec{Tool: "gitt"},
					Second: &PaneSpec{
						Split:  "column",
						Ratio:  0.6,
						First:  &PaneSpec{Tool: "rss"},
						Second: &PaneSpec{Tool: "weather"},
					},
				},
			}},
		}},
	}
	if err := SaveConfig(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Leader != want.Leader || got.DimOpacity != want.DimOpacity {
		t.Fatalf("scalars = %+v, want %+v", got, want)
	}
	if len(got.Dirs) != 1 || got.Dirs[0] != want.Dirs[0] {
		t.Fatalf("dirs = %+v, want %+v", got.Dirs, want.Dirs)
	}
	if len(got.Tools) != 1 || got.Tools[0].ID != "work-app" || !slices.Equal(got.Tools[0].Args, want.Tools[0].Args) {
		t.Fatalf("tools = %+v, want %+v", got.Tools, want.Tools)
	}
	if len(got.Layouts) != 1 || len(got.Layouts[0].Tabs) != 1 || got.Layouts[0].Tabs[0].Root.Second.Second.Tool != "weather" {
		t.Fatalf("layouts = %+v, want %+v", got.Layouts, want.Layouts)
	}
}

func TestConfigUpsertRemoveSlug(t *testing.T) {
	if got := Slug("  My Work Tool! "); got != "my-work-tool" {
		t.Fatalf("Slug = %q", got)
	}
	if got := Slug("---"); got != "tool" {
		t.Fatalf("Slug dashes = %q", got)
	}
	if got := Slug(""); got != "tool" {
		t.Fatalf("Slug empty = %q", got)
	}

	var c Config
	c.UpsertTool(Tool{Name: "Work Tool", Path: "/opt/bin/work"})
	if len(c.Tools) != 1 || c.Tools[0].ID != "work-tool" {
		t.Fatalf("insert = %+v", c.Tools)
	}
	c.UpsertTool(Tool{ID: "WORK-TOOL", Name: "Work Tool 2", Path: "/opt/bin/work2"})
	if len(c.Tools) != 1 || c.Tools[0].Name != "Work Tool 2" {
		t.Fatalf("update = %+v", c.Tools)
	}
	c.UpsertTool(Tool{Path: "/opt/bin/deploy.exe"})
	if len(c.Tools) != 2 || c.Tools[1].ID != "deploy" {
		t.Fatalf("from path = %+v", c.Tools)
	}
	if !c.RemoveTool("work-tool") || c.RemoveTool("nope") || len(c.Tools) != 1 {
		t.Fatalf("after remove = %+v", c.Tools)
	}

	c.UpsertDir(ToolDir{Path: "/opt/work/bin", Group: "work"})
	c.UpsertDir(ToolDir{Path: "/opt/work/bin/", Group: "corp"})
	if len(c.Dirs) != 1 || c.Dirs[0].Group != "corp" {
		t.Fatalf("dirs upsert = %+v", c.Dirs)
	}
	if !c.RemoveDir("/opt/work/bin") || c.RemoveDir("/nope") || len(c.Dirs) != 0 {
		t.Fatalf("dirs remove = %+v", c.Dirs)
	}
}

func TestManifestMerge(t *testing.T) {
	dir := t.TempDir()
	err := MergeManifest(dir, []ManifestEntry{
		{Name: "rss", Description: "Feed reader"},
		{Name: "gitt", Description: "Git client"},
		{Name: "tt", Description: "skip"},
		{Name: "tuitui", Description: "skip"},
		{Name: "demo", Description: "skip"},
	})
	if err != nil {
		t.Fatalf("first merge: %v", err)
	}
	err = MergeManifest(dir, []ManifestEntry{
		{Name: "gitt", Description: "Multi-repo git client"},
		{Name: "db", Description: "PostgreSQL client"},
	})
	if err != nil {
		t.Fatalf("second merge: %v", err)
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	want := []ManifestEntry{
		{Name: "db", Description: "PostgreSQL client"},
		{Name: "gitt", Description: "Multi-repo git client"},
		{Name: "rss", Description: "Feed reader"},
	}
	if !slices.Equal(m.Tools, want) {
		t.Fatalf("manifest = %+v, want %+v", m.Tools, want)
	}
}

func TestIsBin(t *testing.T) {
	cases := []struct {
		goos string
		name string
		mode fs.FileMode
		id   string
		ok   bool
	}{
		{"windows", "gitt.exe", 0o644, "gitt", true},
		{"windows", "tool.CMD", 0o644, "tool", true},
		{"windows", "helper.bat", 0o644, "helper", true},
		{"windows", "tools.yaml", 0o644, "", false},
		{"windows", "tt.exe", 0o644, "", false},
		{"windows", "tuitui.exe", 0o644, "", false},
		{"windows", "demo.exe", 0o644, "", false},
		{"windows", "gitt.exe.old-123", 0o644, "", false},
		{"windows", ".new-gitt.exe", 0o644, "", false},
		{"windows", "sub", fs.ModeDir | 0o755, "", false},
		{"linux", "gitt", 0o755, "gitt", true},
		{"linux", "tools.yaml", 0o755, "", false},
		{"linux", "rss.exe", 0o755, "", false},
		{"linux", "notexec", 0o644, "", false},
		{"linux", "tt", 0o755, "", false},
		{"linux", "tuitui", 0o755, "", false},
		{"linux", "demo", 0o755, "", false},
		{"linux", "gitt.old-1", 0o755, "", false},
	}
	for _, tc := range cases {
		id, ok := isBin(tc.goos, tc.name, tc.mode)
		if id != tc.id || ok != tc.ok {
			t.Errorf("isBin(%q, %q, %v) = (%q, %v), want (%q, %v)", tc.goos, tc.name, tc.mode, id, ok, tc.id, tc.ok)
		}
	}
}

func writeFakeBin(t *testing.T, dir, stem string) string {
	t.Helper()
	name := stem
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscover(t *testing.T) {
	binDir := t.TempDir()
	extDir := t.TempDir()

	writeFakeBin(t, binDir, "gitt")
	writeFakeBin(t, binDir, "rss")
	writeFakeBin(t, binDir, "other")
	writeFakeBin(t, binDir, "tuitui")
	writeFakeBin(t, binDir, "demo")
	if err := os.WriteFile(filepath.Join(binDir, "gitt.exe.old-1"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, ".new-rss"), []byte("tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveManifest(binDir, Manifest{Tools: []ManifestEntry{
		{Name: "gitt", Description: "Multi-repo git"},
		{Name: "rss", Description: "Feed reader"},
	}}); err != nil {
		t.Fatal(err)
	}

	extPath := writeFakeBin(t, extDir, "worktool")
	cfg := Config{
		Tools: []Tool{
			{ID: "rss", Description: "My feeds", Group: "daily", Args: []string{"-db", "custom.db"}},
			{ID: "worktool", Name: "Work Tool", Description: "Internal deploy", Path: extPath, Group: "work"},
			{ID: "missing-ext", Name: "Missing", Path: filepath.Join(extDir, "nope.exe")},
		},
	}

	got := Discover(binDir, cfg)
	if len(got) != 4 {
		t.Fatalf("got %d entries (%+v), want 4", len(got), got)
	}
	wantOrder := []string{"gitt", "missing-ext", "rss", "worktool"}
	for i, id := range wantOrder {
		if got[i].ID != id {
			t.Fatalf("entry %d = %q, want %q (all: %+v)", i, got[i].ID, id, got)
		}
	}

	if got[0].Source != SourceBuiltin || !got[0].Found || got[0].Configured || got[0].Description != "Multi-repo git" {
		t.Fatalf("gitt = %+v", got[0])
	}
	if got[1].Source != SourceExternal || got[1].Found || !got[1].Configured {
		t.Fatalf("missing-ext = %+v", got[1])
	}
	if got[2].Source != SourceBuiltin || !got[2].Found || !got[2].Configured || got[2].Description != "My feeds" || !slices.Equal(got[2].Args, []string{"-db", "custom.db"}) {
		t.Fatalf("rss = %+v", got[2])
	}
	if got[3].Source != SourceExternal || !got[3].Found || got[3].Resolved != extPath || !got[3].Configured {
		t.Fatalf("worktool = %+v", got[3])
	}

	devBin := t.TempDir()
	writeFakeBin(t, devBin, "gitt")
	writeFakeBin(t, devBin, "other")
	writeFakeBin(t, devBin, "tuitui")
	writeFakeBin(t, devBin, "demo")
	devGot := Discover(devBin, Config{})
	if len(devGot) != 2 || devGot[0].ID != "gitt" || devGot[1].ID != "other" {
		t.Fatalf("without manifest = %+v, want [gitt other]", devGot)
	}
	for _, e := range devGot {
		if e.Source != SourceBuiltin || !e.Found {
			t.Fatalf("dev entry = %+v", e)
		}
	}
}

func TestDiscoverDirs(t *testing.T) {
	binDir := t.TempDir()
	workDir := filepath.Join(t.TempDir(), "work-tools")
	plainDir := filepath.Join(t.TempDir(), "misc-bin")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFakeBin(t, binDir, "gitt")
	if err := SaveManifest(binDir, Manifest{Tools: []ManifestEntry{
		{Name: "gitt", Description: "Git client"},
	}}); err != nil {
		t.Fatal(err)
	}

	deployPath := writeFakeBin(t, workDir, "deploy")
	writeFakeBin(t, workDir, "ignored-shim")
	if err := SaveManifest(workDir, Manifest{Tools: []ManifestEntry{
		{Name: "deploy", Description: "Ship builds"},
	}}); err != nil {
		t.Fatal(err)
	}

	writeFakeBin(t, plainDir, "logs")
	writeFakeBin(t, plainDir, "tt")

	cfg := Config{
		Dirs: []ToolDir{
			{Path: workDir, Group: "work"},
			{Path: plainDir},
		},
		Tools: []Tool{
			{ID: "deploy", Description: "Prod shipper", Args: []string{"--env", "prod"}},
		},
	}

	got := Discover(binDir, cfg)
	if len(got) != 3 {
		t.Fatalf("got %d entries (%+v), want 3", len(got), got)
	}
	// Ungrouped (gitt) first, then misc-bin (logs), then work (deploy).
	if got[0].ID != "gitt" || got[0].Source != SourceBuiltin || got[0].DirSource != "" {
		t.Fatalf("gitt = %+v", got[0])
	}
	if got[1].ID != "logs" || got[1].Source != SourceExternal || got[1].Group != "misc-bin" || got[1].DirSource != plainDir || !got[1].Found {
		t.Fatalf("logs = %+v", got[1])
	}
	if got[2].ID != "deploy" || got[2].Source != SourceExternal || got[2].Group != "work" || got[2].DirSource != workDir || !got[2].Configured || !got[2].Found || got[2].Resolved != deployPath || got[2].Description != "Prod shipper" || !slices.Equal(got[2].Args, []string{"--env", "prod"}) {
		t.Fatalf("deploy = %+v", got[2])
	}
}

func TestFindAndFilter(t *testing.T) {
	entries := []Entry{
		{Tool: Tool{ID: "rss", Name: "RSS", Description: "git news feed"}},
		{Tool: Tool{ID: "my-git", Name: "My Git Tool", Description: "helper"}},
		{Tool: Tool{ID: "gitt", Name: "gitt", Description: "git client"}},
	}

	if e, ok := Find(entries, "GITT"); !ok || e.ID != "gitt" {
		t.Fatalf("Find ID = (%+v, %v)", e, ok)
	}
	if e, ok := Find(entries, "my git tool"); !ok || e.ID != "my-git" {
		t.Fatalf("Find Name = (%+v, %v)", e, ok)
	}
	if _, ok := Find(entries, "missing"); ok {
		t.Fatal("expected missing not found")
	}

	if all := Filter(entries, "  "); len(all) != 3 {
		t.Fatalf("Filter empty len = %d", len(all))
	}
	got := Filter(entries, "git")
	if len(got) != 3 || got[0].ID != "gitt" || got[1].ID != "my-git" || got[2].ID != "rss" {
		t.Fatalf("Filter git order = %+v", got)
	}
}

func TestEntryCommand(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool")
	e := Entry{
		Tool:     Tool{ID: "foo", Args: []string{"-a", "b"}, Dir: dir},
		Resolved: exe,
	}
	cmd := e.Command()
	if cmd.Args[0] != exe || !slices.Equal(cmd.Args[1:], e.Args) || cmd.Dir != dir {
		t.Fatalf("cmd = Args:%v Dir:%q", cmd.Args, cmd.Dir)
	}
}
