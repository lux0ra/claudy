package main

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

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
