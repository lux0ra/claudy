package server_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestV280UploadPolicyBlocklistAndOEmbedPrivacy(t *testing.T) {
	env := newTestEnv(t, 2, 10<<20)

	// Log in as admin to get session cookies + CSRF token.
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

	doAdmin := func(method, path, body string) *http.Response {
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

	// 1. Enable extension blocklist (.exe, .apk) and EXIF stripping.
	polResp := doAdmin(http.MethodPatch, "/api/admin/policies/upload", `{"blocked_extensions":["exe","APK"],"strip_exif":true}`)
	polBody, _ := io.ReadAll(polResp.Body)
	_ = polResp.Body.Close()
	if polResp.StatusCode != http.StatusOK {
		t.Fatalf("update upload policy failed: %d %s", polResp.StatusCode, string(polBody))
	}

	// 2. Uploading a blocked .exe must be rejected with 400 + code=extension_blocked.
	upResp := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "trojan.exe", []byte("MZfake-pe-binary"))
	upBody, _ := io.ReadAll(upResp.Body)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(upBody), `"extension_blocked"`) {
		t.Fatalf("expected 400 extension_blocked for .exe, got %d %s", upResp.StatusCode, string(upBody))
	}

	// 3. Uploading a valid .png succeeds, and cannot be renamed to .exe.
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)))
	okResp := multipartUpload(t, env.ts.URL+"/api/upload", env.cfg.UploadToken, "clean.png", pngBuf.Bytes())
	okBody, _ := io.ReadAll(okResp.Body)
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for clean.png, got %d %s", okResp.StatusCode, string(okBody))
	}
	var upResult struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(okBody, &upResult)

	renResp := doAdmin(http.MethodPatch, "/api/admin/files/"+upResult.ID, `{"original_name":"bypass.exe"}`)
	renBody, _ := io.ReadAll(renResp.Body)
	_ = renResp.Body.Close()
	if renResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(renBody), `"extension_blocked"`) {
		t.Fatalf("expected rename to .exe to be blocked, got %d %s", renResp.StatusCode, string(renBody))
	}

	// 4. Public viewer page includes rich OG + oEmbed discovery link, and /api/oembed returns photo metadata.
	vResp, err := http.Get(env.ts.URL + "/" + upResult.ID)
	if err != nil || vResp.StatusCode != http.StatusOK {
		t.Fatalf("viewer page failed: err=%v status=%v", err, vResp)
	}
	vBody, _ := io.ReadAll(vResp.Body)
	_ = vResp.Body.Close()
	if !strings.Contains(string(vBody), `application/json+oembed`) || !strings.Contains(string(vBody), `og:image`) {
		t.Fatalf("expected rich OG + oEmbed tags, got: %s", string(vBody))
	}

	oeURL := env.ts.URL + "/api/oembed?url=" + url.QueryEscape(env.cfg.BaseURL+"/"+upResult.ID)
	oeResp, err := http.Get(oeURL)
	if err != nil {
		t.Fatal(err)
	}
	oeBody, _ := io.ReadAll(oeResp.Body)
	_ = oeResp.Body.Close()
	if oeResp.StatusCode != http.StatusOK || !strings.Contains(string(oeBody), `"type":"photo"`) {
		t.Fatalf("expected 200 photo oEmbed, got %d %s", oeResp.StatusCode, string(oeBody))
	}

	// 5. Private file must return 404 from /api/oembed.
	privResp := doAdmin(http.MethodPatch, "/api/admin/files/"+upResult.ID, `{"visibility":"private"}`)
	_ = privResp.Body.Close()
	if privResp.StatusCode != http.StatusOK {
		t.Fatalf("set private failed: %d", privResp.StatusCode)
	}
	oePrivResp, err := http.Get(oeURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = oePrivResp.Body.Close()
	if oePrivResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from oEmbed for private file, got %d", oePrivResp.StatusCode)
	}

	// 6. Passkey status endpoint responds cleanly.
	pkResp, err := http.Get(env.ts.URL + "/api/auth/passkey/status")
	if err != nil {
		t.Fatal(err)
	}
	pkBody, _ := io.ReadAll(pkResp.Body)
	_ = pkResp.Body.Close()
	if pkResp.StatusCode != http.StatusOK || !strings.Contains(string(pkBody), `"available":true`) {
		t.Fatalf("unexpected passkey status: %d %s", pkResp.StatusCode, string(pkBody))
	}
}
