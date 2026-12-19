package backup

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

type BackupInfo struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

type Manager struct {
	db           *db.DB
	backupDir    string
	keepCount    int
	minFreeBytes int64
	interval     time.Duration
	ociRef       atomic.Pointer[storage.ObjectHolder]
	ociBucket    string
	logger       *slog.Logger
	mu           sync.Mutex
}

func NewManager(database *db.DB, backupDir string, keepCount int, minFreeBytes int64, interval time.Duration, oci storage.ObjectBackend, ociBucket string, logger *slog.Logger) *Manager {
	_ = os.MkdirAll(backupDir, 0o700)
	m := &Manager{
		db:           database,
		backupDir:    backupDir,
		keepCount:    keepCount,
		minFreeBytes: minFreeBytes,
		interval:     interval,
		ociBucket:    ociBucket,
		logger:       logger,
	}
	m.SetObjectBackend(oci)
	return m
}

func (m *Manager) SetObjectBackend(b storage.ObjectBackend) {
	if b == nil {
		m.ociRef.Store(nil)
		return
	}
	m.ociRef.Store(&storage.ObjectHolder{Backend: b})
}

func (m *Manager) Run(ctx context.Context) {
	if m.interval <= 0 {
		return
	}
	// Check periodically instead of sleeping a full interval so frequent restarts
	// never starve scheduled backups.
	poll := 15 * time.Minute
	if m.interval < poll {
		poll = m.interval
	}
	m.maybeRunScheduled(ctx)

	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.maybeRunScheduled(ctx)
		}
	}
}

func (m *Manager) maybeRunScheduled(ctx context.Context) {
	lastLocal, _ := m.LastTimestamps(ctx)
	if !lastLocal.IsZero() && time.Since(lastLocal) < m.interval {
		return
	}
	if _, err := m.CreateBackup(ctx); err != nil {
		m.logger.Warn("scheduled sqlite backup failed", "error", err)
	}
}

// LastTimestamps returns the timestamps of the last successful local and cloud backups.
func (m *Manager) LastTimestamps(ctx context.Context) (localAt time.Time, cloudAt time.Time) {
	if m.db != nil {
		if settings, err := m.db.GetAllSettings(ctx); err == nil {
			if t, err := time.Parse(time.RFC3339, settings["backup_last_local_at"]); err == nil {
				localAt = t.UTC()
			}
			if t, err := time.Parse(time.RFC3339, settings["backup_last_cloud_at"]); err == nil {
				cloudAt = t.UTC()
			}
		}
	}
	// Fall back to newest local backup file on disk if not yet persisted in SQLite.
	if localAt.IsZero() {
		if list, err := m.List(); err == nil && len(list) > 0 {
			localAt = list[0].CreatedAt.UTC()
		}
	}
	return localAt, cloudAt
}

func (m *Manager) CreateBackup(ctx context.Context) (BackupInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.backupDir, 0o700); err != nil {
		return BackupInfo{}, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(m.backupDir, &st); err == nil {
		avail := int64(st.Bavail) * int64(st.Bsize)
		if avail < m.minFreeBytes {
			return BackupInfo{}, fmt.Errorf("insufficient disk space for backup")
		}
	}

	ts := time.Now().UTC().Format("20060102-150405")
	name := fmt.Sprintf("claudy-%s.db", ts)
	dest := filepath.Join(m.backupDir, name)
	for seq := 1; ; seq++ {
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("claudy-%s-%d.db", ts, seq)
		dest = filepath.Join(m.backupDir, name)
	}
	if err := m.db.Backup(ctx, dest); err != nil {
		return BackupInfo{}, err
	}
	info, err := os.Stat(dest)
	if err != nil {
		return BackupInfo{}, err
	}

	now := info.ModTime().UTC()
	updates := map[string]string{
		"backup_last_local_at": now.Format(time.RFC3339),
	}

	// Optional upload to private OCI/S3 backup bucket if configured
	if h := m.ociRef.Load(); h != nil && h.Backend != nil && m.ociBucket != "" {
		if f, err := os.Open(dest); err == nil {
			put := h.Backend.Put
			if s3, ok := h.Backend.(*storage.S3Storage); ok {
				put = s3.PutBackup
			}
			_, upErr := put(ctx, m.ociBucket, "db-backups/"+name, f, info.Size(), "application/vnd.sqlite3")
			_ = f.Close()
			if upErr != nil {
				m.logger.Warn("oci backup upload failed", "name", name, "error", upErr)
			} else {
				updates["backup_last_cloud_at"] = time.Now().UTC().Format(time.RFC3339)
			}
		}
	}

	if m.db != nil {
		_ = m.db.SaveSettings(ctx, updates, nil)
	}

	m.pruneOld()
	m.logger.Info("sqlite backup created", "name", name, "size", info.Size())
	return BackupInfo{
		Name:      name,
		Size:      info.Size(),
		CreatedAt: now,
	}, nil
}

func isManagedBackupName(name string) bool {
	if !strings.HasPrefix(name, "claudy-") || !strings.HasSuffix(name, ".db") {
		return false
	}
	base := strings.TrimSuffix(strings.TrimPrefix(name, "claudy-"), ".db")
	tsPart := base
	if len(base) > 15 {
		if base[15] != '-' {
			return false
		}
		seq := base[16:]
		if seq == "" {
			return false
		}
		for i := 0; i < len(seq); i++ {
			if seq[i] < '0' || seq[i] > '9' {
				return false
			}
		}
		tsPart = base[:15]
	}
	parsed, err := time.Parse("20060102-150405", tsPart)
	return err == nil && parsed.Format("20060102-150405") == tsPart
}

func (m *Manager) List() ([]BackupInfo, error) {
	entries, err := os.ReadDir(m.backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	active, err := os.Stat(m.db.Path())
	if err != nil {
		return nil, err
	}
	out := make([]BackupInfo, 0)
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if !isManagedBackupName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if os.SameFile(info, active) {
			continue
		}
		out = append(out, BackupInfo{
			Name:      e.Name(),
			Size:      info.Size(),
			CreatedAt: info.ModTime().UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (m *Manager) pruneOld() {
	list, err := m.List()
	if err != nil || len(list) <= m.keepCount {
		return
	}
	for _, old := range list[m.keepCount:] {
		p := filepath.Join(m.backupDir, filepath.Base(old.Name))
		info, e := os.Stat(p)
		active, a := os.Stat(m.db.Path())
		if e != nil || a != nil || os.SameFile(info, active) {
			continue
		}
		if strings.HasPrefix(p, m.backupDir+string(filepath.Separator)) {
			_ = os.Remove(p)
		}
	}
}
