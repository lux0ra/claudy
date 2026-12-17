package media

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkThumb1600x1200(b *testing.B) {
	tmp := b.TempDir()
	srcPath := filepath.Join(tmp, "src.png")
	dstPath := filepath.Join(tmp, "dst.jpg")

	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := 0; y < 1200; y++ {
		off := y * img.Stride
		for x := 0; x < 1600; x++ {
			img.Pix[off+x*4+0] = uint8((x * 3 + y) & 0xff)
			img.Pix[off+x*4+1] = uint8((x + y*5) & 0xff)
			img.Pix[off+x*4+2] = uint8((x ^ y) & 0xff)
			img.Pix[off+x*4+3] = 255
		}
	}
	f, err := os.Create(srcPath)
	if err != nil {
		b.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		b.Fatal(err)
	}
	_ = f.Close()
	_ = color.RGBA{}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w, h, sz, err := generateImageThumb(srcPath, dstPath)
		if err != nil || w != 1600 || h != 1200 || sz <= 0 {
			b.Fatalf("thumb failed: w=%d h=%d sz=%d err=%v", w, h, sz, err)
		}
	}
}
