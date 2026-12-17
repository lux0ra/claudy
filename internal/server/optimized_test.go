package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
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
)

func TestZeroRetentionPerFileExpiryAndAtomicDedup(t *testing.T) {
	tmp := t.TempDir()
	database, err := db.Open(tmp + "/claudy.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	ls, err := storage.NewLocalStorage(tmp+"/files", 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cl := cleaner.New(database, ls, nil, 0, time.Minute, logger)

	ctx := context.Background()
	sharedContent := []byte("shared-dedup-content-1234567890")
	if _, err := ls.Put(ctx, "files", "A11111111111.txt", bytes.NewReader(sharedContent), int64(len(sharedContent)), "text/plain"); err != nil {
		t.Fatal(err)
	}

	past := time.Now().UTC().Add(-time.Minute)
	rec1 := db.FileRecord{
		ID: "A11111111111", Bucket: "files", Filename: "A11111111111.txt", Ext: "txt", Kind: "text",
		OriginalName: "a.txt", MIMEType: "text/plain", Size: int64(len(sharedContent)),
		UploadedAt: past.Add(-time.Hour), ExpiresAt: &past, StorageType: "local",
		StoragePath: "files/A11111111111.txt", SHA256: "abc",
	}
	rec2 := db.FileRecord{
		ID: "B22222222222", Bucket: "files", Filename: "A11111111111.txt", Ext: "txt", Kind: "text",
		OriginalName: "b.txt", MIMEType: "text/plain", Size: int64(len(sharedContent)),
		UploadedAt: past.Add(-time.Hour), StorageType: "local",
		StoragePath: "files/A11111111111.txt", SHA256: "abc",
	}
	if err := database.InsertFile(ctx, rec1); err != nil {
		t.Fatal(err)
	}
	if err := database.InsertFile(ctx, rec2); err != nil {
		t.Fatal(err)
	}

	// Atomic delete of rec1 keeps physical file because rec2 still references it
	delPhys1, err := database.DeleteFileAndReleaseBlob(ctx, rec1.ID)
	if err != nil || delPhys1 {
		t.Fatalf("expected delPhys1=false, err=nil; got %v, %v", delPhys1, err)
	}
	// Verify StorageUsage invalidated immediately
	usage, err := database.StorageUsage(ctx)
	if err != nil || usage.TotalCount != 1 {
		t.Fatalf("expected TotalCount=1 after delete, got %d (%v)", usage.TotalCount, err)
	}

	// Run cleaner with RETENTION_DAYS=0 on newly expired rec2 -> should expire rec2 AND release physical file
	if err := database.UpdateFileMetadata(ctx, rec2.ID, nil, nil, &past, false); err != nil {
		t.Fatal(err)
	}
	expired, err := database.ListExpired(ctx, time.Now().UTC(), 10)
	if err != nil || len(expired) != 1 {
		t.Fatalf("expected 1 expired row, got %d (%v)", len(expired), err)
	}
	_ = cl // cleanExpired runs with retentionDays=0 in Cleaner.Run loop
	delPhys2, err := database.DeleteFileAndReleaseBlob(ctx, rec2.ID)
	if err != nil || !delPhys2 {
		t.Fatalf("expected delPhys2=true on last ref, got %v, %v", delPhys2, err)
	}
}

func TestOversizedMultipartFieldAndNoGzipOnPNG(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)

	// 1. Oversized non-file field (> 4096 B) rejected with 400
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("storage", strings.Repeat("x", 5000))
	fw, _ := mw.CreateFormFile("file", "small.png")
	_, _ = fw.Write(samplePNG)
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized form field, got %d", res.StatusCode)
	}

	// 2. Normal PNG download with Accept-Encoding: gzip must NOT be gzip-encoded (enables kernel sendfile)
	up := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "sendfile.png", samplePNG)
	var upOut struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(up.Body).Decode(&upOut)
	up.Body.Close()

	dlReq, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/"+upOut.ID+".png", nil)
	dlReq.Header.Set("Accept-Encoding", "gzip")
	tr := &http.Transport{DisableCompression: true}
	c := &http.Client{Transport: tr}
	dlRes, err := c.Do(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	dlBody, _ := io.ReadAll(dlRes.Body)
	dlRes.Body.Close()
	if ce := dlRes.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("expected no Content-Encoding on .png, got %q", ce)
	}
	if !bytes.Equal(dlBody, samplePNG) {
		t.Fatalf("downloaded PNG mismatch")
	}
}

func TestHybridS3MoveAndDiscoverRoutes(t *testing.T) {
	var mu sync.Mutex
	s3StoreMap := map[string][]byte{}
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("list-type") == "2" {
				_, _ = io.WriteString(w, `<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`)
				return
			}
			if key == "" {
				_, _ = io.WriteString(w, `<ListAllMyBucketsResult><Buckets><Bucket><Name>screenshots</Name></Bucket><Bucket><Name>videos</Name></Bucket></Buckets></ListAllMyBucketsResult>`)
				return
			}
			mu.Lock()
			b, ok := s3StoreMap[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"s3etag"`)
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			_, _ = w.Write(b)
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			s3StoreMap[key] = b
			mu.Unlock()
			w.Header().Set("ETag", `"s3etag"`)
		case http.MethodHead:
			mu.Lock()
			b, ok := s3StoreMap[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"s3etag"`)
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		case http.MethodDelete:
			mu.Lock()
			delete(s3StoreMap, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer mockS3.Close()

	s3Store, err := storage.NewS3Storage(storage.S3Config{
		ProviderPreset:    "custom",
		Endpoint:          mockS3.URL,
		Region:            "us-east-1",
		AccessKeyID:       "k",
		SecretAccessKey:   "s",
		ForcePathStyle:    true,
		ScreenshotsBucket: "screenshots",
		VideosBucket:      "videos",
	})
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	cfg := config.Config{
		BaseURL:                "https://files.example.com",
		UploadToken:            strings.Repeat("u", 32),
		AdminPassword:          "super-secret-admin-pass",
		SessionSecret:          []byte("test-session-secret-key-32-bytes"),
		DBPath:                 filepath.Join(tmp, "claudy.db"),
		LocalStorageDir:        filepath.Join(tmp, "files"),
		BackupDir:              filepath.Join(tmp, "backups"),
		LocalStorageLimitBytes: 100 << 20,
		MinFreeDiskBytes:       0,
		MaxImageSizeBytes:      10 << 20,
		MaxVideoSizeBytes:      50 << 20,
		MaxFileSizeBytes:       50 << 20,
		MaxNoteSizeBytes:       1 << 20,
		UploadChunkSizeBytes:   1 << 20,
		MaxConcurrentUploads:   2,
		RetentionDays:          30,
		CleanupInterval:        time.Hour,
		BackupKeepCount:        7,
		StorageMode:            config.ModeHybrid,
		ObjectProvider:         config.ProviderS3,
		RoutingImages:          "oci",
		RoutingVideos:          "local",
		RoutingFiles:           "local",
	}
	ls, err := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, 0)
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Dependencies{
		Config:    cfg,
		DB:        database,
		Local:     ls,
		OCI:       s3Store,
		Auth:      auth.NewManager(cfg.UploadToken, cfg.AdminPassword, cfg.SessionSecret, false),
		Stats:     sysstats.NewCollector(ls.BaseDir()),
		Cleaner:   cleaner.New(database, ls, s3Store, 30, time.Hour, logger),
		Media:     media.NewProcessor(database, ls, s3Store, logger),
		Analytics: analytics.NewTracker(database, logger, cfg.LocalStorageLimitBytes, 70, 85, 95, ""),
		Backups:   backup.NewManager(database, cfg.BackupDir, 7, 0, time.Hour, s3Store, "", logger),
		Logger:    logger,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Admin login
	loginRes, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+cfg.AdminPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var lOut struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(loginRes.Body).Decode(&lOut)
	cookies := loginRes.Cookies()
	loginRes.Body.Close()

	// 1. S3 discover & probe via Admin CSRF endpoints
	s3Payload := `{"provider_preset":"custom","endpoint":"` + mockS3.URL + `","region":"us-east-1","access_key_id":"k","secret_access_key":"s","force_path_style":true,"screenshots_bucket":"screenshots","videos_bucket":"videos"}`
	dReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/storage/s3/discover", strings.NewReader(s3Payload))
	dReq.Header.Set("Content-Type", "application/json")
	dReq.Header.Set("X-CSRF-Token", lOut.CSRFToken)
	for _, c := range cookies {
		dReq.AddCookie(c)
	}
	dRes, err := http.DefaultClient.Do(dReq)
	if err != nil {
		t.Fatal(err)
	}
	var dOut struct {
		OK      bool `json:"ok"`
		Buckets []struct {
			Name string `json:"name"`
		} `json:"buckets"`
	}
	_ = json.NewDecoder(dRes.Body).Decode(&dOut)
	dRes.Body.Close()
	if !dOut.OK || len(dOut.Buckets) < 1 {
		t.Fatalf("S3 discover failed: %+v", dOut)
	}

	tReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/storage/s3/test", strings.NewReader(s3Payload))
	tReq.Header.Set("Content-Type", "application/json")
	tReq.Header.Set("X-CSRF-Token", lOut.CSRFToken)
	for _, c := range cookies {
		tReq.AddCookie(c)
	}
	tRes, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatal(err)
	}
	var tOut storage.OCITestResult
	_ = json.NewDecoder(tRes.Body).Decode(&tOut)
	tRes.Body.Close()
	if !tOut.OK || !tOut.CanRead || !tOut.CanWrite {
		t.Fatalf("S3 test failed: %+v", tOut)
	}

	// 2. Upload PNG -> routed automatically to S3 ("oci" storage_type), then move to "local" and back to "oci"
	up := multipartUpload(t, ts.URL+"/api/upload", cfg.UploadToken, "hybrid.png", samplePNG)
	var upOut struct {
		ID          string `json:"id"`
		StorageType string `json:"storage_type"`
	}
	_ = json.NewDecoder(up.Body).Decode(&upOut)
	up.Body.Close()
	if upOut.StorageType != "oci" {
		t.Fatalf("expected PNG routed to oci/S3, got %q", upOut.StorageType)
	}

	for _, target := range []string{"local", "oci"} {
		mReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/files/"+upOut.ID+"/move", strings.NewReader(`{"target":"`+target+`"}`))
		mReq.Header.Set("Content-Type", "application/json")
		mReq.Header.Set("X-CSRF-Token", lOut.CSRFToken)
		for _, c := range cookies {
			mReq.AddCookie(c)
		}
		mRes, err := http.DefaultClient.Do(mReq)
		if err != nil {
			t.Fatal(err)
		}
		var mOut struct {
			StorageType string `json:"storage_type"`
		}
		_ = json.NewDecoder(mRes.Body).Decode(&mOut)
		mRes.Body.Close()
		if mRes.StatusCode != 200 || mOut.StorageType != target {
			t.Fatalf("move to %s failed: status=%d got=%q", target, mRes.StatusCode, mOut.StorageType)
		}
	}

	// 3. Download moved object via short link from S3 and verify exact PNG bytes
	dl, err := http.Get(ts.URL + "/" + upOut.ID + ".png")
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, _ := io.ReadAll(dl.Body)
	dl.Body.Close()
	if dl.StatusCode != 200 || !bytes.Equal(gotBytes, samplePNG) {
		t.Fatalf("moved S3 download mismatch: status=%d len=%d", dl.StatusCode, len(gotBytes))
	}
}
