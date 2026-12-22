// Command install builds the tools in cmd/ and puts them where a user's
// programs go: %LOCALAPPDATA%\Programs\tui on Windows (added to the user's
// PATH), ~/.local/bin elsewhere. Run from anywhere in the module:
//
//	go run ./tools/install          every tool but demo
//	go run ./tools/install gitt rss only these
//	go run ./tools/install -dest DIR
//
// Beside them it keeps tools.yaml, each tool's name and the first sentence of
// its package doc, which tt lists.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"tui/host"
)

// skipped are left out unless named.
var skipped = []string{"demo"}

func main() {
	dest := flag.String("dest", defaultDest(), "where the executables go")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/install [-dest DIR] [tool ...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*dest, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "install:", err)
		os.Exit(1)
	}
}

func defaultDest() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Programs", "tui")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "bin")
}

func run(dest string, names []string) error {
	if dest == "" {
		return errors.New("no place to install to; give -dest")
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	all, err := tools(root)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		for _, t := range all {
			if !slices.Contains(skipped, t) {
				names = append(names, t)
			}
		}
	}
	for _, n := range names {
		if !slices.Contains(all, n) {
			return fmt.Errorf("no tool %q (there are: %s)", n, strings.Join(all, ", "))
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	clearAside(dest)
	// tt was called tuitui; left behind, the old one would stay on PATH.
	os.Remove(filepath.Join(dest, exe("tuitui")))
	var failed []string
	for _, n := range names {
		if err := install(root, dest, n); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", n, err)
			failed = append(failed, n)
			continue
		}
		fmt.Println("installed", filepath.Join(dest, exe(n)))
	}
	installed := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(failed, n) })
	if err := describe(root, dest, installed); err != nil {
		fmt.Fprintln(os.Stderr, "tools.yaml:", err)
	}
	if err := onPath(dest); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if len(failed) > 0 {
		return fmt.Errorf("not installed: %s", strings.Join(failed, ", "))
	}
	return nil
}

// moduleRoot is the folder of the go.mod the current directory is in.
func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w", err)
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", errors.New("run this inside the tui module")
	}
	return filepath.Dir(mod), nil
}

// tools are the folders of cmd/ holding Go code.
func tools(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "cmd"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, _ := filepath.Glob(filepath.Join(root, "cmd", e.Name(), "*.go")); len(m) > 0 {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// install builds next to the target, then swaps it in. Windows will not
// overwrite or delete a running executable but does let it be renamed, so the
// old one is moved aside first; clearAside removes it on a later run.
func install(root, dest, name string) error {
	target := filepath.Join(dest, exe(name))
	tmp := filepath.Join(dest, ".new-"+exe(name))
	cmd := exec.Command("go", "build", "-trimpath", "-o", tmp, "./cmd/"+name)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Remove(tmp)
		return err
	}
	if _, err := os.Stat(target); err == nil {
		aside := fmt.Sprintf("%s.old-%d", target, time.Now().UnixNano())
		if err := os.Rename(target, aside); err != nil {
			os.Remove(tmp)
			return err
		}
		os.Remove(aside) // fails while it still runs; left for clearAside
	}
	return os.Rename(tmp, target)
}

// clearAside removes executables moved aside by earlier runs, those that no
// longer run.
func clearAside(dest string) {
	old, _ := filepath.Glob(filepath.Join(dest, "*.old-*"))
	for _, f := range old {
		os.Remove(f)
	}
}

// describe puts the named tools' descriptions in dest/tools.yaml, keeping the
// others: installing one tool must not drop the rest.
func describe(root, dest string, names []string) error {
	var es []host.ManifestEntry
	for _, n := range names {
		d, err := synopsis(root, n)
		if err != nil {
			return err
		}
		es = append(es, host.ManifestEntry{Name: n, Description: d})
	}
	return host.MergeManifest(dest, es)
}

// synopsis is the first sentence of a tool's package doc, "Command gitt is a
// multi-repo git client: …" made into "A multi-repo git client: …".
func synopsis(root, name string) (string, error) {
	cmd := exec.Command("go", "list", "-f", "{{.Doc}}", "./cmd/"+name)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go list %s: %w", name, err)
	}
	d := strings.TrimSpace(string(out))
	d = strings.TrimPrefix(d, "Command "+name+" ")
	d = strings.TrimPrefix(d, "is ")
	if d == "" {
		return "", nil
	}
	r, size := utf8.DecodeRuneInString(d)
	return string(unicode.ToUpper(r)) + d[size:], nil
}
