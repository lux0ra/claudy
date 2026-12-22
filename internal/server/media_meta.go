package server

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/storage"
)

const (
	maxZipEntries    = 500
	maxZipCDEntries  = 5000     // hard cap checked in EOCD before zip.NewReader allocates []*zip.File
	maxZipCDBytes    = 2 << 20  // 2 MiB max central directory size before zip.NewReader
	maxZipMetaBytes  = 128 << 10 // 128 KiB JSON budget for entry names
	maxCloudZipBytes = 64 << 20  // 64 MiB cap when inspecting cloud ZIP central directory
)

type zipEntryInfo struct {
	Name           string `json:"name"`
	Size           int64  `json:"size"`
	CompressedSize int64  `json:"compressed_size"`
	IsDir          bool   `json:"is_dir"`
	Encrypted      bool   `json:"encrypted,omitempty"`
}

type archiveListResponse struct {
	Format                 string         `json:"format"`
	EntryCount             int            `json:"entry_count"`
	TotalUncompressedBytes int64          `json:"total_uncompressed_bytes"`
	TotalCompressedBytes   int64          `json:"total_compressed_bytes"`
	Truncated              bool           `json:"truncated"`
	Encrypted              bool           `json:"encrypted"`
	Entries                []zipEntryInfo `json:"entries"`
}

func isZipFile(rec db.FileRecord) bool {
	ext := strings.ToLower(strings.TrimPrefix(rec.Ext, "."))
	if ext == "zip" {
		return true
	}
	return strings.EqualFold(rec.MIMEType, "application/zip") || strings.EqualFold(rec.MIMEType, "application/x-zip-compressed")
}

// checkZipCentralDirLimits inspects the EOCD record before zip.NewReader allocates []*zip.File.
func checkZipCentralDirLimits(f *os.File, size int64) error {
	const (
		eocdMinLen = 22
		eocdMaxLen = 22 + 65535
	)
	if size < eocdMinLen {
		return zip.ErrFormat
	}
	readLen := min(size, eocdMaxLen)
	tail := make([]byte, readLen)
	if _, err := f.ReadAt(tail, size-readLen); err != nil {
		return err
	}
	for i := len(tail) - eocdMinLen; i >= 0; i-- {
		if tail[i] == 0x50 && tail[i+1] == 0x4b && tail[i+2] == 0x05 && tail[i+3] == 0x06 {
			totalEntries := binary.LittleEndian.Uint16(tail[i+10 : i+12])
			cdSize := binary.LittleEndian.Uint32(tail[i+12 : i+16])
			// 0xFFFF / 0xFFFFFFFF indicates ZIP64 — reject huge central dirs conservatively.
			if totalEntries != 0xFFFF && int(totalEntries) > maxZipCDEntries {
				return errors.New("zip archive has too many entries for preview")
			}
			if cdSize != 0xFFFFFFFF && int64(cdSize) > maxZipCDBytes {
				return errors.New("zip central directory too large for preview")
			}
			if totalEntries == 0xFFFF || cdSize == 0xFFFFFFFF {
				return errors.New("zip64 archive preview is not supported")
			}
			return nil
		}
	}
	return zip.ErrFormat
}

// inspectZipFile reads only the central directory via stdlib archive/zip (zero extraction).
func inspectZipFile(f *os.File, size int64) (archiveListResponse, error) {
	if err := checkZipCentralDirLimits(f, size); err != nil {
		return archiveListResponse{}, err
	}
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return archiveListResponse{}, err
	}
	resp := archiveListResponse{
		Format:  "zip",
		Entries: make([]zipEntryInfo, 0, min(len(zr.File), maxZipEntries)),
	}
	metaBytes := 0
	for _, zf := range zr.File {
		isDir := zf.FileInfo().IsDir()
		enc := zf.Flags&0x1 != 0
		if enc {
			resp.Encrypted = true
		}
		if !isDir {
			resp.EntryCount++
			resp.TotalUncompressedBytes += int64(zf.UncompressedSize64)
			resp.TotalCompressedBytes += int64(zf.CompressedSize64)
		}
		if len(resp.Entries) < maxZipEntries && metaBytes < maxZipMetaBytes {
			name := zf.Name
			if len(name) > 512 {
				name = name[:512]
			}
			metaBytes += len(name) + 32
			resp.Entries = append(resp.Entries, zipEntryInfo{
				Name:           name,
				Size:           int64(zf.UncompressedSize64),
				CompressedSize: int64(zf.CompressedSize64),
				IsDir:          isDir,
				Encrypted:      enc,
			})
		} else {
			resp.Truncated = true
		}
	}
	return resp, nil
}

func (s *Server) openSeekableForInspect(ctx context.Context, rec db.FileRecord, maxCloud int64) (*os.File, int64, func(), error) {
	if rec.StorageType == storage.TypeLocal {
		res, err := s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return nil, 0, nil, err
		}
		f, ok := res.Body.(*os.File)
		if !ok || f == nil {
			_ = res.Body.Close()
			return nil, 0, nil, errors.New("non-seekable local handle")
		}
		return f, res.Meta.Size, func() { _ = f.Close() }, nil
	}
	obj := s.getObject()
	if obj == nil {
		return nil, 0, nil, errors.New("object storage unavailable")
	}
	if rec.Size > maxCloud {
		return nil, 0, nil, errors.New("archive too large for cloud preview")
	}
	res, err := obj.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
	if err != nil {
		return nil, 0, nil, err
	}
	defer res.Body.Close()
	tmp, err := s.local.CreateNamedTempFile("inspect")
	if err != nil {
		return nil, 0, nil, err
	}
	tmpPath := tmp.Name()
	bufPtr := storage.BufferPool.Get().(*[]byte)
	n, copyErr := io.CopyBuffer(tmp, io.LimitReader(res.Body, maxCloud+1), *bufPtr)
	storage.BufferPool.Put(bufPtr)
	if copyErr != nil || n > maxCloud {
		_ = tmp.Close()
		s.local.RemoveTempFile(tmpPath)
		return nil, 0, nil, errors.New("failed staging archive preview")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		s.local.RemoveTempFile(tmpPath)
		return nil, 0, nil, err
	}
	return tmp, n, func() {
		_ = tmp.Close()
		s.local.RemoveTempFile(tmpPath)
	}, nil
}

func (s *Server) serveArchiveListing(w http.ResponseWriter, r *http.Request, rec db.FileRecord, isPrivate bool) {
	if !isZipFile(rec) {
		jsonErrorCode(w, http.StatusUnsupportedMediaType, "archive.unsupported_format", "Only ZIP archive listing is supported")
		return
	}
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	f, size, cleanup, err := s.openSeekableForInspect(ctx, rec, maxCloudZipBytes)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
			return
		}
		jsonErrorCode(w, http.StatusUnprocessableEntity, "archive.preview_unavailable", "Archive preview is unavailable for this file")
		return
	}
	defer cleanup()

	info, err := inspectZipFile(f, size)
	if err != nil {
		jsonErrorCode(w, http.StatusUnprocessableEntity, "archive.corrupt", "Invalid or corrupt ZIP archive")
		return
	}
	if rec.ArchiveEntries == 0 && info.EntryCount > 0 {
		_ = s.db.UpdateFileRichMeta(ctx, rec.ID, db.FileRichMeta{
			ArchiveEntries:           info.EntryCount,
			ArchiveUncompressedBytes: info.TotalUncompressedBytes,
		})
		s.metaCache.Invalidate(rec.ID)
	}
	jsonReply(w, http.StatusOK, info)
}

// GET /api/files/{id}/archive
func (s *Server) handleFileArchive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
			return
		}
		jsonErrorCode(w, http.StatusInternalServerError, "common.db_error", "Database error")
		return
	}
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil {
		jsonErrorCode(w, http.StatusInternalServerError, "common.db_error", "Database error")
		return
	}
	if !allowed {
		jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
		return
	}
	s.serveArchiveListing(w, r, rec, isPrivate)
}

// GET /api/shares/{key}/archive and /api/shares/{key}/archive/{fileID}
func (s *Server) handlePublicShareArchive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	key := r.PathValue("key")
	fileID := r.PathValue("fileID")
	link, rec, status, msg := s.resolveSharedFile(r, key, fileID)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}
	if link.MaxDownloads > 0 {
		jsonErrorCode(w, http.StatusForbidden, "share.preview_disabled", "Inline preview is disabled for download-limited links")
		return
	}
	s.serveArchiveListing(w, r, rec, true)
}

// lazyBackfillMeta extracts missing metadata once on first view without startup scans.
func (s *Server) lazyBackfillMeta(ctx context.Context, rec *db.FileRecord) {
	if rec == nil || rec.StorageType != storage.TypeLocal {
		return
	}
	switch rec.Kind {
	case "image":
		if rec.MediaFormat != "" && rec.Width > 0 && rec.Height > 0 {
			return
		}
		res, err := s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return
		}
		defer res.Body.Close()
		rs, ok := res.Body.(io.ReadSeeker)
		if !ok {
			return
		}
		m, err := media.ExtractImageMeta(rs)
		if err != nil || (m.Width == 0 && m.MediaFormat == "") {
			return
		}
		_ = s.db.UpdateFileRichMeta(ctx, rec.ID, m)
		if m.Width > 0 {
			rec.Width = m.Width
		}
		if m.Height > 0 {
			rec.Height = m.Height
		}
		if m.MediaFormat != "" {
			rec.MediaFormat = m.MediaFormat
		}
		s.metaCache.Invalidate(rec.ID)

	case "video", "audio":
		if (rec.MediaFormat != "" && rec.DurationMs > 0) || !s.media.HasFFprobe() {
			return
		}
		bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, err := s.local.Get(bctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return
		}
		defer res.Body.Close()
		f, ok := res.Body.(*os.File)
		if !ok {
			return
		}
		m := s.media.ExtractMediaMeta(bctx, f)
		if m.DurationMs == 0 && m.VideoCodec == "" && m.AudioCodec == "" && m.MediaFormat == "" {
			return
		}
		_ = s.db.UpdateFileRichMeta(bctx, rec.ID, m)
		if m.Width > 0 {
			rec.Width = m.Width
		}
		if m.Height > 0 {
			rec.Height = m.Height
		}
		if m.DurationMs > 0 {
			rec.DurationMs = m.DurationMs
		}
		if m.MediaFormat != "" {
			rec.MediaFormat = m.MediaFormat
		}
		if m.VideoCodec != "" {
			rec.VideoCodec = m.VideoCodec
		}
		if m.AudioCodec != "" {
			rec.AudioCodec = m.AudioCodec
		}
		if m.FPS > 0 {
			rec.FPS = m.FPS
		}
		if m.Bitrate > 0 {
			rec.Bitrate = m.Bitrate
		}
		if m.SampleRate > 0 {
			rec.SampleRate = m.SampleRate
		}
		s.metaCache.Invalidate(rec.ID)

	case "archive":
		if rec.ArchiveEntries > 0 || !isZipFile(*rec) {
			return
		}
		res, err := s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return
		}
		defer res.Body.Close()
		f, ok := res.Body.(*os.File)
		if !ok {
			return
		}
		info, err := inspectZipFile(f, res.Meta.Size)
		if err != nil || info.EntryCount == 0 {
			return
		}
		_ = s.db.UpdateFileRichMeta(ctx, rec.ID, db.FileRichMeta{
			ArchiveEntries:           info.EntryCount,
			ArchiveUncompressedBytes: info.TotalUncompressedBytes,
		})
		rec.ArchiveEntries = info.EntryCount
		rec.ArchiveUncompressedBytes = info.TotalUncompressedBytes
		s.metaCache.Invalidate(rec.ID)
	}
}

// GET /api/admin/files/{id}/neighbors — Authorized prev/next file navigation in same folder.
// Never exposed on public routes so private siblings are never leaked.
func (s *Server) handleAdminFileNeighbors(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	id := r.PathValue("id")
	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
		return
	}
	if normalizeOwnerID(rec.OwnerID) != u.ID {
		// Check shared folder view access
		if rec.FolderID == "" {
			jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
			return
		}
		if _, _, ok := s.canAccessFolder(r.Context(), u.ID, rec.FolderID, false); !ok {
			jsonErrorCode(w, http.StatusNotFound, "file.not_found", "File not found")
			return
		}
	}
	folderScope := rec.FolderID
	if folderScope == "" {
		folderScope = "root"
	}
	ownerScope := normalizeOwnerID(rec.OwnerID)
	items, _, err := s.db.ListFiles(r.Context(), db.ListFilter{
		OwnerID:  ownerScope,
		FolderID: folderScope,
		SortBy:   "date",
		SortDir:  "desc",
		Limit:    500,
		Offset:   0,
	})
	if err != nil {
		jsonErrorCode(w, http.StatusInternalServerError, "common.db_error", "Database error")
		return
	}
	idx := -1
	for i, it := range items {
		if it.ID == rec.ID {
			idx = i
			break
		}
	}
	var prevID, nextID string
	if idx > 0 {
		prevID = items[idx-1].ID
	}
	if idx >= 0 && idx+1 < len(items) {
		nextID = items[idx+1].ID
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"prev_id":   prevID,
		"next_id":   nextID,
		"index":     idx + 1,
		"total":     len(items),
		"folder_id": rec.FolderID,
	})
}
