package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Conflict is one block of conflict markers in a file: lines Start
// (<<<<<<<) to End (>>>>>>>), the two sides and, in diff3 style, the base.
// Lines are the file's own, a \r kept.
type Conflict struct {
	Start, Mid, End int // Mid is the ======= line
	BaseAt          int // the ||||||| line, -1 without one
	Ours, Theirs    []string
	OursLabel       string // what follows the markers: "HEAD", "feature"
	TheirsLabel     string
}

// marker tells whether line is a conflict marker of kind c ('<', '|', '=',
// '>') and gives its label. Seven characters, git's default size.
func marker(line string, c byte) (string, bool) {
	line = strings.TrimRight(line, "\r")
	m := strings.Repeat(string(c), 7)
	if line == m {
		return "", true
	}
	if c != '=' && strings.HasPrefix(line, m+" ") {
		return line[8:], true
	}
	return "", false
}

// ParseConflicts finds the complete conflict blocks in a file's lines.
func ParseConflicts(lines []string) []Conflict {
	var cs []Conflict
	for i := 0; i < len(lines); i++ {
		label, ok := marker(lines[i], '<')
		if !ok {
			continue
		}
		c := Conflict{Start: i, Mid: -1, BaseAt: -1, End: -1, OursLabel: label}
		for j := i + 1; j < len(lines) && c.End < 0; j++ {
			if _, ok := marker(lines[j], '<'); ok {
				break // a new block before this one ended: not a block
			}
			switch {
			case c.Mid < 0 && c.BaseAt < 0:
				if _, ok := marker(lines[j], '|'); ok {
					c.BaseAt = j
				} else if _, ok := marker(lines[j], '='); ok {
					c.Mid = j
				} else {
					c.Ours = append(c.Ours, lines[j])
				}
			case c.Mid < 0:
				if _, ok := marker(lines[j], '='); ok {
					c.Mid = j
				}
			default:
				if l, ok := marker(lines[j], '>'); ok {
					c.End, c.TheirsLabel = j, l
				} else {
					c.Theirs = append(c.Theirs, lines[j])
				}
			}
		}
		if c.End < 0 {
			continue
		}
		cs = append(cs, c)
		i = c.End
	}
	return cs
}

// Keep says what a resolved block becomes.
type Keep int

const (
	KeepOurs   Keep = iota + 1 // the first side (HEAD)
	KeepTheirs                 // the second
	KeepBoth                   // first, then second
)

// ResolveBlock replaces conflict block i of a work-tree file with the side
// keep and writes the file back. When no block is left it stages the file,
// which marks it resolved. It gives how many blocks are left.
func ResolveBlock(ctx context.Context, dir, path string, i int, keep Keep) (int, error) {
	full := filepath.Join(dir, filepath.FromSlash(path))
	info, err := os.Stat(full)
	if err != nil {
		return 0, err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return 0, err
	}
	lines := strings.Split(string(b), "\n")
	cs := ParseConflicts(lines)
	if i < 0 || i >= len(cs) {
		return len(cs), fmt.Errorf("%s has no conflict %d (it has %d); was it changed outside?", path, i+1, len(cs))
	}
	c := cs[i]
	var side []string
	switch keep {
	case KeepOurs:
		side = c.Ours
	case KeepTheirs:
		side = c.Theirs
	case KeepBoth:
		side = append(append([]string{}, c.Ours...), c.Theirs...)
	}
	out := append(append(append([]string{}, lines[:c.Start]...), side...), lines[c.End+1:]...)
	if err := os.WriteFile(full, []byte(strings.Join(out, "\n")), info.Mode().Perm()); err != nil {
		return 0, err
	}
	left := len(cs) - 1
	if left == 0 {
		_, err = Git(ctx, dir, "add", "--", path)
	}
	return left, err
}

// TakeSide resolves a whole conflicted file with one side's version (ours:
// HEAD's) and stages it; where that side deleted the file, it is deleted.
// For conflicts without markers too: binary files, deleted on one side.
func TakeSide(ctx context.Context, dir, path string, ours bool) error {
	stage, flag := "3", "--theirs"
	if ours {
		stage, flag = "2", "--ours"
	}
	out, err := Git(ctx, dir, "ls-files", "-u", "--", path)
	if err != nil {
		return err
	}
	has := false
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) >= 3 && f[2] == stage {
			has = true
		}
	}
	if !has {
		_, err = Git(ctx, dir, "rm", "-q", "--", path)
		return err
	}
	if _, err := Git(ctx, dir, "checkout", flag, "--", path); err != nil {
		return err
	}
	_, err = Git(ctx, dir, "add", "--", path)
	return err
}

// conflictWords names git's XY for an unmerged file.
var conflictWords = map[string]string{
	"UU": "both changed", "AA": "both added", "DD": "both deleted",
	"UD": "deleted on the second side", "DU": "deleted on the first side (HEAD)",
	"AU": "added on the first side (HEAD)", "UA": "added on the second side",
}

// ConflictWords says what kind of conflict c is.
func ConflictWords(c Change) string {
	if w, ok := conflictWords[c.XY]; ok {
		return w
	}
	return "conflict"
}
