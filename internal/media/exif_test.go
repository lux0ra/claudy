package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestStripJPEGMetadataPreservesICCAndPixels(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(2, 2, color.RGBA{R: 120, G: 200, B: 80, A: 255})
	var base bytes.Buffer
	if err := jpeg.Encode(&base, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	raw := base.Bytes()
	// Inject fake APP1 (EXIF), APP2 (ICC_PROFILE), and COM right after SOI (FF D8).
	exifPayload := []byte("Exif\x00\x00GPS_SECRET_COORDS")
	iccPayload := []byte("ICC_PROFILE\x00dummy-icc-data")
	comPayload := []byte("Camera Serial 12345")

	var withMeta bytes.Buffer
	withMeta.Write(raw[:2]) // SOI
	writeSeg := func(marker byte, payload []byte) {
		withMeta.Write([]byte{0xFF, marker})
		var lb [2]byte
		binary.BigEndian.PutUint16(lb[:], uint16(len(payload)+2))
		withMeta.Write(lb[:])
		withMeta.Write(payload)
	}
	writeSeg(0xE1, exifPayload)
	writeSeg(0xE2, iccPayload)
	writeSeg(0xFE, comPayload)
	withMeta.Write(raw[2:])

	src := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(src, withMeta.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	out, size, sha, stripped, err := StripImageMetadataFile(src, "jpg")
	if err != nil {
		t.Fatalf("strip failed: %v", err)
	}
	if !stripped {
		t.Fatal("expected stripped=true")
	}
	defer os.Remove(out)

	cleaned, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(cleaned)) != size || len(sha) != 64 {
		t.Fatalf("unexpected size/sha: len=%d size=%d sha=%q", len(cleaned), size, sha)
	}
	if bytes.Contains(cleaned, []byte("GPS_SECRET_COORDS")) {
		t.Fatal("EXIF APP1 payload leaked")
	}
	if bytes.Contains(cleaned, []byte("Camera Serial 12345")) {
		t.Fatal("COM payload leaked")
	}
	if !bytes.Contains(cleaned, []byte("ICC_PROFILE")) {
		t.Fatal("ICC_PROFILE APP2 should be preserved")
	}
	if _, err := jpeg.Decode(bytes.NewReader(cleaned)); err != nil {
		t.Fatalf("cleaned JPEG invalid: %v", err)
	}
}

func TestStripPNGMetadataDropsEXIFAndText(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var base bytes.Buffer
	if err := png.Encode(&base, img); err != nil {
		t.Fatal(err)
	}
	raw := base.Bytes()

	// Insert a tEXt chunk and eXIf chunk right after PNG signature + IHDR (first chunk).
	ihdrLen := binary.BigEndian.Uint32(raw[8:12])
	afterIHDR := 8 + 4 + 4 + int(ihdrLen) + 4

	var withMeta bytes.Buffer
	withMeta.Write(raw[:afterIHDR])
	writeChunk := func(typ string, data []byte) {
		var lb [4]byte
		binary.BigEndian.PutUint32(lb[:], uint32(len(data)))
		withMeta.Write(lb[:])
		withMeta.WriteString(typ)
		withMeta.Write(data)
		h := crc32.NewIEEE()
		h.Write([]byte(typ))
		h.Write(data)
		var cb [4]byte
		binary.BigEndian.PutUint32(cb[:], h.Sum32())
		withMeta.Write(cb[:])
	}
	writeChunk("tEXt", []byte("Author\x00SecretAuthor"))
	writeChunk("eXIf", []byte("MM\x00\x2aSECRET_EXIF"))
	withMeta.Write(raw[afterIHDR:])

	src := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(src, withMeta.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	out, _, _, stripped, err := StripImageMetadataFile(src, "png")
	if err != nil || !stripped {
		t.Fatalf("expected stripped PNG, got stripped=%v err=%v", stripped, err)
	}
	defer os.Remove(out)

	cleaned, _ := os.ReadFile(out)
	if bytes.Contains(cleaned, []byte("SecretAuthor")) || bytes.Contains(cleaned, []byte("SECRET_EXIF")) {
		t.Fatal("PNG metadata leaked")
	}
	if _, err := png.Decode(bytes.NewReader(cleaned)); err != nil {
		t.Fatalf("cleaned PNG invalid: %v", err)
	}
}
