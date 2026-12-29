package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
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
	PendingRow   int64      `json:"-"`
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
	ThumbPath                string     `json:"thumb_path,omitempty"`
	ThumbSize                int64      `json:"thumb_size,omitempty"`
	MediaFormat              string     `json:"media_format,omitempty"`
	VideoCodec               string     `json:"video_codec,omitempty"`
	AudioCodec               string     `json:"audio_codec,omitempty"`
	FPS                      float64    `json:"fps,omitempty"`
	Bitrate                  int64      `json:"bitrate,omitempty"`
	SampleRate               int        `json:"sample_rate,omitempty"`
	ArchiveEntries           int        `json:"archive_entries,omitempty"`
	ArchiveUncompressedBytes int64      `json:"archive_uncompressed_bytes,omitempty"`
	Language                 string     `json:"language,omitempty"`
	IsNote           bool       `json:"is_note"`
	Views            int64      `json:"views"`
	Downloads        int64      `json:"downloads"`
	FolderID         string     `json:"folder_id,omitempty"`
	Favorite         bool       `json:"favorite"`
	DeletedAt        *time.Time `json:"deleted_at,omitempty"`
	TrashPurgeAt     *time.Time `json:"trash_purge_at,omitempty"`
	PreTrashFolderID string     `json:"-"`
	Visibility       string     `json:"visibility"`
	OwnerID          string     `json:"owner_id,omitempty"`
}

type FolderRecord struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ParentID       string     `json:"parent_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
	TrashPurgeAt   *time.Time `json:"trash_purge_at,omitempty"`
	FileCount      int64      `json:"file_count"`
	SubfolderCount int64      `json:"subfolder_count"`
	Visibility     string     `json:"visibility"`
	OwnerID        string     `json:"owner_id,omitempty"`
}

type TagRecord struct {
	ID        string    `json:"id"`
	OwnerID   string    `json:"owner_id,omitempty"`
	Name      string    `json:"name"`
	Color     string    `json:"color,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	FileCount int64     `json:"file_count"`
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
	FolderID      string    `json:"folder_id,omitempty"`
	OwnerID       string    `json:"owner_id,omitempty"`
	TempPath      string    `json:"-"`
	OwnerHash     string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type APIToken struct {
	ID         string     `json:"id"`
	OwnerID    string     `json:"owner_id,omitempty"`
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
	OwnerID      string // when set, restricts results to files owned by this user
	Query        string
	Kind         string // "all", "image", "video", "audio", "text", "code", "pdf", "archive", "file", "note"
	StorageType  string // "", "all", "local", "oci"
	FolderID     string // "" = ignore folder, "root" = root only, or folder ID
	TagIDs       []string
	FavoriteOnly bool
	PinnedOnly   bool
	TrashedOnly  bool
	DateFrom     string // YYYY-MM-DD or RFC3339
	DateTo       string // YYYY-MM-DD or RFC3339
	MinSize      int64
	MaxSize      int64
	SortBy       string // "date", "name", "size", "expiry", "deleted"
	SortDir      string // "desc", "asc"
	Limit        int
	Offset       int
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
	TrashBytes         int64            `json:"trash_bytes"`
	TrashCount         int64            `json:"trash_count"`
	FavoritesCount     int64            `json:"favorites_count"`
	TempUploadBytes    int64            `json:"temp_upload_bytes"`
	PendingDeleteCount int64            `json:"pending_delete_count"`
	PendingDeleteBytes int64            `json:"pending_delete_bytes"`
	DedupSavedBytes    int64            `json:"dedup_saved_bytes"`
	LocalFreeBytes     int64            `json:"local_free_bytes"`
	ByKind             map[string]int64 `json:"by_kind"`
	ByKindBytes        map[string]int64 `json:"by_kind_bytes"`
}

type DB struct {
	// Operation admission only. Never hold this mutex across object I/O.
	objects          sync.Mutex
	active           int
	writes, removals [64]sync.Mutex
	destinations     atomic.Pointer[destinations]
	sessions         [64]sync.Mutex
	blobs            [64]sync.Mutex
	sql              *sql.DB // write pool (MaxOpenConns=1)
	readSQL          *sql.DB // concurrent WAL read pool (query_only=ON)
	path             string

	// Prepared statements for hot read/write paths
	stmtGetByID         *sql.Stmt
	stmtGetByBucketName *sql.Stmt
	stmtExistsID        *sql.Stmt
	stmtFindBlob        *sql.Stmt
	stmtFindTokenByHash *sql.Stmt
	stmtListDefault     *sql.Stmt
	stmtCountAll        *sql.Stmt
	stmtTopFiles        *sql.Stmt
	stmtQueryTraffic    *sql.Stmt
	stmtUsageSummary    *sql.Stmt
	stmtUsagePhysical   *sql.Stmt
	stmtUsageByKind     *sql.Stmt
	stmtUsageTemp       *sql.Stmt
	stmtAdvanceSession  *sql.Stmt

	// Generation-invalidated StorageUsage cache
	usageGen         atomic.Uint64
	usageMu          sync.Mutex
	cachedUsage      StorageUsage
	cachedUsageGen   uint64
	cachedUsageAt    time.Time
	cachedUsageValid bool
}

func databaseURI(path string) (string, error) {
	uri := path
	if path == ":memory:" {
		uri = "file::memory:"
	} else if !strings.HasPrefix(path, "file:") {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		uri = (&url.URL{Scheme: "file", Path: abs}).String()
	}
	separator := "?"
	if strings.Contains(uri, "?") {
		separator = "&"
	}

	return uri + separator, nil
}

// BackupExisting reads the source as-is. The previous binary must be able to
// use the rollback copy even when the new server migrates settings on startup.
func BackupExisting(ctx context.Context, path, dest string) error {
	uri, err := databaseURI(path)
	if err != nil {
		return err
	}
	source, err := sql.Open("sqlite", uri+"mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer source.Close()
	return (&DB{sql: source}).Backup(ctx, dest)
}

func Open(path string) (*DB, error) {
	uri, err := databaseURI(path)
	if err != nil {
		return nil, err
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	// A committed move may immediately delete its source on another device.
	// Persist the WAL before acknowledging that ownership transfer.
	writeDSN := uri + "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)&_pragma=secure_delete(ON)&_pragma=foreign_keys(ON)&_pragma=wal_autocheckpoint(1000)&_pragma=cache_size(-2000)&_pragma=temp_store(FILE)&_pragma=mmap_size(0)"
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
	if path != ":memory:" && !strings.HasPrefix(path, "file::memory:") && !strings.Contains(uri, "mode=memory") {
		readDSN := uri + "_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-2000)&_pragma=temp_store(FILE)&_pragma=mmap_size(0)"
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
	if strings.HasPrefix(path, "file:") {
		var physical string
		if e := sqldb.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&physical); e != nil {
			d.Close()
			return nil, e
		}
		if physical != "" {
			d.path = physical
			if e := os.Chmod(physical, 0600); e != nil {
				d.Close()
				return nil, e
			}
		}
	}
	if err := d.migrate(); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	if err := d.migrateSecrets(); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate S3 credentials: %w", err)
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
	{version: 4, stmts: []string{`CREATE TABLE IF NOT EXISTS pending_deletes(storage_type TEXT NOT NULL,bucket TEXT NOT NULL,filename TEXT NOT NULL, PRIMARY KEY(storage_type,bucket,filename))`}},
	{version: 5, stmts: []string{
		`ALTER TABLE pending_deletes ADD COLUMN destination TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE pending_deletes ADD COLUMN size INTEGER NOT NULL DEFAULT -1`,
		`CREATE INDEX idx_pending_filename ON pending_deletes(filename,destination)`,
	}},
	{version: 6, stmts: []string{
		`CREATE TABLE IF NOT EXISTS folders (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted_at TEXT,
			trash_purge_at TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS tags (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE COLLATE NOCASE,
			color TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS file_tags (
			file_id TEXT NOT NULL,
			tag_id TEXT NOT NULL,
			PRIMARY KEY (file_id, tag_id)
		)`,
		`ALTER TABLE files ADD COLUMN folder_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE files ADD COLUMN deleted_at TEXT`,
		`ALTER TABLE files ADD COLUMN trash_purge_at TEXT`,
		`ALTER TABLE files ADD COLUMN pre_trash_folder_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE upload_sessions ADD COLUMN folder_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_folders_parent_deleted ON folders(parent_id, deleted_at, name)`,
		`CREATE INDEX IF NOT EXISTS idx_files_deleted_folder ON files(deleted_at, folder_id, uploaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_files_favorite ON files(favorite, deleted_at, uploaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_files_trash_purge ON files(deleted_at, trash_purge_at)`,
		`CREATE INDEX IF NOT EXISTS idx_file_tags_tag ON file_tags(tag_id, file_id)`,
	}},
	{version: 7, stmts: []string{
		`ALTER TABLE files ADD COLUMN visibility TEXT NOT NULL DEFAULT 'public'`,
		`ALTER TABLE files ADD COLUMN owner_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE folders ADD COLUMN visibility TEXT NOT NULL DEFAULT 'public'`,
		`ALTER TABLE folders ADD COLUMN owner_id TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS share_links (
			id TEXT PRIMARY KEY,
			token TEXT NOT NULL UNIQUE,
			slug TEXT UNIQUE COLLATE NOCASE,
			target_type TEXT NOT NULL,
			target_id TEXT NOT NULL,
			owner_id TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL DEFAULT '',
			expires_at TEXT,
			max_downloads INTEGER NOT NULL DEFAULT 0,
			download_count INTEGER NOT NULL DEFAULT 0,
			view_count INTEGER NOT NULL DEFAULT 0,
			revoked_at TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_accessed_at TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_share_links_target ON share_links(target_type, target_id, revoked_at)`,
		`CREATE INDEX IF NOT EXISTS idx_share_links_token ON share_links(token)`,
		`CREATE INDEX IF NOT EXISTS idx_share_links_slug ON share_links(slug)`,
		`CREATE INDEX IF NOT EXISTS idx_files_visibility ON files(visibility, deleted_at)`,
		`CREATE INDEX IF NOT EXISTS idx_folders_visibility ON folders(visibility, deleted_at)`,
	}},
	{version: 8, stmts: []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'user',
			quota_bytes INTEGER NOT NULL DEFAULT 0,
			disabled INTEGER NOT NULL DEFAULT 0,
			session_epoch TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS invites (
			id TEXT PRIMARY KEY,
			code TEXT NOT NULL UNIQUE,
			role TEXT NOT NULL DEFAULT 'user',
			quota_bytes INTEGER NOT NULL DEFAULT 0,
			created_by TEXT NOT NULL,
			used_by TEXT NOT NULL DEFAULT '',
			expires_at TEXT,
			used_at TEXT,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS folder_shares (
			folder_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			permission TEXT NOT NULL DEFAULT 'view',
			granted_by TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (folder_id, user_id),
			FOREIGN KEY (folder_id) REFERENCES folders(id) ON DELETE CASCADE,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`ALTER TABLE api_tokens ADD COLUMN owner_id TEXT NOT NULL DEFAULT 'admin'`,
		`ALTER TABLE upload_sessions ADD COLUMN owner_id TEXT NOT NULL DEFAULT 'admin'`,
		`CREATE TABLE IF NOT EXISTS tags_v8 (
			id TEXT PRIMARY KEY,
			owner_id TEXT NOT NULL DEFAULT 'admin',
			name TEXT NOT NULL COLLATE NOCASE,
			color TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE(owner_id, name)
		)`,
		`INSERT INTO tags_v8 (id, owner_id, name, color, created_at)
		 SELECT id, 'admin', name, color, created_at FROM tags`,
		`DROP TABLE tags`,
		`ALTER TABLE tags_v8 RENAME TO tags`,
		`UPDATE files SET owner_id = 'admin' WHERE owner_id = ''`,
		`UPDATE folders SET owner_id = 'admin' WHERE owner_id = ''`,
		`UPDATE share_links SET owner_id = 'admin' WHERE owner_id = ''`,
		`UPDATE api_tokens SET owner_id = 'admin' WHERE owner_id = ''`,
		`UPDATE upload_sessions SET owner_id = 'admin' WHERE owner_id = ''`,
		`INSERT OR IGNORE INTO users (id, username, password_hash, role, quota_bytes, disabled, session_epoch, created_at, updated_at)
		 VALUES ('admin', 'admin', '', 'admin', 0, 0, '', datetime('now'), datetime('now'))`,
		`CREATE INDEX IF NOT EXISTS idx_tags_owner ON tags(owner_id, name)`,
		`CREATE INDEX IF NOT EXISTS idx_files_owner_deleted ON files(owner_id, deleted_at, uploaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_folders_owner_parent ON folders(owner_id, parent_id, deleted_at)`,
		`CREATE INDEX IF NOT EXISTS idx_share_links_owner ON share_links(owner_id, target_type, target_id)`,
		`CREATE INDEX IF NOT EXISTS idx_api_tokens_owner ON api_tokens(owner_id, revoked)`,
		`CREATE INDEX IF NOT EXISTS idx_folder_shares_user ON folder_shares(user_id, folder_id)`,
		`CREATE INDEX IF NOT EXISTS idx_upload_sessions_owner ON upload_sessions(owner_id, expires_at)`,
	}},
	{version: 9, stmts: []string{
		`ALTER TABLE users ADD COLUMN trash_enabled INTEGER`,
		`ALTER TABLE users ADD COLUMN trash_retention_days INTEGER`,
		`CREATE TABLE IF NOT EXISTS admin_audit_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			admin_id TEXT NOT NULL,
			admin_username TEXT NOT NULL DEFAULT '',
			target_user_id TEXT NOT NULL,
			target_username TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			object_type TEXT NOT NULL DEFAULT '',
			object_id TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT 'ok',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_admin_audit_created ON admin_audit_log(created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_admin_audit_target ON admin_audit_log(target_user_id, created_at DESC)`,
	}},
	{version: 10, stmts: []string{
		// Replace idx_files_owner_deleted with a composite covering default sort (pinned DESC, uploaded_at DESC)
		// to eliminate TEMP B-TREE sorting on owner file listings, plus covering (owner_id, size) for quota SUM.
		`DROP INDEX IF EXISTS idx_files_owner_deleted`,
		`CREATE INDEX IF NOT EXISTS idx_files_owner_deleted_pinned ON files(owner_id, deleted_at, pinned DESC, uploaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_files_owner_size ON files(owner_id, size)`,
	}},
	{version: 11, stmts: []string{
		`ALTER TABLE files ADD COLUMN media_format TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN video_codec TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN audio_codec TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN fps REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE files ADD COLUMN bitrate INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE files ADD COLUMN sample_rate INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE files ADD COLUMN archive_entries INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE files ADD COLUMN archive_uncompressed_bytes INTEGER NOT NULL DEFAULT 0`,
	}},
	{version: 12, stmts: []string{
		`CREATE TABLE IF NOT EXISTS passkeys (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			credential_id TEXT NOT NULL UNIQUE,
			public_key_spki BLOB NOT NULL,
			alg INTEGER NOT NULL,
			sign_count INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL DEFAULT '',
			transports TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			last_used_at TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_passkeys_user ON passkeys(user_id, created_at DESC)`,
	}},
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
	d.stmtGetByBucketName = prepRead(`SELECT ` + fileCols + ` FROM files WHERE bucket = ? AND filename = ? ORDER BY (deleted_at IS NULL) DESC LIMIT 1`)
	d.stmtExistsID = prepRead(`SELECT COUNT(1) FROM files WHERE id = ?`)
	d.stmtFindBlob = prepRead(`SELECT sha256, storage_type, storage_path, bucket, filename, size, created_at FROM blobs WHERE sha256 = ? AND storage_type = ?`)
	d.stmtFindTokenByHash = prepRead(`SELECT id, owner_id, name, token_hash, prefix, scopes, created_at, expires_at, last_used_at, revoked FROM api_tokens WHERE token_hash = ?`)
	d.stmtListDefault = prepRead(`SELECT ` + fileCols + ` FROM files WHERE deleted_at IS NULL ORDER BY pinned DESC, uploaded_at DESC LIMIT ? OFFSET ?`)
	d.stmtCountAll = prepRead(`SELECT COUNT(1) FROM files WHERE deleted_at IS NULL`)
	d.stmtTopFiles = prepRead(`SELECT ` + fileCols + ` FROM files WHERE deleted_at IS NULL ORDER BY (views + downloads) DESC, uploaded_at DESC LIMIT ?`)
	d.stmtQueryTraffic = prepRead(`SELECT bucket_ts, bytes_in, bytes_out, uploads, downloads, views, errors, local_bytes, oci_bytes FROM traffic_buckets WHERE bucket_ts >= ? ORDER BY bucket_ts ASC`)
	d.stmtUsageSummary = prepRead(`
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
FROM files`)
	d.stmtUsagePhysical = prepRead(`
SELECT storage_type, COALESCE(SUM(sz), 0) FROM (
	SELECT storage_type, storage_path, MAX(size) AS sz FROM (
 SELECT storage_type,storage_path,size FROM files
 UNION ALL
 SELECT storage_type,bucket||'/'||filename,MAX(size,0) FROM pending_deletes WHERE storage_type='local'
 ) GROUP BY storage_type,storage_path
) GROUP BY storage_type`)
	d.stmtUsageByKind = prepRead(`SELECT kind, COUNT(1), COALESCE(SUM(size), 0) FROM files WHERE deleted_at IS NULL GROUP BY kind`)
	d.stmtUsageTemp = prepRead(`SELECT COALESCE(SUM(uploaded_bytes), 0) FROM upload_sessions`)
	d.stmtAdvanceSession = prepWrite(`UPDATE upload_sessions SET uploaded_bytes = ? WHERE id = ? AND uploaded_bytes = ?`)
	return err
}

// Backup creates a consistent snapshot using SQLite VACUUM INTO and verifies its integrity.
func (d *DB) Backup(ctx context.Context, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(destPath); !os.IsNotExist(err) {
		return os.ErrExist
	}
	// Keep incomplete snapshots out of the list and prune policy.
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".claudy-snapshot-*")
	if err != nil {
		return err
	}
	path := tmp.Name()
	defer os.Remove(path)
	if err = tmp.Close(); err != nil {
		return err
	}
	if _, err := d.sql.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	// Verify integrity of the backup file
	if err := VerifyBackupFile(ctx, path); err != nil {
		return err
	}
	return os.Link(path, destPath)
}

// VerifyBackupFile opens a SQLite snapshot read-only and verifies PRAGMA integrity_check.
func VerifyBackupFile(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&immutable=1"}
	verifyDB, err := sql.Open("sqlite", uri.String())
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
	return verifyDB.Close()
}

const fileCols = `id, bucket, filename, ext, kind, original_name, mime_type, size, uploaded_at, expires_at, storage_type, storage_path, etag, pinned, sha256, width, height, duration_ms, thumb_path, thumb_size, media_format, video_codec, audio_codec, fps, bitrate, sample_rate, archive_entries, archive_uncompressed_bytes, language, is_note, views, downloads, folder_id, favorite, deleted_at, trash_purge_at, pre_trash_folder_id, visibility, owner_id`

func (d *DB) InsertFile(ctx context.Context, f FileRecord) error { return d.CommitFile(ctx, f, "") }

func (d *DB) CommitFile(ctx context.Context, f FileRecord, session string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = registerBlob(ctx, tx, f); err != nil {
		return err
	}
	if session != "" {
		res, e := tx.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id=?", session)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
	}

	var exp, del, purge sql.NullString
	if f.ExpiresAt != nil {
		exp = sql.NullString{String: f.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}
	if f.DeletedAt != nil {
		del = sql.NullString{String: f.DeletedAt.UTC().Format(time.RFC3339), Valid: true}
	}
	if f.TrashPurgeAt != nil {
		purge = sql.NullString{String: f.TrashPurgeAt.UTC().Format(time.RFC3339), Valid: true}
	}
	if f.FolderID != "" {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM folders WHERE id = ? AND deleted_at IS NULL`, f.FolderID).Scan(&active); err != nil {
			return err
		}
		if active == 0 {
			return ErrFolderNotFound
		}
	}

	vis := NormalizeVisibility(f.Visibility)
	ownerID := f.OwnerID
	if ownerID == "" {
		ownerID = DefaultAdminID
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO files (`+fileCols+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`,
		f.ID, f.Bucket, f.Filename, f.Ext, f.Kind, f.OriginalName, f.MIMEType, f.Size,
		f.UploadedAt.UTC().Format(time.RFC3339), exp, f.StorageType, f.StoragePath, f.ETag,
		boolToInt(f.Pinned), f.SHA256, f.Width, f.Height, f.DurationMs, f.ThumbPath, f.ThumbSize,
		f.MediaFormat, f.VideoCodec, f.AudioCodec, f.FPS, f.Bitrate, f.SampleRate,
		f.ArchiveEntries, f.ArchiveUncompressedBytes,
		f.Language, boolToInt(f.IsNote), f.Views, f.Downloads,
		f.FolderID, boolToInt(f.Favorite), del, purge, f.PreTrashFolderID,
		vis, ownerID,
	)
	if err == nil {
		err = tx.Commit()
	}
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

// ExistingBucketNames checks which filenames in a bucket already have metadata in SQLite in batches.
func (d *DB) ExistingBucketNames(ctx context.Context, bucket string, names []string) (map[string]bool, error) {
	existing := make(map[string]bool, len(names))
	const batchSize = 500
	for start := 0; start < len(names); start += batchSize {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		end := min(start+batchSize, len(names))
		chunk := names[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, bucket)
		for _, n := range chunk {
			args = append(args, n)
		}
		rows, err := d.readSQL.QueryContext(ctx, `SELECT filename FROM files WHERE bucket = ? AND filename IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return nil, err
			}
			existing[name] = true
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return existing, nil
}

// HasExistingData reports whether the database already contains files, multiple users, or a completed initial sync.
func (d *DB) HasExistingData(ctx context.Context) (bool, error) {
	if v, ok, err := d.GetSetting(ctx, "startup_sync_completed"); err == nil && ok && v == "1" {
		return true, nil
	}
	var hasFile int
	if err := d.readSQL.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM files LIMIT 1)`).Scan(&hasFile); err != nil {
		return false, err
	}
	if hasFile != 0 {
		return true, nil
	}
	var userCount int
	if err := d.readSQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&userCount); err != nil {
		return false, err
	}
	return userCount > 1, nil
}

// UsageGen returns a monotonic counter incremented on storage-mutating DB operations.
func (d *DB) UsageGen() uint64 {
	return d.usageGen.Load()
}

// LocalPhysicalUsedBytes computes only local physical + temp upload bytes for lightweight alert checks.
func (d *DB) LocalPhysicalUsedBytes(ctx context.Context) (int64, error) {
	var localBytes int64
	if err := d.readSQL.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(size), 0)
		FROM (
			SELECT storage_path, MAX(size) AS size
			FROM files
			WHERE storage_type = 'local'
			GROUP BY storage_path
			UNION ALL
			SELECT storage_path, size
			FROM pending_deletes
			WHERE storage_type = 'local' AND size > 0
		)`).Scan(&localBytes); err != nil {
		return 0, err
	}
	legacy, err := d.legacyPendingBytes(ctx)
	if err != nil {
		return 0, err
	}
	var tempBytes int64
	if err := d.stmtUsageTemp.QueryRowContext(ctx).Scan(&tempBytes); err != nil {
		return 0, err
	}
	return localBytes + legacy + tempBytes, nil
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
	result, err := d.sql.ExecContext(ctx, `
UPDATE files SET width = ?, height = ?, duration_ms = ?, thumb_path = ?, thumb_size = ? WHERE id = ?`,
		width, height, durationMs, thumbPath, thumbSize, id)
	if err == nil {
		if n, e := result.RowsAffected(); e != nil {
			return e
		} else if n == 0 {
			return ErrNotFound
		}
	}
	if err == nil {
		d.bumpUsage()
	}
	return err
}

// FileRichMeta holds optional extracted media/archive metadata persisted once per file.
type FileRichMeta struct {
	Width                    int
	Height                   int
	DurationMs               int64
	MediaFormat              string
	VideoCodec               string
	AudioCodec               string
	FPS                      float64
	Bitrate                  int64
	SampleRate               int
	ArchiveEntries           int
	ArchiveUncompressedBytes int64
}

func (d *DB) UpdateFileRichMeta(ctx context.Context, id string, m FileRichMeta) error {
	_, err := d.sql.ExecContext(ctx, `
UPDATE files SET
	width = CASE WHEN ? > 0 THEN ? ELSE width END,
	height = CASE WHEN ? > 0 THEN ? ELSE height END,
	duration_ms = CASE WHEN ? > 0 THEN ? ELSE duration_ms END,
	media_format = CASE WHEN ? != '' THEN ? ELSE media_format END,
	video_codec = CASE WHEN ? != '' THEN ? ELSE video_codec END,
	audio_codec = CASE WHEN ? != '' THEN ? ELSE audio_codec END,
	fps = CASE WHEN ? > 0 THEN ? ELSE fps END,
	bitrate = CASE WHEN ? > 0 THEN ? ELSE bitrate END,
	sample_rate = CASE WHEN ? > 0 THEN ? ELSE sample_rate END,
	archive_entries = CASE WHEN ? > 0 THEN ? ELSE archive_entries END,
	archive_uncompressed_bytes = CASE WHEN ? > 0 THEN ? ELSE archive_uncompressed_bytes END
WHERE id = ?`,
		m.Width, m.Width,
		m.Height, m.Height,
		m.DurationMs, m.DurationMs,
		m.MediaFormat, m.MediaFormat,
		m.VideoCodec, m.VideoCodec,
		m.AudioCodec, m.AudioCodec,
		m.FPS, m.FPS,
		m.Bitrate, m.Bitrate,
		m.SampleRate, m.SampleRate,
		m.ArchiveEntries, m.ArchiveEntries,
		m.ArchiveUncompressedBytes, m.ArchiveUncompressedBytes,
		id)
	return err
}

func (d *DB) MoveFile(ctx context.Context, old, next FileRecord) (bool, error) {
	tx, e := d.sql.BeginTx(ctx, nil)
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, "UPDATE files SET storage_type=?,storage_path=?,bucket=?,filename=?,etag=? WHERE id=? AND storage_type=? AND storage_path=?", next.StorageType, next.StoragePath, next.Bucket, next.Filename, next.ETag, old.ID, old.StorageType, old.StoragePath)
	if e != nil {
		return false, e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, ErrNotFound
	}
	if e = registerBlob(ctx, tx, next); e != nil {
		return false, e
	}
	return d.release(ctx, tx, old)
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
func (d *DB) DeleteFileAndReleaseBlob(ctx context.Context, id string) (bool, error) {
	_, unused, e := d.RemoveRecord(ctx, id, false)
	return unused, e
}

func (d *DB) RemoveRecord(ctx context.Context, id string, expiredOnly bool) (FileRecord, bool, error) {
	return d.removeRecordWhere(ctx, id, expiredOnly, false)
}

// RemoveTrashedExpiredRecord atomically removes a file only if it is still trashed and past trash_purge_at.
func (d *DB) RemoveTrashedExpiredRecord(ctx context.Context, id string) (FileRecord, bool, error) {
	return d.removeRecordWhere(ctx, id, false, true)
}

func (d *DB) removeRecordWhere(ctx context.Context, id string, expiredOnly, trashedExpiredOnly bool) (FileRecord, bool, error) {
	tx, e := d.sql.BeginTx(ctx, nil)
	if e != nil {
		return FileRecord{}, false, e
	}
	defer tx.Rollback()
	query := "SELECT " + fileCols + " FROM files WHERE id=?"
	args := []any{id}
	if expiredOnly {
		query += " AND deleted_at IS NULL AND pinned=0 AND expires_at IS NOT NULL AND expires_at<=?"
		args = append(args, time.Now().UTC().Format(time.RFC3339))
	} else if trashedExpiredOnly {
		query += " AND deleted_at IS NOT NULL AND trash_purge_at IS NOT NULL AND trash_purge_at<=?"
		args = append(args, time.Now().UTC().Format(time.RFC3339))
	}
	f, e := scanFile(tx.QueryRowContext(ctx, query, args...))
	if e != nil {
		return f, false, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM file_tags WHERE file_id=?", id); e != nil {
		return f, false, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM files WHERE id=?", id); e != nil {
		return f, false, e
	}
	unused, e := d.release(ctx, tx, f)
	return f, unused, e
}

func (d *DB) release(ctx context.Context, tx *sql.Tx, f FileRecord) (bool, error) {
	paths := d.physicalPaths(f.StorageType, f.Bucket, f.Filename)
	refs, e := physicalRefs(ctx, tx, f.StorageType, paths)
	if e != nil {
		return false, e
	}
	if refs == 0 {
		if _, e := tx.ExecContext(ctx, "DELETE FROM blobs WHERE storage_type=? AND storage_path IN (?,?,?)", f.StorageType, paths[0], paths[1], paths[2]); e != nil {
			return false, e
		}
		if e := d.enqueue(ctx, tx, f); e != nil {
			return false, e
		}
	}
	if e := tx.Commit(); e != nil {
		return false, e
	}
	d.bumpUsage()
	return refs == 0, nil
}

// A physical key can be reached through several logical categories. Use the
// existing storage_path index for each alias, including inside the writer tx.
type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (d *DB) physicalPaths(kind, bucket, name string) [3]string {
	path := bucket + "/" + name
	paths := [3]string{path, path, path}
	if kind == "oci" {
		dest := d.destination(kind, bucket)
		i := 1
		for _, alias := range []string{"files", "screenshots", "videos"} {
			if alias != bucket && (dest == "" || d.destination(kind, alias) == dest) && i < len(paths) {
				paths[i] = alias + "/" + name
				i++
			}
		}
	}
	return paths
}

func physicalRefs(ctx context.Context, q rowQuery, kind string, paths [3]string) (int, error) {
	var n int
	e := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM files WHERE storage_type=? AND storage_path IN (?,?,?)", kind, paths[0], paths[1], paths[2]).Scan(&n)
	return n, e
}

func (d *DB) CountBlobRefs(ctx context.Context, kind, path string) (int, error) {
	bucket, name, _ := strings.Cut(path, "/")
	return physicalRefs(ctx, d.readSQL, kind, d.physicalPaths(kind, bucket, name))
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

func registerBlob(ctx context.Context, tx *sql.Tx, b FileRecord) error {
	if b.SHA256 == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
 INSERT INTO blobs(sha256,storage_type,storage_path,bucket,filename,size,created_at)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(sha256,storage_type) DO UPDATE SET
 storage_path=excluded.storage_path,bucket=excluded.bucket,filename=excluded.filename,size=excluded.size`, b.SHA256, b.StorageType, b.StoragePath, b.Bucket, b.Filename, b.Size, b.UploadedAt.UTC().Format(time.RFC3339))
	return err
}

func (d *DB) PendingCloud(ctx context.Context) bool {
	var n int
	return d.readSQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM pending_deletes WHERE storage_type='oci'").Scan(&n) != nil || n != 0
}

// Destination snapshots contain no credentials. Unbound v4 rows are kept
// hidden and cannot authorize physical deletion on an arbitrary backend.
type destinations struct {
	local string
	cloud map[string]string
}

func (d *DB) SetDestinations(base string, obj interface{ Destination(string) string }) {
	paths := &destinations{local: base, cloud: make(map[string]string, 3)}
	if obj != nil {
		for _, bucket := range []string{"files", "screenshots", "videos"} {
			paths.cloud[bucket] = obj.Destination(bucket)
		}
	}
	d.destinations.Store(paths)
	d.bumpUsage()
}

func (d *DB) destination(kind, bucket string) string {
	p := d.destinations.Load()
	if p == nil {
		return ""
	}
	if kind == "local" {
		return "local/" + p.local + "/" + bucket
	}
	return p.cloud[bucket]
}

func (d *DB) Pending(ctx context.Context, bucket, name string) bool {
	var n int
	err := d.readSQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_deletes WHERE filename=? AND
 (bucket=? OR (storage_type='oci' AND (destination='' OR destination=?)))`, name, bucket, d.destination("oci", bucket)).Scan(&n)
	return err != nil || n != 0
}

func (d *DB) VerifyDelete(ctx context.Context, f FileRecord, actual string) error {
	var saved string
	if err := d.readSQL.QueryRowContext(ctx, "SELECT destination FROM pending_deletes WHERE storage_type=? AND bucket=? AND filename=?", f.StorageType, f.Bucket, f.Filename).Scan(&saved); err != nil {
		return err
	}
	if saved == "" || saved != actual || saved != d.destination(f.StorageType, f.Bucket) {
		return errors.New("delete deferred: storage destination changed or unknown")
	}
	return nil
}

func (d *DB) PendingDeletes(ctx context.Context) ([]FileRecord, error) {
	return d.PendingAfter(ctx, 0)
}

func (d *DB) PendingAfter(ctx context.Context, after int64) ([]FileRecord, error) {
	rows, e := d.readSQL.QueryContext(ctx, "SELECT rowid,storage_type,bucket,filename,destination FROM pending_deletes WHERE destination!='' AND rowid>? ORDER BY rowid", after)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var files []FileRecord
	for rows.Next() {
		var f FileRecord
		var saved string
		if e := rows.Scan(&f.PendingRow, &f.StorageType, &f.Bucket, &f.Filename, &saved); e != nil {
			return nil, e
		}
		// Suspended jobs must not fill the whole retry batch.
		if saved != d.destination(f.StorageType, f.Bucket) {
			continue
		}
		files = append(files, f)
		if len(files) == 100 {
			break
		}
	}
	return files, rows.Err()
}

func (d *DB) FinishDelete(ctx context.Context, f FileRecord) error {
	_, e := d.sql.ExecContext(ctx, "DELETE FROM pending_deletes WHERE storage_type=? AND bucket=? AND filename=? AND destination=?", f.StorageType, f.Bucket, f.Filename, d.destination(f.StorageType, f.Bucket))
	if e == nil {
		d.bumpUsage()
	}
	return e
}

func (d *DB) enqueue(ctx context.Context, q executor, f FileRecord) error {
	_, e := q.ExecContext(ctx, "INSERT INTO pending_deletes(storage_type,bucket,filename,destination,size) VALUES(?,?,?,?,?)", f.StorageType, f.Bucket, f.Filename, d.destination(f.StorageType, f.Bucket), f.Size)
	return e
}

func (d *DB) QueueDelete(ctx context.Context, f FileRecord) error {
	e := d.enqueue(ctx, d.sql, f)
	if e == nil {
		d.bumpUsage()
	}
	return e
}

// BeginObject pins the configured destinations without serializing transfers.
func (d *DB) BeginObject() func() {
	d.objects.Lock()
	d.active++
	d.objects.Unlock()
	return func() { d.objects.Lock(); d.active--; d.objects.Unlock() }
}

// TryConfigure excludes new admissions until the settings transaction and swap finish.
func (d *DB) TryConfigure() func() {
	d.objects.Lock()
	if d.active != 0 {
		d.objects.Unlock()
		return nil
	}
	return d.objects.Unlock
}

// Lock order: content, target filename, physical removal. Aliased buckets
// deliberately share a filename stripe. Import takes the last two in order.
func (d *DB) LockTarget(name string) func()  { return lockStripe(&d.writes, name) }
func (d *DB) LockRemoval(name string) func() { return lockStripe(&d.removals, name) }
func (d *DB) LockRecord(f FileRecord) func() {
	if f.SHA256 != "" {
		return d.LockBlob(f.SHA256)
	}
	return d.LockBlob(f.ID)
}

func (d *DB) LockSession(id string) func() { return lockStripe(&d.sessions, id) }
func (d *DB) LockBlob(hash string) func()  { return lockStripe(&d.blobs, hash) }

func lockStripe(stripes *[64]sync.Mutex, id string) func() {
	var n uint32
	for i := 0; i < len(id); i++ {
		n = n*31 + uint32(id[i])
	}
	mu := &stripes[n%uint32(len(stripes))]
	mu.Lock()
	return mu.Unlock
}

// Reserved returns logical quota and outstanding disk writes for all open sessions.
func (d *DB) Reserved(ctx context.Context) (total, remaining int64, err error) {
	err = d.readSQL.QueryRowContext(ctx, "SELECT COALESCE(SUM(total_size),0),COALESCE(SUM(total_size-uploaded_bytes),0) FROM upload_sessions").Scan(&total, &remaining)
	return
}

func (d *DB) ListFiles(ctx context.Context, filter ListFilter) ([]FileRecord, int, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 60
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	qTrim := strings.TrimSpace(filter.Query)
	if filter.OwnerID == "" &&
		qTrim == "" &&
		(filter.Kind == "" || filter.Kind == "all") &&
		(filter.StorageType != "local" && filter.StorageType != "oci") &&
		filter.FolderID == "" &&
		len(filter.TagIDs) == 0 &&
		!filter.FavoriteOnly &&
		!filter.PinnedOnly &&
		!filter.TrashedOnly &&
		filter.DateFrom == "" &&
		filter.DateTo == "" &&
		filter.MinSize <= 0 &&
		filter.MaxSize <= 0 &&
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

	if filter.TrashedOnly {
		conds = append(conds, `deleted_at IS NOT NULL`)
	} else {
		conds = append(conds, `deleted_at IS NULL`)
	}
	if filter.OwnerID != "" {
		conds = append(conds, `owner_id = ?`)
		args = append(args, filter.OwnerID)
	}

	if qTrim != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(qTrim)
		like := "%" + esc + "%"
		conds = append(conds, `(original_name LIKE ? ESCAPE '\' OR filename LIKE ? ESCAPE '\' OR id LIKE ? ESCAPE '\' OR language LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM file_tags ft JOIN tags t ON t.id = ft.tag_id WHERE ft.file_id = files.id AND t.name LIKE ? ESCAPE '\'))`)
		args = append(args, like, like, like, like, like)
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
	if filter.FolderID != "" {
		if filter.FolderID == "root" {
			conds = append(conds, `folder_id = ''`)
		} else {
			conds = append(conds, `folder_id = ?`)
			args = append(args, filter.FolderID)
		}
	}
	for _, tid := range filter.TagIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		conds = append(conds, `EXISTS (SELECT 1 FROM file_tags ft WHERE ft.file_id = files.id AND ft.tag_id = ?)`)
		args = append(args, tid)
	}
	if filter.FavoriteOnly {
		conds = append(conds, `favorite = 1`)
	}
	if filter.PinnedOnly {
		conds = append(conds, `pinned = 1`)
	}
	if df := strings.TrimSpace(filter.DateFrom); df != "" {
		if len(df) == 10 {
			df += "T00:00:00Z"
		}
		conds = append(conds, `uploaded_at >= ?`)
		args = append(args, df)
	}
	if dt := strings.TrimSpace(filter.DateTo); dt != "" {
		if len(dt) == 10 {
			dt += "T23:59:59Z"
		}
		conds = append(conds, `uploaded_at <= ?`)
		args = append(args, dt)
	}
	if filter.MinSize > 0 {
		conds = append(conds, `size >= ?`)
		args = append(args, filter.MinSize)
	}
	if filter.MaxSize > 0 {
		conds = append(conds, `size <= ?`)
		args = append(args, filter.MaxSize)
	}

	where := "WHERE " + strings.Join(conds, " AND ")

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
	case "deleted":
		orderCol = "COALESCE(deleted_at, uploaded_at)"
	}

	orderPrefix := "pinned DESC, "
	if filter.TrashedOnly {
		orderPrefix = ""
	}
	query := `SELECT ` + fileCols + ` FROM files ` + where + ` ORDER BY ` + orderPrefix + orderCol + ` ` + dir + ` LIMIT ? OFFSET ?`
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
	return d.ExpiredAfter(ctx, now, limit, "", "")
}
func (d *DB) ExpiredAfter(ctx context.Context, now time.Time, limit int, expiry, id string) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.readSQL.QueryContext(ctx, `
SELECT `+fileCols+`
FROM files
WHERE deleted_at IS NULL AND pinned = 0 AND expires_at IS NOT NULL AND expires_at <= ?
AND (expires_at,id)>(?,?) ORDER BY expires_at,id
LIMIT ?`, now.UTC().Format(time.RFC3339), expiry, id, limit)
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

// v4 did not record the destination or size. Measure these local files
// read-only, without binding a legacy delete to the current storage root.
func (d *DB) legacyPendingBytes(ctx context.Context) (int64, error) {
	rows, err := d.readSQL.QueryContext(ctx, "SELECT bucket,filename FROM pending_deletes WHERE storage_type='local' AND size<0")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var root *os.Root
	var total int64
	for rows.Next() {
		if root == nil {
			paths := d.destinations.Load()
			if paths == nil {
				return 0, errors.New("local storage not configured")
			}
			root, err = os.OpenRoot(paths.local)
			if err != nil {
				return 0, err
			}
			defer root.Close()
		}
		var bucket, name string
		if err := rows.Scan(&bucket, &name); err != nil {
			return 0, err
		}
		info, err := root.Stat(filepath.Join(bucket, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, rows.Err()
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
		&u.TrashCount,
		&u.TrashBytes,
		&u.FavoritesCount,
	); err != nil {
		return u, err
	}

	pRows, err := d.stmtUsagePhysical.QueryContext(ctx)
	if err != nil {
		return u, err
	}
	{
		for pRows.Next() {
			var st string
			var sz int64
			if e := pRows.Scan(&st, &sz); e != nil {
				pRows.Close()
				return u, e
			} else {
				if st == "local" {
					u.LocalPhysicalBytes = sz
				} else if st == "oci" {
					u.OCIPhysicalBytes = sz
				}
				u.TotalPhysicalBytes += sz
			}
		}
		pRows.Close()
		if e := pRows.Err(); e != nil {
			return u, e
		}
	}

	legacy, err := d.legacyPendingBytes(ctx)
	if err != nil {
		return u, err
	}
	u.LocalPhysicalBytes += legacy
	u.TotalPhysicalBytes += legacy
	if e := d.stmtUsageTemp.QueryRowContext(ctx).Scan(&u.TempUploadBytes); e != nil {
		return u, e
	}
	// Pending physical deletions tracked separately from active files.
	_ = d.readSQL.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN size > 0 THEN size ELSE 0 END), 0) FROM pending_deletes`).Scan(&u.PendingDeleteCount, &u.PendingDeleteBytes)
	u.PendingDeleteBytes += legacy
	// Reliable dedup savings: active logical bytes minus active physical bytes (excluding pending deletes).
	activePhysical := u.TotalPhysicalBytes - u.PendingDeleteBytes
	if activePhysical > 0 && u.TotalBytes > activePhysical {
		u.DedupSavedBytes = u.TotalBytes - activePhysical
	}

	kRows, err := d.stmtUsageByKind.QueryContext(ctx)
	if err != nil {
		return u, err
	}
	defer kRows.Close()
	for kRows.Next() {
		var k string
		var cnt, sz int64
		if err := kRows.Scan(&k, &cnt, &sz); err != nil {
			return u, err
		}
		u.ByKind[k] = cnt
		u.ByKindBytes[k] = sz
	}
	if err := kRows.Err(); err != nil {
		return u, err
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

// Called under the same reservation mutex as session creation.
func (d *DB) UploadCapacity(ctx context.Context, owner string) (bool, error) {
	var total, owned int
	err := d.readSQL.QueryRowContext(ctx, "SELECT COUNT(*),COUNT(*) FILTER (WHERE owner_hash=?) FROM upload_sessions", owner).Scan(&total, &owned)
	return total < 64 && owned < 8, err
}

func (d *DB) CreateUploadSession(ctx context.Context, s UploadSession) error {
	ownerID := s.OwnerID
	if ownerID == "" {
		ownerID = DefaultAdminID
	}
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO upload_sessions (id, original_name, total_size, uploaded_bytes, chunk_size, storage_target, retention_days, pinned, folder_id, owner_id, temp_path, owner_hash, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.OriginalName, s.TotalSize, s.UploadedBytes, s.ChunkSize, s.StorageTarget,
		s.RetentionDays, boolToInt(s.Pinned), s.FolderID, ownerID, s.TempPath, s.OwnerHash,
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
SELECT id, original_name, total_size, uploaded_bytes, chunk_size, storage_target, retention_days, pinned, folder_id, owner_id, temp_path, owner_hash, created_at, expires_at
FROM upload_sessions WHERE id = ?`, id).Scan(
		&s.ID, &s.OriginalName, &s.TotalSize, &s.UploadedBytes, &s.ChunkSize, &s.StorageTarget,
		&s.RetentionDays, &pinned, &s.FolderID, &s.OwnerID, &s.TempPath, &s.OwnerHash, &created, &expires,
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
FROM upload_sessions WHERE expires_at <= ? ORDER BY expires_at LIMIT 100`, now.UTC().Format(time.RFC3339))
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

// ActiveUploadTempNames returns the basenames of temp files currently referenced by upload_sessions.
func (d *DB) ActiveUploadTempNames(ctx context.Context) (map[string]struct{}, error) {
	rows, err := d.readSQL.QueryContext(ctx, `SELECT temp_path FROM upload_sessions WHERE temp_path != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if base := filepath.Base(p); base != "" && base != "." {
			out[base] = struct{}{}
		}
	}
	return out, rows.Err()
}

// --- API Tokens ---

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (d *DB) CreateAPIToken(ctx context.Context, t APIToken) error { return insertToken(ctx, d.sql, t) }

func insertToken(ctx context.Context, q executor, t APIToken) error {
	var exp sql.NullString
	if t.ExpiresAt != nil {
		exp = sql.NullString{String: t.ExpiresAt.UTC().Format(time.RFC3339), Valid: true}
	}
	ownerID := t.OwnerID
	if ownerID == "" {
		ownerID = DefaultAdminID
	}
	_, err := q.ExecContext(ctx, `
INSERT INTO api_tokens (id, owner_id, name, token_hash, prefix, scopes, created_at, expires_at, revoked)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		t.ID, ownerID, t.Name, t.TokenHash, t.Prefix, t.Scopes, t.CreatedAt.UTC().Format(time.RFC3339), exp)
	return err
}

func (d *DB) FindAPITokenByHash(ctx context.Context, hash string) (APIToken, error) {
	var t APIToken
	var created string
	var exp, lastUsed sql.NullString
	var revoked int
	err := d.stmtFindTokenByHash.QueryRowContext(ctx, hash).Scan(
		&t.ID, &t.OwnerID, &t.Name, &t.TokenHash, &t.Prefix, &t.Scopes, &created, &exp, &lastUsed, &revoked,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return APIToken{}, ErrNotFound
		}
		return APIToken{}, err
	}
	t.CreatedAt, _ = parseRFC3339Fast(created)
	if exp.Valid {
		v, e := time.Parse(time.RFC3339, exp.String)
		if e != nil {
			return APIToken{}, errors.New("invalid API token expiration")
		}
		t.ExpiresAt = &v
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
	return d.ListAPITokensByOwner(ctx, "")
}

func (d *DB) ListAPITokensByOwner(ctx context.Context, ownerID string) ([]APIToken, error) {
	q := `SELECT id, owner_id, name, token_hash, prefix, scopes, created_at, expires_at, last_used_at, revoked FROM api_tokens`
	var args []any
	if ownerID != "" {
		q += ` WHERE owner_id = ?`
		args = append(args, ownerID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := d.readSQL.QueryContext(ctx, q, args...)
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
		if err := rows.Scan(&t.ID, &t.OwnerID, &t.Name, &t.TokenHash, &t.Prefix, &t.Scopes, &created, &exp, &lastUsed, &revoked); err != nil {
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

func (d *DB) RenameAPITokenForOwner(ctx context.Context, id, ownerID, name string) error {
	var (
		res sql.Result
		err error
	)
	if ownerID != "" {
		res, err = d.sql.ExecContext(ctx, `UPDATE api_tokens SET name = ? WHERE id = ? AND owner_id = ?`, name, id, ownerID)
	} else {
		res, err = d.sql.ExecContext(ctx, `UPDATE api_tokens SET name = ? WHERE id = ?`, name, id)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) RevokeAPITokenForOwner(ctx context.Context, id, ownerID string) error {
	var (
		res sql.Result
		err error
	)
	if ownerID != "" {
		res, err = d.sql.ExecContext(ctx, `UPDATE api_tokens SET revoked = 1 WHERE id = ? AND owner_id = ?`, id, ownerID)
	} else {
		res, err = d.sql.ExecContext(ctx, `UPDATE api_tokens SET revoked = 1 WHERE id = ?`, id)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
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
	var expiresStr, deletedStr, purgeStr sql.NullString
	var pinned, isNote, favorite int

	err := s.Scan(
		&rec.ID, &rec.Bucket, &rec.Filename, &rec.Ext, &rec.Kind,
		&rec.OriginalName, &rec.MIMEType, &rec.Size, &uploadedStr, &expiresStr,
		&rec.StorageType, &rec.StoragePath, &rec.ETag, &pinned, &rec.SHA256,
		&rec.Width, &rec.Height, &rec.DurationMs, &rec.ThumbPath, &rec.ThumbSize,
		&rec.MediaFormat, &rec.VideoCodec, &rec.AudioCodec, &rec.FPS, &rec.Bitrate, &rec.SampleRate,
		&rec.ArchiveEntries, &rec.ArchiveUncompressedBytes,
		&rec.Language, &isNote, &rec.Views, &rec.Downloads,
		&rec.FolderID, &favorite, &deletedStr, &purgeStr, &rec.PreTrashFolderID,
		&rec.Visibility, &rec.OwnerID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FileRecord{}, ErrNotFound
		}
		return FileRecord{}, err
	}
	rec.Visibility = NormalizeVisibility(rec.Visibility)
	rec.Pinned = pinned != 0
	rec.IsNote = isNote != 0
	rec.Favorite = favorite != 0
	if t, ok := parseRFC3339Fast(uploadedStr); ok {
		rec.UploadedAt = t
	}
	if expiresStr.Valid && expiresStr.String != "" {
		if t, ok := parseRFC3339Fast(expiresStr.String); ok {
			rec.ExpiresAt = &t
		}
	}
	if deletedStr.Valid && deletedStr.String != "" {
		if t, ok := parseRFC3339Fast(deletedStr.String); ok {
			rec.DeletedAt = &t
		}
	}
	if purgeStr.Valid && purgeStr.String != "" {
		if t, ok := parseRFC3339Fast(purgeStr.String); ok {
			rec.TrashPurgeAt = &t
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

func (d *DB) SaveSettings(ctx context.Context, values map[string]string, token *APIToken) (saveErr error) {
	if _, ok := values["s3_access_key_id"]; ok {
		var err error
		var filename string
		values, filename, err = d.externalize(values)
		if err != nil {
			return err
		}
		if filename != "" {
			// On a failed transaction, remove only a file known to be unreferenced.
			// A commit error may be ambiguous, so keep it if verification fails.
			defer func() {
				if saveErr == nil {
					return
				}
				current, _, e := d.GetSetting(context.Background(), "s3_credentials_file")
				if e == nil && current != filepath.Base(filename) {
					_ = os.Remove(filename)
				}
			}()
		}
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if token != nil {
		if err := insertToken(ctx, tx, *token); err != nil {
			return err
		}
	}
	if _, ok := values["s3_credentials_file"]; ok {
		for _, key := range credentialKeys {
			if _, err = tx.ExecContext(ctx, "DELETE FROM app_settings WHERE key=?", key); err != nil {
				return err
			}
		}
	}
	for k, v := range values {
		if isCredential(k) {
			return errors.New("S3 credentials require a complete bundle")
		}
		if err := setSetting(ctx, tx, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	if isCredential(key) {
		return errors.New("use SaveSettings for S3 credentials")
	}
	return setSetting(ctx, d.sql, key, value)
}

func setSetting(ctx context.Context, q executor, key, value string) error {
	_, err := q.ExecContext(ctx, `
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
