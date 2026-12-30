package server

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

const (
	zipMaxFiles      = 500
	zipMaxTotalBytes = 2 << 30 // 2 GiB
	zipMaxDepth      = 16
)

type zipEntry struct {
	arcPath string
	rec     db.FileRecord
}

func sanitizeZipSegment(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}

func uniqueZipPath(used map[string]int, dir, origName string) string {
	base := sanitizeZipSegment(origName)
	full := base
	if dir != "" {
		full = dir + "/" + base
	}
	key := strings.ToLower(full)
	if _, exists := used[key]; !exists {
		used[key] = 1
		return full
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := used[key]; ; n++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, n, ext)
		if dir != "" {
			cand = dir + "/" + cand
		}
		ck := strings.ToLower(cand)
		if _, exists := used[ck]; !exists {
			used[key] = n + 1
			used[ck] = 1
			return cand
		}
	}
}

func (s *Server) collectFolderZipEntries(
	ctx context.Context,
	ownerID, folderID, prefix string,
	depth int,
	publicOnly bool,
	used map[string]int,
	out *[]zipEntry,
	totalBytes *int64,
) error {
	if depth > zipMaxDepth {
		return nil
	}
	files, err := s.db.ListFolderFilesAll(ctx, ownerID, folderID, zipMaxFiles+1)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.DeletedAt != nil {
			continue
		}
		if publicOnly && db.NormalizeVisibility(f.Visibility) == db.VisibilityPrivate {
			continue
		}
		if len(*out) >= zipMaxFiles {
			return fmt.Errorf("too many files (limit %d)", zipMaxFiles)
		}
		if *totalBytes+f.Size > zipMaxTotalBytes {
			return fmt.Errorf("archive exceeds size limit (%s)", formatBytes(zipMaxTotalBytes))
		}
		*totalBytes += f.Size
		*out = append(*out, zipEntry{
			arcPath: uniqueZipPath(used, prefix, f.OriginalName),
			rec:     f,
		})
	}

	children, err := s.db.ListChildFoldersLite(ctx, ownerID, folderID)
	if err != nil {
		return err
	}
	for _, sub := range children {
		if publicOnly && db.NormalizeVisibility(sub.Visibility) == db.VisibilityPrivate {
			continue
		}
		seg := sanitizeZipSegment(sub.Name)
		subPrefix := seg
		if prefix != "" {
			subPrefix = prefix + "/" + seg
		}
		if err := s.collectFolderZipEntries(ctx, ownerID, sub.ID, subPrefix, depth+1, publicOnly, used, out, totalBytes); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) openFileForZip(ctx context.Context, rec db.FileRecord) (io.ReadCloser, error) {
	if rec.StorageType == storage.TypeLocal {
		res, err := s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return nil, err
		}
		return res.Body, nil
	}
	if obj := s.getObject(); obj != nil && rec.StorageType == storage.TypeOCI {
		res, err := obj.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return nil, err
		}
		return res.Body, nil
	}
	return nil, storage.ErrNotFound
}

func (s *Server) streamZipArchive(w http.ResponseWriter, r *http.Request, archiveName string, entries []zipEntry) {
	safeName := sanitizeFilename(archiveName)
	if safeName == "" {
		safeName = "claudy-files"
	}
	if !strings.HasSuffix(strings.ToLower(safeName), ".zip") {
		safeName += ".zip"
	}

	// Disable write deadline for large streaming archives.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	cw := &countingWriter{ResponseWriter: w}
	zw := zip.NewWriter(cw)
	bufPtr := storage.BufferPool.Get().(*[]byte)
	defer storage.BufferPool.Put(bufPtr)

	for _, ent := range entries {
		if r.Context().Err() != nil {
			break
		}
		rc, err := s.openFileForZip(r.Context(), ent.rec)
		if err != nil {
			continue
		}
		hdr := &zip.FileHeader{
			Name:     ent.arcPath,
			Method:   zip.Store, // Zero-CPU streaming; media/archives are already compressed.
			Modified: ent.rec.UploadedAt,
		}
		if hdr.Modified.IsZero() {
			hdr.Modified = time.Now().UTC()
		}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = rc.Close()
			break
		}
		_, copyErr := io.CopyBuffer(fw, rc, *bufPtr)
		_ = rc.Close()
		if copyErr != nil {
			break
		}
	}
	_ = zw.Close()

	if s.analytics != nil && cw.bytes > 0 {
		s.analytics.AddBytesOut(cw.bytes)
	}
}

// handleAdminFolderZIP streams a folder subtree as a ZIP archive for an authenticated user.
func (s *Server) handleAdminFolderZIP(w http.ResponseWriter, r *http.Request, u db.UserRecord, folderID string) {
	defer s.db.BeginObject()()
	fl, _, allowed := s.canAccessFolder(r.Context(), u.ID, folderID, false)
	if !allowed {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	var entries []zipEntry
	var totalBytes int64
	used := make(map[string]int)
	if err := s.collectFolderZipEntries(r.Context(), normalizeOwnerID(fl.OwnerID), fl.ID, "", 0, false, used, &entries, &totalBytes); err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if len(entries) == 0 {
		jsonError(w, http.StatusNotFound, "No downloadable files found")
		return
	}
	s.streamZipArchive(w, r, fl.Name+".zip", entries)
}

// GET /api/shares/{key}/zip — stream a public/unlocked shared folder as a ZIP archive.
func (s *Server) handlePublicShareZIP(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	key := r.PathValue("key")
	link, status, msg := s.resolveActiveShare(r.Context(), key)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}
	if !s.isShareUnlocked(r, link) {
		jsonError(w, http.StatusForbidden, "Password required")
		return
	}
	if link.TargetType != db.ShareTargetFolder {
		jsonError(w, http.StatusBadRequest, "ZIP download is only available for shared folders")
		return
	}
	rootFolder, err := s.db.GetActiveFolder(r.Context(), link.TargetID)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}

	var entries []zipEntry
	var totalBytes int64
	used := make(map[string]int)
	if err := s.collectFolderZipEntries(r.Context(), normalizeOwnerID(rootFolder.OwnerID), rootFolder.ID, "", 0, true, used, &entries, &totalBytes); err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if len(entries) == 0 {
		jsonError(w, http.StatusNotFound, "Folder has no downloadable files")
		return
	}

	if link.MaxDownloads > 0 {
		ok, err := s.db.ConsumeShareDownload(r.Context(), link.ID)
		if err != nil || !ok {
			jsonError(w, http.StatusGone, "Download limit reached")
			return
		}
	} else {
		_, _ = s.db.ConsumeShareDownload(r.Context(), link.ID)
	}

	s.streamZipArchive(w, r, rootFolder.Name+".zip", entries)
}
