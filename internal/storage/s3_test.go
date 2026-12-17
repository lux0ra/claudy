package storage_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"macshot-go/internal/storage"
)

type mockS3Object struct {
	data        []byte
	contentType string
	etag        string
}

type mockS3Server struct {
	mu      sync.Mutex
	buckets map[string]map[string]mockS3Object
	uploads map[string]map[int][]byte
	ts      *httptest.Server
}

func newMockS3Server() *mockS3Server {
	m := &mockS3Server{
		buckets: map[string]map[string]mockS3Object{
			"screenshots": {},
			"videos":      {},
		},
		uploads: map[string]map[int][]byte{},
	}
	m.ts = httptest.NewServer(http.HandlerFunc(m.serve))
	return m
}

func (m *mockS3Server) close() { m.ts.Close() }

func (m *mockS3Server) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		http.Error(w, "missing sigv4", http.StatusForbidden)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	if trimmed == "" {
		// ListBuckets
		m.mu.Lock()
		var buf strings.Builder
		buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult><Buckets>`)
		for b := range m.buckets {
			fmt.Fprintf(&buf, `<Bucket><Name>%s</Name></Bucket>`, b)
		}
		buf.WriteString(`</Buckets></ListAllMyBucketsResult>`)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, buf.String())
		return
	}

	bucket, key, _ := strings.Cut(trimmed, "/")
	q := r.URL.Query()

	m.mu.Lock()
	bMap, ok := m.buckets[bucket]
	if !ok {
		bMap = map[string]mockS3Object{}
		m.buckets[bucket] = bMap
	}
	m.mu.Unlock()

	if key == "" && q.Get("list-type") == "2" {
		m.mu.Lock()
		var buf strings.Builder
		buf.WriteString(`<ListBucketResult><IsTruncated>false</IsTruncated>`)
		for k, obj := range bMap {
			fmt.Fprintf(&buf, `<Contents><Key>%s</Key><Size>%d</Size><ETag>%s</ETag></Contents>`, k, len(obj.data), obj.etag)
		}
		buf.WriteString(`</ListBucketResult>`)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, buf.String())
		return
	}

	// Multipart initiation
	if r.Method == http.MethodPost && q.Has("uploads") {
		uid := "up-1"
		m.mu.Lock()
		m.uploads[uid] = map[int][]byte{}
		m.mu.Unlock()
		_, _ = fmt.Fprintf(w, `<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, uid)
		return
	}

	// Multipart complete
	if r.Method == http.MethodPost && q.Get("uploadId") != "" {
		uid := q.Get("uploadId")
		rawXML, _ := io.ReadAll(r.Body)
		var comp struct {
			Parts []struct {
				PartNumber int    `xml:"PartNumber"`
				ETag       string `xml:"ETag"`
			} `xml:"Part"`
		}
		_ = xml.Unmarshal(rawXML, &comp)
		m.mu.Lock()
		parts := m.uploads[uid]
		var full bytes.Buffer
		for _, p := range comp.Parts {
			full.Write(parts[p.PartNumber])
		}
		delete(m.uploads, uid)
		data := full.Bytes()
		etag := fmt.Sprintf(`"mp-%d"`, len(data))
		m.buckets[bucket][key] = mockS3Object{data: data, contentType: "application/octet-stream", etag: etag}
		m.mu.Unlock()
		w.Header().Set("ETag", etag)
		_, _ = fmt.Fprintf(w, `<CompleteMultipartUploadResult><ETag>%s</ETag></CompleteMultipartUploadResult>`, etag)
		return
	}

	switch r.Method {
	case http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		if uid := q.Get("uploadId"); uid != "" {
			pn, _ := strconv.Atoi(q.Get("partNumber"))
			m.mu.Lock()
			if m.uploads[uid] == nil {
				m.uploads[uid] = map[int][]byte{}
			}
			m.uploads[uid][pn] = data
			m.mu.Unlock()
			w.Header().Set("ETag", fmt.Sprintf(`"p%d"`, pn))
			return
		}
		etag := fmt.Sprintf(`"e-%d"`, len(data))
		ct := r.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/octet-stream"
		}
		m.mu.Lock()
		bMap[key] = mockS3Object{data: data, contentType: ct, etag: etag}
		m.mu.Unlock()
		w.Header().Set("ETag", etag)
	case http.MethodHead:
		m.mu.Lock()
		obj, exists := bMap[key]
		m.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.Header().Set("Content-Type", obj.contentType)
		w.Header().Set("ETag", obj.etag)
	case http.MethodGet:
		m.mu.Lock()
		obj, exists := bMap[key]
		m.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, obj.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", obj.etag)
		w.Header().Set("Content-Type", obj.contentType)
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			spec := strings.TrimPrefix(rng, "bytes=")
			sStr, eStr, _ := strings.Cut(spec, "-")
			start, _ := strconv.Atoi(sStr)
			end := len(obj.data) - 1
			if eStr != "" {
				if v, err := strconv.Atoi(eStr); err == nil && v < end {
					end = v
				}
			}
			if start < 0 || start >= len(obj.data) || end < start {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			slice := obj.data[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		_, _ = w.Write(obj.data)
	case http.MethodDelete:
		if uid := q.Get("uploadId"); uid != "" {
			m.mu.Lock()
			delete(m.uploads, uid)
			m.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		m.mu.Lock()
		delete(bMap, key)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestS3StorageOperationsAndSSRF(t *testing.T) {
	// Security: SSRF metadata endpoints rejected
	for _, bad := range []string{
		"http://169.254.169.254",
		"http://metadata.google.internal",
		"http://[fd00:ec2::254]:80",
	} {
		if _, err := storage.NewS3Storage(storage.S3Config{
			Endpoint:        bad,
			AccessKeyID:     "k",
			SecretAccessKey: "s",
		}); err == nil {
			t.Fatalf("expected SSRF rejection for %s", bad)
		}
	}

	mock := newMockS3Server()
	defer mock.close()

	s3, err := storage.NewS3Storage(storage.S3Config{
		ProviderPreset:    "custom",
		Endpoint:          mock.ts.URL,
		Region:            "us-east-1",
		AccessKeyID:       "testkey",
		SecretAccessKey:   "testsecret",
		ForcePathStyle:    true,
		ScreenshotsBucket: "screenshots",
		VideosBucket:      "videos",
	})
	if err != nil {
		t.Fatalf("NewS3Storage: %v", err)
	}

	ctx := context.Background()
	payload := []byte("hello-universal-s3-payload")
	meta, err := s3.Put(ctx, "screenshots", "abc123def456.txt", bytes.NewReader(payload), int64(len(payload)), "text/plain")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	hm, err := s3.Head(ctx, "screenshots", "abc123def456.txt")
	if err != nil || hm.Size != int64(len(payload)) {
		t.Fatalf("Head mismatch: meta=%+v err=%v", hm, err)
	}

	// If-None-Match -> 304
	if _, err := s3.Get(ctx, "screenshots", "abc123def456.txt", storage.GetOptions{IfNoneMatch: meta.ETag}); err != storage.ErrNotModified {
		t.Fatalf("expected ErrNotModified, got %v", err)
	}

	// Range GET
	rngRes, err := s3.Get(ctx, "screenshots", "abc123def456.txt", storage.GetOptions{Range: "bytes=0-4"})
	if err != nil {
		t.Fatalf("Range Get: %v", err)
	}
	part, _ := io.ReadAll(rngRes.Body)
	_ = rngRes.Body.Close()
	if string(part) != "hello" || rngRes.StatusCode != 206 {
		t.Fatalf("unexpected range response: status=%d body=%q", rngRes.StatusCode, string(part))
	}

	buckets, err := s3.ListBuckets(ctx)
	if err != nil || len(buckets) < 2 {
		t.Fatalf("ListBuckets: buckets=%+v err=%v", buckets, err)
	}

	probe := s3.TestBucketAccess(ctx, "screenshots")
	if !probe.OK || !probe.CanRead || !probe.CanWrite {
		t.Fatalf("TestBucketAccess failed: %+v", probe)
	}

	if err := s3.Delete(ctx, "screenshots", "abc123def456.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestLocalStorageRejectsSymlinks(t *testing.T) {
	tmp := t.TempDir()
	ls, err := storage.NewLocalStorage(filepath.Join(tmp, "files"), 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(tmp, "outside.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkName := "AbCdEf123456.txt"
	linkPath := filepath.Join(ls.BaseDir(), "files", linkName)
	if err := os.Symlink(secret, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := ls.SafePath("files", linkName); err == nil {
		t.Fatal("expected SafePath to reject symlink")
	}
}

func TestS3SecurityHardening(t *testing.T) {
	// Managed cloud preset must reject cleartext http://
	if _, err := storage.NewS3Storage(storage.S3Config{
		ProviderPreset:  "aws",
		Endpoint:        "http://s3.us-east-1.amazonaws.com",
		Region:          "us-east-1",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
	}); err == nil {
		t.Fatal("expected http:// to be rejected for aws preset")
	}

	// Trailing-dot metadata host & Alibaba IMDS must be rejected
	for _, ep := range []string{
		"https://metadata.google.internal.",
		"http://100.100.100.200",
		"http://instance-data",
	} {
		if _, err := storage.NewS3Storage(storage.S3Config{
			ProviderPreset:  "custom",
			Endpoint:        ep,
			Region:          "us-east-1",
			AccessKeyID:     "AKIA",
			SecretAccessKey: "SECRET",
		}); err == nil {
			t.Fatalf("expected metadata endpoint %q to be rejected", ep)
		}
	}

	// Object key traversal must be rejected before any network call
	srv := newMockS3Server()
	defer srv.close()
	s3, err := storage.NewS3Storage(storage.S3Config{
		ProviderPreset:  "custom",
		Endpoint:        srv.ts.URL,
		Region:          "us-east-1",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s3.Put(context.Background(), "screenshots", "../escape.txt", bytes.NewReader([]byte("x")), 1, "text/plain"); err == nil {
		t.Fatal("expected Put to reject key containing '..'")
	}
	if _, err := s3.Get(context.Background(), "screenshots", "bad\x00key", storage.GetOptions{}); err == nil {
		t.Fatal("expected Get to reject key containing NUL")
	}
}
