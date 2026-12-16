package main

import (
	"testing"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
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
