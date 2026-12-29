package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
)

var (
	usernameRe       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,31}$`)
	errQuotaExceeded = errors.New("storage quota exceeded")
)

func (s *Server) userLookup(ctx context.Context) func(string) (string, bool) {
	return func(userID string) (string, bool) {
		u, err := s.db.GetUserByID(ctx, userID)
		if err != nil || u.Disabled {
			return "", false
		}
		// When multi-user mode is disabled, non-admin sessions are rejected without deleting their data.
		if u.Role != db.RoleAdmin && !s.db.GetMultiUserSettings(ctx).Enabled {
			return "", false
		}
		return u.SessionEpoch, true
	}
}

func (s *Server) currentUser(r *http.Request) (db.UserRecord, string, bool) {
	if s.auth == nil {
		return db.UserRecord{ID: db.DefaultAdminID, Username: "admin", Role: db.RoleAdmin}, "", true
	}
	userID, csrf, ok := s.auth.ValidateUserSession(r, s.userLookup(r.Context()))
	if !ok {
		return db.UserRecord{}, "", false
	}
	u, err := s.db.GetUserByID(r.Context(), userID)
	if err != nil || u.Disabled {
		return db.UserRecord{}, "", false
	}
	if u.Role != db.RoleAdmin && !s.db.GetMultiUserSettings(r.Context()).Enabled {
		return db.UserRecord{}, "", false
	}
	return u, csrf, true
}

func (s *Server) mustUser(w http.ResponseWriter, r *http.Request, needCSRF bool) (db.UserRecord, bool) {
	if needCSRF {
		if !s.isSameOrigin(r) {
			jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
			return db.UserRecord{}, false
		}
		userID, ok := s.auth.ValidateUserCSRF(r, s.userLookup(r.Context()))
		if !ok {
			if _, _, sessOK := s.currentUser(r); sessOK {
				jsonError(w, http.StatusForbidden, "Invalid CSRF token")
			} else {
				jsonError(w, http.StatusUnauthorized, "Unauthorized")
			}
			return db.UserRecord{}, false
		}
		u, err := s.db.GetUserByID(r.Context(), userID)
		if err != nil || u.Disabled {
			jsonError(w, http.StatusUnauthorized, "Unauthorized")
			return db.UserRecord{}, false
		}
		return u, true
	}
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return db.UserRecord{}, false
	}
	return u, true
}

func (s *Server) mustAdmin(w http.ResponseWriter, r *http.Request, needCSRF bool) (db.UserRecord, bool) {
	u, ok := s.mustUser(w, r, needCSRF)
	if !ok {
		return db.UserRecord{}, false
	}
	if u.Role != db.RoleAdmin {
		jsonError(w, http.StatusForbidden, "Admin privileges required")
		return db.UserRecord{}, false
	}
	return u, true
}

func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, ok := s.mustUser(w, r, false); !ok {
			return
		}
		next(w, r)
	}
}

func (s *Server) requireUserCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, ok := s.mustUser(w, r, true); !ok {
			return
		}
		next(w, r)
	}
}

func normalizeOwnerID(ownerID string) string {
	if ownerID == "" {
		return db.DefaultAdminID
	}
	return ownerID
}

// canAccessFolder checks whether userID owns folderID or has shared folder access (view or edit).
func (s *Server) canAccessFolder(ctx context.Context, userID, folderID string, needEdit bool) (db.FolderRecord, string, bool) {
	f, err := s.db.GetFolder(ctx, folderID)
	if err != nil {
		return db.FolderRecord{}, "", false
	}
	if normalizeOwnerID(f.OwnerID) == userID {
		return f, "owner", true
	}
	if f.DeletedAt != nil || !s.db.GetMultiUserSettings(ctx).Enabled {
		return db.FolderRecord{}, "", false
	}
	perm, err := s.db.GetFolderSharePermission(ctx, folderID, userID)
	if err != nil || perm == "" {
		return db.FolderRecord{}, "", false
	}
	if needEdit && perm != db.PermEdit {
		return db.FolderRecord{}, "", false
	}
	return f, perm, true
}

// canAccessFile checks whether userID owns rec or has shared folder access to rec's parent folder.
func (s *Server) canAccessFile(ctx context.Context, userID string, rec db.FileRecord, needEdit bool) bool {
	if normalizeOwnerID(rec.OwnerID) == userID {
		return true
	}
	if rec.DeletedAt != nil || rec.FolderID == "" {
		return false
	}
	_, _, ok := s.canAccessFolder(ctx, userID, rec.FolderID, needEdit)
	return ok
}

// canAccessPrivateFileRequest checks if the current authenticated session may view a private file.
func (s *Server) canAccessPrivateFileRequest(r *http.Request, rec db.FileRecord) bool {
	u, _, ok := s.currentUser(r)
	if !ok {
		return false
	}
	if s.canAccessFile(r.Context(), u.ID, rec, false) {
		return true
	}
	// Explicit admin management access via ?as_user= or X-Manage-User (never converts private file to public).
	if u.Role == db.RoleAdmin {
		manageID := strings.TrimSpace(r.Header.Get("X-Manage-User"))
		if manageID == "" {
			manageID = strings.TrimSpace(r.URL.Query().Get("as_user"))
		}
		if manageID != "" && manageID == normalizeOwnerID(rec.OwnerID) {
			if target, err := s.db.GetUserByID(r.Context(), manageID); err == nil {
				s.logManagedAction(r.Context(), u, target, true, "view_file", "file", rec.ID, "ok")
			}
			return true
		}
	}
	return false
}

// resolveUploadAuth resolves upload credentials (session cookie, global UPLOAD_TOKEN, or scoped API token)
// and returns the owner user ID and an owner hash used to bind resumable sessions.
func (s *Server) resolveUploadAuth(r *http.Request) (ownerID string, ownerHash string, ok bool) {
	// 1. Session cookie (requires CSRF on mutating requests)
	if u, _, sessOK := s.currentUser(r); sessOK {
		if r.Method != http.MethodHead && r.Method != http.MethodGet {
			if _, csrfOK := s.auth.ValidateUserCSRF(r, s.userLookup(r.Context())); !csrfOK {
				return "", "", false
			}
		}
		return u.ID, "user:" + u.ID, true
	}

	// 2. X-Upload-Token or Authorization: Bearer
	raw := strings.TrimSpace(r.Header.Get("X-Upload-Token"))
	if raw == "" {
		if ah := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(ah), "bearer ") {
			raw = strings.TrimSpace(ah[7:])
		}
	}
	if raw == "" {
		return "", "", false
	}

	// 2a. Legacy global UPLOAD_TOKEN always maps to the initial admin
	if s.auth.CheckUploadToken(raw) {
		return db.DefaultAdminID, "tok:" + auth.HashToken(raw), true
	}

	// 2b. Scoped DB API token bound to its owner
	hash := auth.HashToken(raw)
	tok, err := s.db.FindAPITokenByHash(r.Context(), hash)
	if err != nil || tok.Revoked {
		return "", "", false
	}
	if tok.ExpiresAt != nil && time.Now().UTC().After(*tok.ExpiresAt) {
		return "", "", false
	}
	if !strings.Contains(","+tok.Scopes+",", ",upload,") && tok.Scopes != "all" {
		return "", "", false
	}
	owner := normalizeOwnerID(tok.OwnerID)
	u, err := s.db.GetUserByID(r.Context(), owner)
	if err != nil || u.Disabled {
		return "", "", false
	}
	if u.Role != db.RoleAdmin && !s.db.GetMultiUserSettings(r.Context()).Enabled {
		return "", "", false
	}
	go s.db.TouchAPIToken(context.Background(), tok.ID)
	return u.ID, "tok:" + hash, true
}

// reserveUserQuota atomically checks and reserves addBytes against ownerID's storage quota.
// Returns an idempotent release function that MUST be called when the upload finishes or fails.
func (s *Server) lockOwnerQuota(ownerID string) func() {
	s.quotaMu.Lock()
	if s.ownerQuotaMu == nil {
		s.ownerQuotaMu = make(map[string]*sync.Mutex)
	}
	mu := s.ownerQuotaMu[ownerID]
	if mu == nil {
		mu = &sync.Mutex{}
		s.ownerQuotaMu[ownerID] = mu
	}
	s.quotaMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *Server) reserveUserQuota(ctx context.Context, ownerID string, addBytes int64) (func(), error) {
	if addBytes < 0 {
		addBytes = 0
	}
	u, err := s.db.GetUserByID(ctx, normalizeOwnerID(ownerID))
	if err != nil {
		return func() {}, nil
	}
	if u.QuotaBytes <= 0 {
		return func() {}, nil
	}
	// Serialize quota checks per owner rather than globally so concurrent uploads by different users do not contend.
	unlock := s.lockOwnerQuota(u.ID)
	defer unlock()
	used, err := s.db.GetUserQuotaUsedBytes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	s.quotaMu.Lock()
	if s.reservedQuota == nil {
		s.reservedQuota = make(map[string]int64)
	}
	reserved := s.reservedQuota[u.ID]
	if used+reserved+addBytes > u.QuotaBytes {
		s.quotaMu.Unlock()
		return nil, errQuotaExceeded
	}
	s.reservedQuota[u.ID] = reserved + addBytes
	s.quotaMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.quotaMu.Lock()
			s.reservedQuota[u.ID] -= addBytes
			if s.reservedQuota[u.ID] <= 0 {
				delete(s.reservedQuota, u.ID)
			}
			s.quotaMu.Unlock()
		})
	}, nil
}

// remainingUserQuota returns the remaining bytes allowed for ownerID before hitting quota.
// Returns (0, false, nil) when the user has unlimited quota.
func (s *Server) remainingUserQuota(ctx context.Context, ownerID string) (remaining int64, limited bool, err error) {
	u, err := s.db.GetUserByID(ctx, normalizeOwnerID(ownerID))
	if err != nil || u.QuotaBytes <= 0 {
		return 0, false, nil
	}
	used, err := s.db.GetUserQuotaUsedBytes(ctx, u.ID)
	if err != nil {
		return 0, true, err
	}
	s.quotaMu.Lock()
	reserved := s.reservedQuota[u.ID]
	s.quotaMu.Unlock()
	rem := u.QuotaBytes - used - reserved
	if rem < 0 {
		rem = 0
	}
	return rem, true, nil
}

// --- Public Auth / Registration / Account Handlers ---

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.isSameOrigin(r) {
		jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many attempts. Try again later.")
		return
	}
	mu := s.db.GetMultiUserSettings(r.Context())
	if !mu.Enabled || mu.RegistrationMode == "closed" {
		jsonError(w, http.StatusForbidden, "Registration is disabled")
		return
	}

	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		InviteCode string `json:"invite_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	username := strings.TrimSpace(body.Username)
	if !usernameRe.MatchString(username) {
		jsonError(w, http.StatusBadRequest, "Username must be 2-32 chars (letters, digits, ., _, -)")
		return
	}
	if len(body.Password) < 8 || len(body.Password) > 1024 {
		jsonError(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}

	hash, err := s.auth.HashPasswordContext(r.Context(), body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			jsonError(w, http.StatusServiceUnavailable, "Server busy, please retry in a moment")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	var created db.UserRecord
	if mu.RegistrationMode == "invite" || strings.TrimSpace(body.InviteCode) != "" {
		if strings.TrimSpace(body.InviteCode) == "" {
			jsonError(w, http.StatusBadRequest, "Invite code is required")
			return
		}
		created, err = s.db.ConsumeInviteAndCreateUser(r.Context(), body.InviteCode, db.UserRecord{
			Username:     username,
			PasswordHash: hash,
		})
	} else {
		created, err = s.db.CreateUser(r.Context(), db.UserRecord{
			Username:     username,
			PasswordHash: hash,
			Role:         db.RoleUser,
			QuotaBytes:   mu.DefaultUserQuotaBytes,
		})
	}
	if err != nil {
		switch {
		case errors.Is(err, db.ErrUsernameTaken):
			jsonError(w, http.StatusConflict, "Username is already taken")
		case errors.Is(err, db.ErrInviteInvalid):
			jsonError(w, http.StatusBadRequest, "Invite code is invalid, expired, or already used")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to create account")
		}
		return
	}

	csrf, err := s.auth.IssueUserSession(w, created.ID, created.SessionEpoch)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Session error")
		return
	}
	s.logger.Info("user registered", "user_id", created.ID, "username", created.Username, "role", created.Role)
	jsonReply(w, http.StatusCreated, map[string]any{
		"authenticated": true,
		"csrf_token":    csrf,
		"user": map[string]any{
			"id":          created.ID,
			"username":    created.Username,
			"role":        created.Role,
			"quota_bytes": created.QuotaBytes,
		},
	})
}

func (s *Server) handleAccountChangePassword(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if len(body.NewPassword) < 8 || len(body.NewPassword) > 1024 {
		jsonError(w, http.StatusBadRequest, "New password must be at least 8 characters")
		return
	}

	var matched bool
	var err error
	if u.PasswordHash != "" {
		matched, _, err = s.auth.VerifyPasswordHashContext(r.Context(), u.PasswordHash, body.CurrentPassword)
	} else if u.ID == db.DefaultAdminID {
		matched, _, err = s.auth.CheckAdminPasswordContext(r.Context(), body.CurrentPassword)
	}
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			jsonError(w, http.StatusServiceUnavailable, "Server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Verification error")
		return
	}
	if !matched {
		jsonError(w, http.StatusUnauthorized, "Current password is incorrect")
		return
	}

	newHash, err := s.auth.HashPasswordContext(r.Context(), body.NewPassword)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}
	newEpoch, err := s.db.UpdateUserPassword(r.Context(), u.ID, newHash)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to update password")
		return
	}
	// Keep legacy default admin auth manager in sync when admin changes password.
	if u.ID == db.DefaultAdminID {
		s.auth.UpdatePasswordHash(newHash)
	}

	csrf, err := s.auth.IssueUserSession(w, u.ID, newEpoch)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Session error")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"updated": true, "csrf_token": csrf})
}

// --- Admin Multi-user Settings, Users & Invites ---

func (s *Server) handleAdminGetMultiUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	jsonReply(w, http.StatusOK, s.db.GetMultiUserSettings(r.Context()))
}

func (s *Server) handleAdminUpdateMultiUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, true); !ok {
		return
	}
	var body db.MultiUserSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if body.RegistrationMode != "closed" && body.RegistrationMode != "invite" && body.RegistrationMode != "open" {
		jsonError(w, http.StatusBadRequest, "registration_mode must be closed, invite, or open")
		return
	}
	if body.DefaultUserQuotaBytes < 0 {
		jsonError(w, http.StatusBadRequest, "default_user_quota_bytes must be >= 0")
		return
	}
	if err := s.db.SaveMultiUserSettings(r.Context(), body); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to save multi-user settings")
		return
	}
	jsonReply(w, http.StatusOK, s.db.GetMultiUserSettings(r.Context()))
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limitStr := r.URL.Query().Get("limit")
	offsetStr := r.URL.Query().Get("offset")
	if q != "" || limitStr != "" || offsetStr != "" {
		limit, _ := strconv.Atoi(limitStr)
		offset, _ := strconv.Atoi(offsetStr)
		if limit <= 0 {
			limit = 50
		}
		users, total, err := s.db.ListUsersPaged(r.Context(), q, limit, offset)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to list users")
			return
		}
		jsonReply(w, http.StatusOK, map[string]any{"users": users, "total": total, "limit": limit, "offset": offset})
		return
	}
	users, err := s.db.ListUsers(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list users")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"users": users, "total": len(users)})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, true); !ok {
		return
	}
	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		Role       string `json:"role"`
		QuotaBytes int64  `json:"quota_bytes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	username := strings.TrimSpace(body.Username)
	if !usernameRe.MatchString(username) {
		jsonError(w, http.StatusBadRequest, "Username must be 2-32 chars (letters, digits, ., _, -)")
		return
	}
	if len(body.Password) < 8 || len(body.Password) > 1024 {
		jsonError(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}
	role := body.Role
	if role == "" {
		role = db.RoleUser
	}
	if role != db.RoleAdmin && role != db.RoleUser {
		jsonError(w, http.StatusBadRequest, "Role must be admin or user")
		return
	}
	if body.QuotaBytes < 0 {
		jsonError(w, http.StatusBadRequest, "quota_bytes must be >= 0")
		return
	}

	hash, err := s.auth.HashPasswordContext(r.Context(), body.Password)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}
	u, err := s.db.CreateUser(r.Context(), db.UserRecord{
		Username:     username,
		PasswordHash: hash,
		Role:         role,
		QuotaBytes:   body.QuotaBytes,
	})
	if err != nil {
		if errors.Is(err, db.ErrUsernameTaken) {
			jsonError(w, http.StatusConflict, "Username already exists")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to create user")
		return
	}
	jsonReply(w, http.StatusCreated, u)
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := s.mustAdmin(w, r, true)
	if !ok {
		return
	}
	targetID := r.PathValue("id")
	var body struct {
		Role       *string `json:"role"`
		QuotaBytes *int64  `json:"quota_bytes"`
		Disabled   *bool   `json:"disabled"`
		Password   *string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if body.Disabled != nil && *body.Disabled && targetID == adminUser.ID {
		jsonError(w, http.StatusBadRequest, "Cannot disable your own account")
		return
	}
	if body.Role != nil && *body.Role != db.RoleAdmin && *body.Role != db.RoleUser {
		jsonError(w, http.StatusBadRequest, "Role must be admin or user")
		return
	}
	if body.QuotaBytes != nil && *body.QuotaBytes < 0 {
		jsonError(w, http.StatusBadRequest, "quota_bytes must be >= 0")
		return
	}
	if body.Password != nil && (len(*body.Password) < 8 || len(*body.Password) > 1024) {
		jsonError(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}

	u, err := s.db.UpdateUser(r.Context(), targetID, body.Role, body.QuotaBytes, body.Disabled)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			jsonError(w, http.StatusNotFound, "User not found")
		case errors.Is(err, db.ErrLastAdmin):
			jsonError(w, http.StatusBadRequest, err.Error())
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to update user")
		}
		return
	}

	if body.Password != nil {
		hash, err := s.auth.HashPasswordContext(r.Context(), *body.Password)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to hash password")
			return
		}
		if _, err := s.db.UpdateUserPassword(r.Context(), targetID, hash); err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to reset password")
			return
		}
		if targetID == db.DefaultAdminID {
			s.auth.UpdatePasswordHash(hash)
		}
	}
	jsonReply(w, http.StatusOK, u)
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := s.mustAdmin(w, r, true)
	if !ok {
		return
	}
	targetID := r.PathValue("id")
	if targetID == adminUser.ID {
		jsonError(w, http.StatusBadRequest, "Cannot delete your own account")
		return
	}
	target, err := s.db.GetUserByID(r.Context(), targetID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "User not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	// Pre-check last-admin guard via disabling first (immediately revokes sessions & tokens too).
	disable := true
	if _, err := s.db.UpdateUser(r.Context(), target.ID, nil, nil, &disable); err != nil {
		if errors.Is(err, db.ErrLastAdmin) {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to disable user before deletion")
		return
	}

	// Clean up in-flight upload sessions & temp files.
	if sessions, err := s.db.ListUserUploadSessions(r.Context(), target.ID); err == nil {
		for _, sess := range sessions {
			if sess.TempPath != "" {
				_ = os.Remove(sess.TempPath)
			}
			_ = s.db.DeleteUploadSession(r.Context(), sess.ID)
		}
	}

	// Safely purge all user files respecting deduplication ref counts.
	fileIDs, err := s.db.ListUserFileIDs(r.Context(), target.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list user files")
		return
	}
	for i := 0; i < len(fileIDs); i += 100 {
		end := min(i+100, len(fileIDs))
		if recs, err := s.db.GetByIDs(r.Context(), fileIDs[i:end]); err == nil {
			for _, rec := range recs {
				_, _, _ = s.deleteFileRecordAndBlob(r, rec)
			}
		}
	}

	if err := s.db.DeleteUserAccount(r.Context(), target.ID); err != nil {
		if errors.Is(err, db.ErrLastAdmin) {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to delete user account")
		return
	}
	s.logger.Info("user deleted by admin", "user_id", target.ID, "username", target.Username, "files_purged", len(fileIDs))
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "files_purged": len(fileIDs)})
}

func (s *Server) handleAdminListInvites(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, false); !ok {
		return
	}
	invites, err := s.db.ListInvites(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list invites")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"invites": invites})
}

func (s *Server) handleAdminCreateInvite(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := s.mustAdmin(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Role         string `json:"role"`
		QuotaBytes   int64  `json:"quota_bytes"`
		ExpiresHours int    `json:"expires_hours"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	}
	role := body.Role
	if role == "" {
		role = db.RoleUser
	}
	if role != db.RoleAdmin && role != db.RoleUser {
		jsonError(w, http.StatusBadRequest, "Role must be admin or user")
		return
	}
	if body.QuotaBytes < 0 {
		jsonError(w, http.StatusBadRequest, "quota_bytes must be >= 0")
		return
	}
	var exp *time.Time
	if body.ExpiresHours > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresHours) * time.Hour)
		exp = &t
	}
	inv, err := s.db.CreateInvite(r.Context(), db.InviteRecord{
		Role:       role,
		QuotaBytes: body.QuotaBytes,
		CreatedBy:  adminUser.ID,
		ExpiresAt:  exp,
	})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to create invite")
		return
	}
	jsonReply(w, http.StatusCreated, inv)
}

func (s *Server) handleAdminDeleteInvite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mustAdmin(w, r, true); !ok {
		return
	}
	if err := s.db.DeleteInvite(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Invite not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to delete invite")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Folder Sharing (User-to-User) ---

func (s *Server) handleAdminListFolderShares(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, false)
	if !ok {
		return
	}
	folderID := r.PathValue("id")
	f, err := s.db.GetActiveFolder(r.Context(), folderID)
	if err != nil || normalizeOwnerID(f.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	shares, err := s.db.ListFolderShares(r.Context(), folderID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list folder shares")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"shares": shares})
}

func (s *Server) handleAdminUpsertFolderShare(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	if !s.db.GetMultiUserSettings(r.Context()).Enabled {
		jsonError(w, http.StatusBadRequest, "Multi-user mode is disabled")
		return
	}
	folderID := r.PathValue("id")
	f, err := s.db.GetActiveFolder(r.Context(), folderID)
	if err != nil || normalizeOwnerID(f.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	var body struct {
		Username   string `json:"username"`
		Permission string `json:"permission"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	perm := body.Permission
	if perm == "" {
		perm = db.PermView
	}
	if perm != db.PermView && perm != db.PermEdit {
		jsonError(w, http.StatusBadRequest, "Permission must be view or edit")
		return
	}
	target, err := s.db.GetUserByUsername(r.Context(), body.Username)
	if err != nil || target.Disabled {
		jsonError(w, http.StatusNotFound, "User not found")
		return
	}
	if target.ID == u.ID {
		jsonError(w, http.StatusBadRequest, "Cannot share a folder with yourself")
		return
	}
	if err := s.db.UpsertFolderShare(r.Context(), db.FolderShareRecord{
		FolderID:   folderID,
		UserID:     target.ID,
		Permission: perm,
		GrantedBy:  u.ID,
	}); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to share folder")
		return
	}
	shares, _ := s.db.ListFolderShares(r.Context(), folderID)
	jsonReply(w, http.StatusOK, map[string]any{"shares": shares})
}

func (s *Server) handleAdminDeleteFolderShare(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	folderID := r.PathValue("id")
	targetUserID := r.PathValue("userId")
	f, err := s.db.GetActiveFolder(r.Context(), folderID)
	if err != nil || normalizeOwnerID(f.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	if err := s.db.DeleteFolderShare(r.Context(), folderID, targetUserID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Share not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to revoke folder share")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleAdminListSharedFolders(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, false)
	if !ok {
		return
	}
	if !s.db.GetMultiUserSettings(r.Context()).Enabled {
		jsonReply(w, http.StatusOK, map[string]any{"folders": []db.FolderShareRecord{}})
		return
	}
	shares, err := s.db.ListSharedFoldersForUser(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list shared folders")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"folders": shares})
}
