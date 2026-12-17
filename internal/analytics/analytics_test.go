package analytics

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"macshot-go/internal/db"
)

func TestFlushFailurePreservesCounters(t *testing.T) {
	d, e := db.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	tracker := NewTracker(d, slog.Default(), 0, 70, 85, 95, "")
	tracker.AddBytesIn(456)
	tracker.IncUpload()
	tracker.RecordView("example")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tracker.Flush(ctx)
	if !tracker.HasPending() || tracker.viewDeltas["example"] != 1 {
		t.Fatal("lost counters")
	}
	tracker.Flush(t.Context())
	tracker.Flush(t.Context())
	rows, e := d.QueryTraffic(t.Context(), 0)
	if e != nil || len(rows) != 1 || rows[0].BytesIn != 456 || rows[0].Uploads != 1 || rows[0].Views != 1 {
		t.Fatalf("incorrect counters %v %v", rows, e)
	}
}
