package cleaner

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

type Cleaner struct {
	db            *db.DB
	local         *storage.LocalStorage
	oci           *storage.OCIStorage
	retentionDays int
	interval      time.Duration
	logger        *slog.Logger
}

func New(database *db.DB, local *storage.LocalStorage, oci *storage.OCIStorage, retentionDays int, interval time.Duration, logger *slog.Logger) *Cleaner {
	return &Cleaner{
		db:            database,
		local:         local,
		oci:           oci,
		retentionDays: retentionDays,
		interval:      interval,
		logger:        logger,
	}
}

func (c *Cleaner) Run(ctx context.Context) {
	c.cleanTempFiles(2 * time.Hour)
	c.cleanExpiredSessions(ctx)
	c.cleanExpired(ctx)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.cleanTempFiles(2 * time.Hour)
			c.cleanExpiredSessions(ctx)
			c.cleanExpired(ctx)
		}
	}
}

func (c *Cleaner) cleanTempFiles(maxAge time.Duration) {
	removed, err := c.local.CleanupOrphanedTemp(maxAge)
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
		c.local.RemoveTempFile(s.TempPath)
		_ = c.db.DeleteUploadSession(ctx, s.ID)
	}
	c.logger.Info("cleaned expired resumable upload sessions", "count", len(sessions))
}

func (c *Cleaner) cleanExpired(ctx context.Context) {
	if c.retentionDays <= 0 {
		return
	}
	expired, err := c.db.ListExpired(ctx, time.Now().UTC(), 100)
	if err != nil {
		c.logger.Warn("list expired files failed", "error", err)
		return
	}
	if len(expired) == 0 {
		return
	}

	deleted := 0
	for _, rec := range expired {
		if ctx.Err() != nil {
			return
		}
		if rec.Pinned {
			continue
		}
		// Delete DB record first, then check if any other deduplicated record still references the physical blob.
		if err := c.db.DeleteByID(ctx, rec.ID); err != nil {
			c.logger.Warn("failed deleting expired db record", "id", rec.ID, "error", err)
			continue
		}
		c.local.DeleteThumb(rec.ThumbPath)

		unused, err := c.db.DeleteBlobIfUnused(ctx, rec.StorageType, rec.StoragePath)
		if err == nil && unused {
			var delErr error
			switch rec.StorageType {
			case storage.TypeLocal:
				delErr = c.local.Delete(ctx, rec.Bucket, rec.Filename)
			case storage.TypeOCI:
				if c.oci != nil {
					delErr = c.oci.Delete(ctx, rec.Bucket, rec.Filename)
				}
			}
			if delErr != nil {
				c.logger.Warn("failed deleting expired object", "id", rec.ID, "storage", rec.StorageType, "error", delErr)
			}
		}
		deleted++
	}
	if deleted > 0 {
		c.logger.Info("expired files cleaned", "count", deleted)
	}
}

// SyncExistingFiles recovers metadata for pre-existing files in OCI buckets and local SSD into SQLite.
// It never deletes, modifies, or assigns new expiration dates to existing files.
func (c *Cleaner) SyncExistingFiles(ctx context.Context) (int, error) {
	added := 0

	for _, bucket := range []string{"screenshots", "videos", "files"} {
		dir := filepath.Join(c.local.BaseDir(), bucket)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !storage.ValidStorageName.MatchString(entry.Name()) {
				continue
			}
			if _, err := c.db.GetByBucketAndName(ctx, bucket, entry.Name()); err == nil {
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
			if err := c.db.InsertFile(ctx, rec); err == nil {
				added++
			}
		}
	}

	if c.oci != nil {
		for _, bucket := range []string{"screenshots", "videos"} {
			objs, err := c.oci.ListAll(ctx, bucket)
			if err != nil {
				c.logger.Warn("oci backfill list failed", "bucket", bucket, "error", err)
				continue
			}
			for _, obj := range objs {
				if _, err := c.db.GetByBucketAndName(ctx, bucket, obj.Name); err == nil {
					continue
				}
				fmtInfo, ok := storage.FormatFromHint("", obj.Name)
				if !ok {
					continue
				}
				uploaded := obj.LastModified.UTC()
				id := strings.TrimSuffix(obj.Name, filepath.Ext(obj.Name))
				rec := db.FileRecord{
					ID:           id,
					Bucket:       bucket,
					Filename:     obj.Name,
					Ext:          fmtInfo.Ext,
					Kind:         fmtInfo.Kind,
					OriginalName: obj.Name,
					MIMEType:     fmtInfo.MIME,
					Size:         obj.Size,
					UploadedAt:   uploaded,
					ExpiresAt:    nil, // Never auto-expire legacy imported files
					StorageType:  storage.TypeOCI,
					StoragePath:  bucket + "/" + obj.Name,
					ETag:         obj.ETag,
				}
				if err := c.db.InsertFile(ctx, rec); err == nil {
					added++
				}
			}
		}
	}

	if added > 0 {
		c.logger.Info("recovered existing file metadata into sqlite", "added", added)
	}
	return added, nil
}
