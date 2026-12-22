package repo

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// tree makes dirs under a temp root; names ending in "/.git" become repos.
func tree(t *testing.T, dirs ...string) string {
	root := t.TempDir()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func names(root string, es []Entry) []string {
	var out []string
	for _, e := range es {
		n := e.Name(root)
		switch {
		case e.Kind == Plain:
			n += " (plain)"
		case e.Kind == Missing:
			n += " (missing)"
		}
		if e.Nested {
			n += " (nested)"
		}
		if e.Excluded {
			n += " (excluded)"
		}
		out = append(out, n)
	}
	return out
}

func TestDirectoryMode(t *testing.T) {
	root := tree(t,
		"api/.git", "api/vendor/lib/.git", "api/node_modules/x/.git",
		"group/web/.git", "group/deep/a/b/.git",
		"notes", ".hidden/.git", ".vscode", "group/.cache/x/.git", "group/web/sub/.git")
	w := Workspace{Root: root, Exclude: []string{filepath.Join(root, "notes")}}
	got := names(root, w.Entries())
	want := []string{".hidden", "api", "group/deep/a/b", "group/web", "notes (plain) (excluded)"}
	if !slices.Equal(got, want) {
		t.Errorf("entries %v\nwant    %v", got, want)
	}

	nested := w.NestedCandidates()
	for i := range nested {
		nested[i], _ = filepath.Rel(root, nested[i])
		nested[i] = filepath.ToSlash(nested[i])
	}
	if want := []string{"api/vendor/lib", "group/web/sub"}; !slices.Equal(nested, want) {
		t.Errorf("nested %v, want %v (node_modules skipped)", nested, want)
	}

	w.Nested = []string{filepath.Join(root, "api", "vendor", "lib")}
	got = names(root, w.Entries())
	if !slices.Contains(got, "api/vendor/lib (nested)") {
		t.Errorf("chosen nested repo not listed: %v", got)
	}
	if c := w.NestedCandidates(); len(c) != 1 {
		t.Errorf("already chosen nested repo offered again: %v", c)
	}
}

func TestUserDefined(t *testing.T) {
	root := tree(t, "a/.git", "a/sub/.git", "b")
	w := Workspace{Name: "work", Dirs: []string{
		filepath.Join(root, "b"), filepath.Join(root, "gone"), filepath.Join(root, "a"),
	}, Nested: []string{filepath.Join(root, "a", "sub")}}
	got := names(root, w.Entries())
	if want := []string{"b (plain)", "gone (missing)", "a", "a/sub (nested)"}; !slices.Equal(got, want) {
		t.Errorf("entries %v, want %v", got, want)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "gitt.yaml")
	c, err := LoadConfig(path)
	if err != nil || len(c.Workspaces) != 0 {
		t.Fatalf("missing file: %v, %v", c, err)
	}
	c.Put(Workspace{Name: "work", Dirs: []string{"/x/a"}})
	c.Put(Workspace{Name: "src", Root: "/x", Exclude: []string{"/x/old"}})
	c.Put(Workspace{Name: "work", Dirs: []string{"/x/a", "/x/b"}})
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if w, ok := back.Find("work"); !ok || len(w.Dirs) != 2 || len(back.Workspaces) != 2 {
		t.Errorf("round trip: %+v", back)
	}
	b, _ := os.ReadFile(path)
	t.Logf("\n%s", b)
}

func TestInit(t *testing.T) {
	root := tree(t, "plain")
	dir := filepath.Join(root, "plain")
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if !IsRepo(dir) {
		t.Error("not a repo after Init")
	}
}
