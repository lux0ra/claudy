package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestOptimizeJPEGShrinksQuality100(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / 400),
				G: uint8((y * 255) / 300),
				B: uint8(((x ^ y) * 3) & 255),
				A: 255,
			})
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}

	src := filepath.Join(t.TempDir(), "heavy.jpg")
	if err := os.WriteFile(src, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	newPath, newSize, newSHA, optimized, err := optimizeImageFile(src, "jpg", 1024)
	if err != nil {
		t.Fatalf("optimizeImageFile: %v", err)
	}
	if !optimized {
		t.Fatalf("expected quality-100 JPEG to be optimized (orig=%d)", raw.Len())
	}
	if newSize >= int64(raw.Len()) {
		t.Fatalf("expected smaller size, got %d >= %d", newSize, raw.Len())
	}
	if len(newSHA) != 64 {
		t.Fatalf("expected sha256 hex, got %q", newSHA)
	}
	f, err := os.Open(newPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := image.Decode(f); err != nil {
		t.Fatalf("optimized JPEG should decode cleanly: %v", err)
	}
}

func TestOptimizePNGRecompressesUncompressed(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var raw bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&raw, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	src := filepath.Join(t.TempDir(), "raw.png")
	if err := os.WriteFile(src, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	newPath, newSize, _, optimized, err := optimizeImageFile(src, "png", 1024)
	if err != nil {
		t.Fatalf("optimizeImageFile: %v", err)
	}
	if !optimized || newSize >= int64(raw.Len()) {
		t.Fatalf("expected uncompressed PNG to shrink (opt=%v, new=%d, orig=%d)", optimized, newSize, raw.Len())
	}
	_ = os.Remove(newPath)
}

func TestOptimizeSkipsTinyImages(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var raw bytes.Buffer
	_ = png.Encode(&raw, img)
	src := filepath.Join(t.TempDir(), "tiny.png")
	if err := os.WriteFile(src, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, _, optimized, err := OptimizeImageFile(src, "png")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if optimized {
		t.Fatalf("expected tiny image to be skipped")
	}
}
