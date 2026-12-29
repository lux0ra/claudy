package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultAdminID = "admin"
	RoleAdmin      = "admin"
	RoleUser       = "user"
	PermView       = "view"
	PermEdit       = "edit"
)

var (
	ErrUsernameTaken = errors.New("username already exists")
	ErrLastAdmin     = errors.New("cannot disable, demote, or delete the last active admin")
	ErrInviteInvalid = errors.New("invite code is invalid, expired, or already used")
)

type UserRecord struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	QuotaBytes   int64     `json:"quota_bytes"`
	Disabled     bool      `json:"disabled"`
	SessionEpoch string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Populated in ListUsers / profile views:
	UsedBytes int64 `json:"used_bytes,omitempty"`
	FileCount int64 `json:"file_count,omitempty"`
}

type InviteRecord struct {
	ID         string     `json:"id"`
	Code       string     `json:"code"`
	Role       string     `json:"role"`
	QuotaBytes int64      `json:"quota_bytes"`
	CreatedBy  string     `json:"created_by"`
	UsedBy     string     `json:"used_by,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	UsedAt     *time.Time `json:"used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type FolderShareRecord struct {
	FolderID   string    `json:"folder_id"`
	FolderName string    `json:"folder_name,omitempty"`
	UserID     string    `json:"user_id"`
	Username   string    `json:"username,omitempty"`
	OwnerID    string    `json:"owner_id,omitempty"`
	OwnerName  string    `json:"owner_name,omitempty"`
	Permission string    `json:"permission"` // "view" | "edit"
	GrantedBy  string    `json:"granted_by"`
	CreatedAt  time.Time `json:"created_at"`
	FileCount  int64     `json:"file_count,omitempty"`
}

type MultiUserSettings struct {
	Enabled               bool   `json:"enabled"`
	RegistrationMode      string `json:"registration_mode"` // "closed" | "invite" | "open"
	DefaultUserQuotaBytes int64  `json:"default_user_quota_bytes"`
}

func randomHex16() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// GetMultiUserSettings reads multi-user configuration from SQLite settings.
func (d *DB) GetMultiUserSettings(ctx context.Context) MultiUserSettings {
	out := MultiUserSettings{
		Enabled:          false,
		RegistrationMode: "closed",
	}
	if v, ok, err := d.GetSetting(ctx, "multi_user_enabled"); err == nil && ok {
		out.Enabled = v == "true" || v == "1"
	}
	if v, ok, err := d.GetSetting(ctx, "registration_mode"); err == nil && ok {
		switch v {
		case "closed", "invite", "open":
			out.RegistrationMode = v
		}
	}
	if v, ok, err := d.GetSetting(ctx, "default_user_quota_bytes"); err == nil && ok {
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n >= 0 {
			out.DefaultUserQuotaBytes = n
		}
	}
	return out
}

func (d *DB) SaveMultiUserSettings(ctx context.Context, s MultiUserSettings) error {
	mode := s.RegistrationMode
	if mode != "closed" && mode != "invite" && mode != "open" {
		mode = "closed"
	}
	if s.DefaultUserQuotaBytes < 0 {
		s.DefaultUserQuotaBytes = 0
	}
	enabledStr := "false"
	if s.Enabled {
		enabledStr = "true"
	}
	return d.SaveSettings(ctx, map[string]string{
		"multi_user_enabled":       enabledStr,
		"registration_mode":        mode,
		"default_user_quota_bytes": fmt.Sprintf("%d", s.DefaultUserQuotaBytes),
	}, nil)
}

// EnsureDefaultAdmin guarantees the initial admin row exists and keeps its password hash in sync.
func (d *DB) EnsureDefaultAdmin(ctx context.Context, passwordHash string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.sql.ExecContext(ctx, `
INSERT OR IGNORE INTO users (id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at)
VALUES (?, 'admin', ?, 'admin', 0, 0, ?, ?, ?)`,
		DefaultAdminID, passwordHash, randomHex16(), now, now)
	if err != nil {
		return err
	}
	if passwordHash != "" {
		_, err = d.sql.ExecContext(ctx, `
UPDATE users SET password_hash = ?, updated_at = ?
WHERE id = ? AND password_hash = ''`, passwordHash, now, DefaultAdminID)
	}
	return err
}

// SyncDefaultAdminPasswordHash updates the default admin user's password hash when changed via env/setup.
func (d *DB) SyncDefaultAdminPasswordHash(ctx context.Context, passwordHash string) error {
	if passwordHash == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.sql.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, passwordHash, now, DefaultAdminID)
	return err
}

func scanUserRow(row interface{ Scan(...any) error }) (UserRecord, error) {
	var u UserRecord
	var disabled int
	var created, updated string
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.QuotaBytes, &disabled, &u.SessionEpoch, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserRecord{}, ErrNotFound
		}
		return UserRecord{}, err
	}
	u.Disabled = disabled != 0
	u.CreatedAt, _ = parseRFC3339Fast(created)
	u.UpdatedAt, _ = parseRFC3339Fast(updated)
	return u, nil
}

func (d *DB) GetUserByID(ctx context.Context, id string) (UserRecord, error) {
	row := d.readSQL.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at
FROM users WHERE id = ?`, id)
	return scanUserRow(row)
}

func (d *DB) GetUserByUsername(ctx context.Context, username string) (UserRecord, error) {
	row := d.readSQL.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at
FROM users WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(username))
	return scanUserRow(row)
}

// ListUsers returns all users with their logical storage usage (active + trashed) and active file counts in a single query.
func (d *DB) ListUsers(ctx context.Context) ([]UserRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT u.id, u.username, u.password_hash, u.role, u.quota_bytes, u.disabled, u.session_epoch, u.created_at, u.updated_at,
       COALESCE(f.used_bytes, 0), COALESCE(f.file_count, 0)
FROM users u
LEFT JOIN (
	SELECT owner_id,
	       COALESCE(SUM(size), 0) AS used_bytes,
	       COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END), 0) AS file_count
	FROM files
	GROUP BY owner_id
) f ON f.owner_id = u.id
ORDER BY CASE WHEN u.role = 'admin' THEN 0 ELSE 1 END, u.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UserRecord, 0)
	for rows.Next() {
		var u UserRecord
		var disabled int
		var created, updated string
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.QuotaBytes, &disabled, &u.SessionEpoch, &created, &updated, &u.UsedBytes, &u.FileCount); err != nil {
			return nil, err
		}
		u.Disabled = disabled != 0
		u.CreatedAt, _ = parseRFC3339Fast(created)
		u.UpdatedAt, _ = parseRFC3339Fast(updated)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (d *DB) CreateUser(ctx context.Context, u UserRecord) (UserRecord, error) {
	now := time.Now().UTC()
	if u.ID == "" {
		u.ID = "u_" + randomHex16()[:16]
	}
	if u.Role != RoleAdmin && u.Role != RoleUser {
		u.Role = RoleUser
	}
	if u.SessionEpoch == "" {
		u.SessionEpoch = randomHex16()
	}
	u.Username = strings.TrimSpace(u.Username)
	u.CreatedAt = now
	u.UpdatedAt = now
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO users (id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.QuotaBytes, boolToInt(u.Disabled),
		u.SessionEpoch, now.Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return UserRecord{}, ErrUsernameTaken
		}
		return UserRecord{}, err
	}
	return u, nil
}

// UpdateUser updates role, quota_bytes, and disabled status atomically.
// Prevents disabling or demoting the last active admin; revokes sessions and API tokens when disabled.
func (d *DB) UpdateUser(ctx context.Context, id string, role *string, quotaBytes *int64, disabled *bool) (UserRecord, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return UserRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	cur, err := scanUserRow(tx.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at
FROM users WHERE id = ?`, id))
	if err != nil {
		return UserRecord{}, err
	}

	nextRole := cur.Role
	if role != nil && (*role == RoleAdmin || *role == RoleUser) {
		nextRole = *role
	}
	nextQuota := cur.QuotaBytes
	if quotaBytes != nil && *quotaBytes >= 0 {
		nextQuota = *quotaBytes
	}
	nextDisabled := cur.Disabled
	if disabled != nil {
		nextDisabled = *disabled
	}

	// Guard against removing the last active admin.
	if cur.Role == RoleAdmin && !cur.Disabled && (nextRole != RoleAdmin || nextDisabled) {
		var activeAdmins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, id).Scan(&activeAdmins); err != nil {
			return UserRecord{}, err
		}
		if activeAdmins == 0 {
			return UserRecord{}, ErrLastAdmin
		}
	}

	nextEpoch := cur.SessionEpoch
	if nextDisabled && !cur.Disabled {
		nextEpoch = randomHex16()
		if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET revoked = 1 WHERE owner_id = ?`, id); err != nil {
			return UserRecord{}, err
		}
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE users SET role = ?, quota_bytes = ?, disabled = ?, session_epoch = ?, updated_at = ?
WHERE id = ?`, nextRole, nextQuota, boolToInt(nextDisabled), nextEpoch, now.Format(time.RFC3339), id); err != nil {
		return UserRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return UserRecord{}, err
	}
	cur.Role = nextRole
	cur.QuotaBytes = nextQuota
	cur.Disabled = nextDisabled
	cur.SessionEpoch = nextEpoch
	cur.UpdatedAt = now
	return cur, nil
}

// UpdateUserPassword sets a new Argon2id hash and rotates session_epoch so old sessions are immediately invalidated.
func (d *DB) UpdateUserPassword(ctx context.Context, id, newHash string) (string, error) {
	newEpoch := randomHex16()
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
UPDATE users SET password_hash = ?, session_epoch = ?, updated_at = ? WHERE id = ?`,
		newHash, newEpoch, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	if id == DefaultAdminID {
		if err := setSetting(ctx, tx, "admin_password_hash", newHash); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return newEpoch, nil
}

// RotateUserSessionEpoch invalidates all active sessions for a specific user.
func (d *DB) RotateUserSessionEpoch(ctx context.Context, id string) (string, error) {
	newEpoch := randomHex16()
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := d.sql.ExecContext(ctx, `UPDATE users SET session_epoch = ?, updated_at = ? WHERE id = ?`, newEpoch, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return newEpoch, nil
}

// ListUserFileIDs returns all file IDs (active and trashed) belonging to ownerID, for safe deletion cleanup.
func (d *DB) ListUserFileIDs(ctx context.Context, ownerID string) ([]string, error) {
	rows, err := d.readSQL.QueryContext(ctx, `SELECT id FROM files WHERE owner_id = ?`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListUserUploadSessions returns all in-flight upload sessions for ownerID.
func (d *DB) ListUserUploadSessions(ctx context.Context, ownerID string) ([]UploadSession, error) {
	rows, err := d.readSQL.QueryContext(ctx, `SELECT id, temp_path FROM upload_sessions WHERE owner_id = ?`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UploadSession
	for rows.Next() {
		var s UploadSession
		if err := rows.Scan(&s.ID, &s.TempPath); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteUserAccount removes a user and all remaining non-file metadata (folders, tags, tokens, shares, invites)
// after the caller has purged the user's files via blob-safe deletion. Guards against deleting the last active admin.
func (d *DB) DeleteUserAccount(ctx context.Context, id string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	cur, err := scanUserRow(tx.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at
FROM users WHERE id = ?`, id))
	if err != nil {
		return err
	}
	if cur.Role == RoleAdmin && !cur.Disabled {
		var activeAdmins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, id).Scan(&activeAdmins); err != nil {
			return err
		}
		if activeAdmins == 0 {
			return ErrLastAdmin
		}
	}

	stmts := []string{
		`DELETE FROM folder_shares WHERE user_id = ? OR granted_by = ? OR folder_id IN (SELECT id FROM folders WHERE owner_id = ?)`,
		`DELETE FROM share_links WHERE owner_id = ?`,
		`DELETE FROM file_tags WHERE tag_id IN (SELECT id FROM tags WHERE owner_id = ?)`,
		`DELETE FROM tags WHERE owner_id = ?`,
		`DELETE FROM folders WHERE owner_id = ?`,
		`DELETE FROM api_tokens WHERE owner_id = ?`,
		`DELETE FROM passkeys WHERE user_id = ?`,
		`DELETE FROM upload_sessions WHERE owner_id = ?`,
		`DELETE FROM invites WHERE created_by = ? AND used_by = ''`,
		`DELETE FROM users WHERE id = ?`,
	}
	for i, q := range stmts {
		var err error
		if i == 0 {
			_, err = tx.ExecContext(ctx, q, id, id, id)
		} else {
			_, err = tx.ExecContext(ctx, q, id)
		}
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.bumpUsage()
	return nil
}

// --- Invites ---

func (d *DB) CreateInvite(ctx context.Context, inv InviteRecord) (InviteRecord, error) {
	now := time.Now().UTC()
	if inv.ID == "" {
		inv.ID = "inv_" + randomHex16()[:12]
	}
	if inv.Code == "" {
		inv.Code = randomHex16()
	}
	if inv.Role != RoleAdmin && inv.Role != RoleUser {
		inv.Role = RoleUser
	}
	inv.CreatedAt = now
	var exp sql.NullString
	if inv.ExpiresAt != nil {
		exp = sql.NullString{String: inv.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO invites (id, code, role, quota_bytes, created_by, used_by, expires_at, used_at, created_at)
VALUES (?, ?, ?, ?, ?, '', ?, NULL, ?)`,
		inv.ID, inv.Code, inv.Role, inv.QuotaBytes, inv.CreatedBy, exp, now.Format(time.RFC3339))
	if err != nil {
		return InviteRecord{}, err
	}
	return inv, nil
}

func (d *DB) ListInvites(ctx context.Context) ([]InviteRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT id, code, role, quota_bytes, created_by, used_by, expires_at, used_at, created_at
FROM invites ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]InviteRecord, 0)
	for rows.Next() {
		var inv InviteRecord
		var exp, usedAt sql.NullString
		var created string
		if err := rows.Scan(&inv.ID, &inv.Code, &inv.Role, &inv.QuotaBytes, &inv.CreatedBy, &inv.UsedBy, &exp, &usedAt, &created); err != nil {
			return nil, err
		}
		inv.CreatedAt, _ = parseRFC3339Fast(created)
		if exp.Valid {
			if t, ok := parseRFC3339Fast(exp.String); ok {
				inv.ExpiresAt = &t
			}
		}
		if usedAt.Valid {
			if t, ok := parseRFC3339Fast(usedAt.String); ok {
				inv.UsedAt = &t
			}
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (d *DB) DeleteInvite(ctx context.Context, id string) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM invites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ConsumeInviteAndCreateUser atomically validates an invite code, marks it used, and inserts the new user.
func (d *DB) ConsumeInviteAndCreateUser(ctx context.Context, code string, u UserRecord) (UserRecord, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return UserRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var invID, invRole, usedBy string
	var invQuota int64
	var exp sql.NullString
	err = tx.QueryRowContext(ctx, `
SELECT id, role, quota_bytes, used_by, expires_at FROM invites WHERE code = ?`, strings.TrimSpace(code)).
		Scan(&invID, &invRole, &invQuota, &usedBy, &exp)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserRecord{}, ErrInviteInvalid
		}
		return UserRecord{}, err
	}
	now := time.Now().UTC()
	if usedBy != "" {
		return UserRecord{}, ErrInviteInvalid
	}
	if exp.Valid {
		if t, ok := parseRFC3339Fast(exp.String); ok && now.After(t) {
			return UserRecord{}, ErrInviteInvalid
		}
	}

	if u.ID == "" {
		u.ID = "u_" + randomHex16()[:16]
	}
	u.Username = strings.TrimSpace(u.Username)
	u.Role = invRole
	if u.Role != RoleAdmin && u.Role != RoleUser {
		u.Role = RoleUser
	}
	u.QuotaBytes = invQuota
	u.SessionEpoch = randomHex16()
	u.CreatedAt = now
	u.UpdatedAt = now

	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.QuotaBytes, u.SessionEpoch,
		now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return UserRecord{}, ErrUsernameTaken
		}
		return UserRecord{}, err
	}
	res, err := tx.ExecContext(ctx, `
UPDATE invites SET used_by = ?, used_at = ? WHERE id = ? AND used_by = ''`,
		u.ID, now.Format(time.RFC3339), invID)
	if err != nil {
		return UserRecord{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return UserRecord{}, ErrInviteInvalid
	}
	if err := tx.Commit(); err != nil {
		return UserRecord{}, err
	}
	return u, nil
}

// --- Folder Shares (User-to-User) ---

func (d *DB) UpsertFolderShare(ctx context.Context, fs FolderShareRecord) error {
	if fs.Permission != PermView && fs.Permission != PermEdit {
		fs.Permission = PermView
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO folder_shares (folder_id, user_id, permission, granted_by, created_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(folder_id, user_id) DO UPDATE SET permission = excluded.permission, granted_by = excluded.granted_by`,
		fs.FolderID, fs.UserID, fs.Permission, fs.GrantedBy, now)
	return err
}

func (d *DB) DeleteFolderShare(ctx context.Context, folderID, userID string) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM folder_shares WHERE folder_id = ? AND user_id = ?`, folderID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) ListFolderShares(ctx context.Context, folderID string) ([]FolderShareRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT fs.folder_id, fs.user_id, u.username, fs.permission, fs.granted_by, fs.created_at
FROM folder_shares fs
JOIN users u ON u.id = fs.user_id
WHERE fs.folder_id = ? AND u.disabled = 0
ORDER BY u.username ASC`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FolderShareRecord, 0)
	for rows.Next() {
		var fs FolderShareRecord
		var created string
		if err := rows.Scan(&fs.FolderID, &fs.UserID, &fs.Username, &fs.Permission, &fs.GrantedBy, &created); err != nil {
			return nil, err
		}
		fs.CreatedAt, _ = parseRFC3339Fast(created)
		out = append(out, fs)
	}
	return out, rows.Err()
}

// ListSharedFoldersForUser lists active folders explicitly shared with userID.
func (d *DB) ListSharedFoldersForUser(ctx context.Context, userID string) ([]FolderShareRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT fs.folder_id, f.name, fs.user_id, f.owner_id, COALESCE(u.username, ''), fs.permission, fs.granted_by, fs.created_at,
       (SELECT COUNT(1) FROM files fl WHERE fl.folder_id = f.id AND fl.deleted_at IS NULL)
FROM folder_shares fs
JOIN folders f ON f.id = fs.folder_id
LEFT JOIN users u ON u.id = f.owner_id
WHERE fs.user_id = ? AND f.deleted_at IS NULL
ORDER BY f.name ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FolderShareRecord, 0)
	for rows.Next() {
		var fs FolderShareRecord
		var created string
		if err := rows.Scan(&fs.FolderID, &fs.FolderName, &fs.UserID, &fs.OwnerID, &fs.OwnerName, &fs.Permission, &fs.GrantedBy, &created, &fs.FileCount); err != nil {
			return nil, err
		}
		fs.CreatedAt, _ = parseRFC3339Fast(created)
		out = append(out, fs)
	}
	return out, rows.Err()
}

// GetFolderSharePermission checks in a single recursive CTE query whether userID has shared access
// ("view" or "edit") to folderID or any active ancestor. Returns "" if any folder in the chain is trashed.
func (d *DB) GetFolderSharePermission(ctx context.Context, folderID, userID string) (string, error) {
	if folderID == "" || userID == "" {
		return "", nil
	}
	var trashedCount int
	var hasEdit, hasView int
	err := d.readSQL.QueryRowContext(ctx, `
WITH RECURSIVE anc(id, parent_id, deleted_at, depth) AS (
	SELECT id, parent_id, deleted_at, 0 FROM folders WHERE id = ?
	UNION ALL
	SELECT f.id, f.parent_id, f.deleted_at, anc.depth + 1
	FROM folders f
	JOIN anc ON f.id = anc.parent_id
	WHERE anc.parent_id != '' AND anc.depth < 32
)
SELECT
	COALESCE(SUM(CASE WHEN anc.deleted_at IS NOT NULL THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN fs.permission = 'edit' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN fs.permission = 'view' THEN 1 ELSE 0 END), 0)
FROM anc
LEFT JOIN folder_shares fs ON fs.folder_id = anc.id AND fs.user_id = ?`, folderID, userID).
		Scan(&trashedCount, &hasEdit, &hasView)
	if err != nil {
		return "", err
	}
	if trashedCount > 0 {
		return "", nil
	}
	if hasEdit > 0 {
		return PermEdit, nil
	}
	if hasView > 0 {
		return PermView, nil
	}
	return "", nil
}

// --- Per-User Storage Quota & Personal Analytics ---

// GetUserQuotaUsedBytes returns the logical storage bytes currently counted against userID's quota:
// all files (active + trashed) plus active non-expired upload_sessions.
func (d *DB) GetUserQuotaUsedBytes(ctx context.Context, ownerID string) (int64, error) {
	var fileBytes, uploadBytes int64
	if err := d.readSQL.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM files WHERE owner_id = ?`, ownerID).Scan(&fileBytes); err != nil {
		return 0, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if err := d.readSQL.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_size), 0) FROM upload_sessions WHERE owner_id = ? AND expires_at > ?`, ownerID, nowStr).Scan(&uploadBytes); err != nil {
		return 0, err
	}
	return fileBytes + uploadBytes, nil
}

// GetUserStorageUsage returns personal storage breakdown for a single user.
func (d *DB) GetUserStorageUsage(ctx context.Context, ownerID string) (StorageUsage, error) {
	u := StorageUsage{
		ByKind:      make(map[string]int64),
		ByKindBytes: make(map[string]int64),
	}
	soon := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	err := d.readSQL.QueryRowContext(ctx, `
SELECT
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'local' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'local' THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'oci' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'oci' THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN size ELSE 0 END), 0),
	COALESCE(SUM(thumb_size), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned = 1 THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned = 1 THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ? THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ? THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NOT NULL THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NOT NULL THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN deleted_at IS NULL AND favorite = 1 THEN 1 ELSE 0 END), 0)
FROM files WHERE owner_id = ?`, soon, soon, ownerID).Scan(
		&u.LocalCount, &u.LocalBytes,
		&u.OCICount, &u.OCIBytes,
		&u.TotalCount, &u.TotalBytes,
		&u.ThumbBytes,
		&u.PinnedCount, &u.PinnedBytes,
		&u.ExpiringSoonCount, &u.ExpiringSoonBytes,
		&u.TrashCount, &u.TrashBytes,
		&u.FavoritesCount,
	)
	if err != nil {
		return u, err
	}
	// Personal usage tracks logical bytes only; physical deduplicated storage is server-global.

	rows, err := d.readSQL.QueryContext(ctx, `SELECT kind, COUNT(1), COALESCE(SUM(size), 0) FROM files WHERE owner_id = ? AND deleted_at IS NULL GROUP BY kind`, ownerID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			var c, b int64
			if rows.Scan(&k, &c, &b) == nil {
				u.ByKind[k] = c
				u.ByKindBytes[k] = b
			}
		}
	}
	_ = d.readSQL.QueryRowContext(ctx, `SELECT COALESCE(SUM(uploaded_bytes), 0) FROM upload_sessions WHERE owner_id = ?`, ownerID).Scan(&u.TempUploadBytes)
	return u, nil
}

// GetUserTopFiles returns top files by views+downloads for a specific user.
func (d *DB) GetUserTopFiles(ctx context.Context, ownerID string, limit int) ([]FileRecord, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := d.readSQL.QueryContext(ctx, `SELECT `+fileCols+` FROM files WHERE owner_id = ? AND deleted_at IS NULL ORDER BY (views + downloads) DESC, uploaded_at DESC LIMIT ?`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FileRecord, 0, limit)
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetUserAnalyticsTotals returns aggregate views, downloads, and file count for a specific user.
func (d *DB) GetUserAnalyticsTotals(ctx context.Context, ownerID string) (views, downloads, uploads int64, err error) {
	err = d.readSQL.QueryRowContext(ctx, `
SELECT COALESCE(SUM(views), 0), COALESCE(SUM(downloads), 0), COUNT(1)
FROM files WHERE owner_id = ? AND deleted_at IS NULL`, ownerID).Scan(&views, &downloads, &uploads)
	return
}
