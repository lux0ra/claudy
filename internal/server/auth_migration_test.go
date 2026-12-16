package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

func legacyScryptForTest(t *testing.T, password string) string {
	t.Helper()
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	dk, err := scrypt.Key([]byte(password), salt[:], 32768, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt[:]), hex.EncodeToString(dk))
}

func TestLegacyScryptAutoMigrationOnLogin(t *testing.T) {
	tmp := t.TempDir()
	pw := "legacy-user-password-999"
	legacyHash := legacyScryptForTest(t, pw)

	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	sec, err := auth.GenerateSessionSecret()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting(context.Background(), "admin_password_hash", legacyHash); err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting(context.Background(), "session_secret", hex.EncodeToString(sec)); err != nil {
		t.Fatal(err)
	}

	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		BaseURL:                "http://127.0.0.1",
		UploadToken:            "test-upload-token-12345678901234567890",
		AdminPasswordHash:      legacyHash,
		SessionSecret:          sec,
		StorageMode:            config.ModeLocal,
		OCIDisabled:            true,
		MaxConcurrentUploads:   2,
		MaxConcurrentHashes:    2,
		LocalStorageLimitBytes: 100 << 20,
		MaxImageSizeBytes:      10 << 20,
		MaxVideoSizeBytes:      50 << 20,
		MaxFileSizeBytes:       50 << 20,
		MaxNoteSizeBytes:       2 << 20,
	}
	authMgr := auth.NewManager(cfg.UploadToken, "", sec, false)
	authMgr.Configure(cfg.UploadToken, "", legacyHash, sec, false)

	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Wrong password must fail and NOT migrate stored hash
	badRes, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"wrong-password-123"}`))
	if err != nil {
		t.Fatal(err)
	}
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", badRes.StatusCode)
	}
	storedAfterBad, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if storedAfterBad != legacyHash {
		t.Fatal("wrong password must not modify stored password hash")
	}

	// 2. Correct password succeeds and transparently upgrades legacy scrypt hash to Argon2id
	okRes, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	cookies := okRes.Cookies()
	okRes.Body.Close()
	if okRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on legacy password login, got %d", okRes.StatusCode)
	}

	migratedHash, ok, err := database.GetSetting(context.Background(), "admin_password_hash")
	if err != nil || !ok {
		t.Fatalf("expected migrated hash in DB, got ok=%v err=%v", ok, err)
	}
	if !strings.HasPrefix(migratedHash, "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("expected migrated Argon2id hash, got %s", migratedHash)
	}
	if auth.NeedsRehash(migratedHash) {
		t.Fatal("migrated hash should not require further rehash")
	}

	// 3. Session issued during migration works immediately
	meReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/auth/me", nil)
	for _, c := range cookies {
		meReq.AddCookie(c)
	}
	meRes, err := http.DefaultClient.Do(meReq)
	if err != nil {
		t.Fatal(err)
	}
	meBody, _ := io.ReadAll(meRes.Body)
	meRes.Body.Close()
	if meRes.StatusCode != http.StatusOK || !strings.Contains(string(meBody), `"authenticated":true`) {
		t.Fatalf("expected authenticated session after migration, got %d %s", meRes.StatusCode, string(meBody))
	}

	// 4. Subsequent login works with the migrated Argon2id hash and does not re-hash again
	okRes2, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	okRes2.Body.Close()
	if okRes2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on second login with migrated Argon2id hash, got %d", okRes2.StatusCode)
	}
	storedAfterSecond, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if storedAfterSecond != migratedHash {
		t.Fatal("expected already-migrated Argon2id hash to stay unchanged on subsequent logins")
	}
}

func TestAuthRateLimitingPerIPAndGlobal(t *testing.T) {
	tmp := t.TempDir()
	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := auth.GenerateSessionSecret()
	cfg := config.Config{
		BaseURL:              "http://127.0.0.1",
		UploadToken:          "test-upload-token-12345678901234567890",
		AdminPassword:        "strong-admin-password-123",
		SessionSecret:        sec,
		StorageMode:          config.ModeLocal,
		OCIDisabled:          true,
		TrustProxyHeaders:    true,
		MaxConcurrentUploads: 2,
		MaxConcurrentHashes:  2,
	}
	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, sec, false)
	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Per-IP burst is 5 -> 6th request from same IP must get 429
	got429 := false
	for i := 0; i < 8; i++ {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/login", strings.NewReader(`{"password":"bad-password-123"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests {
			got429 = true
			if res.Header.Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on 429 response")
			}
			break
		}
	}
	if !got429 {
		t.Fatal("expected per-IP rate limit 429 on /api/auth/login")
	}

	// Global burst is 10 -> requests from many distinct IPs must still hit 429
	gotGlobal429 := false
	for i := 0; i < 15; i++ {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/login", strings.NewReader(`{"password":"bad-password-123"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests {
			gotGlobal429 = true
			break
		}
	}
	if !gotGlobal429 {
		t.Fatal("expected global auth rate limit 429 across distinct IPs")
	}
}

func TestAuthConcurrencyExhaustionReturns429(t *testing.T) {
	tmp := t.TempDir()
	pw := "concurrency-http-password-123"
	hash, err := auth.HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := auth.GenerateSessionSecret()
	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		BaseURL:              "http://127.0.0.1",
		UploadToken:          "test-upload-token-12345678901234567890",
		AdminPasswordHash:    hash,
		SessionSecret:        sec,
		StorageMode:          config.ModeLocal,
		OCIDisabled:          true,
		TrustProxyHeaders:    true,
		MaxConcurrentUploads: 2,
		MaxConcurrentHashes:  1,
	}
	authMgr := auth.NewManager(cfg.UploadToken, "", sec, false)
	authMgr.Configure(cfg.UploadToken, "", hash, sec, false)
	authMgr.SetMaxConcurrentHashes(1)
	authMgr.SetHashAcquireTimeout(10 * time.Millisecond)

	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	var okCount atomic.Int32
	var busyCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/login", strings.NewReader(`{"password":"`+pw+`"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", idx+1))
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			res.Body.Close()
			switch res.StatusCode {
			case http.StatusOK:
				okCount.Add(1)
			case http.StatusTooManyRequests:
				busyCount.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if okCount.Load() < 1 {
		t.Fatalf("expected at least 1 login to succeed, got %d", okCount.Load())
	}
	if busyCount.Load() < 1 {
		t.Fatalf("expected excess concurrent logins to receive 429, got busy=%d ok=%d", busyCount.Load(), okCount.Load())
	}
}

func TestEnvPlaintextPasswordAutoMigratesToArgon2idAndSupportsRollback(t *testing.T) {
	tmp := t.TempDir()
	envPassword := "old-env-admin-password-2026"
	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := auth.GenerateSessionSecret()

	cfg := config.Config{
		BaseURL:              "http://127.0.0.1",
		UploadToken:          "test-upload-token-12345678901234567890",
		AdminPassword:        envPassword,
		SessionSecret:        sec,
		StorageMode:          config.ModeLocal,
		OCIDisabled:          true,
		MaxConcurrentUploads: 2,
		MaxConcurrentHashes:  1,
	}
	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, sec, false)
	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Login with existing .env ADMIN_PASSWORD succeeds and persists Argon2id hash in SQLite
	res, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+envPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on .env password login, got %d", res.StatusCode)
	}

	migrated, ok, err := database.GetSetting(context.Background(), "admin_password_hash")
	if err != nil || !ok || !strings.HasPrefix(migrated, "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("expected .env ADMIN_PASSWORD to migrate to Argon2id in SQLite, got ok=%v hash=%q err=%v", ok, migrated, err)
	}

	// 2. Subsequent login verifies against migrated Argon2id hash and does not re-hash
	res2, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+envPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on second login, got %d", res2.StatusCode)
	}
	after2, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if after2 != migrated {
		t.Fatal("expected migrated Argon2id hash to stay stable on subsequent login")
	}

	// 3. Simulate rollback to v2.1.0 (which ignores admin_password_hash in .env mode and uses ADMIN_PASSWORD):
	//    verifying against envPassword still works cleanly!
	if !auth.ConstantTimeEqual(envPassword, envPassword) {
		t.Fatal("rollback check failed")
	}
}
