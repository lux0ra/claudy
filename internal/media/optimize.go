package media

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"
)

const (
	// Keep image decode memory bounded on 1 GiB RAM VPS instances.
	maxOptimizeFileBytes = 25 << 20
	maxOptimizePixels    = 20_000_000
	defaultMinOptBytes   = 100 << 10
	jpegOptimizeQuality  = 82
)

// OptimizeImageFile re-encodes large JPEG/PNG images with lossless-safe compression
// (PNG BestCompression) or visually transparent quality (JPEG Q=82), writing a new
// temporary file alongside srcPath ONLY when output is at least 5% smaller.
// On any decode error, unsupported format, or non-smaller result it leaves srcPath untouched.
func OptimizeImageFile(srcPath, ext string) (newPath string, newSize int64, newSHA string, optimized bool, err error) {
	return optimizeImageFile(srcPath, ext, defaultMinOptBytes)
}

func optimizeImageFile(srcPath, ext string, minBytes int64) (newPath string, newSize int64, newSHA string, optimized bool, err error) {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	if ext != "jpg" && ext != "jpeg" && ext != "png" {
		return srcPath, 0, "", false, nil
	}

	fi, err := os.Stat(srcPath)
	if err != nil {
		return srcPath, 0, "", false, err
	}
	origSize := fi.Size()
	if origSize < minBytes || origSize > maxOptimizeFileBytes {
		return srcPath, origSize, "", false, nil
	}

	// Read image dimensions before allocating pixel buffers.
	f, err := os.Open(srcPath)
	if err != nil {
		return srcPath, origSize, "", false, err
	}
	cfg, format, cfgErr := image.DecodeConfig(f)
	_ = f.Close()
	if cfgErr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return srcPath, origSize, "", false, nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxOptimizePixels {
		return srcPath, origSize, "", false, nil
	}
	if format != "jpeg" && format != "png" {
		return srcPath, origSize, "", false, nil
	}

	f, err = os.Open(srcPath)
	if err != nil {
		return srcPath, origSize, "", false, err
	}
	img, _, decErr := image.Decode(f)
	_ = f.Close()
	if decErr != nil {
		return srcPath, origSize, "", false, nil
	}

	outPath := srcPath + ".opt"
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return srcPath, origSize, "", false, err
	}

	hasher := sha256.New()
	cw := &countingHashWriter{w: out, h: hasher}

	var encErr error
	switch format {
	case "jpeg":
		encErr = jpeg.Encode(cw, img, &jpeg.Options{Quality: jpegOptimizeQuality})
	case "png":
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		encErr = enc.Encode(cw, img)
	}
	closeErr := out.Close()

	if encErr != nil || closeErr != nil {
		_ = os.Remove(outPath)
		return srcPath, origSize, "", false, nil
	}

	// Keep the original unless optimization yields a meaningful >=5% size reduction.
	if cw.n <= 0 || cw.n >= origSize-(origSize/20) {
		_ = os.Remove(outPath)
		return srcPath, origSize, "", false, nil
	}

	return outPath, cw.n, hex.EncodeToString(hasher.Sum(nil)), true, nil
}

type countingHashWriter struct {
	w io.Writer
	h io.Writer
	n int64
}

func (c *countingHashWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		_, _ = c.h.Write(p[:n])
		c.n += int64(n)
	}
	return n, err
}
