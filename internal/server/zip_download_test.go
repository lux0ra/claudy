package server_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAdminAndPublicShareZIPDownload(t *testing.T) {
	env := newTestEnv(t, 2, 10<<20)
	ctx := context.Background()

	loginReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/auth/login", strings.NewReader(`{"password":"`+env.cfg.AdminPassword+`"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := http.DefaultClient.Do(loginReq)
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: err=%v status=%v", err, loginResp)
	}
	var loginData struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginData)
	cookies := loginResp.Cookies()
	_ = loginResp.Body.Close()

	doAdmin := func(method, path string, payload any) *http.Response {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(method, env.ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", loginData.CSRFToken)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	uploadFile := func(name string, data []byte) string {
		resp := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, name, data)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("upload %s failed (%d): %s", name, resp.StatusCode, string(raw))
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out.ID
	}

	fl, err := env.db.CreateFolder(ctx, "Trip Photos", "")
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	sub, err := env.db.CreateFolder(ctx, "Day 1", fl.ID)
	if err != nil {
		t.Fatalf("create subfolder: %v", err)
	}

	u1 := uploadFile("hello.txt", []byte("root file"))
	u2 := uploadFile("hello.txt", []byte("sub file"))
	if _, err := env.db.MoveFilesToFolder(ctx, []string{u1}, fl.ID); err != nil {
		t.Fatalf("move u1: %v", err)
	}
	if _, err := env.db.MoveFilesToFolder(ctx, []string{u2}, sub.ID); err != nil {
		t.Fatalf("move u2: %v", err)
	}

	// 1. Admin ZIP by selected file IDs (duplicate names deduplicated)
	resp := doAdmin(http.MethodPost, "/api/admin/files/zip", map[string]any{"ids": []string{u1, u2}})
	zipData, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(zipData))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != "hello.txt" || zr.File[1].Name != "hello (1).txt" {
		t.Fatalf("unexpected zip entries: %+v", zr.File)
	}

	// 2. Admin ZIP by folder_id (preserves subfolder hierarchy)
	resp = doAdmin(http.MethodPost, "/api/admin/files/zip", map[string]any{"folder_id": fl.ID})
	zipData, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(zipData))
	}
	zr, err = zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("invalid folder zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["hello.txt"] || !names["Day 1/hello.txt"] {
		t.Fatalf("expected nested paths, got %v", names)
	}

	// 3. Public share folder ZIP skips private files
	uPriv := uploadFile("secret.txt", []byte("do not leak"))
	if _, err := env.db.MoveFilesToFolder(ctx, []string{uPriv}, fl.ID); err != nil {
		t.Fatalf("move priv: %v", err)
	}
	privResp := doAdmin(http.MethodPatch, "/api/admin/files/"+uPriv, map[string]any{"visibility": "private"})
	privResp.Body.Close()
	if privResp.StatusCode != http.StatusOK {
		t.Fatalf("set priv: %d", privResp.StatusCode)
	}
	sResp := doAdmin(http.MethodPost, "/api/admin/shares", map[string]any{"target_type": "folder", "target_id": fl.ID})
	var shareDTO struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(sResp.Body).Decode(&shareDTO)
	sResp.Body.Close()
	if shareDTO.Token == "" {
		t.Fatalf("empty share token")
	}

	pubResp, err := http.Get(env.ts.URL + "/api/shares/" + shareDTO.Token + "/zip")
	if err != nil {
		t.Fatalf("public share zip: %v", err)
	}
	pubZip, _ := io.ReadAll(pubResp.Body)
	pubResp.Body.Close()
	if pubResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for public share zip, got %d: %s", pubResp.StatusCode, string(pubZip))
	}
	pzr, err := zip.NewReader(bytes.NewReader(pubZip), int64(len(pubZip)))
	if err != nil {
		t.Fatalf("invalid public zip: %v", err)
	}
	for _, f := range pzr.File {
		if f.Name == "secret.txt" {
			t.Fatalf("private file leaked into public folder ZIP")
		}
	}
	if len(pzr.File) != 2 {
		t.Fatalf("expected 2 public files in share zip, got %d", len(pzr.File))
	}
}
