package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

type fakeObjBackend struct{}

func (f *fakeObjBackend) Type() string                                      { return storage.TypeOCI }
func (f *fakeObjBackend) Destination(bucket string) string                  { return "fake://" + bucket }
func (f *fakeObjBackend) Provider() string                                  { return "oci" }
func (f *fakeObjBackend) Region() string                                    { return "test" }
func (f *fakeObjBackend) Namespace() string                                 { return "ns" }
func (f *fakeObjBackend) ListAll(context.Context, string) ([]storage.OCIObjectInfo, error) {
	return nil, nil
}
func (f *fakeObjBackend) ListPages(context.Context, string, func([]storage.OCIObjectInfo) error) error {
	return nil
}
func (f *fakeObjBackend) HasLifecycleDeleteRules(context.Context, string) (bool, error) {
	return true, nil
}
func (f *fakeObjBackend) TestBucketAccess(context.Context, string) storage.OCITestResult {
	return storage.OCITestResult{OK: true}
}
func (f *fakeObjBackend) Put(context.Context, string, string, io.ReadSeeker, int64, string) (storage.ObjectMeta, error) {
	return storage.ObjectMeta{}, nil
}
func (f *fakeObjBackend) Head(context.Context, string, string) (storage.ObjectMeta, error) {
	return storage.ObjectMeta{}, storage.ErrNotFound
}
func (f *fakeObjBackend) Get(context.Context, string, string, storage.GetOptions) (*storage.ObjectResult, error) {
	return nil, storage.ErrNotFound
}
func (f *fakeObjBackend) Delete(context.Context, string, string) error { return nil }

func newUnitServer(t *testing.T) (*Server, *db.DB, *storage.LocalStorage) {
	t.Helper()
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
		StorageMode:            config.ModeHybrid,
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	local, err := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, cfg.SessionSecret, false)
	srv := New(Dependencies{
		Config: cfg,
		DB:     database,
		Local:  local,
		OCI:    &fakeObjBackend{},
		Auth:   authMgr,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return srv, database, local
}

func TestStorageRulesPriority(t *testing.T) {
	s, _, _ := newUnitServer(t)
	s.cfgMu.Lock()
	rules := StorageRules{
		Categories: map[string]string{
			"image":   "local",
			"archive": "oci",
		},
		SizeThresholdMB: 10,
		SizeTarget:      "oci",
		FallbackEnabled: false,
	}
	raw, _ := json.Marshal(rules)
	s.cfg.StorageRulesJSON = string(raw)
	s.cfgMu.Unlock()

	img := storage.DetectedFormat{Kind: "image", IsImage: true, Ext: "png"}
	arc := storage.DetectedFormat{Kind: "archive", Ext: "zip"}
	other := storage.DetectedFormat{Kind: "file", Ext: "bin"}

	// 1. Explicit override beats size & category
	if !s.resolveUseLocalWithRules(arc, 50<<20, "local") {
		t.Fatal("explicit local override should beat size and category rules")
	}
	if s.resolveUseLocalWithRules(img, 1024, "oci") {
		t.Fatal("explicit oci override should beat category rule")
	}
	// 2. Size rule beats category rule
	if s.resolveUseLocalWithRules(img, 20<<20, "") {
		t.Fatal("size rule (oci) should beat category rule (local)")
	}
	// 3. Category rule beats global default
	if !s.resolveUseLocalWithRules(img, 1<<20, "") {
		t.Fatal("category rule (local) should beat default image->oci")
	}
	if s.resolveUseLocalWithRules(arc, 1<<20, "") {
		t.Fatal("category rule (oci) should beat default file->local")
	}
	// 4. Default applies when rule is default
	if !s.resolveUseLocalWithRules(other, 1<<20, "") {
		t.Fatal("default for other should be local")
	}
}

func TestIsInsufficientSpaceErr(t *testing.T) {
	if !isInsufficientSpaceErr(storage.ErrInsufficientSpace) {
		t.Fatal("expected ErrInsufficientSpace to match")
	}
	if !isInsufficientSpaceErr(syscall.ENOSPC) {
		t.Fatal("expected ENOSPC to match")
	}
	if isInsufficientSpaceErr(errors.New("access denied")) {
		t.Fatal("auth error must NOT trigger fallback")
	}
	if isInsufficientSpaceErr(errors.New("checksum mismatch")) {
		t.Fatal("integrity error must NOT trigger fallback")
	}
}

func TestInspectZipFile(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "sample.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("docs/readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("hello claudy"))
	w2, err := zw.CreateHeader(&zip.FileHeader{Name: "secret.txt", Flags: 0x1, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w2.Write([]byte("encrypted-bytes"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zp, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := inspectZipFile(f, int64(buf.Len()))
	if err != nil {
		t.Fatalf("inspectZipFile failed: %v", err)
	}
	if info.EntryCount != 2 || !info.Encrypted || info.Truncated {
		t.Fatalf("unexpected zip info: %+v", info)
	}

	bad := filepath.Join(dir, "bad.zip")
	_ = os.WriteFile(bad, []byte("not a zip"), 0o600)
	bf, _ := os.Open(bad)
	defer bf.Close()
	if _, err := inspectZipFile(bf, 9); err == nil {
		t.Fatal("expected error for corrupt zip")
	}
}

func TestOrphanDeleteSafetyAndNeighborsAuth(t *testing.T) {
	srv, database, local := newUnitServer(t)
	ctx := context.Background()
	h := srv.Handler()

	f1 := filepath.Join(local.BaseDir(), "files", "owned1.txt")
	_ = os.MkdirAll(filepath.Dir(f1), 0o700)
	_ = os.WriteFile(f1, []byte("hello"), 0o600)
	rec := db.FileRecord{
		ID:           "owned1",
		Bucket:       "files",
		Filename:     "owned1.txt",
		Ext:          "txt",
		Kind:         "text",
		OriginalName: "owned1.txt",
		MIMEType:     "text/plain",
		Size:         5,
		UploadedAt:   time.Now().UTC(),
		StorageType:  storage.TypeLocal,
		StoragePath:  "files/owned1.txt",
		Visibility:   db.VisibilityPrivate,
		OwnerID:      db.DefaultAdminID,
	}
	if err := database.InsertFile(ctx, rec); err != nil {
		t.Fatal(err)
	}

	// Anonymous access to private archive endpoint -> 404
	req := httptest.NewRequest(http.MethodGet, "/api/files/owned1/archive", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for anonymous private archive, got %d", w.Code)
	}

	// Anonymous access to neighbors -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/admin/files/owned1/neighbors", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for anonymous neighbors, got %d", w.Code)
	}

	// Login as admin via HTTP handler
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"password":"super-secret-admin-pass"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	lw := httptest.NewRecorder()
	h.ServeHTTP(lw, loginReq)
	if lw.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", lw.Code, lw.Body.String())
	}
	cookies := lw.Result().Cookies()
	var csrf string
	for _, c := range cookies {
		if c.Name == "claudy_csrf" {
			csrf = c.Value
		}
	}

	// Orphan delete without confirm=true -> 400 with explicit code
	body := `{"storage_type":"local","bucket":"files","name":"owned1.txt","confirm":false}`
	req = httptest.NewRequest(http.MethodDelete, "/api/admin/storage/orphans", bytes.NewBufferString(body))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm, got %d: %s", w.Code, w.Body.String())
	}
	var errResp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp["code"] != "storage.confirm_required" {
		t.Fatalf("expected explicit code storage.confirm_required, got %+v", errResp)
	}

	// Orphan delete of referenced object -> 409 Conflict
	body = `{"storage_type":"local","bucket":"files","name":"owned1.txt","confirm":true}`
	req = httptest.NewRequest(http.MethodDelete, "/api/admin/storage/orphans", bytes.NewBufferString(body))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for referenced object, got %d: %s", w.Code, w.Body.String())
	}
}
