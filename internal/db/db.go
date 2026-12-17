package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("record not found")

type FileRecord struct {
	ID           string     `json:"id"`
	Bucket       string     `json:"bucket"`
	Filename     string     `json:"filename"`
	Ext          string     `json:"ext"`
	Kind         string     `json:"kind"`
	OriginalName string     `json:"original_name"`
	MIMEType     string     `json:"mime_type"`
	Size         int64      `json:"size"`
	UploadedAt   time.Time  `json:"uploaded_at"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	StorageType  string     `json:"storage_type"`
	StoragePath  string     `json:"storage_path"`
	ETag         string     `json:"etag,omitempty"`
	Pinned       bool       `json:"pinned"`
	SHA256       string     `json:"sha256,omitempty"`
	Width        int        `json:"width,omitempty"`
	Height       int        `json:"height,omitempty"`
	DurationMs   int64      `json:"duration_ms,omitempty"`
	ThumbPath    string     `json:"thumb_path,omitempty"`
	ThumbSize    int64      `json:"thumb_size,omitempty"`
	Language     string     `json:"language,omitempty"`
	IsNote       bool       `json:"is_note"`
	Views        int64      `json:"views"`
	Downloads    int64      `json:"downloads"`
}

type BlobRecord struct {
	SHA256      string
	StorageType string
	StoragePath string
	Bucket      string
	Filename    string
	Size        int64
	CreatedAt   time.Time
}

type UploadSession struct {
	ID            string    `json:"id"`
	OriginalName  string    `json:"original_name"`
	TotalSize     int64     `json:"total_size"`
	UploadedBytes int64     `json:"uploaded_bytes"`
	ChunkSize     int64     `json:"chunk_size"`
	StorageTarget string    `json:"storage_target"`
	RetentionDays int       `json:"retention_days"`
	Pinned        bool      `json:"pinned"`
	TempPath      string    `json:"-"`
	OwnerHash     string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Prefix     string     `json:"prefix"`
	Scopes     string     `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	Revoked    bool       `json:"revoked"`
}

type TrafficBucket struct {
	BucketTS   int64 `json:"bucket_ts"`
	BytesIn    int64 `json:"bytes_in"`
	BytesOut   int64 `json:"bytes_out"`
	Uploads    int64 `json:"uploads"`
	Downloads  int64 `json:"downloads"`
	Views      int64 `json:"views"`
	Errors     int64 `json:"errors"`
	LocalBytes int64 `json:"local_bytes"`
	OCIBytes   int64 `json:"oci_bytes"`
}

type ListFilter struct {
	Query       string
	Kind        string // "all", "image", "video", "audio", "text", "code", "pdf", "archive", "file", "note"
	StorageType string // "", "all", "local", "oci"
	PinnedOnly  bool
	SortBy      string // "date", "name", "size", "expiry"
	SortDir     string // "desc", "asc"
	Limit       int
	Offset      int
}

type StorageUsage struct {
	LocalBytes         int64            `json:"local_bytes"`
	LocalPhysicalBytes int64            `json:"local_physical_bytes"`
	LocalCount         int64            `json:"local_count"`
	OCIBytes           int64            `json:"oci_bytes"`
	OCIPhysicalBytes   int64            `json:"oci_physical_bytes"`
	OCICount           int64            `json:"oci_count"`
	TotalBytes         int64            `json:"total_bytes"`
	TotalPhysicalBytes int64            `json:"total_physical_bytes"`
	TotalCount         int64            `json:"total_count"`
	ThumbBytes         int64            `json:"thumb_bytes"`
	PinnedBytes        int64            `json:"pinned_bytes"`
	PinnedCount        int64            `json:"pinned_count"`
	ExpiringSoonBytes  int64            `json:"expiring_soon_bytes"`
	ExpiringSoonCount  int64            `json:"expiring_soon_count"`
	TempUploadBytes    int64            `json:"temp_upload_bytes"`
	ByKind             map[string]int64 `json:"by_kind"`
	ByKindBytes        map[string]int64 `json:"by_kind_bytes"`
}

type DB struct {
	sql     *sql.DB // write pool (MaxOpenConns=1)
	readSQL *sql.DB // concurrent WAL read pool (query_only=ON)
	path    string

	// Prepared statements for hot read/write paths
	stmtGetByID          *sql.Stmt
	stmtGetByBucketName  *sql.Stmt
	stmtExistsID         *sql.Stmt
	stmtFindBlob         *sql.Stmt
	stmtFindTokenByHash  *sql.Stmt
	stmtListDefault      *sql.Stmt
	stmtCountAll         *sql.Stmt
	stmtTopFiles         *sql.Stmt
	stmtQueryTraffic     *sql.Stmt
	stmtUsageSummary     *sql.Stmt
	stmtUsagePhysical    *sql.Stmt
	stmtUsageByKind      *sql.Stmt
	stmtUsageTemp        *sql.Stmt
	stmtAdvanceSession   *sql.Stmt

	// Generation-invalidated StorageUsage cache
	usageGen         atomic.Uint64
	usageMu          sync.Mutex
	cachedUsage      StorageUsage
	cachedUsageGen   uint64
	cachedUsageAt    time.Time
	cachedUsageValid bool
}

func Open(path string) (*DB, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	writeDSN := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=wal_autocheckpoint(1000)&_pragma=cache_size(-2000)&_pragma=temp_store(FILE)&_pragma=mmap_size(0)", path)
	sqldb, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqldb.SetMaxOpenConns(1)
	sqldb.SetMaxIdleConns(1)
	sqldb.SetConnMaxLifetime(0)

	if err := sqldb.Ping(); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		_ = os.Chmod(path, 0o600)
	}

	readSQL := sqldb
	if path != ":memory:" && !strings.HasPrefix(path, "file::memory:") {
		readDSN := fmt.Sprintf("file:%s?_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-2000)&_pragma=temp_store(FILE)&_pragma=mmap_size(0)", path)
		rdb, err := sql.Open("sqlite", readDSN)
		if err != nil {
			_ = sqldb.Close()
			return nil, fmt.Errorf("open sqlite read pool: %w", err)
		}
		rdb.SetMaxOpenConns(4)
		rdb.SetMaxIdleConns(2)
		rdb.SetConnMaxLifetime(0)
		if err := rdb.Ping(); err != nil {
			_ = rdb.Close()
			_ = sqldb.Close()
			return nil, fmt.Errorf("ping sqlite read pool: %w", err)
		}
		readSQL = rdb
	}

	d := &DB{sql: sqldb, readSQL: readSQL, path: path}
	if err := d.migrate(); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	if err := d.ensurePerfIndexes(); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("sqlite perf indexes: %w", err)
	}
	if err := d.prepareStmts(); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("sqlite prepare: %w", err)
	}
	return d, nil
}

func (d *DB) Close() error {
	for _, st := range []*sql.Stmt{
		d.stmtGetByID, d.stmtGetByBucketName, d.stmtExistsID,
		d.stmtFindBlob, d.stmtFindTokenByHash, d.stmtListDefault,
		d.stmtCountAll, d.stmtTopFiles, d.stmtQueryTraffic,
		d.stmtUsageSummary, d.stmtUsagePhysical, d.stmtUsageByKind,
		d.stmtUsageTemp, d.stmtAdvanceSession,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
	if d.readSQL != nil && d.readSQL != d.sql {
		_ = d.readSQL.Close()
	}
	if d.sql != nil {
		return d.sql.Close()
	}
	return nil
}

func (d *DB) bumpUsage() {
	d.usageGen.Add(1)
}

func (d *DB) Path() string {
	return d.path
}

type migration struct {
	version int
	stmts   []string
}

var migrations = []migration{
	{
		version: 1,
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS files (
				id TEXT PRIMARY KEY,
				bucket TEXT NOT NULL,
				filename TEXT NOT NULL,
				original_name TEXT NOT NULL,
				mime_type TEXT NOT NULL,
				size INTEGER NOT NULL,
				uploaded_at TEXT NOT NULL,
				expires_at TEXT,
				storage_type TEXT NOT NULL,
				storage_path TEXT NOT NULL,
				etag TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_files_bucket_filename ON files(bucket, filename)`,
			`CREATE INDEX IF NOT EXISTS idx_files_uploaded_at ON files(uploaded_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_files_expires_at ON files(expires_at)`,
			`CREATE INDEX IF NOT EXISTS idx_files_storage_type ON files(storage_type)`,
		},
	},
	{
		version: 2,
		stmts: []string{
			// Additive, rollback-safe column additions on existing files table
			`ALTER TABLE files ADD COLUMN ext TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE files ADD COLUMN kind TEXT NOT NULL DEFAULT 'file'`,
			`ALTER TABLE files ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN sha256 TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE files ADD COLUMN width INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN height INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN duration_ms INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN thumb_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE files ADD COLUMN thumb_size INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN language TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE files ADD COLUMN is_note INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN views INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE files ADD COLUMN downloads INTEGER NOT NULL DEFAULT 0`,

			// Backfill ext and kind for pre-existing v1 rows
			`UPDATE files SET ext = LOWER(REPLACE(SUBSTR(filename, INSTR(filename, '.') + 1), '.', '')) WHERE ext = '' AND INSTR(filename, '.') > 0`,
			`UPDATE files SET kind = CASE
				WHEN mime_type LIKE 'image/%' THEN 'image'
				WHEN mime_type LIKE 'video/%' THEN 'video'
				WHEN mime_type LIKE 'audio/%' THEN 'audio'
				WHEN mime_type = 'application/pdf' THEN 'pdf'
				WHEN mime_type LIKE 'text/%' THEN 'text'
				ELSE 'file'
			END WHERE kind = 'file'`,

			`CREATE INDEX IF NOT EXISTS idx_files_sha256 ON files(sha256)`,
			`CREATE INDEX IF NOT EXISTS idx_files_kind ON files(kind)`,
			`CREATE INDEX IF NOT EXISTS idx_files_pinned ON files(pinned)`,
			`CREATE INDEX IF NOT EXISTS idx_files_views ON files(views DESC)`,
			// Allow multiple deduplicated logical records to point to the same physical bucket/filename
			`DROP INDEX IF EXISTS idx_files_bucket_filename`,
			`CREATE INDEX IF NOT EXISTS idx_files_bucket_filename_v2 ON files(bucket, filename)`,

			// Physical content deduplication registry
			`CREATE TABLE IF NOT EXISTS blobs (
				sha256 TEXT NOT NULL,
				storage_type TEXT NOT NULL,
				storage_path TEXT NOT NULL,
				bucket TEXT NOT NULL,
				filename TEXT NOT NULL,
				size INTEGER NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (sha256, storage_type)
			)`,

			// Resumable upload sessions
			`CREATE TABLE IF NOT EXISTS upload_sessions (
				id TEXT PRIMARY KEY,
				original_name TEXT NOT NULL,
				total_size INTEGER NOT NULL,
				uploaded_bytes INTEGER NOT NULL DEFAULT 0,
				chunk_size INTEGER NOT NULL,
				storage_target TEXT NOT NULL,
				retention_days INTEGER NOT NULL DEFAULT 30,
				pinned INTEGER NOT NULL DEFAULT 0,
				temp_path TEXT NOT NULL,
				owner_hash TEXT NOT NULL,
				created_at TEXT NOT NULL,
				expires_at TEXT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_upload_sessions_expires ON upload_sessions(expires_at)`,

			// Scoped API tokens
			`CREATE TABLE IF NOT EXISTS api_tokens (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				token_hash TEXT NOT NULL UNIQUE,
				prefix TEXT NOT NULL,
				scopes TEXT NOT NULL DEFAULT 'upload',
				created_at TEXT NOT NULL,
				expires_at TEXT,
				last_used_at TEXT,
				revoked INTEGER NOT NULL DEFAULT 0
			)`,

			// Aggregated hourly traffic & storage history
			`CREATE TABLE IF NOT EXISTS traffic_buckets (
				bucket_ts INTEGER PRIMARY KEY,
				bytes_in INTEGER NOT NULL DEFAULT 0,
				bytes_out INTEGER NOT NULL DEFAULT 0,
				uploads INTEGER NOT NULL DEFAULT 0,
				downloads INTEGER NOT NULL DEFAULT 0,
				views INTEGER NOT NULL DEFAULT 0,
				errors INTEGER NOT NULL DEFAULT 0,
				local_bytes INTEGER NOT NULL DEFAULT 0,
				oci_bytes INTEGER NOT NULL DEFAULT 0
			)`,
		},
	},
	{
		version: 3,
		stmts: []string{
			// Runtime application settings for self-hosted Setup Wizard & Storage management
			`CREATE TABLE IF NOT EXISTS app_settings (
				key TEXT PRIMARY KEY,
				value TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`,
		},
	},
}

func (d *DB) migrate() error {
	if _, err := d.sql.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	for _, m := range migrations {
		var count int
		if err := d.sql.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, m.version).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		tx, err := d.sql.Begin()
		if err != nil {
			return err
		}
		for _, stmt := range m.stmts {
			if _, err := tx.Exec(stmt); err != nil {
				// Ignore duplicate column error if partially applied previously
				if strings.Contains(err.Error(), "duplicate column name") {
					continue
				}
				_ = tx.Rollback()
				return fmt.Errorf("migration v%d (%s): %w", m.version, stmt[:min(40, len(stmt))], err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.version, time.Now().UTC().Format(time.RFC3339)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensurePerfIndexes() error {
	stmts := []string{
		`CREATE INDEX IF NOT EXISTS idx_files_pinned_uploaded ON files(pinned DESC, uploaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_files_storage_path ON files(storage_type, storage_path)`,
	}
	for _, s := range stmts {
		if _, err := d.sql.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) prepareStmts() error {
	var err error
	prepRead := func(q string) *sql.Stmt {
		if err != nil {
			return nil
		}
		var s *sql.Stmt
		s, err = d.readSQL.Prepare(q)
		return s
	}
	prepWrite := func(q string) *sql.Stmt {
		if err != nil {
			return nil
		}
		var s *sql.Stmt
		s, err = d.sql.Prepare(q)
		return s
	}

	d.stmtGetByID = prepRead(`SELECT ` + fileCols + ` FROM files WHERE id = ?`)
	d.stmtGetByBucketName = prepRead(`SELECT ` + fileCols + ` FROM files WHERE bucket = ? AND filename = ?`)
	d.stmtExistsID = prepRead(`SELECT COUNT(1) FROM files WHERE id = ?`)
	d.stmtFindBlob = prepRead(`SELECT sha256, storage_type, storage_path, bucket, filename, size, created_at FROM blobs WHERE sha256 = ? AND storage_type = ?`)
	d.stmtFindTokenByHash = prepRead(`SELECT id, name, token_hash, prefix, scopes, created_at, expires_at, last_used_at, revoked FROM api_tokens WHERE token_hash = ?`)
	d.stmtListDefault = prepRead(`SELECT ` + fileCols + ` FROM files ORDER BY pinned DESC, uploaded_at DESC LIMIT ? OFFSET ?`)
	d.stmtCountAll = prepRead(`SELECT COUNT(1) FROM files`)
	d.stmtTopFiles = prepRead(`SELECT ` + fileCols + ` FROM files ORDER BY (views + downloads) DESC, uploaded_at DESC LIMIT ?`)
	d.stmtQueryTraffic = prepRead(`SELECT bucket_ts, bytes_in, bytes_out, uploads, downloads, views, errors, local_bytes, oci_bytes FROM traffic_buckets WHERE bucket_ts >= ? ORDER BY bucket_ts ASC`)
	d.stmtUsageSummary = prepRead(`
SELECT
	COALESCE(SUM(CASE WHEN storage_type = 'local' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN storage_type = 'local' THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN storage_type = 'oci' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN storage_type = 'oci' THEN size ELSE 0 END), 0),
	COUNT(1),
	COALESCE(SUM(size), 0),
	COALESCE(SUM(thumb_size), 0),
	COALESCE(SUM(CASE WHEN pinned = 1 THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN pinned = 1 THEN size ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ? THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ? THEN size ELSE 0 END), 0)
FROM files`)
	d.stmtUsagePhysical = prepRead(`
SELECT storage_type, COALESCE(SUM(sz), 0) FROM (
	SELECT storage_type, storage_path, MAX(size) AS sz FROM files GROUP BY storage_type, storage_path
) GROUP BY storage_type`)
	d.stmtUsageByKind = prepRead(`SELECT kind, COUNT(1), COALESCE(SUM(size), 0) FROM files GROUP BY kind`)
	d.stmtUsageTemp = prepRead(`SELECT COALESCE(SUM(uploaded_bytes), 0) FROM upload_sessions`)
	d.stmtAdvanceSession = prepWrite(`UPDATE upload_sessions SET uploaded_bytes = ? WHERE id = ? AND uploaded_bytes = ?`)
	return err
}

// Backup creates a consistent snapshot using SQLite VACUUM INTO and verifies its integrity.
func (d *DB) Backup(ctx context.Context, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return err
	}
	_ = os.Remove(destPath)
	if _, err := d.sql.ExecContext(ctx, `VACUUM INTO ?`, destPath); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	if err := os.Chmod(destPath, 0o600); err != nil {
		return err
	}
	// Verify integrity of the backup file
	verifyDB, err := sql.Open("sqlite", "file:"+destPath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open backup for verify: %w", err)
	}
	defer verifyDB.Close()
	var res string
	if err := verifyDB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("integrity_check: %w", err)
	}
	if strings.ToLower(res) != "ok" {
		return fmt.Errorf("backup integrity check failed: %s", res)
	}
	return nil
}

const fileCols = `id, bucket, filename, ext, kind, original_name, mime_type, size, uploaded_at, expires_at, storage_type, storage_path, etag, pinned, sha256, width, height, duration_ms, thumb_path, thumb_size, language, is_note, views, downloads`

func (d *DB) InsertFile(ctx context.Context, f FileRecord) error {
	var exp sql.NullString
	if f.ExpiresAt != nil {
		exp = sql.NullString{String: f.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO files (`+fileCols+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO NOTHING
`,
		f.ID, f.Bucket, f.Filename, f.Ext, f.Kind, f.OriginalName, f.MIMEType, f.Size,
		f.UploadedAt.UTC().Format(time.RFC3339), exp, f.StorageType, f.StoragePath, f.ETag,
		boolToInt(f.Pinned), f.SHA256, f.Width, f.Height, f.DurationMs, f.ThumbPath, f.ThumbSize,
		f.Language, boolToInt(f.IsNote), f.Views, f.Downloads,
	)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

func (d *DB) ExistsID(ctx context.Context, id string) (bool, error) {
	var n int
	err := d.stmtExistsID.QueryRowContext(ctx, id).Scan(&n)
	return n > 0, err
}

func (d *DB) GetByID(ctx context.Context, id string) (FileRecord, error) {
	row := d.stmtGetByID.QueryRowContext(ctx, id)
	return scanFile(row)
}

func (d *DB) GetByBucketAndName(ctx context.Context, bucket, filename string) (FileRecord, error) {
	row := d.stmtGetByBucketName.QueryRowContext(ctx, bucket, filename)
	return scanFile(row)
}

func (d *DB) GetByIDs(ctx context.Context, ids []string) ([]FileRecord, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := d.readSQL.QueryContext(ctx, `SELECT `+fileCols+` FROM files WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FileRecord, 0, len(ids))
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (d *DB) UpdateFileMetadata(ctx context.Context, id string, originalName *string, pinned *bool, expiresAt *time.Time, clearExpiry bool) error {
	var sets []string
	var args []any
	if originalName != nil {
		sets = append(sets, "original_name = ?")
		args = append(args, *originalName)
	}
	if pinned != nil {
		sets = append(sets, "pinned = ?")
		args = append(args, boolToInt(*pinned))
	}
	if clearExpiry {
		sets = append(sets, "expires_at = NULL")
	} else if expiresAt != nil {
		sets = append(sets, "expires_at = ?")
		args = append(args, expiresAt.UTC().Format(time.RFC3339))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	res, err := d.sql.ExecContext(ctx, `UPDATE files SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	d.bumpUsage()
	return nil
}

func (d *DB) UpdateFileMediaInfo(ctx context.Context, id string, width, height int, durationMs int64, thumbPath string, thumbSize int64) error {
	_, err := d.sql.ExecContext(ctx, `
UPDATE files SET width = ?, height = ?, duration_ms = ?, thumb_path = ?, thumb_size = ? WHERE id = ?`,
		width, height, durationMs, thumbPath, thumbSize, id)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

func (d *DB) UpdateFileStorage(ctx context.Context, id, storageType, storagePath, bucket, filename, etag string) error {
	_, err := d.sql.ExecContext(ctx, `
UPDATE files SET storage_type = ?, storage_path = ?, bucket = ?, filename = ?, etag = ? WHERE id = ?`,
		storageType, storagePath, bucket, filename, etag, id)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

func (d *DB) DeleteByID(ctx context.Context, id string) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

// DeleteFileAndReleaseBlob atomically removes a file record and its blob entry if no other file references it.
// Returns shouldDeletePhysical=true only when physical object deletion is safe.
func (d *DB) DeleteFileAndReleaseBlob(ctx context.Context, id string) (shouldDeletePhysical bool, err error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	var storageType, storagePath string
	err = tx.QueryRowContext(ctx, `SELECT storage_type, storage_path FROM files WHERE id = ?`, id).Scan(&storageType, &storagePath)
	if err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	var refs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE storage_type = ? AND storage_path = ?`, storageType, storagePath).Scan(&refs); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	unused := refs == 0
	if unused && storagePath != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM blobs WHERE storage_type = ? AND storage_path = ?`, storageType, storagePath); err != nil {
			_ = tx.Rollback()
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	d.bumpUsage()
	return unused, nil
}

// CountBlobRefs returns how many file records reference the same physical storage path.
func (d *DB) CountBlobRefs(ctx context.Context, storageType, storagePath string) (int, error) {
	var n int
	err := d.readSQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE storage_type = ? AND storage_path = ?`, storageType, storagePath).Scan(&n)
	return n, err
}

func (d *DB) FindBlob(ctx context.Context, sha256Hex, storageType string) (BlobRecord, error) {
	if sha256Hex == "" {
		return BlobRecord{}, ErrNotFound
	}
	var b BlobRecord
	var created string
	err := d.stmtFindBlob.QueryRowContext(ctx, sha256Hex, storageType).Scan(
		&b.SHA256, &b.StorageType, &b.StoragePath, &b.Bucket, &b.Filename, &b.Size, &created,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BlobRecord{}, ErrNotFound
		}
		return BlobRecord{}, err
	}
	b.CreatedAt, _ = parseRFC3339Fast(created)
	return b, nil
}

func (d *DB) UpsertBlob(ctx context.Context, b BlobRecord) error {
	if b.SHA256 == "" {
		return nil
	}
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO blobs (sha256, storage_type, storage_path, bucket, filename, size, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(sha256, storage_type) DO NOTHING`,
		b.SHA256, b.StorageType, b.StoragePath, b.Bucket, b.Filename, b.Size, b.CreatedAt.UTC().Format(time.RFC3339))
	return err
}

func (d *DB) DeleteBlobIfUnused(ctx context.Context, storageType, storagePath string) (bool, error) {
	refs, err := d.CountBlobRefs(ctx, storageType, storagePath)
	if err != nil {
		return false, err
	}
	if refs > 0 {
		return false, nil
	}
	_, _ = d.sql.ExecContext(ctx, `DELETE FROM blobs WHERE storage_type = ? AND storage_path = ?`, storageType, storagePath)
	return true, nil
}

func (d *DB) ListFiles(ctx context.Context, filter ListFilter) ([]FileRecord, int, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 60
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	qTrim := strings.TrimSpace(filter.Query)
	if qTrim == "" &&
		(filter.Kind == "" || filter.Kind == "all") &&
		(filter.StorageType != "local" && filter.StorageType != "oci") &&
		!filter.PinnedOnly &&
		(filter.SortBy == "" || filter.SortBy == "date") &&
		strings.ToLower(filter.SortDir) != "asc" {
		var total int
		if err := d.stmtCountAll.QueryRowContext(ctx).Scan(&total); err != nil {
			return nil, 0, err
		}
		rows, err := d.stmtListDefault.QueryContext(ctx, filter.Limit, filter.Offset)
		if err != nil {
			return nil, 0, err
		}
		defer rows.Close()
		out := make([]FileRecord, 0, min(filter.Limit, max(total, 1)))
		for rows.Next() {
			rec, err := scanFile(rows)
			if err != nil {
				return nil, 0, err
			}
			out = append(out, rec)
		}
		return out, total, rows.Err()
	}

	var conds []string
	var args []any

	if qTrim != "" {
		like := "%" + qTrim + "%"
		conds = append(conds, `(original_name LIKE ? OR filename LIKE ? OR id LIKE ? OR language LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	if filter.Kind != "" && filter.Kind != "all" {
		if filter.Kind == "note" {
			conds = append(conds, `is_note = 1`)
		} else {
			conds = append(conds, `kind = ?`)
			args = append(args, filter.Kind)
		}
	}
	if filter.StorageType == "local" || filter.StorageType == "oci" {
		conds = append(conds, `storage_type = ?`)
		args = append(args, filter.StorageType)
	}
	if filter.PinnedOnly {
		conds = append(conds, `pinned = 1`)
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := d.readSQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM files `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	dir := "DESC"
	if strings.ToLower(filter.SortDir) == "asc" {
		dir = "ASC"
	}
	orderCol := "uploaded_at"
	switch filter.SortBy {
	case "name":
		orderCol = "LOWER(original_name)"
	case "size":
		orderCol = "size"
	case "expiry":
		orderCol = "CASE WHEN expires_at IS NULL THEN '9999' ELSE expires_at END"
	}

	query := `SELECT ` + fileCols + ` FROM files ` + where + ` ORDER BY pinned DESC, ` + orderCol + ` ` + dir + ` LIMIT ? OFFSET ?`
	queryArgs := make([]any, 0, len(args)+2)
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, filter.Limit, filter.Offset)

	rows, err := d.readSQL.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]FileRecord, 0, min(filter.Limit, max(total, 1)))
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, rec)
	}
	return out, total, rows.Err()
}

func (d *DB) ListExpired(ctx context.Context, now time.Time, limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT `+fileCols+`
FROM files
WHERE pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ?
ORDER BY expires_at ASC
LIMIT ?`, now.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FileRecord
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func cloneStorageUsage(u StorageUsage) StorageUsage {
	out := u
	out.ByKind = make(map[string]int64, len(u.ByKind))
	for k, v := range u.ByKind {
		out.ByKind[k] = v
	}
	out.ByKindBytes = make(map[string]int64, len(u.ByKindBytes))
	for k, v := range u.ByKindBytes {
		out.ByKindBytes[k] = v
	}
	return out
}

func (d *DB) StorageUsage(ctx context.Context) (StorageUsage, error) {
	gen := d.usageGen.Load()
	d.usageMu.Lock()
	if d.cachedUsageValid && d.cachedUsageGen == gen && time.Since(d.cachedUsageAt) < 2*time.Second {
		res := cloneStorageUsage(d.cachedUsage)
		d.usageMu.Unlock()
		return res, nil
	}
	d.usageMu.Unlock()

	u := StorageUsage{
		ByKind:      make(map[string]int64, 8),
		ByKindBytes: make(map[string]int64, 8),
	}

	soon := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	if err := d.stmtUsageSummary.QueryRowContext(ctx, soon, soon).Scan(
		&u.LocalCount,
		&u.LocalBytes,
		&u.OCICount,
		&u.OCIBytes,
		&u.TotalCount,
		&u.TotalBytes,
		&u.ThumbBytes,
		&u.PinnedCount,
		&u.PinnedBytes,
		&u.ExpiringSoonCount,
		&u.ExpiringSoonBytes,
	); err != nil {
		return u, err
	}

	if pRows, err := d.stmtUsagePhysical.QueryContext(ctx); err == nil {
		for pRows.Next() {
			var st string
			var sz int64
			if pRows.Scan(&st, &sz) == nil {
				if st == "local" {
					u.LocalPhysicalBytes = sz
				} else if st == "oci" {
					u.OCIPhysicalBytes = sz
				}
				u.TotalPhysicalBytes += sz
			}
		}
		_ = pRows.Close()
	}

	_ = d.stmtUsageTemp.QueryRowContext(ctx).Scan(&u.TempUploadBytes)

	if kRows, err := d.stmtUsageByKind.QueryContext(ctx); err == nil {
		for kRows.Next() {
			var k string
			var cnt, sz int64
			if kRows.Scan(&k, &cnt, &sz) == nil {
				u.ByKind[k] = cnt
				u.ByKindBytes[k] = sz
			}
		}
		_ = kRows.Close()
	}

	d.usageMu.Lock()
	if d.usageGen.Load() == gen {
		d.cachedUsage = cloneStorageUsage(u)
		d.cachedUsageGen = gen
		d.cachedUsageAt = time.Now()
		d.cachedUsageValid = true
	}
	d.usageMu.Unlock()

	return u, nil
}

// --- Upload Sessions (Resumable Uploads) ---

func (d *DB) CreateUploadSession(ctx context.Context, s UploadSession) error {
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO upload_sessions (id, original_name, total_size, uploaded_bytes, chunk_size, storage_target, retention_days, pinned, temp_path, owner_hash, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.OriginalName, s.TotalSize, s.UploadedBytes, s.ChunkSize, s.StorageTarget,
		s.RetentionDays, boolToInt(s.Pinned), s.TempPath, s.OwnerHash,
		s.CreatedAt.UTC().Format(time.RFC3339), s.ExpiresAt.UTC().Format(time.RFC3339),
	)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

func (d *DB) GetUploadSession(ctx context.Context, id string) (UploadSession, error) {
	var s UploadSession
	var pinned int
	var created, expires string
	err := d.readSQL.QueryRowContext(ctx, `
SELECT id, original_name, total_size, uploaded_bytes, chunk_size, storage_target, retention_days, pinned, temp_path, owner_hash, created_at, expires_at
FROM upload_sessions WHERE id = ?`, id).Scan(
		&s.ID, &s.OriginalName, &s.TotalSize, &s.UploadedBytes, &s.ChunkSize, &s.StorageTarget,
		&s.RetentionDays, &pinned, &s.TempPath, &s.OwnerHash, &created, &expires,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UploadSession{}, ErrNotFound
		}
		return UploadSession{}, err
	}
	s.Pinned = pinned != 0
	s.CreatedAt, _ = parseRFC3339Fast(created)
	s.ExpiresAt, _ = parseRFC3339Fast(expires)
	return s, nil
}

func (d *DB) AdvanceUploadSession(ctx context.Context, id string, expectedOffset, newOffset int64) (bool, error) {
	res, err := d.stmtAdvanceSession.ExecContext(ctx, newOffset, id, expectedOffset)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		d.bumpUsage()
	}
	return n > 0, nil
}

func (d *DB) DeleteUploadSession(ctx context.Context, id string) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM upload_sessions WHERE id = ?`, id)
	if err == nil {
		d.bumpUsage()
	}
	return err
}

func (d *DB) ListExpiredUploadSessions(ctx context.Context, now time.Time) ([]UploadSession, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT id, original_name, total_size, uploaded_bytes, chunk_size, storage_target, retention_days, pinned, temp_path, owner_hash, created_at, expires_at
FROM upload_sessions WHERE expires_at <= ?`, now.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UploadSession
	for rows.Next() {
		var s UploadSession
		var pinned int
		var created, expires string
		if err := rows.Scan(&s.ID, &s.OriginalName, &s.TotalSize, &s.UploadedBytes, &s.ChunkSize, &s.StorageTarget, &s.RetentionDays, &pinned, &s.TempPath, &s.OwnerHash, &created, &expires); err != nil {
			return nil, err
		}
		s.Pinned = pinned != 0
		s.CreatedAt, _ = parseRFC3339Fast(created)
		s.ExpiresAt, _ = parseRFC3339Fast(expires)
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- API Tokens ---

func (d *DB) CreateAPIToken(ctx context.Context, t APIToken) error {
	var exp sql.NullString
	if t.ExpiresAt != nil {
		exp = sql.NullString{String: t.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO api_tokens (id, name, token_hash, prefix, scopes, created_at, expires_at, revoked)
VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		t.ID, t.Name, t.TokenHash, t.Prefix, t.Scopes, t.CreatedAt.UTC().Format(time.RFC3339), exp)
	return err
}

func (d *DB) FindAPITokenByHash(ctx context.Context, hash string) (APIToken, error) {
	var t APIToken
	var created string
	var exp, lastUsed sql.NullString
	var revoked int
	err := d.stmtFindTokenByHash.QueryRowContext(ctx, hash).Scan(
		&t.ID, &t.Name, &t.TokenHash, &t.Prefix, &t.Scopes, &created, &exp, &lastUsed, &revoked,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return APIToken{}, ErrNotFound
		}
		return APIToken{}, err
	}
	t.CreatedAt, _ = parseRFC3339Fast(created)
	if exp.Valid {
		if v, ok := parseRFC3339Fast(exp.String); ok {
			t.ExpiresAt = &v
		}
	}
	if lastUsed.Valid {
		if v, ok := parseRFC3339Fast(lastUsed.String); ok {
			t.LastUsedAt = &v
		}
	}
	t.Revoked = revoked != 0
	return t, nil
}

func (d *DB) TouchAPIToken(ctx context.Context, id string) {
	_, _ = d.sql.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339), id)
}

func (d *DB) ListAPITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT id, name, token_hash, prefix, scopes, created_at, expires_at, last_used_at, revoked
FROM api_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]APIToken, 0)
	for rows.Next() {
		var t APIToken
		var created string
		var exp, lastUsed sql.NullString
		var revoked int
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenHash, &t.Prefix, &t.Scopes, &created, &exp, &lastUsed, &revoked); err != nil {
			return nil, err
		}
		t.CreatedAt, _ = parseRFC3339Fast(created)
		if exp.Valid {
			if v, ok := parseRFC3339Fast(exp.String); ok {
				t.ExpiresAt = &v
			}
		}
		if lastUsed.Valid {
			if v, ok := parseRFC3339Fast(lastUsed.String); ok {
				t.LastUsedAt = &v
			}
		}
		t.Revoked = revoked != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) RenameAPIToken(ctx context.Context, id, name string) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE api_tokens SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) RevokeAPIToken(ctx context.Context, id string) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE api_tokens SET revoked = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Analytics / Traffic Buckets ---

func (d *DB) FlushTraffic(ctx context.Context, b TrafficBucket, viewDeltas, dlDeltas map[string]int64) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO traffic_buckets (bucket_ts, bytes_in, bytes_out, uploads, downloads, views, errors, local_bytes, oci_bytes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bucket_ts) DO UPDATE SET
	bytes_in = bytes_in + excluded.bytes_in,
	bytes_out = bytes_out + excluded.bytes_out,
	uploads = uploads + excluded.uploads,
	downloads = downloads + excluded.downloads,
	views = views + excluded.views,
	errors = errors + excluded.errors,
	local_bytes = excluded.local_bytes,
	oci_bytes = excluded.oci_bytes`,
		b.BucketTS, b.BytesIn, b.BytesOut, b.Uploads, b.Downloads, b.Views, b.Errors, b.LocalBytes, b.OCIBytes)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for id, delta := range viewDeltas {
		if delta > 0 {
			_, _ = tx.ExecContext(ctx, `UPDATE files SET views = views + ? WHERE id = ?`, delta, id)
		}
	}
	for id, delta := range dlDeltas {
		if delta > 0 {
			_, _ = tx.ExecContext(ctx, `UPDATE files SET downloads = downloads + ? WHERE id = ?`, delta, id)
		}
	}
	// Prune traffic buckets older than 90 days
	cutoff := time.Now().UTC().Add(-90 * 24 * time.Hour).Unix()
	_, _ = tx.ExecContext(ctx, `DELETE FROM traffic_buckets WHERE bucket_ts < ?`, cutoff)
	return tx.Commit()
}

func (d *DB) QueryTraffic(ctx context.Context, sinceTS int64) ([]TrafficBucket, error) {
	rows, err := d.stmtQueryTraffic.QueryContext(ctx, sinceTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrafficBucket, 0, 24)
	for rows.Next() {
		var b TrafficBucket
		if err := rows.Scan(&b.BucketTS, &b.BytesIn, &b.BytesOut, &b.Uploads, &b.Downloads, &b.Views, &b.Errors, &b.LocalBytes, &b.OCIBytes); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (d *DB) TopFiles(ctx context.Context, limit int) ([]FileRecord, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	rows, err := d.stmtTopFiles.QueryContext(ctx, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FileRecord, 0, limit)
	for rows.Next() {
		rec, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

// parseRFC3339Fast parses "2006-01-02T15:04:05Z" with zero allocations, falling back to time.Parse.
func parseRFC3339Fast(s string) (time.Time, bool) {
	if len(s) == 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' && s[13] == ':' && s[16] == ':' && s[19] == 'Z' {
		d2 := func(i int) (int, bool) {
			a, b := s[i], s[i+1]
			if a < '0' || a > '9' || b < '0' || b > '9' {
				return 0, false
			}
			return int(a-'0')*10 + int(b-'0'), true
		}
		yHi, ok0 := d2(0)
		yLo, ok1 := d2(2)
		mon, ok2 := d2(5)
		day, ok3 := d2(8)
		hr, ok4 := d2(11)
		mn, ok5 := d2(14)
		sc, ok6 := d2(17)
		if ok0 && ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && mon >= 1 && mon <= 12 && day >= 1 && day <= 31 && hr <= 23 && mn <= 59 && sc <= 59 {
			return time.Date(yHi*100+yLo, time.Month(mon), day, hr, mn, sc, 0, time.UTC), true
		}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func scanFile(s scanner) (FileRecord, error) {
	var rec FileRecord
	var uploadedStr string
	var expiresStr sql.NullString
	var pinned, isNote int

	err := s.Scan(
		&rec.ID, &rec.Bucket, &rec.Filename, &rec.Ext, &rec.Kind,
		&rec.OriginalName, &rec.MIMEType, &rec.Size, &uploadedStr, &expiresStr,
		&rec.StorageType, &rec.StoragePath, &rec.ETag, &pinned, &rec.SHA256,
		&rec.Width, &rec.Height, &rec.DurationMs, &rec.ThumbPath, &rec.ThumbSize,
		&rec.Language, &isNote, &rec.Views, &rec.Downloads,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FileRecord{}, ErrNotFound
		}
		return FileRecord{}, err
	}
	rec.Pinned = pinned != 0
	rec.IsNote = isNote != 0
	if t, ok := parseRFC3339Fast(uploadedStr); ok {
		rec.UploadedAt = t
	}
	if expiresStr.Valid && expiresStr.String != "" {
		if t, ok := parseRFC3339Fast(expiresStr.String); ok {
			rec.ExpiresAt = &t
		}
	}
	return rec, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- Application Settings (Setup Wizard & Runtime Storage Config) ---

func (d *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := d.readSQL.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return val, true, nil
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339))
	return err
}

func (d *DB) DeleteSetting(ctx context.Context, key string) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key)
	return err
}

func (d *DB) GetAllSettings(ctx context.Context) (map[string]string, error) {
	rows, err := d.readSQL.QueryContext(ctx, `SELECT key, value FROM app_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (d *DB) CountByStorageType(ctx context.Context, storageType string) (int64, error) {
	var n int64
	err := d.readSQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM files WHERE storage_type = ?`, storageType).Scan(&n)
	return n, err
}
