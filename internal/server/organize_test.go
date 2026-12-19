package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"macshot-go/internal/db"
)

func adminSession(t *testing.T, baseURL string) ([]*http.Cookie, string) {
	t.Helper()
	res, err := http.Post(baseURL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"super-secret-admin-pass"}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: err=%v", err)
	}
	var body struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	cookies := res.Cookies()
	res.Body.Close()
	return cookies, body.CSRFToken
}

func doAdminJSON(t *testing.T, method, url string, cookies []*http.Cookie, csrf string, payload any) *http.Response {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestFoldersTagsFavoritesTrashAndPublicIsolation(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// 1. Create nested folders: parent -> child
	r1 := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]string{"name": "Work"})
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("create parent folder: %d", r1.StatusCode)
	}
	var parent db.FolderRecord
	_ = json.NewDecoder(r1.Body).Decode(&parent)
	r1.Body.Close()

	r2 := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]string{"name": "Design", "parent_id": parent.ID})
	if r2.StatusCode != http.StatusCreated {
		t.Fatalf("create child folder: %d", r2.StatusCode)
	}
	var child db.FolderRecord
	_ = json.NewDecoder(r2.Body).Decode(&child)
	r2.Body.Close()

	// Cycle protection: moving parent into child must fail with 400
	rcyc := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/folders/"+parent.ID, cookies, csrf, map[string]string{"parent_id": child.ID})
	if rcyc.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on cyclic folder move, got %d", rcyc.StatusCode)
	}
	rcyc.Body.Close()

	// Breadcrumbs for child must be [Work, Design]
	rbc := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/folders?parent_id="+child.ID, cookies, "", nil)
	var fList struct {
		Breadcrumbs []db.FolderRecord `json:"breadcrumbs"`
	}
	_ = json.NewDecoder(rbc.Body).Decode(&fList)
	rbc.Body.Close()
	if len(fList.Breadcrumbs) != 2 || fList.Breadcrumbs[0].ID != parent.ID || fList.Breadcrumbs[1].ID != child.ID {
		t.Fatalf("unexpected breadcrumbs: %+v", fList.Breadcrumbs)
	}

	// 2. Upload file directly into child folder
	upRes := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+child.ID, env.cfg.UploadToken, "logo.png", samplePNG)
	if upRes.StatusCode != http.StatusCreated && upRes.StatusCode != http.StatusOK {
		t.Fatalf("upload into folder failed: %d", upRes.StatusCode)
	}
	var up map[string]any
	_ = json.NewDecoder(upRes.Body).Decode(&up)
	upRes.Body.Close()
	fileID := up["id"].(string)

	// Warm metaCache & verify ALL public routes work before trashing
	rec, err := env.db.GetByID(context.Background(), fileID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.FolderID != child.ID {
		t.Fatalf("uploaded file folder_id=%q, want %q", rec.FolderID, child.ID)
	}
	publicPaths := []string{
		"/" + fileID + "." + rec.Ext,
		"/api/files/" + fileID,
		"/v/" + fileID,
		"/" + rec.Bucket + "/" + rec.Filename,
		"/raw/" + rec.Bucket + "/" + rec.Filename,
	}
	for _, p := range publicPaths {
		resp, err := http.Get(env.ts.URL + p)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on %s before trash, got err=%v", p, err)
		}
		resp.Body.Close()
	}

	// 3. Tags, Favorites (independent from Pinned), Search & Combined Filtering
	rt1 := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/tags", cookies, csrf, map[string]string{"name": "brand", "color": "emerald"})
	var tag1 db.TagRecord
	_ = json.NewDecoder(rt1.Body).Decode(&tag1)
	rt1.Body.Close()

	ru := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/files/"+fileID, cookies, csrf, map[string]any{
		"favorite": true,
		"tag_ids":  []string{tag1.ID},
	})
	if ru.StatusCode != http.StatusOK {
		t.Fatalf("update favorite & tags: %d", ru.StatusCode)
	}
	ru.Body.Close()

	// Verify favorite=true did NOT set pinned=true
	recAfter, _ := env.db.GetByID(context.Background(), fileID)
	if !recAfter.Favorite || recAfter.Pinned {
		t.Fatalf("favorite and pinned must be independent: fav=%v pinned=%v", recAfter.Favorite, recAfter.Pinned)
	}

	// Search by tag name + favorite + folder filter
	rs := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files?q=brand&favorite=1&folder_id="+child.ID+"&tag="+tag1.ID, cookies, "", nil)
	var listResp struct {
		Files []map[string]any `json:"files"`
		Total int              `json:"total"`
	}
	_ = json.NewDecoder(rs.Body).Decode(&listResp)
	rs.Body.Close()
	if listResp.Total != 1 || len(listResp.Files) != 1 {
		t.Fatalf("expected 1 file matching combined search/tag/fav/folder filter, got %+v", listResp)
	}

	// 4. Soft-delete (move to Trash) -> ALL public routes must IMMEDIATELY return 404 (including cached metaCache & legacy!)
	rdel := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+fileID, cookies, csrf, nil)
	if rdel.StatusCode != http.StatusOK {
		t.Fatalf("soft-delete failed: %d", rdel.StatusCode)
	}
	rdel.Body.Close()

	for _, p := range publicPaths {
		resp, err := http.Get(env.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("trashed file MUST return 404 on %s, got %d", p, resp.StatusCode)
		}
	}

	// 5. Restore file -> ALL original public links must return 200 again!
	rrest := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/"+fileID+"/restore", cookies, csrf, nil)
	if rrest.StatusCode != http.StatusOK {
		t.Fatalf("restore failed: %d", rrest.StatusCode)
	}
	rrest.Body.Close()

	for _, p := range publicPaths {
		resp, err := http.Get(env.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("restored file MUST return 200 on %s, got %d", p, resp.StatusCode)
		}
	}

	// 6. Soft-delete parent folder -> nested file becomes 404 publicly; restore folder -> 200 again!
	rfdel := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+parent.ID, cookies, csrf, nil)
	if rfdel.StatusCode != http.StatusOK {
		t.Fatalf("trash folder failed: %d", rfdel.StatusCode)
	}
	rfdel.Body.Close()

	chk404, _ := http.Get(env.ts.URL + "/" + fileID + "." + rec.Ext)
	chk404.Body.Close()
	if chk404.StatusCode != http.StatusNotFound {
		t.Fatalf("file in trashed folder must return 404, got %d", chk404.StatusCode)
	}

	rfrest := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+parent.ID+"/restore", cookies, csrf, nil)
	if rfrest.StatusCode != http.StatusOK {
		t.Fatalf("restore folder failed: %d", rfrest.StatusCode)
	}
	rfrest.Body.Close()

	chk200, _ := http.Get(env.ts.URL + "/" + fileID + "." + rec.Ext)
	chk200.Body.Close()
	if chk200.StatusCode != http.StatusOK {
		t.Fatalf("file in restored folder must return 200, got %d", chk200.StatusCode)
	}
}

func TestDeduplicationConcurrentDeleteAndTrashPurge(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// Upload two identical files -> deduplicated to 1 physical object
	u1 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "dup1.png", samplePNG)
	var f1 map[string]any
	_ = json.NewDecoder(u1.Body).Decode(&f1)
	u1.Body.Close()
	id1 := f1["id"].(string)

	u2 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "dup2.png", samplePNG)
	var f2 map[string]any
	_ = json.NewDecoder(u2.Body).Decode(&f2)
	u2.Body.Close()
	id2 := f2["id"].(string)

	// Permanently delete id1 -> id2 must STILL download 200 OK (shared blob preserved!)
	rdel1 := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+id1+"?permanent=1", cookies, csrf, nil)
	if rdel1.StatusCode != http.StatusOK {
		t.Fatalf("permanent delete id1: %d", rdel1.StatusCode)
	}
	rdel1.Body.Close()

	get2, err := http.Get(env.ts.URL + "/" + id2 + ".png")
	if err != nil || get2.StatusCode != http.StatusOK {
		t.Fatalf("deduplicated sibling id2 must remain 200 OK after id1 permanent delete, err=%v", err)
	}
	get2.Body.Close()

	// Concurrent permanent deletes on id2 must be race-free
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+id2+"?permanent=1", cookies, csrf, nil)
			r.Body.Close()
		}()
	}
	wg.Wait()

	// Trash purge & Empty Trash check
	u3 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "trashme.png", samplePNG)
	var f3 map[string]any
	_ = json.NewDecoder(u3.Body).Decode(&f3)
	u3.Body.Close()
	id3 := f3["id"].(string)

	// Soft-delete id3 then Empty Trash
	r3 := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+id3, cookies, csrf, nil)
	r3.Body.Close()

	rempty := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/trash/empty", cookies, csrf, nil)
	var emptyResp struct {
		Purged int `json:"purged"`
	}
	_ = json.NewDecoder(rempty.Body).Decode(&emptyResp)
	rempty.Body.Close()
	if rempty.StatusCode != http.StatusOK || emptyResp.Purged != 1 {
		t.Fatalf("expected 1 purged file on empty trash, code=%d resp=%+v", rempty.StatusCode, emptyResp)
	}

	// Verify Trash expired list query works for Cleaner
	u4 := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "expire-trash.png", samplePNG)
	var f4 map[string]any
	_ = json.NewDecoder(u4.Body).Decode(&f4)
	u4.Body.Close()
	id4 := f4["id"].(string)
	_, _ = env.db.TrashFiles(context.Background(), []string{id4}, time.Now().UTC().Add(-time.Minute))
	expired, err := env.db.ListTrashedExpired(context.Background(), time.Now().UTC(), 10)
	if err != nil || len(expired) != 1 || expired[0].ID != id4 {
		t.Fatalf("expected id4 in ListTrashedExpired, got %+v err=%v", expired, err)
	}
}

func TestTrashBlocksThumbTextZIPAndSyncDoesNotReimport(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// Upload a text file so /api/files/{id}/text works before trash
	upRes := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "secret.txt", []byte("top secret text"))
	var up map[string]any
	_ = json.NewDecoder(upRes.Body).Decode(&up)
	upRes.Body.Close()
	id := up["id"].(string)

	// Confirm /text works before trash
	txtBefore, _ := http.Get(env.ts.URL + "/api/files/" + id + "/text")
	txtBefore.Body.Close()
	if txtBefore.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /text before trash, got %d", txtBefore.StatusCode)
	}

	// Move to Trash
	delRes := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+id, cookies, csrf, nil)
	delRes.Body.Close()

	// /text, /thumb, and /api/admin/files/zip MUST all reject trashed file with 404
	for _, p := range []string{"/api/files/" + id + "/text", "/api/files/" + id + "/thumb"} {
		r, err := http.Get(env.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on %s for trashed file, got %d", p, r.StatusCode)
		}
	}
	zipRes := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/zip", cookies, csrf, map[string]any{"ids": []string{id}})
	zipRes.Body.Close()
	if zipRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on ZIP download for trashed file, got %d", zipRes.StatusCode)
	}

	// Admin Sync MUST NOT re-import the trashed file as a duplicate active record
	syncRes := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/sync", cookies, csrf, nil)
	var syncBody struct {
		Added int `json:"added"`
	}
	_ = json.NewDecoder(syncRes.Body).Decode(&syncBody)
	syncRes.Body.Close()
	if syncBody.Added != 0 {
		t.Fatalf("SyncExistingFiles must not re-import trashed file, added=%d", syncBody.Added)
	}

	// Nested folder restore: restoring child while parent is still trashed re-roots child to root
	rp := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]string{"name": "Parent"})
	var parent db.FolderRecord
	_ = json.NewDecoder(rp.Body).Decode(&parent)
	rp.Body.Close()

	rc := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]string{"name": "Child", "parent_id": parent.ID})
	var child db.FolderRecord
	_ = json.NewDecoder(rc.Body).Decode(&child)
	rc.Body.Close()

	// Trash parent (cascades to child), then restore ONLY child -> child must move to root
	doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+parent.ID, cookies, csrf, nil).Body.Close()
	doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+child.ID+"/restore", cookies, csrf, nil).Body.Close()

	restoredChild, err := env.db.GetActiveFolder(context.Background(), child.ID)
	if err != nil {
		t.Fatalf("restored child should be active: %v", err)
	}
	if restoredChild.ParentID != "" {
		t.Fatalf("restored child with trashed parent should be re-rooted to '', got %q", restoredChild.ParentID)
	}
}
