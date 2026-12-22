package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type ChangeKind int

const (
	Conflicted ChangeKind = iota
	Staged
	Unstaged
	Untracked
)

// Change is one file in one state; a file with staged and unstaged edits
// is two Changes, as git sees it.
type Change struct {
	Path string // slash-separated, relative to the repository
	// Orig is the old path of a staged rename or copy.
	Orig string
	Kind ChangeKind
	// Code is git's letter: M modified, A added, D deleted, R renamed, C
	// copied, T type changed, U conflicted, ? untracked.
	Code byte
	// XY is git's pair for a conflict: UU both changed, UD deleted by the
	// second side… (ConflictWords).
	XY string
}

// ReadChanges lists the work tree's changes, conflicts first, then staged,
// unstaged and untracked, each by path.
func ReadChanges(ctx context.Context, dir string) ([]Change, error) {
	// Every untracked file, not folders folded into one entry: a flood of
	// them means a .gitignore entry is missing, which is worth seeing.
	out, err := Git(ctx, dir, "status", "--porcelain=v2", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var cs []Change
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case '1', '2':
			n := 9
			if f[0] == '2' {
				n = 10
			}
			parts := strings.SplitN(f, " ", n)
			if len(parts) != n {
				continue
			}
			xy, path, orig := parts[1], parts[n-1], ""
			if f[0] == '2' && i+1 < len(fields) {
				i++
				orig = fields[i]
			}
			if xy[0] != '.' {
				cs = append(cs, Change{Path: path, Orig: orig, Kind: Staged, Code: xy[0]})
			}
			if xy[1] != '.' {
				cs = append(cs, Change{Path: path, Kind: Unstaged, Code: xy[1]})
			}
		case 'u':
			if parts := strings.SplitN(f, " ", 11); len(parts) == 11 {
				cs = append(cs, Change{Path: parts[10], Kind: Conflicted, Code: 'U', XY: parts[1]})
			}
		case '?':
			cs = append(cs, Change{Path: f[2:], Kind: Untracked, Code: '?'})
		}
	}
	slices.SortStableFunc(cs, func(a, b Change) int {
		if a.Kind != b.Kind {
			return int(a.Kind) - int(b.Kind)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return cs, nil
}

// diffLimit caps a diff or new file shown, in bytes; a generated file can be
// megabytes.
const diffLimit = 512 << 10

// Diff gives the change as a unified diff; an untracked file is shown whole
// as added lines. Whole also gives the rest of the file as context, for
// showing the change inside the file.
func Diff(ctx context.Context, dir string, c Change, whole bool) (string, error) {
	if c.Kind == Untracked {
		return newFile(filepath.Join(dir, filepath.FromSlash(c.Path)))
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "-M"}
	if whole {
		args = append(args, wholeFile)
	}
	if c.Kind == Staged {
		args = append(args, "--cached")
	}
	args = append(args, "--", c.Path)
	if c.Orig != "" {
		args = append(args, c.Orig)
	}
	out, err := Git(ctx, dir, args...)
	if len(out) > diffLimit {
		out = out[:diffLimit] + "\n… cut at 512 KB"
	}
	return out, err
}

func newFile(path string) (string, error) {
	text, cut, ok, err := ReadFile(path)
	if err != nil || !ok {
		if err == nil {
			return "Binary file, not shown", nil
		}
		return "", err
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var out strings.Builder
	if len(lines) == 1 {
		out.WriteString("new file, 1 line\n")
	} else {
		fmt.Fprintf(&out, "new file, %d lines\n", len(lines))
	}
	for _, l := range lines {
		out.WriteString("+" + l + "\n")
	}
	if cut {
		out.WriteString("… cut at 512 KB")
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// wholeFile is a context size past any file shown (512 KB at most), so a diff
// carries the whole file.
const wholeFile = "-U1000000"

// FileDiff is a file's changes against the last commit, staged and not, with
// the whole file as context; empty when it has none. Before the first commit
// the file is all new.
func FileDiff(ctx context.Context, dir, path string) (string, error) {
	if !HasHead(ctx, dir) {
		return newFile(filepath.Join(dir, filepath.FromSlash(path)))
	}
	out, err := Git(ctx, dir, "diff", "--no-color", "--no-ext-diff", wholeFile, "HEAD", "--", path)
	if len(out) > diffLimit {
		out = out[:diffLimit] + "\n… cut at 512 KB"
	}
	return out, err
}

// Ignored lists what .gitignore and friends exclude, a directory as one entry
// ending in "/", paths slash-separated from the repository top.
func Ignored(ctx context.Context, dir string) ([]string, error) {
	out, err := Git(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var paths []string
	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// ReadFile reads up to the diff limit of a file for showing it; binary files
// give ok false.
func ReadFile(path string) (text string, cut, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, false, err
	}
	defer f.Close()
	b := make([]byte, diffLimit+1)
	n, _ := f.Read(b)
	b = b[:n]
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b[:max(0, n-utf8.UTFMax)]) {
		return "", false, false, nil
	}
	if n > diffLimit {
		return string(b[:diffLimit]), true, true, nil
	}
	return string(b), false, true, nil
}
