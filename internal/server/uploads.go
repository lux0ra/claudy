package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

// ownerIdentity binds a resumable upload session to the authenticated user or upload token hash.
func (s *Server) resolveUploadOwner(r *http.Request) (string, bool) {
	_, ownerHash, ok := s.resolveUploadAuth(r)
	return ownerHash, ok
}

// POST /api/uploads — Initialize a resumable upload session.
func (s *Server) handleResumableInit(w http.ResponseWriter, r *http.Request) {
	if s.rejectManagedUpload(w, r) {
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	ownerID, owner, ok := s.resolveUploadAuth(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req struct {
		Filename      string `json:"filename"`
		Size          int64  `json:"size"`
		Storage       string `json:"storage"`        // "", "local", "oci"
		RetentionDays *int   `json:"retention_days"` // optional; 0 = never
		Pinned        bool   `json:"pinned"`
		FolderID      string `json:"folder_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.FolderID = strings.TrimSpace(req.FolderID)
	if req.FolderID != "" {
		if f, _, ok := s.canAccessFolder(r.Context(), ownerID, req.FolderID, true); !ok || f.DeletedAt != nil {
			jsonError(w, http.StatusBadRequest, "Target folder not found or read-only")
			return
		}
	}
	hint, _ := storage.FormatFromHint("", req.Filename)
	if blockedExt := s.blockedExtensionFor(r.Context(), req.Filename, hint.Ext); blockedExt != "" {
		jsonErrorCode(w, http.StatusBadRequest, "extension_blocked", "File extension ."+blockedExt+" is blocked by server policy")
		return
	}
	if req.Size <= 0 || req.Size > s.typeLimit(hint) {
		jsonError(w, http.StatusRequestEntityTooLarge, "Invalid or oversized file")
		return
	}

	releaseQuota, qErr := s.reserveUserQuota(r.Context(), ownerID, req.Size)
	if qErr != nil {
		if errors.Is(qErr, errQuotaExceeded) {
			jsonError(w, http.StatusRequestEntityTooLarge, "Storage quota exceeded")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Quota check failed")
		return
	}
	defer releaseQuota()

	// Check local SSD space including active resumable upload temp bytes
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	if ok, err := s.db.UploadCapacity(r.Context(), owner); err != nil {
		jsonError(w, 500, "Failed checking upload capacity")
		return
	} else if !ok {
		jsonError(w, 429, "Too many open uploads")
		return
	}
	if err := s.checkReservation(r.Context(), req.Size); err != nil {
		jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
		return
	}

	tmp, err := s.local.CreateNamedTempFile("resumable")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to create upload buffer")
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()

	sid, err := storage.GenerateShortID()
	if err != nil {
		s.local.RemoveTempFile(tmpPath)
		jsonError(w, http.StatusInternalServerError, "Failed to generate session id")
		return
	}

	retDays := s.configSnapshot().RetentionDays
	if req.RetentionDays != nil {
		retDays = *req.RetentionDays
		if retDays < 0 {
			retDays = 0
		}
	}
	stTarget := strings.ToLower(strings.TrimSpace(req.Storage))
	if stTarget != storage.TypeLocal && stTarget != storage.TypeOCI {
		// Lock the resolved destination for the entire resumable upload lifecycle.
		if s.resolveUseLocalWithRules(hint, req.Size, "") {
			stTarget = storage.TypeLocal
		} else {
			stTarget = storage.TypeOCI
		}
	}

	now := time.Now().UTC()
	sess := db.UploadSession{
		ID:            sid,
		OriginalName:  sanitizeFilename(req.Filename),
		TotalSize:     req.Size,
		UploadedBytes: 0,
		ChunkSize:     s.cfg.UploadChunkSizeBytes,
		StorageTarget: stTarget,
		RetentionDays: retDays,
		Pinned:        req.Pinned,
		FolderID:      req.FolderID,
		OwnerID:       ownerID,
		TempPath:      tmpPath,
		OwnerHash:     owner,
		CreatedAt:     now,
		ExpiresAt:     now.Add(24 * time.Hour),
	}
	if err := s.db.CreateUploadSession(r.Context(), sess); err != nil {
		s.local.RemoveTempFile(tmpPath)
		jsonError(w, http.StatusInternalServerError, "Failed to persist upload session")
		return
	}

	jsonReply(w, http.StatusCreated, map[string]any{
		"id":         sess.ID,
		"chunk_size": sess.ChunkSize,
		"offset":     0,
		"total_size": sess.TotalSize,
		"expires_at": sess.ExpiresAt,
	})
}

// HEAD /api/uploads/{id} — Query current uploaded offset for resuming after disconnect/restart.
func (s *Server) handleResumableHead(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.resolveUploadOwner(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id := r.PathValue("id")
	defer s.db.LockSession(id)()
	sess, err := s.db.GetUploadSession(r.Context(), id)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if sess.OwnerHash != owner {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("Upload-Offset", strconv.FormatInt(sess.UploadedBytes, 10))
	w.Header().Set("Upload-Length", strconv.FormatInt(sess.TotalSize, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// PATCH /api/uploads/{id} — Append a chunk at Upload-Offset (idempotent against duplicate chunks).
func (s *Server) handleResumablePatch(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.resolveUploadOwner(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	release := s.uploadSlot(w)
	if release == nil {
		return
	}
	defer release()
	id := r.PathValue("id")
	defer s.db.LockSession(id)()
	sess, err := s.db.GetUploadSession(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Upload session not found")
		return
	}
	if sess.OwnerHash != owner {
		jsonError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		jsonError(w, http.StatusGone, "Upload session expired")
		return
	}

	offset, err := strconv.ParseInt(strings.TrimSpace(r.Header.Get("Upload-Offset")), 10, 64)
	if err != nil || offset < 0 {
		jsonError(w, http.StatusBadRequest, "Missing or invalid Upload-Offset header")
		return
	}
	if offset != sess.UploadedBytes {
		// Conflict: client should resume from current server offset
		w.Header().Set("Upload-Offset", strconv.FormatInt(sess.UploadedBytes, 10))
		jsonError(w, http.StatusConflict, "Offset mismatch")
		return
	}

	maxChunk := max(sess.ChunkSize*2, 32<<20)
	remaining := sess.TotalSize - sess.UploadedBytes
	if remaining <= 0 {
		w.Header().Set("Upload-Offset", strconv.FormatInt(sess.UploadedBytes, 10))
		jsonReply(w, http.StatusOK, map[string]any{"offset": sess.UploadedBytes})
		return
	}
	if maxChunk > remaining {
		maxChunk = remaining
	}
	if !s.local.IsConfinedTempPath(sess.TempPath) {
		jsonError(w, http.StatusGone, "Invalid upload buffer path")
		return
	}

	f, err := s.local.OpenTemp(sess.TempPath, os.O_WRONLY)
	if err != nil {
		jsonError(w, http.StatusGone, "Upload temp file missing")
		return
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Size() < offset {
		jsonError(w, 409, "Upload buffer incomplete")
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = f.Truncate(offset)
		}
	}()
	s.spaceMu.Lock()
	e = s.checkReservation(r.Context(), 0)
	s.spaceMu.Unlock()
	if e != nil {
		jsonError(w, 507, "Insufficient storage space")
		return
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		jsonError(w, http.StatusInternalServerError, "Seek failed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxChunk+1024)
	bufPtr := storage.BufferPool.Get().(*[]byte)
	written, err := io.CopyBuffer(f, io.LimitReader(r.Body, maxChunk+1), *bufPtr)
	storage.BufferPool.Put(bufPtr)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "Chunk write interrupted")
		return
	}
	if written > maxChunk || offset+written > sess.TotalSize {
		_ = f.Truncate(offset)
		jsonError(w, http.StatusRequestEntityTooLarge, "Chunk exceeds allowed size")
		return
	}

	if s.cfg.SyncUploads {
		if e := f.Sync(); e != nil {
			jsonError(w, 500, "Sync failed")
			return
		}
	}
	newOffset := offset + written
	advanced, err := s.db.AdvanceUploadSession(r.Context(), id, offset, newOffset)
	if err != nil || !advanced {
		w.Header().Set("Upload-Offset", strconv.FormatInt(sess.UploadedBytes, 10))
		jsonError(w, http.StatusConflict, "Concurrent chunk conflict")
		return
	}

	committed = true
	if s.analytics != nil {
		s.analytics.AddBytesIn(written)
	}
	w.Header().Set("Upload-Offset", strconv.FormatInt(newOffset, 10))
	jsonReply(w, http.StatusOK, map[string]any{
		"offset":     newOffset,
		"total_size": sess.TotalSize,
	})
}

// POST /api/uploads/{id}/complete — Finalize resumable upload, deduplicate by SHA-256, and commit atomically.
func (s *Server) handleResumableComplete(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.resolveUploadOwner(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	release := s.uploadSlot(w)
	if release == nil {
		return
	}
	defer release()
	id := r.PathValue("id")
	defer s.db.LockSession(id)()
	sess, err := s.db.GetUploadSession(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Upload session not found")
		return
	}
	if sess.OwnerHash != owner {
		jsonError(w, http.StatusForbidden, "Forbidden")
		return
	}
	if time.Now().After(sess.ExpiresAt) {
		jsonError(w, 410, "Upload session expired")
		return
	}
	if sess.TotalSize <= 0 || sess.TotalSize > s.configSnapshot().MaxUploadBytes() {
		jsonError(w, 413, "Upload exceeds size limit")
		return
	}
	if sess.UploadedBytes != sess.TotalSize {
		jsonError(w, http.StatusConflict, "Upload incomplete")
		return
	}

	if !s.local.IsConfinedTempPath(sess.TempPath) {
		jsonError(w, http.StatusGone, "Invalid upload buffer path")
		return
	}
	f, err := s.local.OpenTemp(sess.TempPath, os.O_RDONLY)
	if err != nil {
		jsonError(w, http.StatusGone, "Upload temp file missing")
		return
	}

	// Sniff first 512 bytes and compute SHA-256 in a single streaming pass
	headBuf := make([]byte, min(sess.TotalSize, 512))
	if _, err := io.ReadFull(f, headBuf); err != nil {
		f.Close()
		jsonError(w, http.StatusBadRequest, "Uploaded file integrity check failed")
		return
	}
	detected := storage.DetectAnyFormat(headBuf, sess.OriginalName)
	if blockedExt := s.blockedExtensionFor(r.Context(), sess.OriginalName, detected.Ext); blockedExt != "" {
		f.Close()
		jsonErrorCode(w, http.StatusBadRequest, "extension_blocked", "File extension ."+blockedExt+" is blocked by server policy")
		return
	}
	if sess.TotalSize > s.typeLimit(detected) {
		f.Close()
		jsonError(w, 413, "File exceeds type limit")
		return
	}
	hasher := sha256.New()
	hasher.Write(headBuf)
	bufPtr := storage.BufferPool.Get().(*[]byte)
	remaining, hashErr := io.CopyBuffer(hasher, io.LimitReader(f, sess.TotalSize-int64(len(headBuf))+1), *bufPtr)
	actualSize := int64(len(headBuf)) + remaining
	storage.BufferPool.Put(bufPtr)
	_ = f.Close()
	if hashErr != nil || actualSize != sess.TotalSize {
		jsonError(w, http.StatusBadRequest, "Uploaded file integrity check failed")
		return
	}
	shaHex := hex.EncodeToString(hasher.Sum(nil))

	effectiveOwner := normalizeOwnerID(sess.OwnerID)
	if sess.FolderID != "" {
		f, _, ok := s.canAccessFolder(r.Context(), effectiveOwner, sess.FolderID, true)
		if !ok || f.DeletedAt != nil {
			jsonError(w, http.StatusConflict, "Target folder was deleted or moved to Trash")
			return
		}
		effectiveOwner = normalizeOwnerID(f.OwnerID)
	}

	useLocal := s.resolveUseLocal(detected, sess.StorageTarget)

	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		SessionID:     id,
		TempPath:      sess.TempPath,
		OriginalName:  sess.OriginalName,
		Size:          actualSize,
		SHA256:        shaHex,
		Detected:      detected,
		UseLocal:      useLocal,
		RetentionDays: sess.RetentionDays,
		Pinned:        sess.Pinned,
		FolderID:      sess.FolderID,
		OwnerID:       effectiveOwner,
	})
	if err != nil {
		if errors.Is(err, db.ErrFolderNotFound) {
			jsonError(w, http.StatusConflict, "Target folder was deleted or moved to Trash")
			return
		}
		s.logger.Error("finalize resumable upload failed", "id", id, "error", err)
		jsonError(w, http.StatusInternalServerError, "Failed to finalize upload")
		return
	}

	if s.analytics != nil {
		s.analytics.IncUpload()
	}
	if s.media != nil {
		s.media.Enqueue(media.Job{
			FileID:      rec.ID,
			StorageType: rec.StorageType,
			Bucket:      rec.Bucket,
			Filename:    rec.Filename,
			Kind:        rec.Kind,
		})
	}

	jsonReply(w, http.StatusOK, s.uploadResponse(rec))
}

// DELETE /api/uploads/{id} — Cancel a resumable upload session and remove temp file.
func (s *Server) handleResumableDelete(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.resolveUploadOwner(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	id := r.PathValue("id")
	defer s.db.LockSession(id)()
	sess, err := s.db.GetUploadSession(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Upload session not found")
		return
	}
	if sess.OwnerHash != owner {
		jsonError(w, http.StatusForbidden, "Forbidden")
		return
	}
	s.local.RemoveTempFile(sess.TempPath)
	_ = s.db.DeleteUploadSession(r.Context(), id)
	jsonReply(w, http.StatusOK, map[string]any{"cancelled": true, "id": id})
}
