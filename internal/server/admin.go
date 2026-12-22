package server

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/cleaner"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

type fileDTO struct {
	db.FileRecord
	Tags             []db.TagRecord `json:"tags,omitempty"`
	EffectivePrivate bool           `json:"effective_private,omitempty"`
	URL              string         `json:"url"`
	RawURL           string         `json:"raw_url"`
	ViewURL          string         `json:"view_url"`
	ThumbURL         string         `json:"thumb_url,omitempty"`
}

func (s *Server) toDTO(rec db.FileRecord) fileDTO {
	direct := s.shortDirectURL(rec)
	dto := fileDTO{
		FileRecord:       rec,
		EffectivePrivate: rec.Visibility == db.VisibilityPrivate,
		URL:              direct,
		RawURL:           direct,
		ViewURL:          s.configSnapshot().BaseURL + "/" + rec.ID,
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
	if baseURL, err := url.Parse(s.configSnapshot().BaseURL); err == nil && strings.EqualFold(origURL.Host, baseURL.Host) {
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
		if _, ok := s.mustAdmin(w, r, false); !ok {
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdminCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, ok := s.mustAdmin(w, r, true); !ok {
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
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if !allowed {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	}
	dto := s.toDTO(rec)
	dto.EffectivePrivate = isPrivate
	jsonReply(w, http.StatusOK, dto)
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
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	muCfg := s.db.GetMultiUserSettings(r.Context())
	uname := strings.TrimSpace(body.Username)
	var user db.UserRecord
	var ok, needsRehash bool
	var err error

	if uname == "" || strings.EqualFold(uname, "admin") {
		if u, uErr := s.db.GetUserByID(r.Context(), db.DefaultAdminID); uErr == nil {
			user = u
		} else {
			user = db.UserRecord{ID: db.DefaultAdminID, Username: "admin", Role: db.RoleAdmin}
		}
		if user.Disabled {
			jsonError(w, http.StatusUnauthorized, "Invalid credentials")
			return
		}
		if user.PasswordHash != "" {
			ok, needsRehash, err = s.auth.VerifyPasswordHashContext(r.Context(), user.PasswordHash, body.Password)
		}
		if !ok && err == nil {
			ok, needsRehash, err = s.auth.CheckAdminPasswordContext(r.Context(), body.Password)
		}
	} else {
		u, uErr := s.db.GetUserByUsername(r.Context(), uname)
		if uErr != nil || u.Disabled {
			jsonError(w, http.StatusUnauthorized, "Invalid credentials")
			return
		}
		if u.Role != db.RoleAdmin && !muCfg.Enabled {
			jsonError(w, http.StatusUnauthorized, "Invalid credentials")
			return
		}
		user = u
		ok, needsRehash, err = s.auth.VerifyPasswordHashContext(r.Context(), user.PasswordHash, body.Password)
	}

	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			w.Header().Set("Retry-After", "2")
			s.logger.Warn("login rejected: hashing concurrency limit reached", "ip", ip)
			jsonError(w, http.StatusTooManyRequests, "Authentication server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Authentication error")
		return
	}
	if !ok {
		s.logger.Warn("login failed", "ip", ip, "username", uname)
		jsonError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if needsRehash {
		if newHash, hashErr := s.auth.HashPassword(r.Context(), body.Password); hashErr == nil {
			if user.ID == db.DefaultAdminID {
				if dbErr := s.db.SetSetting(r.Context(), "admin_password_hash", newHash); dbErr == nil {
					s.auth.UpdatePasswordHash(newHash)
					_ = s.db.SyncDefaultAdminPasswordHash(r.Context(), newHash)
					s.logger.Info("admin password hash migrated to argon2id")
				}
			} else {
				if newEp, upErr := s.db.UpdateUserPassword(r.Context(), user.ID, newHash); upErr == nil {
					user.SessionEpoch = newEp
				}
			}
		}
	}

	var csrfToken string
	if user.ID == db.DefaultAdminID && (!muCfg.Enabled || user.SessionEpoch == "") {
		csrfToken, err = s.auth.IssueSession(w)
	} else {
		csrfToken, err = s.auth.IssueUserSession(w, user.ID, user.SessionEpoch)
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Could not issue session")
		return
	}
	s.logger.Info("login succeeded", "ip", ip, "user_id", user.ID, "role", user.Role)
	jsonReply(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    csrfToken,
		"user": map[string]any{
			"id":          user.ID,
			"username":    user.Username,
			"role":        user.Role,
			"quota_bytes": user.QuotaBytes,
		},
		"multi_user": map[string]any{
			"enabled":           muCfg.Enabled,
			"registration_mode": muCfg.RegistrationMode,
		},
	})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	all := r.URL.Query().Get("everywhere") == "1"
	u, _, active := s.currentUser(r)
	if active || all {
		if _, csrfOK := s.auth.ValidateUserCSRF(r, s.userLookup(r.Context())); !csrfOK {
			jsonError(w, http.StatusForbidden, "Invalid or missing CSRF token")
			return
		}
	}
	if active {
		if all {
			if _, err := s.db.RotateUserSessionEpoch(r.Context(), u.ID); err != nil {
				jsonError(w, 500, "Failed to revoke sessions")
				return
			}
			if u.ID == db.DefaultAdminID {
				_ = s.auth.Revoke(r, true, s.db.SetSetting)
			}
		} else {
			if err := s.auth.RevokeCurrentCookie(r, s.db.SetSetting); err != nil {
				jsonError(w, 500, "Failed to revoke session")
				return
			}
		}
	}
	s.auth.ClearSession(w)
	jsonReply(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleAdminMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	muCfg := s.db.GetMultiUserSettings(r.Context())
	muInfo := map[string]any{
		"enabled":           muCfg.Enabled,
		"registration_mode": muCfg.RegistrationMode,
	}
	u, csrfToken, ok := s.currentUser(r)
	if !ok {
		jsonReply(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"multi_user":    muInfo,
		})
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    csrfToken,
		"user": map[string]any{
			"id":          u.ID,
			"username":    u.Username,
			"role":        u.Role,
			"quota_bytes": u.QuotaBytes,
		},
		"multi_user": muInfo,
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
	_, u, _, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	minSize, _ := strconv.ParseInt(q.Get("min_size"), 10, 64)
	maxSize, _ := strconv.ParseInt(q.Get("max_size"), 10, 64)
	folderID := strings.TrimSpace(q.Get("folder_id"))
	trashedOnly := q.Get("trashed") == "1" || q.Get("trashed") == "true"

	ownerFilter := u.ID
	if folderID != "" && folderID != "root" && !trashedOnly {
		f, perm, can := s.canAccessFolder(r.Context(), u.ID, folderID, false)
		if !can {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		if perm != "owner" {
			ownerFilter = normalizeOwnerID(f.OwnerID)
		}
	}

	var tagIDs []string
	if rawTag := strings.TrimSpace(q.Get("tag")); rawTag != "" {
		for _, part := range strings.Split(rawTag, ",") {
			if p := strings.TrimSpace(part); p != "" {
				tagIDs = append(tagIDs, p)
			}
		}
	}

	files, total, err := s.db.ListFiles(r.Context(), db.ListFilter{
		OwnerID:      ownerFilter,
		Query:        q.Get("q"),
		Kind:         q.Get("kind"),
		StorageType:  q.Get("storage"),
		FolderID:     folderID,
		TagIDs:       tagIDs,
		FavoriteOnly: q.Get("favorite") == "1" || q.Get("favorite") == "true",
		PinnedOnly:   q.Get("pinned") == "1" || q.Get("pinned") == "true",
		TrashedOnly:  trashedOnly,
		DateFrom:     q.Get("date_from"),
		DateTo:       q.Get("date_to"),
		MinSize:      minSize,
		MaxSize:      maxSize,
		SortBy:       q.Get("sort"),
		SortDir:      q.Get("dir"),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		s.logger.Error("list files failed", "error", err)
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}

	fileIDs := make([]string, len(files))
	folderIDs := make([]string, 0, len(files))
	for i, f := range files {
		fileIDs[i] = f.ID
		if f.FolderID != "" && db.NormalizeVisibility(f.Visibility) != db.VisibilityPrivate {
			folderIDs = append(folderIDs, f.FolderID)
		}
	}
	tagsByFile, _ := s.db.GetTagsForFiles(r.Context(), fileIDs)
	folderPrivMap, _ := s.db.GetFoldersEffectivelyPrivate(r.Context(), folderIDs)

	dtos := make([]fileDTO, 0, len(files))
	for _, f := range files {
		dto := s.toDTO(f)
		dto.Tags = tagsByFile[f.ID]
		if !dto.EffectivePrivate && f.FolderID != "" {
			dto.EffectivePrivate = folderPrivMap[f.FolderID]
		}
		dtos = append(dtos, dto)
	}
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"files":  dtos,
		"total":  total,
		"limit":  limit,
		"offset": max(0, offset),
	})
}

func (s *Server) handleAdminUpload(w http.ResponseWriter, r *http.Request) {
	if s.rejectManagedUpload(w, r) {
		return
	}
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	s.processUpload(w, r, u.ID)
}

func (s *Server) handleAdminUpdateFile(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditResult := "rejected"
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, "update_file", "file", r.PathValue("id"), auditResult)
		}
	}()
	id := r.PathValue("id")
	existingRec, err := s.db.GetByID(r.Context(), id)
	if err != nil || !s.canAccessFile(r.Context(), u.ID, existingRec, true) {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	isOwner := normalizeOwnerID(existingRec.OwnerID) == u.ID
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var body struct {
		OriginalName  *string  `json:"original_name"`
		Pinned        *bool    `json:"pinned"`
		Favorite      *bool    `json:"favorite"`
		FolderID      *string  `json:"folder_id"`
		Visibility    *string  `json:"visibility"`
		TagIDs        []string `json:"tag_ids"`
		RetentionDays *int     `json:"retention_days"` // 0 = never expire, >0 = days from now
		ExpiresAt     *string  `json:"expires_at"`     // optional RFC3339 custom timestamp
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if !isOwner && (body.Visibility != nil || body.FolderID != nil || body.TagIDs != nil) {
		jsonError(w, http.StatusForbidden, "Only the file owner can change visibility, folder, or tags")
		return
	}
	if body.FolderID != nil && strings.TrimSpace(*body.FolderID) != "" {
		dest, err := s.db.GetActiveFolder(r.Context(), strings.TrimSpace(*body.FolderID))
		if err != nil || normalizeOwnerID(dest.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Target folder not found")
			return
		}
	}
	for _, tid := range body.TagIDs {
		t, err := s.db.GetTag(r.Context(), tid)
		if err != nil || normalizeOwnerID(t.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Tag not found")
			return
		}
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

	if err := s.db.UpdateFileAtomic(r.Context(), id, db.UpdateFileInput{
		OriginalName: cleanName,
		Pinned:       body.Pinned,
		ExpiresAt:    exp,
		ClearExpiry:  clearExp,
		Favorite:     body.Favorite,
		Visibility:   body.Visibility,
		FolderID:     body.FolderID,
		TagIDs:       body.TagIDs,
	}); err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidVisibility):
			jsonError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrNotFound):
			jsonError(w, http.StatusNotFound, "File not found")
		case errors.Is(err, db.ErrFolderNotFound):
			jsonError(w, http.StatusNotFound, "Target folder not found")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to update file")
		}
		return
	}

	s.metaCache.Invalidate(id)
	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to reload file")
		return
	}
	dto := s.toDTO(rec)
	if tagsByFile, err := s.db.GetTagsForFiles(r.Context(), []string{id}); err == nil {
		dto.Tags = tagsByFile[id]
	}
	auditResult = "ok"
	jsonReply(w, http.StatusOK, dto)
}

// deleteFileRecordAndBlob separates metadata deletion from physical blob removal so callers
// can distinguish full deletion, metadata-deleted with queued physical cleanup, and DB failure.
func (s *Server) deleteFileRecordAndBlob(r *http.Request, rec db.FileRecord) (metadataDeleted bool, pendingCleanup bool, err error) {
	defer s.db.BeginObject()()
	defer s.db.LockRecord(rec)()
	rec, unused, err := s.db.RemoveRecord(r.Context(), rec.ID, false)
	if err != nil {
		return false, false, err
	}
	s.metaCache.Invalidate(rec.ID)
	s.local.DeleteThumb(rec.ThumbPath)
	if !unused {
		return true, false, nil
	}
	if err := cleaner.DeletePhysical(r.Context(), s.db, s.local, s.getObject(), rec); err != nil {
		return true, true, err
	}
	return true, false, nil
}
func (s *Server) handleAdminDeleteFile(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditResult := "rejected"
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, "delete_file", "file", r.PathValue("id"), auditResult)
		}
	}()
	id := r.PathValue("id")
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true" || mode == "permanent"
	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "File not found")
			return
		}
		auditResult = "error"
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if !s.canAccessFile(r.Context(), u.ID, rec, true) {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	if permanent && normalizeOwnerID(rec.OwnerID) != u.ID {
		jsonError(w, http.StatusForbidden, "Only the file owner can permanently delete files")
		return
	}
	ts := s.effectiveTrashSettings(r.Context(), u.ID)
	if mode == "trash" && !ts.Enabled {
		jsonError(w, http.StatusConflict, "Trash is disabled; confirm permanent deletion instead")
		return
	}
	if !permanent && ts.Enabled {
		if rec.DeletedAt != nil {
			// Idempotent: already in Trash, never fall through to permanent deletion.
			auditResult = "ok"
			jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "trashed": true, "id": id, "status": "trashed"})
			return
		}
		purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
		if _, err := s.db.TrashFiles(r.Context(), []string{id}, purgeAt); err != nil {
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to move file to trash")
			return
		}
		s.metaCache.Invalidate(id)
		s.logger.Info("file moved to trash by admin", "id", id)
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "trashed": true, "id": id, "status": "trashed"})
		return
	}
	metaDeleted, pendingCleanup, delErr := s.deleteFileRecordAndBlob(r, rec)
	if !metaDeleted {
		auditResult = "error"
		s.logger.Error("delete file failed", "id", id, "error", delErr)
		jsonError(w, http.StatusInternalServerError, "Failed to delete file")
		return
	}
	if pendingCleanup {
		auditResult = "partial"
		s.logger.Warn("file metadata deleted; physical cleanup queued", "id", id, "storage", rec.StorageType, "error", delErr)
		jsonReply(w, http.StatusOK, map[string]any{
			"deleted":         true,
			"trashed":         false,
			"id":              id,
			"status":          "pending_cleanup",
			"pending_cleanup": true,
		})
		return
	}
	auditResult = "ok"
	s.logger.Info("file permanently deleted by admin", "id", id, "storage", rec.StorageType)
	jsonReply(w, http.StatusOK, map[string]any{
		"deleted":         true,
		"trashed":         false,
		"id":              id,
		"status":          "deleted",
		"pending_cleanup": false,
	})
}

// copyMove hashes exactly the expected bytes and probes EOF separately so the
// size limit cannot turn a longer source into an apparently valid copy.
func copyMove(dst io.Writer, src io.Reader, size int64, expected string) (string, error) {
	hash := sha256.New()
	buf := storage.BufferPool.Get().(*[]byte)
	defer storage.BufferPool.Put(buf)
	n, err := io.CopyBuffer(io.MultiWriter(dst, hash), io.LimitReader(src, size), *buf)
	if err != nil {
		return "", err
	}
	var extra [1]byte
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	if count, e := io.ReadFull(src, extra[:]); count != 0 || e != io.EOF {
		return "", errors.New("source exceeds expected size or failed at EOF")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if expected != "" && !strings.EqualFold(digest, expected) {
		return "", errors.New("content checksum mismatch")
	}
	return digest, nil
}

// POST /api/admin/files/{id}/move — Copy -> verify length and SHA-256 -> atomic DB update -> delete source.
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
	defer s.db.BeginObject()()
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
	if u, _, ok := s.currentUser(r); !ok || normalizeOwnerID(rec.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	defer s.db.LockRecord(rec)()
	rec, err = s.db.GetByID(r.Context(), id)
	if err != nil {
		jsonError(w, 409, "File changed during move")
		return
	}
	if rec.StorageType == target {
		jsonReply(w, http.StatusOK, s.toDTO(rec))
		return
	}

	newFilename := rec.ID + "." + rec.Ext
	if rec.Ext == "" {
		newFilename = rec.Filename
	}
	newBucket := rec.Bucket
	if !storage.IsValidBucket(newBucket) {
		newBucket = "files"
	}

	// A deduplicated sibling may still own the old physical name on the target.
	if refs, e := s.db.CountBlobRefs(r.Context(), target, newBucket+"/"+newFilename); e != nil {
		jsonError(w, 500, "Failed checking target")
		return
	} else if refs > 0 {
		fresh, e := s.generateUniqueID(r.Context())
		if e != nil {
			jsonError(w, 500, "Failed allocating target")
			return
		}
		newFilename = fresh + filepath.Ext(newFilename)
	}
	defer s.db.LockTarget(newFilename)()
	if refs, e := s.db.CountBlobRefs(r.Context(), target, newBucket+"/"+newFilename); e != nil || refs != 0 {
		jsonError(w, 409, "Target unavailable")
		return
	}
	if s.db.Pending(r.Context(), newBucket, newFilename) {
		jsonError(w, 409, "Previous removal pending")
		return
	}
	var newPath, newETag string

	if target == storage.TypeLocal {
		obj := s.getObject()
		if obj == nil {
			jsonError(w, http.StatusBadRequest, "Object storage is not enabled")
			return
		}
		// Check SSD space before copying from object storage
		reservation := &diskReservation{s: s}
		defer reservation.release()
		if err := reservation.grow(r.Context(), rec.Size); err != nil {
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
		digest, copyErr := copyMove(reservation.writer(tmp), res.Body, rec.Size, rec.SHA256)
		_ = res.Body.Close()
		if copyErr == nil {
			if _, copyErr = tmp.Seek(0, io.SeekStart); copyErr == nil {
				_, copyErr = copyMove(io.Discard, tmp, rec.Size, digest)
			}
		}
		syncErr := tmp.Sync()
		closeErr := tmp.Close()
		if syncErr != nil || closeErr != nil {
			s.local.RemoveTempFile(tmpPath)
			jsonError(w, 500, "Move write failed")
			return
		}
		if copyErr != nil {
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
		digest, verifyErr := copyMove(io.Discard, res.Body, rec.Size, rec.SHA256)
		if verifyErr == nil {
			_, verifyErr = res.ReadSeeker.Seek(0, io.SeekStart)
		}
		if verifyErr != nil {
			res.Body.Close()
			jsonError(w, 502, "Source integrity verification failed")
			return
		}
		meta, err := obj.Put(r.Context(), newBucket, newFilename, res.ReadSeeker, rec.Size, rec.MIMEType)
		_ = res.Body.Close()
		if err != nil {
			jsonError(w, http.StatusBadGateway, "Failed uploading to object storage")
			return
		}
		// An ETag is not necessarily a digest. Verify the persisted bytes before
		// switching ownership, including for legacy files with no stored hash.
		check, verifyErr := obj.Get(r.Context(), newBucket, newFilename, storage.GetOptions{})
		if verifyErr == nil {
			_, verifyErr = copyMove(io.Discard, check.Body, rec.Size, digest)
			_ = check.Body.Close()
		}
		if verifyErr != nil {
			s.compensate(db.FileRecord{StorageType: target, Bucket: newBucket, Filename: newFilename, Size: rec.Size}, finalizeInput{})
			jsonError(w, http.StatusBadGateway, "Object storage integrity verification failed")
			return
		}
		newPath = newBucket + "/" + newFilename
		newETag = meta.ETag
	}

	// Atomically update DB record; short public URL /{id} and /{id}.{ext} stay identical!
	next := rec
	next.StorageType = target
	next.StoragePath = newPath
	next.Bucket = newBucket
	next.Filename = newFilename
	next.ETag = newETag
	unused, err := s.db.MoveFile(r.Context(), rec, next)
	if err != nil {
		s.compensate(next, finalizeInput{})
		jsonError(w, 500, "Failed updating metadata")
		return
	}
	s.metaCache.Invalidate(rec.ID)
	if unused {
		if err := cleaner.DeletePhysical(r.Context(), s.db, s.local, s.getObject(), rec); err != nil {
			s.logger.Warn("move cleanup pending", "error", err)
		}
	}
	jsonReply(w, http.StatusOK, s.toDTO(next))
}

// POST /api/admin/files/bulk — Bulk delete, permanent_delete, restore, move_folder, favorite, tags, pin, unpin, or retention.
func (s *Server) handleAdminBulkFiles(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditResult := "rejected"
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, "bulk_files", "file", u.ID, auditResult)
		}
	}()
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var body struct {
		Action        string   `json:"action"`
		IDs           []string `json:"ids"`
		RetentionDays *int     `json:"retention_days"`
		FolderID      string   `json:"folder_id"`
		TagID         string   `json:"tag_id"`
		Visibility    string   `json:"visibility"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		jsonError(w, http.StatusBadRequest, "Invalid bulk request")
		return
	}
	if len(body.IDs) > 200 {
		jsonError(w, http.StatusBadRequest, "Maximum 200 items per bulk action")
		return
	}

	allRecs, err := s.db.GetByIDs(r.Context(), body.IDs)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	ownedIDs := make([]string, 0, len(allRecs))
	recs := make([]db.FileRecord, 0, len(allRecs))
	for _, rec := range allRecs {
		if normalizeOwnerID(rec.OwnerID) == u.ID {
			ownedIDs = append(ownedIDs, rec.ID)
			recs = append(recs, rec)
		}
	}
	if len(ownedIDs) == 0 {
		jsonError(w, http.StatusNotFound, "No matching files found")
		return
	}
	body.IDs = ownedIDs

	if body.Action == "move_folder" && strings.TrimSpace(body.FolderID) != "" {
		dest, err := s.db.GetActiveFolder(r.Context(), strings.TrimSpace(body.FolderID))
		if err != nil || normalizeOwnerID(dest.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Target folder not found")
			return
		}
	}
	if (body.Action == "add_tag" || body.Action == "remove_tag") && body.TagID != "" {
		t, err := s.db.GetTag(r.Context(), body.TagID)
		if err != nil || normalizeOwnerID(t.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Tag not found")
			return
		}
	}

	switch body.Action {
	case "set_visibility":
		n, err := s.db.BulkSetFileVisibility(r.Context(), body.IDs, body.Visibility)
		if err != nil {
			if errors.Is(err, db.ErrInvalidVisibility) {
				jsonError(w, http.StatusBadRequest, err.Error())
				return
			}
			jsonError(w, http.StatusInternalServerError, "Failed to update visibility")
			return
		}
		for _, id := range body.IDs {
			s.metaCache.Invalidate(id)
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	case "move_folder":
		n, err := s.db.MoveFilesToFolder(r.Context(), body.IDs, body.FolderID)
		if err != nil {
			if errors.Is(err, db.ErrFolderNotFound) {
				jsonError(w, http.StatusNotFound, "Target folder not found")
				return
			}
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to move files")
			return
		}
		for _, id := range body.IDs {
			s.metaCache.Invalidate(id)
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	case "favorite", "unfavorite":
		n, err := s.db.BulkSetFavorite(r.Context(), body.IDs, body.Action == "favorite")
		if err != nil {
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to update favorites")
			return
		}
		for _, id := range body.IDs {
			s.metaCache.Invalidate(id)
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	case "add_tag":
		n, err := s.db.BulkAddTag(r.Context(), body.IDs, body.TagID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				jsonError(w, http.StatusNotFound, "Tag not found")
				return
			}
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to add tag")
			return
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	case "remove_tag":
		n, err := s.db.BulkRemoveTag(r.Context(), body.IDs, body.TagID)
		if err != nil {
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to remove tag")
			return
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	case "restore":
		n, err := s.db.RestoreFiles(r.Context(), body.IDs)
		if err != nil {
			auditResult = "error"
			jsonError(w, http.StatusInternalServerError, "Failed to restore files")
			return
		}
		for _, id := range body.IDs {
			s.metaCache.Invalidate(id)
		}
		auditResult = "ok"
		jsonReply(w, http.StatusOK, map[string]any{"affected": n, "action": body.Action})
		return
	}

	type bulkItemResult struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	ts := s.effectiveTrashSettings(r.Context(), u.ID)
	affected := 0
	pendingCleanupCount := 0
	failedCount := 0
	results := make([]bulkItemResult, 0, len(recs))
	for _, rec := range recs {
		switch body.Action {
		case "delete":
			if ts.Enabled {
				// Idempotent: skip items already in Trash instead of permanently deleting them.
				if rec.DeletedAt != nil {
					results = append(results, bulkItemResult{ID: rec.ID, Status: "trashed"})
					continue
				}
				purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
				if n, err := s.db.TrashFiles(r.Context(), []string{rec.ID}, purgeAt); err == nil && n > 0 {
					s.metaCache.Invalidate(rec.ID)
					affected++
					results = append(results, bulkItemResult{ID: rec.ID, Status: "trashed"})
				} else {
					failedCount++
					results = append(results, bulkItemResult{ID: rec.ID, Status: "failed"})
				}
			} else {
				metaDeleted, pendingCleanup, _ := s.deleteFileRecordAndBlob(r, rec)
				if metaDeleted {
					affected++
					if pendingCleanup {
						pendingCleanupCount++
						results = append(results, bulkItemResult{ID: rec.ID, Status: "pending_cleanup"})
					} else {
						results = append(results, bulkItemResult{ID: rec.ID, Status: "deleted"})
					}
				} else {
					failedCount++
					results = append(results, bulkItemResult{ID: rec.ID, Status: "failed"})
				}
			}
		case "permanent_delete":
			metaDeleted, pendingCleanup, _ := s.deleteFileRecordAndBlob(r, rec)
			if metaDeleted {
				affected++
				if pendingCleanup {
					pendingCleanupCount++
					results = append(results, bulkItemResult{ID: rec.ID, Status: "pending_cleanup"})
				} else {
					results = append(results, bulkItemResult{ID: rec.ID, Status: "deleted"})
				}
			} else {
				failedCount++
				results = append(results, bulkItemResult{ID: rec.ID, Status: "failed"})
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

	if pendingCleanupCount > 0 || failedCount > 0 {
		auditResult = "partial"
	} else {
		auditResult = "ok"
	}
	resp := map[string]any{
		"affected":        affected,
		"action":          body.Action,
		"pending_cleanup": pendingCleanupCount,
		"failed":          failedCount,
	}
	if len(results) > 0 {
		resp["results"] = results
	}
	jsonReply(w, http.StatusOK, resp)
}

// POST /api/admin/files/zip — Streams a ZIP archive directly to the client without buffering in RAM.
// A native form submission lets the browser stream the attachment straight to disk.
// Keep the JSON/header API for existing clients.
func (s *Server) zipDownload(w http.ResponseWriter, r *http.Request) {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/x-www-form-urlencoded" {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if err := r.ParseForm(); err != nil {
			jsonError(w, 400, "Invalid ZIP form")
			return
		}
		r.Header.Set(auth.CSRFHeaderName, r.PostForm.Get("csrf"))
	}
	s.requireUserCSRF(s.handleAdminZipFiles)(w, r)
}

func (s *Server) handleAdminZipFiles(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	s.logManagedAction(r.Context(), actor, u, managed, "download_zip", "file", u.ID, "ok")
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body struct {
		IDs []string `json:"ids"`
	}
	if r.PostForm != nil {
		body.IDs = r.PostForm["id"]
	} else if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, 400, "Invalid ZIP request")
		return
	}
	if len(body.IDs) == 0 {
		jsonError(w, http.StatusBadRequest, "No files selected")
		return
	}
	if len(body.IDs) > 100 {
		jsonError(w, http.StatusBadRequest, "Maximum 100 files per ZIP download")
		return
	}

	defer s.db.BeginObject()()
	recs, err := s.db.GetByIDs(r.Context(), body.IDs)
	if err != nil {
		jsonError(w, 500, "Failed reading file metadata")
		return
	}
	selected := make(map[string]bool, len(body.IDs))
	for _, id := range body.IDs {
		selected[id] = true
	}
	if len(recs) != len(selected) {
		jsonError(w, 404, "Some selected files no longer exist")
		return
	}
	for _, rec := range recs {
		if rec.DeletedAt != nil || !s.canAccessFile(r.Context(), u.ID, rec, false) {
			jsonError(w, http.StatusNotFound, "Some selected files are unavailable")
			return
		}
	}
	backend := func(rec db.FileRecord) storage.Backend {
		if rec.StorageType == storage.TypeLocal {
			return s.local
		}
		return s.getObject()
	}
	// Preflight without keeping up to 100 open response bodies.
	for _, rec := range recs {
		b := backend(rec)
		if b == nil {
			jsonError(w, 503, "Object storage offline")
			return
		}
		meta, e := b.Head(r.Context(), rec.Bucket, rec.Filename)
		if e != nil || meta.Size != rec.Size {
			jsonError(w, 502, "A selected file is unavailable or incomplete")
			return
		}
	}
	zw := zip.NewWriter(w)
	// Never finalize a partial archive as a successful download.

	usedNames := make(map[string]int, len(recs))
	bufPtr := storage.BufferPool.Get().(*[]byte)
	defer storage.BufferPool.Put(bufPtr)

	for index, rec := range recs {
		if r.Context().Err() != nil {
			panic(http.ErrAbortHandler)
		}
		res, e := backend(rec).Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
		if e != nil {
			if index == 0 {
				jsonError(w, 502, "Failed opening ZIP source")
				return
			}
			panic(http.ErrAbortHandler)
		}
		if index == 0 {
			if token := r.PostForm.Get("download"); len(token) == 32 {
				if _, e := hex.DecodeString(token); e == nil {
					http.SetCookie(w, &http.Cookie{Name: "claudy_zip_" + token, Value: "1", Path: "/", MaxAge: 120, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
				}
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="claudy-%s.zip"`, time.Now().UTC().Format("20060102-150405")))
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)

		}
		rc := res.Body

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
			panic(http.ErrAbortHandler)
		}
		n, copyErr := io.CopyBuffer(ew, rc, *bufPtr)
		_ = rc.Close()
		if s.analytics != nil && n > 0 {
			s.analytics.AddBytesOut(n)
		}
		if copyErr != nil || n != rec.Size {
			panic(http.ErrAbortHandler)
		}
	}
	if err := zw.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func uniqueZipName(name string, used map[string]int) string {
	clean := sanitizeFilename(name)
	if clean == "" {
		clean = "file"
	}
	ext := filepath.Ext(clean)
	base := strings.TrimSuffix(clean, ext)
	candidate := clean
	for i := used[clean]; used[candidate] != 0; i++ {
		candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		used[clean] = i + 1
	}
	used[candidate] = 1
	return candidate
}

// POST /api/admin/notes — Creates a text or source code note (Pastebin / Gist).
func (s *Server) handleAdminCreateNote(w http.ResponseWriter, r *http.Request) {
	if s.rejectManagedUpload(w, r) {
		return
	}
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

	reservation := &diskReservation{s: s}
	defer reservation.release()
	if err := reservation.grow(r.Context(), int64(len(body.Content))); err != nil {
		jsonError(w, 507, "Insufficient storage space")
		return
	}
	tmp, err := s.local.CreateNamedTempFile("note")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to allocate temp storage")
		return
	}
	tmpPath := tmp.Name()
	defer s.local.RemoveTempFile(tmpPath)
	raw := []byte(body.Content)
	sum := sha256.Sum256(raw)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		s.local.RemoveTempFile(tmpPath)
		jsonError(w, http.StatusInternalServerError, "Failed writing note")
		return
	}
	if s.cfg.SyncUploads {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		jsonError(w, 500, "Note write failed")
		return
	}

	retDays := s.configSnapshot().RetentionDays
	if body.RetentionDays != nil {
		retDays = *body.RetentionDays
		if retDays < 0 {
			retDays = 0
		}
	}

	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	releaseQuota, qErr := s.reserveUserQuota(r.Context(), u.ID, int64(len(raw)))
	if qErr != nil {
		s.local.RemoveTempFile(tmpPath)
		if errors.Is(qErr, errQuotaExceeded) {
			jsonError(w, http.StatusRequestEntityTooLarge, "Storage quota exceeded")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Quota check failed")
		return
	}
	defer releaseQuota()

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
		OwnerID:       u.ID,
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
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	tokens, err := s.db.ListAPITokensByOwner(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list tokens")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleAdminCreateToken(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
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
		OwnerID:   u.ID,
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
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		jsonError(w, http.StatusBadRequest, "Name required")
		return
	}
	if err := s.db.RenameAPITokenForOwner(r.Context(), id, u.ID, strings.TrimSpace(body.Name)); err != nil {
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
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	id := r.PathValue("id")
	if err := s.db.RevokeAPITokenForOwner(r.Context(), id, u.ID); err != nil {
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
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	isAdmin := actor.Role == db.RoleAdmin && !managed

	personalUsage, err := s.db.GetUserStorageUsage(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to read personal storage usage")
		return
	}
	quotaUsed, _ := s.db.GetUserQuotaUsedBytes(r.Context(), u.ID)
	var quotaRemaining int64
	if u.QuotaBytes > 0 {
		quotaRemaining = max(int64(0), u.QuotaBytes-quotaUsed)
	}
	personalMap := map[string]any{
		"local_bytes":           personalUsage.LocalBytes,
		"local_count":           personalUsage.LocalCount,
		"oci_bytes":             personalUsage.OCIBytes,
		"oci_count":             personalUsage.OCICount,
		"total_bytes":           personalUsage.TotalBytes,
		"total_count":           personalUsage.TotalCount,
		"thumb_bytes":           personalUsage.ThumbBytes,
		"pinned_bytes":          personalUsage.PinnedBytes,
		"pinned_count":          personalUsage.PinnedCount,
		"expiring_soon_bytes":   personalUsage.ExpiringSoonBytes,
		"expiring_soon_count":   personalUsage.ExpiringSoonCount,
		"trash_bytes":           personalUsage.TrashBytes,
		"trash_count":           personalUsage.TrashCount,
		"favorites_count":       personalUsage.FavoritesCount,
		"temp_upload_bytes":     personalUsage.TempUploadBytes,
		"by_kind":               personalUsage.ByKind,
		"by_kind_bytes":         personalUsage.ByKindBytes,
		"quota_bytes":           u.QuotaBytes,
		"quota_used_bytes":      quotaUsed,
		"quota_remaining_bytes": quotaRemaining,
	}

	if !isAdmin {
		jsonReply(w, http.StatusOK, map[string]any{
			"scope":    "personal",
			"personal": personalMap,
			"storage": map[string]any{
				"local_bytes":          personalUsage.LocalBytes,
				"local_physical_bytes": 0,
				"local_count":          personalUsage.LocalCount,
				"local_limit_bytes":    s.configSnapshot().LocalStorageLimitBytes,
				"min_free_disk":        s.cfg.MinFreeDiskBytes,
				"oci_bytes":            personalUsage.OCIBytes,
				"oci_physical_bytes":   0,
				"oci_count":            personalUsage.OCICount,
				"oci_enabled":          s.getObject() != nil,
				"oci_lifecycle_warn":   false,
				"total_bytes":          personalUsage.TotalBytes,
				"total_physical_bytes": 0,
				"total_count":          personalUsage.TotalCount,
				"thumb_bytes":          personalUsage.ThumbBytes,
				"pinned_bytes":         personalUsage.PinnedBytes,
				"pinned_count":         personalUsage.PinnedCount,
				"expiring_soon_bytes":  personalUsage.ExpiringSoonBytes,
				"expiring_soon_count":  personalUsage.ExpiringSoonCount,
				"trash_bytes":          personalUsage.TrashBytes,
				"trash_count":          personalUsage.TrashCount,
				"trash_enabled":        s.effectiveTrashSettings(r.Context(), u.ID).Enabled,
				"favorites_count":      personalUsage.FavoritesCount,
				"temp_upload_bytes":    personalUsage.TempUploadBytes,
				"by_kind":              personalUsage.ByKind,
				"by_kind_bytes":        personalUsage.ByKindBytes,
				"retention_days":       s.configSnapshot().RetentionDays,
				"max_image_bytes":      s.cfg.MaxImageSizeBytes,
				"max_video_bytes":      s.cfg.MaxVideoSizeBytes,
				"max_file_bytes":       s.cfg.MaxFileSizeBytes,
				"chunk_size_bytes":     s.cfg.UploadChunkSizeBytes,
				"quota_bytes":          u.QuotaBytes,
				"quota_used_bytes":     quotaUsed,
			},
			"system":         nil,
			"alert":          nil,
			"active_uploads": 0,
		})
		return
	}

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
		"scope":    "global",
		"personal": personalMap,
		"storage": map[string]any{
			"local_bytes":          usage.LocalBytes,
			"local_physical_bytes": usage.LocalPhysicalBytes,
			"local_count":          usage.LocalCount,
			"local_limit_bytes":    s.configSnapshot().LocalStorageLimitBytes,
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
			"trash_bytes":          usage.TrashBytes,
			"trash_count":          usage.TrashCount,
			"trash_enabled":        s.effectiveTrashSettings(r.Context(), u.ID).Enabled,
			"favorites_count":      usage.FavoritesCount,
			"temp_upload_bytes":    usage.TempUploadBytes,
			"by_kind":              usage.ByKind,
			"by_kind_bytes":        usage.ByKindBytes,
			"retention_days":       s.configSnapshot().RetentionDays,
			"max_image_bytes":      s.cfg.MaxImageSizeBytes,
			"max_video_bytes":      s.cfg.MaxVideoSizeBytes,
			"max_file_bytes":       s.cfg.MaxFileSizeBytes,
			"chunk_size_bytes":     s.cfg.UploadChunkSizeBytes,
			"quota_bytes":          u.QuotaBytes,
			"quota_used_bytes":     quotaUsed,
		},
		"system":         sys,
		"alert":          alert,
		"active_uploads": activeUploads,
	})
}

func (s *Server) handleAdminAnalytics(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	rng := r.URL.Query().Get("range")
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if u.Role != db.RoleAdmin || scope == "personal" {
		// Single detailed query avoids redundant full-table passes over the user's files (P-01).
		det, err := s.db.GetDetailedUserAnalytics(r.Context(), u.ID)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to load personal analytics")
			return
		}
		topDTOs := make([]fileDTO, 0, len(det.TopFiles))
		for _, f := range det.TopFiles {
			topDTOs = append(topDTOs, s.toDTO(f))
		}
		byKind := make(map[string]int64, len(det.ByKind))
		byKindBytes := make(map[string]int64, len(det.ByKind))
		for _, kb := range det.ByKind {
			byKind[kb.Kind] = kb.Count
			byKindBytes[kb.Kind] = kb.Bytes
		}
		usage := db.StorageUsage{
			LocalCount:        det.LocalCount,
			LocalBytes:        det.LocalLogicalBytes,
			OCICount:          det.OCICount,
			OCIBytes:          det.OCILogicalBytes,
			TotalCount:        det.ActiveFiles,
			TotalBytes:        det.LocalLogicalBytes + det.OCILogicalBytes,
			PinnedCount:       det.PinnedCount,
			ExpiringSoonCount: det.ExpiringSoonCount,
			TrashCount:        det.TrashCount,
			TrashBytes:        det.TrashBytes,
			FavoritesCount:    det.FavoritesCount,
			TempUploadBytes:   det.ReservedBytes,
			ByKind:            byKind,
			ByKindBytes:       byKindBytes,
		}
		personal := map[string]any{
			"user_id":               det.UserID,
			"username":              det.Username,
			"role":                  det.Role,
			"disabled":              det.Disabled,
			"storage_used_bytes":    det.StorageUsedBytes,
			"reserved_bytes":        det.ReservedBytes,
			"quota_bytes":           det.QuotaBytes,
			"quota_remaining_bytes": det.QuotaRemainingBytes,
			"active_files":          det.ActiveFiles,
			"folder_count":          det.FolderCount,
			"local_count":           det.LocalCount,
			"local_logical_bytes":   det.LocalLogicalBytes,
			"oci_count":             det.OCICount,
			"oci_logical_bytes":     det.OCILogicalBytes,
			"trash_count":           det.TrashCount,
			"trash_bytes":           det.TrashBytes,
			"favorites_count":       det.FavoritesCount,
			"pinned_count":          det.PinnedCount,
			"expiring_soon_count":   det.ExpiringSoonCount,
			"total_views":           det.TotalViews,
			"total_downloads":       det.TotalDownloads,
			"by_kind":               det.ByKind,
			"top_files":             topDTOs,
		}
		jsonReply(w, http.StatusOK, map[string]any{
			"scope":    "personal",
			"range":    rng,
			"series":   []db.TrafficBucket{},
			"top":      topDTOs,
			"storage":  usage,
			"personal": personal,
			"totals": map[string]any{
				"views":     det.TotalViews,
				"downloads": det.TotalDownloads,
				"uploads":   det.ActiveFiles,
			},
			"note": "Personal file statistics for your account.",
		})
		return
	}

	if s.analytics != nil {
		s.analytics.FlushIfDue(r.Context())
	}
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
		"scope":   "global",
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
	localAt, cloudAt := s.backups.LastTimestamps(r.Context())
	resp := map[string]any{"backups": list}
	if !localAt.IsZero() {
		resp["last_local_at"] = localAt.Format(time.RFC3339)
	}
	if !cloudAt.IsZero() {
		resp["last_cloud_at"] = cloudAt.Format(time.RFC3339)
	}
	jsonReply(w, http.StatusOK, resp)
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
