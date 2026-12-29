package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

func (s *Server) isAdminRequest(r *http.Request) bool {
	if s.auth == nil {
		return false
	}
	_, ok := s.auth.ValidateSession(r)
	return ok
}

// canAccessFileDirect enforces centralized privacy checks (file + ancestor folders) on all direct/legacy routes.
func (s *Server) canAccessFileDirect(ctx context.Context, r *http.Request, rec db.FileRecord) (allowed bool, isPrivate bool, err error) {
	if rec.DeletedAt != nil {
		return false, true, nil
	}
	priv, err := s.db.IsFileEffectivelyPrivate(ctx, rec)
	if err != nil {
		return false, true, err
	}
	if !priv {
		return true, false, nil
	}
	return s.canAccessPrivateFileRequest(r, rec), true, nil
}

type shareLinkDTO struct {
	db.ShareLinkRecord
	URL        string `json:"url"`
	ShortURL   string `json:"short_url,omitempty"`
	TargetName string `json:"target_name,omitempty"`
	Status     string `json:"status"`
}

func (s *Server) toShareDTO(ctx context.Context, rec db.ShareLinkRecord) shareLinkDTO {
	base := s.configSnapshot().BaseURL
	dto := shareLinkDTO{
		ShareLinkRecord: rec,
		URL:             base + "/s/" + rec.Token,
	}
	if rec.Slug != "" {
		dto.ShortURL = base + "/" + rec.Slug
	}
	now := time.Now().UTC()
	switch {
	case rec.IsRevoked():
		dto.Status = "revoked"
	case rec.IsExpired(now):
		dto.Status = "expired"
	case rec.IsExhausted():
		dto.Status = "exhausted"
	default:
		dto.Status = "active"
	}
	if rec.TargetType == db.ShareTargetFile {
		if f, err := s.db.GetByID(ctx, rec.TargetID); err == nil {
			dto.TargetName = f.OriginalName
		}
	} else if rec.TargetType == db.ShareTargetFolder {
		if fl, err := s.db.GetFolder(ctx, rec.TargetID); err == nil {
			dto.TargetName = fl.Name
		}
	}
	return dto
}

// --- Admin Share Management API ---

func (s *Server) handleAdminListShares(w http.ResponseWriter, r *http.Request) {
	_, u, _, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	targetType := strings.TrimSpace(r.URL.Query().Get("target_type"))
	targetID := strings.TrimSpace(r.URL.Query().Get("target_id"))
	links, err := s.db.ListShareLinksByOwner(r.Context(), u.ID, targetType, targetID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list share links")
		return
	}
	out := make([]shareLinkDTO, 0, len(links))
	for _, l := range links {
		out = append(out, s.toShareDTO(r.Context(), l))
	}
	jsonReply(w, http.StatusOK, map[string]any{"shares": out})
}

func (s *Server) handleAdminCreateShare(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditResult := "rejected"
	auditShareID := ""
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, "create_share", "share", auditShareID, auditResult)
		}
	}()
	var body struct {
		TargetType     string `json:"target_type"`
		TargetID       string `json:"target_id"`
		Slug           string `json:"slug"`
		Label          string `json:"label"`
		Password       string `json:"password"`
		ExpiresInHours int    `json:"expires_in_hours"`
		ExpiresAt      string `json:"expires_at"`
		MaxDownloads   int64  `json:"max_downloads"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	body.TargetType = strings.TrimSpace(body.TargetType)
	body.TargetID = strings.TrimSpace(body.TargetID)
	if body.TargetType != db.ShareTargetFile && body.TargetType != db.ShareTargetFolder {
		jsonError(w, http.StatusBadRequest, "target_type must be 'file' or 'folder'")
		return
	}
	if body.TargetID == "" {
		jsonError(w, http.StatusBadRequest, "target_id is required")
		return
	}
	// Verify caller owns the target file or folder before creating a share link.
	if body.TargetType == db.ShareTargetFile {
		f, err := s.db.GetByID(r.Context(), body.TargetID)
		if err != nil || f.DeletedAt != nil || normalizeOwnerID(f.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Target not found")
			return
		}
	} else {
		fl, err := s.db.GetActiveFolder(r.Context(), body.TargetID)
		if err != nil || normalizeOwnerID(fl.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Target not found")
			return
		}
	}

	var pwHash string
	if body.Password != "" {
		h, err := s.auth.HashPassword(r.Context(), body.Password)
		if err != nil {
			if errors.Is(err, auth.ErrHashBusy) {
				jsonError(w, http.StatusServiceUnavailable, "Password hashing busy, try again")
				return
			}
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		pwHash = h
	}

	var exp *time.Time
	if body.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, body.ExpiresAt)
		if err != nil {
			jsonError(w, http.StatusBadRequest, "expires_at must be RFC3339")
			return
		}
		t = t.UTC()
		exp = &t
	} else if body.ExpiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresInHours) * time.Hour)
		exp = &t
	}

	rec, err := s.db.CreateShareLink(r.Context(), db.CreateShareInput{
		TargetType:   body.TargetType,
		TargetID:     body.TargetID,
		OwnerID:      u.ID,
		Slug:         body.Slug,
		Label:        body.Label,
		PasswordHash: pwHash,
		ExpiresAt:    exp,
		MaxDownloads: body.MaxDownloads,
	})
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrFolderNotFound):
			jsonError(w, http.StatusNotFound, "Target not found")
		case errors.Is(err, db.ErrInvalidSlug):
			jsonError(w, http.StatusBadRequest, "Custom short URL must be 3-64 lowercase letters, digits, '-' or '_', and not a reserved route")
		case errors.Is(err, db.ErrSlugConflict):
			jsonError(w, http.StatusConflict, "Custom short URL is already in use")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to create share link")
		}
		return
	}
	auditShareID = rec.ID
	auditResult = "ok"
	jsonReply(w, http.StatusCreated, s.toShareDTO(r.Context(), rec))
}

func (s *Server) handleAdminUpdateShare(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditAction := "update_share"
	auditResult := "rejected"
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, auditAction, "share", strings.TrimSpace(r.PathValue("id")), auditResult)
		}
	}()
	id := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.db.GetShareLinkByID(r.Context(), id)
	if err != nil || normalizeOwnerID(existing.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Share link not found")
		return
	}
	var body struct {
		Slug          *string `json:"slug"`
		Label         *string `json:"label"`
		Password      *string `json:"password"`
		ClearPassword bool    `json:"clear_password"`
		ExpiresAt     *string `json:"expires_at"`
		ExpiresInHours *int   `json:"expires_in_hours"`
		ClearExpiry   bool    `json:"clear_expiry"`
		MaxDownloads  *int64  `json:"max_downloads"`
		Revoke        *bool   `json:"revoke"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}

	in := db.UpdateShareInput{
		Slug:          body.Slug,
		Label:         body.Label,
		ClearPassword: body.ClearPassword,
		ClearExpiry:   body.ClearExpiry,
		MaxDownloads:  body.MaxDownloads,
		Revoke:        body.Revoke,
	}
	if !body.ClearPassword && body.Password != nil && *body.Password != "" {
		h, err := s.auth.HashPassword(r.Context(), *body.Password)
		if err != nil {
			if errors.Is(err, auth.ErrHashBusy) {
				jsonError(w, http.StatusServiceUnavailable, "Password hashing busy, try again")
				return
			}
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		in.PasswordHash = &h
	}
	if !body.ClearExpiry {
		if body.ExpiresAt != nil && *body.ExpiresAt != "" {
			t, err := time.Parse(time.RFC3339, *body.ExpiresAt)
			if err != nil {
				jsonError(w, http.StatusBadRequest, "expires_at must be RFC3339")
				return
			}
			t = t.UTC()
			in.ExpiresAt = &t
		} else if body.ExpiresInHours != nil && *body.ExpiresInHours > 0 {
			t := time.Now().UTC().Add(time.Duration(*body.ExpiresInHours) * time.Hour)
			in.ExpiresAt = &t
		}
	}

	rec, err := s.db.UpdateShareLink(r.Context(), id, in)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrShareNotFound):
			jsonError(w, http.StatusNotFound, "Share link not found")
		case errors.Is(err, db.ErrInvalidSlug):
			jsonError(w, http.StatusBadRequest, "Custom short URL must be 3-64 lowercase letters, digits, '-' or '_', and not a reserved route")
		case errors.Is(err, db.ErrSlugConflict):
			jsonError(w, http.StatusConflict, "Custom short URL is already in use")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to update share link")
		}
		return
	}
	if body.Revoke != nil && *body.Revoke {
		auditAction = "revoke_share"
	}
	auditResult = "ok"
	jsonReply(w, http.StatusOK, s.toShareDTO(r.Context(), rec))
}

func (s *Server) handleAdminDeleteShare(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	auditResult := "rejected"
	defer func() {
		if managed {
			s.logManagedAction(r.Context(), actor, u, true, "delete_share", "share", strings.TrimSpace(r.PathValue("id")), auditResult)
		}
	}()
	id := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.db.GetShareLinkByID(r.Context(), id)
	if err != nil || normalizeOwnerID(existing.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Share link not found")
		return
	}
	if err := s.db.DeleteShareLink(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrShareNotFound) {
			jsonError(w, http.StatusNotFound, "Share link not found")
			return
		}
		auditResult = "error"
		jsonError(w, http.StatusInternalServerError, "Failed to delete share link")
		return
	}
	auditResult = "ok"
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Public Share Access Routes ---

func (s *Server) resolveActiveShare(ctx context.Context, key string) (db.ShareLinkRecord, int, string) {
	link, err := s.db.GetShareLinkByKey(ctx, key)
	if err != nil {
		return db.ShareLinkRecord{}, http.StatusNotFound, "Share link not found"
	}
	now := time.Now().UTC()
	if link.IsRevoked() {
		return link, http.StatusGone, "This share link has been revoked"
	}
	if link.IsExpired(now) {
		return link, http.StatusGone, "This share link has expired"
	}
	if link.IsExhausted() {
		return link, http.StatusGone, "Download limit reached for this share link"
	}
	return link, http.StatusOK, ""
}

func (s *Server) isShareUnlocked(r *http.Request, link db.ShareLinkRecord) bool {
	if !link.HasPassword {
		return true
	}
	if s.isAdminRequest(r) {
		return true
	}
	return s.auth.ValidateShareUnlockCookie(r, link.ID, link.VersionStamp())
}

// handleSharePage serves the SPA for /s/{key} or /{slug}, injecting OG tags only for unlocked, non-password links.
func (s *Server) handleSharePage(w http.ResponseWriter, r *http.Request, key string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	link, status, _ := s.resolveActiveShare(r.Context(), key)
	if status != http.StatusOK {
		s.serveIndexHTMLWithStatus(w, "", status)
		return
	}
	var og string
	// Never leak metadata or burn download limits for password-protected or download-limited share links.
	if !link.HasPassword && link.MaxDownloads == 0 {
		base := s.configSnapshot().BaseURL
		viewURL := base + "/s/" + key
		if link.TargetType == db.ShareTargetFile {
			if rec, err := s.db.GetByID(r.Context(), link.TargetID); err == nil && rec.DeletedAt == nil {
				directURL := base + "/api/shares/" + key + "/download"
				thumbURL := ""
				if rec.ThumbPath != "" {
					thumbURL = base + "/api/shares/" + key + "/thumb"
				}
				og = buildRichFileOGTags(base, viewURL, directURL, thumbURL, rec)
			}
		} else if link.TargetType == db.ShareTargetFolder {
			if fl, err := s.db.GetActiveFolder(r.Context(), link.TargetID); err == nil {
				var b strings.Builder
				title := html.EscapeString(fl.Name)
				b.WriteString(`<meta property="og:site_name" content="Claudy" />` + "\n")
				b.WriteString(fmt.Sprintf(`<meta property="og:title" content="%s" />`+"\n", title))
				b.WriteString(`<meta property="og:description" content="Shared folder on Claudy" />` + "\n")
				b.WriteString(fmt.Sprintf(`<meta property="og:url" content="%s" />`+"\n", html.EscapeString(viewURL)))
				b.WriteString(`<meta property="og:type" content="website" />` + "\n")
				b.WriteString(`<meta name="twitter:card" content="summary" />` + "\n")
				if base != "" {
					oembedURL := base + "/api/oembed?url=" + url.QueryEscape(viewURL)
					b.WriteString(fmt.Sprintf(`<link rel="alternate" type="application/json+oembed" href="%s" title="%s" />`+"\n", html.EscapeString(oembedURL), title))
				}
				og = b.String()
			}
		}
	}
	s.serveIndexHTML(w, og)
}

func (s *Server) handlePublicShareMeta(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	key := r.PathValue("key")
	link, status, msg := s.resolveActiveShare(r.Context(), key)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}

	if !s.isShareUnlocked(r, link) {
		jsonReply(w, http.StatusOK, map[string]any{
			"locked":      true,
			"target_type": link.TargetType,
			"label":       link.Label,
			"expires_at":  link.ExpiresAt,
		})
		return
	}

	if r.Method == http.MethodGet {
		s.db.IncrementShareView(r.Context(), link.ID)
	}

	base := s.configSnapshot().BaseURL
	shareKey := key
	if link.TargetType == db.ShareTargetFile {
		rec, err := s.db.GetByID(r.Context(), link.TargetID)
		if err != nil || rec.DeletedAt != nil {
			jsonError(w, http.StatusNotFound, "Shared file no longer exists")
			return
		}
		dto := s.toDTO(rec)
		dto.RawURL = base + "/api/shares/" + shareKey + "/download"
		dto.URL = dto.RawURL
		dto.ViewURL = base + "/s/" + shareKey
		if rec.ThumbPath != "" {
			dto.ThumbURL = base + "/api/shares/" + shareKey + "/thumb"
		}
		jsonReply(w, http.StatusOK, map[string]any{
			"locked":         false,
			"target_type":    db.ShareTargetFile,
			"label":          link.Label,
			"expires_at":     link.ExpiresAt,
			"max_downloads":  link.MaxDownloads,
			"download_count": link.DownloadCount,
			"file":           dto,
			"download_url":   base + "/api/shares/" + shareKey + "/download",
			"text_url":       base + "/api/shares/" + shareKey + "/text",
		})
		return
	}

	// Folder share
	rootFolder, err := s.db.GetActiveFolder(r.Context(), link.TargetID)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Shared folder no longer exists")
		return
	}
	browseID := strings.TrimSpace(r.URL.Query().Get("folder_id"))
	if browseID == "" {
		browseID = rootFolder.ID
	} else {
		ok, err := s.db.IsFolderShareAccessible(r.Context(), rootFolder.ID, browseID)
		if err != nil || !ok {
			jsonError(w, http.StatusNotFound, "Folder not found in this share")
			return
		}
	}

	curFolder, err := s.db.GetActiveFolder(r.Context(), browseID)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	rawSubfolders, err := s.db.ListFolders(r.Context(), browseID, false, false)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list subfolders")
		return
	}
	subfolders := make([]db.FolderRecord, 0, len(rawSubfolders))
	for _, sf := range rawSubfolders {
		if db.NormalizeVisibility(sf.Visibility) == db.VisibilityPrivate {
			continue
		}
		subfolders = append(subfolders, sf)
	}
	files, _, err := s.db.ListFiles(r.Context(), db.ListFilter{
		FolderID: browseID,
		SortBy:   "name",
		SortDir:  "asc",
		Limit:    200,
	})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list files")
		return
	}

	// Build breadcrumbs scoped strictly within the shared root folder
	allCrumbs, _ := s.db.GetFolderBreadcrumbs(r.Context(), browseID)
	scopedCrumbs := make([]db.FolderRecord, 0, len(allCrumbs))
	foundRoot := false
	for _, c := range allCrumbs {
		if c.ID == rootFolder.ID {
			foundRoot = true
		}
		if foundRoot {
			scopedCrumbs = append(scopedCrumbs, c)
		}
	}

	fileDTOs := make([]fileDTO, 0, len(files))
	for _, f := range files {
		if db.NormalizeVisibility(f.Visibility) == db.VisibilityPrivate {
			continue
		}
		dto := s.toDTO(f)
		dto.RawURL = base + "/api/shares/" + shareKey + "/files/" + f.ID
		dto.URL = dto.RawURL
		if f.ThumbPath != "" {
			dto.ThumbURL = base + "/api/shares/" + shareKey + "/thumb/" + f.ID
		}
		fileDTOs = append(fileDTOs, dto)
	}
	total := len(fileDTOs)

	jsonReply(w, http.StatusOK, map[string]any{
		"locked":         false,
		"target_type":    db.ShareTargetFolder,
		"label":          link.Label,
		"expires_at":     link.ExpiresAt,
		"max_downloads":  link.MaxDownloads,
		"download_count": link.DownloadCount,
		"root_folder":    rootFolder,
		"folder":         curFolder,
		"breadcrumbs":    scopedCrumbs,
		"folders":        subfolders,
		"files":          fileDTOs,
		"total":          total,
	})
}

func (s *Server) handlePublicShareUnlock(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many attempts, please wait")
		return
	}
	key := r.PathValue("key")
	link, status, msg := s.resolveActiveShare(r.Context(), key)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}
	if !link.HasPassword {
		jsonReply(w, http.StatusOK, map[string]any{"unlocked": true})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&body); err != nil || body.Password == "" {
		jsonError(w, http.StatusBadRequest, "Password is required")
		return
	}
	ok, err := s.auth.VerifyPasswordHash(r.Context(), link.PasswordHash, body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			jsonError(w, http.StatusServiceUnavailable, "Server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Verification failed")
		return
	}
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Incorrect password")
		return
	}
	s.auth.SetShareUnlockCookie(w, link.ID, link.VersionStamp())
	jsonReply(w, http.StatusOK, map[string]any{"unlocked": true})
}

func (s *Server) resolveSharedFile(r *http.Request, key, fileID string) (db.ShareLinkRecord, db.FileRecord, int, string) {
	link, status, msg := s.resolveActiveShare(r.Context(), key)
	if status != http.StatusOK {
		return db.ShareLinkRecord{}, db.FileRecord{}, status, msg
	}
	if !s.isShareUnlocked(r, link) {
		return link, db.FileRecord{}, http.StatusForbidden, "Password required"
	}

	if link.TargetType == db.ShareTargetFile {
		rec, err := s.db.GetByID(r.Context(), link.TargetID)
		if err != nil || rec.DeletedAt != nil {
			return link, db.FileRecord{}, http.StatusNotFound, "Shared file not found"
		}
		return link, rec, http.StatusOK, ""
	}

	// Folder share: verify fileID is inside shared folder subtree and not explicitly private
	if fileID == "" {
		return link, db.FileRecord{}, http.StatusBadRequest, "file id required"
	}
	rec, err := s.db.GetByID(r.Context(), fileID)
	if err != nil || rec.DeletedAt != nil || rec.FolderID == "" || db.NormalizeVisibility(rec.Visibility) == db.VisibilityPrivate {
		return link, db.FileRecord{}, http.StatusNotFound, "File not found in share"
	}
	inTree, err := s.db.IsFolderShareAccessible(r.Context(), link.TargetID, rec.FolderID)
	if err != nil || !inTree {
		return link, db.FileRecord{}, http.StatusNotFound, "File not found in share"
	}
	return link, rec, http.StatusOK, ""
}

func (s *Server) handlePublicShareDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	key := r.PathValue("key")
	fileID := r.PathValue("fileID")
	link, rec, status, msg := s.resolveSharedFile(r, key, fileID)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}

	// Atomic download limit enforcement:
	// - HEAD never consumes a download.
	// - For limited links (max_downloads > 0), Range requests are disabled so neither accidental range probes
	//   nor crafted `Range: bytes=1-` requests can bypass or double-consume the download quota.
	if r.Method == http.MethodGet {
		if link.MaxDownloads > 0 {
			if r.Header.Get("Range") != "" {
				// Ignore partial range header on limited links and serve full content atomically once.
				r = r.Clone(r.Context())
				r.Header.Del("Range")
			}
			ok, err := s.db.ConsumeShareDownload(r.Context(), link.ID)
			if err != nil {
				jsonError(w, http.StatusInternalServerError, "Failed to update download counter")
				return
			}
			if !ok {
				jsonError(w, http.StatusGone, "Download limit reached or link expired")
				return
			}
		} else if r.Header.Get("Range") == "" {
			_, _ = s.db.ConsumeShareDownload(r.Context(), link.ID)
		}
	}

	forceAttachment := r.URL.Query().Get("download") == "1" || link.MaxDownloads > 0 || storage.IsDangerousInline(rec.MIMEType, rec.Ext)
	mimeToServe := rec.MIMEType
	if rec.IsNote && !forceAttachment {
		mimeToServe = "text/plain; charset=utf-8"
	}
	if storage.IsDangerousInline(mimeToServe, rec.Ext) && !rec.IsNote {
		mimeToServe = "application/octet-stream"
	}

	if link.MaxDownloads > 0 {
		w.Header().Set("Accept-Ranges", "none")
	}
	if rec.StorageType == storage.TypeLocal {
		s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, true)
		return
	}
	if rec.StorageType == storage.TypeOCI && s.getObject() != nil {
		s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, true)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handlePublicShareThumb(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	key := r.PathValue("key")
	fileID := r.PathValue("fileID")
	_, rec, status, msg := s.resolveSharedFile(r, key, fileID)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}
	if rec.ThumbPath == "" {
		http.NotFound(w, r)
		return
	}
	f, err := s.local.OpenThumb(rec.ThumbPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	defer f.Close()
	http.ServeContent(w, r, rec.ThumbPath, time.Time{}, f)
}

func (s *Server) handlePublicShareText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	key := r.PathValue("key")
	fileID := r.PathValue("fileID")
	link, rec, status, msg := s.resolveSharedFile(r, key, fileID)
	if status != http.StatusOK {
		jsonError(w, status, msg)
		return
	}
	if link.MaxDownloads > 0 {
		jsonError(w, http.StatusForbidden, "Inline preview is disabled for download-limited links")
		return
	}
	s.serveFileTextContent(w, r, rec, true)
}
