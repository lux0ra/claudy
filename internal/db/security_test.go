package db

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCredentialsMigrateBackupAndRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old ?#%&.db")
	d, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	secret := "test-only-secret-543821"
	for _, key := range credentialKeys {
		if e = setSetting(ctx, d.sql, key, secret); e != nil {
			t.Fatal(e)
		}
	}
	rollback := filepath.Join(dir, "rollback.db")
	if e = BackupExisting(ctx, path, rollback); e != nil {
		t.Fatal(e)
	}
	legacy, e := sql.Open("sqlite", rollback)
	if e != nil {
		t.Fatal(e)
	}
	var original string
	if e = legacy.QueryRow("SELECT value FROM app_settings WHERE key='s3_secret_access_key'").Scan(&original); e != nil || original != secret {
		t.Fatal("pre-migration rollback", e)
	}
	legacy.Close()
	if e = d.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal(e)
	}
	d, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	values, e := d.GetAllSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, key := range credentialKeys {
		if _, ok := values[key]; ok {
			t.Fatal("secret retained in settings")
		}
	}
	file := filepath.Join(dir, values["s3_credentials_file"])
	if st, e := os.Stat(file); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("secret permissions", e)
	}
	if e = d.LoadCredentials(values); e != nil || values["s3_session_token"] != secret {
		t.Fatal("migration", e)
	}
	snapshot := filepath.Join(dir, "backup.db")
	if e = d.Backup(ctx, snapshot); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{path, path + "-wal", snapshot} {
		raw, err := os.ReadFile(name)
		if err != nil && !(name == path+"-wal" && os.IsNotExist(err)) {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("leaked credential", name)
		}
	}
	if e = d.SaveSettings(ctx, map[string]string{"s3_access_key_id": "new", "s3_secret_access_key": "other"}, nil); e != nil {
		t.Fatal(e)
	}
	old, e := Open(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	restored, e := old.GetAllSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = old.LoadCredentials(restored); e != nil || restored["s3_secret_access_key"] != secret {
		t.Fatal("restore previous credentials", e)
	}
	if e = os.Chmod(file, 0644); e != nil {
		t.Fatal(e)
	}
	if old.LoadCredentials(restored) == nil {
		t.Fatal("accepted readable credentials")
	}
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if old.LoadCredentials(restored) == nil {
		t.Fatal("missing credential accepted")
	}
}
func TestOpenURIAndSessionCaps(t *testing.T) {
	for _, path := range []string{":memory:", "file::memory:?cache=shared", "file:" + filepath.Join(t.TempDir(), "existing.db") + "?mode=rwc"} {
		d, e := Open(path)
		if e != nil {
			t.Fatal(e)
		}
		ctx := t.Context()
		for i := 0; i < 64; i++ {
			owner := fmt.Sprint(i / 8)
			if ok, e := d.UploadCapacity(ctx, owner); e != nil || !ok {
				t.Fatal(i, e)
			}
			if e = d.CreateUploadSession(ctx, UploadSession{ID: fmt.Sprint(i), OwnerHash: owner, TempPath: fmt.Sprint(i), CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), TotalSize: 1}); e != nil {
				t.Fatal(e)
			}
			if i == 7 {
				if ok, e := d.UploadCapacity(ctx, "0"); e != nil || ok {
					t.Fatal("owner cap", e)
				}
			}
		}
		if ok, e := d.UploadCapacity(ctx, "other"); e != nil || ok {
			t.Fatal("global cap", e)
		}
		if e = d.UpdateFileMediaInfo(ctx, "deleted", 0, 0, 0, "gone.jpg", 1); e != ErrNotFound {
			t.Fatal(e)
		}
		d.Close()
	}
}

func TestFailedCredentialTransactionAndScrubRetry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.db")
	d, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	token := &APIToken{ID: "one", TokenHash: "hash", CreatedAt: time.Now()}
	values := map[string]string{"s3_access_key_id": "first", "s3_secret_access_key": "valid"}
	if e = d.SaveSettings(ctx, values, token); e != nil {
		t.Fatal(e)
	}
	values["s3_secret_access_key"] = "rejected"
	if e = d.SaveSettings(ctx, values, token); e == nil {
		t.Fatal("expected duplicate token rollback")
	}
	files, e := filepath.Glob(filepath.Join(dir, ".claudy-s3-*"))
	if e != nil || len(files) != 1 {
		t.Fatal("orphaned key file", len(files), e)
	}
	if e = d.SetSetting(ctx, "s3_scrub_pending", "1"); e != nil {
		t.Fatal(e)
	}
	d.Close()
	d, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	v, e := d.GetAllSettings(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if v["s3_scrub_pending"] != "" || d.LoadCredentials(v) != nil || v["s3_secret_access_key"] != "valid" {
		t.Fatal("failed recovery")
	}
}
