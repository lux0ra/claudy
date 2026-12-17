package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

func TestFormatHints(t *testing.T) {
	tests := []struct {
		mime, name, bucket, ext string
		ok                      bool
	}{
		{"image/png", "x.png", "screenshots", "png", true},
		{"video/mp4", "x.mp4", "videos", "mp4", true},
		{"application/octet-stream", "x.MOV", "videos", "mov", true},
		{"", "x.jpeg", "screenshots", "jpg", true},
		{"text/html", "x.html", "files", "html", true},
	}
	for _, v := range tests {
		got, ok := storage.FormatFromHint(v.mime, v.name)
		if ok != v.ok || got.Bucket != v.bucket || got.Ext != v.ext {
			t.Errorf("format %s %s => %+v %v", v.mime, v.name, got, ok)
		}
	}
}

func TestToken(t *testing.T) {
	if auth.ConstantTimeEqual("", "") || auth.ConstantTimeEqual("a", "b") || !auth.ConstantTimeEqual("a", "a") {
		t.Fatal("incorrect token checking")
	}
}

func TestParseBytes(t *testing.T) {
	v, err := config.ParseBytes("2GB")
	if err != nil || v != 2<<30 {
		t.Fatalf("expected 2GiB, got %d (%v)", v, err)
	}
	v, err = config.ParseBytes("500MB")
	if err != nil || v != 500<<20 {
		t.Fatalf("expected 500MiB, got %d (%v)", v, err)
	}
}

func TestConfigRequiresSeparateAdminPassword(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef"
	t.Setenv("UPLOAD_TOKEN", token)
	t.Setenv("BASE_URL", "https://files.example.com")

	t.Setenv("ADMIN_PASSWORD", "")
	if _, err := config.Load(); err == nil {
		t.Fatal("expected error when ADMIN_PASSWORD is empty")
	}

	t.Setenv("ADMIN_PASSWORD", token)
	if _, err := config.Load(); err == nil {
		t.Fatal("expected error when ADMIN_PASSWORD equals UPLOAD_TOKEN")
	}

	t.Setenv("ADMIN_PASSWORD", "strong-separate-admin-pass")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
	// Existing configured server without STORAGE_MODE must preserve hybrid mode!
	if cfg.StorageMode != config.ModeHybrid || cfg.SetupMode {
		t.Fatalf("expected hybrid mode and setup_mode=false, got mode=%q setup=%v", cfg.StorageMode, cfg.SetupMode)
	}
}

func TestFreshInstallDefaultsToLocalSetupMode(t *testing.T) {
	t.Setenv("UPLOAD_TOKEN", "")
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("BASE_URL", "")
	t.Setenv("STORAGE_MODE", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("fresh install config load failed: %v", err)
	}
	if !cfg.SetupMode || cfg.StorageMode != config.ModeLocal || cfg.SetupToken == "" || cfg.UsesOCI() {
		t.Fatalf("unexpected fresh install config: setup=%v mode=%q tokenLen=%d usesOCI=%v", cfg.SetupMode, cfg.StorageMode, len(cfg.SetupToken), cfg.UsesOCI())
	}
}

func TestSessionSecretIndependentAndPersisted(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "claudy.db")
	keyPath := filepath.Join(tmp, "session.key")

	t.Setenv("UPLOAD_TOKEN", "0123456789abcdef0123456789abcdef")
	t.Setenv("BASE_URL", "https://files.example.com")
	t.Setenv("ADMIN_PASSWORD", "strong-separate-admin-pass")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("DB_PATH", dbPath)
	t.Setenv("SESSION_SECRET_FILE", keyPath)

	// Two config loads with identical ADMIN_PASSWORD must produce distinct 32-byte random secrets
	c1, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c1.MaxConcurrentHashes != 1 {
		t.Fatalf("expected default MaxConcurrentHashes=1, got %d", c1.MaxConcurrentHashes)
	}
	c2, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c1.SessionSecret) != 32 || len(c2.SessionSecret) != 32 {
		t.Fatalf("expected 32-byte random SessionSecret, got %d and %d", len(c1.SessionSecret), len(c2.SessionSecret))
	}
	if bytes.Equal(c1.SessionSecret, c2.SessionSecret) {
		t.Fatal("SessionSecret must be cryptographically random, not derived from ADMIN_PASSWORD")
	}

	// First boot persists the 32-byte random secret in session.key (0600), NOT in SQLite
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	applyPersistedSettings(context.Background(), database, &c1)

	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("expected session.key to be created: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected session.key mode 0600, got %o", info.Mode().Perm())
	}
	rawKey, err := os.ReadFile(keyPath)
	if err != nil || string(bytes.TrimSpace(rawKey)) != hex.EncodeToString(c1.SessionSecret) {
		t.Fatalf("unexpected session.key contents: err=%v", err)
	}
	if _, inDB, _ := database.GetSetting(context.Background(), "session_secret"); inDB {
		t.Fatal("session_secret must NOT be stored inside SQLite or its backups")
	}

	// Second boot loads the exact same SessionSecret from session.key so sessions survive restarts
	applyPersistedSettings(context.Background(), database, &c2)
	if !bytes.Equal(c1.SessionSecret, c2.SessionSecret) {
		t.Fatal("expected second boot to reuse persisted SessionSecret from session.key")
	}

	// Explicit SESSION_SECRET env var takes precedence over session.key
	t.Setenv("SESSION_SECRET", "explicit-env-session-secret-0123456789abcdef")
	c3, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	applyPersistedSettings(context.Background(), database, &c3)
	if string(c3.SessionSecret) != "explicit-env-session-secret-0123456789abcdef" {
		t.Fatal("expected explicit SESSION_SECRET env var to override session.key")
	}
}

func TestSetupMigrationPreservesLegacyUserWithIndependentSessionSecret(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "claudy.db")
	keyPath := filepath.Join(tmp, "session.key")

	t.Setenv("UPLOAD_TOKEN", "")
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("BASE_URL", "")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("DB_PATH", dbPath)
	t.Setenv("SESSION_SECRET_FILE", keyPath)

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	// Simulate an existing v2.1.0 Setup-Wizard DB that had admin_password_hash and no session.key
	pwHash, err := auth.HashPassword("existing-admin-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	_ = database.SetSetting(context.Background(), "setup_completed", "true")
	_ = database.SetSetting(context.Background(), "base_url", "https://files.example.com")
	_ = database.SetSetting(context.Background(), "admin_password_hash", pwHash)

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	applyPersistedSettings(context.Background(), database, &cfg)

	if cfg.SetupMode {
		t.Fatal("expected setup_mode=false for existing setup_completed DB")
	}
	if cfg.AdminPasswordHash != pwHash {
		t.Fatal("expected existing admin_password_hash to be loaded")
	}
	if len(cfg.SessionSecret) != 32 {
		t.Fatalf("expected 32-byte independent SessionSecret, got %d bytes", len(cfg.SessionSecret))
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("expected session.key to be created outside SQLite: %v", err)
	}

	// Verify session.key persists across next boot
	cfg2, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	applyPersistedSettings(context.Background(), database, &cfg2)
	if !bytes.Equal(cfg.SessionSecret, cfg2.SessionSecret) {
		t.Fatal("expected migrated session.key to persist across restarts")
	}
}

func TestPasswordRotationBeforeServing(t *testing.T) {
	d, e := db.Open(filepath.Join(t.TempDir(), "rotation.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	boot := func(p string) config.Config {
		c := config.Config{AdminPassword: p, SessionSecretFromEnv: true, SessionSecret: bytes.Repeat([]byte{7}, 32)}
		if e := applyPersistedSettings(t.Context(), d, &c); e != nil {
			t.Fatal(e)
		}
		return c
	}
	old := boot("first-password-abc")
	current := boot("second-password-abc")
	mgr := auth.NewManager("", current.AdminPassword, current.SessionSecret, false)
	mgr.Configure("", "", current.AdminPasswordHash, nil, false)
	if mgr.CheckAdminPassword("first-password-abc") || !mgr.CheckAdminPassword("second-password-abc") {
		t.Fatal("password rotation failed")
	}
	if bytes.Equal(old.SessionSecret, current.SessionSecret) {
		t.Fatal("old session key still active")
	}
	if !bytes.Equal(boot("second-password-abc").SessionSecret, current.SessionSecret) {
		t.Fatal("unexpected session change on restart")
	}
}
