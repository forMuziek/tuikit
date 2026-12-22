package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
	"tui/media"
)

var (
	bold  = lipgloss.NewStyle().Bold(true)
	faint = lipgloss.NewStyle().Faint(true)
)

func isVideo(name string) bool {
	return slices.Contains(media.Exts, strings.ToLower(filepath.Ext(name)))
}

// player is the video the viewer is playing: one ffmpeg stream at a time,
// started again to pause, seek or follow the pane's size.
type player struct {
	path   string
	info   media.Info
	probed bool
	pos    time.Duration
	paused bool
	ended  bool
	// once shows a single frame and pauses again: seeking while paused.
	once   bool
	gen    int // the stream's number; frames of an older one are dropped
	cancel context.CancelFunc
	// hush stops the sound, which runs apart from the picture so a resize
	// does not interrupt it; mute holds why there is none.
	hush   context.CancelFunc
	mute   string
	frames <-chan media.Frame
	w, h   int // the stream's frame size
	err    error
	speed  float64
}

type (
	probedMsg struct {
		path string
		info media.Info
		err  error
	}
	frameMsg struct {
		gen int
		f   media.Frame
		ok  bool
	}
)

// seekStep is how far , and . move.
const seekStep = 5 * time.Second

func (p *player) stop() {
	if p != nil && p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.silence()
}

func (p *player) silence() {
	if p != nil && p.hush != nil {
		p.hush()
		p.hush = nil
	}
}

// sound starts the sound track at the current position, when there is one
// and the player is not just showing a frame.
func (p *player) sound() tea.Cmd {
	p.silence()
	if !p.info.Audio || p.once || p.paused {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := media.Sound(ctx, p.path, p.pos, p.speed); err != nil {
		cancel()
		p.mute = err.Error()
		return nil
	}
	p.hush = cancel
	return nil
}

// playVideo starts showing a video: probe first, then stream.
func (v *Viewer) playVideo(path string) tea.Cmd {
	v.stopVideo()
	v.files, v.Image, v.err = nil, nil, nil
	v.vid = &player{path: path, speed: 1}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		in, err := media.Probe(ctx, path)
		return probedMsg{path, in, err}
	}
}

func (v *Viewer) stopVideo() {
	v.vid.stop()
	v.vid = nil
}

// stream starts ffmpeg at the current position, sized to the pane as last
// drawn, and the sound with it unless only the size changed.
func (v *Viewer) stream() tea.Cmd { return v.restream(true) }

func (v *Viewer) restream(withSound bool) tea.Cmd {
	p := v.vid
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if withSound {
		p.sound()
	}
	p.gen++
	cols, rows := max(1, v.cols), max(1, v.rows)
	if v.cols == 0 {
		cols, rows = 80, 24
	}
	p.w, p.h = media.Fit(p.info, cols, rows)
	ctx, cancel := context.WithCancel(context.Background())
	frames, err := media.Play(ctx, p.path, p.info, p.w, p.h, p.pos, p.speed)
	if err != nil {
		cancel()
		p.err = err
		return nil
	}
	p.cancel, p.frames, p.ended = cancel, frames, false
	if p.mute != "" && withSound {
		return tea.Batch(v.bar.Say(p.mute), v.nextFrame())
	}
	return v.nextFrame()
}

func (v *Viewer) nextFrame() tea.Cmd {
	gen, frames := v.vid.gen, v.vid.frames
	return func() tea.Msg {
		f, ok := <-frames
		return frameMsg{gen, f, ok}
	}
}

// videoMsg handles the player's messages; false when msg is not one.
func (v *Viewer) videoMsg(msg tea.Msg) (tea.Cmd, bool) {
	p := v.vid
	switch m := msg.(type) {
	case probedMsg:
		if p == nil || m.path != p.path {
			return nil, true
		}
		p.info, p.probed, p.err = m.info, true, m.err
		if m.err != nil {
			return nil, true
		}
		return v.stream(), true
	case frameMsg:
		if p == nil || m.gen != p.gen {
			return nil, true
		}
		if !m.ok {
			if !p.paused {
				p.ended, p.pos = true, p.info.Duration
			}
			return nil, true
		}
		v.Image, p.pos = m.f.Image, m.f.At
		if p.once {
			p.once = false
			p.stop()
			return nil, true
		}
		// The pane changed size: go on at the new one.
		if w, h := media.Fit(p.info, max(1, v.cols), max(1, v.rows)); v.cols > 0 && (w != p.w || h != p.h) {
			return v.restream(false), true
		}
		return v.nextFrame(), true
	}
	return nil, false
}

// pause pauses, or plays on (from the start once it has ended).
func (v *Viewer) pause() tea.Cmd {
	p := v.vid
	if p == nil || !p.probed || p.err != nil {
		return nil
	}
	if !p.paused && !p.ended {
		p.paused = true
		p.stop()
		return v.bar.Say("Paused")
	}
	if p.ended {
		p.pos = 0
	}
	p.paused = false
	return tea.Batch(v.bar.Say("Playing"), v.stream())
}

// seek moves by d, showing the frame there even while paused.
func (v *Viewer) seek(d time.Duration) tea.Cmd {
	if v.vid == nil {
		return nil
	}
	return v.seekTo(v.vid.pos + d)
}

// seekTo goes to a time, showing the frame there even while paused.
func (v *Viewer) seekTo(at time.Duration) tea.Cmd {
	p := v.vid
	if p == nil || !p.probed || p.err != nil {
		return nil
	}
	p.pos = max(0, min(p.info.Duration-time.Second, at))
	p.ended = false
	p.once = p.paused
	return tea.Batch(v.bar.Say(clock(p.pos)+" / "+clock(p.info.Duration)), v.stream())
}

// speeds are the playback speeds [ and ] step through; ffplay's atempo
// keeps the sound's pitch within them.
var speeds = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

// faster steps the speed up (d 1) or down (d -1), going on from where the
// video is.
func (v *Viewer) faster(d int) tea.Cmd {
	p := v.vid
	if p == nil || !p.probed || p.err != nil {
		return nil
	}
	i := slices.Index(speeds, p.speed) + d
	if i < 0 || i >= len(speeds) {
		return v.bar.Say(fmt.Sprintf("Speed %g× is the limit", p.speed))
	}
	p.speed = speeds[i]
	note := v.bar.Say(fmt.Sprintf("Speed %g×", p.speed))
	if p.paused || p.ended {
		return note
	}
	return tea.Batch(note, v.stream())
}

// askTime asks where to go: 1:23, 1:02:03, 83 (seconds), 50%, or +30 and
// -1:00 from here.
func (v *Viewer) askTime(ctx *tui.Ctx) tea.Cmd {
	p := v.vid
	if p == nil || !p.probed || p.err != nil {
		return nil
	}
	v.bar.Ask(ctx, "Go to time: ", "1:23, 50%, +30 or -1:00", "", 0, func(_ *tui.Ctx, raw string) tea.Cmd {
		at, ok := parseTime(raw, p.pos, p.info.Duration)
		if !ok {
			return v.bar.Say("Not a time: " + raw + " (try 1:23, 50% or +30)")
		}
		return v.seekTo(at)
	})
	return nil
}

// parseTime reads a time to go to: h:mm:ss, m:ss or seconds; a share of the
// length with %; and with a leading + or - from the current position.
func parseTime(raw string, now, length time.Duration) (time.Duration, bool) {
	s := strings.TrimSpace(raw)
	if pct, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(pct), 64)
		if err != nil {
			return 0, false
		}
		return time.Duration(f / 100 * float64(length)), true
	}
	sign := 0
	switch {
	case strings.HasPrefix(s, "+"):
		sign, s = 1, s[1:]
	case strings.HasPrefix(s, "-"):
		sign, s = -1, s[1:]
	}
	var secs float64
	for _, part := range strings.Split(s, ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		secs = secs*60 + n
	}
	d := time.Duration(secs * float64(time.Second))
	if sign != 0 {
		return now + time.Duration(sign)*d, true
	}
	return d, true
}

// progress is the bar under a video: time, played part, a knob, length.
func (p *player) progress(w int) string {
	left, right := clock(p.pos)+" ", " "+clock(p.info.Duration)
	room := w - lipgloss.Width(left) - lipgloss.Width(right)
	if room < 3 || p.info.Duration <= 0 {
		return left + right
	}
	done := int(float64(room-1) * float64(p.pos) / float64(p.info.Duration))
	done = max(0, min(room-1, done))
	return left + strings.Repeat("━", done) + bold.Render("●") + faint.Render(strings.Repeat("─", room-1-done)) + right
}

func (v *Viewer) videoTitle() string {
	p := v.vid
	t := filepath.Base(p.path)
	if p.probed && p.err == nil {
		t += fmt.Sprintf(" · %s / %s · %g fps", clock(p.pos), clock(p.info.Duration), min(p.info.FPS, media.MaxFPS))
	}
	switch {
	case p.ended:
		t += " · ended"
	case p.paused:
		t += " · paused"
	}
	if p.probed && (!p.info.Audio || p.mute != "") {
		t += " · no sound"
	}
	if p.speed != 1 {
		t += fmt.Sprintf(" · %g×", p.speed)
	}
	return t + " · " + v.modeName()
}

// clock writes a time as m:ss, or h:mm:ss past an hour.
func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
