package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationV5ToV6PreservesExistingData(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy-v5.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Apply migrations v1..v5 manually to simulate an existing v2.2.2 production DB.
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.version >= 6 {
			continue
		}
		for _, s := range m.stmts {
			if _, err := raw.Exec(s); err != nil {
				t.Fatalf("seed v%d: %v", m.version, err)
			}
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.version, time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	// Seed an existing v2.2.2 file record + API token + setting.
	_, err = raw.Exec(`
INSERT INTO files (id, bucket, filename, ext, kind, original_name, mime_type, size, uploaded_at, storage_type, storage_path, pinned, is_note, views, downloads)
VALUES ('AbCdEf123456', 'screenshots', 'AbCdEf123456.png', 'png', 'image', 'shot.png', 'image/png', 1024, '2026-12-18T12:00:00Z', 'local', 'screenshots/AbCdEf123456.png', 1, 0, 5, 2)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES ('storage_mode', 'hybrid', '2026-12-18T12:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	// Open with v2.3.0 -> migration v6 must apply cleanly without data loss.
	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open v2.3.0 on v5 DB failed: %v", err)
	}
	defer d.Close()

	rec, err := d.GetByID(context.Background(), "AbCdEf123456")
	if err != nil {
		t.Fatalf("existing file missing after v6 migration: %v", err)
	}
	if rec.OriginalName != "shot.png" || !rec.Pinned || rec.FolderID != "" || rec.Favorite || rec.DeletedAt != nil {
		t.Fatalf("unexpected migrated file state: %+v", rec)
	}
	settings, _ := d.GetAllSettings(context.Background())
	if settings["storage_mode"] != "hybrid" {
		t.Fatalf("existing settings not preserved: %v", settings)
	}
}
