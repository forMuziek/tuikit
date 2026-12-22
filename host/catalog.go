// Package host discovers built-in and external TUIs and stores tuitui's
// launcher configuration and layouts.
package host

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const manifestName = "tools.yaml"

// ManifestEntry is one built-in tool's metadata written by tools/install.
type ManifestEntry struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
}

// Manifest is tools.yaml beside the installed binaries.
type Manifest struct {
	Tools []ManifestEntry `yaml:"tools,omitempty"`
}

type Source int

const (
	SourceBuiltin Source = iota
	SourceExternal
)

// Entry is a resolved tool ready to show and launch.
type Entry struct {
	Tool
	Source     Source
	Configured bool
	Found      bool
	Resolved   string
	DirSource  string
}

func (e Entry) DisplayName() string {
	if e.Name != "" {
		return e.Name
	}
	return e.ID
}

func (e Entry) Command() *exec.Cmd {
	exe := e.Resolved
	if exe == "" {
		if e.Path != "" {
			exe = expandHome(e.Path)
		} else {
			exe = e.ID
		}
	}
	cmd := exec.Command(exe, e.Args...)
	if e.Dir != "" {
		cmd.Dir = expandHome(e.Dir)
	}
	return cmd
}

func DefaultBinDir() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return filepath.Dir(p)
}

func LoadManifest(binDir string) (Manifest, error) {
	if binDir == "" {
		return Manifest{}, nil
	}
	var m Manifest
	path := filepath.Join(binDir, manifestName)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := yaml.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func SaveManifest(binDir string, m Manifest) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(binDir, manifestName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MergeManifest updates tools.yaml in binDir with updates, preserving existing
// entries that were not reinstalled in this run.
func MergeManifest(binDir string, updates []ManifestEntry) error {
	if binDir == "" {
		return errors.New("manifest directory is empty")
	}
	path := filepath.Join(binDir, manifestName)
	_, statErr := os.Stat(path)
	exists := statErr == nil

	cur, err := LoadManifest(binDir)
	if err != nil {
		return err
	}
	byName := make(map[string]ManifestEntry, len(cur.Tools)+len(updates))
	for _, list := range [][]ManifestEntry{cur.Tools, updates} {
		for _, e := range list {
			name := strings.TrimSpace(e.Name)
			id := strings.ToLower(name)
			if isSkipped(id) {
				continue
			}
			byName[id] = ManifestEntry{Name: name, Description: strings.TrimSpace(e.Description)}
		}
	}
	if len(byName) == 0 && !exists {
		return nil
	}
	merged := make([]ManifestEntry, 0, len(byName))
	for _, e := range byName {
		merged = append(merged, e)
	}
	slices.SortFunc(merged, func(a, b ManifestEntry) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return SaveManifest(binDir, Manifest{Tools: merged})
}

// Discover merges tools.yaml metadata, binaries in binDir and cfg.Dirs, and
// configured overrides/external tools from cfg. When a folder has tools.yaml,
// scanning it only resolves manifest entries so shared folders like
// ~/.local/bin do not surface unrelated shims.
func Discover(binDir string, cfg Config) []Entry {
	byID := map[string]*Entry{}
	for _, e := range scanDir(binDir) {
		e.Source = SourceBuiltin
		if !e.Found {
			if lp, err := exec.LookPath(e.ID); err == nil {
				e.Found, e.Resolved = true, lp
			}
		}
		cp := e
		byID[e.ID] = &cp
	}
	for _, d := range cfg.Dirs {
		dirPath := expandHome(strings.TrimSpace(d.Path))
		if dirPath == "" {
			continue
		}
		group := strings.TrimSpace(d.Group)
		if group == "" {
			if b := filepath.Base(filepath.Clean(dirPath)); b != "" && b != "." && b != string(filepath.Separator) {
				group = b
			}
		}
		for _, e := range scanDir(dirPath) {
			if byID[e.ID] != nil {
				continue
			}
			e.Source = SourceExternal
			e.Group = group
			e.DirSource = d.Path
			cp := e
			byID[e.ID] = &cp
		}
	}
	for _, t := range cfg.Tools {
		id := strings.ToLower(strings.TrimSpace(t.ID))
		if id == "" {
			id = Slug(t.Name)
		}
		if e := byID[id]; e != nil {
			e.Configured = true
			if t.Name != "" {
				e.Name = t.Name
			}
			if t.Description != "" {
				e.Description = t.Description
			}
			if t.Group != "" {
				e.Group = t.Group
			}
			if t.Keys != "" {
				e.Keys = t.Keys
			}
			if t.Dir != "" {
				e.Dir = t.Dir
			}
			if len(t.Args) > 0 {
				e.Args = slices.Clone(t.Args)
			}
			if strings.TrimSpace(t.Path) != "" {
				e.Path = t.Path
				e.Resolved, e.Found = resolveExternal(t.Path)
			}
			continue
		}
		src := SourceExternal
		if strings.TrimSpace(t.Path) == "" {
			src = SourceBuiltin
		}
		e := &Entry{
			Tool:       t,
			Source:     src,
			Configured: true,
		}
		e.ID = id
		if e.Name == "" {
			e.Name = id
		}
		e.Args = slices.Clone(t.Args)
		target := t.Path
		if strings.TrimSpace(target) == "" {
			target = id
		}
		e.Resolved, e.Found = resolveExternal(target)
		byID[id] = e
	}
	out := make([]Entry, 0, len(byID))
	for _, e := range byID {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		ga, gb := strings.ToLower(a.Group), strings.ToLower(b.Group)
		if (ga == "") != (gb == "") {
			if ga == "" {
				return -1
			}
			return 1
		}
		if c := strings.Compare(ga, gb); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(a.DisplayName()), strings.ToLower(b.DisplayName())); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func isSkipped(id string) bool {
	return id == "" || id == "tt" || id == "tuitui" || id == "demo"
}

func scanDir(dir string) []Entry {
	if dir == "" {
		return nil
	}
	byID := map[string]*Entry{}
	hasManifest := false
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err == nil {
		if m, err := LoadManifest(dir); err == nil {
			hasManifest = true
			for _, mt := range m.Tools {
				name := strings.TrimSpace(mt.Name)
				id := strings.ToLower(name)
				if isSkipped(id) {
					continue
				}
				byID[id] = &Entry{
					Tool: Tool{ID: id, Name: name, Description: strings.TrimSpace(mt.Description)},
				}
			}
		}
	}
	if des, err := os.ReadDir(dir); err == nil {
		for _, de := range des {
			info, err := de.Info()
			if err != nil {
				continue
			}
			id, ok := isBin(runtime.GOOS, de.Name(), info.Mode())
			if !ok {
				continue
			}
			full := filepath.Join(dir, de.Name())
			if e := byID[id]; e != nil {
				if !e.Found || strings.EqualFold(filepath.Ext(full), ".exe") {
					e.Found, e.Resolved = true, full
				}
				if e.Name == "" {
					e.Name = id
				}
				continue
			}
			if hasManifest {
				continue
			}
			byID[id] = &Entry{
				Tool:     Tool{ID: id, Name: id},
				Found:    true,
				Resolved: full,
			}
		}
	}
	out := make([]Entry, 0, len(byID))
	for _, e := range byID {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func isBin(goos, name string, mode fs.FileMode) (string, bool) {
	if !mode.IsRegular() || strings.HasPrefix(name, ".") {
		return "", false
	}
	lower := strings.ToLower(name)
	if strings.Contains(lower, ".old-") {
		return "", false
	}
	if goos == "windows" {
		ext := filepath.Ext(lower)
		switch ext {
		case ".exe", ".cmd", ".bat":
		default:
			return "", false
		}
		stem := strings.TrimSuffix(lower, ext)
		if isSkipped(stem) {
			return "", false
		}
		return stem, true
	}
	if mode&0o111 == 0 {
		return "", false
	}
	switch filepath.Ext(lower) {
	case ".yaml", ".yml", ".json", ".md", ".txt", ".db", ".log", ".tmp", ".exe", ".dll", ".so", ".dylib":
		return "", false
	}
	if isSkipped(lower) {
		return "", false
	}
	return lower, true
}

func resolveExternal(path string) (string, bool) {
	p := expandHome(strings.TrimSpace(path))
	if p == "" {
		return "", false
	}
	if filepath.IsAbs(p) || strings.ContainsAny(p, `/\`) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
		if runtime.GOOS == "windows" && filepath.Ext(p) == "" {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				if st, err := os.Stat(p + ext); err == nil && !st.IsDir() {
					return p + ext, true
				}
			}
		}
		return p, false
	}
	if lp, err := exec.LookPath(p); err == nil {
		return lp, true
	}
	return p, false
}

func Find(entries []Entry, query string) (Entry, bool) {
	q := strings.TrimSpace(query)
	if q == "" {
		return Entry{}, false
	}
	for _, e := range entries {
		if strings.EqualFold(e.ID, q) {
			return e, true
		}
	}
	for _, e := range entries {
		if strings.EqualFold(e.DisplayName(), q) {
			return e, true
		}
	}
	return Entry{}, false
}

func Filter(entries []Entry, query string) []Entry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return slices.Clone(entries)
	}
	type hit struct {
		entry Entry
		rank  int
	}
	var hits []hit
	for _, e := range entries {
		id := strings.ToLower(e.ID)
		name := strings.ToLower(e.DisplayName())
		group := strings.ToLower(e.Group)
		desc := strings.ToLower(e.Description)
		path := strings.ToLower(e.Path)
		keys := strings.ToLower(e.Keys)
		var rank int
		switch {
		case strings.HasPrefix(id, q) || strings.HasPrefix(name, q):
			rank = 1
		case strings.Contains(" "+name, " "+q):
			rank = 2
		case strings.Contains(id, q) || strings.Contains(name, q) || strings.Contains(group, q):
			rank = 3
		case strings.Contains(desc, q) || strings.Contains(path, q) || strings.Contains(keys, q):
			rank = 4
		default:
			continue
		}
		hits = append(hits, hit{e, rank})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.rank - b.rank })
	out := make([]Entry, len(hits))
	for i, h := range hits {
		out[i] = h.entry
	}
	return out
}
