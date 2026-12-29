package media

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Keep image decode memory bounded on 1 GiB RAM VPS instances.
	maxOptimizeFileBytes    = 25 << 20
	maxOptimizePixels       = 12_000_000 // <= 12 MP (~48 MiB RGBA)
	maxOptimizeDecodedBytes = 48 << 20
	defaultMinOptBytes      = 100 << 10
	jpegOptimizeQuality     = 82
)

// Serialize heavy image decode/encode to 1 concurrent job so 1 GiB VPS instances never OOM.
var optimizeSem = make(chan struct{}, 1)

// OptimizeImageFile re-encodes large JPEG/PNG images with safe compression, writing a new
// temporary file alongside srcPath ONLY when output is at least 5% smaller.
// Preserves JPEG EXIF Orientation (rotated into pixels) and ICC color profiles, and skips
// animated PNGs (APNG) or ICC-tagged PNGs so animation/Display P3 colors are never lost.
func OptimizeImageFile(srcPath, ext string) (newPath string, newSize int64, newSHA string, optimized bool, err error) {
	return optimizeImageFile(srcPath, ext, defaultMinOptBytes, false)
}

// OptimizeImageFileSynced behaves like OptimizeImageFile and fsyncs the output temp file
// when syncFile is true.
func OptimizeImageFileSynced(srcPath, ext string, syncFile bool) (newPath string, newSize int64, newSHA string, optimized bool, err error) {
	return optimizeImageFile(srcPath, ext, defaultMinOptBytes, syncFile)
}

func bytesPerPixel(m color.Model) int64 {
	switch m {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.Gray16Model:
		return 2
	case color.GrayModel, color.AlphaModel:
		return 1
	default:
		return 4
	}
}

// scanJPEGPreserve extracts EXIF Orientation (1..8) and any APP2 ICC_PROFILE raw segments
// (including marker + length bytes) before decoding.
func scanJPEGPreserve(r io.Reader) (orientation uint16, iccSegments [][]byte) {
	var soi [2]byte
	if _, err := io.ReadFull(r, soi[:]); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return 0, nil
	}
	var hdr [2]byte
	var lenBuf [2]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil || hdr[0] != 0xFF {
			return orientation, iccSegments
		}
		marker := hdr[1]
		for marker == 0xFF {
			var b [1]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return orientation, iccSegments
			}
			marker = b[0]
		}
		if marker == 0xDA || marker == 0xD9 || marker == 0x00 {
			return orientation, iccSegments
		}
		if (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			continue
		}
		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			return orientation, iccSegments
		}
		segLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if segLen < 2 {
			return orientation, iccSegments
		}
		payloadLen := int64(segLen - 2)
		switch marker {
		case 0xE1:
			if orientation == 0 {
				buf := make([]byte, payloadLen)
				if _, err := io.ReadFull(r, buf); err != nil {
					return orientation, iccSegments
				}
				orientation = parseEXIFOrientation(buf)
			} else if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
				return orientation, iccSegments
			}
		case 0xE2:
			if payloadLen >= int64(len(iccPrefix)) && len(iccSegments) < 16 {
				buf := make([]byte, payloadLen)
				if _, err := io.ReadFull(r, buf); err != nil {
					return orientation, iccSegments
				}
				if bytes.HasPrefix(buf, iccPrefix) {
					seg := make([]byte, 4+len(buf))
					seg[0], seg[1], seg[2], seg[3] = 0xFF, 0xE2, lenBuf[0], lenBuf[1]
					copy(seg[4:], buf)
					iccSegments = append(iccSegments, seg)
				}
			} else if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
				return orientation, iccSegments
			}
		default:
			if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
				return orientation, iccSegments
			}
		}
	}
}

// pngShouldSkipOptimization returns true for APNG (acTL) or ICC-tagged PNGs (iCCP)
// because Go's stdlib image/png encoder would strip animation frames and Display P3 profiles.
func pngShouldSkipOptimization(r io.Reader) bool {
	var sig [8]byte
	if _, err := io.ReadFull(r, sig[:]); err != nil || !bytes.Equal(sig[:], pngSig) {
		return true
	}
	var hdr [8]byte
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return false
		}
		length := binary.BigEndian.Uint32(hdr[:4])
		ctype := string(hdr[4:8])
		if ctype == "acTL" || ctype == "iCCP" {
			return true
		}
		if ctype == "IDAT" || ctype == "IEND" {
			return false
		}
		if length > 32<<20 {
			return true
		}
		if _, err := io.CopyN(io.Discard, r, int64(length)+4); err != nil {
			return true
		}
	}
	return false
}

// applyEXIFOrientation physically rotates/flips img according to EXIF Orientation 2..8.
func applyEXIFOrientation(img image.Image, orient uint16) image.Image {
	if orient < 2 || orient > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var dst *image.NRGBA
	if orient >= 5 {
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
	} else {
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.At(b.Min.X+x, b.Min.Y+y)
			switch orient {
			case 2: // flip horizontal
				dst.Set(w-1-x, y, c)
			case 3: // rotate 180
				dst.Set(w-1-x, h-1-y, c)
			case 4: // flip vertical
				dst.Set(x, h-1-y, c)
			case 5: // transpose
				dst.Set(y, x, c)
			case 6: // rotate 90 CW
				dst.Set(h-1-y, x, c)
			case 7: // transverse
				dst.Set(h-1-y, w-1-x, c)
			case 8: // rotate 270 CW (90 CCW)
				dst.Set(y, w-1-x, c)
			}
		}
	}
	return dst
}

// injectJPEGSegments writes encoded JPEG bytes to w while inserting iccSegments right after SOI.
type jpegICCInjector struct {
	w        io.Writer
	segments [][]byte
	injected bool
	lead     [2]byte
	leadN    int
}

func (j *jpegICCInjector) Write(p []byte) (int, error) {
	if j.injected || len(j.segments) == 0 {
		return j.w.Write(p)
	}
	origLen := len(p)
	for j.leadN < 2 && len(p) > 0 {
		j.lead[j.leadN] = p[0]
		j.leadN++
		p = p[1:]
	}
	if j.leadN < 2 {
		return origLen, nil
	}
	if _, err := j.w.Write(j.lead[:]); err != nil {
		return 0, err
	}
	if j.lead[0] == 0xFF && j.lead[1] == 0xD8 {
		for _, seg := range j.segments {
			if _, err := j.w.Write(seg); err != nil {
				return 0, err
			}
		}
	}
	j.injected = true
	if len(p) > 0 {
		if _, err := j.w.Write(p); err != nil {
			return 0, err
		}
	}
	return origLen, nil
}

func optimizeImageFile(srcPath, ext string, minBytes int64, syncFile bool) (newPath string, newSize int64, newSHA string, optimized bool, err error) {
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

	f, err := os.Open(srcPath)
	if err != nil {
		return srcPath, origSize, "", false, err
	}
	defer f.Close()

	// Read image dimensions and color model before allocating pixel buffers.
	cfg, format, cfgErr := image.DecodeConfig(f)
	if cfgErr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return srcPath, origSize, "", false, nil
	}
	if format != "jpeg" && format != "png" {
		return srcPath, origSize, "", false, nil
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	bpp := bytesPerPixel(cfg.ColorModel)
	if pixels > maxOptimizePixels || pixels*bpp > maxOptimizeDecodedBytes || bpp > 4 {
		return srcPath, origSize, "", false, nil
	}

	var orient uint16
	var iccSegs [][]byte
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return srcPath, origSize, "", false, nil
	}
	if format == "jpeg" {
		orient, iccSegs = scanJPEGPreserve(f)
	} else if format == "png" {
		if pngShouldSkipOptimization(f) {
			return srcPath, origSize, "", false, nil
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return srcPath, origSize, "", false, nil
	}

	// Acquire single-slot semaphore around pixel decode + re-encode to keep peak RAM safe on 1 GiB VPS.
	optimizeSem <- struct{}{}
	defer func() { <-optimizeSem }()

	br := thumbReaderPool.Get().(*bufio.Reader)
	br.Reset(f)
	img, _, decErr := image.Decode(br)
	br.Reset(nil)
	thumbReaderPool.Put(br)
	if decErr != nil {
		return srcPath, origSize, "", false, nil
	}
	if format == "jpeg" && orient >= 2 && orient <= 8 {
		img = applyEXIFOrientation(img, orient)
	}

	out, err := os.CreateTemp(filepath.Dir(srcPath), ".claudy-opt-*")
	if err != nil {
		return srcPath, origSize, "", false, err
	}
	outPath := out.Name()
	keep := false
	defer func() {
		_ = out.Close()
		if !keep {
			_ = os.Remove(outPath)
		}
	}()

	hasher := sha256.New()
	cw := &countingHashWriter{w: out, h: hasher}
	bw := thumbWriterPool.Get().(*bufio.Writer)
	bw.Reset(cw)
	defer func() {
		bw.Reset(io.Discard)
		thumbWriterPool.Put(bw)
	}()

	var encErr error
	switch format {
	case "jpeg":
		var dst io.Writer = bw
		if len(iccSegs) > 0 {
			dst = &jpegICCInjector{w: bw, segments: iccSegs}
		}
		encErr = jpeg.Encode(dst, img, &jpeg.Options{Quality: jpegOptimizeQuality})
	case "png":
		// DefaultCompression is 3-5x faster than BestCompression on 1-2 vCPU VPS with ~1-3% size delta.
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		encErr = enc.Encode(bw, img)
	}
	if encErr == nil {
		encErr = bw.Flush()
	}
	if encErr == nil && syncFile {
		encErr = out.Sync()
	}
	closeErr := out.Close()

	if encErr != nil || closeErr != nil {
		return srcPath, origSize, "", false, nil
	}

	// Keep the original unless optimization yields a meaningful >=5% size reduction.
	if cw.n <= 0 || cw.n >= origSize-(origSize/20) {
		return srcPath, origSize, "", false, nil
	}

	keep = true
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
