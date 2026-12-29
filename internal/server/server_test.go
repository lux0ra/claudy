package server_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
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
)

var samplePNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

var sampleMP4 = append([]byte{
	0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
	'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00,
	'i', 's', 'o', 'm', 'i', 's', 'o', '2',
}, bytes.Repeat([]byte("A"), 2048)...)

type testEnv struct {
	ts      *httptest.Server
	srv     *server.Server
	cfg     config.Config
	db      *db.DB
	local   *storage.LocalStorage
	backups *backup.Manager
}

func newTestEnv(t testing.TB, maxConcurrent int, localLimit int64) *testEnv {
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
		LocalStorageLimitBytes: localLimit,
		MinFreeDiskBytes:       0,
		MaxImageSizeBytes:      10 << 20,
		MaxVideoSizeBytes:      50 << 20,
		MaxFileSizeBytes:       50 << 20,
		MaxNoteSizeBytes:       1 << 20,
		UploadChunkSizeBytes:   1 << 20,
		MaxConcurrentUploads:   maxConcurrent,
		RetentionDays:          30,
		CleanupInterval:        time.Hour,
		BackupKeepCount:        7,
		AlertWarnPct:           70,
		AlertHighPct:           85,
		AlertCritPct:           95,
		OCIDisabled:            true,
	}

	localStore, err := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, cfg.MinFreeDiskBytes)
	if err != nil {
		t.Fatalf("local storage: %v", err)
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("db open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, cfg.SessionSecret, false)
	stats := sysstats.NewCollector(localStore.BaseDir())
	cl := cleaner.New(database, localStore, nil, cfg.RetentionDays, cfg.CleanupInterval, logger)
	med := media.NewProcessor(database, localStore, nil, logger)
	trk := analytics.NewTracker(database, logger, cfg.LocalStorageLimitBytes, 70, 85, 95, "")
	bkp := backup.NewManager(database, cfg.BackupDir, 7, 0, time.Hour, nil, "", logger)

	webFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(`<!doctype html><html><head><!-- OG_TAGS --></head><body>CLAUDY</body></html>`)},
	}

	s := server.New(server.Dependencies{
		Config:    cfg,
		DB:        database,
		Local:     localStore,
		OCI:       nil,
		Auth:      authMgr,
		Stats:     stats,
		Cleaner:   cl,
		Media:     med,
		Analytics: trk,
		Backups:   bkp,
		Logger:    logger,
		WebFS:     webFS,
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{ts: ts, srv: s, cfg: cfg, db: database, local: localStore, backups: bkp}
}

func multipartUpload(t testing.TB, url, token, filename string, data []byte) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write(data)
	_ = w.Close()

	req, _ := http.NewRequest(http.MethodPost, url, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if token != "" {
		req.Header.Set("X-Upload-Token", token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do upload: %v", err)
	}
	return res
}

func loginAdmin(t testing.TB, env *testEnv) ([]*http.Cookie, string) {
	t.Helper()
	res, err := http.Post(env.ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"`+env.cfg.AdminPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrf_token"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	cookies := res.Cookies()
	res.Body.Close()
	if res.StatusCode != 200 || !out.Authenticated || out.CSRFToken == "" {
		t.Fatalf("admin login failed: status=%d data=%+v", res.StatusCode, out)
	}
	return cookies, out.CSRFToken
}

func TestRoutingRemovedLegacyAPIAndJSON404(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)

	// New /api/health works
	res, _ := http.Get(env.ts.URL + "/api/health")
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 on /api/health, got %d", res.StatusCode)
	}

	// Removed legacy API routes must NOT work
	for _, old := range []string{"/health", "/admin"} {
		r, _ := http.Get(env.ts.URL + old)
		r.Body.Close()
		if r.StatusCode != 404 {
			t.Fatalf("expected 404 on removed legacy route %s, got %d", old, r.StatusCode)
		}
	}
	rUp := multipartUpload(t, env.ts.URL+"/upload", env.cfg.UploadToken, "a.png", samplePNG)
	rUp.Body.Close()
	if rUp.StatusCode != 405 && rUp.StatusCode != 404 {
		t.Fatalf("expected 404/405 on removed /upload, got %d", rUp.StatusCode)
	}

	// Unknown /api/* returns JSON 404
	r404, _ := http.Get(env.ts.URL + "/api/does-not-exist")
	ct := r404.Header.Get("Content-Type")
	r404.Body.Close()
	if r404.StatusCode != 404 || !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("expected JSON 404 on unknown /api/*, got %d %q", r404.StatusCode, ct)
	}
}

func TestShortLinksAnyFileDangerousInlineAndLegacyLinks(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)

	// 1. Upload PNG -> 12-char Base62 short link
	res := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "shot.png", samplePNG)
	if res.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", res.StatusCode)
	}
	var up map[string]any
	_ = json.NewDecoder(res.Body).Decode(&up)
	res.Body.Close()
	id := up["id"].(string)
	if !storage.ValidShortID.MatchString(id) {
		t.Fatalf("expected 12-char Base62 id, got %q", id)
	}

	// Viewer /{id} injects Claudy OG tags
	vRes, _ := http.Get(env.ts.URL + "/" + id)
	vBody, _ := io.ReadAll(vRes.Body)
	vRes.Body.Close()
	if vRes.StatusCode != 200 || !strings.Contains(string(vBody), `content="Claudy"`) || !strings.Contains(string(vBody), `property="og:image"`) {
		t.Fatalf("viewer missing Claudy OG tags: %s", string(vBody))
	}

	// Direct /{id}.png serves bytes + ETag + 304
	dRes, _ := http.Get(env.ts.URL + "/" + id + ".png")
	etag := dRes.Header.Get("ETag")
	dRes.Body.Close()
	if dRes.StatusCode != 200 || etag == "" {
		t.Fatalf("direct short link failed: status=%d etag=%q", dRes.StatusCode, etag)
	}

	// 2. Upload HTML file -> accepted as arbitrary file, served as sandboxed attachment (NO XSS)
	htmlRes := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "page.html", []byte("<html><script>alert(1)</script></html>"))
	if htmlRes.StatusCode != 200 {
		t.Fatalf("expected 200 for html upload, got %d", htmlRes.StatusCode)
	}
	var htmlUp map[string]any
	_ = json.NewDecoder(htmlRes.Body).Decode(&htmlUp)
	htmlRes.Body.Close()
	htmlID := htmlUp["id"].(string)

	rawHTML, _ := http.Get(env.ts.URL + "/" + htmlID + ".html")
	disp := rawHTML.Header.Get("Content-Disposition")
	csp := rawHTML.Header.Get("Content-Security-Policy")
	rawHTML.Body.Close()
	if !strings.Contains(disp, "attachment") || csp != "sandbox" {
		t.Fatalf("expected HTML to be served as sandboxed attachment, got disp=%q csp=%q", disp, csp)
	}

	// 3. Preserved legacy public links (/screenshots/{32hex}.png, /raw/..., /v/...) work
	legacyName := strings.Repeat("f", 32) + ".png"
	p, _ := env.local.SafePath("screenshots", legacyName)
	_ = os.WriteFile(p, samplePNG, 0o600)
	legRes, _ := http.Get(env.ts.URL + "/screenshots/" + legacyName)
	legRes.Body.Close()
	if legRes.StatusCode != 200 {
		t.Fatalf("expected legacy link 200, got %d", legRes.StatusCode)
	}
	rawLegRes, _ := http.Get(env.ts.URL + "/raw/screenshots/" + legacyName)
	rawLegRes.Body.Close()
	if rawLegRes.StatusCode != 200 {
		t.Fatalf("expected legacy /raw link 200, got %d", rawLegRes.StatusCode)
	}
	vLegRes, _ := http.Get(env.ts.URL + "/v/" + id)
	vLegRes.Body.Close()
	if vLegRes.StatusCode != 200 {
		t.Fatalf("expected legacy /v/ link 200, got %d", vLegRes.StatusCode)
	}
}

func TestDeduplicationPinBulkAndStreamingZip(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	cookies, csrf := loginAdmin(t, env)

	// Upload same PNG twice -> two distinct short IDs sharing one physical blob
	r1 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "dup.png", samplePNG)
	var u1 map[string]any
	_ = json.NewDecoder(r1.Body).Decode(&u1)
	r1.Body.Close()

	r2 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "dup.png", samplePNG)
	var u2 map[string]any
	_ = json.NewDecoder(r2.Body).Decode(&u2)
	r2.Body.Close()

	id1, id2 := u1["id"].(string), u2["id"].(string)
	if id1 == id2 {
		t.Fatal("deduped uploads must still have distinct public IDs")
	}

	// Streaming ZIP of both files (handles duplicate original names)
	zipReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/files/zip", strings.NewReader(`{"ids":["`+id1+`","`+id2+`"]}`))
	for _, c := range cookies {
		zipReq.AddCookie(c)
	}
	zipReq.Header.Set("Content-Type", "application/json")
	zipReq.Header.Set(auth.CSRFHeaderName, csrf)
	zipRes, err := http.DefaultClient.Do(zipReq)
	if err != nil {
		t.Fatal(err)
	}
	zipBytes, _ := io.ReadAll(zipRes.Body)
	zipRes.Body.Close()
	if zipRes.StatusCode != 200 {
		t.Fatalf("expected zip 200, got %d", zipRes.StatusCode)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("invalid zip archive: err=%v files=%d", err, len(zr.File))
	}
	if zr.File[0].Name == zr.File[1].Name {
		t.Fatalf("expected deduplicated zip entry names, got %q and %q", zr.File[0].Name, zr.File[1].Name)
	}
	if zr.File[0].Method != zip.Store {
		t.Fatalf("expected ZIP Store for PNG, got method %d", zr.File[0].Method)
	}

	// Delete first record -> second record MUST still serve bytes!
	delReq, _ := http.NewRequest(http.MethodDelete, env.ts.URL+"/api/admin/files/"+id1, nil)
	for _, c := range cookies {
		delReq.AddCookie(c)
	}
	delReq.Header.Set(auth.CSRFHeaderName, csrf)
	delRes, _ := http.DefaultClient.Do(delReq)
	delRes.Body.Close()
	if delRes.StatusCode != 200 {
		t.Fatalf("delete id1 failed: %d", delRes.StatusCode)
	}

	stillThere, _ := http.Get(env.ts.URL + "/" + id2 + ".png")
	stillThere.Body.Close()
	if stillThere.StatusCode != 200 {
		t.Fatalf("deleting first dedup record broke second record: status=%d", stillThere.StatusCode)
	}

	// Bulk pin & bulk delete
	bulkPin, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/files/bulk", strings.NewReader(`{"action":"pin","ids":["`+id2+`"]}`))
	for _, c := range cookies {
		bulkPin.AddCookie(c)
	}
	bulkPin.Header.Set(auth.CSRFHeaderName, csrf)
	bpRes, _ := http.DefaultClient.Do(bulkPin)
	bpRes.Body.Close()
	if bpRes.StatusCode != 200 {
		t.Fatalf("bulk pin failed: %d", bpRes.StatusCode)
	}
	rec2, _ := env.db.GetByID(t.Context(), id2)
	if !rec2.Pinned {
		t.Fatal("expected id2 to be pinned")
	}
}

func TestResumableUploadsNotesTokensAndBackup(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	cookies, csrf := loginAdmin(t, env)

	// 1. Resumable upload (init -> PATCH chunk 1 -> duplicate offset 409 -> HEAD -> PATCH chunk 2 -> complete)
	initReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/uploads", strings.NewReader(`{"filename":"clip.mp4","size":`+string(rune(0))+``))
	_ = initReq
	initBody := `{"filename":"clip.mp4","size":` + jsonInt(len(sampleMP4)) + `,"retention_days":7}`
	reqInit, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/uploads", strings.NewReader(initBody))
	reqInit.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	reqInit.Header.Set("Content-Type", "application/json")
	resInit, err := http.DefaultClient.Do(reqInit)
	if err != nil || resInit.StatusCode != 201 {
		t.Fatalf("resumable init failed: err=%v status=%d", err, resInit.StatusCode)
	}
	var sess struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resInit.Body).Decode(&sess)
	resInit.Body.Close()

	half := len(sampleMP4) / 2
	p1, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/uploads/"+sess.ID, bytes.NewReader(sampleMP4[:half]))
	p1.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	p1.Header.Set("Upload-Offset", "0")
	r1, _ := http.DefaultClient.Do(p1)
	r1.Body.Close()
	if r1.StatusCode != 200 {
		t.Fatalf("patch 1 failed: %d", r1.StatusCode)
	}

	// Duplicate offset 0 must return 409 Conflict
	dupP, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/uploads/"+sess.ID, bytes.NewReader(sampleMP4[:half]))
	dupP.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	dupP.Header.Set("Upload-Offset", "0")
	dupR, _ := http.DefaultClient.Do(dupP)
	dupR.Body.Close()
	if dupR.StatusCode != 409 {
		t.Fatalf("expected 409 on duplicate chunk offset, got %d", dupR.StatusCode)
	}

	// HEAD returns current offset
	hReq, _ := http.NewRequest(http.MethodHead, env.ts.URL+"/api/uploads/"+sess.ID, nil)
	hReq.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	hRes, _ := http.DefaultClient.Do(hReq)
	hRes.Body.Close()
	if hRes.Header.Get("Upload-Offset") != jsonInt(half) {
		t.Fatalf("expected Upload-Offset %d, got %s", half, hRes.Header.Get("Upload-Offset"))
	}

	// Second chunk + complete
	p2, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/uploads/"+sess.ID, bytes.NewReader(sampleMP4[half:]))
	p2.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	p2.Header.Set("Upload-Offset", jsonInt(half))
	r2, _ := http.DefaultClient.Do(p2)
	r2.Body.Close()
	if r2.StatusCode != 200 {
		t.Fatalf("patch 2 failed: %d", r2.StatusCode)
	}

	cReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/uploads/"+sess.ID+"/complete", nil)
	cReq.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	cRes, _ := http.DefaultClient.Do(cReq)
	var comp map[string]any
	_ = json.NewDecoder(cRes.Body).Decode(&comp)
	cRes.Body.Close()
	if cRes.StatusCode != 200 || comp["id"] == "" {
		t.Fatalf("complete failed: status=%d body=%+v", cRes.StatusCode, comp)
	}

	// 2. Create text/code note
	nReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/notes", strings.NewReader(`{"title":"hello","content":"package main\nfunc main(){}","language":"go","retention_days":7}`))
	for _, c := range cookies {
		nReq.AddCookie(c)
	}
	nReq.Header.Set(auth.CSRFHeaderName, csrf)
	nRes, _ := http.DefaultClient.Do(nReq)
	var note map[string]any
	_ = json.NewDecoder(nRes.Body).Decode(&note)
	nRes.Body.Close()
	if nRes.StatusCode != 201 {
		t.Fatalf("create note failed: %d", nRes.StatusCode)
	}
	noteID := note["id"].(string)
	rawNote, _ := http.Get(env.ts.URL + "/" + noteID + ".go")
	rawNoteBody, _ := io.ReadAll(rawNote.Body)
	rawNote.Body.Close()
	if rawNote.StatusCode != 200 || !strings.Contains(string(rawNoteBody), "package main") {
		t.Fatalf("raw note failed: status=%d body=%s", rawNote.StatusCode, string(rawNoteBody))
	}

	// 3. Scoped API Token: create -> upload -> revoke -> 401
	tReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/tokens", strings.NewReader(`{"name":"CLI","scopes":"upload"}`))
	for _, c := range cookies {
		tReq.AddCookie(c)
	}
	tReq.Header.Set(auth.CSRFHeaderName, csrf)
	tRes, _ := http.DefaultClient.Do(tReq)
	var tokOut struct {
		Token  db.APIToken `json:"token"`
		Secret string      `json:"secret"`
	}
	_ = json.NewDecoder(tRes.Body).Decode(&tokOut)
	tRes.Body.Close()
	if tRes.StatusCode != 201 || tokOut.Secret == "" {
		t.Fatalf("create token failed: %d", tRes.StatusCode)
	}

	upTok := multipartUpload(t, env.ts.URL+"/api/upload", tokOut.Secret, "via-token.png", samplePNG)
	upTok.Body.Close()
	if upTok.StatusCode != 200 {
		t.Fatalf("upload with scoped API token failed: %d", upTok.StatusCode)
	}

	revReq, _ := http.NewRequest(http.MethodDelete, env.ts.URL+"/api/admin/tokens/"+tokOut.Token.ID, nil)
	for _, c := range cookies {
		revReq.AddCookie(c)
	}
	revReq.Header.Set(auth.CSRFHeaderName, csrf)
	revRes, _ := http.DefaultClient.Do(revReq)
	revRes.Body.Close()

	upRev := multipartUpload(t, env.ts.URL+"/api/upload", tokOut.Secret, "revoked.png", samplePNG)
	upRev.Body.Close()
	if upRev.StatusCode != 401 {
		t.Fatalf("expected 401 after token revoke, got %d", upRev.StatusCode)
	}

	// 4. SQLite VACUUM INTO Backup & Integrity Check
	bInfo, err := env.backups.CreateBackup(t.Context())
	if err != nil || bInfo.Size <= 0 {
		t.Fatalf("sqlite backup failed: err=%v info=%+v", err, bInfo)
	}
}

func TestStorageOverflowRejected(t *testing.T) {
	// Tiny 500-byte local limit -> 2KB MP4 must be rejected with 507
	env := newTestEnv(t, 2, 500)
	res := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "big.mp4", sampleMP4)
	res.Body.Close()
	if res.StatusCode != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 Insufficient Storage, got %d", res.StatusCode)
	}
}

func TestMarkdownUploadNoteShortLinksAndSafety(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	cookies, csrf := loginAdmin(t, env)

	mdSample := []byte("# Claudy Guide\n\n| Col | Val |\n| --- | --- |\n| A | B |\n\n- [x] Done\n\n```go\nfunc main() {}\n```\n")

	// 1. Upload .md and .markdown files
	for _, fname := range []string{"readme.md", "doc.markdown"} {
		res := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, fname, mdSample)
		if res.StatusCode != 200 {
			t.Fatalf("expected 200 for %s, got %d", fname, res.StatusCode)
		}
		var up map[string]any
		_ = json.NewDecoder(res.Body).Decode(&up)
		res.Body.Close()
		id := up["id"].(string)
		if !storage.ValidShortID.MatchString(id) {
			t.Fatalf("expected 12-char Base62 ID, got %q", id)
		}

		// Viewer /{id}
		vRes, _ := http.Get(env.ts.URL + "/" + id)
		vRes.Body.Close()
		if vRes.StatusCode != 200 {
			t.Fatalf("viewer /%s failed: %d", id, vRes.StatusCode)
		}

		// Raw /{id}.ext with safe Content-Type and nosniff
		ext := strings.TrimPrefix(filepath.Ext(fname), ".")
		rawRes, _ := http.Get(env.ts.URL + "/" + id + "." + ext)
		ct := rawRes.Header.Get("Content-Type")
		nosniff := rawRes.Header.Get("X-Content-Type-Options")
		rawBody, _ := io.ReadAll(rawRes.Body)
		rawRes.Body.Close()
		if rawRes.StatusCode != 200 || !strings.HasPrefix(ct, "text/plain") || nosniff != "nosniff" {
			t.Fatalf("unexpected raw md headers: status=%d ct=%q nosniff=%q", rawRes.StatusCode, ct, nosniff)
		}
		if !strings.Contains(string(rawBody), "# Claudy Guide") {
			t.Fatalf("raw md body mismatch")
		}
	}

	// 2. Create Markdown note via /api/admin/notes
	nReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/notes", strings.NewReader(`{"title":"spec","content":"# Spec\n\n- [x] GFM","language":"markdown","retention_days":30}`))
	for _, c := range cookies {
		nReq.AddCookie(c)
	}
	nReq.Header.Set("Content-Type", "application/json")
	nReq.Header.Set(auth.CSRFHeaderName, csrf)
	nRes, _ := http.DefaultClient.Do(nReq)
	var note map[string]any
	_ = json.NewDecoder(nRes.Body).Decode(&note)
	nRes.Body.Close()
	if nRes.StatusCode != 201 || note["ext"] != "md" || note["language"] != "markdown" {
		t.Fatalf("markdown note creation failed: status=%d body=%+v", nRes.StatusCode, note)
	}

	// 3. Large Markdown document (400 KB) uploads & serves cleanly
	largeMD := bytes.Repeat([]byte("## Heading\n\nParagraph with **bold** and `code`.\n\n"), 8500)
	lRes := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "large.md", largeMD)
	lRes.Body.Close()
	if lRes.StatusCode != 200 {
		t.Fatalf("expected 200 for large md, got %d", lRes.StatusCode)
	}
}

func TestPublicInfoAndSetupWizardSecurity(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		SetupMode:              true,
		SetupToken:             "one-time-setup-secret-token-1234",
		StorageMode:            config.ModeLocal,
		OCIDisabled:            true,
		DBPath:                 filepath.Join(tmp, "fresh.db"),
		LocalStorageDir:        filepath.Join(tmp, "files"),
		LocalStorageLimitBytes: 100 << 20,
		MaxImageSizeBytes:      10 << 20,
		MaxVideoSizeBytes:      50 << 20,
		MaxFileSizeBytes:       50 << 20,
		MaxNoteSizeBytes:       1 << 20,
		UploadChunkSizeBytes:   1 << 20,
		MaxConcurrentUploads:   2,
		RetentionDays:          30,
		SessionSecret:          []byte("initial-ephemeral-secret-32-bytes"),
	}
	localStore, _ := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, 0)
	database, _ := db.Open(cfg.DBPath)
	t.Cleanup(func() { _ = database.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authMgr := auth.NewManager("", "", cfg.SessionSecret, false)
	s := server.New(server.Dependencies{
		Config: cfg,
		DB:     database,
		Local:  localStore,
		Auth:   authMgr,
		Stats:  sysstats.NewCollector(localStore.BaseDir()),
		Logger: logger,
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)

	// 1. /api/info returns public capabilities without secrets
	infoRes, _ := http.Get(ts.URL + "/api/info")
	infoBody, _ := io.ReadAll(infoRes.Body)
	infoRes.Body.Close()
	if infoRes.StatusCode != 200 || !strings.Contains(string(infoBody), `"api_version":"2"`) || strings.Contains(string(infoBody), cfg.SetupToken) {
		t.Fatalf("unexpected /api/info response: status=%d body=%s", infoRes.StatusCode, string(infoBody))
	}

	// 2. /api/setup/complete without valid X-Setup-Token -> 401
	unauth, _ := http.Post(ts.URL+"/api/setup/complete", "application/json", strings.NewReader(`{"admin_password":"strong-password-123","base_url":"https://files.example.com","storage_mode":"local"}`))
	unauth.Body.Close()
	if unauth.StatusCode != 401 {
		t.Fatalf("expected 401 without X-Setup-Token, got %d", unauth.StatusCode)
	}

	// 3. Complete setup in pure local mode with valid X-Setup-Token
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/setup/complete", strings.NewReader(`{"admin_password":"strong-password-123","base_url":"http://127.0.0.1:8081","storage_mode":"local","local_storage_limit":"10GB","retention_days":30}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Setup-Token", cfg.SetupToken)
	compRes, err := http.DefaultClient.Do(req)
	if err != nil || compRes.StatusCode != 200 {
		t.Fatalf("setup complete failed: err=%v status=%d", err, compRes.StatusCode)
	}
	var compData struct {
		Completed   bool   `json:"completed"`
		UploadToken string `json:"upload_token"`
	}
	_ = json.NewDecoder(compRes.Body).Decode(&compData)
	compRes.Body.Close()
	if !compData.Completed || compData.UploadToken == "" {
		t.Fatalf("unexpected setup response: %+v", compData)
	}

	// 4. Subsequent /api/setup/complete MUST be permanently locked (403)
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/setup/complete", strings.NewReader(`{}`))
	req2.Header.Set("X-Setup-Token", cfg.SetupToken)
	lockedRes, _ := http.DefaultClient.Do(req2)
	lockedRes.Body.Close()
	if lockedRes.StatusCode != 403 {
		t.Fatalf("expected 403 after setup completion, got %d", lockedRes.StatusCode)
	}

	// 5. Generated upload token works immediately in local mode without OCI
	upRes := multipartUpload(t, ts.URL+"/api/upload", compData.UploadToken, "local.png", samplePNG)
	upRes.Body.Close()
	if upRes.StatusCode != 200 {
		t.Fatalf("expected 200 upload in local mode, got %d", upRes.StatusCode)
	}
	tok, e := database.FindAPITokenByHash(t.Context(), auth.HashToken(compData.UploadToken))
	if e != nil {
		t.Fatal(e)
	}
	if e = database.RevokeAPIToken(t.Context(), tok.ID); e != nil {
		t.Fatal(e)
	}
	revoked := multipartUpload(t, ts.URL+"/api/upload", compData.UploadToken, "revoked.png", samplePNG)
	defer revoked.Body.Close()
	if revoked.StatusCode != 401 {
		t.Fatal("revoked initial token accepted")
	}
}

func jsonInt(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestConcurrentChunksAndReservations(t *testing.T) {
	const size = 128 << 10
	env := newTestEnv(t, 3, size)
	init := func(want int) string {
		req, _ := http.NewRequest("POST", env.ts.URL+"/api/uploads", strings.NewReader(`{"filename":"clip.bin","size":131072}`))
		req.Header.Set("X-Upload-Token", env.cfg.UploadToken)
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("init: %d want %d", res.StatusCode, want)
		}
		var out struct{ ID string }
		json.NewDecoder(res.Body).Decode(&out)
		return out.ID
	}
	id := init(201)
	init(507)
	uri := env.ts.URL + "/api/uploads/" + id
	type result struct {
		value  byte
		status int
	}
	race := func(method, url string) []result {
		start := make(chan struct{})
		done := make(chan result, 2)
		for _, v := range []byte{1, 2} {
			go func() {
				var data []byte
				if method == "PATCH" {
					data = bytes.Repeat([]byte{v}, size)
				}
				req, _ := http.NewRequest(method, url, bytes.NewReader(data))
				req.Header.Set("X-Upload-Token", env.cfg.UploadToken)
				req.Header.Set("Upload-Offset", "0")
				<-start
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					done <- result{v, 0}
					return
				}
				res.Body.Close()
				done <- result{v, res.StatusCode}
			}()
		}
		close(start)
		a, b := <-done, <-done
		if b.status == 200 {
			a, b = b, a
		}
		return []result{a, b}
	}
	r := race("PATCH", uri)
	if r[0].status != 200 || r[1].status != 409 {
		t.Fatalf("chunk results %v", r)
	}
	sess, e := env.db.GetUploadSession(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(sess.TempPath)
	if e != nil || !bytes.Equal(data, bytes.Repeat([]byte{r[0].value}, size)) {
		t.Fatal("losing writer changed accepted chunk")
	}
	r = race("POST", uri+"/complete")
	if r[0].status != 200 || r[1].status != 404 {
		t.Fatalf("completion results %v", r)
	}
}
func TestNativeZipCSRF(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	cookies, csrf := loginAdmin(t, env)
	up := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "abc.png", samplePNG)
	var out struct{ ID string }
	json.NewDecoder(up.Body).Decode(&out)
	up.Body.Close()
	for token, want := range map[string]int{"invalid": 403, csrf: 200} {
		req, _ := http.NewRequest("POST", env.ts.URL+"/api/admin/files/zip", strings.NewReader("csrf="+token+"&id="+out.ID))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		data, e := io.ReadAll(res.Body)
		res.Body.Close()
		if e != nil || res.StatusCode != want {
			t.Fatalf("ZIP status %d, want %d", res.StatusCode, want)
		}
		if want == 200 {
			if _, e := zip.NewReader(bytes.NewReader(data), int64(len(data))); e != nil {
				t.Fatal(e)
			}
		}
	}
}

func TestPendingDeleteBlocksLegacyAndImport(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	up := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "abc.png", samplePNG)
	var out struct{ ID string }
	json.NewDecoder(up.Body).Decode(&out)
	up.Body.Close()
	f, unused, e := env.db.RemoveRecord(t.Context(), out.ID, false)
	if e != nil || !unused {
		t.Fatal(e)
	}
	cl := cleaner.New(env.db, env.local, nil, 30, time.Hour, slog.Default())
	if added, e := cl.SyncExistingFiles(t.Context()); e != nil || added != 0 {
		t.Fatal("reimported pending file")
	}
	res, e := http.Get(env.ts.URL + "/raw/" + f.Bucket + "/" + f.Filename)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("legacy URL returned %d", res.StatusCode)
	}
}
func TestRejectedStorageChangeIsAtomic(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	cookies, csrf := loginAdmin(t, env)
	req, _ := http.NewRequest("PATCH", env.ts.URL+"/api/admin/storage", strings.NewReader(`{"mode":"invalid","s3":{"provider_preset":"custom","endpoint":"https://example.com","region":"us-east-1","access_key_id":"test","secret_access_key":"test","screenshots_bucket":"images"}}`))
	req.Header.Set(auth.CSRFHeaderName, csrf)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("status: %d", res.StatusCode)
	}
	if _, ok, e := env.db.GetSetting(t.Context(), "object_provider"); ok || e != nil {
		t.Fatal("partial settings persisted")
	}
}

func TestLogoutReplayAndEverywhere(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	a, csrfA := loginAdmin(t, env)
	b, csrfB := loginAdmin(t, env)
	c, _ := loginAdmin(t, env)
	request := func(cookies []*http.Cookie, method, path, token string, want int) {
		t.Helper()
		r, _ := http.NewRequest(method, env.ts.URL+path, nil)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		r.Header.Set(auth.CSRFHeaderName, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s got %d want %d", path, res.StatusCode, want)
		}
	}
	request(a, "POST", "/api/auth/logout?everywhere=1", "wrong", 403)
	request(a, "POST", "/api/auth/logout", csrfA, 200)
	request(a, "GET", "/api/admin/files", "", 401)
	request(b, "GET", "/api/admin/files", "", 200)
	restart := func(cookies []*http.Cookie) bool {
		m := auth.NewManager("", "", env.cfg.SessionSecret, false)
		if e := m.LoadRevocations(t.Context(), env.db); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("GET", "/", nil)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		return m.IsAdminRequest(r)
	}
	if restart(a) || !restart(b) {
		t.Fatal("logout did not survive restart")
	}
	request(b, "POST", "/api/auth/logout?everywhere=1", csrfB, 200)
	request(c, "GET", "/api/admin/files", "", 401)
	if restart(c) {
		t.Fatal("global logout lost")
	}
	fresh, _ := loginAdmin(t, env)
	if !restart(fresh) {
		t.Fatal("fresh session rejected")
	}
}

func TestWebPolicyAndUploadAdmission(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	res, e := http.Get(env.ts.URL)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self';") || res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatal("missing SPA security policy")
	}
	init := func(body string, want int) {
		t.Helper()
		r, _ := http.NewRequest("POST", env.ts.URL+"/api/uploads", strings.NewReader(body))
		r.Header.Set("X-Upload-Token", env.cfg.UploadToken)
		res, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal(res.StatusCode, want)
		}
	}
	init(`{"filename":"large.png","size":10485761}`, 413)
	for range 8 {
		init(`{"filename":"tiny.txt","size":1}`, 201)
	}
	init(`{"filename":"tiny.txt","size":1}`, 429)
	if n, _, e := env.db.Reserved(t.Context()); e != nil || n != 8 {
		t.Fatalf("reservation %d %v", n, e)
	}
}

func TestLargeLocalRangeAcrossDeadlineSegments(t *testing.T) {
	env := newTestEnv(t, 2, 100<<20)
	data := bytes.Repeat([]byte("abcd1234"), 400000)
	res := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "clip.bin", data)
	var out struct {
		ID, Ext  string
		Filename string
	}
	if e := json.NewDecoder(res.Body).Decode(&out); e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	r, _ := http.NewRequest("GET", env.ts.URL+"/"+out.Filename, nil)
	r.Header.Set("Range", "bytes=13-3000000")
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	got, e := io.ReadAll(res.Body)
	if e != nil || res.StatusCode != 206 || !bytes.Equal(got, data[13:3000001]) {
		t.Fatal("range mismatch", res.StatusCode, len(got), e)
	}
}
