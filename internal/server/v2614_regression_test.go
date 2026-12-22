package server_test

import (
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"macshot-go/internal/cleaner"
	"macshot-go/internal/db"
)

// TestF01FolderTrashIntentRejectedWhenDisabled verifies that mode=trash never silently
// permanently deletes a folder when Trash is disabled.
func TestF01FolderTrashIntentRejectedWhenDisabled(t *testing.T) {
	env := newTestEnv(t, 4, 50<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	off := false
	if err := env.db.SaveTrashSettings(t.Context(), &off, nil); err != nil {
		t.Fatal(err)
	}

	folder, err := env.db.CreateFolderForOwner(t.Context(), db.DefaultAdminID, "keep-me", "")
	if err != nil {
		t.Fatal(err)
	}
	fileID := uploadTextFile(t, env, "doc.txt", "hello world", folder.ID)

	// Request mode=trash -> must return 409 Conflict and preserve folder + file.
	res := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID+"?mode=trash", cookies, csrf, nil)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for mode=trash when trash disabled, got %d: %s", res.StatusCode, string(body))
	}
	if _, err := env.db.GetFolder(t.Context(), folder.ID); err != nil {
		t.Fatalf("folder should still exist after rejected trash request: %v", err)
	}
	if _, err := env.db.GetByID(t.Context(), fileID); err != nil {
		t.Fatalf("file should still exist after rejected trash request: %v", err)
	}

	// Explicit permanent=1 succeeds.
	res2 := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID+"?permanent=1", cookies, csrf, nil)
	body2, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for explicit permanent delete, got %d: %s", res2.StatusCode, string(body2))
	}
	if _, err := env.db.GetFolder(t.Context(), folder.ID); err == nil {
		t.Fatalf("folder should be deleted after explicit permanent=1")
	}
}

// TestF02StartupReconcilePreservesOwnershipAfterRestore verifies that restoring an older
// SQLite snapshot does not auto-import post-snapshot files under admin.
func TestF02StartupReconcilePreservesOwnershipAfterRestore(t *testing.T) {
	env := newTestEnv(t, 4, 50<<20)
	ctx := t.Context()

	_, err := env.db.CreateUser(ctx, db.UserRecord{Username: "bob", PasswordHash: "hash", Role: db.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	_ = uploadTextFile(t, env, "before.txt", "before snapshot", "")

	snapPath := filepath.Join(t.TempDir(), "snap.db")
	if err := env.db.Backup(ctx, snapPath); err != nil {
		t.Fatal(err)
	}

	// Post-snapshot physical file on disk (valid 12-char storage filename).
	postName := "AbCdEf123456.txt"
	postDiskPath := filepath.Join(env.local.BaseDir(), "files", postName)
	if err := os.WriteFile(postDiskPath, []byte("bob post-snapshot content"), 0o600); err != nil {
		t.Fatal(err)
	}

	restoredDB, err := db.Open(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restoredDB.Close()

	cl := cleaner.New(restoredDB, env.local, nil, 0, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	untracked, imported, err := cl.ReconcileOnStartup(ctx)
	if err != nil {
		t.Fatalf("ReconcileOnStartup error: %v", err)
	}
	if imported != 0 {
		t.Fatalf("expected 0 auto-imported files on restored DB, got %d", imported)
	}
	if untracked != 1 {
		t.Fatalf("expected 1 untracked file reported, got %d", untracked)
	}
	if _, err := os.Stat(postDiskPath); err != nil {
		t.Fatalf("physical file must be preserved, stat failed: %v", err)
	}
	if _, err := restoredDB.GetByBucketAndName(ctx, "files", postName); err == nil {
		t.Fatalf("untracked post-snapshot file must not be auto-imported under admin")
	}
}

// TestF03F04ManagedAuditOutcomesAndShareLinks verifies that rejected admin operations are not
// logged as "ok", and that managed create/revoke share links appear in admin_audit_log.
func TestF03F04ManagedAuditOutcomesAndShareLinks(t *testing.T) {
	env := newTestEnv(t, 4, 50<<20)
	ctx := t.Context()
	if err := env.db.SaveMultiUserSettings(ctx, db.MultiUserSettings{Enabled: true, RegistrationMode: "closed"}); err != nil {
		t.Fatal(err)
	}
	bob, err := env.db.CreateUser(ctx, db.UserRecord{Username: "bob", PasswordHash: "hash", Role: db.RoleUser})
	if err != nil {
		t.Fatal(err)
	}

	fid := uploadTextFile(t, env, "bobfile.txt", "bob content", "")
	rawSQL, err := sql.Open("sqlite", env.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawSQL.Close()
	if _, err := rawSQL.Exec(`UPDATE files SET owner_id = ? WHERE id = ?`, bob.ID, fid); err != nil {
		t.Fatal(err)
	}

	cookies, csrf := adminSession(t, env.ts.URL)
	doManagedJSON := func(method, url string, payload any) *http.Response {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			body = strings.NewReader(string(b))
		}
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("X-Manage-User", bob.ID)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// 1) Valid managed PATCH -> 200 ("ok")
	res1 := doManagedJSON(http.MethodPatch, env.ts.URL+"/api/admin/files/"+fid, map[string]any{"original_name": "renamed.txt"})
	res1.Body.Close()
	if res1.StatusCode != http.StatusOK {
		t.Fatalf("valid PATCH expected 200, got %d", res1.StatusCode)
	}

	// 2) Invalid managed PATCH -> 400 ("rejected")
	res2 := doManagedJSON(http.MethodPatch, env.ts.URL+"/api/admin/files/"+fid, map[string]any{"visibility": "bogus"})
	res2.Body.Close()
	if res2.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid PATCH expected 400, got %d", res2.StatusCode)
	}

	// 3) Managed create share link -> 201 ("create_share", "ok")
	res3 := doManagedJSON(http.MethodPost, env.ts.URL+"/api/admin/shares", map[string]any{"target_type": "file", "target_id": fid})
	var createdShare struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(res3.Body).Decode(&createdShare)
	res3.Body.Close()
	if res3.StatusCode != http.StatusCreated || createdShare.ID == "" {
		t.Fatalf("create share expected 201, got %d (id=%q)", res3.StatusCode, createdShare.ID)
	}

	// 4) Managed revoke share link -> 200 ("revoke_share", "ok")
	res4 := doManagedJSON(http.MethodPatch, env.ts.URL+"/api/admin/shares/"+createdShare.ID, map[string]any{"revoke": true})
	res4.Body.Close()
	if res4.StatusCode != http.StatusOK {
		t.Fatalf("revoke share expected 200, got %d", res4.StatusCode)
	}

	entries, _, err := env.db.ListAdminAuditLog(ctx, bob.ID, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawUpdateOK, sawUpdateRejected, sawCreateShare, sawRevokeShare bool
	for _, e := range entries {
		if e.Action == "update_file" && e.Result == "ok" {
			sawUpdateOK = true
		}
		if e.Action == "update_file" && e.Result == "rejected" {
			sawUpdateRejected = true
		}
		if e.Action == "create_share" && e.Result == "ok" && e.ObjectID == createdShare.ID {
			sawCreateShare = true
			if createdShare.Token != "" && strings.Contains(e.ObjectID, createdShare.Token) {
				t.Fatalf("audit log must never store secret share token")
			}
		}
		if e.Action == "revoke_share" && e.Result == "ok" && e.ObjectID == createdShare.ID {
			sawRevokeShare = true
		}
	}
	if !sawUpdateOK || !sawUpdateRejected {
		t.Fatalf("expected both update_file ok and rejected in audit log, got: %+v", entries)
	}
	if !sawCreateShare || !sawRevokeShare {
		t.Fatalf("expected create_share and revoke_share in audit log, got: %+v", entries)
	}
}

// TestF05AndR01PendingCleanupDeleteStatus verifies single, bulk, and folder permanent delete
// return accurate pending_cleanup status when physical storage is temporarily read-only.
func TestF05AndR01PendingCleanupDeleteStatus(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test skipped as root")
	}
	env := newTestEnv(t, 4, 50<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	f1 := uploadTextFile(t, env, "ro1.txt", "content-1", "")
	f2 := uploadTextFile(t, env, "ro2.txt", "content-2", "")
	folder, err := env.db.CreateFolderForOwner(t.Context(), db.DefaultAdminID, "ro-folder", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = uploadTextFile(t, env, "ro3.txt", "content-3", folder.ID)
	_ = uploadTextFile(t, env, "ro4.txt", "content-4", folder.ID)

	bucketDir := filepath.Join(env.local.BaseDir(), "files")
	if err := os.Chmod(bucketDir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(bucketDir, 0o700) }()

	// Single permanent delete -> 200 with status="pending_cleanup"
	res1 := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+f1+"?permanent=1", cookies, csrf, nil)
	var resp1 struct {
		Deleted        bool   `json:"deleted"`
		Status         string `json:"status"`
		PendingCleanup bool   `json:"pending_cleanup"`
	}
	_ = json.NewDecoder(res1.Body).Decode(&resp1)
	res1.Body.Close()
	if res1.StatusCode != http.StatusOK || !resp1.Deleted || !resp1.PendingCleanup || resp1.Status != "pending_cleanup" {
		t.Fatalf("unexpected single delete response (%d): %+v", res1.StatusCode, resp1)
	}

	// Bulk permanent delete -> affected=1, pending_cleanup=1
	res2 := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/bulk", cookies, csrf, map[string]any{
		"action": "permanent_delete",
		"ids":    []string{f2},
	})
	var resp2 struct {
		Affected       int `json:"affected"`
		PendingCleanup int `json:"pending_cleanup"`
	}
	_ = json.NewDecoder(res2.Body).Decode(&resp2)
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK || resp2.Affected != 1 || resp2.PendingCleanup != 1 {
		t.Fatalf("expected affected=1 pending_cleanup=1 (%d), got %+v", res2.StatusCode, resp2)
	}

	// Folder permanent delete with 2 files -> removes folder and queues both physical deletes.
	res3 := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID+"?permanent=1", cookies, csrf, nil)
	var resp3 struct {
		Deleted             bool   `json:"deleted"`
		DeletedFiles        int    `json:"deleted_files"`
		PendingCleanupFiles int    `json:"pending_cleanup_files"`
		Status              string `json:"status"`
	}
	_ = json.NewDecoder(res3.Body).Decode(&resp3)
	res3.Body.Close()
	if res3.StatusCode != http.StatusOK || !resp3.Deleted || resp3.DeletedFiles != 2 || resp3.PendingCleanupFiles != 2 || resp3.Status != "pending_cleanup" {
		t.Fatalf("unexpected folder delete response (%d): %+v", res3.StatusCode, resp3)
	}

	// Verify 4 pending deletes are queued in SQLite.
	pending, err := env.db.PendingDeletes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 4 {
		t.Fatalf("expected 4 pending deletes while read-only, got %d", len(pending))
	}

	// Restore writability and retry physical deletes.
	if err := os.Chmod(bucketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		if err := cleaner.DeletePhysical(t.Context(), env.db, env.local, nil, p); err != nil {
			t.Fatalf("DeletePhysical retry failed: %v", err)
		}
	}
	afterPending, err := env.db.PendingDeletes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(afterPending) != 0 {
		t.Fatalf("expected 0 pending deletes after writability restored, got %d", len(afterPending))
	}
}

// TestF06UsersAnalyticsLogicalVsReservedAndExpiry verifies logical storage excludes pending
// upload reserves and expired same-day RFC3339 upload sessions are excluded immediately.
func TestF06UsersAnalyticsLogicalVsReservedAndExpiry(t *testing.T) {
	env := newTestEnv(t, 4, 50<<20)
	ctx := t.Context()

	_ = uploadTextFile(t, env, "ten.txt", "0123456789", "")

	now := time.Now().UTC()
	if err := env.db.CreateUploadSession(ctx, db.UploadSession{
		ID:            "sess-active",
		OriginalName:  "a.bin",
		TotalSize:     400,
		UploadedBytes: 0,
		ChunkSize:     1024,
		StorageTarget: "local",
		OwnerID:       db.DefaultAdminID,
		TempPath:      "/tmp/a",
		CreatedAt:     now,
		ExpiresAt:     now.Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.db.CreateUploadSession(ctx, db.UploadSession{
		ID:            "sess-expired",
		OriginalName:  "b.bin",
		TotalSize:     999,
		UploadedBytes: 0,
		ChunkSize:     1024,
		StorageTarget: "local",
		OwnerID:       db.DefaultAdminID,
		TempPath:      "/tmp/b",
		CreatedAt:     now.Add(-2 * time.Minute),
		ExpiresAt:     now.Add(-30 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	sum, rows, _, err := env.db.ListUsersAnalytics(ctx, "", "storage_used", "desc", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if sum.TotalLogicalBytes != 10 {
		t.Fatalf("expected TotalLogicalBytes=10 (excluding upload reserves), got %d", sum.TotalLogicalBytes)
	}
	if sum.TotalReservedBytes != 400 {
		t.Fatalf("expected TotalReservedBytes=400 (excluding expired same-day session), got %d", sum.TotalReservedBytes)
	}
	if len(rows) == 0 || rows[0].StorageUsed != 10 || rows[0].ReservedBytes != 400 {
		t.Fatalf("unexpected admin analytics row: %+v", rows)
	}
}
