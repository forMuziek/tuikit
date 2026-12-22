// Command view shows pictures in the terminal as coloured characters: ASCII
// art, half blocks or Braille, for fun more than for use.
package main

import (
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/widget"
)

var picExts = []string{".png", ".jpg", ".jpeg", ".gif"}

type loadedMsg struct {
	path string
	img  image.Image
	err  error
}

// Viewer is the picture pane: the picture picked in the tree. Esc or ←
// goes back to the tree.
type Viewer struct {
	widget.Picture
	files []string
	i     int
	err   error
	bar   *widget.StatusBar
	// vid is the video playing, nil while showing a picture.
	vid *player
	// cols and rows are the size last drawn, for sizing video frames.
	cols, rows int
}

// show switches to path, taking its folder's pictures as the list ←→ go
// through.
func (v *Viewer) show(path string) tea.Cmd {
	if isVideo(path) {
		if v.vid != nil && v.vid.path == path {
			return nil
		}
		return v.playVideo(path)
	}
	v.stopVideo()
	files, i, err := pictures(path)
	if err != nil || len(files) == 0 || len(v.files) > 0 && v.files[v.i] == path {
		return nil
	}
	v.files, v.i, v.Image, v.err = files, i, nil, nil
	return v.load()
}

func (v *Viewer) Focusable() bool { return true }

func (v *Viewer) Title() string {
	if v.vid != nil {
		return v.videoTitle()
	}
	if len(v.files) == 0 {
		return "Picture"
	}
	t := fmt.Sprintf("%s · %d/%d · %s", filepath.Base(v.files[v.i]), v.i+1, len(v.files), v.modeName())
	if v.Image != nil {
		b := v.Image.Bounds()
		t += fmt.Sprintf(" · %d×%d", b.Dx(), b.Dy())
	}
	return t
}

func (v *Viewer) Init() tea.Cmd { return v.load() }

func (v *Viewer) load() tea.Cmd {
	if len(v.files) == 0 {
		return nil
	}
	path := v.files[v.i]
	return func() tea.Msg {
		f, err := os.Open(path)
		if err != nil {
			return loadedMsg{path, nil, err}
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		return loadedMsg{path, img, err}
	}
}

func (v *Viewer) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if cmd, ok := v.videoMsg(msg); ok {
		return cmd
	}
	switch m := msg.(type) {
	case loadedMsg:
		if len(v.files) > 0 && m.path == v.files[v.i] {
			v.Image, v.err = m.img, m.err
		}
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "esc":
			ctx.Stop()
			ctx.Focus("tree")
		case "space":
			ctx.Stop()
			return v.pause()
		}
	}
	return nil
}

// cycle switches the mode, from either pane.
func (v *Viewer) cycle() tea.Cmd {
	v.Mode = (v.Mode + 1) % widget.PictureModes
	return v.bar.Say("Mode: " + v.modeName())
}

// colour switches between colour and black and white.
func (v *Viewer) colour() tea.Cmd {
	v.Mono = !v.Mono
	return v.bar.Say("Mode: " + v.modeName())
}

// edges cycles plain, outlined and edges only.
func (v *Viewer) edges() tea.Cmd {
	v.Edges = (v.Edges + 1) % widget.EdgeStyles
	return v.bar.Say("Mode: " + v.modeName())
}

func (v *Viewer) modeName() string {
	name := widget.PictureModeNames[v.Mode]
	if v.Edges != widget.EdgesOff {
		name += " " + widget.EdgeStyleNames[v.Edges]
	}
	if v.Mono {
		name += " B&W"
	}
	return name
}

func (v *Viewer) Render(ctx *tui.Ctx, w, h int) string {
	v.cols, v.rows = w, h
	switch {
	case v.vid != nil && v.vid.err != nil:
		return "Cannot play " + filepath.Base(v.vid.path) + ": " + v.vid.err.Error()
	case v.vid != nil && v.Image == nil:
		return "Loading…"
	case v.vid != nil:
		// The picture above, the progress bar on the last line.
		v.rows = max(1, h-1)
		return v.Picture.Render(ctx, w, max(1, h-1)) + "\n" + v.vid.progress(w)
	case len(v.files) == 0:
		return "Pick a picture or video in the tree: PNG, JPEG, GIF; MP4, MKV, WebM, MOV, AVI."
	case v.err != nil:
		return "Cannot show " + filepath.Base(v.files[v.i]) + ": " + v.err.Error()
	case v.Image == nil:
		return "Loading…"
	}
	return v.Picture.Render(ctx, w, h)
}

// Shell is the root; it holds the tree, the picture and the status line,
// and the keys that work in both panes.
type Shell struct{ v *Viewer }

func (s Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "m":
			ctx.Stop()
			return s.v.cycle()
		case "c":
			ctx.Stop()
			return s.v.colour()
		case "e":
			ctx.Stop()
			return s.v.edges()
		case "p":
			ctx.Stop()
			return s.v.pause()
		case ",", ".", "<", ">":
			ctx.Stop()
			step := map[string]time.Duration{",": -seekStep, ".": seekStep, "<": -time.Minute, ">": time.Minute}[k.String()]
			return s.v.seek(step)
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
			if s.v.vid == nil {
				return nil
			}
			ctx.Stop()
			tenths := float64(k.String()[0] - '0')
			return s.v.seekTo(time.Duration(tenths / 10 * float64(s.v.vid.info.Duration)))
		case "t":
			ctx.Stop()
			return s.v.askTime(ctx)
		case "[", "]":
			ctx.Stop()
			if k.String() == "[" {
				return s.v.faster(-1)
			}
			return s.v.faster(1)
		case "q":
			ctx.Stop()
			s.v.stopVideo()
			return tea.Quit
		}
	}
	return nil
}

func (Shell) Render(*tui.Ctx, int, int) string { return "" }

// Tree is the folder browser: folders and pictures only. Backspace, or ← on
// the top level, moves its top to the parent folder and on to the drives, so
// browsing is not held to where view started; g goes to a typed or pasted
// path.
type Tree struct {
	widget.FileTree
	bar *widget.StatusBar
}

func (t *Tree) Title() string {
	if t.Root == "" {
		return "Drives"
	}
	return shortPath(t.Root)
}

func (t *Tree) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return t.FileTree.Update(ctx, msg)
	}
	n, have := t.Selected()
	switch key := k.String(); {
	case key == "g":
		ctx.Stop()
		t.bar.Ask(ctx, "Go to: ", "a folder or a picture", t.Root+string(filepath.Separator), 0,
			func(ctx *tui.Ctx, v string) tea.Cmd { return t.goTo(ctx, v) })
		return nil
	// Windows terminals may send Backspace as ctrl+h.
	case key == "backspace" || key == "ctrl+h",
		(key == "left" || key == "h") && (!have || n.Depth == 0 && !(n.Dir && t.IsOpen(n.Rel))):
		ctx.Stop()
		return t.up(ctx)
	}
	return t.FileTree.Update(ctx, msg)
}

// goTo shows a folder, or a picture's folder with the cursor on it.
func (t *Tree) goTo(ctx *tui.Ctx, raw string) tea.Cmd {
	path, err := filepath.Abs(raw)
	st, serr := os.Stat(path)
	if raw == "" || err != nil || serr != nil {
		return t.bar.Say("Not found: " + raw)
	}
	if st.IsDir() {
		t.SetRoot(path)
		return nil
	}
	t.SetRoot(filepath.Dir(path))
	t.SelectPath(path)
	if n, ok := t.Selected(); ok && t.OnMove != nil {
		return t.OnMove(ctx, n)
	}
	return nil
}

// up shows the parent folder, or the drives above a drive's root, the cursor
// on what it came from.
func (t *Tree) up(ctx *tui.Ctx) tea.Cmd {
	if !t.Up() {
		return nil
	}
	if t.OnMove != nil {
		if n, ok := t.Selected(); ok {
			return t.OnMove(ctx, n)
		}
	}
	return nil
}

// shortPath keeps the last two parts of a path for a title.
func shortPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) <= 2 {
		return p
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

func isPicture(name string) bool {
	return slices.Contains(picExts, strings.ToLower(filepath.Ext(name)))
}

// pictures lists what to show and where to start: the pictures in a folder,
// or in the folder of a given picture starting at it.
func pictures(arg string) ([]string, int, error) {
	if arg == "" {
		arg = "."
	}
	st, err := os.Stat(arg)
	if err != nil {
		return nil, 0, err
	}
	dir, start := arg, ""
	if !st.IsDir() {
		dir, start = filepath.Dir(arg), filepath.Base(arg)
	}
	kids, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var files []string
	for _, k := range kids {
		if !k.IsDir() && isPicture(k.Name()) {
			files = append(files, filepath.Join(dir, k.Name()))
		}
	}
	i := max(0, slices.IndexFunc(files, func(p string) bool { return filepath.Base(p) == start }))
	return files, i, nil
}

// tree lays out the browser (32 columns) beside the picture. start is a
// folder, or a picture to open in its folder.
func tree(start string) *tui.Node {
	t := &Tree{}
	t.Show = func(name string, dir bool) bool {
		return !strings.HasPrefix(name, ".") && (dir || isPicture(name) || isVideo(name))
	}
	v := &Viewer{}
	v.bar = &widget.StatusBar{ID: "status", Hints: "m mode · c colour · e edges · p pause · , . < > 0-9 t seek · [ ] speed · ← backspace: up · g go to · q quit",
		OnClose: func(ctx *tui.Ctx) { ctx.Focus("tree") }}
	t.bar = v.bar
	root, pick := start, ""
	if st, err := os.Stat(start); err == nil && !st.IsDir() {
		root, pick = filepath.Dir(start), start
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	t.SetRoot(root)
	if pick != "" {
		if abs, err := filepath.Abs(pick); err == nil {
			t.SelectPath(abs)
			v.files, v.i, _ = pictures(abs)
		}
	}
	t.OnMove = func(_ *tui.Ctx, n widget.FileNode) tea.Cmd {
		if n.Dir {
			return nil
		}
		return v.show(n.Path)
	}
	t.OnOpen = func(ctx *tui.Ctx, n widget.FileNode) tea.Cmd {
		ctx.Focus("picture")
		return v.show(n.Path)
	}
	pane := tui.With(func(s *tui.Style) { s.Border = true })
	return tui.El(Shell{v}, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Direction = tui.Row; s.Grow = 1 }), tui.Kids(
			tui.El(t, tui.ID("tree"), pane, tui.With(func(s *tui.Style) { s.Width = tui.C(32); s.Padding = tui.Edges{Left: 1, Right: 1} })),
			tui.El(v, tui.ID("picture"), pane, tui.With(func(s *tui.Style) { s.Grow = 1 })),
		)),
		tui.El(v.bar, tui.ID("status"), tui.With(func(s *tui.Style) { s.Padding = tui.Edges{Left: 1, Right: 1} })),
	))
}

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: view [FOLDER | FILE]\n       view -bench PICTURE")
		flag.PrintDefaults()
	}
	benchmark := flag.Bool("bench", false, "play every mode of PICTURE in this terminal and print how fast it took the frames")
	flag.Parse()
	start := flag.Arg(0)
	if *benchmark {
		if err := bench(start); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if start == "" {
		start = "."
	}
	if _, err := os.Stat(start); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := tea.NewProgram(tui.New(tree(start))).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
