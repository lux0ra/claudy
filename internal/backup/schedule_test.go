package backup

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"macshot-go/internal/db"
)

func TestScheduledBackupAcrossRestartsAndTimestamps(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "claudy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	backupDir := filepath.Join(dir, "backups")
	mgr := NewManager(database, backupDir, 7, 0, 24*time.Hour, nil, "", logger)

	// Simulate an overdue backup from 25h ago before a restart.
	oldTime := time.Now().UTC().Add(-25 * time.Hour).Format(time.RFC3339)
	if err := database.SaveSettings(t.Context(), map[string]string{"backup_last_local_at": oldTime}, nil); err != nil {
		t.Fatal(err)
	}

	mgr.maybeRunScheduled(context.Background())

	localAt, cloudAt := mgr.LastTimestamps(context.Background())
	if localAt.IsZero() || time.Since(localAt) > time.Minute {
		t.Fatalf("expected overdue backup to run immediately on restart, localAt=%v", localAt)
	}
	if !cloudAt.IsZero() {
		t.Fatalf("expected cloudAt to remain zero when no cloud bucket configured, got %v", cloudAt)
	}

	// Second call right after restart must NOT create a duplicate backup.
	beforeCount, _ := mgr.List()
	mgr.maybeRunScheduled(context.Background())
	afterCount, _ := mgr.List()
	if len(afterCount) != len(beforeCount) {
		t.Fatalf("expected no duplicate backup within interval: before=%d after=%d", len(beforeCount), len(afterCount))
	}
}
