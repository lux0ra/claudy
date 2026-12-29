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

	// 3. Create an API token for WebDAV Basic Auth
	tokResp := doAdmin(http.MethodPost, "/api/admin/tokens", `{"name":"Finder WebDAV","scopes":"upload"}`)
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

	// 5. OPTIONS
	optRes := davDo("OPTIONS", "/dav/", nil, nil)
	optRes.Body.Close()
	if optRes.StatusCode != 200 || optRes.Header.Get("DAV") != "1" {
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
