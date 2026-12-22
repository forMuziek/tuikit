package widget

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/charmbracelet/x/xpty"
	"tui"
)

// Terminal runs a program, usually a shell, on a pseudo-terminal (ConPTY on
// Windows) and shows its screen. While focused it takes every key but those
// in Leave, which bubble up, and Shift+PgUp/PgDn, which scroll back.
//
// The program's own colours are shown as it sent them: they are its output,
// not ours (the same allowance as a picture's).
type Terminal struct {
	Command []string // program and arguments; DefaultShell when empty
	Dir     string
	Leave   []string // keys, as tea names them, left to the app
	Hosted  bool     // when true, Active replaces ctx.Focused() and Wheel is routed by the host
	Active  bool     // pane focus when Hosted is true
	Dim     bool     // faint with bold stripped, for unfocused hosted panes
	OnExit  func(err error) tea.Cmd

	id      int64
	emu     *vt.Emulator
	pty     xpty.Pty
	cancel  context.CancelFunc
	changed chan struct{}
	exited  chan error
	w, h    int
	back    int // rows scrolled back
	running bool
	err     error // why it could not start, or how it ended
	fg, bg  color.Color
	// mu guards emu and the DEC mode state tracked from its output stream:
	// the output goroutine writes under mu while Render/Mouse/SetActive read.
	mu         *sync.Mutex
	focusTrack bool
	mouseMode  int // 0, 1000, 1002, or 1003
	sgrMouse   bool
	mouseBtn   int
	escTail    []byte
}

var terminalIDs atomic.Int64

type (
	terminalOutput struct{ id int64 }
	terminalExited struct {
		id  int64
		err error
	}
)

// DefaultShell is the user's shell: pwsh when installed, else Windows
// PowerShell, on Windows; $SHELL elsewhere, else sh.
func DefaultShell() []string {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("pwsh"); err == nil {
			return []string{p, "-NoLogo"}
		}
		return []string{"powershell", "-NoLogo"}
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return []string{sh}
	}
	return []string{"sh"}
}

func (*Terminal) Focusable() bool { return true }
func (*Terminal) Exact() bool     { return true }

// Running says whether the program is still running.
func (t *Terminal) Running() bool { return t.running }

// Started says whether Start has been called and the program not closed.
func (t *Terminal) Started() bool { return t.emu != nil }

// Exited reports that the program was started and has ended.
func (t *Terminal) Exited() bool { return t.emu != nil && !t.running }

func (t *Terminal) isFocused(ctx *tui.Ctx) bool {
	if t.Hosted {
		return t.Active
	}
	return ctx != nil && ctx.Focused()
}

// SetColors forwards the host terminal's foreground and background colours to
// the emulator so child OSC 10/11 queries match the real theme.
func (t *Terminal) SetColors(fg, bg color.Color) {
	t.fg, t.bg = fg, bg
	if t.emu == nil || t.mu == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if fg != nil {
		t.emu.SetForegroundColor(fg)
	}
	if bg != nil {
		t.emu.SetBackgroundColor(bg)
	}
}

// SetActive sets pane focus and sends focus-in/out when the child enabled
// DEC mode 1004.
func (t *Terminal) SetActive(active bool) tea.Cmd {
	prev := t.Active
	t.Active = active
	if prev == active || !t.running || t.emu == nil || t.mu == nil {
		return nil
	}
	t.mu.Lock()
	track := t.focusTrack
	t.mu.Unlock()
	if !track {
		return nil
	}
	seq := "\x1b[O"
	if active {
		seq = "\x1b[I"
	}
	t.writeInput([]byte(seq))
	return nil
}

// SetFocused is an alias for SetActive.
func (t *Terminal) SetFocused(focused bool) { _ = t.SetActive(focused) }

func (t *Terminal) writeInput(b []byte) {
	if !t.running || t.emu == nil || len(b) == 0 {
		return
	}
	_, _ = t.emu.InputPipe().Write(b)
}

// Start runs the program at the size the terminal was last drawn (80×10
// before that) and gives the command that waits for its output.
func (t *Terminal) Start() tea.Cmd {
	if t.running {
		return nil
	}
	w, h := t.w, t.h
	if w <= 0 || h <= 0 {
		w, h = 80, 10
	}
	argv := t.Command
	if len(argv) == 0 {
		argv = DefaultShell()
	}
	pty, err := xpty.NewPty(w, h)
	if err != nil {
		t.err = fmt.Errorf("no pseudo-terminal: %w", err)
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = t.Dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	ownSession(cmd)
	if err := pty.Start(cmd); err != nil {
		cancel()
		pty.Close()
		t.err = fmt.Errorf("%s did not start: %w", argv[0], err)
		return nil
	}
	if t.id == 0 {
		t.id = terminalIDs.Add(1)
	}
	t.emu, t.pty, t.cancel, t.w, t.h, t.mu = vt.NewEmulator(w, h), pty, cancel, w, h, &sync.Mutex{}
	if t.fg != nil {
		t.emu.SetForegroundColor(t.fg)
	}
	if t.bg != nil {
		t.emu.SetBackgroundColor(t.bg)
	}
	t.changed, t.exited = make(chan struct{}, 1), make(chan error, 1)
	t.running, t.err, t.back = true, nil, 0
	t.focusTrack, t.mouseMode, t.sgrMouse, t.escTail = false, 0, false, nil
	emu, changed, mu := t.emu, t.changed, t.mu
	// The program's output into the emulator.
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := pty.Read(buf)
			if n > 0 {
				mu.Lock()
				t.trackModes(buf[:n])
				emu.Write(buf[:n])
				mu.Unlock()
				select {
				case changed <- struct{}{}:
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// Keys, and the emulator's answers to the program's queries (cursor
	// position, device attributes), to the program. Through a queue: the
	// emulator writes them under mu, and a program not reading its input
	// must not hold up the output goroutine behind that.
	input := make(chan []byte, 1024)
	go func() {
		defer close(input)
		buf := make([]byte, 4<<10)
		for {
			n, err := emu.Read(buf)
			if n > 0 {
				input <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for b := range input {
			if _, err := pty.Write(b); err != nil {
				return
			}
		}
	}()
	exited := t.exited
	go func() { exited <- xpty.WaitProcess(ctx, cmd) }()
	return t.wait()
}

// wait gives the next message from the program: output to draw, or its end.
func (t *Terminal) wait() tea.Cmd {
	id, changed, exited := t.id, t.changed, t.exited
	return func() tea.Msg {
		select {
		case <-changed:
			return terminalOutput{id}
		case err := <-exited:
			return terminalExited{id, err}
		}
	}
}

// Close stops the program.
func (t *Terminal) Close() {
	if t.cancel != nil {
		t.cancel()
	}
	if t.pty != nil {
		t.pty.Close()
	}
	if t.emu != nil {
		// Ends the input goroutine's Read. Not emu.Close: in vt v0.1.0 it
		// sets a flag Read checks unlocked, a data race.
		if pw, ok := t.emu.InputPipe().(*io.PipeWriter); ok {
			pw.CloseWithError(io.EOF)
		}
	}
	t.emu, t.pty, t.cancel, t.running = nil, nil, nil, false
}

func (t *Terminal) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case terminalOutput:
		if m.id != t.id || t.emu == nil {
			return nil
		}
		return t.wait()
	case terminalExited:
		if m.id != t.id {
			return nil
		}
		t.running = false
		if m.err != nil && !errors.Is(m.err, context.Canceled) {
			t.err = m.err
		}
		if t.OnExit != nil {
			return t.OnExit(m.err)
		}
		return nil
	case tui.Wheel:
		if !t.Hosted {
			ctx.Stop()
			t.back = max(0, t.back-m.Delta)
		}
		return nil
	case tea.PasteMsg:
		if t.isFocused(ctx) && t.running {
			t.SendPaste(m.Content)
			ctx.Stop()
		}
	case tea.KeyPressMsg:
		if !t.isFocused(ctx) {
			return nil
		}
		if t.SendKey(m) {
			ctx.Stop()
		}
	}
	return nil
}

// SendKey delivers a key to the terminal unless it is listed in Leave, in
// which case it returns false so the host can intercept it.
func (t *Terminal) SendKey(m tea.KeyPressMsg) bool {
	key := m.String()
	for _, l := range t.Leave {
		if key == l {
			return false
		}
	}
	switch key {
	case "shift+pgup":
		t.back += max(1, t.h-1)
		return true
	case "shift+pgdown":
		t.back = max(0, t.back-max(1, t.h-1))
		return true
	}
	t.SendLiteral(m)
	return true
}

// SendLiteral sends a key to the child PTY bypassing Leave (for leader+leader).
func (t *Terminal) SendLiteral(m tea.KeyPressMsg) {
	if !t.running || t.emu == nil {
		return
	}
	t.back = 0
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emu.SendKey(uv.KeyPressEvent{Code: m.Code, Mod: m.Mod, Text: m.Text,
		ShiftedCode: m.ShiftedCode, BaseCode: m.BaseCode, IsRepeat: m.IsRepeat})
}

// SendLiteralKey is an alias for SendLiteral.
func (t *Terminal) SendLiteralKey(m tea.KeyPressMsg) { t.SendLiteral(m) }

// SendPaste forwards bracketed/plain paste text to the child PTY.
func (t *Terminal) SendPaste(content string) {
	if !t.running || t.emu == nil {
		return
	}
	t.mu.Lock()
	t.emu.Paste(content)
	t.mu.Unlock()
}

// Mouse forwards a pane-relative tui mouse message (Click, Drag, Release,
// Hover, Wheel) to the child PTY when it enabled mouse tracking, or scrolls
// back on Wheel otherwise.
func (t *Terminal) Mouse(msg tea.Msg, x, y int) {
	if t.emu == nil || t.mu == nil {
		return
	}
	t.mu.Lock()
	mode, sgr := t.mouseMode, t.sgrMouse
	t.mu.Unlock()

	if mode == 0 || !t.running {
		if w, ok := msg.(tui.Wheel); ok {
			t.back = max(0, t.back-w.Delta)
		}
		return
	}
	if x < 0 || y < 0 || x >= t.w || y >= t.h {
		return
	}
	send := func(btn int, release bool) {
		if sgr {
			end := 'M'
			if release {
				end = 'm'
			}
			t.writeInput([]byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", btn, x+1, y+1, end)))
			return
		}
		if x < 223 && y < 223 {
			b := btn
			if release {
				b = 3
			}
			t.writeInput([]byte{'\x1b', '[', 'M', byte(32 + b), byte(33 + x), byte(33 + y)})
		}
	}
	switch m := msg.(type) {
	case tui.Click:
		btn := mouseButtonCode(m.Button, m.Mod)
		if btn < 0 {
			return
		}
		t.mouseBtn = btn
		send(btn, false)
	case tui.Drag:
		if mode >= 1002 {
			send(32+t.mouseBtn, false)
		}
	case tui.Release:
		send(t.mouseBtn, true)
	case tui.Hover:
		if !m.Out && mode >= 1003 {
			send(35, false)
		}
	case tui.Wheel:
		if m.Delta < 0 {
			send(64, false)
		} else if m.Delta > 0 {
			send(65, false)
		}
	}
}

// SendMouse is an alias for Mouse.
func (t *Terminal) SendMouse(msg tea.Msg, x, y int) { t.Mouse(msg, x, y) }

func mouseButtonCode(btn tea.MouseButton, mod tea.KeyMod) int {
	var code int
	switch btn {
	case tea.MouseLeft:
		code = 0
	case tea.MouseMiddle:
		code = 1
	case tea.MouseRight:
		code = 2
	default:
		return -1
	}
	if mod&tea.ModShift != 0 {
		code |= 4
	}
	if mod&tea.ModAlt != 0 {
		code |= 8
	}
	if mod&tea.ModCtrl != 0 {
		code |= 16
	}
	return code
}

// trackModes scans DEC private mode toggles (?1000/?1002/?1003/?1004/?1006)
// from the child's output stream. Must be called under t.mu.
func (t *Terminal) trackModes(chunk []byte) {
	data := chunk
	if len(t.escTail) > 0 {
		data = append(t.escTail, chunk...)
		t.escTail = nil
	}
	for i := 0; i < len(data); {
		idx := bytes.Index(data[i:], []byte("\x1b[?"))
		if idx < 0 {
			if len(data) >= 2 && bytes.HasSuffix(data, []byte("\x1b[")) {
				t.escTail = append([]byte(nil), data[len(data)-2:]...)
			} else if len(data) >= 1 && data[len(data)-1] == '\x1b' {
				t.escTail = []byte{'\x1b'}
			}
			return
		}
		start := i + idx
		j := start + 3
		for j < len(data) && ((data[j] >= '0' && data[j] <= '9') || data[j] == ';') {
			j++
		}
		if j == len(data) {
			if len(data)-start <= 32 {
				t.escTail = append([]byte(nil), data[start:]...)
			}
			return
		}
		if data[j] == 'h' || data[j] == 'l' {
			on := data[j] == 'h'
			for _, part := range bytes.Split(data[start+3:j], []byte{';'}) {
				code, err := strconv.Atoi(string(part))
				if err != nil {
					continue
				}
				switch code {
				case 1004:
					t.focusTrack = on
				case 1006:
					t.sgrMouse = on
				case 1000, 1002, 1003:
					if on {
						if code > t.mouseMode {
							t.mouseMode = code
						}
					} else if t.mouseMode == code {
						t.mouseMode = 0
					}
				}
			}
		}
		i = j + 1
	}
}

func (t *Terminal) Render(ctx *tui.Ctx, w, h int) string {
	return t.RenderPane(ctx, w, h, t.isFocused(ctx), t.Dim)
}

// RenderPane draws the terminal at w×h with explicit focus and dim state, for
// hosts that own multiple terminals inside one tui.Node.
func (t *Terminal) RenderPane(ctx *tui.Ctx, w, h int, focused, dim bool) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	if ctx != nil && (t.fg == nil || t.bg == nil) {
		if fg, bg := ctx.Colors(); fg != nil || bg != nil {
			t.SetColors(fg, bg)
		}
	}
	if t.emu != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		if w != t.w || h != t.h {
			t.emu.Resize(w, h)
			if t.pty != nil {
				t.pty.Resize(w, h)
			}
		}
	}
	t.w, t.h = w, h
	if t.emu == nil {
		note := "Not started"
		if t.err != nil {
			note = t.err.Error()
		}
		lines := make([]string, h)
		lines[0] = detailStyle.Render(ansi.Truncate(note, w, "…"))
		for i := range lines {
			lines[i] = padTo(lines[i], w)
		}
		return strings.Join(lines, "\n")
	}
	sb := t.emu.ScrollbackLen()
	t.back = min(t.back, sb)
	top := sb - t.back
	cur := t.emu.CursorPosition()
	showCursor := focused && t.running && t.back == 0 && !t.emu.CursorHidden()
	lines := make([]string, h)
	for y := range h {
		var b strings.Builder
		var prev uv.Style
		for x := 0; x < w; {
			var c *uv.Cell
			if g := top + y; g < sb {
				c = t.emu.ScrollbackCellAt(x, g)
			} else {
				c = t.emu.CellAt(x, g-sb)
			}
			content, width, st := " ", 1, uv.Style{}
			if c != nil {
				st = c.Style
				if c.Content != "" {
					content, width = c.Content, max(1, c.Width)
				}
			}
			if showCursor && x == cur.X && y == cur.Y {
				st.Attrs ^= uv.AttrReverse
			}
			if dim {
				st.Attrs = (st.Attrs &^ uv.AttrBold) | uv.AttrFaint
			}
			if x+width > w {
				content, width = " ", 1
			}
			b.WriteString(st.Diff(&prev))
			b.WriteString(content)
			prev = st
			x += width
		}
		if !prev.IsZero() {
			b.WriteString("\x1b[m")
		}
		lines[y] = b.String()
	}
	if !t.running {
		note := "Ended"
		if t.err != nil {
			note += ": " + t.err.Error()
		}
		lines[h-1] = padTo(detailStyle.Render(ansi.Truncate(note, w, "…")), w)
	}
	return strings.Join(lines, "\n")
}

// padTo fills a line with spaces to width w.
func padTo(line string, w int) string {
	return line + strings.Repeat(" ", max(0, w-ansi.StringWidth(line)))
}
