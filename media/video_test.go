package media

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// fakeTools puts stand-ins for ffprobe and ffmpeg on PATH: ffprobe reports a
// 4×2 video at 10 fps, 1 s long; ffmpeg writes frames of the asked size,
// frame n filled with the byte n.
func fakeTools(t *testing.T, frames int) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in ffmpeg is a shell script")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(`#!/bin/sh
echo '{"streams":[{"codec_type":"video","width":4,"height":2,"avg_frame_rate":"10/1"},{"codec_type":"audio"}],"format":{"duration":"1.000"}}'
`), 0o755)
	os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(`#!/bin/sh
for a in "$@"; do case "$a" in *scale=*) size="${a#*scale=}";; esac; done
w="${size%%:*}"; h="${size##*:}"; n=$((w*h*4))
i=0
while [ $i -lt `+itoa(frames)+` ]; do
  head -c $n /dev/zero | tr '\0' "$(printf "\\$(printf %o $((i+1)))")"
  i=$((i+1))
done
`), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func TestProbeAndPlay(t *testing.T) {
	fakeTools(t, 5)
	in, err := Probe(context.Background(), "clip.mp4")
	if err != nil || in.Width != 4 || in.Height != 2 || in.FPS != 10 || in.Duration != time.Second || !in.Audio {
		t.Fatalf("%+v %v", in, err)
	}
	w, h := Fit(in, 10, 5)
	if w != 20 || h != 10 {
		t.Errorf("fit %d×%d, want 20×10 (2:1 in a 20×20 box)", w, h)
	}
	start := time.Now()
	frames, err := Play(context.Background(), "clip.mp4", in, w, h, 2*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got []Frame
	for f := range frames {
		got = append(got, f)
	}
	if len(got) != 5 || got[0].Image.Pix[0] != 1 || got[4].Image.Pix[0] != 5 || got[4].Image.Bounds().Dx() != 20 {
		t.Fatalf("%d frames", len(got))
	}
	if got[1].At != 2*time.Second+100*time.Millisecond {
		t.Errorf("second frame at %v", got[1].At)
	}
	if took := time.Since(start); took < 350*time.Millisecond {
		t.Errorf("5 frames at 10 fps took %v: not paced", took)
	}
}

func TestStopEarly(t *testing.T) {
	fakeTools(t, 1000)
	in, _ := Probe(context.Background(), "clip.mp4")
	ctx, cancel := context.WithCancel(context.Background())
	frames, err := Play(ctx, "clip.mp4", in, 4, 2, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	<-frames
	cancel()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-frames:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("frames kept coming after cancel")
		}
	}
}

func TestNoFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := Probe(context.Background(), "x.mp4"); err != ErrNoFFmpeg {
		t.Errorf("probe without ffprobe: %v", err)
	}
}

func TestSound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in ffplay is a shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	os.WriteFile(filepath.Join(dir, "ffplay"), []byte("#!/bin/sh\necho \"$@\" > "+log+"\nexec sleep 30\n"), 0o755)
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithCancel(context.Background())
	if err := Sound(ctx, "clip.mp4", 1500*time.Millisecond, 1.5); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	b, _ := os.ReadFile(log)
	if got := string(b); got != "-nodisp -autoexit -vn -loglevel quiet -ss 1.500 -af atempo=1.5 clip.mp4\n" {
		t.Errorf("ffplay started with %q", got)
	}
	cancel()
	t.Setenv("PATH", t.TempDir())
	if err := Sound(context.Background(), "clip.mp4", 0, 1); err != ErrNoFFplay {
		t.Errorf("without ffplay: %v", err)
	}
}
