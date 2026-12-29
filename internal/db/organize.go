package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

var (
	ErrFolderCycle    = errors.New("cannot move a folder into itself or its descendant")
	ErrInvalidName    = errors.New("name must be 1..120 printable characters")
	ErrTagExists      = errors.New("tag with this name already exists")
	ErrInvalidColor   = errors.New("unsupported tag color")
	ErrFolderNotFound = errors.New("folder not found")
)

const base62Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var allowedTagColors = map[string]struct{}{
	"":        {},
	"zinc":    {},
	"red":     {},
	"amber":   {},
	"emerald": {},
	"sky":     {},
	"indigo":  {},
	"violet":  {},
	"rose":    {},
}

func genID12() (string, error) {
	b := make([]byte, 12)
	max := big.NewInt(int64(len(base62Chars)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = base62Chars[n.Int64()]
	}
	return string(b), nil
}

func cleanLabel(raw string, maxLen int) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len([]rune(s)) > maxLen {
		return "", ErrInvalidName
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidName
		}
	}
	return s, nil
}

// --- Folders ---

func (d *DB) CreateFolder(ctx context.Context, name, parentID string) (FolderRecord, error) {
	return d.CreateFolderForOwner(ctx, DefaultAdminID, name, parentID)
}

func (d *DB) CreateFolderForOwner(ctx context.Context, ownerID, name, parentID string) (FolderRecord, error) {
	clean, err := cleanLabel(name, 120)
	if err != nil {
		return FolderRecord{}, err
	}
	if ownerID == "" {
		ownerID = DefaultAdminID
	}
	parentID = strings.TrimSpace(parentID)
	if parentID != "" {
		if _, err := d.GetActiveFolder(ctx, parentID); err != nil {
			return FolderRecord{}, ErrFolderNotFound
		}
	}
	id, err := genID12()
	if err != nil {
		return FolderRecord{}, err
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	_, err = d.sql.ExecContext(ctx, `
INSERT INTO folders (id, name, parent_id, owner_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)`, id, clean, parentID, ownerID, nowStr, nowStr)
	if err != nil {
		return FolderRecord{}, err
	}
	return FolderRecord{
		ID:         id,
		Name:       clean,
		ParentID:   parentID,
		OwnerID:    ownerID,
		Visibility: VisibilityPublic,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

func (d *DB) GetFolder(ctx context.Context, id string) (FolderRecord, error) {
	var f FolderRecord
	var created, updated string
	var del, purge sql.NullString
	err := d.readSQL.QueryRowContext(ctx, `
SELECT id, name, parent_id, created_at, updated_at, deleted_at, trash_purge_at, visibility, owner_id
FROM folders WHERE id = ?`, id).Scan(&f.ID, &f.Name, &f.ParentID, &created, &updated, &del, &purge, &f.Visibility, &f.OwnerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FolderRecord{}, ErrFolderNotFound
		}
		return FolderRecord{}, err
	}
	f.Visibility = NormalizeVisibility(f.Visibility)
	f.CreatedAt, _ = parseRFC3339Fast(created)
	f.UpdatedAt, _ = parseRFC3339Fast(updated)
	if del.Valid && del.String != "" {
		if t, ok := parseRFC3339Fast(del.String); ok {
			f.DeletedAt = &t
		}
	}
	if purge.Valid && purge.String != "" {
		if t, ok := parseRFC3339Fast(purge.String); ok {
			f.TrashPurgeAt = &t
		}
	}
	return f, nil
}

func (d *DB) GetActiveFolder(ctx context.Context, id string) (FolderRecord, error) {
	f, err := d.GetFolder(ctx, id)
	if err != nil {
		return FolderRecord{}, err
	}
	if f.DeletedAt != nil {
		return FolderRecord{}, ErrFolderNotFound
	}
	return f, nil
}

func (d *DB) ListFolders(ctx context.Context, parentID string, trashed bool, all bool) ([]FolderRecord, error) {
	return d.ListFoldersForOwner(ctx, "", parentID, trashed, all)
}

func (d *DB) ListFoldersForOwner(ctx context.Context, ownerID, parentID string, trashed bool, all bool) ([]FolderRecord, error) {
	var where []string
	var args []any
	if ownerID != "" {
		where = append(where, `f.owner_id = ?`)
		args = append(args, ownerID)
	}
	if trashed {
		where = append(where, `f.deleted_at IS NOT NULL`)
	} else {
		where = append(where, `f.deleted_at IS NULL`)
	}
	if !all && !trashed {
		where = append(where, `f.parent_id = ?`)
		args = append(args, strings.TrimSpace(parentID))
	}

	delCond := "deleted_at IS NULL"
	if trashed {
		delCond = "deleted_at IS NOT NULL"
	}
	q := fmt.Sprintf(`
SELECT f.id, f.name, f.parent_id, f.created_at, f.updated_at, f.deleted_at, f.trash_purge_at,
       (SELECT COUNT(1) FROM files fl WHERE fl.folder_id = f.id AND fl.%s),
       (SELECT COUNT(1) FROM folders sf WHERE sf.parent_id = f.id AND sf.%s),
       f.visibility, f.owner_id
FROM folders f
WHERE %s
ORDER BY LOWER(f.name) ASC`, delCond, delCond, strings.Join(where, " AND "))

	rows, err := d.readSQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FolderRecord, 0)
	for rows.Next() {
		var f FolderRecord
		var created, updated string
		var del, purge sql.NullString
		if err := rows.Scan(&f.ID, &f.Name, &f.ParentID, &created, &updated, &del, &purge, &f.FileCount, &f.SubfolderCount, &f.Visibility, &f.OwnerID); err != nil {
			return nil, err
		}
		f.Visibility = NormalizeVisibility(f.Visibility)
		f.CreatedAt, _ = parseRFC3339Fast(created)
		f.UpdatedAt, _ = parseRFC3339Fast(updated)
		if del.Valid && del.String != "" {
			if t, ok := parseRFC3339Fast(del.String); ok {
				f.DeletedAt = &t
			}
		}
		if purge.Valid && purge.String != "" {
			if t, ok := parseRFC3339Fast(purge.String); ok {
				f.TrashPurgeAt = &t
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FindFolderByName looks up a single active folder owned by ownerID inside parentID
// without expensive correlated COUNT subqueries (used on WebDAV hot paths).
func (d *DB) FindFolderByName(ctx context.Context, ownerID, parentID, name string) (FolderRecord, error) {
	var f FolderRecord
	var created, updated string
	err := d.readSQL.QueryRowContext(ctx, `
SELECT id, name, parent_id, created_at, updated_at, visibility, owner_id
FROM folders
WHERE owner_id = ? AND parent_id = ? AND name = ? AND deleted_at IS NULL
LIMIT 1`, ownerID, strings.TrimSpace(parentID), name).Scan(
		&f.ID, &f.Name, &f.ParentID, &created, &updated, &f.Visibility, &f.OwnerID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FolderRecord{}, ErrFolderNotFound
		}
		return FolderRecord{}, err
	}
	f.Visibility = NormalizeVisibility(f.Visibility)
	f.CreatedAt, _ = parseRFC3339Fast(created)
	f.UpdatedAt, _ = parseRFC3339Fast(updated)
	return f, nil
}

// ListChildFoldersLite returns active direct child folders for ownerID without COUNT subqueries.
func (d *DB) ListChildFoldersLite(ctx context.Context, ownerID, parentID string) ([]FolderRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT id, name, parent_id, created_at, updated_at, visibility, owner_id
FROM folders
WHERE owner_id = ? AND parent_id = ? AND deleted_at IS NULL
ORDER BY LOWER(name) ASC`, ownerID, strings.TrimSpace(parentID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FolderRecord, 0)
	for rows.Next() {
		var f FolderRecord
		var created, updated string
		if err := rows.Scan(&f.ID, &f.Name, &f.ParentID, &created, &updated, &f.Visibility, &f.OwnerID); err != nil {
			return nil, err
		}
		f.Visibility = NormalizeVisibility(f.Visibility)
		f.CreatedAt, _ = parseRFC3339Fast(created)
		f.UpdatedAt, _ = parseRFC3339Fast(updated)
		out = append(out, f)
	}
	return out, rows.Err()
}

// FindFileInFolderByName finds an active file owned by ownerID inside folderID matching
// either original_name or stored filename (avoids ListFiles's 60-item cap for WebDAV).
func (d *DB) FindFileInFolderByName(ctx context.Context, ownerID, folderID, name string) (FileRecord, error) {
	row := d.readSQL.QueryRowContext(ctx, `
SELECT `+fileCols+`
FROM files
WHERE owner_id = ? AND folder_id = ? AND deleted_at IS NULL AND (original_name = ? OR filename = ?)
ORDER BY CASE WHEN original_name = ? THEN 0 ELSE 1 END, uploaded_at DESC
LIMIT 1`, ownerID, strings.TrimSpace(folderID), name, name, name)
	return scanFile(row)
}

// ListFolderFilesAll returns active files owned by ownerID inside folderID up to maxLimit
// (capped at 5000 for WebDAV directory listings).
func (d *DB) ListFolderFilesAll(ctx context.Context, ownerID, folderID string, maxLimit int) ([]FileRecord, error) {
	if maxLimit <= 0 || maxLimit > 5000 {
		maxLimit = 5000
	}
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT `+fileCols+`
FROM files
WHERE owner_id = ? AND folder_id = ? AND deleted_at IS NULL
ORDER BY LOWER(original_name) ASC, uploaded_at DESC
LIMIT ?`, ownerID, strings.TrimSpace(folderID), maxLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FileRecord, 0)
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (d *DB) GetFolderBreadcrumbs(ctx context.Context, folderID string) ([]FolderRecord, error) {
	if strings.TrimSpace(folderID) == "" {
		return []FolderRecord{}, nil
	}
	var chain []FolderRecord
	seen := map[string]bool{}
	cur := folderID
	for cur != "" && len(chain) < 32 {
		if seen[cur] {
			break
		}
		seen[cur] = true
		f, err := d.GetActiveFolder(ctx, cur)
		if err != nil {
			if len(chain) == 0 {
				return nil, err
			}
			break
		}
		chain = append(chain, f)
		cur = f.ParentID
	}
	// Reverse to root -> leaf order.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}

// UpdateFolder atomically validates and applies any combination of rename, reparent (with cycle check), and visibility.
func (d *DB) UpdateFolder(ctx context.Context, id string, name, newParentID, visibility *string) (FolderRecord, error) {
	var cleanName string
	if name != nil {
		var err error
		cleanName, err = cleanLabel(*name, 120)
		if err != nil {
			return FolderRecord{}, err
		}
	}
	var vis string
	if visibility != nil {
		var err error
		vis, err = ParseVisibility(*visibility)
		if err != nil {
			return FolderRecord{}, err
		}
	}
	var parentTrim string
	if newParentID != nil {
		parentTrim = strings.TrimSpace(*newParentID)
		if id == parentTrim {
			return FolderRecord{}, ErrFolderCycle
		}
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return FolderRecord{}, err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, id).Scan(&exists); err != nil || exists == 0 {
		return FolderRecord{}, ErrFolderNotFound
	}

	if newParentID != nil && parentTrim != "" {
		cur := parentTrim
		seen := map[string]bool{}
		for cur != "" {
			if cur == id || seen[cur] {
				return FolderRecord{}, ErrFolderCycle
			}
			seen[cur] = true
			var parent string
			var del sql.NullString
			err := tx.QueryRowContext(ctx, `SELECT parent_id, deleted_at FROM folders WHERE id = ?`, cur).Scan(&parent, &del)
			if err != nil || del.Valid {
				return FolderRecord{}, ErrFolderNotFound
			}
			cur = parent
		}
	}

	var sets []string
	var args []any
	if name != nil {
		sets = append(sets, `name = ?`)
		args = append(args, cleanName)
	}
	if newParentID != nil {
		sets = append(sets, `parent_id = ?`)
		args = append(args, parentTrim)
	}
	if visibility != nil {
		sets = append(sets, `visibility = ?`)
		args = append(args, vis)
	}
	if len(sets) > 0 {
		sets = append(sets, `updated_at = ?`)
		args = append(args, time.Now().UTC().Format(time.RFC3339), id)
		if _, err := tx.ExecContext(ctx, `UPDATE folders SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			return FolderRecord{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return FolderRecord{}, err
	}
	return d.GetActiveFolder(ctx, id)
}

func (d *DB) RenameFolder(ctx context.Context, id, name string) (FolderRecord, error) {
	return d.UpdateFolder(ctx, id, &name, nil, nil)
}

// MoveFolder reparents a folder with strict cycle protection inside a single transaction.
func (d *DB) MoveFolder(ctx context.Context, id, newParentID string) (FolderRecord, error) {
	return d.UpdateFolder(ctx, id, nil, &newParentID, nil)
}

func collectFolderSubtreeTx(ctx context.Context, tx *sql.Tx, rootID string) ([]string, error) {
	ids := []string{rootID}
	seen := map[string]bool{rootID: true}
	for i := 0; i < len(ids); i++ {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM folders WHERE parent_id = ?`, ids[i])
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var child string
			if err := rows.Scan(&child); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[child] {
				seen[child] = true
				ids = append(ids, child)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return ids, nil
}

// TrashFolder soft-deletes a folder, all nested subfolders, and all files inside them atomically.
// Returns the IDs of all trashed files so callers can invalidate metadata cache immediately.
func (d *DB) TrashFolder(ctx context.Context, id string, purgeAt time.Time) ([]string, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var del sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT deleted_at FROM folders WHERE id = ?`, id).Scan(&del); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFolderNotFound
		}
		return nil, err
	}
	if del.Valid {
		// Idempotent: concurrent or repeated soft-delete on an already-trashed folder succeeds as a no-op.
		return nil, nil
	}
	folderIDs, err := collectFolderSubtreeTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	purgeStr := purgeAt.UTC().Format(time.RFC3339)
	ph := strings.TrimRight(strings.Repeat("?,", len(folderIDs)), ",")
	fArgs := make([]any, 0, len(folderIDs)+2)
	fArgs = append(fArgs, nowStr, purgeStr)
	idArgs := make([]any, len(folderIDs))
	for i, fid := range folderIDs {
		fArgs = append(fArgs, fid)
		idArgs[i] = fid
	}

	// Collect affected file IDs first for cache invalidation.
	rows, err := tx.QueryContext(ctx, `SELECT id FROM files WHERE deleted_at IS NULL AND folder_id IN (`+ph+`)`, idArgs...)
	if err != nil {
		return nil, err
	}
	var fileIDs []string
	for rows.Next() {
		var fid string
		if err := rows.Scan(&fid); err != nil {
			rows.Close()
			return nil, err
		}
		fileIDs = append(fileIDs, fid)
	}
	rows.Close()

	if _, err := tx.ExecContext(ctx, `UPDATE folders SET deleted_at = ?, trash_purge_at = ? WHERE deleted_at IS NULL AND id IN (`+ph+`)`, fArgs...); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET deleted_at = ?, trash_purge_at = ?, pre_trash_folder_id = folder_id WHERE deleted_at IS NULL AND folder_id IN (`+ph+`)`, fArgs...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d.bumpUsage()
	return fileIDs, nil
}

// RestoreFolder restores a trashed folder, its descendants, and their trashed files.
// If the original parent folder is no longer active, the restored folder is placed at root.
func (d *DB) RestoreFolder(ctx context.Context, id string) ([]string, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var parentID string
	var del sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT parent_id, deleted_at FROM folders WHERE id = ?`, id).Scan(&parentID, &del); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFolderNotFound
		}
		return nil, err
	}
	if !del.Valid {
		return nil, nil
	}

	// If parent is gone or trashed, re-root the restored folder.
	if parentID != "" {
		var parentActive int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, parentID).Scan(&parentActive)
		if parentActive == 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE folders SET parent_id = '' WHERE id = ?`, id); err != nil {
				return nil, err
			}
		}
	}

	folderIDs, err := collectFolderSubtreeTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(folderIDs)), ",")
	idArgs := make([]any, len(folderIDs))
	for i, fid := range folderIDs {
		idArgs[i] = fid
	}

	// Restore only items that were trashed in the same folder-delete operation (matching deleted_at),
	// so separately trashed child files/subfolders remain in Trash.
	matchArgs := make([]any, 0, len(folderIDs)+1)
	matchArgs = append(matchArgs, del.String)
	matchArgs = append(matchArgs, idArgs...)

	rows, err := tx.QueryContext(ctx, `SELECT id FROM files WHERE deleted_at = ? AND folder_id IN (`+ph+`)`, matchArgs...)
	if err != nil {
		return nil, err
	}
	var fileIDs []string
	for rows.Next() {
		var fid string
		if err := rows.Scan(&fid); err != nil {
			rows.Close()
			return nil, err
		}
		fileIDs = append(fileIDs, fid)
	}
	rows.Close()

	if _, err := tx.ExecContext(ctx, `UPDATE folders SET deleted_at = NULL, trash_purge_at = NULL WHERE deleted_at = ? AND id IN (`+ph+`)`, matchArgs...); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET deleted_at = NULL, trash_purge_at = NULL WHERE deleted_at = ? AND folder_id IN (`+ph+`)`, matchArgs...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d.bumpUsage()
	return fileIDs, nil
}

// ListFolderSubtreeFileIDs returns all file IDs inside folder id and its descendants.
func (d *DB) ListFolderSubtreeFileIDs(ctx context.Context, id string) ([]string, []string, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	folderIDs, err := collectFolderSubtreeTx(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(folderIDs)), ",")
	args := make([]any, len(folderIDs))
	for i, fid := range folderIDs {
		args[i] = fid
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM files WHERE folder_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, nil, err
	}
	var fileIDs []string
	for rows.Next() {
		var fid string
		if err := rows.Scan(&fid); err != nil {
			rows.Close()
			return nil, nil, err
		}
		fileIDs = append(fileIDs, fid)
	}
	rows.Close()
	return folderIDs, fileIDs, nil
}

func (d *DB) DeleteFoldersByIDs(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	_, err := d.sql.ExecContext(ctx, `DELETE FROM folders WHERE id IN (`+ph+`)`, args...)
	return err
}

func (d *DB) MoveFilesToFolder(ctx context.Context, fileIDs []string, folderID string) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	folderID = strings.TrimSpace(folderID)
	if folderID != "" {
		if _, err := d.GetActiveFolder(ctx, folderID); err != nil {
			return 0, ErrFolderNotFound
		}
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(fileIDs)), ",")
	args := make([]any, 0, len(fileIDs)+1)
	args = append(args, folderID)
	for _, id := range fileIDs {
		args = append(args, id)
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET folder_id = ? WHERE deleted_at IS NULL AND id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// --- Tags ---

func (d *DB) ListTags(ctx context.Context, q string) ([]TagRecord, error) {
	return d.ListTagsForOwner(ctx, "", q)
}

func (d *DB) ListTagsForOwner(ctx context.Context, ownerID, q string) ([]TagRecord, error) {
	q = strings.TrimSpace(q)
	var where []string
	var args []any
	if ownerID != "" {
		where = append(where, `t.owner_id = ?`)
		args = append(args, ownerID)
	}
	if q != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		where = append(where, `t.name LIKE ? ESCAPE '\'`)
		args = append(args, "%"+esc+"%")
	}
	query := `
SELECT t.id, t.owner_id, t.name, t.color, t.created_at,
       (SELECT COUNT(1) FROM file_tags ft JOIN files f ON f.id = ft.file_id WHERE ft.tag_id = t.id AND f.deleted_at IS NULL)
FROM tags t`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY LOWER(t.name) ASC`
	rows, err := d.readSQL.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TagRecord, 0)
	for rows.Next() {
		var t TagRecord
		var created string
		if err := rows.Scan(&t.ID, &t.OwnerID, &t.Name, &t.Color, &created, &t.FileCount); err != nil {
			return nil, err
		}
		t.CreatedAt, _ = parseRFC3339Fast(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) GetTag(ctx context.Context, id string) (TagRecord, error) {
	var t TagRecord
	var created string
	err := d.readSQL.QueryRowContext(ctx, `SELECT id, owner_id, name, color, created_at FROM tags WHERE id = ?`, id).
		Scan(&t.ID, &t.OwnerID, &t.Name, &t.Color, &created)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TagRecord{}, ErrNotFound
		}
		return TagRecord{}, err
	}
	t.CreatedAt, _ = parseRFC3339Fast(created)
	return t, nil
}

func (d *DB) CreateTag(ctx context.Context, name, color string) (TagRecord, error) {
	return d.CreateTagForOwner(ctx, DefaultAdminID, name, color)
}

func (d *DB) CreateTagForOwner(ctx context.Context, ownerID, name, color string) (TagRecord, error) {
	clean, err := cleanLabel(name, 48)
	if err != nil {
		return TagRecord{}, err
	}
	if ownerID == "" {
		ownerID = DefaultAdminID
	}
	color = strings.ToLower(strings.TrimSpace(color))
	if _, ok := allowedTagColors[color]; !ok {
		return TagRecord{}, ErrInvalidColor
	}
	id, err := genID12()
	if err != nil {
		return TagRecord{}, err
	}
	now := time.Now().UTC()
	_, err = d.sql.ExecContext(ctx, `INSERT INTO tags (id, owner_id, name, color, created_at) VALUES (?, ?, ?, ?, ?)`, id, ownerID, clean, color, now.Format(time.RFC3339))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return TagRecord{}, ErrTagExists
		}
		return TagRecord{}, err
	}
	return TagRecord{ID: id, OwnerID: ownerID, Name: clean, Color: color, CreatedAt: now}, nil
}

func (d *DB) UpdateTag(ctx context.Context, id string, name, color *string) (TagRecord, error) {
	var sets []string
	var args []any
	if name != nil {
		clean, err := cleanLabel(*name, 48)
		if err != nil {
			return TagRecord{}, err
		}
		sets = append(sets, "name = ?")
		args = append(args, clean)
	}
	if color != nil {
		c := strings.ToLower(strings.TrimSpace(*color))
		if _, ok := allowedTagColors[c]; !ok {
			return TagRecord{}, ErrInvalidColor
		}
		sets = append(sets, "color = ?")
		args = append(args, c)
	}
	if len(sets) > 0 {
		args = append(args, id)
		res, err := d.sql.ExecContext(ctx, `UPDATE tags SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return TagRecord{}, ErrTagExists
			}
			return TagRecord{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return TagRecord{}, ErrNotFound
		}
	}
	var t TagRecord
	var created string
	err := d.readSQL.QueryRowContext(ctx, `
SELECT t.id, t.name, t.color, t.created_at,
       (SELECT COUNT(1) FROM file_tags ft JOIN files f ON f.id = ft.file_id WHERE ft.tag_id = t.id AND f.deleted_at IS NULL)
FROM tags t WHERE t.id = ?`, id).Scan(&t.ID, &t.Name, &t.Color, &created, &t.FileCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TagRecord{}, ErrNotFound
		}
		return TagRecord{}, err
	}
	t.CreatedAt, _ = parseRFC3339Fast(created)
	return t, nil
}

func (d *DB) DeleteTag(ctx context.Context, id string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_tags WHERE tag_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (d *DB) SetFileTags(ctx context.Context, fileID string, tagIDs []string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_tags WHERE file_id = ?`, fileID); err != nil {
		return err
	}
	for _, tid := range tagIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_tags (file_id, tag_id) SELECT ?, id FROM tags WHERE id = ?`, fileID, tid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) BulkAddTag(ctx context.Context, fileIDs []string, tagID string) (int64, error) {
	if len(fileIDs) == 0 || strings.TrimSpace(tagID) == "" {
		return 0, nil
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var tagExists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM tags WHERE id = ?`, tagID).Scan(&tagExists); err != nil || tagExists == 0 {
		return 0, ErrNotFound
	}
	var count int64
	for _, fid := range fileIDs {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_tags (file_id, tag_id) VALUES (?, ?)`, fid, tagID)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			count++
		}
	}
	return count, tx.Commit()
}

func (d *DB) BulkRemoveTag(ctx context.Context, fileIDs []string, tagID string) (int64, error) {
	if len(fileIDs) == 0 || strings.TrimSpace(tagID) == "" {
		return 0, nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(fileIDs)), ",")
	args := make([]any, 0, len(fileIDs)+1)
	args = append(args, tagID)
	for _, id := range fileIDs {
		args = append(args, id)
	}
	res, err := d.sql.ExecContext(ctx, `DELETE FROM file_tags WHERE tag_id = ? AND file_id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// GetTagsForFiles batch-loads tags for a page of files in one query (no N+1).
func (d *DB) GetTagsForFiles(ctx context.Context, fileIDs []string) (map[string][]TagRecord, error) {
	out := make(map[string][]TagRecord, len(fileIDs))
	if len(fileIDs) == 0 {
		return out, nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(fileIDs)), ",")
	args := make([]any, len(fileIDs))
	for i, id := range fileIDs {
		args[i] = id
	}
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT ft.file_id, t.id, t.name, t.color, t.created_at
FROM file_tags ft
JOIN tags t ON t.id = ft.tag_id
WHERE ft.file_id IN (`+ph+`)
ORDER BY LOWER(t.name) ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var fid string
		var t TagRecord
		var created string
		if err := rows.Scan(&fid, &t.ID, &t.Name, &t.Color, &created); err != nil {
			return nil, err
		}
		t.CreatedAt, _ = parseRFC3339Fast(created)
		out[fid] = append(out[fid], t)
	}
	return out, rows.Err()
}

// --- Favorites ---

func (d *DB) SetFavorite(ctx context.Context, fileID string, fav bool) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET favorite = ? WHERE id = ?`, boolToInt(fav), fileID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	d.bumpUsage()
	return nil
}

func (d *DB) BulkSetFavorite(ctx context.Context, fileIDs []string, fav bool) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(fileIDs)), ",")
	args := make([]any, 0, len(fileIDs)+1)
	args = append(args, boolToInt(fav))
	for _, id := range fileIDs {
		args = append(args, id)
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET favorite = ? WHERE deleted_at IS NULL AND id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	d.bumpUsage()
	return n, nil
}

// --- Trash ---

type TrashSettings struct {
	Enabled          bool  `json:"enabled"`
	RetentionDays    int   `json:"retention_days"`
	MaxRetentionDays int   `json:"max_retention_days"`
	TrashBytes       int64 `json:"trash_bytes"`
	TrashCount       int64 `json:"trash_count"`
}

func (d *DB) GetTrashSettings(ctx context.Context) TrashSettings {
	ts := TrashSettings{Enabled: true, RetentionDays: 7, MaxRetentionDays: 30}
	if settings, err := d.GetAllSettings(ctx); err == nil {
		if v, ok := settings["trash_enabled"]; ok {
			ts.Enabled = v != "false" && v != "0"
		}
		if v := settings["trash_max_retention_days"]; v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 365 {
				ts.MaxRetentionDays = n
			}
		}
		if v := settings["trash_retention_days"]; v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 365 {
				ts.RetentionDays = n
			}
		}
		if ts.RetentionDays > ts.MaxRetentionDays {
			ts.RetentionDays = ts.MaxRetentionDays
		}
	}
	if u, err := d.StorageUsage(ctx); err == nil {
		ts.TrashBytes = u.TrashBytes
		ts.TrashCount = u.TrashCount
	}
	return ts
}

func (d *DB) SaveTrashSettings(ctx context.Context, enabled *bool, retentionDays *int) error {
	return d.SaveTrashPolicy(ctx, enabled, retentionDays, nil)
}

func (d *DB) SaveTrashPolicy(ctx context.Context, enabled *bool, retentionDays *int, maxRetentionDays *int) error {
	cur := d.GetTrashSettings(ctx)
	updates := map[string]string{}
	if enabled != nil {
		if *enabled {
			updates["trash_enabled"] = "true"
		} else {
			updates["trash_enabled"] = "false"
		}
	}
	maxDays := cur.MaxRetentionDays
	if maxRetentionDays != nil {
		maxDays = *maxRetentionDays
		if maxDays < 1 {
			maxDays = 1
		}
		if maxDays > 365 {
			maxDays = 365
		}
		updates["trash_max_retention_days"] = strconv.Itoa(maxDays)
	}
	if retentionDays != nil {
		days := *retentionDays
		if days < 1 {
			days = 1
		}
		if days > maxDays {
			days = maxDays
		}
		updates["trash_retention_days"] = strconv.Itoa(days)
	} else if cur.RetentionDays > maxDays {
		updates["trash_retention_days"] = strconv.Itoa(maxDays)
	}
	if len(updates) == 0 {
		return nil
	}
	return d.SaveSettings(ctx, updates, nil)
}

func (d *DB) TrashFiles(ctx context.Context, ids []string, purgeAt time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	purgeStr := purgeAt.UTC().Format(time.RFC3339)
	ph := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+2)
	args = append(args, nowStr, purgeStr)
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET deleted_at = ?, trash_purge_at = ?, pre_trash_folder_id = folder_id WHERE deleted_at IS NULL AND id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	d.bumpUsage()
	return n, nil
}

// RestoreFiles restores trashed files; if their original folder is no longer active, restores them to root.
func (d *DB) RestoreFiles(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var restored int64
	for _, id := range ids {
		var folderID, preFolder string
		var del sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT folder_id, pre_trash_folder_id, deleted_at FROM files WHERE id = ?`, id).Scan(&folderID, &preFolder, &del)
		if err != nil || !del.Valid {
			continue
		}
		targetFolder := preFolder
		if targetFolder == "" {
			targetFolder = folderID
		}
		if targetFolder != "" {
			var active int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, targetFolder).Scan(&active)
			if active == 0 {
				targetFolder = ""
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE files SET deleted_at = NULL, trash_purge_at = NULL, folder_id = ?, pre_trash_folder_id = '' WHERE id = ?`, targetFolder, id)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			restored++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	d.bumpUsage()
	return restored, nil
}

// ListTrashedExpired returns trashed files whose trash_purge_at <= now.
func (d *DB) ListTrashedExpired(ctx context.Context, now time.Time, limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT `+fileCols+` FROM files
WHERE deleted_at IS NOT NULL AND trash_purge_at IS NOT NULL AND trash_purge_at <= ?
ORDER BY trash_purge_at ASC LIMIT ?`, now.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FileRecord, 0)
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// PurgeExpiredTrashedFolders deletes trashed folders whose trash_purge_at <= now and have no remaining files.
func (d *DB) PurgeExpiredTrashedFolders(ctx context.Context, now time.Time) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `
DELETE FROM folders
WHERE deleted_at IS NOT NULL AND trash_purge_at IS NOT NULL AND trash_purge_at <= ?
  AND NOT EXISTS (SELECT 1 FROM files f WHERE f.folder_id = folders.id)`, now.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ListAllTrashedFileIDs returns IDs of all trashed files (for Empty Trash).
func (d *DB) ListAllTrashedFileIDs(ctx context.Context) ([]string, error) {
	return d.ListTrashedFileIDsByOwner(ctx, "")
}

func (d *DB) ListTrashedFileIDsByOwner(ctx context.Context, ownerID string) ([]string, error) {
	q := `SELECT id FROM files WHERE deleted_at IS NOT NULL`
	var args []any
	if ownerID != "" {
		q += ` AND owner_id = ?`
		args = append(args, ownerID)
	}
	rows, err := d.readSQL.QueryContext(ctx, q, args...)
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

func (d *DB) DeleteAllTrashedFolders(ctx context.Context) error {
	return d.DeleteTrashedFoldersByOwner(ctx, "")
}

type UpdateFileInput struct {
	OriginalName *string
	Pinned       *bool
	ExpiresAt    *time.Time
	ClearExpiry  bool
	Favorite     *bool
	Visibility   *string
	FolderID     *string
	TagIDs       []string // non-nil replaces file tags
}

// UpdateFileAtomic validates and applies all file metadata, favorite, visibility, folder, and tag changes in one transaction.
func (d *DB) UpdateFileAtomic(ctx context.Context, id string, in UpdateFileInput) error {
	var vis string
	if in.Visibility != nil {
		v := strings.ToLower(strings.TrimSpace(*in.Visibility))
		if v != VisibilityPublic && v != VisibilityPrivate {
			return ErrInvalidVisibility
		}
		vis = v
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE id = ?`, id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}

	if in.FolderID != nil {
		fid := strings.TrimSpace(*in.FolderID)
		if fid != "" {
			var active int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, fid).Scan(&active); err != nil {
				return err
			}
			if active == 0 {
				return ErrFolderNotFound
			}
		}
	}

	var sets []string
	var args []any
	if in.OriginalName != nil {
		sets = append(sets, `original_name = ?`)
		args = append(args, *in.OriginalName)
	}
	if in.Pinned != nil {
		sets = append(sets, `pinned = ?`)
		args = append(args, boolToInt(*in.Pinned))
	}
	if in.ClearExpiry {
		sets = append(sets, `expires_at = NULL`)
	} else if in.ExpiresAt != nil {
		sets = append(sets, `expires_at = ?`)
		args = append(args, in.ExpiresAt.UTC().Format(time.RFC3339))
	}
	if in.Favorite != nil {
		sets = append(sets, `favorite = ?`)
		args = append(args, boolToInt(*in.Favorite))
	}
	if in.Visibility != nil {
		sets = append(sets, `visibility = ?`)
		args = append(args, vis)
	}
	if in.FolderID != nil {
		sets = append(sets, `folder_id = ?`)
		args = append(args, strings.TrimSpace(*in.FolderID))
	}

	if len(sets) > 0 {
		args = append(args, id)
		if _, err := tx.ExecContext(ctx, `UPDATE files SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			return err
		}
	}

	if in.TagIDs != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_tags WHERE file_id = ?`, id); err != nil {
			return err
		}
		seen := make(map[string]struct{}, len(in.TagIDs))
		for _, tid := range in.TagIDs {
			tid = strings.TrimSpace(tid)
			if tid == "" {
				continue
			}
			if _, ok := seen[tid]; ok {
				continue
			}
			seen[tid] = struct{}{}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_tags (file_id, tag_id) VALUES (?, ?)`, id, tid); err != nil {
				return err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	d.bumpUsage()
	return nil
}

func (d *DB) DeleteTrashedFoldersByOwner(ctx context.Context, ownerID string) error {
	if ownerID != "" {
		_, err := d.sql.ExecContext(ctx, `DELETE FROM folders WHERE deleted_at IS NOT NULL AND owner_id = ?`, ownerID)
		return err
	}
	_, err := d.sql.ExecContext(ctx, `DELETE FROM folders WHERE deleted_at IS NOT NULL`)
	return err
}
