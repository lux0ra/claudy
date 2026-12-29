package media

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	pngSig        = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	exifPrefix    = []byte("Exif\x00\x00")
	iccPrefix     = []byte("ICC_PROFILE\x00")
	errWriteError = errors.New("temp file write failed")
)

type writeErrWrapper struct {
	w io.Writer
}

func (e *writeErrWrapper) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil {
		return n, errors.Join(errWriteError, err)
	}
	return n, nil
}

// StripImageMetadataFile removes EXIF/GPS/XMP/IPTC/comment metadata losslessly from JPEG
// and PNG files without decoding or re-encoding pixels (zero quality loss, minimal RAM).
// ICC color profiles and EXIF Orientation (2..8) are preserved.
func StripImageMetadataFile(srcPath, ext string) (outPath string, newSize int64, shaHex string, stripped bool, err error) {
	return StripImageMetadataFileSynced(srcPath, ext, false)
}

// StripImageMetadataFileSynced behaves like StripImageMetadataFile and calls fsync on the
// output temp file before closing when syncFile is true.
func StripImageMetadataFileSynced(srcPath, ext string, syncFile bool) (outPath string, newSize int64, shaHex string, stripped bool, err error) {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch ext {
	case "jpg", "jpeg":
		return stripToTemp(srcPath, syncFile, stripJPEGStream)
	case "png":
		return stripToTemp(srcPath, syncFile, stripPNGStream)
	default:
		return srcPath, 0, "", false, nil
	}
}

func stripToTemp(srcPath string, syncFile bool, fn func(r io.Reader, w io.Writer) (bool, error)) (string, int64, string, bool, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return srcPath, 0, "", false, err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(srcPath), ".claudy-noexif-*")
	if err != nil {
		return srcPath, 0, "", false, err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	var written int64
	br := thumbReaderPool.Get().(*bufio.Reader)
	br.Reset(in)
	defer func() {
		br.Reset(nil)
		thumbReaderPool.Put(br)
	}()

	bw := thumbWriterPool.Get().(*bufio.Writer)
	bw.Reset(&writeErrWrapper{w: io.MultiWriter(tmp, hasher, &countSink{n: &written})})
	defer func() {
		bw.Reset(io.Discard)
		thumbWriterPool.Put(bw)
	}()

	changed, procErr := fn(br, bw)
	if procErr != nil {
		if errors.Is(procErr, errWriteError) {
			return srcPath, 0, "", false, procErr
		}
		// Malformed input: leave original untouched.
		return srcPath, 0, "", false, nil
	}
	if !changed {
		return srcPath, 0, "", false, nil
	}
	if err := bw.Flush(); err != nil {
		return srcPath, 0, "", false, err
	}
	if syncFile {
		if err := tmp.Sync(); err != nil {
			return srcPath, 0, "", false, err
		}
	}
	if err := tmp.Close(); err != nil {
		return srcPath, 0, "", false, err
	}
	keep = true
	return tmpPath, written, hex.EncodeToString(hasher.Sum(nil)), true, nil
}

type countSink struct{ n *int64 }

func (c *countSink) Write(p []byte) (int, error) {
	*c.n += int64(len(p))
	return len(p), nil
}

// parseEXIFOrientation extracts TIFF IFD0 tag 0x0112 (Orientation, 1..8) from an APP1 EXIF payload.
// Returns 0 if not present or malformed.
func parseEXIFOrientation(payload []byte) uint16 {
	if len(payload) < 14 || !bytes.HasPrefix(payload, exifPrefix) {
		return 0
	}
	tiff := payload[6:]
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return 0
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	ifdOff := int(bo.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return 0
	}
	entries := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	if entries > 256 {
		entries = 256
	}
	pos := ifdOff + 2
	for i := 0; i < entries && pos+12 <= len(tiff); i++ {
		tag := bo.Uint16(tiff[pos : pos+2])
		typ := bo.Uint16(tiff[pos+2 : pos+4])
		cnt := bo.Uint32(tiff[pos+4 : pos+8])
		if tag == 0x0112 && typ == 3 && cnt == 1 {
			val := bo.Uint16(tiff[pos+8 : pos+10])
			if val >= 1 && val <= 8 {
				return val
			}
			return 0
		}
		pos += 12
	}
	return 0
}

// buildMinimalOrientationAPP1 builds a tiny 36-byte APP1 segment containing ONLY the
// EXIF Orientation tag (2..8) so smartphone portrait photos never rotate sideways.
func buildMinimalOrientationAPP1(orientation uint16) []byte {
	// APP1 marker (2) + length (2) + "Exif\0\0" (6) + TIFF hdr (8) + IFD count (2) + 1 entry (12) + nextIFD (4) = 36 bytes
	var seg [36]byte
	seg[0] = 0xFF
	seg[1] = 0xE1
	binary.BigEndian.PutUint16(seg[2:4], 34) // length includes the 2 length bytes
	copy(seg[4:10], exifPrefix)
	// Big-endian TIFF header ("MM", 0x002A, IFD0 offset = 8)
	seg[10], seg[11] = 'M', 'M'
	binary.BigEndian.PutUint16(seg[12:14], 42)
	binary.BigEndian.PutUint32(seg[14:18], 8)
	// IFD0: 1 entry
	binary.BigEndian.PutUint16(seg[18:20], 1)
	// Entry: tag=0x0112 (Orientation), type=3 (SHORT), count=1, value=orientation
	binary.BigEndian.PutUint16(seg[20:22], 0x0112)
	binary.BigEndian.PutUint16(seg[22:24], 3)
	binary.BigEndian.PutUint32(seg[24:28], 1)
	binary.BigEndian.PutUint16(seg[28:30], orientation)
	// next IFD offset = 0 (bytes 32..35 already zero)
	return seg[:]
}

// stripJPEGStream copies JPEG segments while dropping EXIF/GPS/XMP (APP1), vendor APP2..APP15
// (except ICC_PROFILE), and COM (0xFE). JFIF (APP0), ICC_PROFILE (APP2), non-trivial EXIF
// Orientation (2..8), and scan payload are preserved.
func stripJPEGStream(r io.Reader, w io.Writer) (bool, error) {
	var soi [2]byte
	if _, err := io.ReadFull(r, soi[:]); err != nil {
		return false, err
	}
	if soi[0] != 0xFF || soi[1] != 0xD8 {
		return false, io.ErrUnexpectedEOF
	}
	if _, err := w.Write(soi[:]); err != nil {
		return false, err
	}

	changed := false
	var hdr [2]byte
	var lenBuf [2]byte
	var segHdr [4]byte
	var singleMarker [2]byte
	orientationEmitted := false

	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF {
				return changed, nil
			}
			return false, err
		}
		if hdr[0] != 0xFF {
			return false, io.ErrUnexpectedEOF
		}
		// Skip fill 0xFF bytes per JPEG spec.
		marker := hdr[1]
		for marker == 0xFF {
			var b [1]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return false, err
			}
			marker = b[0]
		}
		if marker == 0x00 {
			return false, io.ErrUnexpectedEOF
		}

		// Start of Scan (SOS) or End of Image (EOI): copy remainder verbatim.
		if marker == 0xDA || marker == 0xD9 {
			singleMarker[0], singleMarker[1] = 0xFF, marker
			if _, err := w.Write(singleMarker[:]); err != nil {
				return false, err
			}
			if marker == 0xDA {
				if _, err := io.Copy(w, r); err != nil {
					return false, err
				}
			}
			return changed, nil
		}

		// Standalone markers without length payload (RST0..RST7, TEM).
		if (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			singleMarker[0], singleMarker[1] = 0xFF, marker
			if _, err := w.Write(singleMarker[:]); err != nil {
				return false, err
			}
			continue
		}

		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			return false, err
		}
		segLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if segLen < 2 {
			return false, io.ErrUnexpectedEOF
		}
		payloadLen := int64(segLen - 2)

		// APP1 (EXIF/XMP): drop all metadata, but preserve Orientation 2..8 in a minimal 36-byte APP1.
		if marker == 0xE1 {
			// Read up to 64 KiB (max JPEG segment payload is 65533 bytes) to inspect EXIF Orientation.
			payload := make([]byte, payloadLen)
			if _, err := io.ReadFull(r, payload); err != nil {
				return false, err
			}
			if !orientationEmitted {
				if orient := parseEXIFOrientation(payload); orient >= 2 && orient <= 8 {
					minimal := buildMinimalOrientationAPP1(orient)
					if _, err := w.Write(minimal); err != nil {
						return false, err
					}
					orientationEmitted = true
					// Only mark changed if the original APP1 held more than our minimal tag.
					if !bytes.Equal(payload, minimal[4:]) {
						changed = true
					}
					continue
				}
			}
			changed = true
			continue
		}

		// APP2: preserve ONLY ICC_PROFILE segments; drop MPF thumbnails and other vendor APP2 blocks.
		if marker == 0xE2 {
			if payloadLen >= int64(len(iccPrefix)) {
				var pref [12]byte
				if _, err := io.ReadFull(r, pref[:]); err != nil {
					return false, err
				}
				rem := payloadLen - int64(len(pref))
				if bytes.Equal(pref[:], iccPrefix) {
					segHdr[0], segHdr[1], segHdr[2], segHdr[3] = 0xFF, marker, lenBuf[0], lenBuf[1]
					if _, err := w.Write(segHdr[:]); err != nil {
						return false, err
					}
					if _, err := w.Write(pref[:]); err != nil {
						return false, err
					}
					if _, err := io.CopyN(w, r, rem); err != nil {
						return false, err
					}
					continue
				}
				if _, err := io.CopyN(io.Discard, r, rem); err != nil {
					return false, err
				}
			} else {
				if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
					return false, err
				}
			}
			changed = true
			continue
		}

		// Drop vendor APP3..APP15 (including APP12 Ducky, APP13 IPTC/Photoshop, APP14 Adobe) and COM (0xFE).
		// Note: APP14 (0xEE) carries Adobe CMYK/YCCK color transform flags — preserve it to avoid color inversion.
		if (marker >= 0xE3 && marker <= 0xEF && marker != 0xEE) || marker == 0xFE {
			if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
				return false, err
			}
			changed = true
			continue
		}

		segHdr[0], segHdr[1], segHdr[2], segHdr[3] = 0xFF, marker, lenBuf[0], lenBuf[1]
		if _, err := w.Write(segHdr[:]); err != nil {
			return false, err
		}
		if _, err := io.CopyN(w, r, payloadLen); err != nil {
			return false, err
		}
	}
}

// stripPNGStream copies PNG chunks while dropping metadata chunks (eXIf, tEXt, iTXt, zTXt, tIME).
// Requires a valid IEND chunk before returning changed=true.
func stripPNGStream(r io.Reader, w io.Writer) (bool, error) {
	var sig [8]byte
	if _, err := io.ReadFull(r, sig[:]); err != nil {
		return false, err
	}
	if !bytes.Equal(sig[:], pngSig) {
		return false, io.ErrUnexpectedEOF
	}
	if _, err := w.Write(sig[:]); err != nil {
		return false, err
	}

	changed := false
	var chunkHdr [8]byte
	for {
		if _, err := io.ReadFull(r, chunkHdr[:]); err != nil {
			// Truncated PNG before IEND: refuse to emit partial output.
			return false, io.ErrUnexpectedEOF
		}
		length := binary.BigEndian.Uint32(chunkHdr[:4])
		if length > 128<<20 {
			return false, io.ErrUnexpectedEOF
		}
		chunkType := string(chunkHdr[4:8])
		totalBody := int64(length) + 4 // data + CRC32

		switch chunkType {
		case "eXIf", "tEXt", "iTXt", "zTXt", "tIME":
			if _, err := io.CopyN(io.Discard, r, totalBody); err != nil {
				return false, err
			}
			changed = true
			continue
		}

		if _, err := w.Write(chunkHdr[:]); err != nil {
			return false, err
		}
		if _, err := io.CopyN(w, r, totalBody); err != nil {
			return false, err
		}
		if chunkType == "IEND" {
			return changed, nil
		}
	}
}
