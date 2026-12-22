package widget

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
)

// FileNode is a file or folder in a FileTree.
type FileNode struct {
	Path  string // on disk
	Rel   string // slash-separated, from the tree's root
	Dir   bool
	Depth int
}

// FileTree shows a folder as an expandable tree, folders first, each level
// by name. Space or Enter folds a folder (Enter on a file runs OnOpen), → opens
// it or steps into it, ← closes it or goes to the parent; at the top level ←
// is left for the app.
type FileTree struct {
	List[FileNode]
	// Root is the folder shown; empty shows the drives (Windows), each
	// openable like a folder.
	Root string
	// Show picks the entries listed; nil lists all but .git.
	Show func(name string, dir bool) bool
	// Detail is a row's right-hand text; Dim draws the row faint.
	Detail func(FileNode) string
	Dim    func(FileNode) bool
	OnOpen func(ctx *tui.Ctx, n FileNode) tea.Cmd
	open   map[string]bool
}

// SetRoot shows root, all folded when it differs from the last one.
func (t *FileTree) SetRoot(root string) {
	if root != t.Root || t.open == nil {
		t.Root, t.open = root, map[string]bool{}
	}
	t.Rebuild()
}

func (t *FileTree) IsOpen(rel string) bool { return t.open[rel] }

// Toggle folds or unfolds a folder.
func (t *FileTree) Toggle(n FileNode) {
	if n.Dir {
		t.open[n.Rel] = !t.open[n.Rel]
		t.Rebuild()
	}
}

// Rebuild reads the open part of the tree again, keeping the cursor on the
// same path.
func (t *FileTree) Rebuild() {
	show := t.Show
	if show == nil {
		show = func(name string, _ bool) bool { return name != ".git" }
	}
	var nodes []FileNode
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		kids, _ := os.ReadDir(dir)
		slices.SortFunc(kids, func(a, b os.DirEntry) int {
			if a.IsDir() != b.IsDir() {
				if a.IsDir() {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
		})
		for _, k := range kids {
			if !show(k.Name(), k.IsDir()) {
				continue
			}
			r := k.Name()
			if rel != "" {
				r = rel + "/" + r
			}
			n := FileNode{Path: filepath.Join(dir, k.Name()), Rel: r, Dir: k.IsDir(), Depth: depth}
			nodes = append(nodes, n)
			if n.Dir && t.open[n.Rel] {
				walk(n.Path, n.Rel, depth+1)
			}
		}
	}
	if t.Root != "" {
		walk(t.Root, "", 0)
	} else {
		for _, d := range listDrives() {
			n := FileNode{Path: d, Rel: driveRel(d), Dir: true}
			nodes = append(nodes, n)
			if t.open[n.Rel] {
				walk(d, n.Rel, 1)
			}
		}
	}
	if t.Row == nil {
		t.Row = t.row
	}
	t.SetItems(nodes, func(a, b FileNode) bool { return a.Rel == b.Rel })
}

// Parents lists the folders above a Rel path, nearest first: "C:/a/b" gives
// "C:/a" and "C:". Rel paths are slash paths, walked with package path: on
// Windows filepath.Dir("C:") is "C:." and its own parent, which looped
// forever.
func Parents(rel string) []string {
	var out []string
	for d := path.Dir(rel); d != "." && d != "/" && d != rel; d = path.Dir(d) {
		out = append(out, d)
		rel = d
	}
	return out
}

// driveRel names a drive in Rel paths: "C:" for C:\.
func driveRel(d string) string { return strings.TrimRight(filepath.ToSlash(d), "/") }

// rel is path's Rel under the root, or under its drive when the root is the
// drive list; false when it is not there.
func (t *FileTree) rel(path string) (string, bool) {
	if t.Root == "" {
		for _, d := range listDrives() {
			if path == d || strings.HasPrefix(path, strings.TrimRight(d, `\/`)+string(filepath.Separator)) {
				rest := strings.TrimLeft(strings.TrimPrefix(path, strings.TrimRight(d, `\/`)), `\/`)
				if rest == "" {
					return driveRel(d), true
				}
				return driveRel(d) + "/" + filepath.ToSlash(rest), true
			}
		}
		return "", false
	}
	rel, err := filepath.Rel(t.Root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// Up shows the folder above the root, the cursor on the one it came from;
// above a drive's root, the list of drives (Windows). False at the top.
func (t *FileTree) Up() bool {
	from := t.Root
	switch {
	case from == "":
		return false
	case filepath.Dir(from) != from:
		t.SetRoot(filepath.Dir(from))
	case runtime.GOOS == "windows" || len(listDrives()) > 1:
		t.SetRoot("")
	default:
		return false
	}
	t.SelectPath(from)
	return true
}

// SelectPath opens the folders down to path and puts the cursor on it; false
// when it is not under the root or not listed.
func (t *FileTree) SelectPath(path string) bool {
	rel, ok := t.rel(path)
	if !ok {
		return false
	}
	for _, d := range Parents(rel) {
		t.open[d] = true
	}
	t.Rebuild()
	i := slices.IndexFunc(t.Items, func(n FileNode) bool { return n.Rel == rel })
	if i < 0 {
		return false
	}
	t.Select(i)
	return true
}

// Label is what a row shows of a node: its own name, or a drive's ("C:"),
// since the last part of C:\ is only the separator.
func (t *FileTree) Label(n FileNode) string {
	if t.Root == "" && n.Depth == 0 {
		return n.Rel
	}
	return filepath.Base(n.Path)
}

func (t *FileTree) row(n FileNode, w int) string {
	name := strings.Repeat("  ", n.Depth)
	switch {
	case n.Dir && t.open[n.Rel]:
		name += "▾ " + t.Label(n) + "/"
	case n.Dir:
		name += "▸ " + t.Label(n) + "/"
	default:
		name += "  " + t.Label(n)
	}
	detail := ""
	if t.Detail != nil {
		detail = t.Detail(n)
	}
	if t.Dim != nil && t.Dim(n) {
		name = placeholderStyle.Render(name)
	}
	return Line(name, placeholderStyle.Render(detail), w)
}

// moved tells the app the cursor moved by a fold or a step to the parent,
// which List itself does not report.
func (t *FileTree) moved(ctx *tui.Ctx) tea.Cmd {
	if n, ok := t.Selected(); ok && t.OnMove != nil {
		return t.OnMove(ctx, n)
	}
	return nil
}

func (t *FileTree) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if m, ok := msg.(tui.Click); ok && m.Button == tea.MouseLeft {
		// ▸ and ▾ fold; a double click folds a folder or opens a file.
		i, ok := t.RowAt(m.Y)
		if !ok {
			return nil
		}
		n := t.Items[i]
		onMark := n.Dir && m.X >= 2*n.Depth && m.X < 2*n.Depth+2
		if onMark || m.Count == 2 {
			ctx.Stop()
			old := t.Index()
			t.Select(i)
			var cmd tea.Cmd
			if i != old {
				cmd = t.moved(ctx)
			}
			switch {
			case n.Dir:
				t.Toggle(n)
			case t.OnOpen != nil:
				return tea.Batch(cmd, t.OnOpen(ctx, n))
			}
			return cmd
		}
		m.Count = 1
		return t.List.Update(ctx, m)
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return t.List.Update(ctx, msg)
	}
	n, have := t.Selected()
	switch k.String() {
	case "enter", "space":
		ctx.Stop()
		switch {
		case !have:
		case n.Dir:
			t.Toggle(n)
		case k.String() == "enter" && t.OnOpen != nil:
			return t.OnOpen(ctx, n)
		}
		return nil
	case "right", "l":
		if !have || !n.Dir {
			return nil
		}
		ctx.Stop()
		if !t.open[n.Rel] {
			t.Toggle(n)
			return nil
		}
		return t.List.Update(ctx, tea.KeyPressMsg{Code: tea.KeyDown})
	case "left", "h":
		switch {
		case !have:
		case n.Dir && t.open[n.Rel]:
			ctx.Stop()
			t.Toggle(n)
		case n.Depth > 0:
			ctx.Stop()
			parent := path.Dir(n.Rel)
			t.Select(slices.IndexFunc(t.Items, func(x FileNode) bool { return x.Rel == parent }))
			return t.moved(ctx)
		}
		return nil
	}
	return t.List.Update(ctx, msg)
}
