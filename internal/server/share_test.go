package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"macshot-go/internal/db"
)

func TestPrivacyInheritanceAndCacheControl(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// Create Parent -> Child folder hierarchy
	res := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "ParentPriv"})
	var parent struct{ ID string `json:"id"` }
	_ = json.NewDecoder(res.Body).Decode(&parent)
	res.Body.Close()

	res = doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "ChildPriv", "parent_id": parent.ID})
	var child struct{ ID string `json:"id"` }
	_ = json.NewDecoder(res.Body).Decode(&child)
	res.Body.Close()

	// Upload a text file into ChildPriv
	upRes := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+child.ID, env.cfg.UploadToken, "secret.txt", []byte("top secret note"))
	defer upRes.Body.Close()
	if upRes.StatusCode != http.StatusOK {
		t.Fatalf("upload failed: %d", upRes.StatusCode)
	}
	var up struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
	}
	_ = json.NewDecoder(upRes.Body).Decode(&up)

	// Warm metaCache while public
	r0, err := http.Get(env.ts.URL + "/" + up.Filename)
	if err != nil || r0.StatusCode != http.StatusOK {
		t.Fatalf("expected public file 200, got err=%v status=%v", err, r0)
	}
	r0.Body.Close()

	// Mark parent folder private -> child file MUST immediately become inaccessible across ALL routes
	pRes := doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/folders/"+parent.ID, cookies, csrf, map[string]any{"visibility": "private"})
	pRes.Body.Close()
	if pRes.StatusCode != http.StatusOK {
		t.Fatalf("set folder private failed: %d", pRes.StatusCode)
	}

	routes := []string{
		"/" + up.ID,
		"/" + up.Filename,
		"/v/" + up.ID,
		"/api/files/" + up.ID,
		"/api/files/" + up.ID + "/text",
		"/raw/screenshots/" + up.Filename,
		"/screenshots/" + up.Filename,
	}
	for _, rt := range routes {
		resp, err := http.Get(env.ts.URL + rt)
		if err != nil {
			t.Fatalf("GET %s: %v", rt, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on %s for inherited-private file, got %d", rt, resp.StatusCode)
		}
	}

	// Admin CAN still access the private file, and Cache-Control MUST be private, no-store (never public)
	req, _ := http.NewRequest("GET", env.ts.URL+"/"+up.Filename, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	admResp, err := http.DefaultClient.Do(req)
	if err != nil || admResp.StatusCode != http.StatusOK {
		t.Fatalf("admin should access private file, got err=%v status=%v", err, admResp)
	}
	cc := admResp.Header.Get("Cache-Control")
	admResp.Body.Close()
	if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("expected private, no-store Cache-Control for private file, got %q", cc)
	}
}

func TestDeduplicationPrivacyIsolationOnLegacyRoutes(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	payload := []byte("identical deduplicated secret bytes 1234567890")
	r1 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "copy1.txt", payload)
	var u1 struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
	}
	_ = json.NewDecoder(r1.Body).Decode(&u1)
	r1.Body.Close()

	r2 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "copy2.txt", payload)
	var u2 struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
	}
	_ = json.NewDecoder(r2.Body).Decode(&u2)
	r2.Body.Close()

	// Make BOTH copies private
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/files/"+u1.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/files/"+u2.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()

	// Legacy route for the underlying blob filename MUST return 404 unauthenticated
	resp, err := http.Get(env.ts.URL + "/raw/screenshots/" + u1.Filename)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on legacy route when all dedup references are private, got %d", resp.StatusCode)
	}
}

func TestShareLinksPasswordExpirySlugAndAtomicOneTimeLimit(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	content := []byte("one-time share payload content for concurrency test")
	upRes := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "report.txt", content)
	var u struct{ ID string `json:"id"` }
	_ = json.NewDecoder(upRes.Body).Decode(&u)
	upRes.Body.Close()

	// Make file private
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/files/"+u.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()

	// Reserved slug must be rejected with 400
	badSlug := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{
		"target_type": "file",
		"target_id":   u.ID,
		"slug":        "settings",
	})
	badSlug.Body.Close()
	if badSlug.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for reserved slug, got %d", badSlug.StatusCode)
	}

	// Create password-protected one-time link with custom slug
	cr := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{
		"target_type":   "file",
		"target_id":     u.ID,
		"slug":          "q4-report",
		"password":      "share-secret-42",
		"max_downloads": 1,
	})
	if cr.StatusCode != http.StatusCreated {
		t.Fatalf("create share failed: %d", cr.StatusCode)
	}
	var share struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Slug  string `json:"slug"`
	}
	_ = json.NewDecoder(cr.Body).Decode(&share)
	cr.Body.Close()

	// Duplicate slug must return 409 Conflict
	dup := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{
		"target_type": "file",
		"target_id":   u.ID,
		"slug":        "q4-report",
	})
	dup.Body.Close()
	if dup.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate slug, got %d", dup.StatusCode)
	}

	// Unauthenticated meta returns locked: true
	mRes, _ := http.Get(env.ts.URL + "/api/shares/q4-report")
	var meta struct {
		Locked bool `json:"locked"`
	}
	_ = json.NewDecoder(mRes.Body).Decode(&meta)
	mRes.Body.Close()
	if !meta.Locked {
		t.Fatalf("expected locked: true before password unlock")
	}

	// Direct download without unlock -> 403
	dlLocked, _ := http.Get(env.ts.URL + "/api/shares/q4-report/download")
	dlLocked.Body.Close()
	if dlLocked.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 before unlock, got %d", dlLocked.StatusCode)
	}

	// Wrong password -> 401
	wrongRes, _ := http.Post(env.ts.URL+"/api/shares/q4-report/unlock", "application/json", strings.NewReader(`{"password":"wrong"}`))
	wrongRes.Body.Close()
	if wrongRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", wrongRes.StatusCode)
	}

	// Correct password -> 200 + unlock cookie
	okRes, _ := http.Post(env.ts.URL+"/api/shares/q4-report/unlock", "application/json", strings.NewReader(`{"password":"share-secret-42"}`))
	unlockCookies := okRes.Cookies()
	okRes.Body.Close()
	if okRes.StatusCode != http.StatusOK || len(unlockCookies) == 0 {
		t.Fatalf("expected 200 and unlock cookie, got %d cookies=%d", okRes.StatusCode, len(unlockCookies))
	}

	// HEAD and metadata preview MUST NOT consume the one-time download!
	headReq, _ := http.NewRequest("HEAD", env.ts.URL+"/api/shares/q4-report/download", nil)
	for _, c := range unlockCookies {
		headReq.AddCookie(c)
	}
	headResp, err := http.DefaultClient.Do(headReq)
	if err != nil || headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD on unlocked one-time share failed: err=%v resp=%v", err, headResp)
	}
	headResp.Body.Close()

	// 8 concurrent downloads on one-time link -> EXACTLY ONE must succeed (200), others get 410 Gone
	var okCount, goneCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("GET", env.ts.URL+"/api/shares/q4-report/download", nil)
			for _, c := range unlockCookies {
				req.AddCookie(c)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				okCount.Add(1)
			} else if resp.StatusCode == http.StatusGone {
				goneCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if okCount.Load() != 1 || goneCount.Load() != 7 {
		t.Fatalf("expected exactly 1 OK and 7 Gone on concurrent one-time share, got ok=%d gone=%d", okCount.Load(), goneCount.Load())
	}

	// Crafted Range: bytes=1- on exhausted one-time link MUST also return 410 Gone (no bypass)
	rngReq, _ := http.NewRequest("GET", env.ts.URL+"/api/shares/q4-report/download", nil)
	rngReq.Header.Set("Range", "bytes=1-")
	for _, c := range unlockCookies {
		rngReq.AddCookie(c)
	}
	rngResp, _ := http.DefaultClient.Do(rngReq)
	rngResp.Body.Close()
	if rngResp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 on Range request after one-time exhaustion, got %d", rngResp.StatusCode)
	}
}

func TestFolderShareSubtreeIsolationAndRevocation(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// Create SharedRoot -> SubFolder and SeparateFolder (outside shared tree)
	var fShared, fSub, fOutside struct{ ID string `json:"id"` }
	r := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "SharedRoot"})
	_ = json.NewDecoder(r.Body).Decode(&fShared)
	r.Body.Close()

	r = doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "SubFolder", "parent_id": fShared.ID})
	_ = json.NewDecoder(r.Body).Decode(&fSub)
	r.Body.Close()

	r = doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "PrivateOutside"})
	_ = json.NewDecoder(r.Body).Decode(&fOutside)
	r.Body.Close()

	// Make both folders private
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/folders/"+fShared.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/folders/"+fOutside.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()

	// Upload one file inside SubFolder and one file inside PrivateOutside
	uInRes := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+fSub.ID, env.cfg.UploadToken, "inside.txt", []byte("inside shared"))
	var uIn struct{ ID string `json:"id"` }
	_ = json.NewDecoder(uInRes.Body).Decode(&uIn)
	uInRes.Body.Close()

	uOutRes := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+fOutside.ID, env.cfg.UploadToken, "outside.txt", []byte("outside secret"))
	var uOut struct{ ID string `json:"id"` }
	_ = json.NewDecoder(uOutRes.Body).Decode(&uOut)
	uOutRes.Body.Close()

	// Share SharedRoot
	cr := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{
		"target_type": "folder",
		"target_id":   fShared.ID,
	})
	var share struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(cr.Body).Decode(&share)
	cr.Body.Close()

	// Can browse SubFolder and download inside.txt via folder share
	subRes, _ := http.Get(env.ts.URL + "/api/shares/" + share.Token + "?folder_id=" + fSub.ID)
	subRes.Body.Close()
	if subRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 browsing subfolder in share, got %d", subRes.StatusCode)
	}
	inDl, _ := http.Get(env.ts.URL + "/api/shares/" + share.Token + "/files/" + uIn.ID)
	inDl.Body.Close()
	if inDl.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 downloading inside.txt via folder share, got %d", inDl.StatusCode)
	}

	// Cannot browse PrivateOutside or download outside.txt via SharedRoot token!
	outBrowse, _ := http.Get(env.ts.URL + "/api/shares/" + share.Token + "?folder_id=" + fOutside.ID)
	outBrowse.Body.Close()
	if outBrowse.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 browsing outside folder via share, got %d", outBrowse.StatusCode)
	}
	outDl, _ := http.Get(env.ts.URL + "/api/shares/" + share.Token + "/files/" + uOut.ID)
	outDl.Body.Close()
	if outDl.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 downloading outside file via share, got %d", outDl.StatusCode)
	}

	// Revoke share link -> immediately 410 Gone
	rev := doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/shares/"+share.ID, cookies, csrf, map[string]any{"revoke": true})
	rev.Body.Close()
	afterRev, _ := http.Get(env.ts.URL + "/api/shares/" + share.Token)
	afterRev.Body.Close()
	if afterRev.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 after revoking share link, got %d", afterRev.StatusCode)
	}
}

func TestMigrationV7PreservesExistingPublicFiles(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "migrate_v7.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rec := db.FileRecord{
		ID:           "AbCdEf123456",
		Bucket:       "screenshots",
		Filename:     "AbCdEf123456.txt",
		Ext:          "txt",
		Kind:         "text",
		OriginalName: "legacy.txt",
		MIMEType:     "text/plain",
		Size:         5,
		UploadedAt:   time.Now().UTC(),
		StorageType:  "local",
		StoragePath:  "screenshots/AbCdEf123456.txt",
	}
	if err := d.InsertFile(ctx, rec); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetByID(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Visibility != db.VisibilityPublic {
		t.Fatalf("expected default visibility 'public', got %q", got.Visibility)
	}
	priv, err := d.IsFileEffectivelyPrivate(ctx, got)
	if err != nil || priv {
		t.Fatalf("expected migrated file to remain public, priv=%v err=%v", priv, err)
	}
	_ = d.Close()

	// Re-open to verify idempotent migration v7
	d2, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("re-open after v7 migration failed: %v", err)
	}
	_ = d2.Close()
	_ = bytes.NewReader(nil)
}

func TestFinalSecurityChecklistRegressions(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// 1. Private child file & private subfolder MUST NOT be exposed via parent folder share
	var fParent, fPrivSub struct{ ID string `json:"id"` }
	r := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "PublicParent"})
	_ = json.NewDecoder(r.Body).Decode(&fParent)
	r.Body.Close()

	r = doAdminJSON(t, "POST", env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "PrivateChildSub", "parent_id": fParent.ID})
	_ = json.NewDecoder(r.Body).Decode(&fPrivSub)
	r.Body.Close()
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/folders/"+fPrivSub.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()

	uPub := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+fParent.ID, env.cfg.UploadToken, "pub.txt", []byte("public"))
	var pubFile struct{ ID, Filename string }
	_ = json.NewDecoder(uPub.Body).Decode(&pubFile)
	uPub.Body.Close()

	uPriv := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+fParent.ID, env.cfg.UploadToken, "child-secret.txt", []byte("child secret"))
	var privFile struct{ ID string }
	_ = json.NewDecoder(uPriv.Body).Decode(&privFile)
	uPriv.Body.Close()
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/files/"+privFile.ID, cookies, csrf, map[string]any{"visibility": "private"}).Body.Close()

	cr := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{"target_type": "folder", "target_id": fParent.ID})
	var fShare struct{ ID, Token string }
	_ = json.NewDecoder(cr.Body).Decode(&fShare)
	cr.Body.Close()

	listRes, _ := http.Get(env.ts.URL + "/api/shares/" + fShare.Token)
	var listBody struct {
		Folders []struct{ ID string } `json:"folders"`
		Files   []struct{ ID string } `json:"files"`
	}
	_ = json.NewDecoder(listRes.Body).Decode(&listBody)
	listRes.Body.Close()
	if len(listBody.Folders) != 0 {
		t.Fatalf("expected private child subfolder hidden from parent folder share, got %d", len(listBody.Folders))
	}
	if len(listBody.Files) != 1 || listBody.Files[0].ID != pubFile.ID {
		t.Fatalf("expected only public child file in parent folder share, got %+v", listBody.Files)
	}
	privDl, _ := http.Get(env.ts.URL + "/api/shares/" + fShare.Token + "/files/" + privFile.ID)
	privDl.Body.Close()
	if privDl.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 downloading private child file via parent folder share, got %d", privDl.StatusCode)
	}

	// 2. Moving a hot-cached public file into a private folder immediately blocks direct access
	warmRes, _ := http.Get(env.ts.URL + "/" + pubFile.Filename)
	warmRes.Body.Close()
	if warmRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 before move, got %d", warmRes.StatusCode)
	}
	mvRes := doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/files/"+pubFile.ID, cookies, csrf, map[string]any{"folder_id": fPrivSub.ID})
	mvRes.Body.Close()
	afterMv, _ := http.Get(env.ts.URL + "/" + pubFile.Filename)
	afterMv.Body.Close()
	if afterMv.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 immediately after moving file into private folder, got %d", afterMv.StatusCode)
	}

	// 3. Password change + expiry invalidate old unlock cookie; /text blocked on download-limited link
	cr2 := doAdminJSON(t, "POST", env.ts.URL+"/api/admin/shares", cookies, csrf, map[string]any{
		"target_type":   "file",
		"target_id":     privFile.ID,
		"password":      "pass-one",
		"max_downloads": 1,
	})
	var sh2 struct{ ID, Token string }
	_ = json.NewDecoder(cr2.Body).Decode(&sh2)
	cr2.Body.Close()

	uRes, _ := http.Post(env.ts.URL+"/api/shares/"+sh2.Token+"/unlock", "application/json", strings.NewReader(`{"password":"pass-one"}`))
	oldCookies := uRes.Cookies()
	uRes.Body.Close()
	if uRes.StatusCode != http.StatusOK || len(oldCookies) == 0 {
		t.Fatalf("initial unlock failed: %d", uRes.StatusCode)
	}

	// /text MUST NOT bypass max_downloads > 0
	txtReq, _ := http.NewRequest("GET", env.ts.URL+"/api/shares/"+sh2.Token+"/text", nil)
	for _, c := range oldCookies {
		txtReq.AddCookie(c)
	}
	txtRes, _ := http.DefaultClient.Do(txtReq)
	txtRes.Body.Close()
	if txtRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on /text for download-limited share, got %d", txtRes.StatusCode)
	}

	// Change password -> old unlock cookie MUST be rejected (403)
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/shares/"+sh2.ID, cookies, csrf, map[string]any{"password": "pass-two"}).Body.Close()
	staleReq, _ := http.NewRequest("GET", env.ts.URL+"/api/shares/"+sh2.Token+"/download", nil)
	for _, c := range oldCookies {
		staleReq.AddCookie(c)
	}
	staleRes, _ := http.DefaultClient.Do(staleReq)
	staleRes.Body.Close()
	if staleRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for stale unlock cookie after password change, got %d", staleRes.StatusCode)
	}

	// Set expiry in the past -> 410 Gone
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	doAdminJSON(t, "PATCH", env.ts.URL+"/api/admin/shares/"+sh2.ID, cookies, csrf, map[string]any{"expires_at": past}).Body.Close()
	expRes, _ := http.Get(env.ts.URL + "/api/shares/" + sh2.Token)
	expRes.Body.Close()
	if expRes.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 for expired share link, got %d", expRes.StatusCode)
	}

	// 4. Trash & restore preserves private visibility
	doAdminJSON(t, "DELETE", env.ts.URL+"/api/admin/files/"+privFile.ID, cookies, csrf, nil).Body.Close()
	doAdminJSON(t, "POST", env.ts.URL+"/api/admin/files/"+privFile.ID+"/restore", cookies, csrf, nil).Body.Close()
	afterRestore, _ := http.Get(env.ts.URL + "/api/files/" + privFile.ID)
	afterRestore.Body.Close()
	if afterRestore.StatusCode != http.StatusNotFound {
		t.Fatalf("expected private file to remain 404 unauthenticated after trash+restore, got %d", afterRestore.StatusCode)
	}
}
