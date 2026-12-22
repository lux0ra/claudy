package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

// memObjectBackend is an isolated in-memory S3-like backend for v2.7.5 validation tests.
type memObjectBackend struct {
	mu      sync.Mutex
	objects map[string][]byte
	putErr  error
}

func newMemObjectBackend() *memObjectBackend {
	return &memObjectBackend{objects: make(map[string][]byte)}
}

func (m *memObjectBackend) key(bucket, name string) string { return bucket + "/" + name }
func (m *memObjectBackend) Type() string                   { return storage.TypeOCI }
func (m *memObjectBackend) Destination(b string) string    { return "mem-s3://" + b }
func (m *memObjectBackend) Provider() string               { return config.ProviderS3 }
func (m *memObjectBackend) Region() string                 { return "test-1" }
func (m *memObjectBackend) Namespace() string              { return "mem" }
func (m *memObjectBackend) HasLifecycleDeleteRules(context.Context, string) (bool, error) {
	return true, nil
}
func (m *memObjectBackend) TestBucketAccess(context.Context, string) storage.OCITestResult {
	return storage.OCITestResult{OK: true}
}

func (m *memObjectBackend) Put(_ context.Context, bucket, name string, r io.ReadSeeker, size int64, _ string) (storage.ObjectMeta, error) {
	m.mu.Lock()
	err := m.putErr
	m.mu.Unlock()
	if err != nil {
		return storage.ObjectMeta{}, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return storage.ObjectMeta{}, err
	}
	sum := sha256.Sum256(data)
	m.mu.Lock()
	m.objects[m.key(bucket, name)] = data
	m.mu.Unlock()
	return storage.ObjectMeta{Size: int64(len(data)), ETag: `"` + hex.EncodeToString(sum[:8]) + `"`}, nil
}

func (m *memObjectBackend) Head(_ context.Context, bucket, name string) (storage.ObjectMeta, error) {
	m.mu.Lock()
	data, ok := m.objects[m.key(bucket, name)]
	m.mu.Unlock()
	if !ok {
		return storage.ObjectMeta{}, storage.ErrNotFound
	}
	return storage.ObjectMeta{Size: int64(len(data)), ETag: `"mem"`}, nil
}

func (m *memObjectBackend) Get(_ context.Context, bucket, name string, _ storage.GetOptions) (*storage.ObjectResult, error) {
	m.mu.Lock()
	data, ok := m.objects[m.key(bucket, name)]
	m.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	br := bytes.NewReader(cp)
	return &storage.ObjectResult{
		Body:       io.NopCloser(br),
		ReadSeeker: br,
		Meta:       storage.ObjectMeta{Size: int64(len(cp)), ETag: `"mem"`},
	}, nil
}

func (m *memObjectBackend) Delete(_ context.Context, bucket, name string) error {
	m.mu.Lock()
	delete(m.objects, m.key(bucket, name))
	m.mu.Unlock()
	return nil
}

func (m *memObjectBackend) ListAll(ctx context.Context, bucket string) ([]storage.OCIObjectInfo, error) {
	var out []storage.OCIObjectInfo
	err := m.ListPages(ctx, bucket, func(items []storage.OCIObjectInfo) error {
		out = append(out, items...)
		return nil
	})
	return out, err
}

func (m *memObjectBackend) ListPages(_ context.Context, bucket string, fn func([]storage.OCIObjectInfo) error) error {
	m.mu.Lock()
	prefix := bucket + "/"
	var items []storage.OCIObjectInfo
	for k, v := range m.objects {
		if strings.HasPrefix(k, prefix) {
			items = append(items, storage.OCIObjectInfo{
				Bucket:       bucket,
				Name:         strings.TrimPrefix(k, prefix),
				Size:         int64(len(v)),
				LastModified: time.Now().UTC(),
			})
		}
	}
	m.mu.Unlock()
	if len(items) == 0 {
		return nil
	}
	return fn(items)
}

func loginAdminCookies(t *testing.T, h http.Handler) ([]*http.Cookie, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"password":"super-secret-admin-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	var csrf string
	for _, c := range cookies {
		if c.Name == "claudy_csrf" {
			csrf = c.Value
		}
	}
	return cookies, csrf
}

func waitMoveJob(t *testing.T, srv *Server, ownerID string) *moveJobState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		srv.moveJobs.mu.Lock()
		snap := snapshotMoveJob(srv.moveJobs.jobs[ownerID])
		srv.moveJobs.mu.Unlock()
		if snap != nil && snap.Status != "running" {
			return snap
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for move job")
	return nil
}

func waitIntegrityJob(t *testing.T, srv *Server, ownerID string) *integrityJobState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		srv.integrityJobs.mu.Lock()
		snap := snapshotIntegrityJob(srv.integrityJobs.jobs[ownerID])
		srv.integrityJobs.mu.Unlock()
		if snap != nil && snap.Status != "running" {
			return snap
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for integrity job")
	return nil
}

func TestResumableUploadLocksStorageTarget(t *testing.T) {
	srv, database, _ := newUnitServer(t)
	mem := newMemObjectBackend()
	srv.setObject(mem)
	h := srv.Handler()
	cookies, csrf := loginAdminCookies(t, h)

	// Set category rule: archive -> oci
	raw, _ := json.Marshal(StorageRules{
		Categories: map[string]string{"archive": "oci"},
	})
	srv.cfgMu.Lock()
	srv.cfg.StorageRulesJSON = string(raw)
	srv.cfgMu.Unlock()

	initBody := `{"filename":"bundle.zip","size":1024}`
	req := httptest.NewRequest(http.MethodPost, "/api/uploads", bytes.NewBufferString(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("resumable init failed: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)

	// Change rule to local mid-upload — session target must stay locked to oci.
	raw2, _ := json.Marshal(StorageRules{
		Categories: map[string]string{"archive": "local"},
	})
	srv.cfgMu.Lock()
	srv.cfg.StorageRulesJSON = string(raw2)
	srv.cfgMu.Unlock()

	sess, err := database.GetUploadSession(context.Background(), out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.StorageTarget != storage.TypeOCI {
		t.Fatalf("expected locked target oci, got %q", sess.StorageTarget)
	}
}

func TestFallbackSpaceOnlyOnUploadFinalize(t *testing.T) {
	srv, _, local := newUnitServer(t)
	mem := newMemObjectBackend()
	srv.setObject(mem)
	ctx := context.Background()

	// Enable fallback in hybrid mode
	raw, _ := json.Marshal(StorageRules{
		Categories:      map[string]string{"other": "oci"},
		FallbackEnabled: true,
	})
	srv.cfgMu.Lock()
	srv.cfg.StorageRulesJSON = string(raw)
	srv.cfgMu.Unlock()

	payload := []byte("fallback-test-content")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	// 1. Auth error on S3 must NOT fallback to local
	mem.putErr = errors.New("403 AccessDenied")
	tmp, _ := local.CreateNamedTempFile("fb1")
	_, _ = tmp.Write(payload)
	_ = tmp.Close()
	defer local.RemoveTempFile(tmp.Name())
	if _, err := srv.finalizeUploadedTempFile(ctx, finalizeInput{
		TempPath:     tmp.Name(),
		OriginalName: "a.bin",
		Size:         int64(len(payload)),
		SHA256:       hexSum,
		Detected:     storage.DetectedFormat{Kind: "file", Bucket: "files", Ext: "bin", MIME: "application/octet-stream"},
		UseLocal:     false,
		OwnerID:      db.DefaultAdminID,
	}); err == nil {
		t.Fatal("auth error must NOT trigger fallback to local")
	}

	// 2. Insufficient space error on S3 MUST fallback to local when enabled
	mem.putErr = storage.ErrInsufficientSpace
	rec, err := srv.finalizeUploadedTempFile(ctx, finalizeInput{
		TempPath:     tmp.Name(),
		OriginalName: "b.bin",
		Size:         int64(len(payload)),
		SHA256:       hexSum,
		Detected:     storage.DetectedFormat{Kind: "file", Bucket: "files", Ext: "bin", MIME: "application/octet-stream"},
		UseLocal:     false,
		OwnerID:      db.DefaultAdminID,
	})
	if err != nil {
		t.Fatalf("expected fallback to local on ErrInsufficientSpace, got %v", err)
	}
	if rec.StorageType != storage.TypeLocal {
		t.Fatalf("expected fallback target local, got %s", rec.StorageType)
	}
}

func TestBulkMoveDedupFailureRetryAndIntegrity(t *testing.T) {
	srv, database, local := newUnitServer(t)
	mem := newMemObjectBackend()
	srv.setObject(mem)
	ctx := context.Background()

	// Create folder + tag for metadata preservation check
	folder, err := database.CreateFolderForOwner(ctx, db.DefaultAdminID, "Projects", "")
	if err != nil {
		t.Fatal(err)
	}
	tag, err := database.CreateTagForOwner(ctx, db.DefaultAdminID, "release", "")
	if err != nil {
		t.Fatal(err)
	}

	// Two deduplicated local files pointing to the same physical blob
	content := []byte("shared-dedup-payload-v275")
	sum := sha256.Sum256(content)
	shaHex := hex.EncodeToString(sum[:])
	if _, err := local.Put(ctx, "files", "dedup1234567.txt", bytes.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dedup1234567", "dedup2345678"} {
		rec := db.FileRecord{
			ID:           id,
			Bucket:       "files",
			Filename:     "dedup1234567.txt",
			Ext:          "txt",
			Kind:         "text",
			OriginalName: id + ".txt",
			MIMEType:     "text/plain",
			Size:         int64(len(content)),
			UploadedAt:   time.Now().UTC(),
			StorageType:  storage.TypeLocal,
			StoragePath:  "files/dedup1234567.txt",
			SHA256:       shaHex,
			FolderID:     folder.ID,
			Visibility:   db.VisibilityPrivate,
			OwnerID:      db.DefaultAdminID,
		}
		if err := database.InsertFile(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if err := database.SetFileTags(ctx, id, []string{tag.ID}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Force S3 write failure -> source stays local & intact, job records failed
	mem.putErr = errors.New("simulated S3 outage")
	job, aErr := srv.startMoveJob(db.DefaultAdminID, storage.TypeOCI, []string{"dedup1234567"})
	if aErr != nil {
		t.Fatal(aErr)
	}
	done := waitMoveJob(t, srv, db.DefaultAdminID)
	if done.Failed != 1 || done.Completed != 0 {
		t.Fatalf("expected 1 failed move, got %+v", done)
	}
	if _, err := local.Head(ctx, "files", "dedup1234567.txt"); err != nil {
		t.Fatal("source file must remain intact after failed move")
	}

	// 2. Recover S3 and retry failed job via HTTP handler
	mem.putErr = nil
	h := srv.Handler()
	cookies, csrf := loginAdminCookies(t, h)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/storage/moves/"+job.ID+"/retry", nil)
	req.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("retry failed: %d %s", w.Code, w.Body.String())
	}
	done = waitMoveJob(t, srv, db.DefaultAdminID)
	if done.Completed != 1 || done.Failed != 0 {
		t.Fatalf("expected retry completion, got %+v", done)
	}

	// Verify metadata preserved & sibling dedup2345678 STILL readable on local SSD
	m1, err := database.GetByID(ctx, "dedup1234567")
	if err != nil {
		t.Fatal(err)
	}
	if m1.StorageType != storage.TypeOCI || m1.FolderID != folder.ID || m1.Visibility != db.VisibilityPrivate || m1.OwnerID != db.DefaultAdminID {
		t.Fatalf("metadata lost after move: %+v", m1)
	}
	if _, err := local.Head(ctx, "files", "dedup1234567.txt"); err != nil {
		t.Fatal("shared local blob MUST NOT be deleted while dedup2345678 still references it")
	}

	// 3. Move dedup1234567 back from S3 -> Local
	_, aErr = srv.startMoveJob(db.DefaultAdminID, storage.TypeLocal, []string{"dedup1234567"})
	if aErr != nil {
		t.Fatal(aErr)
	}
	done = waitMoveJob(t, srv, db.DefaultAdminID)
	if done.Completed != 1 || done.Failed != 0 {
		t.Fatalf("expected move back to local to succeed, got %+v", done)
	}

	// 4. Integrity check on dedup1234567 (ok) and missing file (missing)
	ireq := httptest.NewRequest(http.MethodPost, "/api/admin/storage/integrity", bytes.NewBufferString(`{"file_ids":["dedup1234567","nonexistent"]}`))
	ireq.Header.Set("Content-Type", "application/json")
	ireq.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		ireq.AddCookie(c)
	}
	iw := httptest.NewRecorder()
	h.ServeHTTP(iw, ireq)
	if iw.Code != http.StatusAccepted {
		t.Fatalf("integrity start failed: %d %s", iw.Code, iw.Body.String())
	}
	ij := waitIntegrityJob(t, srv, db.DefaultAdminID)
	if ij.OKCount != 1 || ij.Missing != 1 || ij.Mismatch != 0 {
		t.Fatalf("unexpected integrity job result: %+v", ij)
	}

	// 5. Orphan cloud scan detects an untracked object without auto-deleting or auto-importing
	_, _ = mem.Put(ctx, "files", "stray.bin", bytes.NewReader([]byte("stray")), 5, "application/octet-stream")
	sreq := httptest.NewRequest(http.MethodPost, "/api/admin/storage/orphans/scan", bytes.NewBufferString(`{"scope":"cloud"}`))
	sreq.Header.Set("Content-Type", "application/json")
	sreq.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		sreq.AddCookie(c)
	}
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, sreq)
	if sw.Code != http.StatusOK {
		t.Fatalf("cloud orphan scan failed: %d %s", sw.Code, sw.Body.String())
	}
	var scanOut struct {
		Orphans []orphanObject `json:"orphans"`
	}
	_ = json.Unmarshal(sw.Body.Bytes(), &scanOut)
	found := false
	for _, o := range scanOut.Orphans {
		if o.Name == "stray.bin" && o.StorageType == storage.TypeOCI {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected stray.bin in cloud orphans, got %+v", scanOut.Orphans)
	}

	// Manual confirmed delete removes stray.bin
	dreq := httptest.NewRequest(http.MethodDelete, "/api/admin/storage/orphans", bytes.NewBufferString(`{"storage_type":"oci","bucket":"files","name":"stray.bin","confirm":true}`))
	dreq.Header.Set("Content-Type", "application/json")
	dreq.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		dreq.AddCookie(c)
	}
	dw := httptest.NewRecorder()
	h.ServeHTTP(dw, dreq)
	if dw.Code != http.StatusOK {
		t.Fatalf("orphan delete failed: %d %s", dw.Code, dw.Body.String())
	}
	if _, err := mem.Head(ctx, "files", "stray.bin"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("stray.bin should have been deleted from mock S3")
	}
}

func TestZipPreAllocGuardRejectsHugeEOCD(t *testing.T) {
	dir := t.TempDir()
	// Minimal crafted 22-byte EOCD claiming 10,000 entries (must be rejected BEFORE zip.NewReader).
	eocd := make([]byte, 22)
	eocd[0], eocd[1], eocd[2], eocd[3] = 0x50, 0x4b, 0x05, 0x06
	eocd[10], eocd[11] = byte(10000&0xff), byte(10000>>8)
	p := filepath.Join(dir, "bomb.zip")
	if err := os.WriteFile(p, eocd, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := checkZipCentralDirLimits(f, int64(len(eocd))); err == nil {
		t.Fatal("expected checkZipCentralDirLimits to reject 10,000-entry EOCD")
	}
}

func TestShareDownloadLimitedBlocksArchivePreview(t *testing.T) {
	srv, database, local := newUnitServer(t)
	ctx := context.Background()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("a.txt")
	_, _ = w.Write([]byte("hi"))
	_ = zw.Close()
	if _, err := local.Put(ctx, "files", "lim123456789.zip", bytes.NewReader(buf.Bytes()), int64(buf.Len()), "application/zip"); err != nil {
		t.Fatal(err)
	}
	rec := db.FileRecord{
		ID:           "lim123456789",
		Bucket:       "files",
		Filename:     "lim123456789.zip",
		Ext:          "zip",
		Kind:         "archive",
		OriginalName: "lim123456789.zip",
		MIMEType:     "application/zip",
		Size:         int64(buf.Len()),
		UploadedAt:   time.Now().UTC(),
		StorageType:  storage.TypeLocal,
		StoragePath:  "files/lim123456789.zip",
		Visibility:   db.VisibilityPrivate,
		OwnerID:      db.DefaultAdminID,
	}
	if err := database.InsertFile(ctx, rec); err != nil {
		t.Fatal(err)
	}
	link, err := database.CreateShareLink(ctx, db.CreateShareInput{
		TargetType:   db.ShareTargetFile,
		TargetID:     "lim123456789",
		OwnerID:      db.DefaultAdminID,
		MaxDownloads: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/shares/%s/archive", link.Token), nil)
	rw := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rw, req)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for download-limited share archive preview, got %d: %s", rw.Code, rw.Body.String())
	}
}
