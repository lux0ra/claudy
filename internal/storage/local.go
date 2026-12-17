package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type LocalStorage struct {
	baseDir       string
	baseDirPrefix string
	tmpDir        string
	thumbDir      string
	limitBytes    int64
	minFreeBytes  int64
}

func NewLocalStorage(baseDir string, limitBytes, minFreeBytes int64) (*LocalStorage, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, err
	}
	tmpDir := filepath.Join(absBase, ".tmp")
	thumbDir := filepath.Join(absBase, ".thumbs")
	for _, dir := range []string{
		absBase,
		tmpDir,
		thumbDir,
		filepath.Join(absBase, "screenshots"),
		filepath.Join(absBase, "videos"),
		filepath.Join(absBase, "files"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create storage dir %s: %w", dir, err)
		}
	}
	return &LocalStorage{
		baseDir:       absBase,
		baseDirPrefix: absBase + string(filepath.Separator),
		tmpDir:        tmpDir,
		thumbDir:      thumbDir,
		limitBytes:    limitBytes,
		minFreeBytes:  minFreeBytes,
	}, nil
}

func (l *LocalStorage) Type() string     { return TypeLocal }
func (l *LocalStorage) BaseDir() string  { return l.baseDir }
func (l *LocalStorage) TempDir() string  { return l.tmpDir }
func (l *LocalStorage) ThumbDir() string { return l.thumbDir }

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// SafePath resolves bucket/name and guarantees it stays strictly inside baseDir without symlinks.
func (l *LocalStorage) SafePath(bucket, name string) (string, error) {
	if !IsValidBucket(bucket) || !IsValidStorageName(name) {
		return "", ErrInvalidPath
	}
	joined := filepath.Join(l.baseDir, bucket, name)
	if !strings.HasPrefix(joined, l.baseDirPrefix) || isSymlink(joined) {
		return "", ErrInvalidPath
	}
	return joined, nil
}

// SafeThumbPath resolves a thumbnail file strictly inside thumbDir without symlinks.
func (l *LocalStorage) SafeThumbPath(name string) (string, error) {
	clean := filepath.Base(name)
	if clean == "." || clean == ".." || strings.ContainsAny(clean, `/\`) {
		return "", ErrInvalidPath
	}
	joined := filepath.Clean(filepath.Join(l.thumbDir, clean))
	if !strings.HasPrefix(joined, l.thumbDir+string(filepath.Separator)) || isSymlink(joined) {
		return "", ErrInvalidPath
	}
	return joined, nil
}

// CheckSpace verifies both OS free-space reserve and configured local storage limit.
func (l *LocalStorage) CheckSpace(incomingBytes int64, currentLocalUsed int64) error {
	if l.limitBytes > 0 && currentLocalUsed+incomingBytes > l.limitBytes {
		return fmt.Errorf("%w: local storage limit (%d bytes) would be exceeded", ErrInsufficientSpace, l.limitBytes)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(l.baseDir, &st); err != nil {
		return fmt.Errorf("statfs: %w", err)
	}
	avail := int64(st.Bavail) * int64(st.Bsize)
	if avail-incomingBytes < l.minFreeBytes {
		return fmt.Errorf("%w: disk free space reserve would be violated", ErrInsufficientSpace)
	}
	return nil
}

func (l *LocalStorage) CreateTempFile() (*os.File, error) {
	return os.CreateTemp(l.tmpDir, "upload-*.tmp")
}

func (l *LocalStorage) CreateNamedTempFile(prefix string) (*os.File, error) {
	return os.CreateTemp(l.tmpDir, prefix+"-*.tmp")
}

func (l *LocalStorage) IsConfinedTempPath(tmpPath string) bool {
	cleanTmp := filepath.Clean(tmpPath)
	relTmp, err := filepath.Rel(l.tmpDir, cleanTmp)
	if err != nil || relTmp == "." || strings.HasPrefix(relTmp, "..") || filepath.IsAbs(relTmp) {
		return false
	}
	return !isSymlink(cleanTmp)
}

func (l *LocalStorage) RemoveTempFile(tmpPath string) {
	if l.IsConfinedTempPath(tmpPath) {
		_ = os.Remove(filepath.Clean(tmpPath))
	}
}

func (l *LocalStorage) CommitTempFile(tmpPath, bucket, name string) (string, ObjectMeta, error) {
	dst, err := l.SafePath(bucket, name)
	if err != nil {
		return "", ObjectMeta{}, err
	}
	cleanTmp := filepath.Clean(tmpPath)
	if !l.IsConfinedTempPath(cleanTmp) {
		return "", ObjectMeta{}, ErrInvalidPath
	}
	if err := os.Chmod(cleanTmp, 0o600); err != nil {
		return "", ObjectMeta{}, err
	}
	if err := os.Rename(cleanTmp, dst); err != nil {
		return "", ObjectMeta{}, err
	}
	info, err := os.Lstat(dst)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", ObjectMeta{}, ErrInvalidPath
	}
	relDst, _ := filepath.Rel(l.baseDir, dst)
	meta := ObjectMeta{
		Size:         info.Size(),
		ETag:         localETag(name, info.Size(), info.ModTime()),
		LastModified: info.ModTime().UTC(),
	}
	return relDst, meta, nil
}

func (l *LocalStorage) Put(ctx context.Context, bucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error) {
	dst, err := l.SafePath(bucket, name)
	if err != nil {
		return ObjectMeta{}, err
	}
	if err := l.CheckSpace(size, 0); err != nil {
		return ObjectMeta{}, err
	}
	tmp, err := l.CreateTempFile()
	if err != nil {
		return ObjectMeta{}, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	bufPtr := BufferPool.Get().(*[]byte)
	defer BufferPool.Put(bufPtr)
	if _, err := io.CopyBuffer(tmp, r, *bufPtr); err != nil {
		return ObjectMeta{}, err
	}
	if err := tmp.Sync(); err != nil {
		return ObjectMeta{}, err
	}
	if err := tmp.Close(); err != nil {
		return ObjectMeta{}, err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return ObjectMeta{}, err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return ObjectMeta{}, err
	}
	cleanup = false

	info, err := os.Stat(dst)
	if err != nil {
		return ObjectMeta{}, err
	}
	return ObjectMeta{
		Size:         info.Size(),
		ContentType:  contentType,
		ETag:         localETag(name, info.Size(), info.ModTime()),
		LastModified: info.ModTime().UTC(),
	}, nil
}

func (l *LocalStorage) Head(_ context.Context, bucket, name string) (ObjectMeta, error) {
	p, err := l.SafePath(bucket, name)
	if err != nil {
		return ObjectMeta{}, ErrNotFound
	}
	info, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return ObjectMeta{}, ErrNotFound
		}
		return ObjectMeta{}, err
	}
	return ObjectMeta{
		Size:         info.Size(),
		ETag:         localETag(name, info.Size(), info.ModTime()),
		LastModified: info.ModTime().UTC(),
	}, nil
}

func (l *LocalStorage) Get(_ context.Context, bucket, name string, opts GetOptions) (*ObjectResult, error) {
	p, err := l.SafePath(bucket, name)
	if err != nil {
		return nil, ErrNotFound
	}
	f, err := os.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	etag := localETag(name, info.Size(), info.ModTime())
	if opts.IfNoneMatch != "" && etagMatches(opts.IfNoneMatch, etag) {
		_ = f.Close()
		return nil, ErrNotModified
	}
	return &ObjectResult{
		Meta: ObjectMeta{
			Size:         info.Size(),
			ETag:         etag,
			LastModified: info.ModTime().UTC(),
		},
		Body:       f,
		ReadSeeker: f,
		StatusCode: 200,
	}, nil
}

func (l *LocalStorage) Delete(_ context.Context, bucket, name string) error {
	p, err := l.SafePath(bucket, name)
	if err != nil {
		return ErrInvalidPath
	}
	absTarget, err := filepath.Abs(p)
	if err != nil {
		return ErrInvalidPath
	}
	if !strings.HasPrefix(absTarget, l.baseDir+string(filepath.Separator)) {
		return ErrInvalidPath
	}
	err = os.Remove(absTarget)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *LocalStorage) DeleteThumb(thumbPath string) {
	if thumbPath == "" {
		return
	}
	p, err := l.SafeThumbPath(filepath.Base(thumbPath))
	if err == nil {
		_ = os.Remove(p)
	}
}

func (l *LocalStorage) CleanupOrphanedTemp(maxAge time.Duration) (int, error) {
	entries, err := os.ReadDir(l.tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), "resumable-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			p := filepath.Join(l.tmpDir, entry.Name())
			if strings.HasPrefix(p, l.tmpDir+string(filepath.Separator)) {
				if os.Remove(p) == nil {
					removed++
				}
			}
		}
	}
	return removed, nil
}

func localETag(name string, size int64, modTime time.Time) string {
	var stackBuf [128]byte
	b := append(stackBuf[:0], name...)
	b = append(b, ':')
	b = strconv.AppendInt(b, size, 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, modTime.UnixNano(), 10)
	h := sha256.Sum256(b)
	var out [26]byte
	out[0] = '"'
	hex.Encode(out[1:25], h[:12])
	out[25] = '"'
	return string(out[:])
}

func etagMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	cleanTarget := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if p == cleanTarget {
			return true
		}
	}
	return false
}
