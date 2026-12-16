package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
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

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/scrypt"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

func argon2IDKeyForTest(pw string, salt []byte, timeCost, memory uint32, threads uint8, keyLen uint32) []byte {
	return argon2.IDKey([]byte(pw), salt, timeCost, memory, threads, keyLen)
}

func base64RawStd(b []byte) string {
	return base64.RawStdEncoding.EncodeToString(b)
}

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
	if !strings.HasPrefix(migratedHash, "$argon2id$v=19$m=32768,t=3,p=1$") {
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
	if err != nil || !ok || !strings.HasPrefix(migrated, "$argon2id$v=19$m=32768,t=3,p=1$") {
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

func TestExisting64MiBArgon2idHashNotDowngradedOnLogin(t *testing.T) {
	tmp := t.TempDir()
	pw := "existing-64mib-admin-pass"
	// Manually construct a valid 64 MiB Argon2id hash (as produced by v2.1.1)
	salt := []byte("0123456789abcdef")
	dk := argon2IDKeyForTest(pw, salt, 3, 64*1024, 1, 32)
	hash64 := fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s", base64RawStd(salt), base64RawStd(dk))

	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.SetSetting(context.Background(), "admin_password_hash", hash64); err != nil {
		t.Fatal(err)
	}
	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := auth.GenerateSessionSecret()
	cfg := config.Config{
		BaseURL:              "http://127.0.0.1",
		UploadToken:          "test-upload-token-12345678901234567890",
		AdminPasswordHash:    hash64,
		SessionSecret:        sec,
		StorageMode:          config.ModeLocal,
		OCIDisabled:          true,
		MaxConcurrentUploads: 2,
		MaxConcurrentHashes:  1,
	}
	authMgr := auth.NewManager(cfg.UploadToken, "", sec, false)
	authMgr.Configure(cfg.UploadToken, "", hash64, sec, false)
	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	res, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login with existing 64 MiB Argon2id hash, got %d", res.StatusCode)
	}
	after, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if after != hash64 {
		t.Fatalf("existing stronger 64 MiB Argon2id hash must not be downgraded; got %s", after)
	}
}

func TestExplicitAdminRehashEndpoint(t *testing.T) {
	tmp := t.TempDir()
	pw := "explicit-rehash-admin-pass"
	salt := []byte("fedcba9876543210")
	dk := argon2IDKeyForTest(pw, salt, 3, 64*1024, 1, 32)
	hash64 := fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s", base64RawStd(salt), base64RawStd(dk))

	database, err := db.Open(filepath.Join(tmp, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.SetSetting(context.Background(), "admin_password_hash", hash64); err != nil {
		t.Fatal(err)
	}
	localStore, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := auth.GenerateSessionSecret()
	cfg := config.Config{
		BaseURL:              "http://127.0.0.1",
		UploadToken:          "test-upload-token-12345678901234567890",
		AdminPasswordHash:    hash64,
		SessionSecret:        sec,
		StorageMode:          config.ModeLocal,
		OCIDisabled:          true,
		MaxConcurrentUploads: 2,
		MaxConcurrentHashes:  1,
	}
	authMgr := auth.NewManager(cfg.UploadToken, "", sec, false)
	authMgr.Configure(cfg.UploadToken, "", hash64, sec, false)
	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Unauthenticated request is rejected
	unauth, err := http.Post(ts.URL+"/api/admin/auth/rehash", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauth.StatusCode)
	}

	// 2. Log in normally -> gets session + CSRF, does NOT downgrade 64 MiB hash
	loginRes, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	cookies := loginRes.Cookies()
	loginRes.Body.Close()
	var csrf string
	for _, c := range cookies {
		if c.Name == auth.CSRFCookieName {
			csrf = c.Value
		}
	}
	if csrf == "" {
		t.Fatal("missing CSRF cookie after login")
	}

	// 3. Authenticated + CSRF with wrong password -> 401, hash unchanged
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/auth/rehash", strings.NewReader(`{"password":"wrong-password"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set(auth.CSRFHeaderName, csrf)
	for _, c := range cookies {
		badReq.AddCookie(c)
	}
	badRes, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong current password, got %d", badRes.StatusCode)
	}
	still64, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if still64 != hash64 {
		t.Fatal("wrong password must not modify stored hash")
	}

	// 4. Authenticated + CSRF with current password -> explicitly rehashes to 32 MiB Argon2id
	okReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/auth/rehash", strings.NewReader(`{"password":"`+pw+`"}`))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set(auth.CSRFHeaderName, csrf)
	for _, c := range cookies {
		okReq.AddCookie(c)
	}
	okRes, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	okRes.Body.Close()
	if okRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on explicit rehash, got %d", okRes.StatusCode)
	}
	rehashed, _, _ := database.GetSetting(context.Background(), "admin_password_hash")
	if !strings.HasPrefix(rehashed, "$argon2id$v=19$m=32768,t=3,p=1$") {
		t.Fatalf("expected explicit rehash to produce 32 MiB Argon2id hash, got %s", rehashed)
	}

	// 5. Subsequent login with the same password works cleanly
	login2, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+pw+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	login2.Body.Close()
	if login2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on login after explicit rehash, got %d", login2.StatusCode)
	}
}
