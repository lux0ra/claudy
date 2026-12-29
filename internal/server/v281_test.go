package server_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func v281AdminHelper(t *testing.T, env *testEnv) func(method, path, body string) *http.Response {
	t.Helper()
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

	return func(method, path, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, env.ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", loginData.CSRFToken)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return resp
	}
}

func v281TinyPNG() []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 12)))
	return buf.Bytes()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestV281RemoteURLUploadAndSSRF(t *testing.T) {
	env := newTestEnv(t, 2, 10<<20)
	doAdmin := v281AdminHelper(t, env)

	// 1. Default production client must reject loopback, metadata, non-http, and userinfo URLs.
	blockedURLs := []string{
		"http://127.0.0.1:8080/secret.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/secret.png",
		"file:///etc/passwd",
		"https://user:pass@example.com/a.png",
	}
	for _, raw := range blockedURLs {
		body, _ := json.Marshal(map[string]any{"url": raw})
		resp := doAdmin(http.MethodPost, "/api/admin/upload-url", string(body))
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for blocked/invalid URL %q, got %d", raw, resp.StatusCode)
		}
	}

	// 2. Test successful download + extension blocklist via a mock remote server.
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/image.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(v281TinyPNG())
		case "/bad.exe":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("MZfake-exe"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()

	polResp := doAdmin(http.MethodPatch, "/api/admin/policies/upload", `{"blocked_extensions":["exe"]}`)
	polResp.Body.Close()
	if polResp.StatusCode != http.StatusOK {
		t.Fatalf("patch upload policy failed: %d", polResp.StatusCode)
	}

	env.srv.SetURLFetchClientForTest(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = "http"
			clone.URL.Host = strings.TrimPrefix(remote.URL, "http://")
			clone.RequestURI = ""
			return remote.Client().Transport.RoundTrip(clone)
		}),
	})

	// Blocked .exe over remote URL must be rejected
	exeResp := doAdmin(http.MethodPost, "/api/admin/upload-url", `{"url":"https://cdn.example.test/bad.exe"}`)
	exeResp.Body.Close()
	if exeResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for blocked remote .exe, got %d", exeResp.StatusCode)
	}

	// Valid PNG over remote URL must succeed
	okResp := doAdmin(http.MethodPost, "/api/admin/upload-url", `{"url":"https://cdn.example.test/image.png"}`)
	okBytes, _ := io.ReadAll(okResp.Body)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid remote PNG, got %d: %s", okResp.StatusCode, string(okBytes))
	}
	var out struct {
		ID           string `json:"id"`
		OriginalName string `json:"original_name"`
	}
	if err := json.Unmarshal(okBytes, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID == "" || out.OriginalName != "image.png" {
		t.Fatalf("unexpected upload-url result: %+v", out)
	}
}

func TestV281WebDAVFullLifecycle(t *testing.T) {
	env := newTestEnv(t, 2, 10<<20)
	doAdmin := v281AdminHelper(t, env)

	// 1. Disabled by default -> 404
	req, _ := http.NewRequest("OPTIONS", env.ts.URL+"/dav/", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when WebDAV disabled, got %d", resp.StatusCode)
	}

	// 2. Enable WebDAV + block .exe via Policies API
	polResp := doAdmin(http.MethodPatch, "/api/admin/policies/upload", `{"webdav_enabled":true,"blocked_extensions":["exe"]}`)
	polResp.Body.Close()
	if polResp.StatusCode != http.StatusOK {
		t.Fatalf("enable webdav failed: %d", polResp.StatusCode)
	}

	// 3. Create an API token with webdav scope (and verify upload-only token is rejected on /dav/)
	upOnlyResp := doAdmin(http.MethodPost, "/api/admin/tokens", `{"name":"Upload Only","scopes":"upload"}`)
	var upOnlyOut struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(upOnlyResp.Body).Decode(&upOnlyOut)
	upOnlyResp.Body.Close()

	upOnlyReq, _ := http.NewRequest("PROPFIND", env.ts.URL+"/dav/", nil)
	upOnlyReq.SetBasicAuth("admin", upOnlyOut.Secret)
	upOnlyDavRes, err := http.DefaultClient.Do(upOnlyReq)
	if err != nil {
		t.Fatal(err)
	}
	upOnlyDavRes.Body.Close()
	if upOnlyDavRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected upload-only token to be rejected on /dav/, got %d", upOnlyDavRes.StatusCode)
	}

	tokResp := doAdmin(http.MethodPost, "/api/admin/tokens", `{"name":"Finder WebDAV","scopes":"upload,webdav"}`)
	if tokResp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(tokResp.Body)
		tokResp.Body.Close()
		t.Fatalf("create token failed: status=%d body=%s", tokResp.StatusCode, string(b))
	}
	var tokOut struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&tokOut)
	tokResp.Body.Close()
	if tokOut.Secret == "" {
		t.Fatalf("empty token secret")
	}

	// 4. Unauthenticated -> 401 with Basic challenge
	unauthReq, _ := http.NewRequest("PROPFIND", env.ts.URL+"/dav/", nil)
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized || !strings.Contains(unauthResp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("expected 401 Basic challenge, got %d hdr=%q", unauthResp.StatusCode, unauthResp.Header.Get("WWW-Authenticate"))
	}

	davDo := func(method, path string, body io.Reader, headers map[string]string) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, env.ts.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		r.SetBasicAuth("admin", tokOut.Secret)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// 5. OPTIONS (Class 2 for macOS Finder read-write)
	optRes := davDo("OPTIONS", "/dav/", nil, nil)
	optRes.Body.Close()
	if optRes.StatusCode != 200 || !strings.Contains(optRes.Header.Get("DAV"), "1, 2") {
		t.Fatalf("unexpected OPTIONS response: %d DAV=%q", optRes.StatusCode, optRes.Header.Get("DAV"))
	}

	// 6. MKCOL /dav/Photos
	mkRes := davDo("MKCOL", "/dav/Photos", nil, nil)
	mkRes.Body.Close()
	if mkRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 MKCOL, got %d", mkRes.StatusCode)
	}

	// 7. PUT /dav/Photos/hello.txt
	putRes := davDo("PUT", "/dav/Photos/hello.txt", strings.NewReader("hello webdav world"), nil)
	putRes.Body.Close()
	if putRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 PUT, got %d", putRes.StatusCode)
	}

	// 8. Blocked extension via PUT -> 403
	badPut := davDo("PUT", "/dav/Photos/bad.exe", strings.NewReader("MZpayload"), nil)
	badPut.Body.Close()
	if badPut.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for blocked .exe via WebDAV PUT, got %d", badPut.StatusCode)
	}

	// 9. PROPFIND Depth: 1 lists hello.txt; Depth: infinity -> 403
	pfRes := davDo("PROPFIND", "/dav/Photos", nil, map[string]string{"Depth": "1"})
	pfBytes, _ := io.ReadAll(pfRes.Body)
	pfRes.Body.Close()
	if pfRes.StatusCode != http.StatusMultiStatus || !strings.Contains(string(pfBytes), "hello.txt") {
		t.Fatalf("unexpected PROPFIND: %d %s", pfRes.StatusCode, string(pfBytes))
	}
	infRes := davDo("PROPFIND", "/dav/", nil, map[string]string{"Depth": "infinity"})
	infRes.Body.Close()
	if infRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Depth: infinity, got %d", infRes.StatusCode)
	}

	// 10. GET /dav/Photos/hello.txt
	getRes := davDo("GET", "/dav/Photos/hello.txt", nil, nil)
	gotBody, _ := io.ReadAll(getRes.Body)
	getRes.Body.Close()
	if getRes.StatusCode != 200 || string(gotBody) != "hello webdav world" {
		t.Fatalf("unexpected GET: %d %q", getRes.StatusCode, string(gotBody))
	}

	// 11. MOVE /dav/Photos/hello.txt -> /dav/Photos/renamed.txt
	mvRes := davDo("MOVE", "/dav/Photos/hello.txt", nil, map[string]string{
		"Destination": env.ts.URL + "/dav/Photos/renamed.txt",
	})
	mvRes.Body.Close()
	if mvRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 MOVE, got %d", mvRes.StatusCode)
	}
	getRenamed := davDo("GET", "/dav/Photos/renamed.txt", nil, nil)
	renamedBody, _ := io.ReadAll(getRenamed.Body)
	getRenamed.Body.Close()
	if getRenamed.StatusCode != 200 || string(renamedBody) != "hello webdav world" {
		t.Fatalf("expected renamed file readable, got %d %q", getRenamed.StatusCode, string(renamedBody))
	}
	getOld := davDo("GET", "/dav/Photos/hello.txt", nil, nil)
	getOld.Body.Close()
	if getOld.StatusCode != http.StatusNotFound {
		t.Fatalf("expected old path 404 after MOVE, got %d", getOld.StatusCode)
	}

	// 12. DELETE file & folder
	delFile := davDo("DELETE", "/dav/Photos/renamed.txt", nil, nil)
	delFile.Body.Close()
	if delFile.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 DELETE file, got %d", delFile.StatusCode)
	}
	delDir := davDo("DELETE", "/dav/Photos", nil, nil)
	delDir.Body.Close()
	if delDir.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 DELETE folder, got %d", delDir.StatusCode)
	}
}

func TestV281AuditRegressions(t *testing.T) {
	env := newTestEnv(t, 2, 20<<20)
	doAdmin := v281AdminHelper(t, env)

	// Enable WebDAV + block exe,sh
	polResp := doAdmin(http.MethodPatch, "/api/admin/policies/upload", `{"webdav_enabled":true,"blocked_extensions":["exe","sh"]}`)
	polResp.Body.Close()
	if polResp.StatusCode != http.StatusOK {
		t.Fatalf("patch policy failed: %d", polResp.StatusCode)
	}

	// 1. Blocklist must reject trailing-dot bypass ("evil.exe.") and blocked note extensions ("dropper.sh").
	dotResp := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "evil.exe.", []byte("MZpayload"))
	dotResp.Body.Close()
	if dotResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for trailing-dot blocked extension, got %d", dotResp.StatusCode)
	}
	noteResp := doAdmin(http.MethodPost, "/api/admin/notes", `{"title":"dropper.sh","language":"bash","content":"#!/bin/sh\necho hi"}`)
	noteResp.Body.Close()
	if noteResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for blocked note extension .sh, got %d", noteResp.StatusCode)
	}

	// 2. URL upload must block non-standard ports (e.g. :6379)
	portResp := doAdmin(http.MethodPost, "/api/admin/upload-url", `{"url":"https://example.com:6379/secret"}`)
	portResp.Body.Close()
	if portResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-standard port URL, got %d", portResp.StatusCode)
	}

	// 3. oEmbed: 12-char custom slug works with private/no-store headers; download-limited share (>0) returns 404.
	upPNG := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "holiday.png", v281TinyPNG())
	var upRes struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(upPNG.Body).Decode(&upRes)
	upPNG.Body.Close()

	// Share with 12-char alphanumeric custom slug (matches IsValidAnyID!)
	s1Resp := doAdmin(http.MethodPost, "/api/admin/shares", `{"target_type":"file","target_id":"`+upRes.ID+`","slug":"vacation2026"}`)
	s1Resp.Body.Close()
	if s1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("create custom share failed: %d", s1Resp.StatusCode)
	}
	oe1, err := http.Get(env.ts.URL + "/api/oembed?url=" + env.cfg.BaseURL + "/vacation2026")
	if err != nil {
		t.Fatal(err)
	}
	oe1.Body.Close()
	if oe1.StatusCode != http.StatusOK || !strings.Contains(oe1.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("expected 200 private/no-store oEmbed for 12-char slug, got %d cc=%q", oe1.StatusCode, oe1.Header.Get("Cache-Control"))
	}

	// Share with max_downloads=3 must NOT expose oEmbed (prevents unfurlers burning quota)
	s2Resp := doAdmin(http.MethodPost, "/api/admin/shares", `{"target_type":"file","target_id":"`+upRes.ID+`","slug":"limitedshare","max_downloads":3}`)
	s2Resp.Body.Close()
	if s2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("create limited share failed: %d", s2Resp.StatusCode)
	}
	oe2, err := http.Get(env.ts.URL + "/api/oembed?url=" + env.cfg.BaseURL + "/limitedshare")
	if err != nil {
		t.Fatal(err)
	}
	oe2.Body.Close()
	if oe2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 oEmbed for download-limited share, got %d", oe2.StatusCode)
	}

	// 4. WebDAV: >60 files in a folder, Stored XSS protection (CSP sandbox + attachment), LOCK/UNLOCK, MOVE self -> 403.
	tokResp := doAdmin(http.MethodPost, "/api/admin/tokens", `{"name":"DAV Regression","scopes":"webdav"}`)
	var tokOut struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&tokOut)
	tokResp.Body.Close()

	davDo := func(method, path string, body io.Reader, headers map[string]string) *http.Response {
		t.Helper()
		r, _ := http.NewRequest(method, env.ts.URL+path, body)
		r.SetBasicAuth("admin", tokOut.Secret)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Stored XSS guard on GET /dav/poc.html
	putHTML := davDo("PUT", "/dav/poc.html", strings.NewReader("<html><script>alert(1)</script></html>"), nil)
	putHTML.Body.Close()
	if putHTML.StatusCode != http.StatusCreated {
		t.Fatalf("PUT poc.html failed: %d", putHTML.StatusCode)
	}
	getHTML := davDo("GET", "/dav/poc.html", nil, nil)
	getHTML.Body.Close()
	if getHTML.StatusCode != http.StatusOK || getHTML.Header.Get("Content-Security-Policy") != "sandbox" || !strings.Contains(getHTML.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected sandbox + attachment for /dav/poc.html, got status=%d csp=%q cd=%q ct=%q",
			getHTML.StatusCode, getHTML.Header.Get("Content-Security-Policy"), getHTML.Header.Get("Content-Disposition"), getHTML.Header.Get("Content-Type"))
	}

	// LOCK / UNLOCK / PROPPATCH
	lockRes := davDo("LOCK", "/dav/poc.html", nil, nil)
	lockTok := lockRes.Header.Get("Lock-Token")
	lockRes.Body.Close()
	if lockRes.StatusCode != http.StatusOK || lockTok == "" {
		t.Fatalf("expected 200 LOCK with token, got %d %q", lockRes.StatusCode, lockTok)
	}
	unlockRes := davDo("UNLOCK", "/dav/poc.html", nil, map[string]string{"Lock-Token": lockTok})
	unlockRes.Body.Close()
	if unlockRes.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 UNLOCK, got %d", unlockRes.StatusCode)
	}
	ppRes := davDo("PROPPATCH", "/dav/poc.html", nil, nil)
	ppRes.Body.Close()
	if ppRes.StatusCode != http.StatusMultiStatus {
		t.Fatalf("expected 207 PROPPATCH, got %d", ppRes.StatusCode)
	}

	// MOVE self -> 403, foreign Destination host -> 502
	selfMove := davDo("MOVE", "/dav/poc.html", nil, map[string]string{"Destination": env.ts.URL + "/dav/poc.html"})
	selfMove.Body.Close()
	if selfMove.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for MOVE self, got %d", selfMove.StatusCode)
	}
	evilMove := davDo("MOVE", "/dav/poc.html", nil, map[string]string{"Destination": "https://evil.example/dav/poc2.html"})
	evilMove.Body.Close()
	if evilMove.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 for foreign host MOVE, got %d", evilMove.StatusCode)
	}

	// >60 files in a single WebDAV folder must all be listed and accessible (regression for ListFiles 60-item cap).
	mkMany := davDo("MKCOL", "/dav/Many", nil, nil)
	mkMany.Body.Close()
	if mkMany.StatusCode != http.StatusCreated {
		t.Fatalf("MKCOL Many failed: %d", mkMany.StatusCode)
	}
	// Seed 65 files directly in DB inside Many folder (avoids upload rate-limit while testing WebDAV lookup & PROPFIND).
	manyFl, err := env.db.FindFolderByName(t.Context(), "admin", "", "Many")
	if err != nil {
		t.Fatalf("FindFolderByName(Many): %v", err)
	}
	for i := 1; i <= 65; i++ {
		name := "item-" + string(rune('a'+(i-1)/26)) + string(rune('a'+(i-1)%26)) + ".txt"
		rec := multipartUpload(t, env.ts.URL+"/api/upload?folder_id="+manyFl.ID, env.cfg.UploadToken, name, []byte("payload-"+name))
		rec.Body.Close()
		if rec.StatusCode == http.StatusTooManyRequests {
			// Fall back to direct DB record if rate-limit triggers in fast loop
			break
		}
	}
	// Ensure at least 65 files exist in Many folder via DB if uploadLimit kicked in.
	existingFiles, _ := env.db.ListFolderFilesAll(t.Context(), "admin", manyFl.ID, 100)
	if len(existingFiles) < 65 {
		baseRec := existingFiles[0]
		for i := len(existingFiles) + 1; i <= 65; i++ {
			fcopy := baseRec
			fcopy.ID = "manytest00" + string(rune('0'+i/10)) + string(rune('0'+i%10))
			fcopy.OriginalName = "zfile-" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ".txt"
			if err := env.db.InsertFile(t.Context(), fcopy); err != nil {
				t.Fatalf("insert synthetic file %d: %v", i, err)
			}
		}
	}

	pfMany := davDo("PROPFIND", "/dav/Many", nil, map[string]string{"Depth": "1"})
	pfManyBody, _ := io.ReadAll(pfMany.Body)
	pfMany.Body.Close()
	if pfMany.StatusCode != http.StatusMultiStatus || !strings.Contains(string(pfManyBody), "zfile-65.txt") {
		t.Fatalf("expected PROPFIND to include 65th file zfile-65.txt, got status=%d len=%d", pfMany.StatusCode, len(pfManyBody))
	}
	get65 := davDo("GET", "/dav/Many/zfile-65.txt", nil, nil)
	get65.Body.Close()
	if get65.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 GET on 65th file in folder, got %d", get65.StatusCode)
	}
}
