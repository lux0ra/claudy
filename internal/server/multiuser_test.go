package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"macshot-go/internal/db"
)

func userLogin(t *testing.T, baseURL, username, password string) ([]*http.Cookie, string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"username": username, "password": password})
	res, err := http.Post(baseURL+"/api/auth/login", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("login %s: %v", username, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("login %s failed: %d %s", username, res.StatusCode, string(b))
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.Cookies(), out.CSRFToken
}

func uploadAsSession(t *testing.T, baseURL string, cookies []*http.Cookie, csrf, filename, content, folderID string) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	ct := newMultipartFile(t, &buf, "file", filename, []byte(content))
	u := baseURL + "/api/admin/upload"
	if folderID != "" {
		u += "?folder_id=" + url.QueryEscape(folderID)
	}
	req, _ := http.NewRequest(http.MethodPost, u, &buf)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", ct)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return res.StatusCode, ""
	}
	var out struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out.ID
}

func TestMultiUser_IsolationAndRBAC(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	adminCookies, adminCSRF := adminSession(t, env.ts.URL)

	// Enable multi-user mode.
	res := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled":                  true,
		"registration_mode":        "closed",
		"default_user_quota_bytes": 0,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("enable multi-user: %d", res.StatusCode)
	}

	// Create alice and bob.
	for _, uname := range []string{"alice", "bob"} {
		res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
			"username":    uname,
			"password":    "pass12345678",
			"role":        "user",
			"quota_bytes": 0,
		})
		res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d", uname, res.StatusCode)
		}
	}

	aliceCookies, aliceCSRF := userLogin(t, env.ts.URL, "alice", "pass12345678")
	bobCookies, bobCSRF := userLogin(t, env.ts.URL, "bob", "pass12345678")

	// Alice uploads a file and makes it private.
	code, aliceFileID := uploadAsSession(t, env.ts.URL, aliceCookies, aliceCSRF, "alice-secret.txt", "top-secret-alice", "")
	if code != http.StatusOK || aliceFileID == "" {
		t.Fatalf("alice upload failed: %d", code)
	}
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/files/"+aliceFileID, aliceCookies, aliceCSRF, map[string]any{"visibility": "private"})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("set private: %d", res.StatusCode)
	}

	// Both Alice and Bob can independently create a tag named "work".
	for _, pair := range []struct {
		c []*http.Cookie
		x string
	}{{aliceCookies, aliceCSRF}, {bobCookies, bobCSRF}} {
		res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/tags", pair.c, pair.x, map[string]any{"name": "work", "color": "sky"})
		res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("create per-user tag 'work': expected 201, got %d", res.StatusCode)
		}
	}

	// Bob MUST NOT see Alice's file in list, search, ZIP, bulk delete, or direct/API routes.
	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files", bobCookies, "", nil)
	var bobList struct{ Total int }
	_ = json.NewDecoder(res.Body).Decode(&bobList)
	res.Body.Close()
	if bobList.Total != 0 {
		t.Fatalf("bob saw %d files (leaked alice's file!)", bobList.Total)
	}

	for _, path := range []string{
		"/" + aliceFileID,
		"/" + aliceFileID + ".txt",
		"/api/files/" + aliceFileID,
		"/api/files/" + aliceFileID + "/text",
	} {
		r := doAdminJSON(t, http.MethodGet, env.ts.URL+path, bobCookies, "", nil)
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("bob accessed alice's private file at %s: status %d", path, r.StatusCode)
		}
	}

	// Bob cannot ZIP, patch, or delete Alice's file.
	rZip := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/zip", bobCookies, bobCSRF, map[string]any{"ids": []string{aliceFileID}})
	rZip.Body.Close()
	if rZip.StatusCode != http.StatusNotFound {
		t.Fatalf("bob ZIP of alice file: expected 404, got %d", rZip.StatusCode)
	}
	rDel := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+aliceFileID, bobCookies, bobCSRF, nil)
	rDel.Body.Close()
	if rDel.StatusCode != http.StatusNotFound {
		t.Fatalf("bob delete of alice file: expected 404, got %d", rDel.StatusCode)
	}

	// Bob MUST NOT access admin-only endpoints (403 Forbidden).
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/admin/users"},
		{http.MethodGet, "/api/admin/storage"},
		{http.MethodGet, "/api/admin/backups"},
		{http.MethodGet, "/api/admin/update"},
		{http.MethodGet, "/api/admin/multiuser"},
	} {
		r := doAdminJSON(t, ep.method, env.ts.URL+ep.path, bobCookies, bobCSRF, nil)
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin bob accessing %s %s: expected 403, got %d", ep.method, ep.path, r.StatusCode)
		}
	}

	// Bob's stats & analytics are strictly personal.
	rStats := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/stats", bobCookies, "", nil)
	var stBody struct {
		Scope   string `json:"scope"`
		Storage struct {
			TotalCount int64 `json:"total_count"`
		} `json:"storage"`
	}
	_ = json.NewDecoder(rStats.Body).Decode(&stBody)
	rStats.Body.Close()
	if stBody.Scope != "personal" || stBody.Storage.TotalCount != 0 {
		t.Fatalf("expected personal stats with 0 files for bob, got %+v", stBody)
	}
}

func TestMultiUser_QuotasAndConcurrentUploads(t *testing.T) {
	env := newTestEnv(t, 8, 100<<20)
	adminCookies, adminCSRF := adminSession(t, env.ts.URL)

	res := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled": true, "registration_mode": "closed", "default_user_quota_bytes": 0,
	})
	res.Body.Close()

	// Create charlie with 90-byte quota.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
		"username": "charlie", "password": "pass12345678", "role": "user", "quota_bytes": 90,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create charlie: %d", res.StatusCode)
	}
	cCookies, cCSRF := userLogin(t, env.ts.URL, "charlie", "pass12345678")

	// Launch 4 concurrent 40-byte uploads -> at most 2 can succeed (80 <= 90).
	var okCount, rejectCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := fmt.Sprintf("file-%d-%s", idx, string(bytes.Repeat([]byte("x"), 33)))
			code, _ := uploadAsSession(t, env.ts.URL, cCookies, cCSRF, fmt.Sprintf("f%d.txt", idx), payload, "")
			if code == http.StatusOK {
				okCount.Add(1)
			} else if code == http.StatusRequestEntityTooLarge {
				rejectCount.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if okCount.Load() != 2 || rejectCount.Load() != 2 {
		t.Fatalf("expected 2 succeeded and 2 quota-rejected (413), got ok=%d rejected=%d", okCount.Load(), rejectCount.Load())
	}
}

func TestMultiUser_FolderSharingDisableInviteAndSafeDelete(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	adminCookies, adminCSRF := adminSession(t, env.ts.URL)

	res := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled": true, "registration_mode": "invite", "default_user_quota_bytes": 0,
	})
	res.Body.Close()

	// Create alice & bob.
	createU := func(name string) string {
		r := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
			"username": name, "password": "pass12345678", "role": "user", "quota_bytes": 0,
		})
		defer r.Body.Close()
		var out struct{ ID string }
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out.ID
	}
	_ = createU("alice")
	bobID := createU("bob")
	aliceCookies, aliceCSRF := userLogin(t, env.ts.URL, "alice", "pass12345678")
	bobCookies, bobCSRF := userLogin(t, env.ts.URL, "bob", "pass12345678")

	// Alice creates a private folder & uploads a file into it.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", aliceCookies, aliceCSRF, map[string]any{"name": "Project"})
	var folder struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&folder)
	res.Body.Close()

	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/folders/"+folder.ID, aliceCookies, aliceCSRF, map[string]any{"visibility": "private"})
	res.Body.Close()

	code, fileID := uploadAsSession(t, env.ts.URL, aliceCookies, aliceCSRF, "spec.txt", "shared-spec-data", folder.ID)
	if code != http.StatusOK {
		t.Fatalf("upload spec.txt: %d", code)
	}

	// Share folder with Bob (view).
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+folder.ID+"/shares", aliceCookies, aliceCSRF, map[string]any{
		"username": "bob", "permission": "view",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("share folder with bob: %d", res.StatusCode)
	}

	// Bob can read spec.txt, CANNOT upload into view-only folder.
	rRead := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/files/"+fileID+"/text", bobCookies, "", nil)
	rRead.Body.Close()
	if rRead.StatusCode != http.StatusOK {
		t.Fatalf("bob view shared file: expected 200, got %d", rRead.StatusCode)
	}
	upCode, _ := uploadAsSession(t, env.ts.URL, bobCookies, bobCSRF, "nope.txt", "x", folder.ID)
	if upCode == http.StatusOK {
		t.Fatal("bob uploaded into view-only shared folder!")
	}

	// Upgrade Bob to edit -> Bob CAN upload.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+folder.ID+"/shares", aliceCookies, aliceCSRF, map[string]any{
		"username": "bob", "permission": "edit",
	})
	res.Body.Close()
	upCode, _ = uploadAsSession(t, env.ts.URL, bobCookies, bobCSRF, "added.txt", "bob-contribution", folder.ID)
	if upCode != http.StatusOK {
		t.Fatalf("bob upload into edit shared folder: expected 200, got %d", upCode)
	}

	// Revoke Bob -> Bob loses access immediately.
	res = doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID+"/shares/"+bobID, aliceCookies, aliceCSRF, nil)
	res.Body.Close()
	rRead = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/files/"+fileID+"/text", bobCookies, "", nil)
	rRead.Body.Close()
	if rRead.StatusCode != http.StatusNotFound {
		t.Fatalf("bob still accessed file after revoke: %d", rRead.StatusCode)
	}

	// Bob creates an API token + uploads a deduplicated copy of Alice's file content.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/tokens", bobCookies, bobCSRF, map[string]any{"name": "BobCLI"})
	var tokOut struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(res.Body).Decode(&tokOut)
	res.Body.Close()
	uploadAsSession(t, env.ts.URL, bobCookies, bobCSRF, "dup.txt", "shared-spec-data", "")

	// Disable Bob -> session AND API token immediately fail with 401.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/users/"+bobID, adminCookies, adminCSRF, map[string]any{"disabled": true})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("disable bob: %d", res.StatusCode)
	}
	rBobFiles := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files", bobCookies, "", nil)
	rBobFiles.Body.Close()
	if rBobFiles.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled bob session still valid: %d", rBobFiles.StatusCode)
	}
	var buf bytes.Buffer
	ct := newMultipartFile(t, &buf, "file", "tok.txt", []byte("blocked"))
	req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/upload", &buf)
	req.Header.Set("X-Upload-Token", tokOut.Secret)
	req.Header.Set("Content-Type", ct)
	rTok, _ := http.DefaultClient.Do(req)
	rTok.Body.Close()
	if rTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled bob API token still worked: %d", rTok.StatusCode)
	}

	// Safe delete Bob -> Alice's deduplicated file remains intact!
	res = doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/users/"+bobID, adminCookies, adminCSRF, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete bob: %d", res.StatusCode)
	}
	rAliceRead := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/files/"+fileID+"/text", aliceCookies, "", nil)
	bodyBytes, _ := io.ReadAll(rAliceRead.Body)
	rAliceRead.Body.Close()
	if rAliceRead.StatusCode != http.StatusOK || string(bodyBytes) != "shared-spec-data" {
		t.Fatalf("alice's deduplicated blob damaged after deleting bob: status=%d body=%q", rAliceRead.StatusCode, string(bodyBytes))
	}

	// Last-admin protection: cannot disable or delete default admin.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/users/"+db.DefaultAdminID, adminCookies, adminCSRF, map[string]any{"role": "user"})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("demoting last admin should fail with 400, got %d", res.StatusCode)
	}

	// Invite registration: single-use atomic consumption.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/invites", adminCookies, adminCSRF, map[string]any{"role": "user", "expires_hours": 24})
	var inv struct{ Code string }
	_ = json.NewDecoder(res.Body).Decode(&inv)
	res.Body.Close()
	if inv.Code == "" {
		t.Fatal("empty invite code")
	}
	regBody, _ := json.Marshal(map[string]string{"username": "dave", "password": "pass12345678", "invite_code": inv.Code})
	rReg1, _ := http.Post(env.ts.URL+"/api/auth/register", "application/json", bytes.NewReader(regBody))
	rReg1.Body.Close()
	if rReg1.StatusCode != http.StatusCreated {
		t.Fatalf("invite register 1: expected 201, got %d", rReg1.StatusCode)
	}
	regBody2, _ := json.Marshal(map[string]string{"username": "dave2", "password": "pass12345678", "invite_code": inv.Code})
	rReg2, _ := http.Post(env.ts.URL+"/api/auth/register", "application/json", bytes.NewReader(regBody2))
	rReg2.Body.Close()
	if rReg2.StatusCode != http.StatusBadRequest {
		t.Fatalf("reusing invite should fail with 400, got %d", rReg2.StatusCode)
	}

	// Verify DB row for Alice still intact after disabling Multi-user mode.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled": false, "registration_mode": "closed", "default_user_quota_bytes": 0,
	})
	res.Body.Close()
	rAliceOff := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files", aliceCookies, "", nil)
	rAliceOff.Body.Close()
	if rAliceOff.StatusCode != http.StatusUnauthorized {
		t.Fatalf("non-admin session should be rejected when multi-user disabled, got %d", rAliceOff.StatusCode)
	}
	if rec, err := env.db.GetByID(context.Background(), fileID); err != nil || rec.ID != fileID {
		t.Fatalf("alice's file should remain intact when multi-user is disabled: %v", err)
	}
}

func TestMultiUser_AuditFixes_H01_H02_M02_M03_M04_L02_MP01(t *testing.T) {
	env := newTestEnv(t, 8, 100<<20)
	adminCookies, adminCSRF := adminSession(t, env.ts.URL)

	res := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled": true, "registration_mode": "closed", "default_user_quota_bytes": 1048576,
	})
	res.Body.Close()

	// Create alice with exact 1 MiB quota (1048576 bytes).
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
		"username": "alice", "password": "pass12345678", "role": "user", "quota_bytes": 1048576,
	})
	var alice struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&alice)
	res.Body.Close()

	// H-02: Password-only PATCH must preserve exact 1048576 byte quota.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/users/"+alice.ID, adminCookies, adminCSRF, map[string]any{
		"password": "newpass12345",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("H-02 password-only patch: %d", res.StatusCode)
	}
	uRec, err := env.db.GetUserByID(context.Background(), alice.ID)
	if err != nil || uRec.QuotaBytes != 1048576 {
		t.Fatalf("H-02 quota clobbered: got %d, want 1048576", uRec.QuotaBytes)
	}

	aliceCookies, aliceCSRF := userLogin(t, env.ts.URL, "alice", "newpass12345")

	// Upload two identical files (deduplicated) for M-02 & M-04.
	_, f1 := uploadAsSession(t, env.ts.URL, aliceCookies, aliceCSRF, "note1.txt", "identical-payload-21b", "")
	_, _ = uploadAsSession(t, env.ts.URL, aliceCookies, aliceCSRF, "note2.txt", "identical-payload-21b", "")

	// H-01 & M-04: Personal stats contract for regular user (system == nil) and admin (personal.total_count == 0, storage.total_count == 2).
	rUserStats := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/stats", aliceCookies, "", nil)
	var uStats map[string]any
	_ = json.NewDecoder(rUserStats.Body).Decode(&uStats)
	rUserStats.Body.Close()
	if uStats["scope"] != "personal" || uStats["system"] != nil {
		t.Fatalf("H-01: expected scope=personal and system=nil, got scope=%v system=%v", uStats["scope"], uStats["system"])
	}
	rAdminStats := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/stats", adminCookies, "", nil)
	var aStats struct {
		Personal struct {
			TotalCount int64 `json:"total_count"`
		} `json:"personal"`
		Storage struct {
			TotalCount int64 `json:"total_count"`
		} `json:"storage"`
	}
	_ = json.NewDecoder(rAdminStats.Body).Decode(&aStats)
	rAdminStats.Body.Close()
	if aStats.Personal.TotalCount != 0 || aStats.Storage.TotalCount != 2 {
		t.Fatalf("M-04: expected admin personal=0 and global=2, got %+v", aStats)
	}

	// M-02: Personal analytics does NOT misreport logical bytes as physical bytes.
	rAn := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/analytics", aliceCookies, "", nil)
	var anBody struct {
		Scope   string `json:"scope"`
		Storage struct {
			TotalBytes         int64 `json:"total_bytes"`
			LocalPhysicalBytes int64 `json:"local_physical_bytes"`
		} `json:"storage"`
	}
	_ = json.NewDecoder(rAn.Body).Decode(&anBody)
	rAn.Body.Close()
	if anBody.Scope != "personal" || anBody.Storage.TotalBytes != 42 || anBody.Storage.LocalPhysicalBytes != 0 {
		t.Fatalf("M-02: unexpected personal analytics storage: %+v", anBody)
	}

	// M-03: Failed combined PATCH file (valid rename+pin + invalid visibility) must NOT partially commit.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/files/"+f1, aliceCookies, aliceCSRF, map[string]any{
		"original_name": "ShouldNotCommit.txt",
		"pinned":        true,
		"visibility":    "invalid-vis",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("M-03: expected 400, got %d", res.StatusCode)
	}
	fRec, err := env.db.GetByID(context.Background(), f1)
	if err != nil || fRec.OriginalName != "note1.txt" || fRec.Pinned {
		t.Fatalf("M-03: partial commit occurred! got name=%q pinned=%v", fRec.OriginalName, fRec.Pinned)
	}

	// L-02: 6 concurrent soft-deletes of the same folder must ALL succeed (200) without 500s.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", aliceCookies, aliceCSRF, map[string]any{"name": "RaceFolder"})
	var rf struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&rf)
	res.Body.Close()

	var wg sync.WaitGroup
	var err500 atomic.Int32
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+rf.ID, aliceCookies, aliceCSRF, nil)
			r.Body.Close()
			if r.StatusCode != http.StatusOK {
				err500.Add(1)
			}
		}()
	}
	wg.Wait()
	if err500.Load() != 0 {
		t.Fatalf("L-02: %d/6 concurrent folder soft-deletes returned non-200", err500.Load())
	}
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+rf.ID+"/restore", aliceCookies, aliceCSRF, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("L-02: restore after concurrent soft-delete failed: %d", res.StatusCode)
	}

	// M-P01: Batched GetFoldersEffectivelyPrivate resolves nested private hierarchy in 1 query.
	ctx := context.Background()
	rootPriv, _ := env.db.CreateFolderForOwner(ctx, alice.ID, "PrivRoot", "")
	_, _ = env.db.SetFolderVisibility(ctx, rootPriv.ID, db.VisibilityPrivate)
	child1, _ := env.db.CreateFolderForOwner(ctx, alice.ID, "Child1", rootPriv.ID)
	child2, _ := env.db.CreateFolderForOwner(ctx, alice.ID, "Child2", child1.ID)
	pubRoot, _ := env.db.CreateFolderForOwner(ctx, alice.ID, "PubRoot", "")

	privMap, err := env.db.GetFoldersEffectivelyPrivate(ctx, []string{child2.ID, pubRoot.ID})
	if err != nil {
		t.Fatalf("M-P01: GetFoldersEffectivelyPrivate: %v", err)
	}
	if !privMap[child2.ID] || privMap[pubRoot.ID] {
		t.Fatalf("M-P01: unexpected privacy map: %+v", privMap)
	}
}

func TestMultiUser_v265_ManagedFiles_TrashPolicy_Analytics_AuditLog(t *testing.T) {
	env := newTestEnv(t, 8, 100<<20)
	adminCookies, adminCSRF := adminSession(t, env.ts.URL)

	// Enable Multi-user and create alice (1 MiB quota) and bob (unlimited).
	res := doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/multiuser", adminCookies, adminCSRF, map[string]any{
		"enabled": true, "registration_mode": "closed",
	})
	res.Body.Close()

	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
		"username": "alice", "password": "alice-password-123", "role": "user", "quota_bytes": 1024 * 1024,
	})
	var alice struct{ ID string `json:"id"` }
	_ = json.NewDecoder(res.Body).Decode(&alice)
	res.Body.Close()

	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/users", adminCookies, adminCSRF, map[string]any{
		"username": "bob", "password": "bob-password-123", "role": "user", "quota_bytes": 0,
	})
	var bob struct{ ID string `json:"id"` }
	_ = json.NewDecoder(res.Body).Decode(&bob)
	res.Body.Close()

	aliceCookies, aliceCSRF := userLogin(t, env.ts.URL, "alice", "alice-password-123")
	bobCookies, bobCSRF := userLogin(t, env.ts.URL, "bob", "bob-password-123")

	// Alice uploads a private file.
	_, upID := uploadAsSession(t, env.ts.URL, aliceCookies, aliceCSRF, "secret.txt", "alice-private-data", "")
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/files/"+upID, aliceCookies, aliceCSRF, map[string]any{
		"visibility": "private",
	})
	res.Body.Close()

	// 1. Non-admin cannot use X-Manage-User (403).
	req, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/admin/files", nil)
	for _, c := range bobCookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-Manage-User", alice.ID)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin X-Manage-User expected 403, got %d", r.StatusCode)
	}

	// 2. Admin cannot upload on behalf of alice (403).
	req, _ = http.NewRequest(http.MethodPost, env.ts.URL+"/api/admin/upload", bytes.NewBufferString(""))
	for _, c := range adminCookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", adminCSRF)
	req.Header.Set("X-Manage-User", alice.ID)
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("managed upload expected 403, got %d", r.StatusCode)
	}

	// 3. Admin renames alice's file in managed mode; owner_id stays alice, file stays private, audit log records action.
	reqBody := bytes.NewBufferString(`{"original_name":"renamed-by-admin.txt"}`)
	req, _ = http.NewRequest(http.MethodPatch, env.ts.URL+"/api/admin/files/"+upID, reqBody)
	for _, c := range adminCookies {
		req.AddCookie(c)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", adminCSRF)
	req.Header.Set("X-Manage-User", alice.ID)
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("managed rename expected 200, got %d", r.StatusCode)
	}
	rec, err := env.db.GetByID(context.Background(), upID)
	if err != nil || rec.OwnerID != alice.ID || rec.OriginalName != "renamed-by-admin.txt" || rec.Visibility != db.VisibilityPrivate {
		t.Fatalf("managed rename violated ownership/visibility: %+v err=%v", rec, err)
	}

	// Verify audit log captured the managed rename.
	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/audit-log?target_user_id="+alice.ID, adminCookies, adminCSRF, nil)
	var auditResp struct {
		Entries []db.AdminAuditEntry `json:"entries"`
		Total   int                  `json:"total"`
	}
	_ = json.NewDecoder(res.Body).Decode(&auditResp)
	res.Body.Close()
	if auditResp.Total == 0 || auditResp.Entries[0].Action != "update_file" || auditResp.Entries[0].TargetUserID != alice.ID {
		t.Fatalf("expected audit log entry for managed update_file, got %+v", auditResp)
	}

	// 4. Global Trash max policy + personal trash preference bounded by policy.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/trash/settings", adminCookies, adminCSRF, map[string]any{
		"enabled": true, "retention_days": 7, "max_retention_days": 14,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update trash policy: %d", res.StatusCode)
	}
	// Exceeding max_retention_days must fail with 400.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/account/trash", aliceCookies, aliceCSRF, map[string]any{
		"enabled": true, "retention_days": 30,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("personal trash > max expected 400, got %d", res.StatusCode)
	}
	// Valid personal override within policy succeeds.
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/account/trash", aliceCookies, aliceCSRF, map[string]any{
		"enabled": false, "retention_days": 3,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("valid personal trash pref expected 200, got %d", res.StatusCode)
	}

	// 5. Analytics APIs: Users Analytics summary + User Detail + Admin Personal Analytics.
	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/analytics/users?limit=10", adminCookies, adminCSRF, nil)
	var ua struct {
		Summary db.UsersAnalyticsSummary `json:"summary"`
		Users   []db.UserAnalyticsRow    `json:"users"`
		Total   int                      `json:"total"`
	}
	_ = json.NewDecoder(res.Body).Decode(&ua)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || ua.Summary.TotalAccounts < 3 || ua.Summary.LimitedQuotaCount < 1 {
		t.Fatalf("unexpected users analytics: status=%d summary=%+v", res.StatusCode, ua.Summary)
	}

	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/analytics/users/"+alice.ID, adminCookies, adminCSRF, nil)
	var det struct {
		Username    string `json:"username"`
		ActiveFiles int64  `json:"active_files"`
		QuotaBytes  int64  `json:"quota_bytes"`
	}
	_ = json.NewDecoder(res.Body).Decode(&det)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || det.Username != "alice" || det.ActiveFiles != 1 || det.QuotaBytes != 1024*1024 {
		t.Fatalf("unexpected user detail analytics: status=%d det=%+v", res.StatusCode, det)
	}

	// Non-admin must be blocked from /api/admin/analytics/users (403).
	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/analytics/users", bobCookies, bobCSRF, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin /api/admin/analytics/users expected 403, got %d", res.StatusCode)
	}
}
