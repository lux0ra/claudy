package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/db"
)

// resolveFileOwner resolves the authenticated actor and the target file library owner.
// When an admin passes X-Manage-User (or ?as_user= on GET), operations scope to that user's
// library while preserving ownership and recording audit entries. Non-admins are rejected with 403.
func (s *Server) resolveFileOwner(w http.ResponseWriter, r *http.Request) (actor db.UserRecord, target db.UserRecord, managed bool, ok bool) {
	u, _, authOK := s.currentUser(r)
	if !authOK {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return db.UserRecord{}, db.UserRecord{}, false, false
	}
	manageID := strings.TrimSpace(r.Header.Get("X-Manage-User"))
	if manageID == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead || r.URL.Path == "/api/admin/files/zip") {
		manageID = strings.TrimSpace(r.URL.Query().Get("as_user"))
	}
	if manageID == "" || manageID == u.ID {
		return u, u, false, true
	}
	if u.Role != db.RoleAdmin {
		jsonError(w, http.StatusForbidden, "Admin role required to manage another user's files")
		return db.UserRecord{}, db.UserRecord{}, false, false
	}
	targetUser, err := s.db.GetUserByID(r.Context(), manageID)
	if err != nil {
		jsonError(w, http.StatusNotFound, "Managed user not found")
		return db.UserRecord{}, db.UserRecord{}, false, false
	}
	return u, targetUser, true, true
}

// rejectManagedUpload enforces the rule that admins cannot upload new files on behalf of another user.
func (s *Server) rejectManagedUpload(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("X-Manage-User")) != "" || strings.TrimSpace(r.URL.Query().Get("as_user")) != "" {
		jsonError(w, http.StatusForbidden, "Uploading files on behalf of another user is not allowed")
		return true
	}
	return false
}

// logManagedAction writes a compact audit record whenever an admin acts on another user's library.
// Never records file contents, passwords, tokens, or secret share links.
func (s *Server) logManagedAction(ctx context.Context, actor, target db.UserRecord, managed bool, action, objectType, objectID, result string) {
	if !managed {
		return
	}
	_ = s.db.InsertAdminAuditLog(ctx, db.AdminAuditEntry{
		AdminID:        actor.ID,
		AdminUsername:  actor.Username,
		TargetUserID:   target.ID,
		TargetUsername: target.Username,
		Action:         action,
		ObjectType:     objectType,
		ObjectID:       objectID,
		Result:         result,
		CreatedAt:      time.Now().UTC(),
	})
}

// effectiveTrashSettings combines the instance-wide Trash policy with the owner's personal preference.
func (s *Server) effectiveTrashSettings(ctx context.Context, ownerID string) db.TrashSettings {
	global := s.db.GetTrashSettings(ctx)
	if !global.Enabled {
		global.Enabled = false
		return global
	}
	pref, err := s.db.GetUserTrashPref(ctx, ownerID)
	if err != nil {
		return global
	}
	eff := global
	if pref.Enabled != nil {
		eff.Enabled = *pref.Enabled
	}
	if pref.RetentionDays != nil && *pref.RetentionDays >= 1 {
		days := *pref.RetentionDays
		if days > global.MaxRetentionDays {
			days = global.MaxRetentionDays
		}
		eff.RetentionDays = days
	}
	return eff
}

func (s *Server) handleAccountGetTrash(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	global := s.db.GetTrashSettings(r.Context())
	pref, err := s.db.GetUserTrashPref(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to load trash preference")
		return
	}
	eff := s.effectiveTrashSettings(r.Context(), u.ID)
	jsonReply(w, http.StatusOK, map[string]any{
		"global_enabled":        global.Enabled,
		"default_retention_days": global.RetentionDays,
		"max_retention_days":    global.MaxRetentionDays,
		"enabled":               eff.Enabled,
		"retention_days":        eff.RetentionDays,
		"custom_enabled":        pref.Enabled,
		"custom_retention_days": pref.RetentionDays,
	})
}

func (s *Server) handleAccountUpdateTrash(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	global := s.db.GetTrashSettings(r.Context())
	if !global.Enabled {
		jsonError(w, http.StatusForbidden, "Trash is disabled by server policy")
		return
	}
	var body struct {
		Enabled       *bool `json:"enabled"`
		RetentionDays *int  `json:"retention_days"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	pref, _ := s.db.GetUserTrashPref(r.Context(), u.ID)
	if body.Enabled != nil {
		v := *body.Enabled
		pref.Enabled = &v
	}
	if body.RetentionDays != nil {
		days := *body.RetentionDays
		if days < 1 {
			days = 1
		}
		if days > global.MaxRetentionDays {
			jsonError(w, http.StatusBadRequest, "Retention exceeds server policy maximum")
			return
		}
		pref.RetentionDays = &days
	}
	if err := s.db.SetUserTrashPref(r.Context(), u.ID, pref); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to save trash preference")
		return
	}
	s.handleAccountGetTrash(w, r)
}

func (s *Server) handleAdminAnalyticsUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	q := r.URL.Query().Get("q")
	sortBy := r.URL.Query().Get("sort")
	dir := r.URL.Query().Get("dir")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 {
		limit = 25
	}
	summary, users, total, err := s.db.ListUsersAnalytics(r.Context(), q, sortBy, dir, limit, offset)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to query user analytics")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"summary": summary,
		"users":   users,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}

func (s *Server) toDetailedUserAnalyticsPayload(ctx context.Context, ownerID string) (map[string]any, error) {
	det, err := s.db.GetDetailedUserAnalytics(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	topDTOs := make([]fileDTO, 0, len(det.TopFiles))
	for _, f := range det.TopFiles {
		topDTOs = append(topDTOs, s.toDTO(f))
	}
	return map[string]any{
		"user_id":               det.UserID,
		"username":              det.Username,
		"role":                  det.Role,
		"disabled":              det.Disabled,
		"storage_used_bytes":    det.StorageUsedBytes,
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
	}, nil
}

func (s *Server) handleAdminAnalyticsUserDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		jsonError(w, http.StatusBadRequest, "Missing user id")
		return
	}
	payload, err := s.toDetailedUserAnalyticsPayload(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "User not found")
		return
	}
	jsonReply(w, http.StatusOK, payload)
}

func (s *Server) handleAdminListAuditLog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	targetID := r.URL.Query().Get("target_user_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 {
		limit = 30
	}
	entries, total, err := s.db.ListAdminAuditLog(r.Context(), targetID, limit, offset)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to load audit log")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"entries": entries,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}
