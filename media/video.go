// Package media plays video as a stream of frames for a terminal picture. It
// runs ffmpeg (and ffprobe), which must be on PATH: Go has no video decoders,
// and ffmpeg decodes, scales and paces nothing else needs to.
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Exts are the video file extensions offered for playing.
var Exts = []string{".mp4", ".mkv", ".webm", ".mov", ".avi", ".m4v", ".wmv", ".flv", ".mpg", ".mpeg", ".ts", ".m2ts", ".mts", ".3gp", ".ogv"}

// ErrNoFFmpeg says ffmpeg is missing, with how to get it.
var ErrNoFFmpeg = errors.New("video needs ffmpeg on PATH (Windows: winget install Gyan.FFmpeg)")

// Info is what ffprobe says of a video.
type Info struct {
	Width, Height int
	FPS           float64
	Duration      time.Duration
	Audio         bool // it has a sound track
}

// Probe reads a video's size, frame rate and length.
func Probe(ctx context.Context, path string) (Info, error) {
	var in Info
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return in, ErrNoFFmpeg
	}
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-show_entries", "stream=codec_type,width,height,avg_frame_rate:format=duration", "-of", "json", path).Output()
	if err != nil {
		return in, fmt.Errorf("ffprobe: %w", err)
	}
	type stream struct {
		Type          string `json:"codec_type"`
		Width, Height int
		Rate          string `json:"avg_frame_rate"`
	}
	var r struct {
		Streams []stream
		Format  struct {
			Duration string
		}
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return in, fmt.Errorf("no video stream in %s", path)
	}
	var st stream
	found := false
	for _, s := range r.Streams {
		switch {
		case s.Type == "audio":
			in.Audio = true
		case s.Type == "video" && !found:
			st, found = s, true
		}
	}
	if !found {
		return in, fmt.Errorf("no video stream in %s", path)
	}
	in.Width, in.Height = st.Width, st.Height
	in.FPS = 25
	if num, den, ok := strings.Cut(st.Rate, "/"); ok {
		n, _ := strconv.ParseFloat(num, 64)
		d, _ := strconv.ParseFloat(den, 64)
		if n > 0 && d > 0 {
			in.FPS = n / d
		}
	}
	if secs, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil {
		in.Duration = time.Duration(secs * float64(time.Second))
	}
	return in, nil
}

// Frame is one picture of a video and its time in it.
type Frame struct {
	Image *image.RGBA
	At    time.Duration
}

// MaxFPS caps playback: a full-screen frame of coloured characters is 100–200
// KB to the terminal, which few keep up with at 60.
const MaxFPS = 30

// Play streams frames of path from a time on, scaled to w×h pixels, at the
// video's own pace (at most MaxFPS) times speed. Frames the reader is late
// for are dropped, so the picture keeps time rather than falling behind. The
// channel closes at the end or when ctx is done, which also stops ffmpeg.
func Play(ctx context.Context, path string, in Info, w, h int, from time.Duration, speed float64) (<-chan Frame, error) {
	if speed <= 0 {
		speed = 1
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, ErrNoFFmpeg
	}
	fps := min(in.FPS, MaxFPS)
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin",
		"-ss", fmt.Sprintf("%.3f", from.Seconds()), "-i", path, "-an",
		"-vf", fmt.Sprintf("setpts=PTS/%g,fps=%g,scale=%d:%d", speed, fps, w, h),
		"-f", "rawvideo", "-pix_fmt", "rgba", "-")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	frames := make(chan Frame, 1)
	go func() {
		defer close(frames)
		defer cmd.Wait()
		step := time.Duration(float64(time.Second) / fps)
		start := time.Now()
		for n := 0; ; n++ {
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			if _, err := io.ReadFull(stdout, img.Pix); err != nil {
				return
			}
			due := start.Add(time.Duration(n) * step)
			if late := time.Since(due); late > step {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(due)):
			}
			select {
			case frames <- Frame{img, from + time.Duration(float64(time.Duration(n)*step)*speed)}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return frames, nil
}

// ErrNoFFplay says the sound cannot play: ffplay, which comes with ffmpeg,
// is missing.
var ErrNoFFplay = errors.New("no ffplay on PATH, so no sound (it comes with ffmpeg)")

// Sound plays path's sound track from a time on, without a window, until
// the end or until ctx is done. ffplay keeps wall-clock time as Play does, so
// the two stay together when started together.
func Sound(ctx context.Context, path string, from time.Duration, speed float64) error {
	if _, err := exec.LookPath("ffplay"); err != nil {
		return ErrNoFFplay
	}
	args := []string{"-nodisp", "-autoexit", "-vn", "-loglevel", "quiet", "-ss", fmt.Sprintf("%.3f", from.Seconds())}
	if speed > 0 && speed != 1 {
		// atempo changes tempo, not pitch; it takes 0.5 to 2.
		args = append(args, "-af", fmt.Sprintf("atempo=%g", speed))
	}
	cmd := exec.CommandContext(ctx, "ffplay", append(args, path)...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// Fit is the frame size for a box of cols×rows cells drawn at 2×4 pixels a
// cell (enough for every picture mode), keeping the video's proportions: the
// pixels are square, as a cell is about twice as tall as wide. Even sizes,
// which some scalers want.
func Fit(in Info, cols, rows int) (w, h int) {
	bw, bh := cols*2, rows*4
	if in.Width <= 0 || in.Height <= 0 || bw <= 0 || bh <= 0 {
		return 2, 2
	}
	w, h = bw, bw*in.Height/in.Width
	if h > bh {
		w, h = bh*in.Width/in.Height, bh
	}
	return max(2, w&^1), max(2, h&^1)
}
