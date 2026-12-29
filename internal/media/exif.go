package media

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// StripImageMetadataFile removes EXIF/GPS/XMP/IPTC/comment metadata losslessly from JPEG
// and PNG files without decoding or re-encoding pixels (zero quality loss, minimal RAM).
// ICC color profiles are preserved. For unsupported or malformed files it returns stripped=false
// and leaves srcPath untouched.
func StripImageMetadataFile(srcPath, ext string) (outPath string, newSize int64, shaHex string, stripped bool, err error) {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch ext {
	case "jpg", "jpeg":
		return stripToTemp(srcPath, stripJPEGStream)
	case "png":
		return stripToTemp(srcPath, stripPNGStream)
	default:
		return srcPath, 0, "", false, nil
	}
}

func stripToTemp(srcPath string, fn func(r io.Reader, w io.Writer) (bool, error)) (string, int64, string, bool, error) {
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
	bw := bufio.NewWriterSize(io.MultiWriter(tmp, hasher, &countSink{n: &written}), 64*1024)

	changed, err := fn(bufio.NewReaderSize(in, 64*1024), bw)
	if err != nil || !changed {
		return srcPath, 0, "", false, nil
	}
	if err := bw.Flush(); err != nil {
		return srcPath, 0, "", false, err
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

// stripJPEGStream copies JPEG segments while dropping EXIF/XMP (APP1), IPTC (APP13), and COM (0xFE).
// JFIF (APP0), ICC_PROFILE (APP2), and scan payload are preserved verbatim.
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

		// Start of Scan (SOS) or End of Image (EOI): copy remainder verbatim.
		if marker == 0xDA || marker == 0xD9 {
			if _, err := w.Write([]byte{0xFF, marker}); err != nil {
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
			if _, err := w.Write([]byte{0xFF, marker}); err != nil {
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

		// Drop APP1 (EXIF/XMP), APP13 (IPTC/Photoshop), and COM (comments).
		if marker == 0xE1 || marker == 0xED || marker == 0xFE {
			if _, err := io.CopyN(io.Discard, r, payloadLen); err != nil {
				return false, err
			}
			changed = true
			continue
		}

		if _, err := w.Write([]byte{0xFF, marker, lenBuf[0], lenBuf[1]}); err != nil {
			return false, err
		}
		if _, err := io.CopyN(w, r, payloadLen); err != nil {
			return false, err
		}
	}
}

// stripPNGStream copies PNG chunks while dropping metadata chunks (eXIf, tEXt, iTXt, zTXt, tIME).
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
			if err == io.EOF {
				return changed, nil
			}
			return false, err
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
