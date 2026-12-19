package storage

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math/big"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrNotFound          = errors.New("object not found")
	ErrRangeNotSatisfied = errors.New("range not satisfiable")
	ErrNotModified       = errors.New("not modified")
	ErrInsufficientSpace = errors.New("insufficient disk space")
	ErrInvalidPath       = errors.New("invalid storage path")
)

const (
	TypeLocal = "local"
	TypeOCI   = "oci"
)

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// ValidFilename matches both legacy 32-char hex names and new 12-char Base62 names with safe extensions.
var (
	ValidLegacyFilename = regexp.MustCompile(`^[a-f0-9]{32}\.[a-z0-9]{1,12}$`)
	ValidShortID        = regexp.MustCompile(`^[A-Za-z0-9]{12}$`)
	ValidAnyID          = regexp.MustCompile(`^(?:[A-Za-z0-9]{12}|[a-f0-9]{32})$`)
	ValidSafeExt        = regexp.MustCompile(`^[a-z0-9]{1,12}$`)
	ValidStorageName    = regexp.MustCompile(`^(?:[A-Za-z0-9]{12}|[a-f0-9]{32})(?:\.[a-z0-9]{1,12})?$`)
)

// BufferPool reuses 256KB buffers across streaming uploads/downloads/ZIP creation.
var BufferPool = sync.Pool{
	New: func() any {
		b := make([]byte, 256*1024)
		return &b
	},
}

// BufWriterPool reuses 256KB buffered writers for disk writes without per-upload allocations.
var BufWriterPool = sync.Pool{
	New: func() any {
		return bufio.NewWriterSize(io.Discard, 256*1024)
	},
}

func isLowerAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func isLowerHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}

func isBase62(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func IsValidSafeExt(ext string) bool {
	if len(ext) == 0 || len(ext) > 12 {
		return false
	}
	for i := 0; i < len(ext); i++ {
		if !isLowerAlnum(ext[i]) {
			return false
		}
	}
	return true
}

func IsValidShortID(id string) bool {
	if len(id) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		if !isBase62(id[i]) {
			return false
		}
	}
	return true
}

func IsValidAnyID(id string) bool {
	if len(id) == 12 {
		return IsValidShortID(id)
	}
	if len(id) == 32 {
		for i := 0; i < 32; i++ {
			if !isLowerHex(id[i]) {
				return false
			}
		}
		return true
	}
	return false
}

func IsValidStorageName(name string) bool {
	if dot := strings.IndexByte(name, '.'); dot >= 0 {
		return IsValidAnyID(name[:dot]) && IsValidSafeExt(name[dot+1:])
	}
	return IsValidAnyID(name)
}

func IsValidLegacyFilename(name string) bool {
	dot := strings.IndexByte(name, '.')
	if dot != 32 {
		return false
	}
	return IsValidAnyID(name[:32]) && IsValidSafeExt(name[33:])
}

func GenerateShortID() (string, error) {
	max := big.NewInt(int64(len(base62Alphabet)))
	out := make([]byte, 12)
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = base62Alphabet[n.Int64()]
	}
	return string(out), nil
}

type ObjectMeta struct {
	Size         int64
	ContentType  string
	ETag         string
	LastModified time.Time
}

type GetOptions struct {
	Range       string
	IfNoneMatch string
}

type ObjectResult struct {
	Meta         ObjectMeta
	Body         io.ReadCloser
	ReadSeeker   io.ReadSeeker
	ContentRange string
	StatusCode   int
}

// Backend is the unified interface for local SSD and cloud object storage.
type Backend interface {
	Type() string
	Put(ctx context.Context, bucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error)
	Head(ctx context.Context, bucket, name string) (ObjectMeta, error)
	Get(ctx context.Context, bucket, name string, opts GetOptions) (*ObjectResult, error)
	Delete(ctx context.Context, bucket, name string) error
}

// ObjectBackend unifies Oracle Object Storage (official OCI SDK) and Universal S3-compatible backends.
type ObjectBackend interface {
	Backend
	Destination(bucket string) string
	Provider() string
	Region() string
	Namespace() string
	ListAll(ctx context.Context, bucket string) ([]OCIObjectInfo, error)
	ListPages(ctx context.Context, bucket string, fn func([]OCIObjectInfo) error) error
	HasLifecycleDeleteRules(ctx context.Context, bucket string) (bool, error)
	TestBucketAccess(ctx context.Context, bucketName string) OCITestResult
}

// ObjectHolder wraps ObjectBackend for lock-free atomic swaps on Setup Wizard / settings changes.
type ObjectHolder struct {
	Backend ObjectBackend
}

type DetectedFormat struct {
	MIME     string
	Ext      string
	Kind     string // image, video, audio, pdf, archive, code, text, file
	Bucket   string // screenshots, videos, files
	IsImage  bool
	IsVideo  bool
	Language string
}

var codeExtensions = map[string]string{
	"go": "go", "ts": "typescript", "tsx": "tsx", "js": "javascript", "jsx": "jsx",
	"py": "python", "rs": "rust", "c": "c", "h": "c", "cpp": "cpp", "cc": "cpp", "hpp": "cpp",
	"java": "java", "kt": "kotlin", "swift": "swift", "rb": "ruby", "php": "php",
	"sh": "bash", "bash": "bash", "zsh": "bash", "lua": "lua", "sql": "sql",
	"json": "json", "yaml": "yaml", "yml": "yaml", "toml": "toml", "xml": "xml",
	"html": "html", "htm": "html", "css": "css", "scss": "scss", "svelte": "svelte",
	"md": "markdown", "markdown": "markdown", "dockerfile": "dockerfile", "ini": "ini", "conf": "ini", "env": "bash",
}

var archiveExtensions = map[string]string{
	"zip": "application/zip",
	"tar": "application/x-tar",
	"gz":  "application/gzip",
	"tgz": "application/gzip",
	"bz2": "application/x-bzip2",
	"xz":  "application/x-xz",
	"7z":  "application/x-7z-compressed",
	"rar": "application/vnd.rar",
	"zst": "application/zstd",
}

var audioExtensions = map[string]string{
	"mp3":  "audio/mpeg",
	"wav":  "audio/wav",
	"ogg":  "audio/ogg",
	"opus": "audio/opus",
	"flac": "audio/flac",
	"m4a":  "audio/mp4",
	"aac":  "audio/aac",
	"weba": "audio/webm",
}

// DangerousInlineExtensions must ALWAYS be served with Content-Disposition: attachment
// so they never execute active scripts on the admin/app origin.
var DangerousInlineExtensions = map[string]bool{
	"html": true, "htm": true, "xhtml": true, "svg": true, "svgz": true,
	"js": true, "mjs": true, "cjs": true, "xml": true, "xsl": true,
	"swf": true, "jar": true, "exe": true, "dmg": true, "app": true,
}

// AlreadyCompressedExtensions use ZIP Store (no re-compression) during bulk ZIP download.
var AlreadyCompressedExtensions = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "webp": true, "gif": true, "avif": true, "heic": true,
	"mp4": true, "mov": true, "webm": true, "mkv": true, "avi": true,
	"mp3": true, "aac": true, "ogg": true, "opus": true, "flac": true, "m4a": true,
	"zip": true, "gz": true, "tgz": true, "bz2": true, "xz": true, "7z": true, "rar": true, "zst": true,
	"pdf": true, "woff2": true,
}

func IsDangerousInline(mimeType, ext string) bool {
	if DangerousInlineExtensions[strings.ToLower(ext)] {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return m == "text/html" || m == "image/svg+xml" || m == "application/xhtml+xml" ||
		m == "text/javascript" || m == "application/javascript" || m == "application/xml" || m == "text/xml"
}

func SanitizeExt(filename string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(filename)), "."))
	if ext == "jpeg" {
		ext = "jpg"
	}
	if IsValidSafeExt(ext) {
		return ext
	}
	return "bin"
}

// DetectAnyFormat inspects magic bytes for known media/archive/PDF formats and safely classifies arbitrary files.
// It never trusts client-supplied MIME types for active or media types.
func DetectAnyFormat(header []byte, filename string) DetectedFormat {
	extHint := SanitizeExt(filename)

	// 1. Known images by magic bytes
	switch {
	case len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}):
		return DetectedFormat{MIME: "image/png", Ext: "png", Kind: "image", Bucket: "screenshots", IsImage: true}
	case len(header) >= 3 && header[0] == 0xFF && header[1] == 0xD8 && header[2] == 0xFF:
		return DetectedFormat{MIME: "image/jpeg", Ext: "jpg", Kind: "image", Bucket: "screenshots", IsImage: true}
	case len(header) >= 6 && (bytes.Equal(header[:6], []byte("GIF87a")) || bytes.Equal(header[:6], []byte("GIF89a"))):
		return DetectedFormat{MIME: "image/gif", Ext: "gif", Kind: "image", Bucket: "screenshots", IsImage: true}
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WEBP")):
		return DetectedFormat{MIME: "image/webp", Ext: "webp", Kind: "image", Bucket: "screenshots", IsImage: true}
	}

	// 2. Known videos by magic bytes
	switch {
	case len(header) >= 12 && bytes.Equal(header[4:8], []byte("ftyp")):
		brand := string(header[8:12])
		if brand == "M4A " || extHint == "m4a" {
			return DetectedFormat{MIME: "audio/mp4", Ext: "m4a", Kind: "audio", Bucket: "files"}
		}
		if brand == "qt  " || extHint == "mov" {
			return DetectedFormat{MIME: "video/quicktime", Ext: "mov", Kind: "video", Bucket: "videos", IsVideo: true}
		}
		return DetectedFormat{MIME: "video/mp4", Ext: "mp4", Kind: "video", Bucket: "videos", IsVideo: true}
	case len(header) >= 8 && (bytes.Equal(header[4:8], []byte("moov")) || bytes.Equal(header[4:8], []byte("wide")) || bytes.Equal(header[4:8], []byte("mdat"))):
		if extHint == "mov" {
			return DetectedFormat{MIME: "video/quicktime", Ext: "mov", Kind: "video", Bucket: "videos", IsVideo: true}
		}
		if extHint == "mp4" {
			return DetectedFormat{MIME: "video/mp4", Ext: "mp4", Kind: "video", Bucket: "videos", IsVideo: true}
		}
	case len(header) >= 4 && bytes.Equal(header[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}):
		if bytes.Contains(header, []byte("webm")) || extHint == "webm" {
			return DetectedFormat{MIME: "video/webm", Ext: "webm", Kind: "video", Bucket: "videos", IsVideo: true}
		}
		if extHint == "mkv" {
			return DetectedFormat{MIME: "video/x-matroska", Ext: "mkv", Kind: "video", Bucket: "videos", IsVideo: true}
		}
	}

	// 3. Known audio by magic bytes
	switch {
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("fLaC")):
		return DetectedFormat{MIME: "audio/flac", Ext: "flac", Kind: "audio", Bucket: "files"}
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("OggS")):
		ext := "ogg"
		if extHint == "opus" {
			ext = "opus"
		}
		return DetectedFormat{MIME: "audio/ogg", Ext: ext, Kind: "audio", Bucket: "files"}
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")):
		return DetectedFormat{MIME: "audio/wav", Ext: "wav", Kind: "audio", Bucket: "files"}
	case len(header) >= 3 && (bytes.Equal(header[:3], []byte("ID3")) || (header[0] == 0xFF && (header[1]&0xE0) == 0xE0)):
		if extHint == "mp3" || bytes.Equal(header[:3], []byte("ID3")) {
			return DetectedFormat{MIME: "audio/mpeg", Ext: "mp3", Kind: "audio", Bucket: "files"}
		}
	}

	// 4. PDF
	if len(header) >= 5 && bytes.Equal(header[:5], []byte("%PDF-")) {
		return DetectedFormat{MIME: "application/pdf", Ext: "pdf", Kind: "pdf", Bucket: "files"}
	}

	// 5. Archives
	switch {
	case len(header) >= 4 && bytes.Equal(header[:4], []byte{0x50, 0x4B, 0x03, 0x04}):
		ext := "zip"
		if extHint != "" && extHint != "bin" {
			ext = extHint
		}
		return DetectedFormat{MIME: "application/zip", Ext: ext, Kind: "archive", Bucket: "files"}
	case len(header) >= 2 && header[0] == 0x1F && header[1] == 0x8B:
		ext := "gz"
		if extHint == "tgz" {
			ext = "tgz"
		}
		return DetectedFormat{MIME: "application/gzip", Ext: ext, Kind: "archive", Bucket: "files"}
	case len(header) >= 6 && bytes.Equal(header[:6], []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}):
		return DetectedFormat{MIME: "application/x-7z-compressed", Ext: "7z", Kind: "archive", Bucket: "files"}
	case len(header) >= 6 && bytes.Equal(header[:6], []byte{0xFD, 0x37, 0x7A, 0x58, 0x5A, 0x00}):
		return DetectedFormat{MIME: "application/x-xz", Ext: "xz", Kind: "archive", Bucket: "files"}
	}
	if mime, ok := archiveExtensions[extHint]; ok {
		return DetectedFormat{MIME: mime, Ext: extHint, Kind: "archive", Bucket: "files"}
	}
	if mime, ok := audioExtensions[extHint]; ok {
		return DetectedFormat{MIME: mime, Ext: extHint, Kind: "audio", Bucket: "files"}
	}

	// 6. Code / Text (verify UTF-8 and no NUL bytes)
	isText := len(header) > 0 && !bytes.ContainsRune(header, 0) && utf8.Valid(header)
	if isText {
		if lang, ok := codeExtensions[extHint]; ok {
			mime := "text/plain; charset=utf-8"
			if extHint == "html" || extHint == "htm" {
				mime = "text/html; charset=utf-8"
			} else if extHint == "svg" {
				mime = "image/svg+xml"
			}
			return DetectedFormat{MIME: mime, Ext: extHint, Kind: "code", Bucket: "files", Language: lang}
		}
		if extHint == "svg" {
			return DetectedFormat{MIME: "image/svg+xml", Ext: "svg", Kind: "code", Bucket: "files", Language: "xml"}
		}
		if extHint == "txt" || extHint == "log" || extHint == "csv" || extHint == "tsv" {
			return DetectedFormat{MIME: "text/plain; charset=utf-8", Ext: extHint, Kind: "text", Bucket: "files", Language: "plaintext"}
		}
		sniffed := http.DetectContentType(header)
		if strings.HasPrefix(sniffed, "text/plain") {
			ext := extHint
			if ext == "bin" {
				ext = "txt"
			}
			return DetectedFormat{MIME: "text/plain; charset=utf-8", Ext: ext, Kind: "text", Bucket: "files", Language: "plaintext"}
		}
	}

	// 7. Arbitrary binary fallback -> application/octet-stream
	return DetectedFormat{
		MIME:   "application/octet-stream",
		Ext:    extHint,
		Kind:   "file",
		Bucket: "files",
	}
}

// FormatFromHint maps legacy filename/MIME when backfilling metadata.
func FormatFromHint(declaredMIME, filename string) (DetectedFormat, bool) {
	ext := SanitizeExt(filename)
	switch ext {
	case "png":
		return DetectedFormat{MIME: "image/png", Ext: "png", Kind: "image", Bucket: "screenshots", IsImage: true}, true
	case "jpg", "jpeg":
		return DetectedFormat{MIME: "image/jpeg", Ext: "jpg", Kind: "image", Bucket: "screenshots", IsImage: true}, true
	case "webp":
		return DetectedFormat{MIME: "image/webp", Ext: "webp", Kind: "image", Bucket: "screenshots", IsImage: true}, true
	case "gif":
		return DetectedFormat{MIME: "image/gif", Ext: "gif", Kind: "image", Bucket: "screenshots", IsImage: true}, true
	case "mp4":
		return DetectedFormat{MIME: "video/mp4", Ext: "mp4", Kind: "video", Bucket: "videos", IsVideo: true}, true
	case "mov":
		return DetectedFormat{MIME: "video/quicktime", Ext: "mov", Kind: "video", Bucket: "videos", IsVideo: true}, true
	case "mkv":
		return DetectedFormat{MIME: "video/x-matroska", Ext: "mkv", Kind: "video", Bucket: "videos", IsVideo: true}, true
	case "webm":
		return DetectedFormat{MIME: "video/webm", Ext: "webm", Kind: "video", Bucket: "videos", IsVideo: true}, true
	default:
		return DetectedFormat{MIME: "application/octet-stream", Ext: ext, Kind: "file", Bucket: "files"}, ext != ""
	}
}

func IsValidBucket(bucket string) bool {
	return bucket == "screenshots" || bucket == "videos" || bucket == "files"
}
