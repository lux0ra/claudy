package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRollbackAndConditionalExpiry(t *testing.T) {
	d, e := Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := t.Context()
	past := time.Now().Add(-time.Hour)
	f := FileRecord{ID: "A11111111111", StorageType: "local", StoragePath: "files/A11111111111.txt", Bucket: "files", Filename: "A11111111111.txt", UploadedAt: past, ExpiresAt: &past, SHA256: "original"}
	if e = d.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	f.SHA256 = "rollback"
	if e = d.InsertFile(ctx, f); e == nil {
		t.Fatal("duplicate id accepted")
	}
	if _, e = d.FindBlob(ctx, f.SHA256, "local"); e != ErrNotFound {
		t.Fatal("blob registration not rolled back")
	}
	pin := true
	if e = d.UpdateFileMetadata(ctx, f.ID, nil, &pin, nil, false); e != nil {
		t.Fatal(e)
	}
	if _, _, e = d.RemoveRecord(ctx, f.ID, true); e == nil {
		t.Fatal("deleted pinned file")
	}
	if _, unused, e := d.RemoveRecord(ctx, f.ID, false); e != nil || !unused || !d.Pending(ctx, f.Bucket, f.Filename) {
		t.Fatal("missing durable delete", e)
	}
	if _, e = d.sql.Exec("CREATE TRIGGER fail_config BEFORE INSERT ON app_settings BEGIN SELECT RAISE(ABORT,'test'); END"); e != nil {
		t.Fatal(e)
	}
	if e = d.SaveSettings(ctx, map[string]string{"setup_completed": "true"}, &APIToken{ID: "token", TokenHash: "hash"}); e == nil {
		t.Fatal("expected failure")
	}
	if _, e = d.FindAPITokenByHash(ctx, "hash"); e != ErrNotFound {
		t.Fatal("setup token survived failed setup")
	}
}

func TestR3R5UpgradePendingV4(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")
	d, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	// Recreate the exact v4 queue with no saved destination or size.
	if _, e = d.sql.Exec("DROP TABLE pending_deletes; DELETE FROM schema_migrations WHERE version>4; " + migrations[3].stmts[0]); e != nil {
		t.Fatal(e)
	}
	for _, st := range []string{"local", "oci"} {
		if _, e = d.sql.Exec("INSERT INTO pending_deletes VALUES (?,?,?)", st, "files", "A11111111111.txt"); e != nil {
			t.Fatal(e)
		}
	}
	if e = d.Close(); e != nil {
		t.Fatal(e)
	}
	d, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if e = os.Mkdir(filepath.Join(dir, "files"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "files", "A11111111111.txt"), []byte("abcd"), 0600); e != nil {
		t.Fatal(e)
	}
	d.SetDestinations(dir, nil)
	if !d.Pending(ctx, "screenshots", "A11111111111.txt") {
		t.Fatal("legacy cloud alias exposed")
	}
	if q, e := d.PendingDeletes(ctx); e != nil || len(q) != 0 {
		t.Fatal("unbound delete made executable")
	}
	u, e := d.StorageUsage(ctx)
	if e != nil || u.LocalPhysicalBytes != 4 {
		t.Fatalf("legacy pending bytes: %d, %v", u.LocalPhysicalBytes, e)
	}
}

func TestR3UpgradeFromV3PreservesData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	d, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	if _, e = d.sql.Exec("DROP TABLE pending_deletes; DELETE FROM schema_migrations WHERE version>3"); e != nil {
		t.Fatal(e)
	}
	f := FileRecord{ID: "A11111111111", StorageType: "local", StoragePath: "files/A11111111111.txt", Bucket: "files", Filename: "A11111111111.txt", Size: 99, UploadedAt: time.Now(), SHA256: "existing"}
	if e = d.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	if e = d.SetSetting(ctx, "storage_mode", "hybrid"); e != nil {
		t.Fatal(e)
	}
	if e = d.Close(); e != nil {
		t.Fatal(e)
	}
	d, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if old, e := d.GetByID(ctx, f.ID); e != nil || old.StoragePath != f.StoragePath || old.Size != 99 {
		t.Fatalf("file changed: %v", e)
	}
	if mode, ok, e := d.GetSetting(ctx, "storage_mode"); e != nil || !ok || mode != "hybrid" {
		t.Fatal("lost settings")
	}
	if q, e := d.PendingDeletes(ctx); e != nil || len(q) > 0 {
		t.Fatal("unexpected pending deletes")
	}
}

func TestBackupPublishAndRestore(t *testing.T) {
	dir := t.TempDir()
	d, e := Open(filepath.Join(dir, "active.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	f := FileRecord{ID: "B11111111111", Filename: "B11111111111.txt", Bucket: "files", StorageType: "local", StoragePath: "files/B11111111111.txt", UploadedAt: time.Now()}
	if e = d.InsertFile(t.Context(), f); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "snapshot?copy.db")
	if e = d.Backup(t.Context(), path); e != nil {
		t.Fatal(e)
	}
	if e = d.Backup(t.Context(), path); !os.IsExist(e) {
		t.Fatal("overwrote snapshot", e)
	}
	restore := filepath.Join(dir, "restore.db")
	if e = os.Rename(path, restore); e != nil {
		t.Fatal(e)
	}
	restored, e := Open(restore)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	if got, e := restored.GetByID(t.Context(), f.ID); e != nil || got.StoragePath != f.StoragePath {
		t.Fatal("restore", e)
	}
}

func TestUsageFailsOnMissingBreakdown(t *testing.T) {
	d, e := Open(filepath.Join(t.TempDir(), "usage.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if e = d.stmtUsageByKind.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = d.StorageUsage(t.Context()); e == nil {
		t.Fatal("cached incomplete usage")
	}
}
func TestStorageAdmission(t *testing.T) {
	d := new(DB)
	end := d.BeginObject()
	if unlock := d.TryConfigure(); unlock != nil {
		unlock()
		t.Fatal("changed active destination")
	}
	end()
	unlock := d.TryConfigure()
	if unlock == nil {
		t.Fatal("storage admission leaked")
	}
	unlock()
}

func TestOwnershipCommitDurability(t *testing.T) {
	d, e := Open(filepath.Join(t.TempDir(), "wal.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	var level int
	if e = d.sql.QueryRow("PRAGMA synchronous").Scan(&level); e != nil || level < 2 {
		t.Fatalf("ownership commit may vanish after source deletion: %d %v", level, e)
	}
}

func TestInvalidTokenExpiryFailsClosed(t *testing.T) {
	d, e := Open(filepath.Join(t.TempDir(), "token.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if e = d.CreateAPIToken(t.Context(), APIToken{ID: "test", TokenHash: "hash", Scopes: "upload", CreatedAt: time.Now()}); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"bad", "2099-02-31T12:00:00Z"} {
		if _, e = d.sql.Exec("UPDATE api_tokens SET expires_at=?", bad); e != nil {
			t.Fatal(e)
		}
		if _, e = d.FindAPITokenByHash(t.Context(), "hash"); e == nil {
			t.Error("accepted invalid expiry", bad)
		}
	}
}
