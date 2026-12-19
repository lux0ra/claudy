package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupOrphanedResumableTempFiles(t *testing.T) {
	dir := t.TempDir()
	ls, err := NewLocalStorage(dir, 100<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()

	old := time.Now().Add(-3 * time.Hour)
	mk := func(name string) string {
		p := filepath.Join(dir, ".tmp", name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}

	orphan := mk("resumable-orphan.tmp")
	active := mk("resumable-active.tmp")
	regular := mk("upload-stale.tmp")

	// With nil predicate (fail-safe on DB error), resumable-* files are NOT deleted.
	n, err := ls.CleanupOrphanedTemp(2*time.Hour, nil)
	if err != nil || n != 1 {
		t.Fatalf("nil predicate: removed=%d err=%v (want 1)", n, err)
	}
	if _, err := os.Stat(regular); !os.IsNotExist(err) {
		t.Fatal("regular stale temp file should be removed")
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatal("orphan resumable file must be kept when predicate is nil")
	}

	// With active predicate, only unreferenced resumable-* files are deleted.
	n, err = ls.CleanupOrphanedTemp(2*time.Hour, func(name string) bool {
		return name == "resumable-active.tmp"
	})
	if err != nil || n != 1 {
		t.Fatalf("active predicate: removed=%d err=%v (want 1)", n, err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphaned resumable file should be removed")
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatal("active resumable file must be preserved")
	}
}
