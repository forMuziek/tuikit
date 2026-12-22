package repo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Config is the YAML file holding every saved workspace.
type Config struct {
	Workspaces []Workspace `yaml:"workspaces"`
}

// DefaultConfigPath is %AppData%\tui\gitt.yaml on Windows, ~/.config/tui/gitt.yaml
// on Linux.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tui", "gitt.yaml"), nil
}

// LoadConfig reads path; a missing file is an empty config.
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

// Save writes the config through a temporary file, so a failed write never
// leaves a half file over a good one.
func (c Config) Save(path string) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	b := buf.Bytes()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (c Config) Find(name string) (Workspace, bool) {
	for _, w := range c.Workspaces {
		if w.Name == name {
			return w, true
		}
	}
	return Workspace{}, false
}

// Put adds w or replaces the workspace of the same name.
func (c *Config) Put(w Workspace) {
	for i := range c.Workspaces {
		if c.Workspaces[i].Name == w.Name {
			c.Workspaces[i] = w
			return
		}
	}
	c.Workspaces = append(c.Workspaces, w)
}

// Delete removes the workspace named name; false when none matched.
func (c *Config) Delete(name string) bool {
	for i := range c.Workspaces {
		if c.Workspaces[i].Name == name {
			c.Workspaces = append(c.Workspaces[:i], c.Workspaces[i+1:]...)
			return true
		}
	}
	return false
}
