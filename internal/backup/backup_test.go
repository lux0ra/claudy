package backup

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"macshot-go/internal/db"
)

func TestPruneOnlyOwnedBackups(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, "claudy-20251201-000000.db")
	d, e := db.Open(active)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	other := filepath.Join(dir, "unrelated.db")
	old := filepath.Join(dir, "claudy-20251202-000000.db")
	for _, name := range []string{old, other} {
		if e := os.WriteFile(name, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	m := NewManager(d, dir, 0, 0, 0, nil, "", slog.Default())
	m.pruneOld()
	for _, name := range []string{active, other} {
		if _, e := os.Stat(name); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := os.Stat(old); !os.IsNotExist(e) {
		t.Fatal("backup not pruned")
	}
}
