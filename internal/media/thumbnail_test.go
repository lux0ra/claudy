package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// File adapter for the existing image benchmark.
func generateImageThumb(src, dst string) (int, int, int64, error) {
	f, e := os.Open(src)
	if e != nil {
		return 0, 0, 0, e
	}
	defer f.Close()
	out, e := os.Create(dst)
	if e != nil {
		return 0, 0, 0, e
	}
	defer out.Close()
	w, h, e := writeImageThumb(f, out)
	if e != nil {
		return w, h, 0, e
	}
	info, e := out.Stat()
	if e != nil {
		return w, h, 0, e
	}
	return w, h, info.Size(), nil
}
func TestImageThumb(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.png")
	f, e := os.Create(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 16, 16))); e != nil {
		t.Fatal(e)
	}
	f.Close()
	if w, h, n, e := generateImageThumb(src, filepath.Join(dir, "out.jpg")); e != nil || w != 16 || h != 16 || n == 0 {
		t.Fatal(w, h, n, e)
	}
}

func TestVideoThumbnailDescriptor(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, e := exec.LookPath(tool); e != nil {
			t.Skip("requires " + tool)
		}
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "fixture.mp4")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-s", "64x64", "-i", "pipe:0", "-c:v", "mpeg4", name)
	cmd.Stdin = bytes.NewReader(make([]byte, 64*64*3/2*10))
	if msg, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("fixture: %v %s", e, msg)
	}
	src, e := os.Open(name)
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	if probeDurationMs(t.Context(), src, true) <= 0 {
		t.Fatal("duration unavailable")
	}
	out, e := os.CreateTemp(dir, "image")
	if e != nil {
		t.Fatal(e)
	}
	defer out.Close()
	if e = generateVideoThumb(t.Context(), src, out); e != nil {
		t.Fatal(e)
	}
	out.Seek(0, 0)
	if _, e = jpeg.DecodeConfig(out); e != nil {
		t.Fatal(e)
	}
}

func TestMediaCommandIsolation(t *testing.T) {
	t.Setenv("S3_SECRET_ACCESS_KEY", "fixture")
	for _, name := range []string{"ffprobe", "ffmpeg"} {
		cmd := mediaCommand(t.Context(), name, "/dev/fd/3")
		if len(cmd.Env) != 1 || cmd.Env[0] != "LANG=C" {
			t.Fatal("unexpected child environment")
		}
		if cmd.Args[1] != "-protocol_whitelist" || cmd.Args[2] != "file,pipe" || cmd.Args[3] != "-format_whitelist" {
			t.Fatal(cmd.Args)
		}
	}
}
