package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/media"
)

func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, drain(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

func writePNG(t *testing.T, path string, c color.Color) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			img.Set(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, img)
}

func TestView(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "a.png"), color.RGBA{255, 255, 255, 255})
	writePNG(t, filepath.Join(dir, "b.png"), color.RGBA{0, 0, 255, 255})
	os.Mkdir(filepath.Join(dir, "more"), 0o755)
	writePNG(t, filepath.Join(dir, "more", "c.png"), color.RGBA{0, 255, 0, 255})
	os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o644)
	if files, i, err := pictures(filepath.Join(dir, "b.png")); err != nil || len(files) != 2 || i != 1 {
		t.Fatalf("%v %d %v", files, i, err)
	}

	var m tea.Model = tui.New(tree(dir))
	send := func(msgs ...tea.Msg) {
		queue := msgs
		for len(queue) > 0 {
			var cmd tea.Cmd
			m, cmd = m.Update(queue[0])
			queue = append(queue[1:], drain(cmd)...)
		}
	}
	send(drain(m.(*tui.App).Init())...)
	send(tea.WindowSizeMsg{Width: 80, Height: 16})
	screen := func(step string, want ...string) {
		t.Helper()
		raw := m.View().Content
		out := ansi.Strip(raw)
		for _, w := range want {
			neg := strings.HasPrefix(w, "!")
			w = strings.TrimPrefix(w, "!")
			if (strings.Contains(out, w) || strings.Contains(raw, w)) == neg {
				t.Errorf("%s: contains %q = %v:\n%s", step, w, neg, out)
			}
		}
	}
	screen("start", "▸ more/", "a.png", "b.png", "!notes.txt", "Pick a picture")
	send(tea.KeyPressMsg{Code: tea.KeyDown})
	screen("first picture", "a.png · 1/2 · ASCII · 64×32", "38;2;255;255;255")
	send(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyEnter})
	screen("second, picture focused", "b.png · 2/2", "┏━ b.png")
	send(tea.KeyPressMsg{Code: 'm', Text: "m"})
	screen("blocks", "half blocks", "▀▀▀▀")
	send(tea.KeyPressMsg{Code: tea.KeyLeft})
	screen("← goes back to the tree", "b.png · 2/2", "!┏━ b.png")
	send(tea.KeyPressMsg{Code: 'm', Text: "m"})
	screen("mode from the tree", "Braille")
	send(tea.KeyPressMsg{Code: 'c', Text: "c"})
	screen("black and white", "Braille B&W", "!38;2;")
	send(tea.KeyPressMsg{Code: 'e', Text: "e"})
	screen("outlined", "Braille outlined B&W")
	send(tea.KeyPressMsg{Code: 'e', Text: "e"})
	screen("edges only", "Braille edges only B&W")
	send(tea.KeyPressMsg{Code: 'e', Text: "e"})
	send(tea.KeyPressMsg{Code: 'c', Text: "c"})
	send(tea.KeyPressMsg{Code: tea.KeyUp})
	screen("tree moves the picture", "a.png · 1/2")
	send(tea.KeyPressMsg{Code: tea.KeyHome}, tea.KeyPressMsg{Code: tea.KeySpace})
	screen("folder opened", "▾ more/", "c.png")
	send(tea.KeyPressMsg{Code: tea.KeyDown})
	screen("picture in subfolder", "c.png · 1/1", "38;2;0;255;0")
	send(tea.KeyPressMsg{Code: tea.KeyBackspace})
	screen("up a folder", "▸ "+filepath.Base(dir)+"/")
	send(tea.KeyPressMsg{Code: tea.KeyLeft})
	screen("up again with ←", "▸ "+filepath.Base(filepath.Dir(dir))+"/")
	send(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	screen("up with ctrl+h", "▸ "+filepath.Base(filepath.Dir(filepath.Dir(dir)))+"/")
	send(tea.KeyPressMsg{Code: 'g', Text: "g"})
	screen("go to asked", "Go to: ")
	send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, tea.PasteMsg{Content: filepath.Join(dir, "more", "c.png")}, tea.KeyPressMsg{Code: tea.KeyEnter})
	screen("went to a picture", "c.png · 1/1", "  c.png", "…/"+filepath.Base(dir)+"/more")
}

// fakeFFmpeg puts stand-ins for ffprobe and ffmpeg on PATH: a 4×2 video at
// 10 fps said to be 20 s long, whose 5 frames are grey, frame n at level 40n.
func fakeFFmpeg(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in ffmpeg is a shell script")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(`#!/bin/sh
echo '{"streams":[{"codec_type":"video","width":4,"height":2,"avg_frame_rate":"10/1"},{"codec_type":"audio"}],"format":{"duration":"20.000"}}'
`), 0o755)
	os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(`#!/bin/sh
for a in "$@"; do case "$a" in *scale=*) size="${a#*scale=}";; esac; done
w="${size%%:*}"; h="${size##*:}"; n=$((w*h*4))
for i in 1 2 3 4 5; do
  head -c $n /dev/zero | tr '\0' "$(printf "\\$(printf %o $((i*40)))")"
done
`), 0o755)
	os.WriteFile(filepath.Join(dir, "ffplay"), []byte("#!/bin/sh\necho $$ >> "+filepath.Join(dir, "plays")+"\nexec sleep 30\n"), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_FFMPEG", dir)
}

// soundPIDs are the fake ffplay runs so far, and whether each still runs.
func soundPIDs(t *testing.T) (all, running int) {
	b, _ := os.ReadFile(filepath.Join(os.Getenv("FAKE_FFMPEG"), "plays"))
	for _, l := range strings.Fields(string(b)) {
		all++
		if _, err := os.Stat("/proc/" + l); err == nil {
			running++
		}
	}
	return
}

func TestVideo(t *testing.T) {
	fakeFFmpeg(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "clip.mp4"), nil, 0o644)
	var m tea.Model = tui.New(tree(filepath.Join(dir, "clip.mp4")))
	send := func(msgs ...tea.Msg) {
		queue := msgs
		for len(queue) > 0 {
			var cmd tea.Cmd
			m, cmd = m.Update(queue[0])
			queue = append(queue[1:], drain(cmd)...)
		}
	}
	send(tea.WindowSizeMsg{Width: 120, Height: 14})
	send(drain(m.(*tui.App).Init())...)
	m.View()
	send(tea.KeyPressMsg{Code: tea.KeyEnter})
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "clip.mp4 · 0:20 / 0:20 · 10 fps · ended") || !strings.Contains(out, "0:20 ━━━") {
		t.Errorf("after playing:\n%s", out)
	}
	if raw := m.View().Content; !strings.Contains(raw, "38;2;200;200;200") {
		t.Error("last frame (grey 200) not drawn")
	}
	if all, _ := soundPIDs(t); all != 1 {
		t.Errorf("sound started %d times, want once", all)
	}
	send(tea.KeyPressMsg{Code: 'p', Text: "p"})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "ended") {
		t.Errorf("played again to the end:\n%s", out)
	}
	if all, _ := soundPIDs(t); all != 2 {
		t.Errorf("replay started sound %d times in all, want 2", all)
	}
	send(tea.KeyPressMsg{Code: '5', Text: "5"})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "0:10 / 0:20") {
		t.Errorf("5 should go to half way:\n%s", out)
	}
	send(tea.KeyPressMsg{Code: ']', Text: "]"})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "1.25×") {
		t.Errorf("] should speed up:\n%s", out)
	}
	m.(*tui.App).Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	time.Sleep(100 * time.Millisecond)
	if _, running := soundPIDs(t); running != 0 {
		t.Errorf("%d sound players left running after quitting", running)
	}
}

func TestVideoNoFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "clip.mp4"), nil, 0o644)
	var m tea.Model = tui.New(tree(filepath.Join(dir, "clip.mp4")))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	for _, msg := range drain(m.(*tui.App).Init()) {
		m, _ = m.Update(msg)
	}
	var cmd tea.Cmd
	m, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, msg := range drain(cmd) {
		m, _ = m.Update(msg)
	}
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "winget install Gyan.FFmpeg") {
		t.Errorf("no hint to install ffmpeg:\n%s", out)
	}
}

func TestParseTime(t *testing.T) {
	now, length := 90*time.Second, 10*time.Minute
	for raw, want := range map[string]time.Duration{
		"1:23":    83 * time.Second,
		"1:02:03": time.Hour + 2*time.Minute + 3*time.Second,
		"83":      83 * time.Second,
		"50%":     5 * time.Minute,
		"+30":     2 * time.Minute,
		"-1:00":   30 * time.Second,
		" 2:00 ":  2 * time.Minute,
	} {
		if got, ok := parseTime(raw, now, length); !ok || got != want {
			t.Errorf("%q: %v %v, want %v", raw, got, ok, want)
		}
	}
	for _, bad := range []string{"", "abc", "1:x", "%"} {
		if _, ok := parseTime(bad, now, length); ok {
			t.Errorf("%q read as a time", bad)
		}
	}
}

func TestProgress(t *testing.T) {
	p := &player{pos: 30 * time.Second, info: media.Info{Duration: time.Minute}}
	got := ansi.Strip(p.progress(30))
	if got != "0:30 ━━━━━━━━━●────────── 1:00" {
		t.Errorf("half way: %q", got)
	}
	if ansi.StringWidth(got) != 30 {
		t.Errorf("width %d, want 30", ansi.StringWidth(got))
	}
}
