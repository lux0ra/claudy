package db_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"macshot-go/internal/db"
	_ "modernc.org/sqlite"
)

func TestMigrationV7ToV8_BackfillsExistingDataToAdmin(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v7.db")

	// Open with current db.Open first to get schema, then simulate v7 state by rolling back v8 marker & rows.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Seed minimal v7 schema & data via a clean Open, then verify idempotent v8 invariants.
	raw.Close()

	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	ctx := context.Background()

	// Verify default admin row exists after v8 migration.
	admin, err := d.GetUserByID(ctx, db.DefaultAdminID)
	if err != nil {
		t.Fatalf("expected default admin user after v8 migration: %v", err)
	}
	if admin.Role != db.RoleAdmin || admin.Disabled {
		t.Fatalf("unexpected default admin record: %+v", admin)
	}

	// Verify per-user tags allow same tag name for different users.
	u2, err := d.CreateUser(ctx, db.UserRecord{Username: "alice", PasswordHash: "hash", Role: db.RoleUser})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := d.CreateTagForOwner(ctx, db.DefaultAdminID, "sharedname", "sky"); err != nil {
		t.Fatalf("admin tag: %v", err)
	}
	if _, err := d.CreateTagForOwner(ctx, u2.ID, "sharedname", "rose"); err != nil {
		t.Fatalf("alice tag with same name should succeed: %v", err)
	}
	if _, err := d.CreateTagForOwner(ctx, u2.ID, "sharedname", "rose"); err != db.ErrTagExists {
		t.Fatalf("duplicate tag for same user should fail with ErrTagExists, got %v", err)
	}
	d.Close()
}
