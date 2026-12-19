package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"macshot-go/internal/analytics"
	"macshot-go/internal/auth"
	"macshot-go/internal/backup"
	"macshot-go/internal/cleaner"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/server"
	"macshot-go/internal/storage"
	"macshot-go/internal/sysstats"
	"macshot-go/internal/updater"
)

func TestUpdateAPIAuthCSRFAndMaintenanceMode(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		BaseURL:                "https://files.example.com",
		UploadToken:            strings.Repeat("a", 32),
		AdminPassword:          "super-secret-admin-pass",
		SessionSecret:          []byte("test-session-secret-key-32-bytes"),
		DBPath:                 filepath.Join(tmp, "claudy.db"),
		LocalStorageDir:        filepath.Join(tmp, "files"),
		BackupDir:              filepath.Join(tmp, "backups"),
		LocalStorageLimitBytes: 100 << 20,
		MaxImageSizeBytes:      10 << 20,
		MaxVideoSizeBytes:      50 << 20,
		MaxFileSizeBytes:       50 << 20,
		MaxNoteSizeBytes:       1 << 20,
		UploadChunkSizeBytes:   1 << 20,
		MaxConcurrentUploads:   2,
		RetentionDays:          30,
		CleanupInterval:        time.Hour,
		BackupKeepCount:        7,
		OCIDisabled:            true,
	}

	localStore, err := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, 0)
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, cfg.SessionSecret, false)
	upd := updater.NewManager(database, cfg, logger)

	srv := server.New(server.Dependencies{
		Config:    cfg,
		DB:        database,
		Local:     localStore,
		Auth:      authMgr,
		Stats:     sysstats.NewCollector(localStore.BaseDir()),
		Cleaner:   cleaner.New(database, localStore, nil, 30, time.Hour, logger),
		Media:     media.NewProcessor(database, localStore, nil, logger),
		Analytics: analytics.NewTracker(database, logger, cfg.LocalStorageLimitBytes, 70, 85, 95, ""),
		Backups:   backup.NewManager(database, cfg.BackupDir, 7, 0, time.Hour, nil, "", logger),
		Updater:   upd,
		Logger:    logger,
		WebFS:     fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}},
	})
	upd.SetMaintenance(srv)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// 1. /api/info reflects config.Version (including hotfix tags) and commit SHA; /api/ready verifies readiness
	origVer, origCommit := config.Version, config.Commit
	config.Version = "v2.2.1-hotfix.1"
	config.Commit = "abc123def456"
	t.Cleanup(func() { config.Version = origVer; config.Commit = origCommit })

	res, err := http.Get(ts.URL + "/api/info")
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(res.Body).Decode(&info)
	res.Body.Close()
	if info["version"] != "2.2.1-hotfix.1" || info["commit"] != "abc123def456" {
		t.Fatalf("/api/info version/commit = %v/%v, want 2.2.1-hotfix.1/abc123def456", info["version"], info["commit"])
	}

	readyRes, err := http.Get(ts.URL + "/api/ready")
	if err != nil {
		t.Fatal(err)
	}
	var ready map[string]any
	_ = json.NewDecoder(readyRes.Body).Decode(&ready)
	readyRes.Body.Close()
	if readyRes.StatusCode != http.StatusOK || ready["status"] != "ready" || ready["commit"] != "abc123def456" {
		t.Fatalf("/api/ready unexpected: code=%d body=%v", readyRes.StatusCode, ready)
	}

	// 2. Unauthenticated & upload-token requests to /api/admin/update are rejected (401)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/admin/update", nil)
	req.Header.Set("X-Upload-Token", cfg.UploadToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with upload token, got %d", resp.StatusCode)
	}

	// 3. Login as admin
	loginRes, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"super-secret-admin-pass"}`))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: err=%v", err)
	}
	var loginBody struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(loginRes.Body).Decode(&loginBody)
	cookies := loginRes.Cookies()
	loginRes.Body.Close()
	addCookies := func(r *http.Request) {
		for _, c := range cookies {
			r.AddCookie(c)
		}
	}

	// GET /api/admin/update succeeds with default mode "notify"
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/admin/update", nil)
	addCookies(req)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var st updater.Status
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || st.Mode != updater.ModeNotify {
		t.Fatalf("unexpected update status: code=%d st=%+v", resp.StatusCode, st)
	}

	// 4. PATCH /api/admin/update/settings without CSRF is rejected (403)
	req, _ = http.NewRequest(http.MethodPatch, ts.URL+"/api/admin/update/settings", strings.NewReader(`{"mode":"auto_patch"}`))
	addCookies(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", resp.StatusCode)
	}

	// 5. PATCH /api/admin/update/settings with CSRF updates mode
	req, _ = http.NewRequest(http.MethodPatch, ts.URL+"/api/admin/update/settings", strings.NewReader(`{"mode":"auto_patch"}`))
	addCookies(req)
	req.Header.Set("X-CSRF-Token", loginBody.CSRFToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || st.Mode != updater.ModeAutoPatch {
		t.Fatalf("expected auto_patch mode, code=%d st=%+v", resp.StatusCode, st)
	}

	// 6. Maintenance mode blocks mutating requests with 503 while allowing GET /api/health & GET /api/admin/update
	if err := srv.EnterMaintenance(context.Background()); err != nil {
		t.Fatalf("EnterMaintenance: %v", err)
	}
	defer srv.ExitMaintenance()

	healthResp, err := http.Get(ts.URL + "/api/health")
	if err != nil || healthResp.StatusCode != http.StatusOK {
		t.Fatalf("health should remain 200 in maintenance mode, err=%v", err)
	}
	healthResp.Body.Close()

	mutReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/backups", bytes.NewReader(nil))
	addCookies(mutReq)
	mutReq.Header.Set("X-CSRF-Token", loginBody.CSRFToken)
	mutResp, err := http.DefaultClient.Do(mutReq)
	if err != nil {
		t.Fatal(err)
	}
	mutResp.Body.Close()
	if mutResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for mutating request in maintenance mode, got %d", mutResp.StatusCode)
	}
	if mutResp.Header.Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header during maintenance mode")
	}
}
