package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
)

func TestAuditV251_H02_PersistedStorageModeSurvivesRestartWithEnvDefault(t *testing.T) {
	// Simulate install.sh/.env having STORAGE_MODE=local while user switched to hybrid in Settings.
	t.Setenv("STORAGE_MODE", "local")
	t.Setenv("LOCAL_STORAGE_LIMIT_GB", "10")

	tmp := t.TempDir()
	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	ctx := context.Background()
	if err := database.SetSetting(ctx, "storage_mode", "hybrid"); err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting(ctx, "local_storage_limit", strconv.FormatInt(25<<30, 10)); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		StorageMode:            config.ModeLocal,
		LocalStorageLimitBytes: 10 << 30,
		SessionSecretFile:      filepath.Join(tmp, "session.key"),
	}
	if err := applyPersistedSettings(ctx, database, &cfg); err != nil {
		t.Fatalf("applyPersistedSettings: %v", err)
	}

	if cfg.StorageMode != config.ModeHybrid {
		t.Fatalf("expected persisted storage_mode=hybrid to survive restart, got %q", cfg.StorageMode)
	}
	if cfg.LocalStorageLimitBytes != 25<<30 {
		t.Fatalf("expected persisted local_storage_limit=25GiB, got %d", cfg.LocalStorageLimitBytes)
	}
}

func TestAdminPasswordSurvivesUpgradeAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "claudy.db")
	start := func(plain, hash string) (*db.DB, config.Config) {
		t.Helper()
		database, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Config{AdminPassword: plain, AdminPasswordHash: hash, SessionSecretFile: filepath.Join(dir, "session.key")}
		if err := applyPersistedSettings(ctx, database, &cfg); err != nil {
			t.Fatal(err)
		}
		return database, cfg
	}
	const initial = "bootstrap-only-fixture"
	database, first := start(initial, "")
	if !auth.VerifyPassword(first.AdminPasswordHash, initial) {
		t.Fatal("bootstrap failed")
	}
	current, err := auth.HashPassword("changed-in-account-fixture")
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := database.UpdateUserPassword(ctx, db.DefaultAdminID, current)
	if err != nil {
		t.Fatal(err)
	}
	if stored, _, err := database.GetSetting(ctx, "admin_password_hash"); err != nil || stored != current {
		t.Fatal("legacy credential out of sync")
	}
	database.Close()
	for _, env := range [][2]string{{initial, ""}, {"", first.AdminPasswordHash}} {
		database, cfg := start(env[0], env[1])
		user, err := database.GetUserByID(ctx, db.DefaultAdminID)
		database.Close()
		if err != nil || user.PasswordHash != current || cfg.AdminPasswordHash != current || cfg.AdminPassword != "" {
			t.Fatal("startup reverted the administrator credential")
		}
		if user.SessionEpoch != epoch || !bytes.Equal(cfg.SessionSecret, first.SessionSecret) {
			t.Fatal("startup invalidated active sessions")
		}
	}
}
