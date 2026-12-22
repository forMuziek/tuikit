// Command tt (tuitui) lists the tools at hand, these and any added by path or
// by folder, with what each is for, and runs the chosen one full screen or in
// tabs of split panes.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
	"tui/host"
	"tui/widget"
)

var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
)

type (
	ranMsg struct {
		name string
		err  error
	}
	// focusMsg moves focus from code that has no Ctx at hand.
	focusMsg struct{ id string }
)

// Shell holds the catalog and the keys that change it.
type Shell struct {
	cfgPath string
	cfg     host.Config
	binDir  string
	all     []host.Entry
	filter  string
	start   tea.Cmd // what -layout opened, run once the program starts

	list    *Launcher
	bar     *widget.StatusBar
	menu    *widget.Menu
	menuBox *tui.Node
	dirs    *widget.DirPicker
	dirsBox *tui.Node
	pick    *widget.Menu
	pickBox *tui.Node
	// back is the view a popup returns focus to: "tools" or "panes".
	back     string
	ws       *Workspace
	toolsBox *tui.Node
	wsBox    *tui.Node
}

func (s *Shell) Render(*tui.Ctx, int, int) string { return "" }

func (s *Shell) Init() tea.Cmd { return s.start }

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if f, ok := msg.(focusMsg); ok {
		ctx.Focus(f.id)
		return nil
	}
	m, ok := msg.(ranMsg)
	if !ok {
		return nil
	}
	s.reload()
	if m.err != nil {
		return s.bar.Say(m.name + " ended: " + m.err.Error())
	}
	return nil
}

// reload rediscovers the tools and filters them again, keeping the cursor on
// the tool it was on.
func (s *Shell) reload() {
	s.all = host.Discover(s.binDir, s.cfg)
	s.refilter()
}

func (s *Shell) refilter() {
	s.list.SetItems(host.Filter(s.all, s.filter), func(a, b host.Entry) bool { return a.ID == b.ID })
}

func (s *Shell) save(note string) tea.Cmd {
	if err := host.SaveConfig(s.cfgPath, s.cfg); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	s.reload()
	return s.bar.Say(note)
}

func (s *Shell) run(e host.Entry) tea.Cmd {
	if !e.Found {
		return s.bar.Say(e.DisplayName() + " is not found: " + where(e))
	}
	name := e.DisplayName()
	return tea.ExecProcess(e.Command(), func(err error) tea.Msg { return ranMsg{name, err} })
}

// where is the path a tool was looked for at: a built-in one has none, being
// looked up by name beside tt.
func where(e host.Entry) string {
	if e.Path != "" {
		return e.Path
	}
	return e.ID + " (not installed)"
}

// edit asks for an external tool's path, name, arguments and description in
// turn, prefilled from t, and saves it. The ID stays once given, so an edit
// renames without leaving a copy behind.
func (s *Shell) edit(ctx *tui.Ctx, t host.Tool) {
	s.bar.Ask(ctx, "Path: ", "the program, full path or a name on PATH", t.Path, 0, func(ctx *tui.Ctx, path string) tea.Cmd {
		if path == "" {
			return s.bar.Say("Cancelled: no path")
		}
		t.Path = path
		if t.Name == "" {
			t.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		s.bar.Ask(ctx, "Name: ", "as listed", t.Name, 0, func(ctx *tui.Ctx, name string) tea.Cmd {
			if name == "" {
				return s.bar.Say("Cancelled: no name")
			}
			t.Name = name
			s.bar.Ask(ctx, "Arguments: ", "optional, space separated", strings.Join(t.Args, " "), 0, func(ctx *tui.Ctx, args string) tea.Cmd {
				t.Args = strings.Fields(args)
				s.bar.Ask(ctx, "Description: ", "what it is for, one line", t.Description, 0, func(_ *tui.Ctx, d string) tea.Cmd {
					t.Description = d
					if t.ID == "" {
						t.ID = s.freeID(host.Slug(t.Name))
					}
					s.cfg.UpsertTool(t)
					return s.save("Saved " + t.Name)
				})
				return nil
			})
			return nil
		})
		return nil
	})
}

// freeID is id, or id-2, id-3… when a listed tool has it: UpsertTool would
// otherwise replace that tool with the one being added.
func (s *Shell) freeID(id string) string {
	taken := func(id string) bool {
		return slices.ContainsFunc(s.all, func(e host.Entry) bool { return strings.EqualFold(e.ID, id) })
	}
	free := id
	for n := 2; taken(free); n++ {
		free = fmt.Sprintf("%s-%d", id, n)
	}
	return free
}

// addFolder picks a folder whose programs are listed from then on, read
// again on every start, and asks the group they are listed under.
func (s *Shell) addFolder(ctx *tui.Ctx) {
	from, _ := os.UserHomeDir()
	if n := len(s.cfg.Dirs); n > 0 {
		from = s.cfg.Dirs[n-1].Path
	}
	s.dirs.Prompt = "Add the programs in"
	s.dirs.Mark = func(p string) string {
		if slices.ContainsFunc(s.cfg.Dirs, func(d host.ToolDir) bool { return d.Path == p }) {
			return "added"
		}
		if _, err := os.Stat(filepath.Join(p, "tools.yaml")); err == nil {
			return "tools.yaml"
		}
		return ""
	}
	s.dirs.OnPick = func(ctx *tui.Ctx, dir string) tea.Cmd {
		s.bar.Ask(ctx, "Group: ", "listed beside each of its tools", filepath.Base(dir), 0, func(_ *tui.Ctx, group string) tea.Cmd {
			s.cfg.UpsertDir(host.ToolDir{Path: dir, Group: group})
			return s.save("Listing the programs in " + dir)
		})
		return nil
	}
	s.dirs.Open(from)
	s.dirsBox.Style.Display = tui.DisplayFlex
	ctx.Focus("dirs")
}

// remove takes a tool added here off the list, or for a tool from an added
// folder, the folder.
func (s *Shell) remove(ctx *tui.Ctx, e host.Entry) tea.Cmd {
	switch {
	case e.DirSource != "":
		s.bar.Confirm(ctx, "Stop listing the programs in "+e.DirSource+"? (nothing is deleted)", func(*tui.Ctx) tea.Cmd {
			s.cfg.RemoveDir(e.DirSource)
			return s.save("No longer listing " + e.DirSource)
		})
	case e.Source == host.SourceExternal:
		s.bar.Confirm(ctx, "Remove "+e.DisplayName()+" from the list? (the program stays)", func(*tui.Ctx) tea.Cmd {
			s.cfg.RemoveTool(e.ID)
			return s.save("Removed " + e.DisplayName())
		})
	default:
		return s.bar.Say(e.DisplayName() + " comes from the install; it goes when it is uninstalled")
	}
	return nil
}

func (s *Shell) openMenu(ctx *tui.Ctx) {
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
}

func (s *Shell) showTools() tea.Cmd {
	s.back = "tools"
	s.toolsBox.Style.Display, s.wsBox.Style.Display = tui.DisplayFlex, tui.DisplayNone
	return func() tea.Msg { return focusMsg{"tools"} }
}

func (s *Shell) showWorkspace() tea.Cmd {
	s.back = "panes"
	s.toolsBox.Style.Display, s.wsBox.Style.Display = tui.DisplayNone, tui.DisplayFlex
	return func() tea.Msg { return focusMsg{"panes"} }
}

// choose opens the picker popup with items; Esc puts focus back.
func (s *Shell) choose(ctx *tui.Ctx, title string, items []widget.MenuItem) {
	s.pickBox.Title = title
	s.pick.SetItems(items)
	s.pickBox.Style.Display = tui.DisplayFlex
	ctx.Focus("pick")
}

// pickTool asks which tool to open, from those found, and hands it to do.
func (s *Shell) pickTool(ctx *tui.Ctx, title string, do func(e host.Entry) tea.Cmd) {
	var items []widget.MenuItem
	for _, e := range s.all {
		if e.Found {
			items = append(items, widget.MenuItem{Label: e.DisplayName(), Group: e.Group, Do: func(*tui.Ctx) tea.Cmd { return do(e) }})
		}
	}
	s.choose(ctx, title, items)
}

func (s *Shell) pickLayout(ctx *tui.Ctx) tea.Cmd {
	if len(s.cfg.Layouts) == 0 {
		return s.bar.Say("No saved layouts: in the panes, " + s.ws.leader + " then S saves one")
	}
	var items []widget.MenuItem
	for _, l := range s.cfg.Layouts {
		items = append(items, widget.MenuItem{Label: l.Name, Do: func(*tui.Ctx) tea.Cmd { return s.ws.openLayout(l) }})
	}
	s.choose(ctx, "Open a layout", items)
	return nil
}

// saveLayout asks a name and saves the open tabs under it, replacing a
// layout of that name.
func (s *Shell) saveLayout(ctx *tui.Ctx) {
	if len(s.ws.tabs) == 0 {
		return
	}
	s.bar.Ask(ctx, "Save layout as: ", "name", "", 0, func(_ *tui.Ctx, name string) tea.Cmd {
		if name == "" {
			return s.bar.Say("Cancelled: no name")
		}
		s.cfg.UpsertLayout(s.ws.layout(name))
		return s.save("Saved layout " + name + "; L in the tools opens it, or tt -layout " + name)
	})
}

// Launcher is the tool list. Letters are keys; / filters, and while it does,
// typing goes to the filter.
type Launcher struct {
	widget.List[host.Entry]
	shell     *Shell
	filtering bool
}

func (l *Launcher) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return l.List.Update(ctx, msg)
	}
	if l.filtering {
		if cmd, done := l.typed(ctx, k); done {
			return cmd
		}
		return l.List.Update(ctx, msg)
	}
	if cmd, done := l.key(ctx, k.String()); done {
		ctx.Stop()
		return cmd
	}
	return l.List.Update(ctx, msg)
}

// typed handles a key while filtering: text and backspace edit the filter,
// enter keeps it, esc drops it; arrows still move the cursor.
func (l *Launcher) typed(ctx *tui.Ctx, k tea.KeyPressMsg) (tea.Cmd, bool) {
	s := l.shell
	switch key := k.String(); {
	case key == "enter":
		l.filtering = false
	case key == "esc":
		l.filtering, s.filter = false, ""
		s.refilter()
	case key == "backspace":
		if r := []rune(s.filter); len(r) > 0 {
			s.filter = string(r[:len(r)-1])
			s.refilter()
		}
	case k.Text != "" && k.Mod&^tea.ModShift == 0:
		s.filter += k.Text
		s.refilter()
	default:
		return nil, false
	}
	ctx.Stop()
	return nil, true
}

func (l *Launcher) key(ctx *tui.Ctx, key string) (tea.Cmd, bool) {
	s := l.shell
	e, have := l.Selected()
	switch key {
	case "q":
		return tea.Quit, true
	case "/":
		l.filtering = true
	case "esc":
		if s.filter == "" {
			return nil, false
		}
		s.filter = ""
		s.refilter()
	case "a":
		s.edit(ctx, host.Tool{})
	case "A":
		s.addFolder(ctx)
	case "e":
		switch {
		case !have:
		case e.DirSource != "":
			return s.bar.Say(e.DisplayName() + " comes from " + e.DirSource + "; d stops listing that folder"), true
		case e.Source != host.SourceExternal:
			return s.bar.Say(e.DisplayName() + " comes from the install; a adds another program"), true
		default:
			s.edit(ctx, e.Tool)
		}
	case "d":
		if have {
			return s.remove(ctx, e), true
		}
	case "t":
		if have {
			return s.ws.open(e), true
		}
	case "L":
		return s.pickLayout(ctx), true
	case s.ws.leader:
		if len(s.ws.tabs) == 0 {
			return s.bar.Say("No tabs open: t opens the selected tool in one"), true
		}
		return s.showWorkspace(), true
	case "ctrl+p", "?":
		s.openMenu(ctx)
	default:
		return nil, false
	}
	return nil, true
}

// Title carries the filter, with a cursor while it is being typed.
func (l *Launcher) Title() string {
	switch {
	case l.filtering:
		return "Tools / " + l.shell.filter + "▏"
	case l.shell.filter != "":
		return "Tools / " + l.shell.filter
	}
	return "Tools"
}

// Details are the selected tool spelled out.
type Details struct{ shell *Shell }

func (*Details) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

func (d *Details) Render(_ *tui.Ctx, w, _ int) string {
	e, ok := d.shell.list.Selected()
	if !ok {
		if len(d.shell.all) == 0 {
			return faint.Render("No tools found. a adds a program, A a folder of them.")
		}
		return faint.Render("Nothing matches the filter. esc clears it.")
	}
	lines := []string{bold.Render(e.DisplayName())}
	if e.Description != "" {
		lines = append(lines, lipgloss.NewStyle().Width(w).Render(e.Description))
	}
	lines = append(lines, "")
	row := func(k, v string) { lines = append(lines, faint.Render(fmt.Sprintf("%-10s", k))+v) }
	if e.Found {
		row("Runs", e.Resolved)
	} else {
		row("Runs", where(e)+faint.Render(" · not found"))
	}
	if len(e.Args) > 0 {
		row("Arguments", strings.Join(e.Args, " "))
	}
	if e.Dir != "" {
		row("In", e.Dir)
	}
	switch {
	case e.DirSource != "":
		row("Added", "with the folder "+e.DirSource+" · d stops listing it")
	case e.Source == host.SourceExternal:
		row("Added", "here · e changes, d removes")
	default:
		row("Added", "by the install")
	}
	if e.Keys != "" {
		lines = append(lines, "", e.Keys)
	}
	return strings.Join(lines, "\n")
}

func tree(s *Shell) *tui.Node {
	s.list = &Launcher{shell: s}
	s.list.Row = func(e host.Entry, w int) string {
		detail := e.Group
		if e.Source == host.SourceExternal && detail == "" {
			detail = "added"
		}
		line := widget.Line(e.DisplayName(), faint.Render(detail), w)
		if !e.Found {
			line = faint.Render(line)
		}
		return line
	}
	s.list.OnEnter = func(_ *tui.Ctx, e host.Entry) tea.Cmd { return s.run(e) }
	s.bar = &widget.StatusBar{ID: "status",
		HintsFor: func(ctx *tui.Ctx) string {
			switch {
			case ctx.FocusedID() == "panes" && (s.ws.armed || s.ws.resizing):
				return s.ws.leaderHints()
			case ctx.FocusedID() == "panes":
				return s.ws.leader + " then a key: split, focus, tabs, tools, quit"
			case s.list.filtering:
				return "type to filter · enter keep · esc clear"
			}
			return "enter run · t in a tab · / filter · a add · A add folder · e edit · d remove · L layouts · ctrl+p commands · q quit"
		},
		OnClose: func(ctx *tui.Ctx) { ctx.Focus(s.back) }}
	selected := func(do func(ctx *tui.Ctx, e host.Entry) tea.Cmd) func(ctx *tui.Ctx) tea.Cmd {
		return func(ctx *tui.Ctx) tea.Cmd {
			if e, ok := s.list.Selected(); ok {
				return do(ctx, e)
			}
			return s.bar.Say("No tool selected")
		}
	}
	keyed := func(key string) func(ctx *tui.Ctx) tea.Cmd {
		return func(ctx *tui.Ctx) tea.Cmd {
			cmd, _ := s.list.key(ctx, key)
			return cmd
		}
	}
	s.menu = widget.NewMenu(
		widget.MenuItem{Label: "Run full screen", Key: "enter", Do: selected(func(_ *tui.Ctx, e host.Entry) tea.Cmd { return s.run(e) })},
		widget.MenuItem{Label: "Open in a tab", Key: "t", Do: keyed("t")},
		widget.MenuItem{Label: "Open a layout…", Key: "L", Do: keyed("L")},
		widget.MenuItem{Label: "Filter", Key: "/", Do: keyed("/")},
		widget.MenuItem{Label: "Add a program…", Key: "a", Do: keyed("a")},
		widget.MenuItem{Label: "Add a folder of programs…", Key: "A", Do: keyed("A")},
		widget.MenuItem{Label: "Edit…", Key: "e", Do: keyed("e")},
		widget.MenuItem{Label: "Remove…", Key: "d", Do: selected(s.remove)},
		widget.MenuItem{Label: "Quit", Key: "q", Do: func(*tui.Ctx) tea.Cmd { return tea.Quit }},
	)
	s.menu.OnClose = func(ctx *tui.Ctx) {
		s.menuBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.back)
	}
	s.dirs = &widget.DirPicker{OnClose: func(ctx *tui.Ctx) {
		s.dirsBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.back)
	}}
	s.pick = widget.NewMenu()
	s.pick.OnClose = func(ctx *tui.Ctx) {
		s.pickBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.back)
	}
	popup := func(title, id string, c tui.Component) *tui.Node {
		return tui.El(c, tui.ID(id), tui.Title(title), tui.With(func(st *tui.Style) {
			st.Float, st.Border, st.Display = true, true, tui.DisplayNone
			st.Padding = tui.Edges{Left: 1, Right: 1}
		}))
	}
	s.menuBox = popup("Commands", "menu", s.menu)
	s.dirsBox = popup("", "dirs", s.dirs)
	s.pickBox = popup("", "pick", s.pick)
	pane := func(grow int) tui.Option {
		return tui.With(func(st *tui.Style) { st.Border, st.Grow = true, grow; st.Padding = tui.Edges{Left: 1, Right: 1} })
	}
	s.toolsBox = tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Direction, st.Grow = tui.Row, 1 }), tui.Kids(
		tui.El(s.list, tui.ID("tools"), pane(1)),
		tui.El(&Details{shell: s}, tui.Title("Details"), pane(2)),
	))
	s.wsBox = tui.El(s.ws, tui.ID("panes"), tui.With(func(st *tui.Style) { st.Grow, st.Display = 1, tui.DisplayNone }))
	return tui.El(s, tui.Kids(
		s.toolsBox,
		s.wsBox,
		tui.El(s.bar, tui.ID("status"), tui.With(func(st *tui.Style) { st.Padding = tui.Edges{Left: 1, Right: 1} })),
		s.menuBox,
		s.dirsBox,
		s.pickBox,
	))
}

func main() {
	cfgPath := flag.String("config", "", "settings file (default: user config dir, tui/tt.yaml)")
	layout := flag.String("layout", "", "open this saved layout")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: tt [-config file] [-layout name | tool [args...]]")
		flag.PrintDefaults()
	}
	flag.Parse()
	code, err := run(*cfgPath, *layout, flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

// run opens the launcher, or with a tool named runs that one directly, as if
// it had been started itself, and passes on its exit code.
func run(cfgPath, layout string, args []string) (int, error) {
	s, err := setup(cfgPath)
	if err != nil {
		return 0, err
	}
	if len(args) > 0 {
		e, ok := host.Find(host.Discover(s.binDir, s.cfg), args[0])
		if !ok {
			return 0, fmt.Errorf("no tool called %q; tt alone lists them", args[0])
		}
		if !e.Found {
			return 0, fmt.Errorf("%s is not found: %s", e.DisplayName(), where(e))
		}
		cmd := e.Command()
		cmd.Args = append(cmd.Args, args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err := cmd.Run()
		if x, ok := err.(*exec.ExitError); ok {
			return x.ExitCode(), nil
		}
		return 0, err
	}
	root := tree(s)
	s.reload()
	if layout != "" {
		l, ok := host.FindLayout(s.cfg, layout)
		if !ok {
			return 0, fmt.Errorf("no layout called %q in %s", layout, s.cfgPath)
		}
		s.start = s.ws.openLayout(l)
	}
	_, err = tea.NewProgram(tui.New(root)).Run()
	s.ws.closeAll()
	return 0, err
}

// setup loads tt.yaml. Before tt was tt it was tuitui: with no tt.yaml yet,
// tuitui.yaml beside it is read, and the first save writes tt.yaml.
func setup(cfgPath string) (*Shell, error) {
	if cfgPath == "" {
		p, err := host.DefaultConfigPath()
		if err != nil {
			return nil, err
		}
		cfgPath = p
	}
	from := cfgPath
	if _, err := os.Stat(cfgPath); errors.Is(err, fs.ErrNotExist) {
		if old := filepath.Join(filepath.Dir(cfgPath), "tuitui.yaml"); old != cfgPath {
			if _, err := os.Stat(old); err == nil {
				from = old
			}
		}
	}
	cfg, err := host.LoadConfig(from)
	if err != nil {
		return nil, err
	}
	s := &Shell{cfgPath: cfgPath, cfg: cfg, binDir: host.DefaultBinDir(), back: "tools"}
	leader := cfg.Leader
	if leader == "" {
		leader = "ctrl+b"
	}
	s.ws = &Workspace{shell: s, leader: leader, terms: map[int]*widget.Terminal{}, names: map[int]string{}}
	return s, nil
}
