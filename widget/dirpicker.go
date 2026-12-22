package widget

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
)

// DirPicker browses directories to choose one, meant for a floating node.
// The first row picks the directory being shown; Enter on another row opens
// it, or picks it when Leaf says it is one (a repository, say). Right opens
// any row, Left or Backspace on an empty search goes up. Typing filters the
// rows; a typed or pasted absolute path jumps there on Enter.
type DirPicker struct {
	List[string]
	// Prompt starts the title, before the directory shown.
	Prompt string
	// Mark gives a row's detail text, such as "repo"; optional.
	Mark func(path string) string
	// Leaf reports directories Enter picks rather than opens; optional.
	Leaf    func(path string) bool
	OnPick  func(ctx *tui.Ctx, path string) tea.Cmd
	OnClose func(ctx *tui.Ctx)
	dir     string // "" is the list of drives on Windows
	all     []string
	query   Input
	err     string
}

// Open shows dir, or the nearest directory above it that exists.
func (p *DirPicker) Open(dir string) {
	for dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			dir = ""
			break
		}
		dir = up
	}
	p.query.Placeholder = "type to filter, or a path"
	p.Row = p.row
	p.cd(dir)
}

func (p *DirPicker) Dir() string { return p.dir }

func (p *DirPicker) Title() string {
	where := p.dir
	if where == "" {
		where = "drives"
	}
	return p.Prompt + " " + filepath.ToSlash(where)
}

// pickRow stands for the directory shown, as the first row.
const pickRow = "\x00"

func (p *DirPicker) cd(dir string) {
	p.dir, p.err = dir, ""
	p.all = p.all[:0]
	if dir == "" {
		p.all = drives()
	} else {
		kids, err := os.ReadDir(dir)
		if err != nil {
			p.err = err.Error()
		}
		for _, k := range kids {
			if k.IsDir() && k.Name() != ".git" {
				p.all = append(p.all, filepath.Join(dir, k.Name()))
			}
		}
		slices.SortFunc(p.all, func(a, b string) int {
			ba, bb := filepath.Base(a), filepath.Base(b)
			da, db := strings.HasPrefix(ba, "."), strings.HasPrefix(bb, ".")
			if da != db {
				if da {
					return 1
				}
				return -1
			}
			return strings.Compare(strings.ToLower(ba), strings.ToLower(bb))
		})
	}
	p.query.SetValue("")
	p.filter()
}

func (p *DirPicker) filter() {
	q := strings.ToLower(p.query.Value())
	var rows []string
	if p.dir != "" && q == "" {
		rows = append(rows, pickRow)
	}
	for _, d := range p.all {
		if strings.Contains(strings.ToLower(filepath.Base(d)), q) {
			rows = append(rows, d)
		}
	}
	p.List.SetItems(rows, nil)
}

// up goes to the parent, keeping the cursor on the directory just left.
func (p *DirPicker) up() {
	if p.dir == "" {
		return
	}
	from, parent := p.dir, filepath.Dir(p.dir)
	if parent == p.dir {
		if runtime.GOOS != "windows" {
			return
		}
		parent = ""
	}
	p.cd(parent)
	if i := slices.Index(p.Items, from); i >= 0 {
		p.i = i
	}
}

// listDrives is drives, swapped out in tests.
var listDrives = drives

func drives() []string {
	if runtime.GOOS != "windows" {
		return []string{string(filepath.Separator)}
	}
	var out []string
	for c := 'A'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		if _, err := os.Stat(d); err == nil {
			out = append(out, d)
		}
	}
	return out
}

func (p *DirPicker) close(ctx *tui.Ctx) {
	if p.OnClose != nil {
		p.OnClose(ctx)
	}
}

func (p *DirPicker) pick(ctx *tui.Ctx, dir string) tea.Cmd {
	p.close(ctx)
	if p.OnPick == nil {
		return nil
	}
	return p.OnPick(ctx, dir)
}

func (p *DirPicker) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Click:
		msg.Y-- // below the search line
		i, ok := p.RowAt(msg.Y)
		if !ok || msg.Button != tea.MouseLeft {
			return nil
		}
		ctx.Stop()
		p.Select(i)
		if msg.Count == 2 { // opens it, as →
			return func() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyRight} }
		}
		return nil
	case tui.Wheel:
		msg.Y--
		return p.List.Update(ctx, msg)
	case tui.Hover:
		msg.Y--
		p.List.Hover(ctx, msg)
		return nil
	case tea.PasteMsg:
		if ctx.Focused() {
			p.query.Update(ctx, msg)
			p.filter()
		}
		return nil
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			return nil
		}
		ctx.Stop()
		sel, have := p.Selected()
		switch msg.String() {
		case "ctrl+c":
			return tea.Quit
		case "esc":
			p.close(ctx)
		case "up", "down", "pgup", "pgdown", "home", "end":
			p.List.Update(ctx, msg)
		case "enter":
			if typed := strings.TrimSpace(p.query.Value()); filepath.IsAbs(typed) {
				if st, err := os.Stat(typed); err == nil && st.IsDir() {
					p.cd(filepath.Clean(typed))
				} else {
					p.err = "Not a directory: " + typed
				}
				return nil
			}
			switch {
			case !have:
			case sel == pickRow:
				return p.pick(ctx, p.dir)
			case p.Leaf != nil && p.Leaf(sel):
				return p.pick(ctx, sel)
			default:
				p.cd(sel)
			}
		case "right":
			if have && sel != pickRow && p.query.Value() == "" {
				p.cd(sel)
				return nil
			}
			p.query.Update(ctx, msg)
		case "left", "backspace":
			if p.query.Value() == "" {
				p.up()
				return nil
			}
			p.query.Update(ctx, msg)
			p.filter()
		default:
			before := p.query.Value()
			p.query.Update(ctx, msg)
			if p.query.Value() != before {
				p.filter()
			}
		}
	}
	return nil
}

func (p *DirPicker) row(d string, w int) string {
	if d == pickRow {
		return Line("✓ Use this directory", placeholderStyle.Render("enter"), w)
	}
	name := filepath.Base(d) + string(filepath.Separator)
	if p.dir == "" {
		name = d
	}
	detail := ""
	if p.Mark != nil {
		detail = p.Mark(d)
	}
	return Line(name, placeholderStyle.Render(detail), w)
}

func (p *DirPicker) Render(ctx *tui.Ctx, w, h int) string {
	top := p.query.Render(ctx, w, 1)
	if h < 3 {
		return top
	}
	foot := placeholderStyle.Render("→ open · ← up · esc cancel")
	if p.err != "" {
		foot = p.err
	}
	body := p.List.Render(ctx, w, h-2)
	if len(p.Items) == 0 {
		body = placeholderStyle.Render("No directories here")
	}
	return top + "\n" + body + strings.Repeat("\n", max(1, h-2-strings.Count(body, "\n"))) + foot
}

// Measure takes most of the screen: a directory can be long, and lists are.
func (p *DirPicker) Measure(maxW, maxH int) (int, int) {
	return min(maxW, max(50, maxW*6/10)), max(5, maxH*7/10)
}
