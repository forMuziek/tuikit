package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

type (
	ignoredMsg struct {
		root    string
		ignored []string
	}
	fileMsg struct {
		path, text string
		diff, ok   bool // diff: text is a diff; ok false: binary
		err        error
	}
)

// FileTree is the files view of the middle pane: the selected entry's folder
// as a widget.FileTree, ignored files faint, each file with its git state and
// each folder holding changes with a dot. Only .git is left out.
type FileTree struct {
	widget.FileTree
	shell   *Shell
	ignored []string
	// shown is the file whose content the details have, and how.
	shown fileMsg
}

func newFileTree(s *Shell) *FileTree {
	t := &FileTree{shell: s}
	t.OnMove = func(*tui.Ctx, widget.FileNode) tea.Cmd {
		s.showDetails()
		return t.loadFile()
	}
	t.OnOpen = func(ctx *tui.Ctx, _ widget.FileNode) tea.Cmd {
		ctx.Focus("details")
		return nil
	}
	t.Dim = t.isIgnored
	t.Detail = func(n widget.FileNode) string {
		files, dirty := t.states()
		switch {
		case t.isIgnored(n):
			return "ignored"
		case n.Dir && dirty[n.Rel]:
			return "•"
		case n.Dir:
			return ""
		}
		return files[n.Rel]
	}
	return t
}

func (t *FileTree) Title() string {
	if e, ok := t.shell.list.Selected(); ok && e.Kind != repo.Missing {
		return t.shell.label(e) + " · files"
	}
	return "Files"
}

// reset points the tree at root and asks git what it ignores there.
func (t *FileTree) reset(root string) tea.Cmd {
	if root != t.Root {
		t.ignored = nil
	}
	t.SetRoot(root)
	if root == "" || !repo.IsRepo(root) {
		return nil
	}
	return t.shell.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ig, _ := repo.Ignored(ctx, root)
		return ignoredMsg{root, ig}
	})
}

func (t *FileTree) isIgnored(n widget.FileNode) bool {
	for _, ig := range t.ignored {
		if n.Rel == ig || n.Dir && n.Rel+"/" == ig || strings.HasSuffix(ig, "/") && strings.HasPrefix(n.Rel, ig) {
			return true
		}
	}
	return false
}

// states maps paths to what git says of them, from the changes view's data
// when it is for this tree; dirty holds the folders with changes inside.
func (t *FileTree) states() (files map[string]string, dirty map[string]bool) {
	s := t.shell
	files, dirty = map[string]string{}, map[string]bool{}
	if s.chPath != t.Root {
		return
	}
	for _, r := range s.changes.Items {
		if r.header != "" {
			continue
		}
		word := codeWords[r.c.Code]
		if r.c.Kind == repo.Staged && r.c.Code == 'A' {
			word = "added"
		}
		if _, seen := files[r.c.Path]; !seen || r.c.Kind == repo.Conflicted {
			files[r.c.Path] = word
		}
		for _, d := range widget.Parents(r.c.Path) {
			dirty[d] = true
		}
	}
	return
}

func (t *FileTree) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	s := t.shell
	switch m := msg.(type) {
	case tui.FocusMsg:
		s.lastList, s.lastPane = "files", "files"
		s.showDetails()
		return t.loadFile()
	case tea.KeyPressMsg:
		if ctx.Focused() && m.String() == "esc" {
			ctx.Stop()
			ctx.Focus("entries")
			return nil
		}
	}
	return t.FileTree.Update(ctx, msg)
}

// loadFile reads the selected file for the details: a changed file of a
// repository as its diff against the last commit, any other as text.
func (t *FileTree) loadFile() tea.Cmd {
	n, ok := t.Selected()
	if !ok || n.Dir {
		return nil
	}
	files, _ := t.states()
	changed := files[n.Rel] != "" && files[n.Rel] != "new"
	root := t.Root
	return t.shell.job(func() tea.Msg {
		if changed {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			d, err := repo.FileDiff(ctx, root, n.Rel)
			if err == nil && d != "" {
				return fileMsg{path: n.Path, text: d, diff: true, ok: true}
			}
		}
		text, cut, ok, err := repo.ReadFile(n.Path)
		if cut {
			text += "\n… cut at 512 KB"
		}
		return fileMsg{path: n.Path, text: text, ok: ok, err: err}
	})
}

// details reads outside in: the path and its state, then the content.
func (t *FileTree) details() string {
	n, ok := t.Selected()
	if !ok {
		return faint.Render("An empty folder.")
	}
	var b strings.Builder
	b.WriteString(bold.Render(n.Rel) + "\n")
	files, dirty := t.states()
	state := files[n.Rel]
	switch {
	case t.isIgnored(n):
		state = "ignored by git"
	case n.Dir && dirty[n.Rel]:
		state = "folder with changes inside"
	case n.Dir:
		state = "folder"
	case state == "" && repo.IsRepo(t.Root):
		state = "unchanged"
	}
	if state != "" {
		b.WriteString(faint.Render(state) + "\n")
	}
	if n.Dir {
		kids, _ := os.ReadDir(n.Path)
		b.WriteString(faint.Render(fmt.Sprintf("%d entries · enter or → opens it", len(kids))))
		return b.String()
	}
	sh := t.shown
	switch {
	case sh.path != n.Path:
	case sh.err != nil:
		b.WriteString("\nReading failed: " + sh.err.Error())
	case !sh.ok:
		b.WriteString("\nBinary file, not shown")
	case sh.diff:
		b.WriteString("\n")
		t.shell.diffBlock(&b, n.Rel, sh.text)
	default:
		b.WriteString("\n" + numbered(n.Rel, sh.text))
	}
	return strings.TrimRight(b.String(), "\n")
}

// numbered shows text syntax highlighted, with faint line numbers, tabs as
// four spaces.
func numbered(name, text string) string {
	lines := widget.Highlight(name, strings.TrimRight(text, "\n"))
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = faint.Render(fmt.Sprintf("%4d", i+1)) + "  " + l.Render(nil, widget.MarkNone, false)
	}
	return strings.Join(out, "\n")
}
