package repo

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Workspace is either a set of directories the user listed (Dirs) or one
// directory whose repositories are found by looking (Root). An unsaved
// workspace has no Name: browsing a directory.
type Workspace struct {
	Name string   `yaml:"name"`
	Root string   `yaml:"root,omitempty"`
	Dirs []string `yaml:"dirs,omitempty"`
	// Exclude lists directory-mode entries the user took out.
	Exclude []string `yaml:"exclude,omitempty"`
	// Nested lists repositories inside other entries that the user chose to
	// include when the workspace was made.
	Nested []string `yaml:"nested,omitempty"`
	// Autofetch fetches each repository once its last fetch is this old; zero
	// is off.
	Autofetch time.Duration `yaml:"autofetch,omitempty"`
	// Envs names the environment branches, in pipeline order; empty means
	// DefaultEnvs.
	Envs []string `yaml:"envs,omitempty"`
	// Protected names branches that ask before a push, in every repository
	// of the workspace; each repository's mainline always does.
	Protected []string `yaml:"protected,omitempty"`
}

func (w Workspace) DirectoryMode() bool { return w.Root != "" }

func (w Workspace) Saved() bool { return w.Name != "" }

type Kind int

const (
	Repo    Kind = iota
	Plain        // a directory without git, which can be initialised
	Missing      // a listed directory that no longer exists
)

type Entry struct {
	Path     string
	Kind     Kind
	Nested   bool
	Excluded bool
	// Worktree is set for a linked worktree listed under Parent.
	Worktree bool
	Parent   string
	Prunable bool
}

// Name is the entry's path relative to base, or its own name when that fails.
func (e Entry) Name(base string) string {
	if base != "" {
		if rel, err := filepath.Rel(base, e.Path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(e.Path)
}

// findDepth bounds how far below a top-level directory of a root repositories
// are looked for: deep enough for group/repo layouts, shallow enough to stay
// quick on big trees.
const findDepth = 4

// Entries resolves the workspace against the disk.
// Directory mode, sorted by path: each top-level directory of Root is a
// repository, a holder of repositories (which are listed instead of it), or a
// plain directory. Excluded entries are kept, marked, so they can be brought
// back. Listed mode keeps the order of Dirs, which the user sets, each followed
// by the nested repositories inside it.
func (w Workspace) Entries() []Entry {
	var out []Entry
	if !w.DirectoryMode() {
		return w.listed()
	}
	if IsRepo(w.Root) {
		out = append(out, Entry{Path: w.Root, Kind: Repo})
	} else {
		kids, _ := os.ReadDir(w.Root)
		for _, k := range kids {
			if !k.IsDir() {
				continue
			}
			dir := filepath.Join(w.Root, k.Name())
			if skipDir(dir, k.Name()) {
				continue
			}
			if IsRepo(dir) {
				out = append(out, Entry{Path: dir, Kind: Repo})
				continue
			}
			inside := findRepos(dir, findDepth)
			if len(inside) == 0 {
				out = append(out, Entry{Path: dir, Kind: Plain})
			}
			for _, r := range inside {
				out = append(out, Entry{Path: r, Kind: Repo})
			}
		}
	}
	for i := range out {
		out[i].Excluded = slices.Contains(w.Exclude, out[i].Path)
	}
	for _, n := range w.Nested {
		out = append(out, nestedEntry(n))
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return out
}

func (w Workspace) listed() []Entry {
	var out []Entry
	nested := slices.Clone(w.Nested)
	slices.SortFunc(nested, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	taken := make([]bool, len(nested))
	for _, d := range w.Dirs {
		switch st, err := os.Stat(d); {
		case err != nil || !st.IsDir():
			out = append(out, Entry{Path: d, Kind: Missing})
		case IsRepo(d):
			out = append(out, Entry{Path: d, Kind: Repo})
		default:
			out = append(out, Entry{Path: d, Kind: Plain})
		}
		for i, n := range nested {
			if !taken[i] && strings.HasPrefix(n, d+string(os.PathSeparator)) {
				taken[i] = true
				out = append(out, nestedEntry(n))
			}
		}
	}
	for i, n := range nested {
		if !taken[i] {
			out = append(out, nestedEntry(n))
		}
	}
	return out
}

func nestedEntry(path string) Entry {
	kind := Repo
	if !IsRepo(path) {
		kind = Missing
	}
	return Entry{Path: path, Kind: kind, Nested: true}
}

// Holder is the listed directory an entry belongs to: itself, or for a nested
// repository the directory it is inside. Empty when there is none.
func (w Workspace) Holder(e Entry) string {
	for _, d := range w.Dirs {
		if e.Path == d || strings.HasPrefix(e.Path, d+string(os.PathSeparator)) {
			return d
		}
	}
	return ""
}

// skipDir leaves out dot-directories (.git, .vscode, ...) and dependency
// trees that never hold the user's own repositories but can be huge. A
// dot-directory that is itself a repository stays: .git never is one.
func skipDir(path, name string) bool {
	return name == "node_modules" || (strings.HasPrefix(name, ".") && !IsRepo(path))
}

// findRepos lists the repositories in dir down to depth levels, not looking
// inside the repositories it finds.
func findRepos(dir string, depth int) []string {
	var out []string
	base := strings.Count(dir, string(os.PathSeparator))
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != dir && skipDir(p, d.Name()) {
			return filepath.SkipDir
		}
		if p != dir && IsRepo(p) {
			out = append(out, p)
			return filepath.SkipDir
		}
		if strings.Count(p, string(os.PathSeparator))-base >= depth {
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// NestedIn lists repositories anywhere inside repo, its own .git and
// dependency trees aside: candidates to ask the user about.
func NestedIn(repo string) []string {
	var out []string
	filepath.WalkDir(repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == repo {
			return nil
		}
		if skipDir(p, d.Name()) {
			return filepath.SkipDir
		}
		if IsRepo(p) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// NestedCandidates scans every repository entry of w for nested ones not
// already chosen.
func (w Workspace) NestedCandidates() []string {
	var out []string
	for _, e := range w.Entries() {
		if e.Kind != Repo || e.Nested || e.Excluded {
			continue
		}
		for _, n := range NestedIn(e.Path) {
			if !slices.Contains(w.Nested, n) {
				out = append(out, n)
			}
		}
	}
	return out
}
