package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestEditor(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	ws := t.TempDir()
	app := filepath.Join(ws, "app")
	must(t, ws, "init", "app")
	win := filepath.Join(app, "win.txt")
	os.WriteFile(win, []byte("\xef\xbb\xbfone\r\ntwo\r\n"), 0o644)
	os.WriteFile(filepath.Join(app, "blob.bin"), []byte{0, 1, 2}, 0o644)
	must(t, app, "add", ".")
	must(t, app, "commit", "-m", "start")
	os.WriteFile(filepath.Join(app, "notes.md"), []byte("# Notes"), 0o644)

	d := start(t, filepath.Join(t.TempDir(), "gitt.yaml"), ws)
	d.send(tea.WindowSizeMsg{Width: 150, Height: 20})
	d.keys(tea.KeyEscape)

	// From Changes: the untracked file, no final newline, kept so.
	d.keys("c", tea.KeyDown, tea.KeyDown)
	d.screen("on notes", "notes.md")
	d.keys("o")
	d.screen("editing", "Editing notes.md", "1  # Notes", "ctrl+s saves · esc closes")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnd})
	d.keys("!")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("saved", "Saved notes.md", "!modified")
	if b, _ := os.ReadFile(filepath.Join(app, "notes.md")); string(b) != "# Notes!" {
		t.Errorf("notes.md %q", b)
	}
	// q types in the editor, it does not quit.
	d.keys("q")
	d.screen("q typed", "# Notes!q", "modified")
	d.send(tea.KeyPressMsg{Code: tea.KeyEscape})
	d.screen("close asks", "Unsaved changes to notes.md: s saves · d discards")
	d.keys("d")
	d.screen("closed", "!Editing")
	if b, _ := os.ReadFile(filepath.Join(app, "notes.md")); string(b) != "# Notes!" {
		t.Errorf("discarded edit written: %q", b)
	}

	// From Files: CRLF and the byte-order mark come back as they were.
	d.keys("F")
	d.keys(tea.KeyHome)
	for range 5 {
		if n, ok := d.shell.files.Selected(); ok && n.Rel == "win.txt" {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys("o")
	d.screen("win.txt", "Editing win.txt", "1  one", "2  two")
	d.send(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyEnd})
	d.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	d.keys("three")
	// Changed on disk meanwhile: saving asks first.
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(win, later, later)
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("changed on disk", "win.txt changed on disk since it was opened. Overwrite it?")
	d.keys("y")
	if b, _ := os.ReadFile(win); string(b) != "\xef\xbb\xbfone\r\ntwo\r\nthree\r\n" {
		t.Errorf("win.txt %q", b)
	}
	d.send(tea.KeyPressMsg{Code: tea.KeyEscape})
	d.screen("closed again", "!Editing", "modified")

	// Binary files are refused.
	d.keys(tea.KeyHome)
	for range 5 {
		if n, ok := d.shell.files.Selected(); ok && n.Rel == "blob.bin" {
			break
		}
		d.keys(tea.KeyDown)
	}
	d.keys("o")
	d.screen("binary", "Cannot edit: blob.bin is not UTF-8 text", "!Editing")
}
