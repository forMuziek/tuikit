package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/repo"
	"tui/widget"
)

// editMax is the largest file the editor opens.
const editMax = 2 << 20

// Editing is a file open in the editor, which takes the details pane's
// place, and what saving needs to write it back as it was found: its line
// endings, final newline, byte-order mark and mode, and what it looked like
// on disk, to notice a change made elsewhere.
type Editing struct {
	ed       widget.Editor
	repo     string // the repository it belongs to, whose status a save reloads
	path     string // on disk
	rel      string // as the title names it
	crlf     bool
	finalNL  bool
	bom      bool
	mode     os.FileMode
	modTime  time.Time
	size     int64
	mixedEOL bool // both endings were found; saving writes the commoner one
}

const utf8BOM = "\xef\xbb\xbf"

// loadEdit reads a file for the editor, refusing what it cannot edit
// safely.
func loadEdit(path string) (*Editing, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("%s is a folder", filepath.Base(path))
	}
	if fi.Size() > editMax {
		return nil, fmt.Errorf("%s is %d MB: the editor opens files up to %d MB", filepath.Base(path), fi.Size()>>20, editMax>>20)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return nil, fmt.Errorf("%s is not UTF-8 text", filepath.Base(path))
	}
	text := string(b)
	e := &Editing{path: path, mode: fi.Mode().Perm(), modTime: fi.ModTime(), size: fi.Size()}
	if strings.HasPrefix(text, utf8BOM) {
		e.bom, text = true, strings.TrimPrefix(text, utf8BOM)
	}
	crlf, lf := strings.Count(text, "\r\n"), strings.Count(text, "\n")
	e.crlf = crlf > lf-crlf
	e.mixedEOL = crlf > 0 && crlf < lf
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasSuffix(text, "\n") {
		e.finalNL, text = true, strings.TrimSuffix(text, "\n")
	}
	e.ed.Language = filepath.Base(path)
	e.ed.SetText(text)
	return e, nil
}

// bytes is the text as the file will hold it.
func (e *Editing) bytes() []byte {
	text := e.ed.Text()
	if e.finalNL {
		text += "\n"
	}
	if e.crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if e.bom {
		text = utf8BOM + text
	}
	return []byte(text)
}

// changedOnDisk says the file is not what was opened or last saved.
func (e *Editing) changedOnDisk() bool {
	fi, err := os.Stat(e.path)
	return err != nil || !fi.ModTime().Equal(e.modTime) || fi.Size() != e.size
}

// write saves through a temporary file beside it, renamed over it, so a
// failure halfway leaves the old file whole.
func (e *Editing) write() error {
	dir, name := filepath.Split(e.path)
	tmp, err := os.CreateTemp(dir, "."+name+".gitt-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(e.bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), e.mode); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), e.path); err != nil {
		return err
	}
	fi, err := os.Stat(e.path)
	if err != nil {
		return err
	}
	e.modTime, e.size = fi.ModTime(), fi.Size()
	e.ed.MarkSaved()
	return nil
}

// editTarget is the file the selected row of Changes or Files names.
func (s *Shell) editTarget() (path, rel, repoPath string, err error) {
	switch s.lastList {
	case "changes":
		r, ok := s.changes.Selected()
		if !ok || r.header != "" || s.chPath == "" {
			return "", "", "", fmt.Errorf("Select a file to edit")
		}
		if r.c.Code == 'D' && r.c.Kind != repo.Conflicted {
			return "", "", "", fmt.Errorf("%s is deleted", r.c.Path)
		}
		return filepath.Join(s.chPath, filepath.FromSlash(r.c.Path)), r.c.Path, s.chPath, nil
	case "files":
		n, ok := s.files.Selected()
		if !ok || n.Dir {
			return "", "", "", fmt.Errorf("Select a file to edit")
		}
		return n.Path, n.Rel, s.files.Root, nil
	}
	return "", "", "", fmt.Errorf("o edits the file selected in Changes or Files")
}

// openEditor opens the selected file in the details pane and focuses it.
func (s *Shell) openEditor(ctx *tui.Ctx) tea.Cmd {
	if s.editing != nil {
		ctx.Focus("details")
		return nil
	}
	path, rel, repoPath, err := s.editTarget()
	if err != nil {
		return s.bar.Say(err.Error())
	}
	e, err := loadEdit(path)
	if err != nil {
		return s.bar.Say("Cannot edit: " + err.Error())
	}
	e.rel, e.repo = rel, repoPath
	e.ed.OnSave = func(ctx *tui.Ctx) tea.Cmd { return s.saveEdit(ctx, nil) }
	e.ed.OnClose = func(ctx *tui.Ctx) tea.Cmd { return s.closeEdit(ctx) }
	s.editing = e
	ctx.Focus("details")
	note := "Editing " + rel + " · ctrl+s saves · esc closes"
	if e.mixedEOL {
		ending := "LF"
		if e.crlf {
			ending = "CRLF"
		}
		note += " · mixed line endings: saving makes them all " + ending
	}
	return s.bar.Say(note)
}

// saveEdit writes the file, asking first when it changed on disk since; then
// runs after, if given, and reloads the repository's status.
func (s *Shell) saveEdit(ctx *tui.Ctx, after func(*tui.Ctx) tea.Cmd) tea.Cmd {
	e := s.editing
	if e == nil {
		return nil
	}
	write := func(ctx *tui.Ctx) tea.Cmd {
		if err := e.write(); err != nil {
			return s.bar.Say("Not saved: " + err.Error())
		}
		cmds := []tea.Cmd{s.bar.Say("Saved " + e.rel), s.status(e.repo)}
		if after != nil {
			cmds = append(cmds, after(ctx))
		}
		return tea.Batch(cmds...)
	}
	if e.changedOnDisk() {
		s.bar.Confirm(ctx, e.rel+" changed on disk since it was opened. Overwrite it?", write)
		return nil
	}
	return write(ctx)
}

// closeEdit leaves the editor, asking what to do with unsaved changes.
func (s *Shell) closeEdit(ctx *tui.Ctx) tea.Cmd {
	e := s.editing
	if e == nil {
		return nil
	}
	done := func(ctx *tui.Ctx) tea.Cmd {
		s.editing = nil
		ctx.Focus(s.lastList)
		s.showDetails()
		return s.status(e.repo)
	}
	if !e.ed.Modified() {
		return done(ctx)
	}
	s.bar.Choose(ctx, "Unsaved changes to "+e.rel+": s saves · d discards", map[string]func(*tui.Ctx) tea.Cmd{
		"s": func(ctx *tui.Ctx) tea.Cmd { return s.saveEdit(ctx, done) },
		"d": done,
	})
	return nil
}

// editTitle is the details pane's title while a file is open.
func (s *Shell) editTitle() string {
	t := "Editing " + s.editing.rel
	if s.editing.ed.Modified() {
		t += " · " + bold.Render("modified")
	}
	return t
}
