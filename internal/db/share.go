package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"

	ShareTargetFile   = "file"
	ShareTargetFolder = "folder"
)

var (
	ErrShareNotFound    = errors.New("share link not found")
	ErrSlugConflict     = errors.New("custom short URL is already in use")
	ErrInvalidSlug      = errors.New("invalid custom short URL")
	ErrInvalidVisibility = errors.New("visibility must be public or private")
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,62}[a-z0-9]$`)

// reservedSlugs blocks top-level app, API, legacy, and future v2.6.0 routes from custom short URLs.
var reservedSlugs = map[string]struct{}{
	"api": {}, "login": {}, "logout": {}, "setup": {}, "analytics": {}, "settings": {},
	"admin": {}, "s": {}, "v": {}, "f": {}, "raw": {}, "screenshots": {}, "videos": {},
	"assets": {}, "static": {}, "favicon": {}, "robots": {}, "sitemap": {}, "health": {},
	"ready": {}, "upload": {}, "uploads": {}, "share": {}, "shares": {}, "trash": {},
	"folders": {}, "favorites": {}, "tags": {}, "profile": {}, "account": {}, "accounts": {},
	"auth": {}, "oauth": {}, "users": {}, "user": {}, "files": {}, "notes": {},
	"dav": {}, "webdav": {},
}

func NormalizeVisibility(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), VisibilityPrivate) {
		return VisibilityPrivate
	}
	return VisibilityPublic
}

func ParseVisibility(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case VisibilityPublic:
		return VisibilityPublic, nil
	case VisibilityPrivate:
		return VisibilityPrivate, nil
	default:
		return "", ErrInvalidVisibility
	}
}

func ValidateSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", nil
	}
	if !slugRe.MatchString(s) {
		return "", ErrInvalidSlug
	}
	if _, blocked := reservedSlugs[s]; blocked {
		return "", ErrInvalidSlug
	}
	return s, nil
}

func generateShareToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type ShareLinkRecord struct {
	ID             string     `json:"id"`
	Token          string     `json:"token"`
	Slug           string     `json:"slug,omitempty"`
	TargetType     string     `json:"target_type"`
	TargetID       string     `json:"target_id"`
	OwnerID        string     `json:"owner_id,omitempty"`
	Label          string     `json:"label,omitempty"`
	PasswordHash   string     `json:"-"`
	HasPassword    bool       `json:"has_password"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	MaxDownloads   int64      `json:"max_downloads"`
	DownloadCount  int64      `json:"download_count"`
	ViewCount      int64      `json:"view_count"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	LastAccessedAt *time.Time `json:"last_accessed_at,omitempty"`
}

func (s ShareLinkRecord) IsRevoked() bool {
	return s.RevokedAt != nil
}

func (s ShareLinkRecord) IsExpired(now time.Time) bool {
	return s.ExpiresAt != nil && now.After(*s.ExpiresAt)
}

func (s ShareLinkRecord) IsExhausted() bool {
	return s.MaxDownloads > 0 && s.DownloadCount >= s.MaxDownloads
}

func (s ShareLinkRecord) IsActive(now time.Time) bool {
	return !s.IsRevoked() && !s.IsExpired(now) && !s.IsExhausted()
}

// VersionStamp binds share unlock cookies to the current password/revision so password edits invalidate cookies.
func (s ShareLinkRecord) VersionStamp() string {
	return s.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

type CreateShareInput struct {
	TargetType   string
	TargetID     string
	OwnerID      string
	Slug         string
	Label        string
	PasswordHash string
	ExpiresAt    *time.Time
	MaxDownloads int64
}

type UpdateShareInput struct {
	Slug          *string
	Label         *string
	PasswordHash  *string
	ClearPassword bool
	ExpiresAt     *time.Time
	ClearExpiry   bool
	MaxDownloads  *int64
	Revoke        *bool
}

// IsFolderEffectivelyPrivate reports whether folderID or any of its ancestors is private.
func (d *DB) IsFolderEffectivelyPrivate(ctx context.Context, folderID string) (bool, error) {
	cur := strings.TrimSpace(folderID)
	seen := make(map[string]struct{}, 8)
	for depth := 0; cur != "" && depth < 64; depth++ {
		if _, dup := seen[cur]; dup {
			break
		}
		seen[cur] = struct{}{}
		var parentID, vis string
		var del sql.NullString
		err := d.readSQL.QueryRowContext(ctx, `SELECT parent_id, visibility, deleted_at FROM folders WHERE id = ?`, cur).Scan(&parentID, &vis, &del)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		if del.Valid && del.String != "" {
			return true, nil
		}
		if NormalizeVisibility(vis) == VisibilityPrivate {
			return true, nil
		}
		cur = parentID
	}
	return false, nil
}

// GetFoldersEffectivelyPrivate resolves effective privacy for a batch of folder IDs in a single recursive CTE query.
func (d *DB) GetFoldersEffectivelyPrivate(ctx context.Context, folderIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(folderIDs))
	uniq := make([]string, 0, len(folderIDs))
	seen := make(map[string]struct{}, len(folderIDs))
	for _, id := range folderIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return out, nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(uniq)), ",")
	args := make([]any, len(uniq))
	for i, id := range uniq {
		args[i] = id
	}
	rows, err := d.readSQL.QueryContext(ctx, `
WITH RECURSIVE anc(root_id, id, parent_id, visibility, deleted_at, depth) AS (
	SELECT id, id, parent_id, visibility, deleted_at, 0 FROM folders WHERE id IN (`+ph+`)
	UNION ALL
	SELECT anc.root_id, f.id, f.parent_id, f.visibility, f.deleted_at, anc.depth + 1
	FROM folders f
	JOIN anc ON f.id = anc.parent_id
	WHERE anc.parent_id != '' AND anc.depth < 64
)
SELECT root_id,
       MAX(CASE WHEN deleted_at IS NOT NULL OR LOWER(visibility) = 'private' THEN 1 ELSE 0 END)
FROM anc
GROUP BY root_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rid string
		var priv int
		if err := rows.Scan(&rid, &priv); err != nil {
			return nil, err
		}
		out[rid] = priv != 0
	}
	return out, rows.Err()
}

// IsFileEffectivelyPrivate reports whether the file itself or any ancestor folder is private.
func (d *DB) IsFileEffectivelyPrivate(ctx context.Context, rec FileRecord) (bool, error) {
	if NormalizeVisibility(rec.Visibility) == VisibilityPrivate {
		return true, nil
	}
	if rec.FolderID == "" {
		return false, nil
	}
	return d.IsFolderEffectivelyPrivate(ctx, rec.FolderID)
}

// IsFolderDescendant reports whether candidateID equals rootID or is nested inside rootID (non-deleted chain).
// If requirePublicChildren is true, any folder strictly below rootID with visibility='private' breaks access.
func (d *DB) IsFolderDescendant(ctx context.Context, rootID, candidateID string) (bool, error) {
	return d.isFolderDescendant(ctx, rootID, candidateID, false)
}

// IsFolderShareAccessible reports whether candidateID is rootID or a non-deleted descendant of rootID
// with no explicitly private child folders between candidateID and rootID.
func (d *DB) IsFolderShareAccessible(ctx context.Context, rootID, candidateID string) (bool, error) {
	return d.isFolderDescendant(ctx, rootID, candidateID, true)
}

func (d *DB) isFolderDescendant(ctx context.Context, rootID, candidateID string, requirePublicChildren bool) (bool, error) {
	rootID = strings.TrimSpace(rootID)
	cur := strings.TrimSpace(candidateID)
	if rootID == "" || cur == "" {
		return false, nil
	}
	seen := make(map[string]struct{}, 8)
	for depth := 0; cur != "" && depth < 64; depth++ {
		if _, dup := seen[cur]; dup {
			return false, nil
		}
		seen[cur] = struct{}{}
		var parentID, vis string
		var del sql.NullString
		err := d.readSQL.QueryRowContext(ctx, `SELECT parent_id, visibility, deleted_at FROM folders WHERE id = ?`, cur).Scan(&parentID, &vis, &del)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		if del.Valid && del.String != "" {
			return false, nil
		}
		if cur == rootID {
			return true, nil
		}
		if requirePublicChildren && NormalizeVisibility(vis) == VisibilityPrivate {
			return false, nil
		}
		cur = parentID
	}
	return false, nil
}

// HasPublicFileForBlob inspects all file rows referencing (bucket, filename) to prevent legacy/dedup privacy leaks.
func (d *DB) HasPublicFileForBlob(ctx context.Context, bucket, filename string) (hasAny bool, hasPublic bool, rec FileRecord, err error) {
	rows, err := d.readSQL.QueryContext(ctx, `SELECT `+fileCols+` FROM files WHERE bucket = ? AND filename = ?`, bucket, filename)
	if err != nil {
		return false, false, FileRecord{}, err
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return false, false, FileRecord{}, err
		}
		hasAny = true
		if f.DeletedAt != nil {
			continue
		}
		priv, err := d.IsFileEffectivelyPrivate(ctx, f)
		if err != nil {
			return false, false, FileRecord{}, err
		}
		if !priv {
			return true, true, f, nil
		}
	}
	return hasAny, false, FileRecord{}, rows.Err()
}

func (d *DB) SetFileVisibility(ctx context.Context, id, visibility string) (FileRecord, error) {
	vis, err := ParseVisibility(visibility)
	if err != nil {
		return FileRecord{}, err
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET visibility = ? WHERE id = ? AND deleted_at IS NULL`, vis, id)
	if err != nil {
		return FileRecord{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return FileRecord{}, ErrNotFound
	}
	return d.GetByID(ctx, id)
}

func (d *DB) BulkSetFileVisibility(ctx context.Context, ids []string, visibility string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	vis, err := ParseVisibility(visibility)
	if err != nil {
		return 0, err
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(ids)+1)
	args = append(args, vis)
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET visibility = ? WHERE deleted_at IS NULL AND id IN (`+placeholders+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (d *DB) SetFolderVisibility(ctx context.Context, id, visibility string) (FolderRecord, error) {
	vis, err := ParseVisibility(visibility)
	if err != nil {
		return FolderRecord{}, err
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE folders SET visibility = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, vis, time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return FolderRecord{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return FolderRecord{}, ErrFolderNotFound
	}
	return d.GetActiveFolder(ctx, id)
}

const shareCols = `id, token, slug, target_type, target_id, owner_id, label, password_hash, expires_at, max_downloads, download_count, view_count, revoked_at, created_at, updated_at, last_accessed_at`

func scanShareLink(s scanner) (ShareLinkRecord, error) {
	var rec ShareLinkRecord
	var slug, expires, revoked, lastAcc sql.NullString
	var created, updated string
	err := s.Scan(
		&rec.ID, &rec.Token, &slug, &rec.TargetType, &rec.TargetID, &rec.OwnerID,
		&rec.Label, &rec.PasswordHash, &expires, &rec.MaxDownloads, &rec.DownloadCount,
		&rec.ViewCount, &revoked, &created, &updated, &lastAcc,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ShareLinkRecord{}, ErrShareNotFound
		}
		return ShareLinkRecord{}, err
	}
	if slug.Valid {
		rec.Slug = slug.String
	}
	rec.HasPassword = rec.PasswordHash != ""
	rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	if expires.Valid && expires.String != "" {
		if t, ok := parseRFC3339Fast(expires.String); ok {
			rec.ExpiresAt = &t
		}
	}
	if revoked.Valid && revoked.String != "" {
		if t, ok := parseRFC3339Fast(revoked.String); ok {
			rec.RevokedAt = &t
		}
	}
	if lastAcc.Valid && lastAcc.String != "" {
		if t, ok := parseRFC3339Fast(lastAcc.String); ok {
			rec.LastAccessedAt = &t
		}
	}
	return rec, nil
}

func (d *DB) checkSlugAvailableTx(ctx context.Context, tx *sql.Tx, slug, excludeShareID string) error {
	if slug == "" {
		return nil
	}
	var cnt int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE LOWER(id) = LOWER(?)`, slug).Scan(&cnt); err != nil {
		return err
	}
	if cnt > 0 {
		return ErrSlugConflict
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM share_links WHERE LOWER(slug) = LOWER(?) AND id != ?`, slug, excludeShareID).Scan(&cnt); err != nil {
		return err
	}
	if cnt > 0 {
		return ErrSlugConflict
	}
	return nil
}

func (d *DB) CreateShareLink(ctx context.Context, in CreateShareInput) (ShareLinkRecord, error) {
	if in.TargetType != ShareTargetFile && in.TargetType != ShareTargetFolder {
		return ShareLinkRecord{}, errors.New("invalid share target_type")
	}
	slug, err := ValidateSlug(in.Slug)
	if err != nil {
		return ShareLinkRecord{}, err
	}
	if in.MaxDownloads < 0 {
		in.MaxDownloads = 0
	}

	id, err := generateShareToken(12)
	if err != nil {
		return ShareLinkRecord{}, err
	}
	tok, err := generateShareToken(18)
	if err != nil {
		return ShareLinkRecord{}, err
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return ShareLinkRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if in.TargetType == ShareTargetFile {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE id = ? AND deleted_at IS NULL`, in.TargetID).Scan(&exists); err != nil || exists == 0 {
			return ShareLinkRecord{}, ErrNotFound
		}
	} else {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, in.TargetID).Scan(&exists); err != nil || exists == 0 {
			return ShareLinkRecord{}, ErrFolderNotFound
		}
	}

	if err := d.checkSlugAvailableTx(ctx, tx, slug, ""); err != nil {
		return ShareLinkRecord{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	var slugVal, expVal sql.NullString
	if slug != "" {
		slugVal = sql.NullString{String: slug, Valid: true}
	}
	if in.ExpiresAt != nil {
		expVal = sql.NullString{String: in.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}

	_, err = tx.ExecContext(ctx, `
INSERT INTO share_links (`+shareCols+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, NULL, ?, ?, NULL)`,
		id, tok, slugVal, in.TargetType, in.TargetID, in.OwnerID,
		strings.TrimSpace(in.Label), in.PasswordHash, expVal, in.MaxDownloads,
		now, now,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ShareLinkRecord{}, ErrSlugConflict
		}
		return ShareLinkRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return ShareLinkRecord{}, err
	}
	return d.GetShareLinkByID(ctx, id)
}

func (d *DB) GetShareLinkByID(ctx context.Context, id string) (ShareLinkRecord, error) {
	row := d.readSQL.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share_links WHERE id = ?`, id)
	return scanShareLink(row)
}

// GetShareLinkByKey resolves a share link by its cryptographic token or custom slug.
func (d *DB) GetShareLinkByKey(ctx context.Context, key string) (ShareLinkRecord, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return ShareLinkRecord{}, ErrShareNotFound
	}
	row := d.readSQL.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share_links WHERE token = ? OR LOWER(slug) = LOWER(?) LIMIT 1`, key, key)
	return scanShareLink(row)
}

func (d *DB) ListShareLinks(ctx context.Context, targetType, targetID string) ([]ShareLinkRecord, error) {
	return d.ListShareLinksByOwner(ctx, "", targetType, targetID)
}

func (d *DB) ListShareLinksByOwner(ctx context.Context, ownerID, targetType, targetID string) ([]ShareLinkRecord, error) {
	var where []string
	var args []any
	if ownerID != "" {
		where = append(where, `owner_id = ?`)
		args = append(args, ownerID)
	}
	if targetType != "" {
		where = append(where, `target_type = ?`)
		args = append(args, targetType)
	}
	if targetID != "" {
		where = append(where, `target_id = ?`)
		args = append(args, targetID)
	}
	q := `SELECT ` + shareCols + ` FROM share_links`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY created_at DESC`
	rows, err := d.readSQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ShareLinkRecord, 0)
	for rows.Next() {
		rec, err := scanShareLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (d *DB) UpdateShareLink(ctx context.Context, id string, in UpdateShareInput) (ShareLinkRecord, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return ShareLinkRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	cur, err := scanShareLink(tx.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share_links WHERE id = ?`, id))
	if err != nil {
		return ShareLinkRecord{}, err
	}

	var sets []string
	var args []any

	if in.Slug != nil {
		slug, err := ValidateSlug(*in.Slug)
		if err != nil {
			return ShareLinkRecord{}, err
		}
		if err := d.checkSlugAvailableTx(ctx, tx, slug, id); err != nil {
			return ShareLinkRecord{}, err
		}
		if slug == "" {
			sets = append(sets, `slug = NULL`)
		} else {
			sets = append(sets, `slug = ?`)
			args = append(args, slug)
		}
	}
	if in.Label != nil {
		sets = append(sets, `label = ?`)
		args = append(args, strings.TrimSpace(*in.Label))
	}
	if in.ClearPassword {
		sets = append(sets, `password_hash = ''`)
	} else if in.PasswordHash != nil {
		sets = append(sets, `password_hash = ?`)
		args = append(args, *in.PasswordHash)
	}
	if in.ClearExpiry {
		sets = append(sets, `expires_at = NULL`)
	} else if in.ExpiresAt != nil {
		sets = append(sets, `expires_at = ?`)
		args = append(args, in.ExpiresAt.UTC().Format(time.RFC3339))
	}
	if in.MaxDownloads != nil {
		md := *in.MaxDownloads
		if md < 0 {
			md = 0
		}
		sets = append(sets, `max_downloads = ?`)
		args = append(args, md)
	}
	if in.Revoke != nil {
		if *in.Revoke {
			sets = append(sets, `revoked_at = ?`)
			args = append(args, time.Now().UTC().Format(time.RFC3339))
		} else {
			sets = append(sets, `revoked_at = NULL`)
		}
	}

	if len(sets) == 0 {
		return cur, nil
	}
	sets = append(sets, `updated_at = ?`)
	args = append(args, time.Now().UTC().Format(time.RFC3339Nano), id)

	if _, err := tx.ExecContext(ctx, `UPDATE share_links SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ShareLinkRecord{}, ErrSlugConflict
		}
		return ShareLinkRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return ShareLinkRecord{}, err
	}
	return d.GetShareLinkByID(ctx, id)
}

func (d *DB) DeleteShareLink(ctx context.Context, id string) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM share_links WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrShareNotFound
	}
	return nil
}

// ConsumeShareDownload atomically increments download_count if the link is active and below max_downloads.
// Returns (true, nil) if download is permitted, or (false, nil) if expired/revoked/exhausted.
func (d *DB) ConsumeShareDownload(ctx context.Context, shareID string) (bool, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := d.sql.ExecContext(ctx, `
UPDATE share_links
SET download_count = download_count + 1, last_accessed_at = ?
WHERE id = ?
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > ?)
  AND (max_downloads = 0 OR download_count < max_downloads)`,
		now, shareID, now,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (d *DB) IncrementShareView(ctx context.Context, shareID string) {
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = d.sql.ExecContext(ctx, `UPDATE share_links SET view_count = view_count + 1, last_accessed_at = ? WHERE id = ?`, now, shareID)
}
