package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AdminAuditEntry records an administrative action performed on another user's library.
type AdminAuditEntry struct {
	ID             int64     `json:"id"`
	AdminID        string    `json:"admin_id"`
	AdminUsername  string    `json:"admin_username"`
	TargetUserID   string    `json:"target_user_id"`
	TargetUsername string    `json:"target_username"`
	Action         string    `json:"action"`
	ObjectType     string    `json:"object_type"`
	ObjectID       string    `json:"object_id"`
	Result         string    `json:"result"`
	CreatedAt      time.Time `json:"created_at"`
}

func (d *DB) InsertAdminAuditLog(ctx context.Context, e AdminAuditEntry) error {
	now := e.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	res := strings.TrimSpace(e.Result)
	if res == "" {
		res = "ok"
	}
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO admin_audit_log
			(admin_id, admin_username, target_user_id, target_username, action, object_type, object_id, result, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.AdminID, e.AdminUsername, e.TargetUserID, e.TargetUsername,
		e.Action, e.ObjectType, e.ObjectID, res, now.UTC().Format(time.RFC3339),
	)
	return err
}

func (d *DB) ListAdminAuditLog(ctx context.Context, targetUserID string, limit, offset int) ([]AdminAuditEntry, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	var args []any
	if targetUserID = strings.TrimSpace(targetUserID); targetUserID != "" {
		where = "WHERE target_user_id = ?"
		args = append(args, targetUserID)
	}

	var total int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_audit_log `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, admin_id, admin_username, target_user_id, target_username, action, object_type, object_id, result, created_at
		FROM admin_audit_log `+where+`
		ORDER BY id DESC
		LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]AdminAuditEntry, 0)
	for rows.Next() {
		var e AdminAuditEntry
		var createdStr string
		if err := rows.Scan(&e.ID, &e.AdminID, &e.AdminUsername, &e.TargetUserID, &e.TargetUsername,
			&e.Action, &e.ObjectType, &e.ObjectID, &e.Result, &createdStr); err != nil {
			return nil, 0, err
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func (d *DB) PruneAdminAuditLog(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	cutoff := time.Now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour).Format(time.RFC3339)
	res, err := d.sql.ExecContext(ctx, `DELETE FROM admin_audit_log WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UserTrashPref stores optional per-user overrides for Trash behavior (nil = inherit global policy).
type UserTrashPref struct {
	Enabled       *bool `json:"enabled"`
	RetentionDays *int  `json:"retention_days"`
}

func (d *DB) GetUserTrashPref(ctx context.Context, userID string) (UserTrashPref, error) {
	var en sql.NullInt64
	var days sql.NullInt64
	err := d.sql.QueryRowContext(ctx, `SELECT trash_enabled, trash_retention_days FROM users WHERE id = ?`, userID).Scan(&en, &days)
	if err != nil {
		if err == sql.ErrNoRows {
			return UserTrashPref{}, nil
		}
		return UserTrashPref{}, err
	}
	var p UserTrashPref
	if en.Valid {
		v := en.Int64 != 0
		p.Enabled = &v
	}
	if days.Valid && days.Int64 > 0 {
		v := int(days.Int64)
		p.RetentionDays = &v
	}
	return p, nil
}

func (d *DB) SetUserTrashPref(ctx context.Context, userID string, pref UserTrashPref) error {
	var en any
	if pref.Enabled != nil {
		if *pref.Enabled {
			en = 1
		} else {
			en = 0
		}
	}
	var days any
	if pref.RetentionDays != nil && *pref.RetentionDays > 0 {
		days = *pref.RetentionDays
	}
	_, err := d.sql.ExecContext(ctx,
		`UPDATE users SET trash_enabled = ?, trash_retention_days = ?, updated_at = ? WHERE id = ?`,
		en, days, time.Now().UTC().Format(time.RFC3339), userID)
	return err
}

// UserWithUsage extends UserRecord with aggregated file count and quota usage bytes.
type UserWithUsage struct {
	UserRecord
	UsedBytes int64 `json:"used_bytes"`
	FileCount int64 `json:"file_count"`
}

func parseFlexibleTS(s string) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// ListUsersPaged returns paginated users with search filter and aggregated file counts/usage in one query.
func (d *DB) ListUsersPaged(ctx context.Context, q string, limit, offset int) ([]UserWithUsage, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	var args []any
	if q = strings.TrimSpace(q); q != "" {
		where = "WHERE u.username LIKE ? ESCAPE '\\'"
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		args = append(args, "%"+escaped+"%")
	}

	var total int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM users u `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.sql.QueryContext(ctx, `
		SELECT u.id, u.username, u.password_hash, u.role, u.quota_bytes, u.disabled, u.session_epoch, u.created_at, u.updated_at,
		       COALESCE(f.used_bytes, 0) + COALESCE(s.pending_bytes, 0) AS used_bytes,
		       COALESCE(f.file_count, 0) AS file_count
		FROM users u
		LEFT JOIN (
			SELECT owner_id,
			       COALESCE(SUM(size), 0) AS used_bytes,
			       SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) AS file_count
			FROM files
			GROUP BY owner_id
		) f ON f.owner_id = u.id
		LEFT JOIN (
			SELECT owner_id, COALESCE(SUM(total_size), 0) AS pending_bytes
			FROM upload_sessions
			WHERE expires_at > datetime('now')
			GROUP BY owner_id
		) s ON s.owner_id = u.id
		`+where+`
		ORDER BY CASE WHEN u.role = 'admin' THEN 0 ELSE 1 END, u.username ASC
		LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]UserWithUsage, 0)
	for rows.Next() {
		var u UserWithUsage
		var disabledInt int
		var createdStr, updatedStr string
		if err := rows.Scan(
			&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.QuotaBytes, &disabledInt,
			&u.SessionEpoch, &createdStr, &updatedStr, &u.UsedBytes, &u.FileCount,
		); err != nil {
			return nil, 0, err
		}
		u.Disabled = disabledInt != 0
		u.CreatedAt = parseFlexibleTS(createdStr)
		u.UpdatedAt = parseFlexibleTS(updatedStr)
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// UsersAnalyticsSummary aggregates global user account metrics without loading all users into RAM.
type UsersAnalyticsSummary struct {
	TotalAccounts       int   `json:"total_accounts"`
	EnabledAccounts     int   `json:"enabled_accounts"`
	DisabledAccounts    int   `json:"disabled_accounts"`
	TotalUserFiles      int64 `json:"total_user_files"`
	TotalLogicalBytes   int64 `json:"total_logical_bytes"`
	LimitedQuotaCount   int   `json:"limited_quota_count"`
	NearQuotaCount      int   `json:"near_quota_count"`
}

type UserAnalyticsRow struct {
	ID            string  `json:"id"`
	Username      string  `json:"username"`
	Role          string  `json:"role"`
	Disabled      bool    `json:"disabled"`
	FileCount     int64   `json:"file_count"`
	StorageUsed   int64   `json:"storage_used_bytes"`
	QuotaBytes    int64   `json:"quota_bytes"`
	QuotaUsagePct float64 `json:"quota_usage_pct"`
	Views         int64   `json:"views"`
	Downloads     int64   `json:"downloads"`
}

func (d *DB) ListUsersAnalytics(ctx context.Context, q, sortBy, dir string, limit, offset int) (UsersAnalyticsSummary, []UserAnalyticsRow, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	var sum UsersAnalyticsSummary
	err := d.sql.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN u.disabled = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN u.disabled != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(COALESCE(f.file_count, 0)), 0),
			COALESCE(SUM(COALESCE(f.used_bytes, 0) + COALESCE(s.pending_bytes, 0)), 0),
			COALESCE(SUM(CASE WHEN u.quota_bytes > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN u.quota_bytes > 0 AND (COALESCE(f.used_bytes, 0) + COALESCE(s.pending_bytes, 0)) * 100 >= u.quota_bytes * 85 THEN 1 ELSE 0 END), 0)
		FROM users u
		LEFT JOIN (
			SELECT owner_id,
			       COALESCE(SUM(size), 0) AS used_bytes,
			       SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) AS file_count
			FROM files GROUP BY owner_id
		) f ON f.owner_id = u.id
		LEFT JOIN (
			SELECT owner_id, COALESCE(SUM(total_size), 0) AS pending_bytes
			FROM upload_sessions WHERE expires_at > datetime('now') GROUP BY owner_id
		) s ON s.owner_id = u.id`).Scan(
		&sum.TotalAccounts, &sum.EnabledAccounts, &sum.DisabledAccounts,
		&sum.TotalUserFiles, &sum.TotalLogicalBytes,
		&sum.LimitedQuotaCount, &sum.NearQuotaCount,
	)
	if err != nil {
		return sum, nil, 0, err
	}

	where := ""
	var args []any
	if q = strings.TrimSpace(q); q != "" {
		where = "WHERE u.username LIKE ? ESCAPE '\\'"
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		args = append(args, "%"+escaped+"%")
	}

	var total int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM users u `+where, args...).Scan(&total); err != nil {
		return sum, nil, 0, err
	}

	orderCol := "storage_used"
	switch sortBy {
	case "username":
		orderCol = "u.username"
	case "files":
		orderCol = "file_count"
	case "quota":
		orderCol = "u.quota_bytes"
	case "quota_usage":
		orderCol = "quota_pct"
	case "views":
		orderCol = "views"
	case "downloads":
		orderCol = "downloads"
	}
	orderDir := "DESC"
	if strings.EqualFold(dir, "asc") {
		orderDir = "ASC"
	}

	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.sql.QueryContext(ctx, fmt.Sprintf(`
		SELECT u.id, u.username, u.role, u.disabled,
		       COALESCE(f.file_count, 0) AS file_count,
		       COALESCE(f.used_bytes, 0) + COALESCE(s.pending_bytes, 0) AS storage_used,
		       u.quota_bytes,
		       CASE WHEN u.quota_bytes > 0
		            THEN (CAST(COALESCE(f.used_bytes, 0) + COALESCE(s.pending_bytes, 0) AS REAL) * 100.0 / CAST(u.quota_bytes AS REAL))
		            ELSE 0.0 END AS quota_pct,
		       COALESCE(f.views, 0) AS views,
		       COALESCE(f.downloads, 0) AS downloads
		FROM users u
		LEFT JOIN (
			SELECT owner_id,
			       COALESCE(SUM(size), 0) AS used_bytes,
			       SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) AS file_count,
			       COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN views ELSE 0 END), 0) AS views,
			       COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN downloads ELSE 0 END), 0) AS downloads
			FROM files GROUP BY owner_id
		) f ON f.owner_id = u.id
		LEFT JOIN (
			SELECT owner_id, COALESCE(SUM(total_size), 0) AS pending_bytes
			FROM upload_sessions WHERE expires_at > datetime('now') GROUP BY owner_id
		) s ON s.owner_id = u.id
		%s
		ORDER BY %s %s, u.username ASC
		LIMIT ? OFFSET ?`, where, orderCol, orderDir), qArgs...)
	if err != nil {
		return sum, nil, 0, err
	}
	defer rows.Close()

	list := make([]UserAnalyticsRow, 0)
	for rows.Next() {
		var r UserAnalyticsRow
		var dis int
		if err := rows.Scan(&r.ID, &r.Username, &r.Role, &dis, &r.FileCount, &r.StorageUsed, &r.QuotaBytes, &r.QuotaUsagePct, &r.Views, &r.Downloads); err != nil {
			return sum, nil, 0, err
		}
		r.Disabled = dis != 0
		if r.QuotaUsagePct > 100 {
			r.QuotaUsagePct = 100
		}
		list = append(list, r)
	}
	return sum, list, total, rows.Err()
}

type KindBreakdown struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// DetailedUserAnalytics is the single source of truth for both Personal Analytics and Admin User Detail Analytics.
type DetailedUserAnalytics struct {
	UserID              string          `json:"user_id"`
	Username            string          `json:"username"`
	Role                string          `json:"role"`
	Disabled            bool            `json:"disabled"`
	StorageUsedBytes    int64           `json:"storage_used_bytes"`
	QuotaBytes          int64           `json:"quota_bytes"`
	QuotaRemainingBytes int64           `json:"quota_remaining_bytes"`
	ActiveFiles         int64           `json:"active_files"`
	FolderCount         int64           `json:"folder_count"`
	LocalCount          int64           `json:"local_count"`
	LocalLogicalBytes   int64           `json:"local_logical_bytes"`
	OCICount            int64           `json:"oci_count"`
	OCILogicalBytes     int64           `json:"oci_logical_bytes"`
	TrashCount          int64           `json:"trash_count"`
	TrashBytes          int64           `json:"trash_bytes"`
	FavoritesCount      int64           `json:"favorites_count"`
	PinnedCount         int64           `json:"pinned_count"`
	ExpiringSoonCount   int64           `json:"expiring_soon_count"`
	TotalViews          int64           `json:"total_views"`
	TotalDownloads      int64           `json:"total_downloads"`
	ByKind              []KindBreakdown `json:"by_kind"`
	TopFiles            []FileRecord    `json:"top_files"`
}

func (d *DB) GetDetailedUserAnalytics(ctx context.Context, ownerID string) (DetailedUserAnalytics, error) {
	var out DetailedUserAnalytics
	u, err := d.GetUserByID(ctx, ownerID)
	if err != nil {
		return out, err
	}
	out.UserID = u.ID
	out.Username = u.Username
	out.Role = u.Role
	out.Disabled = u.Disabled
	out.QuotaBytes = u.QuotaBytes

	expiringCutoff := time.Now().UTC().Add(7 * 24 * time.Hour).Format(time.RFC3339)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	err = d.sql.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'local' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'local' THEN size ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'oci' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND storage_type = 'oci' THEN size ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NOT NULL THEN size ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND favorite != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL AND pinned = 0 AND expires_at IS NOT NULL AND expires_at > ? AND expires_at <= ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN views ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN deleted_at IS NULL THEN downloads ELSE 0 END), 0)
		FROM files WHERE owner_id = ?`, nowStr, expiringCutoff, ownerID).Scan(
		&out.ActiveFiles, &out.LocalCount, &out.LocalLogicalBytes,
		&out.OCICount, &out.OCILogicalBytes,
		&out.TrashCount, &out.TrashBytes,
		&out.FavoritesCount, &out.PinnedCount, &out.ExpiringSoonCount,
		&out.TotalViews, &out.TotalDownloads,
	)
	if err != nil {
		return out, err
	}

	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE owner_id = ? AND deleted_at IS NULL`, ownerID).Scan(&out.FolderCount)

	// Consistent quota accounting (active + trash + active upload sessions).
	used, err := d.GetUserQuotaUsedBytes(ctx, ownerID)
	if err != nil {
		return out, err
	}
	out.StorageUsedBytes = used
	if out.QuotaBytes > 0 {
		rem := out.QuotaBytes - used
		if rem < 0 {
			rem = 0
		}
		out.QuotaRemainingBytes = rem
	}

	// File types breakdown (active owned files).
	rows, err := d.sql.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(kind, ''), 'other') AS kind, COUNT(*), COALESCE(SUM(size), 0)
		FROM files
		WHERE owner_id = ? AND deleted_at IS NULL
		GROUP BY COALESCE(NULLIF(kind, ''), 'other')
		ORDER BY SUM(size) DESC`, ownerID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.ByKind = make([]KindBreakdown, 0)
	for rows.Next() {
		var kb KindBreakdown
		if err := rows.Scan(&kb.Kind, &kb.Count, &kb.Bytes); err != nil {
			return out, err
		}
		out.ByKind = append(out.ByKind, kb)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	top, err := d.GetUserTopFiles(ctx, ownerID, 10)
	if err != nil {
		return out, err
	}
	out.TopFiles = top
	return out, nil
}
