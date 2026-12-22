package host

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config is tt.yaml in the user config folder, beside gitt.yaml.
type Config struct {
	Leader     string    `yaml:"leader,omitempty"`
	DimOpacity int       `yaml:"dim_opacity,omitempty"`
	Dirs       []ToolDir `yaml:"dirs,omitempty"`
	Tools      []Tool    `yaml:"tools,omitempty"`
	Layouts    []Layout  `yaml:"layouts,omitempty"`
}

// ToolDir is an external folder scanned for tools on every Discover.
type ToolDir struct {
	Path  string `yaml:"path"`
	Group string `yaml:"group,omitempty"`
}

// Tool is a configured launcher entry or an override for a discovered built-in.
type Tool struct {
	ID          string   `yaml:"id"`
	Name        string   `yaml:"name,omitempty"`
	Description string   `yaml:"description,omitempty"`
	Path        string   `yaml:"path,omitempty"`
	Args        []string `yaml:"args,omitempty"`
	Dir         string   `yaml:"dir,omitempty"`
	Group       string   `yaml:"group,omitempty"`
	Keys        string   `yaml:"keys,omitempty"`
}

// Layout is a named workspace of tabs and split panes (used in stage 2).
type Layout struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	Tabs        []Tab  `yaml:"tabs,omitempty"`
}

type Tab struct {
	Title string    `yaml:"title,omitempty"`
	Root  *PaneSpec `yaml:"root,omitempty"`
}

type PaneSpec struct {
	Tool   string    `yaml:"tool,omitempty"`
	Args   []string  `yaml:"args,omitempty"`
	Dir    string    `yaml:"dir,omitempty"`
	Split  string    `yaml:"split,omitempty"`
	Ratio  float64   `yaml:"ratio,omitempty"`
	First  *PaneSpec `yaml:"first,omitempty"`
	Second *PaneSpec `yaml:"second,omitempty"`
}

func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tui", "tt.yaml"), nil
}

func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func SaveConfig(path string, cfg Config) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// UpsertTool updates an existing tool matching ID (case-insensitively) or
// appends a new one, deriving an ID from Name or Path when empty.
func (c *Config) UpsertTool(t Tool) {
	t.ID = strings.TrimSpace(t.ID)
	if t.ID == "" {
		base := strings.TrimSpace(t.Name)
		if base == "" && t.Path != "" {
			base = strings.TrimSuffix(filepath.Base(t.Path), filepath.Ext(t.Path))
		}
		t.ID = Slug(base)
	}
	for i := range c.Tools {
		if strings.EqualFold(c.Tools[i].ID, t.ID) {
			c.Tools[i] = t
			return
		}
	}
	c.Tools = append(c.Tools, t)
}

func (c *Config) RemoveTool(id string) bool {
	for i, t := range c.Tools {
		if strings.EqualFold(t.ID, id) {
			c.Tools = append(c.Tools[:i], c.Tools[i+1:]...)
			return true
		}
	}
	return false
}

// UpsertDir updates an existing directory matching Path or appends a new one.
func (c *Config) UpsertDir(d ToolDir) {
	d.Path = strings.TrimSpace(d.Path)
	d.Group = strings.TrimSpace(d.Group)
	if d.Path == "" {
		return
	}
	for i := range c.Dirs {
		if sameDir(c.Dirs[i].Path, d.Path) {
			c.Dirs[i] = d
			return
		}
	}
	c.Dirs = append(c.Dirs, d)
}

func (c *Config) RemoveDir(path string) bool {
	for i, d := range c.Dirs {
		if sameDir(d.Path, path) {
			c.Dirs = append(c.Dirs[:i], c.Dirs[i+1:]...)
			return true
		}
	}
	return false
}

func sameDir(a, b string) bool {
	ca := filepath.Clean(expandHome(strings.TrimSpace(a)))
	cb := filepath.Clean(expandHome(strings.TrimSpace(b)))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// Slug turns s into a lowercase ASCII identifier with runs of other bytes
// collapsed to single hyphens, falling back to "tool".
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "tool"
	}
	return b.String()
}

func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}
