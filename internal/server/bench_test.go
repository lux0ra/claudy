package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
)

func BenchmarkHealthEndpoint(b *testing.B) {
	env := newTestEnv(b, 2, 100<<20)
	h := env.ts.Config.Handler
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkCachedPNGServe(b *testing.B) {
	env := newTestEnv(b, 2, 100<<20)
	h := env.ts.Config.Handler

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "bench.png")
	_, _ = fw.Write(samplePNG)
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/upload", &body)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-Upload-Token", env.cfg.UploadToken)
	uw := httptest.NewRecorder()
	h.ServeHTTP(uw, upReq)
	if uw.Code != http.StatusOK {
		b.Fatalf("upload status=%d body=%s", uw.Code, uw.Body.String())
	}
	var upOut struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(uw.Body.Bytes(), &upOut)

	reqs := make([]*http.Request, 1024)
	for j := range reqs {
		r := httptest.NewRequest(http.MethodGet, "/"+upOut.ID+".png", nil)
		r.RemoteAddr = fmt.Sprintf("10.0.%d.%d:1234", (j>>8)&0xff, j&0xff)
		reqs[j] = r
	}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, reqs[i&1023])
		i++
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkAdminListFiles50(b *testing.B) {
	env := newTestEnv(b, 2, 100<<20)
	cookies, _ := loginAdmin(b, env)
	h := env.ts.Config.Handler
	ctx := context.Background()
	now := time.Now().UTC()

	for i := range 60 {
		id := fmt.Sprintf("benchID%05d", i)
		_ = env.db.InsertFile(ctx, db.FileRecord{
			ID:           id,
			Bucket:       "screenshots",
			Filename:     id + ".png",
			Ext:          "png",
			Kind:         "image",
			OriginalName: fmt.Sprintf("shot-%02d.png", i),
			MIMEType:     "image/png",
			Size:         int64(len(samplePNG) + i),
			UploadedAt:   now.Add(-time.Duration(i) * time.Minute),
			StorageType:  "local",
			StoragePath:  "screenshots/" + id + ".png",
			Pinned:       i%10 == 0,
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/api/admin/files?limit=50", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkAdminAnalytics(b *testing.B) {
	env := newTestEnv(b, 2, 100<<20)
	cookies, _ := loginAdmin(b, env)
	h := env.ts.Config.Handler
	ctx := context.Background()
	now := time.Now().UTC()

	for i := range 50 {
		id := fmt.Sprintf("anaID%07d", i)
		_ = env.db.InsertFile(ctx, db.FileRecord{
			ID:           id,
			Bucket:       "screenshots",
			Filename:     id + ".png",
			Ext:          "png",
			Kind:         "image",
			OriginalName: fmt.Sprintf("ana-%02d.png", i),
			MIMEType:     "image/png",
			Size:         4096 + int64(i*100),
			UploadedAt:   now.Add(-time.Duration(i) * time.Minute),
			StorageType:  "local",
			StoragePath:  "screenshots/" + id + ".png",
			Views:        int64(i * 3),
			Downloads:    int64(i * 2),
		})
	}
	baseTS := now.Truncate(time.Hour).Unix()
	for hIdx := range 24 {
		_ = env.db.FlushTraffic(ctx, db.TrafficBucket{
			BucketTS:  baseTS - int64(hIdx*3600),
			BytesIn:   1 << 20,
			BytesOut:  2 << 20,
			Uploads:   5,
			Downloads: 15,
			Views:     40,
		}, nil, nil)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/admin/analytics", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkUpload1MiB(b *testing.B) {
	env := newTestEnv(b, 4, 2<<30)
	h := env.ts.Config.Handler

	payload := bytes.Repeat([]byte("claudy-stream-1mib-"), (1<<20)/19+1)[:1<<20]
	var tmpl bytes.Buffer
	mw := multipart.NewWriter(&tmpl)
	fw, _ := mw.CreateFormFile("file", "payload.bin")
	_, _ = fw.Write(payload)
	_ = mw.Close()
	raw := tmpl.Bytes()
	ct := mw.FormDataContentType()

	addrs := make([]string, 256)
	for j := range addrs {
		addrs[j] = fmt.Sprintf("10.1.%d.%d:1234", (j>>8)&0xff, j&0xff)
	}
	b.ReportAllocs()
	b.SetBytes(1 << 20)
	b.ResetTimer()
	i := 0
	for b.Loop() {
		buf := make([]byte, len(raw))
		copy(buf, raw)
		// Mutate a late byte inside file content so SHA-256 differs and disk commit runs
		idx := len(buf) - 128
		buf[idx] = byte(i)
		buf[idx+1] = byte(i >> 8)
		req := httptest.NewRequest(http.MethodPost, "/api/upload", bytes.NewReader(buf))
		req.RemoteAddr = addrs[i&255]
		i++
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Upload-Token", env.cfg.UploadToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			bodyBytes, _ := io.ReadAll(w.Body)
			b.Fatalf("upload failed status=%d body=%s", w.Code, string(bodyBytes))
		}
	}
}

func BenchmarkArgon2idVerify(b *testing.B) {
	hash, err := auth.HashPassword("super-secret-admin-pass")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !auth.VerifyPassword(hash, "super-secret-admin-pass") {
			b.Fatal("verify failed")
		}
	}
}
