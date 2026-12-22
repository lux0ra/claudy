package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/cleaner"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

func integrityServer(t *testing.T, payload string) (*Server, db.FileRecord, *atomic.Int32) {
	t.Helper()
	root := t.TempDir()
	d, e := db.Open(root + "/file.db")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { d.Close() })
	l, e := storage.NewLocalStorage(root+"/store", 4, 0)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	deletes := new(atomic.Int32)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			deletes.Add(1)
			return
		}
		if r.URL.Query().Has("list-type") {
			io.WriteString(w, "<ListBucketResult><Contents><Key>A11111111111.txt</Key><Size>4</Size></Contents></ListBucketResult>")
			return
		}
		io.WriteString(w, payload)
	}))
	t.Cleanup(mock.Close)
	b, e := storage.NewS3Storage(storage.S3Config{Endpoint: mock.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1", ScreenshotsBucket: "shared"})
	if e != nil {
		t.Fatal(e)
	}
	c := cleaner.New(d, l, b, 0, time.Hour, slog.Default())
	s := New(Dependencies{DB: d, Local: l, OCI: b, Cleaner: c, Logger: slog.Default()})
	f := db.FileRecord{ID: "A11111111111", Filename: "A11111111111.txt", Bucket: "files", Size: 4, StorageType: "oci", StoragePath: "files/A11111111111.txt", Ext: "txt", UploadedAt: time.Now(), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abcd")))}
	return s, f, deletes
}

func TestR1MoveIntegrity(t *testing.T) {
	for _, payload := range []string{"abcdef", "ab", "abce", "abcd"} {
		t.Run(payload, func(t *testing.T) {
			s, f, deletes := integrityServer(t, payload)
			if e := s.db.InsertFile(t.Context(), f); e != nil {
				t.Fatal(e)
			}
			r := httptest.NewRequest("POST", "/", strings.NewReader(`{"target":"local"}`))
			r.SetPathValue("id", f.ID)
			w := httptest.NewRecorder()
			s.handleAdminMoveFile(w, r)
			p, _ := s.local.SafePath("files", f.Filename)
			data, e := os.ReadFile(p)
			row, err := s.db.GetByID(t.Context(), f.ID)
			if err != nil {
				t.Fatal(err)
			}
			if payload == "abcd" {
				if w.Code != 200 || string(data) != payload || row.StorageType != "local" || deletes.Load() != 1 {
					t.Fatal("valid move failed")
				}
				return
			}
			if w.Code != 502 || !os.IsNotExist(e) || row.StorageType != "oci" || deletes.Load() != 0 {
				t.Fatalf("HTTP %d, target=%q, source deletes=%d", w.Code, data, deletes.Load())
			}
		})
	}
}

func TestR2PendingAliases(t *testing.T) {
	s, f, _ := integrityServer(t, "abcd")
	ctx := t.Context()
	if e := s.db.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.db.RemoveRecord(ctx, f.ID, false); e != nil {
		t.Fatal(e)
	}
	for _, bucket := range []string{"screenshots", "videos", "files"} {
		w := httptest.NewRecorder()
		s.serveLegacyBucket(w, httptest.NewRequest("GET", "/", nil), bucket, f.Filename)
		if w.Code != 404 {
			t.Errorf("%s returned %d", bucket, w.Code)
		}
	}
	if n, e := s.cleaner.SyncExistingFiles(ctx); e != nil || n != 0 {
		t.Fatalf("reimported %d: %v", n, e)
	}
}

func TestR2SharedReference(t *testing.T) {
	s, f, _ := integrityServer(t, "abcd")
	ctx := t.Context()
	if e := s.db.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	other := f
	other.ID = "B11111111111"
	other.Bucket = "screenshots"
	other.StoragePath = "screenshots/" + f.Filename
	if e := s.db.InsertFile(ctx, other); e != nil {
		t.Fatal(e)
	}
	if _, unused, e := s.db.RemoveRecord(ctx, f.ID, false); e != nil || unused {
		t.Fatalf("shared object released: %v %v", unused, e)
	}
}

func TestR5PendingQuota(t *testing.T) {
	s, f, _ := integrityServer(t, "abcd")
	ctx := t.Context()
	f.StorageType = "local"
	if _, e := s.local.Put(ctx, "files", f.Filename, strings.NewReader("abcd"), 4, ""); e != nil {
		t.Fatal(e)
	}
	if e := s.db.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.db.RemoveRecord(ctx, f.ID, false); e != nil {
		t.Fatal(e)
	}
	if e := s.checkReservation(ctx, 1); e == nil {
		t.Fatal("pending bytes excluded from quota")
	}
	if e := cleaner.DeletePhysical(ctx, s.db, s.local, nil, f); e != nil {
		t.Fatal(e)
	}
	if e := s.checkReservation(ctx, 4); e != nil {
		t.Fatal(e)
	}
}

func TestR1VerifyCloudReadback(t *testing.T) {
	for _, payload := range []string{"abcd", "abce", "abcde"} {
		t.Run(payload, func(t *testing.T) {
			s, f, _ := integrityServer(t, payload)
			f.StorageType = "local"
			f.SHA256 = "" // legacy record
			ctx := t.Context()
			if _, e := s.local.Put(ctx, f.Bucket, f.Filename, strings.NewReader("abcd"), 4, ""); e != nil {
				t.Fatal(e)
			}
			if e := s.db.InsertFile(ctx, f); e != nil {
				t.Fatal(e)
			}
			r := httptest.NewRequest("POST", "/", strings.NewReader(`{"target":"oci"}`))
			r.SetPathValue("id", f.ID)
			w := httptest.NewRecorder()
			s.handleAdminMoveFile(w, r)
			row, e := s.db.GetByID(ctx, f.ID)
			if e != nil {
				t.Fatal(e)
			}
			p, _ := s.local.SafePath(f.Bucket, f.Filename)
			data, e := os.ReadFile(p)
			if payload == "abcd" {
				if w.Code != 200 || row.StorageType != "oci" || !os.IsNotExist(e) {
					t.Fatal("valid move did not complete")
				}
				return
			}
			if w.Code != 502 || row.StorageType != "local" || string(data) != "abcd" {
				t.Fatalf("invalid readback: HTTP %d storage %s source %q", w.Code, row.StorageType, data)
			}
		})
	}
}

func TestR2LastAliasReleasesBlob(t *testing.T) {
	s, f, _ := integrityServer(t, "abcd")
	ctx := t.Context()
	other := f
	other.ID = "B11111111111"
	other.Bucket = "screenshots"
	other.StoragePath = "screenshots/" + f.Filename
	for _, rec := range []db.FileRecord{f, other} {
		if e := s.db.InsertFile(ctx, rec); e != nil {
			t.Fatal(e)
		}
	}
	for _, rec := range []db.FileRecord{other, f} {
		if _, _, e := s.db.RemoveRecord(ctx, rec.ID, false); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := s.db.FindBlob(ctx, f.SHA256, f.StorageType); e != db.ErrNotFound {
		t.Fatal("deleted object still available to deduplication through alias")
	}
}

type stalledDelete struct {
	storage.ObjectBackend
	started, resume chan struct{}
}

func (b stalledDelete) Delete(ctx context.Context, bucket, name string) error {
	if name == "A11111111111.txt" {
		close(b.started)
		select {
		case <-b.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
func TestR6IndependentDeletes(t *testing.T) {
	s, a, _ := integrityServer(t, "abcd")
	b := a
	b.ID = "B11111111111"
	b.Filename = b.ID + ".txt"
	b.StoragePath = "files/" + b.Filename
	b.SHA256 = "different"
	mock := stalledDelete{s.getObject(), make(chan struct{}), make(chan struct{})}
	s.setObject(mock)
	for _, f := range []db.FileRecord{a, b} {
		if e := s.db.InsertFile(t.Context(), f); e != nil {
			t.Fatal(e)
		}
	}
	remove := func(f db.FileRecord) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, _, err := s.deleteFileRecordAndBlob(httptest.NewRequest("DELETE", "/", nil), f)
			done <- err
		}()
		return done
	}
	first := remove(a)
	select {
	case <-mock.started:
	case <-time.After(time.Second):
		t.Fatal("DELETE not started")
	}
	second := remove(b)
	select {
	case e := <-second:
		if e != nil {
			t.Error(e)
		}
	case <-time.After(time.Second):
		t.Error("unrelated object blocked")
		close(mock.resume)
		<-second
		<-first
		return
	}
	close(mock.resume)
	if e := <-first; e != nil {
		t.Fatal(e)
	}
}
func TestR7IncompleteZip(t *testing.T) {
	s, f, _ := integrityServer(t, "ab")
	if e := s.db.InsertFile(t.Context(), f); e != nil {
		t.Fatal(e)
	}
	for _, ids := range []string{`"A11111111111","B11111111111"`, `"A11111111111"`} {
		w := httptest.NewRecorder()
		s.handleAdminZipFiles(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"ids":[`+ids+`]}`)))
		if w.Code < 400 || w.Header().Get("Content-Disposition") != "" {
			t.Error("partial ZIP returned as success", ids)
		}
	}
}
func TestZipGeneratedCollision(t *testing.T) {
	used := map[string]int{}
	for _, name := range []string{"a.txt", "a (1).txt", "a.txt"} {
		if got := uniqueZipName(name, used); name == "a.txt" && got == "a (1).txt" {
			t.Fatal("duplicate archive name")
		}
	}
}

type shortZIP struct{ storage.ObjectBackend }

func (b shortZIP) Head(context.Context, string, string) (storage.ObjectMeta, error) {
	return storage.ObjectMeta{Size: 4}, nil
}
func TestR7AbortAfterHeaders(t *testing.T) {
	s, f, _ := integrityServer(t, "ab")
	s.setObject(shortZIP{s.getObject()})
	if e := s.db.InsertFile(t.Context(), f); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Fatal("short ZIP stream was finalized")
		}
	}()
	s.handleAdminZipFiles(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"ids":["A11111111111"]}`)))
}

type listingBackend struct{ storage.ObjectBackend }

func (b listingBackend) Destination(bucket string) string { return bucket }
func (b listingBackend) ListPages(ctx context.Context, bucket string, fn func([]storage.OCIObjectInfo) error) error {
	items, err := b.ListAll(ctx, bucket)
	if err != nil {
		return err
	}
	if len(items) > 0 {
		return fn(items)
	}
	return nil
}
func (b listingBackend) ListAll(ctx context.Context, bucket string) ([]storage.OCIObjectInfo, error) {
	if bucket == "videos" {
		return nil, io.ErrUnexpectedEOF
	}
	if bucket == "files" {
		return []storage.OCIObjectInfo{{Name: "B11111111111.txt", Size: 4, LastModified: time.Now()}}, nil
	}
	return nil, nil
}
func (b listingBackend) Head(context.Context, string, string) (storage.ObjectMeta, error) {
	return storage.ObjectMeta{Size: 4}, nil
}
func TestImportSeparateFilesAndListError(t *testing.T) {
	s, _, _ := integrityServer(t, "abcd")
	s.setObject(listingBackend{s.getObject()})
	n, e := s.cleaner.SyncExistingFiles(t.Context())
	if n != 1 || e == nil {
		t.Fatalf("added=%d err=%v", n, e)
	}
}

type unavailableZIP struct{ shortZIP }

func (b unavailableZIP) Get(context.Context, string, string, storage.GetOptions) (*storage.ObjectResult, error) {
	return nil, io.ErrUnexpectedEOF
}
func TestR7FirstGetFailure(t *testing.T) {
	s, f, _ := integrityServer(t, "abcd")
	s.setObject(unavailableZIP{shortZIP{s.getObject()}})
	if e := s.db.InsertFile(t.Context(), f); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	s.handleAdminZipFiles(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"ids":["A11111111111"]}`)))
	if w.Code != 502 || w.Header().Get("Content-Disposition") != "" {
		t.Fatal("did not return JSON error")
	}
}

func TestExactTokenScopeAndRevocation(t *testing.T) {
	s, _, _ := integrityServer(t, "")
	s.auth = auth.NewManager("", "", make([]byte, 32), false)
	for scope, want := range map[string]bool{"read,upload": true, "admin": true, "no-upload": false, "administrator": false} {
		token := db.APIToken{ID: scope, Scopes: scope, TokenHash: auth.HashToken(scope), CreatedAt: time.Now()}
		if e := s.db.CreateAPIToken(t.Context(), token); e != nil {
			t.Fatal(e)
		}
		if s.checkUploadAuth(t.Context(), scope) != want {
			t.Error("scope", scope)
		}
		if e := s.db.RevokeAPIToken(t.Context(), token.ID); e != nil {
			t.Fatal(e)
		}
		if s.checkUploadAuth(t.Context(), scope) {
			t.Error("revoked", scope)
		}
	}
}
