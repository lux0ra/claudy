package cleaner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

type failingBackend struct {
	location string
	storage.ObjectBackend
	failed bool
	calls  int
}

func (b *failingBackend) Delete(context.Context, string, string) error {
	b.calls++
	if b.failed {
		return errors.New("offline")
	}
	return nil
}

func TestRetryAfterRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.sqlite")
	d, e := db.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	local, e := storage.NewLocalStorage(filepath.Join(dir, "storage"), 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer local.Close()
	ctx := t.Context()
	past := time.Now().Add(-time.Hour)
	f := db.FileRecord{ID: "A11111111111", StorageType: "oci", StoragePath: "files/A11111111111.txt", Bucket: "files", Filename: "A11111111111.txt", UploadedAt: past, ExpiresAt: &past}
	if e = d.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	b := &failingBackend{failed: true}
	New(d, local, b, 0, time.Minute, slog.Default()).cleanExpired(ctx)
	if !d.Pending(ctx, f.Bucket, f.Filename) || b.calls != 1 {
		t.Fatal("failed removal lost")
	}
	if e = d.Close(); e != nil {
		t.Fatal(e)
	}
	d, e = db.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	b.failed = false
	New(d, local, b, 0, time.Minute, slog.Default()).cleanExpired(ctx)
	if d.Pending(ctx, f.Bucket, f.Filename) || b.calls != 2 {
		t.Fatal("removal not retried after restart")
	}
}

func TestR3ChangedDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.sqlite")
	d, e := db.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	l, e := storage.NewLocalStorage(filepath.Join(dir, "storage"), 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	ctx := t.Context()
	past := time.Now().Add(-time.Hour)
	f := db.FileRecord{ID: "A11111111111", StorageType: "oci", StoragePath: "files/A11111111111.txt", Bucket: "files", Filename: "A11111111111.txt", UploadedAt: past, ExpiresAt: &past}
	if e = d.InsertFile(ctx, f); e != nil {
		t.Fatal(e)
	}
	a := &failingBackend{failed: true, location: "original"}
	New(d, l, a, 0, time.Minute, slog.Default()).cleanExpired(ctx)
	d.Close()
	d, e = db.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	b := &failingBackend{location: "different"}
	New(d, l, b, 0, time.Minute, slog.Default()).cleanExpired(ctx)
	if a.calls != 1 || b.calls != 0 || !d.Pending(ctx, f.Bucket, f.Filename) {
		t.Fatalf("old calls=%d, new calls=%d, pending=%v", a.calls, b.calls, d.Pending(ctx, f.Bucket, f.Filename))
	}
	a.failed = false
	New(d, l, a, 0, time.Minute, slog.Default()).cleanExpired(ctx)
	if a.calls != 2 || d.Pending(ctx, f.Bucket, f.Filename) {
		t.Fatal("original destination not retried")
	}
}

func (b *failingBackend) Destination(bucket string) string {
	return "mock/" + b.location + "/" + bucket
}

func TestSweepMultiplePagesWithSameExpiry(t *testing.T) {
	dir := t.TempDir()
	d, e := db.Open(filepath.Join(dir, "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	l, e := storage.NewLocalStorage(filepath.Join(dir, "store"), 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	past := time.Now().UTC().Add(-time.Hour)
	c := New(d, l, nil, 0, time.Hour, slog.Default())
	for i := 0; i < 215; i++ {
		id := fmt.Sprintf("%012d", i)
		f := db.FileRecord{ID: id, Filename: id + ".txt", Bucket: "files", StorageType: "local", StoragePath: "files/" + id + ".txt", ExpiresAt: &past, UploadedAt: past, Pinned: i == 0}
		if e = d.InsertFile(t.Context(), f); e != nil {
			t.Fatal(e)
		}
	}
	c.cleanExpired(t.Context())
	if n, e := d.CountByStorageType(t.Context(), "local"); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if _, e = d.GetByID(t.Context(), "000000000000"); e != nil {
		t.Fatal("pinned record removed")
	}
}
