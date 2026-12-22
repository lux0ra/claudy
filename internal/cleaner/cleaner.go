package cleaner

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

type Cleaner struct {
	retryAfter    int64
	Invalidate    func(string)
	db            *db.DB
	local         *storage.LocalStorage
	ociRef        atomic.Pointer[storage.ObjectHolder]
	retentionDays int
	interval      time.Duration
	logger        *slog.Logger
}

func New(database *db.DB, local *storage.LocalStorage, oci storage.ObjectBackend, retentionDays int, interval time.Duration, logger *slog.Logger) *Cleaner {
	c := &Cleaner{
		db:            database,
		local:         local,
		retentionDays: retentionDays,
		interval:      interval,
		logger:        logger,
	}
	c.SetObjectBackend(oci)
	return c
}

func (c *Cleaner) SetObjectBackend(b storage.ObjectBackend) {
	c.db.SetDestinations(c.local.BaseDir(), b)
	if b == nil {
		c.ociRef.Store(nil)
		return
	}
	c.ociRef.Store(&storage.ObjectHolder{Backend: b})
}

func (c *Cleaner) getObject() storage.ObjectBackend {
	h := c.ociRef.Load()
	if h == nil {
		return nil
	}
	return h.Backend
}

func (c *Cleaner) Run(ctx context.Context) {
	c.cleanTempFiles(ctx, 2*time.Hour)
	c.cleanExpiredSessions(ctx)
	c.cleanExpiredTrash(ctx)
	c.cleanExpired(ctx)
	c.cleanAuditLog(ctx)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.cleanTempFiles(ctx, 2*time.Hour)
			c.cleanExpiredSessions(ctx)
			c.cleanExpiredTrash(ctx)
			c.cleanExpired(ctx)
			c.cleanAuditLog(ctx)
		}
	}
}

func (c *Cleaner) cleanAuditLog(ctx context.Context) {
	tCtx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	if _, err := c.db.PruneAdminAuditLog(tCtx, 30); err != nil {
		c.logger.Warn("prune admin audit log failed", "error", err)
	}
}

func (c *Cleaner) cleanExpiredTrash(ctx context.Context) {
	now := time.Now().UTC()
	tCtx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()

	for batch := 0; batch < 10 && tCtx.Err() == nil; batch++ {
		expired, err := c.db.ListTrashedExpired(tCtx, now, 100)
		if err != nil {
			c.logger.Warn("list expired trash failed", "error", err)
			return
		}
		if len(expired) == 0 {
			break
		}
		purged := 0
		for _, rec := range expired {
			if tCtx.Err() != nil {
				return
			}
			done := c.db.BeginObject()
			unlock := c.db.LockRecord(rec)
			removed, unused, err := c.db.RemoveTrashedExpiredRecord(tCtx, rec.ID)
			if err != nil {
				unlock()
				done()
				if errors.Is(err, db.ErrNotFound) {
					continue
				}
				c.logger.Warn("failed purging expired trashed file", "id", rec.ID, "error", err)
				continue
			}
			if c.Invalidate != nil {
				c.Invalidate(removed.ID)
			}
			c.local.DeleteThumb(removed.ThumbPath)
			if unused {
				if err := DeletePhysical(tCtx, c.db, c.local, c.getObject(), removed); err != nil {
					c.logger.Warn("trashed object pending physical deletion", "error", err)
				}
			}
			unlock()
			done()
			purged++
		}
		if purged > 0 {
			c.logger.Info("purged expired trashed files", "count", purged)
		}
		if len(expired) < 100 {
			break
		}
	}

	if n, err := c.db.PurgeExpiredTrashedFolders(tCtx, now); err == nil && n > 0 {
		c.logger.Info("purged expired trashed folders", "count", n)
	}
}

func (c *Cleaner) cleanTempFiles(ctx context.Context, maxAge time.Duration) {
	var isActive func(string) bool
	if active, err := c.db.ActiveUploadTempNames(ctx); err == nil {
		isActive = func(name string) bool {
			_, ok := active[name]
			return ok
		}
	} else {
		c.logger.Warn("cannot list active upload sessions for temp cleanup", "error", err)
	}
	removed, err := c.local.CleanupOrphanedTemp(maxAge, isActive)
	if err != nil {
		c.logger.Warn("temp cleanup failed", "error", err)
		return
	}
	if removed > 0 {
		c.logger.Info("cleaned orphaned temp files", "count", removed)
	}
}

func (c *Cleaner) cleanExpiredSessions(ctx context.Context) {
	sessions, err := c.db.ListExpiredUploadSessions(ctx, time.Now().UTC())
	if err != nil || len(sessions) == 0 {
		return
	}
	for _, s := range sessions {
		unlock := c.db.LockSession(s.ID)
		c.local.RemoveTempFile(s.TempPath)
		_ = c.db.DeleteUploadSession(ctx, s.ID)
		unlock()
	}
	c.logger.Info("cleaned expired resumable upload sessions", "count", len(sessions))
}

func (c *Cleaner) cleanExpired(ctx context.Context) {
	// Per-file expires_at cleanup always runs, even when global RETENTION_DAYS is 0.
	retryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pending, e := c.db.PendingAfter(retryCtx, c.retryAfter)
	if e == nil && len(pending) == 0 && c.retryAfter != 0 {
		c.retryAfter = 0
		pending, e = c.db.PendingDeletes(retryCtx)
	}
	if e != nil {
		c.logger.Warn("pending deletes unavailable", "error", e)
	}
	for _, f := range pending {
		if retryCtx.Err() != nil {
			break
		}
		c.retryAfter = f.PendingRow
		done := c.db.BeginObject()
		if err := DeletePhysical(retryCtx, c.db, c.local, c.getObject(), f); err != nil {
			c.logger.Warn("delete retry failed", "error", err)
		}
		done()
	}
	// A fixed cutoff and cursor keep a failed row from stalling a sweep.
	cutoff := time.Now().UTC()
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	var expiry, id string
	for batch := 0; batch < 10 && ctx.Err() == nil; batch++ {
		expired, err := c.db.ExpiredAfter(ctx, cutoff, 100, expiry, id)
		if err != nil {
			c.logger.Warn("list expired files failed", "error", err)
			return
		}
		if len(expired) == 0 {
			return
		}

		last := expired[len(expired)-1]
		if last.ExpiresAt == nil {
			return
		}
		expiry, id = last.ExpiresAt.UTC().Format(time.RFC3339), last.ID
		deleted := 0
		for _, rec := range expired {
			if ctx.Err() != nil {
				return
			}
			if rec.Pinned {
				continue
			}
			// Atomically remove DB record + release blob ref inside one SQLite tx.
			done := c.db.BeginObject()
			unlock := c.db.LockRecord(rec)
			rec, unused, err := c.db.RemoveRecord(ctx, rec.ID, true)
			if err != nil {
				unlock()
				done()
				if errors.Is(err, db.ErrNotFound) {
					continue
				}
				c.logger.Warn("failed deleting expired db record", "id", rec.ID, "error", err)
				continue
			}
			if c.Invalidate != nil {
				c.Invalidate(rec.ID)
			}
			c.local.DeleteThumb(rec.ThumbPath)
			if unused {
				if err := DeletePhysical(ctx, c.db, c.local, c.getObject(), rec); err != nil {
					c.logger.Warn("expired object pending deletion", "error", err)
				}
			}
			unlock()
			done()
			deleted++
		}
		if deleted > 0 {
			c.logger.Info("expired files cleaned", "count", deleted)
		}
		if len(expired) < 100 {
			return
		}
	}
}

// ReconcileOnStartup runs legacy metadata backfill only on an uninitialized database
// (or when CLAUDY_AUTO_IMPORT_ORPHANS=true). On existing or restored databases it scans
// in read-only mode so unknown blobs are never reassigned to admin with lost metadata.
func (c *Cleaner) ReconcileOnStartup(ctx context.Context) (untracked int, imported int, err error) {
	if os.Getenv("CLAUDY_AUTO_IMPORT_ORPHANS") == "true" {
		imported, err = c.SyncExistingFiles(ctx)
		return 0, imported, err
	}
	hasData, checkErr := c.db.HasExistingData(ctx)
	if checkErr != nil {
		return 0, 0, checkErr
	}
	if !hasData {
		imported, err = c.SyncExistingFiles(ctx)
		if err == nil {
			_ = c.db.SaveSettings(ctx, map[string]string{"startup_sync_completed": "1"}, nil)
		}
		return 0, imported, err
	}
	untracked, err = c.scanUntrackedLocal(ctx)
	return untracked, 0, err
}

func (c *Cleaner) scanUntrackedLocal(ctx context.Context) (int, error) {
	untracked := 0
	var samples []string
	var firstErr error
	for _, bucket := range []string{"screenshots", "videos", "files"} {
		if ctx.Err() != nil {
			return untracked, ctx.Err()
		}
		entries, err := c.local.ReadBucket(bucket)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !storage.IsValidStorageName(entry.Name()) {
				continue
			}
			names = append(names, entry.Name())
		}
		if len(names) == 0 {
			continue
		}
		existing, err := c.db.ExistingBucketNames(ctx, bucket, names)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, name := range names {
			if existing[name] {
				continue
			}
			if c.db.Pending(ctx, bucket, name) {
				continue
			}
			untracked++
			if len(samples) < 5 {
				samples = append(samples, bucket+"/"+name)
			}
		}
	}
	if untracked > 0 {
		c.logger.Warn("untracked local storage objects found during startup reconcile; physical files preserved and auto-import skipped to protect ownership",
			"count", untracked,
			"sample", samples,
		)
	}
	return untracked, firstErr
}

// SyncExistingFiles recovers metadata for pre-existing files in OCI buckets and local SSD into SQLite.
// It never deletes, modifies, or assigns new expiration dates to existing files.
func (c *Cleaner) SyncExistingFiles(ctx context.Context) (int, error) {
	defer c.db.BeginObject()()
	added := 0
	var firstErr error
	record := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	for _, bucket := range []string{"screenshots", "videos", "files"} {
		if ctx.Err() != nil {
			return added, ctx.Err()
		}
		entries, err := c.local.ReadBucket(bucket)
		if err != nil {
			record(err)
			continue
		}
		validEntries := make([]os.DirEntry, 0, len(entries))
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !storage.IsValidStorageName(entry.Name()) {
				continue
			}
			validEntries = append(validEntries, entry)
			names = append(names, entry.Name())
		}
		if len(names) == 0 {
			continue
		}
		existing, err := c.db.ExistingBucketNames(ctx, bucket, names)
		if err != nil {
			record(err)
			continue
		}
		for _, entry := range validEntries {
			if ctx.Err() != nil {
				return added, ctx.Err()
			}
			if existing[entry.Name()] {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			fmtInfo, ok := storage.FormatFromHint("", entry.Name())
			if !ok {
				continue
			}
			uploaded := info.ModTime().UTC()
			id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			rec := db.FileRecord{
				ID:           id,
				Bucket:       bucket,
				Filename:     entry.Name(),
				Ext:          fmtInfo.Ext,
				Kind:         fmtInfo.Kind,
				OriginalName: entry.Name(),
				MIMEType:     fmtInfo.MIME,
				Size:         info.Size(),
				UploadedAt:   uploaded,
				ExpiresAt:    nil, // Never auto-expire legacy imported files
				StorageType:  storage.TypeLocal,
				StoragePath:  filepath.Join(bucket, entry.Name()),
			}
			if c.importExisting(ctx, rec, c.local) {
				added++
			}
		}
	}

	if obj := c.getObject(); obj != nil {
		seen := map[string]bool{}
		for _, bucket := range []string{"screenshots", "videos", "files"} {
			if ctx.Err() != nil {
				return added, ctx.Err()
			}
			dest := obj.Destination(bucket)
			if seen[dest] {
				continue
			}
			seen[dest] = true
			err := obj.ListPages(ctx, bucket, func(page []storage.OCIObjectInfo) error {
				for _, item := range page {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if _, err := c.db.GetByBucketAndName(ctx, bucket, item.Name); err == nil {
						continue
					}
					fmtInfo, ok := storage.FormatFromHint("", item.Name)
					if !ok {
						continue
					}
					uploaded := item.LastModified.UTC()
					id := strings.TrimSuffix(item.Name, filepath.Ext(item.Name))
					rec := db.FileRecord{
						ID:           id,
						Bucket:       bucket,
						Filename:     item.Name,
						Ext:          fmtInfo.Ext,
						Kind:         fmtInfo.Kind,
						OriginalName: item.Name,
						MIMEType:     fmtInfo.MIME,
						Size:         item.Size,
						UploadedAt:   uploaded,
						ExpiresAt:    nil, // Never auto-expire legacy imported files
						StorageType:  storage.TypeOCI,
						StoragePath:  bucket + "/" + item.Name,
						ETag:         item.ETag,
					}
					if c.importExisting(ctx, rec, obj) {
						added++
					}
				}
				return nil
			})
			if err != nil {
				record(err)
				c.logger.Warn("object backfill list failed", "bucket", bucket, "error", err)
				continue
			}
		}
	}

	if added > 0 {
		c.logger.Info("recovered existing file metadata into sqlite", "added", added)
	}
	if ctx.Err() != nil {
		return added, ctx.Err()
	}
	return added, firstErr
}

// A listing may predate a concurrent move or delete. Revalidate under the
// same filename locks as publication and cleanup before registering a file.
func (c *Cleaner) importExisting(ctx context.Context, f db.FileRecord, b storage.Backend) bool {
	defer c.db.LockTarget(f.Filename)()
	defer c.db.LockRemoval(f.Filename)()
	if c.db.Pending(ctx, f.Bucket, f.Filename) {
		return false
	}
	if n, e := c.db.CountBlobRefs(ctx, f.StorageType, f.StoragePath); e != nil || n != 0 {
		return false
	}
	meta, e := b.Head(ctx, f.Bucket, f.Filename)
	if e != nil || meta.Size != f.Size {
		return false
	}
	return c.db.InsertFile(ctx, f) == nil
}

// An unsuccessful removal stays queued across restarts.
func DeletePhysical(ctx context.Context, d *db.DB, l *storage.LocalStorage, obj storage.ObjectBackend, f db.FileRecord) error {
	defer d.LockRemoval(f.Filename)()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	actual := ""
	if f.StorageType == storage.TypeLocal {
		actual = "local/" + l.BaseDir() + "/" + f.Bucket
	} else if obj != nil {
		actual = obj.Destination(f.Bucket)
	}
	if err := d.VerifyDelete(ctx, f, actual); err != nil {
		return err
	}
	// Never remove a path that acquired a new reference after the original request.
	refs, err := d.CountBlobRefs(ctx, f.StorageType, f.Bucket+"/"+f.Filename)
	if err != nil {
		return err
	}
	if refs > 0 {
		return d.FinishDelete(ctx, f)
	}
	switch f.StorageType {
	case storage.TypeLocal:
		err = l.Delete(ctx, f.Bucket, f.Filename)
	case storage.TypeOCI:
		if obj == nil {
			return errors.New("object storage offline")
		}
		err = obj.Delete(ctx, f.Bucket, f.Filename)
	default:
		return storage.ErrInvalidPath
	}
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	return d.FinishDelete(ctx, f)
}
