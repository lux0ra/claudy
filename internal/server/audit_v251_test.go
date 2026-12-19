package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"macshot-go/internal/analytics"
	"macshot-go/internal/db"
)

func uploadTextFile(t *testing.T, env *testEnv, filename, content, folderID string) string {
	t.Helper()
	var buf bytes.Buffer
	mw := newMultipartFile(t, &buf, "file", filename, []byte(content))
	u := env.ts.URL + "/api/upload"
	if folderID != "" {
		u += "?folder_id=" + url.QueryEscape(folderID)
	}
	req, err := http.NewRequest(http.MethodPost, u, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	req.Header.Set("Content-Type", mw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("upload %s failed: %d %s", filename, res.StatusCode, string(b))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.ID
}

func newMultipartFile(t *testing.T, buf *bytes.Buffer, field, filename string, data []byte) string {
	t.Helper()
	boundary := "----ClaudyAuditV251Boundary"
	fmt.Fprintf(buf, "--%s\r\nContent-Disposition: form-data; name=%q; filename=%q\r\nContent-Type: text/plain\r\n\r\n", boundary, field, filename)
	buf.Write(data)
	fmt.Fprintf(buf, "\r\n--%s--\r\n", boundary)
	return "multipart/form-data; boundary=" + boundary
}

func TestAuditV251_H01_RepeatTrashIsIdempotent(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// 1. Repeat single file DELETE without permanent=1 must NOT permanently delete.
	id := uploadTextFile(t, env, "keepme.txt", "precious-data", "")
	for i := 0; i < 2; i++ {
		res := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+id, cookies, csrf, nil)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("delete attempt %d: expected 200, got %d", i+1, res.StatusCode)
		}
	}
	rec, err := env.db.GetByID(context.Background(), id)
	if err != nil || rec.DeletedAt == nil {
		t.Fatalf("expected file to remain in trash after repeat delete, got rec=%+v err=%v", rec, err)
	}
	// Restore succeeds.
	res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/"+id+"/restore", cookies, csrf, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("restore after repeat delete failed: %d", res.StatusCode)
	}

	// 2. Repeat bulk delete must NOT permanently delete already-trashed files.
	for i := 0; i < 2; i++ {
		res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/files/bulk", cookies, csrf, map[string]any{
			"action": "delete",
			"ids":    []string{id},
		})
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("bulk delete %d: expected 200, got %d", i+1, res.StatusCode)
		}
	}
	rec, err = env.db.GetByID(context.Background(), id)
	if err != nil || rec.DeletedAt == nil {
		t.Fatalf("expected file to remain in trash after repeat bulk delete, got rec=%+v err=%v", rec, err)
	}

	// 3. Repeat folder DELETE without permanent=1 must NOT permanently delete.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "Docs"})
	var folder struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&folder)
	res.Body.Close()
	for i := 0; i < 2; i++ {
		res := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID, cookies, csrf, nil)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("folder delete %d: expected 200, got %d", i+1, res.StatusCode)
		}
	}
	fRec, err := env.db.GetFolder(context.Background(), folder.ID)
	if err != nil || fRec.DeletedAt == nil {
		t.Fatalf("expected folder to remain in trash after repeat delete, got %+v err=%v", fRec, err)
	}
}

func TestAuditV251_M01_RestoreFolderPreservesSeparatelyTrashedItems(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	// Create Parent -> ChildOld (trashed separately), ChildKeep (trashed with parent).
	createFolder := func(name, parentID string) string {
		res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{
			"name": name, "parent_id": parentID,
		})
		defer res.Body.Close()
		var out struct{ ID string }
		_ = json.NewDecoder(res.Body).Decode(&out)
		return out.ID
	}
	parentID := createFolder("Parent", "")
	childOldID := createFolder("ChildOld", parentID)
	childKeepID := createFolder("ChildKeep", parentID)

	fileOldID := uploadTextFile(t, env, "old.txt", "old-trashed", parentID)
	fileKeepID := uploadTextFile(t, env, "keep.txt", "keep-with-parent", parentID)

	// Trash fileOld and childOld first, separately.
	res := doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/files/"+fileOldID, cookies, csrf, nil)
	res.Body.Close()
	res = doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+childOldID, cookies, csrf, nil)
	res.Body.Close()

	time.Sleep(5 * time.Millisecond)

	// Trash Parent (cascades to fileKeep and childKeep).
	res = doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+parentID, cookies, csrf, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("trash parent failed: %d", res.StatusCode)
	}

	// Restore Parent.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders/"+parentID+"/restore", cookies, csrf, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("restore parent failed: %d", res.StatusCode)
	}

	// fileKeep and childKeep MUST be restored; fileOld and childOld MUST remain in Trash.
	ctx := context.Background()
	fKeep, err := env.db.GetByID(ctx, fileKeepID)
	if err != nil || fKeep.DeletedAt != nil {
		t.Fatalf("expected fileKeep restored, got %+v err=%v", fKeep, err)
	}
	cKeep, err := env.db.GetFolder(ctx, childKeepID)
	if err != nil || cKeep.DeletedAt != nil {
		t.Fatalf("expected childKeep restored, got %+v err=%v", cKeep, err)
	}
	fOld, err := env.db.GetByID(ctx, fileOldID)
	if err != nil || fOld.DeletedAt == nil {
		t.Fatalf("expected separately-trashed fileOld to stay in trash, got %+v err=%v", fOld, err)
	}
	cOld, err := env.db.GetFolder(ctx, childOldID)
	if err != nil || cOld.DeletedAt == nil {
		t.Fatalf("expected separately-trashed childOld to stay in trash, got %+v err=%v", cOld, err)
	}
}

func TestAuditV251_M02_PatchFolderRenameAndInvalidMoveIsAtomic(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "Parent"})
	var parent struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&parent)
	res.Body.Close()

	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "Child", "parent_id": parent.ID})
	var child struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&child)
	res.Body.Close()

	// Attempt to rename Parent AND move it into its own Child (cycle).
	res = doAdminJSON(t, http.MethodPatch, env.ts.URL+"/api/admin/folders/"+parent.ID, cookies, csrf, map[string]any{
		"name":      "ShouldNotCommit",
		"parent_id": child.ID,
	})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on cycle move, got %d", res.StatusCode)
	}

	got, err := env.db.GetFolder(context.Background(), parent.ID)
	if err != nil {
		t.Fatalf("GetFolder: %v", err)
	}
	if got.Name != "Parent" {
		t.Fatalf("rename partially committed despite failed move: name=%q", got.Name)
	}
}

func TestAuditV251_M07_ConcurrentManualBackupsSucceed(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	const n = 4
	var wg sync.WaitGroup
	errs := make(chan error, n)
	names := make(chan string, n)

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/backups", cookies, csrf, nil)
			defer res.Body.Close()
			if res.StatusCode != http.StatusCreated {
				b, _ := io.ReadAll(res.Body)
				errs <- fmt.Errorf("status %d: %s", res.StatusCode, string(b))
				return
			}
			var out struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(res.Body).Decode(&out)
			names <- out.Name
		}()
	}
	wg.Wait()
	close(errs)
	close(names)

	for err := range errs {
		t.Fatalf("concurrent backup failed: %v", err)
	}
	seen := map[string]bool{}
	for name := range names {
		if name == "" || seen[name] {
			t.Fatalf("expected unique non-empty backup name, got %q (seen=%v)", name, seen)
		}
		seen[name] = true
	}
}

func TestAuditV251_M10_ResumableUploadRejectsTrashedFolderOnComplete(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, csrf := adminSession(t, env.ts.URL)

	res := doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/admin/folders", cookies, csrf, map[string]any{"name": "Inbox"})
	var folder struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&folder)
	res.Body.Close()

	// 1. Initiate resumable upload targeting Inbox.
	payload := []byte("hello resumable world")
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/uploads", cookies, csrf, map[string]any{
		"filename":  "doc.txt",
		"size":      len(payload),
		"folder_id": folder.ID,
	})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("init resumable: expected 201, got %d", res.StatusCode)
	}
	var sess struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&sess)
	res.Body.Close()

	// 2. Upload all bytes.
	patchReq, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/uploads/"+sess.ID, bytes.NewReader(payload))
	for _, c := range cookies {
		patchReq.AddCookie(c)
	}
	patchReq.Header.Set("X-CSRF-Token", csrf)
	patchReq.Header.Set("Upload-Offset", "0")
	patchRes, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	patchRes.Body.Close()
	if patchRes.StatusCode != http.StatusOK && patchRes.StatusCode != http.StatusNoContent {
		t.Fatalf("patch resumable: expected 200/204, got %d", patchRes.StatusCode)
	}

	// 3. Trash folder while upload is in-flight.
	res = doAdminJSON(t, http.MethodDelete, env.ts.URL+"/api/admin/folders/"+folder.ID, cookies, csrf, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("trash folder: %d", res.StatusCode)
	}

	// 4. Complete upload -> must return 409 Conflict and NOT create an orphaned active file.
	res = doAdminJSON(t, http.MethodPost, env.ts.URL+"/api/uploads/"+sess.ID+"/complete", cookies, csrf, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when target folder was trashed, got %d", res.StatusCode)
	}
	files, total, err := env.db.ListFiles(context.Background(), db.ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(files) != 0 {
		t.Fatalf("expected 0 active files after rejected complete, got %d", total)
	}
}

func TestAuditV251_MP01_CleanerTrashPurgeRespectsRestore(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	ctx := context.Background()

	id := uploadTextFile(t, env, "restored.txt", "do-not-purge", "")
	// Trash then immediately restore (simulating race where Cleaner listed expired ID before restore).
	if _, err := env.db.TrashFiles(ctx, []string{id}, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.RestoreFiles(ctx, []string{id}); err != nil {
		t.Fatal(err)
	}

	rec, removed, err := env.db.RemoveTrashedExpiredRecord(ctx, id)
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected db.ErrNotFound for restored file, got err=%v removed=%v rec=%+v", err, removed, rec)
	}
	if removed || rec.ID != "" {
		t.Fatalf("expected restored file NOT to be purged by cleaner, got removed=%v rec=%+v", removed, rec)
	}
	still, err := env.db.GetByID(ctx, id)
	if err != nil || still.DeletedAt != nil {
		t.Fatalf("expected restored file to remain active, got %+v err=%v", still, err)
	}
}

func TestAuditV251_MP03_StorageAlertReflectsUpdatedLocalLimit(t *testing.T) {
	tr := analytics.NewTracker(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), 1000, 70, 85, 95, "")

	// At 500/1000 (50%) -> no alert.
	if a := tr.EvaluateAlert(500); a != nil {
		t.Fatalf("expected no alert at 50%%, got %+v", a)
	}
	// Dynamically lower limit to 550 bytes -> 500/550 (90.9%) triggers high/warning alert.
	tr.SetLocalLimit(550)
	a := tr.EvaluateAlert(500)
	if a == nil || a.Level != "warning" {
		t.Fatalf("expected warning alert after SetLocalLimit(550), got %+v", a)
	}
}

func TestAuditV251_L02_SearchEscapesSQLWildcards(t *testing.T) {
	env := newTestEnv(t, 4, 100<<20)
	cookies, _ := adminSession(t, env.ts.URL)

	uploadTextFile(t, env, "report_2026.txt", "a", "")
	uploadTextFile(t, env, "reportX2026.txt", "b", "")

	// Searching "%" must NOT match all files.
	res := doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files?q="+url.QueryEscape("%"), cookies, "", nil)
	var out struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out.Total != 0 {
		t.Fatalf("expected 0 matches for literal '%%', got %d", out.Total)
	}

	// Searching "report_" must match ONLY "report_2026.txt", not "reportX2026.txt".
	res = doAdminJSON(t, http.MethodGet, env.ts.URL+"/api/admin/files?q="+url.QueryEscape("report_"), cookies, "", nil)
	var out2 struct {
		Total int `json:"total"`
		Files []struct {
			OriginalName string `json:"original_name"`
		} `json:"files"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out2)
	res.Body.Close()
	if out2.Total != 1 || len(out2.Files) != 1 || out2.Files[0].OriginalName != "report_2026.txt" {
		t.Fatalf("expected only report_2026.txt for 'report_', got %+v", out2)
	}
}
