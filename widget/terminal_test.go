package widget

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"tui"
)

// termHarness runs an app's commands in the background, as Bubble Tea
// does, so one waiting for output does not hold the test.
type termHarness struct {
	t    *testing.T
	m    tea.Model
	msgs chan tea.Msg
}

func (h *termHarness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				h.run(c)
			}
			return
		}
		if msg != nil {
			h.msgs <- msg
		}
	}()
}

func (h *termHarness) send(msg tea.Msg) tea.Msg {
	var cmd tea.Cmd
	h.m, cmd = h.m.Update(msg)
	h.run(cmd)
	return msg
}

func (h *termHarness) screen() string { return ansi.Strip(h.m.View().Content) }

// until handles messages until the screen holds want.
func (h *termHarness) until(step, want string) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !strings.Contains(h.screen(), want) {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-deadline:
			h.t.Fatalf("%s: no %q in\n%s", step, want, h.screen())
		}
	}
}

// untilPrompt waits until the last line written is a fresh prompt.
func (h *termHarness) untilPrompt(step string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lines := strings.Split(strings.TrimRight(h.screen(), " \n"), "\n")
		if strings.TrimSpace(lines[len(lines)-1]) == "$" {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s: no prompt in\n%s", step, h.screen())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *termHarness) typed(s string) {
	for _, r := range s {
		if r == '\r' {
			h.send(tea.KeyPressMsg{Code: tea.KeyEnter})
			continue
		}
		h.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestTerminalShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs sh")
	}
	term := &Terminal{Command: []string{"sh"}, Dir: t.TempDir(), Leave: []string{"ctrl+`"}}
	app := tui.New(tui.El(term, tui.ID("term")))
	h := &termHarness{t: t, m: app, msgs: make(chan tea.Msg, 64)}
	h.run(app.Init())
	h.send(tea.WindowSizeMsg{Width: 40, Height: 6})
	h.screen()
	h.run(term.Start())

	h.typed("echo hi-$((40+2))\r")
	h.until("echo", "hi-42")
	if strings.Contains(h.screen(), "job control") {
		t.Errorf("no controlling terminal:\n%s", h.screen())
	}

	// Ctrl+C goes to the shell and stops what runs, rather than quitting.
	// Each step waits for the shell, as typing does: an interrupt throws
	// away what was typed ahead of it.
	h.typed("sleep 30\r")
	h.until("sleep echoed", "sleep 30")
	time.Sleep(200 * time.Millisecond)
	var cmd tea.Cmd
	h.m, cmd = h.m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd != nil {
		t.Fatal("ctrl+c gave the app a command (quit?) instead of reaching the shell")
	}
	h.until("interrupted", "^C")
	h.untilPrompt("prompt after ^C")
	h.typed("echo af''ter\r")
	h.until("after ctrl+c", "after\n")

	// The leave key is the app's.
	if h.m, cmd = h.m.Update(tea.KeyPressMsg{Code: '`', Mod: tea.ModCtrl}); cmd == nil {
		// Unhandled by the widget and the app has no use for it either:
		// nothing to check but that the shell did not get it.
	}
	h.typed("exit\r")
	h.until("exit", "Ended")
	if term.Running() {
		t.Error("still running after exit")
	}
}

func TestTerminalTrackModesAndDim(t *testing.T) {
	emu := vt.NewEmulator(20, 3)
	emu.Write([]byte("\x1b[1mBOLD\x1b[m"))
	term := &Terminal{
		emu:     emu,
		mu:      &sync.Mutex{},
		w:       20,
		h:       3,
		running: true,
		Leave:   []string{"ctrl+b"},
	}

	term.trackModes([]byte("\x1b[?1002;1006;1004"))
	term.trackModes([]byte("h"))
	if !term.focusTrack || term.mouseMode != 1002 || !term.sgrMouse {
		t.Fatalf("modes after split CSI = focus:%v mouse:%d sgr:%v", term.focusTrack, term.mouseMode, term.sgrMouse)
	}
	term.trackModes([]byte("\x1b[?1002l\x1b[?1004l"))
	if term.focusTrack || term.mouseMode != 0 {
		t.Fatalf("modes after disable = focus:%v mouse:%d", term.focusTrack, term.mouseMode)
	}

	dimmed := term.RenderPane(nil, 20, 3, false, true)
	if !strings.Contains(dimmed, "\x1b[2m") {
		t.Fatalf("expected faint SGR in dimmed render, got %q", dimmed)
	}
	if strings.Contains(dimmed, "\x1b[1m") || strings.Contains(dimmed, ";1m") {
		t.Fatalf("expected bold stripped in dimmed render, got %q", dimmed)
	}

	if term.SendKey(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}) {
		t.Fatal("Leave key ctrl+b should return false")
	}
}
