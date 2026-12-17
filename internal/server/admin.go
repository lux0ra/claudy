package server

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

type fileDTO struct {
	db.FileRecord
	URL      string `json:"url"`
	RawURL   string `json:"raw_url"`
	ViewURL  string `json:"view_url"`
	ThumbURL string `json:"thumb_url,omitempty"`
}

func (s *Server) toDTO(rec db.FileRecord) fileDTO {
	direct := s.shortDirectURL(rec)
	dto := fileDTO{
		FileRecord: rec,
		URL:        direct,
		RawURL:     direct,
		ViewURL:    s.cfg.BaseURL + "/" + rec.ID,
	}
	if rec.ThumbPath != "" {
		dto.ThumbURL = "/api/files/" + rec.ID + "/thumb"
	}
	return dto
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	jsonError(w, http.StatusNotFound, "API endpoint not found")
}

func (s *Server) isSameOrigin(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	origURL, err := url.Parse(origin)
	if err != nil || origURL.Host == "" {
		return false
	}
	if baseURL, err := url.Parse(s.cfg.BaseURL); err == nil && strings.EqualFold(origURL.Host, baseURL.Host) {
		return true
	}
	if r.Host != "" && strings.EqualFold(origURL.Host, r.Host) {
		return true
	}
	return false
}

func (s *Server) requireSameOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.isSameOrigin(r) {
			jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.auth.IsAdminRequest(r) {
			jsonError(w, http.StatusUnauthorized, "Unauthorized")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdminCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.isSameOrigin(r) {
			jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
			return
		}
		if !s.auth.IsAdminRequest(r) {
			jsonError(w, http.StatusUnauthorized, "Unauthorized")
			return
		}
		if !s.auth.ValidateCSRF(r) {
			jsonError(w, http.StatusForbidden, "Invalid or missing CSRF token")
			return
		}
		next(w, r)
	}
}

func (s *Server) handlePublicFileMeta(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	jsonReply(w, http.StatusOK, s.toDTO(rec))
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.isSameOrigin(r) {
		jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ok, needsRehash, err := s.auth.CheckAdminPasswordContext(r.Context(), body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			w.Header().Set("Retry-After", "2")
			s.logger.Warn("admin login rejected: hashing concurrency limit reached", "ip", ip)
			jsonError(w, http.StatusTooManyRequests, "Authentication server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Authentication error")
		return
	}
	if !ok {
		s.logger.Warn("admin login failed", "ip", ip)
		jsonError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if needsRehash {
		if newHash, hashErr := s.auth.HashPassword(r.Context(), body.Password); hashErr == nil {
			if dbErr := s.db.SetSetting(r.Context(), "admin_password_hash", newHash); dbErr == nil {
				s.auth.UpdatePasswordHash(newHash)
				s.logger.Info("admin password hash migrated to argon2id")
			} else {
				s.logger.Warn("failed persisting migrated argon2id hash", "error", dbErr)
			}
		} else {
			s.logger.Warn("failed computing migrated argon2id hash", "error", hashErr)
		}
	}
	csrfToken, err := s.auth.IssueSession(w)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Could not issue session")
		return
	}
	s.logger.Info("admin login succeeded", "ip", ip)
	jsonReply(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    csrfToken,
	})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth.IsAdminRequest(r) && !s.auth.ValidateCSRF(r) {
		jsonError(w, http.StatusForbidden, "Invalid or missing CSRF token")
		return
	}
	s.auth.ClearSession(w)
	jsonReply(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleAdminMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	csrfToken, ok := s.auth.ValidateSession(r)
	if !ok {
		jsonReply(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    csrfToken,
	})
}

// POST /api/admin/auth/rehash explicitly re-hashes the admin's current password with the active
// Argon2id defaults (32 MiB, t=3, p=1) after re-verifying the current password, without changing it.
func (s *Server) handleAdminRehashPassword(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many authentication attempts")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Password == "" {
		jsonError(w, http.StatusBadRequest, "Current password is required")
		return
	}

	ok, _, err := s.auth.CheckAdminPasswordContext(r.Context(), body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			w.Header().Set("Retry-After", "2")
			jsonError(w, http.StatusTooManyRequests, "Authentication server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Authentication error")
		return
	}
	if !ok {
		s.logger.Warn("admin rehash rejected: invalid current password", "ip", ip)
		jsonError(w, http.StatusUnauthorized, "Invalid current password")
		return
	}

	newHash, err := s.auth.HashPassword(r.Context(), body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			w.Header().Set("Retry-After", "2")
			jsonError(w, http.StatusTooManyRequests, "Authentication server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed hashing password")
		return
	}

	if err := s.db.SetSetting(r.Context(), "admin_password_hash", newHash); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed saving password hash")
		return
	}
	s.auth.UpdatePasswordHash(newHash)
	s.logger.Info("admin password hash explicitly rehashed to current argon2id parameters", "ip", ip)
	jsonReply(w, http.StatusOK, map[string]any{
		"rehashed":   true,
		"algorithm":  "argon2id",
		"memory_kib": auth.Argon2Memory,
		"time":       auth.Argon2Time,
		"threads":    auth.Argon2Threads,
	})
}

func (s *Server) handleAdminListFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	files, total, err := s.db.ListFiles(r.Context(), db.ListFilter{
		Query:       q.Get("q"),
		Kind:        q.Get("kind"),
		StorageType: q.Get("storage"),
		PinnedOnly:  q.Get("pinned") == "1" || q.Get("pinned") == "true",
		SortBy:      q.Get("sort"),
		SortDir:     q.Get("dir"),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		s.logger.Error("list files failed", "error", err)
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}

	dtos := make([]fileDTO, 0, len(files))
	for _, f := range files {
		dtos = append(dtos, s.toDTO(f))
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"files": dtos,
		"total": total,
	})
}

func (s *Server) handleAdminUpload(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	s.processUpload(w, r)
}

func (s *Server) handleAdminUpdateFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var body struct {
		OriginalName  *string `json:"original_name"`
		Pinned        *bool   `json:"pinned"`
		RetentionDays *int    `json:"retention_days"` // 0 = never expire, >0 = days from now
		ExpiresAt     *string `json:"expires_at"`     // optional RFC3339 custom timestamp
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	var cleanName *string
	if body.OriginalName != nil {
		n := sanitizeFilename(*body.OriginalName)
		if n == "" {
			jsonError(w, http.StatusBadRequest, "Invalid filename")
			return
		}
		cleanName = &n
	}

	var exp *time.Time
	clearExp := false
	if body.RetentionDays != nil {
		if *body.RetentionDays <= 0 {
			clearExp = true
		} else {
			t := time.Now().UTC().Add(time.Duration(*body.RetentionDays) * 24 * time.Hour)
			exp = &t
		}
	} else if body.ExpiresAt != nil {
		if *body.ExpiresAt == "" {
			clearExp = true
		} else {
			t, err := time.Parse(time.RFC3339, *body.ExpiresAt)
			if err != nil {
				jsonError(w, http.StatusBadRequest, "Invalid expires_at timestamp")
				return
			}
			exp = &t
		}
	}

	if err := s.db.UpdateFileMetadata(r.Context(), id, cleanName, body.Pinned, exp, clearExp); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to update file")
		return
	}
	s.metaCache.Invalidate(id)
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to reload file")
		return
	}
	jsonReply(w, http.StatusOK, s.toDTO(rec))
}

func (s *Server) deleteFileRecordAndBlob(r *http.Request, rec db.FileRecord) error {
	unused, err := s.db.DeleteFileAndReleaseBlob(r.Context(), rec.ID)
	if err != nil {
		return err
	}
	s.metaCache.Invalidate(rec.ID)
	s.local.DeleteThumb(rec.ThumbPath)

	// Reference-counted blob deletion: only remove physical object if no other file points to it
	if !unused {
		return nil
	}
	switch rec.StorageType {
	case storage.TypeLocal:
		return s.local.Delete(r.Context(), rec.Bucket, rec.Filename)
	case storage.TypeOCI:
		if obj := s.getObject(); obj != nil {
			return obj.Delete(r.Context(), rec.Bucket, rec.Filename)
		}
	}
	return nil
}

func (s *Server) handleAdminDeleteFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if err := s.deleteFileRecordAndBlob(r, rec); err != nil {
		s.logger.Error("delete file failed", "id", id, "error", err)
		jsonError(w, http.StatusBadGateway, "Failed to delete file")
		return
	}
	s.logger.Info("file deleted by admin", "id", id, "storage", rec.StorageType)
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// POST /api/admin/files/{id}/move — Copy -> verify size -> atomic DB update -> delete source.
func (s *Server) handleAdminMoveFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Target string `json:"target"` // "local" or "oci"
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	target := strings.ToLower(strings.TrimSpace(body.Target))
	if target != storage.TypeLocal && target != storage.TypeOCI {
		jsonError(w, http.StatusBadRequest, "Target must be 'local' or 'oci'")
		return
	}
	if target == storage.TypeOCI && s.getObject() == nil {
		jsonError(w, http.StatusBadRequest, "Object storage is not enabled")
		return
	}

	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if rec.StorageType == target {
		jsonReply(w, http.StatusOK, s.toDTO(rec))
		return
	}

	usage, _ := s.db.StorageUsage(r.Context())
	newFilename := rec.ID + "." + rec.Ext
	if rec.Ext == "" {
		newFilename = rec.Filename
	}
	newBucket := rec.Bucket
	if !storage.IsValidBucket(newBucket) {
		newBucket = "files"
	}

	var newPath, newETag string

	if target == storage.TypeLocal {
		obj := s.getObject()
		if obj == nil {
			jsonError(w, http.StatusBadRequest, "Object storage is not enabled")
			return
		}
		// Check SSD space before copying from object storage
		if err := s.local.CheckSpace(rec.Size, usage.LocalPhysicalBytes+usage.TempUploadBytes); err != nil {
			jsonError(w, http.StatusInsufficientStorage, "Insufficient local SSD space for move")
			return
		}
		res, err := obj.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			jsonError(w, http.StatusBadGateway, "Failed reading source from OCI")
			return
		}
		tmp, err := s.local.CreateNamedTempFile("move")
		if err != nil {
			_ = res.Body.Close()
			jsonError(w, http.StatusInternalServerError, "Failed to allocate temp file")
			return
		}
		tmpPath := tmp.Name()
		bufPtr := storage.BufferPool.Get().(*[]byte)
		written, copyErr := io.CopyBuffer(tmp, res.Body, *bufPtr)
		storage.BufferPool.Put(bufPtr)
		_ = res.Body.Close()
		_ = tmp.Sync()
		_ = tmp.Close()
		if copyErr != nil || written != rec.Size {
			s.local.RemoveTempFile(tmpPath)
			jsonError(w, http.StatusBadGateway, "Integrity verification failed during move")
			return
		}
		rel, meta, err := s.local.CommitTempFile(tmpPath, newBucket, newFilename)
		if err != nil {
			s.local.RemoveTempFile(tmpPath)
			jsonError(w, http.StatusInternalServerError, "Failed committing local file")
			return
		}
		newPath = rel
		newETag = meta.ETag
	} else {
		// Local -> Object Storage
		obj := s.getObject()
		if obj == nil {
			jsonError(w, http.StatusBadRequest, "Object storage is not enabled")
			return
		}
		res, err := s.local.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			jsonError(w, http.StatusNotFound, "Source local file missing")
			return
		}
		meta, err := obj.Put(r.Context(), newBucket, newFilename, res.ReadSeeker, rec.Size, rec.MIMEType)
		_ = res.Body.Close()
		if err != nil {
			jsonError(w, http.StatusBadGateway, "Failed uploading to object storage")
			return
		}
		// Verify object size on remote before swapping
		headMeta, err := obj.Head(r.Context(), newBucket, newFilename)
		if err != nil || headMeta.Size != rec.Size {
			_ = obj.Delete(r.Context(), newBucket, newFilename)
			jsonError(w, http.StatusBadGateway, "Object storage integrity verification failed")
			return
		}
		newPath = newBucket + "/" + newFilename
		newETag = meta.ETag
	}

	// Atomically update DB record; short public URL /{id} and /{id}.{ext} stay identical!
	oldStorage, oldPath, oldBucket, oldFilename := rec.StorageType, rec.StoragePath, rec.Bucket, rec.Filename
	if err := s.db.UpdateFileStorage(r.Context(), rec.ID, target, newPath, newBucket, newFilename, newETag); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed updating metadata")
		return
	}
	if rec.SHA256 != "" {
		_ = s.db.UpsertBlob(r.Context(), db.BlobRecord{
			SHA256:      rec.SHA256,
			StorageType: target,
			StoragePath: newPath,
			Bucket:      newBucket,
			Filename:    newFilename,
			Size:        rec.Size,
			CreatedAt:   time.Now().UTC(),
		})
	}
	s.metaCache.Invalidate(rec.ID)

	// Delete source copy only if no other deduplicated record references it
	if unused, err := s.db.DeleteBlobIfUnused(r.Context(), oldStorage, oldPath); err == nil && unused {
		if oldStorage == storage.TypeLocal {
			_ = s.local.Delete(r.Context(), oldBucket, oldFilename)
		} else if obj := s.getObject(); obj != nil {
			_ = obj.Delete(r.Context(), oldBucket, oldFilename)
		}
	}

	updated, _ := s.lookupFileByID(r.Context(), rec.ID)
	jsonReply(w, http.StatusOK, s.toDTO(updated))
}

// POST /api/admin/files/bulk — Bulk delete, pin, unpin, or set retention.
func (s *Server) handleAdminBulkFiles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var body struct {
		Action        string   `json:"action"` // "delete", "pin", "unpin", "retention"
		IDs           []string `json:"ids"`
		RetentionDays *int     `json:"retention_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		jsonError(w, http.StatusBadRequest, "Invalid bulk request")
		return
	}
	if len(body.IDs) > 200 {
		jsonError(w, http.StatusBadRequest, "Maximum 200 items per bulk action")
		return
	}

	recs, err := s.db.GetByIDs(r.Context(), body.IDs)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}

	affected := 0
	for _, rec := range recs {
		switch body.Action {
		case "delete":
			if s.deleteFileRecordAndBlob(r, rec) == nil {
				affected++
			}
		case "pin":
			p := true
			if s.db.UpdateFileMetadata(r.Context(), rec.ID, nil, &p, nil, false) == nil {
				s.metaCache.Invalidate(rec.ID)
				affected++
			}
		case "unpin":
			p := false
			if s.db.UpdateFileMetadata(r.Context(), rec.ID, nil, &p, nil, false) == nil {
				s.metaCache.Invalidate(rec.ID)
				affected++
			}
		case "retention":
			if body.RetentionDays == nil {
				jsonError(w, http.StatusBadRequest, "Missing retention_days")
				return
			}
			var exp *time.Time
			clearExp := *body.RetentionDays <= 0
			if !clearExp {
				t := time.Now().UTC().Add(time.Duration(*body.RetentionDays) * 24 * time.Hour)
				exp = &t
			}
			if s.db.UpdateFileMetadata(r.Context(), rec.ID, nil, nil, exp, clearExp) == nil {
				s.metaCache.Invalidate(rec.ID)
				affected++
			}
		default:
			jsonError(w, http.StatusBadRequest, "Unsupported bulk action")
			return
		}
	}

	jsonReply(w, http.StatusOK, map[string]any{"affected": affected, "action": body.Action})
}

// POST /api/admin/files/zip — Streams a ZIP archive directly to the client without buffering in RAM.
func (s *Server) handleAdminZipFiles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		jsonError(w, http.StatusBadRequest, "No files selected")
		return
	}
	if len(body.IDs) > 100 {
		jsonError(w, http.StatusBadRequest, "Maximum 100 files per ZIP download")
		return
	}

	recs, err := s.db.GetByIDs(r.Context(), body.IDs)
	if err != nil || len(recs) == 0 {
		jsonError(w, http.StatusNotFound, "No matching files found")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="claudy-%s.zip"`, time.Now().UTC().Format("20060102-150405")))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	zw := zip.NewWriter(w)
	defer zw.Close()

	usedNames := make(map[string]int, len(recs))
	bufPtr := storage.BufferPool.Get().(*[]byte)
	defer storage.BufferPool.Put(bufPtr)

	for _, rec := range recs {
		if r.Context().Err() != nil {
			return
		}
		var rc io.ReadCloser
		if rec.StorageType == storage.TypeLocal {
			res, err := s.local.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
			if err != nil {
				continue
			}
			rc = res.Body
		} else if obj := s.getObject(); obj != nil {
			res, err := obj.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
			if err != nil {
				continue
			}
			rc = res.Body
		} else {
			continue
		}

		entryName := uniqueZipName(rec.OriginalName, usedNames)
		hdr := &zip.FileHeader{
			Name:     entryName,
			Modified: rec.UploadedAt,
			Method:   zip.Deflate,
		}
		if storage.AlreadyCompressedExtensions[strings.ToLower(rec.Ext)] {
			hdr.Method = zip.Store // Avoid wasting CPU re-compressing media/archives
		}

		ew, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = rc.Close()
			return
		}
		n, copyErr := io.CopyBuffer(ew, rc, *bufPtr)
		_ = rc.Close()
		if s.analytics != nil && n > 0 {
			s.analytics.AddBytesOut(n)
		}
		if copyErr != nil {
			return
		}
	}
}

func uniqueZipName(name string, used map[string]int) string {
	clean := sanitizeFilename(name)
	if clean == "" {
		clean = "file"
	}
	count := used[clean]
	used[clean] = count + 1
	if count == 0 {
		return clean
	}
	ext := filepath.Ext(clean)
	base := strings.TrimSuffix(clean, ext)
	return fmt.Sprintf("%s (%d)%s", base, count, ext)
}

// POST /api/admin/notes — Creates a text or source code note (Pastebin / Gist).
func (s *Server) handleAdminCreateNote(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxNoteSizeBytes+8192)
	var body struct {
		Title         string `json:"title"`
		Content       string `json:"content"`
		Language      string `json:"language"`
		RetentionDays *int   `json:"retention_days"`
		Pinned        bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(body.Content) == 0 {
		jsonError(w, http.StatusBadRequest, "Note content cannot be empty")
		return
	}
	if int64(len(body.Content)) > s.cfg.MaxNoteSizeBytes {
		jsonError(w, http.StatusRequestEntityTooLarge, "Note exceeds maximum size")
		return
	}

	lang := strings.ToLower(strings.TrimSpace(body.Language))
	if lang == "" {
		lang = "plaintext"
	}
	ext := langToExt(lang)
	title := sanitizeFilename(body.Title)
	if title == "" {
		title = "note." + ext
	} else if filepath.Ext(title) == "" {
		title = title + "." + ext
	}

	tmp, err := s.local.CreateNamedTempFile("note")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to allocate temp storage")
		return
	}
	tmpPath := tmp.Name()
	raw := []byte(body.Content)
	sum := sha256.Sum256(raw)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		s.local.RemoveTempFile(tmpPath)
		jsonError(w, http.StatusInternalServerError, "Failed writing note")
		return
	}
	if s.cfg.SyncUploads {
		_ = tmp.Sync()
	}
	_ = tmp.Close()

	retDays := s.cfg.RetentionDays
	if body.RetentionDays != nil {
		retDays = *body.RetentionDays
		if retDays < 0 {
			retDays = 0
		}
	}

	kind := "text"
	if lang != "plaintext" {
		kind = "code"
	}
	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		TempPath:     tmpPath,
		OriginalName: title,
		Size:         int64(len(raw)),
		SHA256:       hex.EncodeToString(sum[:]),
		Detected: storage.DetectedFormat{
			MIME:     "text/plain; charset=utf-8",
			Ext:      ext,
			Kind:     kind,
			Bucket:   "files",
			Language: lang,
		},
		UseLocal:      true,
		RetentionDays: retDays,
		Pinned:        body.Pinned,
		Language:      lang,
		IsNote:        true,
	})
	if err != nil {
		s.local.RemoveTempFile(tmpPath)
		jsonError(w, http.StatusInternalServerError, "Failed saving note")
		return
	}
	if s.analytics != nil {
		s.analytics.AddBytesIn(int64(len(raw)))
		s.analytics.IncUpload()
	}
	jsonReply(w, http.StatusCreated, s.toDTO(rec))
}

func langToExt(lang string) string {
	switch lang {
	case "go":
		return "go"
	case "typescript", "ts":
		return "ts"
	case "javascript", "js":
		return "js"
	case "python", "py":
		return "py"
	case "rust", "rs":
		return "rs"
	case "bash", "sh", "shell":
		return "sh"
	case "json":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "sql":
		return "sql"
	case "html":
		return "html"
	case "css":
		return "css"
	case "markdown", "md":
		return "md"
	case "lua":
		return "lua"
	case "c":
		return "c"
	case "cpp":
		return "cpp"
	case "java":
		return "java"
	case "svelte":
		return "svelte"
	default:
		return "txt"
	}
}

// --- API Tokens Management ---

func (s *Server) handleAdminListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.db.ListAPITokens(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list tokens")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleAdminCreateToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Name       string `json:"name"`
		Scopes     string `json:"scopes"`
		ExpireDays *int   `json:"expire_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 80 {
		jsonError(w, http.StatusBadRequest, "Token name is required (max 80 chars)")
		return
	}
	scopes := strings.TrimSpace(body.Scopes)
	if scopes == "" {
		scopes = "upload"
	}

	raw, prefix, hash, err := auth.GenerateAPIToken()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate token")
		return
	}
	id, err := storage.GenerateShortID()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate id")
		return
	}
	now := time.Now().UTC()
	var exp *time.Time
	if body.ExpireDays != nil && *body.ExpireDays > 0 {
		t := now.Add(time.Duration(*body.ExpireDays) * 24 * time.Hour)
		exp = &t
	}
	tok := db.APIToken{
		ID:        id,
		Name:      name,
		TokenHash: hash,
		Prefix:    prefix,
		Scopes:    scopes,
		CreatedAt: now,
		ExpiresAt: exp,
	}
	if err := s.db.CreateAPIToken(r.Context(), tok); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to save token")
		return
	}
	// Raw token is returned ONLY ONCE here and never stored in plaintext.
	jsonReply(w, http.StatusCreated, map[string]any{
		"token":  tok,
		"secret": raw,
	})
}

func (s *Server) handleAdminRenameToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		jsonError(w, http.StatusBadRequest, "Name required")
		return
	}
	if err := s.db.RenameAPIToken(r.Context(), id, strings.TrimSpace(body.Name)); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Token not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to rename token")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"updated": true})
}

func (s *Server) handleAdminRevokeToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.db.RevokeAPIToken(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Token not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to revoke token")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"revoked": true})
}

// --- Stats, Analytics & Backups ---

func (s *Server) handleAdminStats(w http.ResponseWriter, r *http.Request) {
	usage, err := s.db.StorageUsage(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to read storage usage")
		return
	}
	sys := s.stats.Snapshot()
	var alert any
	var activeUploads int64
	if s.analytics != nil {
		alert = s.analytics.EvaluateAlert(usage.LocalPhysicalBytes + usage.TempUploadBytes)
		activeUploads = s.analytics.ActiveUploads()
	}

	jsonReply(w, http.StatusOK, map[string]any{
		"storage": map[string]any{
			"local_bytes":          usage.LocalBytes,
			"local_physical_bytes": usage.LocalPhysicalBytes,
			"local_count":          usage.LocalCount,
			"local_limit_bytes":    s.cfg.LocalStorageLimitBytes,
			"min_free_disk":        s.cfg.MinFreeDiskBytes,
			"oci_bytes":            usage.OCIBytes,
			"oci_physical_bytes":   usage.OCIPhysicalBytes,
			"oci_count":            usage.OCICount,
			"oci_enabled":          s.getObject() != nil,
			"oci_lifecycle_warn":   s.ociLifecycleWarn.Load(),
			"total_bytes":          usage.TotalBytes,
			"total_physical_bytes": usage.TotalPhysicalBytes,
			"total_count":          usage.TotalCount,
			"thumb_bytes":          usage.ThumbBytes,
			"pinned_bytes":         usage.PinnedBytes,
			"pinned_count":         usage.PinnedCount,
			"expiring_soon_bytes":  usage.ExpiringSoonBytes,
			"expiring_soon_count":  usage.ExpiringSoonCount,
			"temp_upload_bytes":    usage.TempUploadBytes,
			"by_kind":              usage.ByKind,
			"by_kind_bytes":        usage.ByKindBytes,
			"retention_days":       s.cfg.RetentionDays,
			"max_image_bytes":      s.cfg.MaxImageSizeBytes,
			"max_video_bytes":      s.cfg.MaxVideoSizeBytes,
			"max_file_bytes":       s.cfg.MaxFileSizeBytes,
			"chunk_size_bytes":     s.cfg.UploadChunkSizeBytes,
		},
		"system":         sys,
		"alert":          alert,
		"active_uploads": activeUploads,
	})
}

func (s *Server) handleAdminAnalytics(w http.ResponseWriter, r *http.Request) {
	if s.analytics != nil {
		s.analytics.FlushIfDue(r.Context())
	}
	rng := r.URL.Query().Get("range")
	dur := 24 * time.Hour
	switch rng {
	case "7d":
		dur = 7 * 24 * time.Hour
	case "30d":
		dur = 30 * 24 * time.Hour
	}
	since := time.Now().UTC().Add(-dur).Truncate(time.Hour).Unix()
	series, err := s.db.QueryTraffic(r.Context(), since)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to query analytics")
		return
	}
	topRecs, _ := s.db.TopFiles(r.Context(), 10)
	topDTOs := make([]fileDTO, 0, len(topRecs))
	for _, f := range topRecs {
		topDTOs = append(topDTOs, s.toDTO(f))
	}
	usage, _ := s.db.StorageUsage(r.Context())
	jsonReply(w, http.StatusOK, map[string]any{
		"range":   rng,
		"series":  series,
		"top":     topDTOs,
		"storage": usage,
		"system":  s.stats.Snapshot(),
		"note":    "Traffic reflects bytes observed directly by the Claudy Go API (excluding upstream CDN edge cache hits).",
	})
}

func (s *Server) handleAdminSync(w http.ResponseWriter, r *http.Request) {
	if s.cleaner == nil {
		jsonError(w, http.StatusServiceUnavailable, "Sync unavailable")
		return
	}
	added, err := s.cleaner.SyncExistingFiles(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Sync failed")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"added": added})
}

func (s *Server) handleAdminListBackups(w http.ResponseWriter, r *http.Request) {
	if s.backups == nil {
		jsonReply(w, http.StatusOK, map[string]any{"backups": []any{}})
		return
	}
	list, err := s.backups.List()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list backups")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"backups": list})
}

func (s *Server) handleAdminCreateBackup(w http.ResponseWriter, r *http.Request) {
	if s.backups == nil {
		jsonError(w, http.StatusServiceUnavailable, "Backup manager unavailable")
		return
	}
	info, err := s.backups.CreateBackup(r.Context())
	if err != nil {
		s.logger.Error("manual backup failed", "error", err)
		jsonError(w, http.StatusInternalServerError, "Backup failed")
		return
	}
	jsonReply(w, http.StatusCreated, info)
}
