package storage

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestR4RejectStaleObject(t *testing.T) {
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("uploads"):
			io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>")
		case r.Method == "PUT":
			w.Header().Set("ETag", "part")
		case r.Method == "POST":
			io.WriteString(w, "<broken")
		case r.Method == "HEAD":
			w.Header().Set("Content-Length", "3")
			w.Header().Set("ETag", "old")
		}
	}))
	defer m.Close()
	b, e := NewS3Storage(S3Config{Endpoint: m.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	meta, e := b.putMultipart(t.Context(), "screenshots", "a.bin", strings.NewReader("new"), 3, "")
	if e == nil {
		t.Fatalf("accepted stale ETag %q", meta.ETag)
	}
}

func TestR4AmbiguousCompletion(t *testing.T) {
	for _, test := range []string{"match", "wrong-marker", "wrong-size", "missing-part-etag", "normal"} {
		t.Run(test, func(t *testing.T) {
			var marker atomic.Value
			m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Has("uploads"):
					value := r.Header.Get("X-Amz-Meta-Claudy-Upload")
					if value == "" || !strings.Contains(r.Header.Get("Authorization"), "x-amz-meta-claudy-upload") {
						t.Error("missing signed upload marker")
					}
					marker.Store(value)
					io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>")
				case r.Method == "PUT":
					if test != "missing-part-etag" {
						w.Header().Set("ETag", "part")
					}
				case r.Method == "POST":
					if r.Header.Get("If-None-Match") != "*" {
						t.Error("unconditional multipart publish")
					}
					if test == "normal" {
						io.WriteString(w, "<CompleteMultipartUploadResult><ETag>final</ETag></CompleteMultipartUploadResult>")
					} else {
						io.WriteString(w, "<broken")
					}
				case r.Method == "HEAD":
					if test == "normal" || test == "missing-part-etag" {
						t.Error("unexpected HEAD")
					}
					value := marker.Load().(string)
					if test == "wrong-marker" {
						value = "old"
					}
					w.Header().Set("X-Amz-Meta-Claudy-Upload", value)
					w.Header().Set("Content-Length", "3")
					if test == "wrong-size" {
						w.Header().Set("Content-Length", "4")
					}
					w.Header().Set("ETag", "final")
				}
			}))
			defer m.Close()
			b, e := NewS3Storage(S3Config{Endpoint: m.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1"})
			if e != nil {
				t.Fatal(e)
			}
			meta, e := b.putMultipart(t.Context(), "screenshots", "a.bin", strings.NewReader("new"), 3, "")
			if test == "match" || test == "normal" {
				if e != nil || meta.ETag != "final" {
					t.Fatalf("not verified: %v", e)
				}
			} else if e == nil {
				t.Fatal("unverified upload accepted")
			}
		})
	}
}

func TestR2ProviderAliases(t *testing.T) {
	o := &OCIStorage{region: "r", namespace: "ns", screenshotsBucket: "photos", videosBucket: "videos"}
	if o.Destination("files") != o.Destination("screenshots") || o.Destination("videos") == o.Destination("screenshots") {
		t.Fatal("incorrect OCI aliases")
	}
	b, e := NewS3Storage(S3Config{Endpoint: "https://example.org", ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1", ScreenshotsBucket: "photos", VideosBucket: "videos"})
	if e != nil {
		t.Fatal(e)
	}
	if b.Destination("files") != b.Destination("screenshots") || b.Destination("videos") == b.Destination("screenshots") || b.Destination("files") == o.Destination("files") {
		t.Fatal("incorrect S3 aliases")
	}
}

func TestConditionalPublish(t *testing.T) {
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == "*" {
			w.WriteHeader(412)
		}
	}))
	defer m.Close()
	b, e := NewS3Storage(S3Config{Endpoint: m.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.Put(t.Context(), "files", "A11111111111.txt", strings.NewReader("new"), 3, ""); e == nil {
		t.Fatal("overwrote existing object")
	}
}

func TestInvalidListings(t *testing.T) {
	var calls atomic.Int32
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("list-type") {
			io.WriteString(w, "<broken")
			return
		}
		if calls.Add(1) > 2 {
			t.Error("repeated pagination")
			w.WriteHeader(500)
			return
		}
		io.WriteString(w, "<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>same</NextContinuationToken></ListBucketResult>")
	}))
	defer m.Close()
	b, e := NewS3Storage(S3Config{Endpoint: m.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.ListBuckets(t.Context()); e == nil {
		t.Error("malformed listing accepted")
	}
	if _, e = b.ListAll(t.Context(), "screenshots"); e == nil {
		t.Error("invalid pagination accepted")
	}
}

func TestS3AddressPolicy(t *testing.T) {
	for _, test := range []struct {
		ip, preset, host string
		deny             bool
	}{
		{"127.0.0.1", "custom", "localhost", false},
		{"127.0.0.1", "custom", "example.org", true},
		{"10.0.0.3", "minio", "minio.lan", false},
		{"192.168.0.2", "custom", "192.168.0.2", false},
		{"10.0.0.3", "aws", "example.org", true},
		{"::ffff:169.254.169.254", "minio", "minio.lan", true},
		{"100.100.100.200", "minio", "minio.lan", true},
		{"64:ff9b::a9fe:a9fe", "custom", "example.org", true},
		{"168.63.129.16", "minio", "minio.lan", true},
		{"1.1.1.1", "oci", "objectstorage.example.org", false},
	} {
		if blockedS3IP(netip.MustParseAddr(test.ip), test.preset, test.host) != test.deny {
			t.Error(test)
		}
	}
}

func TestDownloadUsesProgressTimeout(t *testing.T) {
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "data") }))
	defer m.Close()
	b, e := NewS3Storage(S3Config{Endpoint: m.URL, ProviderPreset: "custom", AccessKeyID: "fixture", SecretAccessKey: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	b.client.Timeout = time.Nanosecond
	res, e := b.Get(t.Context(), "files", "A11111111111.txt", GetOptions{})
	if e != nil {
		t.Fatal(e)
	}
	body, ok := res.Body.(*downloadBody)
	if !ok {
		t.Fatal("missing progress timer")
	}
	if raw, e := io.ReadAll(body); e != nil || string(raw) != "data" || body.refresh.IsZero() {
		t.Fatal(e)
	}
	body.Close()
	if body.timer.Stop() {
		t.Fatal("leaked download timer")
	}
}
