package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"macshot-go/internal/db"
)

type Alert struct {
	Level   string `json:"level"` // "info", "warning", "critical"
	Percent int    `json:"percent"`
	Message string `json:"message"`
}

type Tracker struct {
	db         *db.DB
	logger     *slog.Logger
	localLimit int64
	warnPct    int
	highPct    int
	critPct    int
	webhookURL string

	bytesIn       atomic.Int64
	bytesOut      atomic.Int64
	uploads       atomic.Int64
	downloads     atomic.Int64
	views         atomic.Int64
	apiErrors     atomic.Int64
	activeUploads atomic.Int64

	mu             sync.Mutex
	viewDeltas     map[string]int64
	dlDeltas       map[string]int64
	lastAlertLevel string
}

func NewTracker(database *db.DB, logger *slog.Logger, localLimit int64, warnPct, highPct, critPct int, webhookURL string) *Tracker {
	return &Tracker{
		db:         database,
		logger:     logger,
		localLimit: localLimit,
		warnPct:    warnPct,
		highPct:    highPct,
		critPct:    critPct,
		webhookURL: webhookURL,
		viewDeltas: make(map[string]int64),
		dlDeltas:   make(map[string]int64),
	}
}

func (t *Tracker) AddBytesIn(n int64)  { t.bytesIn.Add(n) }
func (t *Tracker) AddBytesOut(n int64) { t.bytesOut.Add(n) }
func (t *Tracker) IncUpload()          { t.uploads.Add(1) }
func (t *Tracker) IncError()           { t.apiErrors.Add(1) }
func (t *Tracker) IncActiveUpload()    { t.activeUploads.Add(1) }
func (t *Tracker) DecActiveUpload()    { t.activeUploads.Add(-1) }
func (t *Tracker) ActiveUploads() int64 { return t.activeUploads.Load() }

func (t *Tracker) RecordView(id string) {
	t.views.Add(1)
	t.mu.Lock()
	t.viewDeltas[id]++
	t.mu.Unlock()
}

func (t *Tracker) RecordDownload(id string) {
	t.downloads.Add(1)
	t.mu.Lock()
	t.dlDeltas[id]++
	t.mu.Unlock()
}

// Run flushes batched counters to SQLite every 30s and evaluates storage alerts.
func (t *Tracker) Run(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			t.Flush(flushCtx)
			cancel()
			return
		case <-ticker.C:
			t.Flush(ctx)
		}
	}
}

func (t *Tracker) Flush(ctx context.Context) {
	bi := t.bytesIn.Swap(0)
	bo := t.bytesOut.Swap(0)
	up := t.uploads.Swap(0)
	dl := t.downloads.Swap(0)
	vw := t.views.Swap(0)
	er := t.apiErrors.Swap(0)

	t.mu.Lock()
	vDeltas := t.viewDeltas
	dDeltas := t.dlDeltas
	t.viewDeltas = make(map[string]int64)
	t.dlDeltas = make(map[string]int64)
	t.mu.Unlock()

	usage, err := t.db.StorageUsage(ctx)
	if err != nil {
		return
	}

	// Check storage threshold alerts (deduplicated per level)
	if alert := t.EvaluateAlert(usage.LocalPhysicalBytes + usage.TempUploadBytes); alert != nil {
		t.mu.Lock()
		changed := t.lastAlertLevel != alert.Level
		if changed {
			t.lastAlertLevel = alert.Level
		}
		t.mu.Unlock()
		if changed {
			t.logger.Warn("storage_threshold_alert", "level", alert.Level, "percent", alert.Percent, "message", alert.Message)
			if t.webhookURL != "" {
				go t.sendWebhook(alert)
			}
		}
	} else {
		t.mu.Lock()
		t.lastAlertLevel = ""
		t.mu.Unlock()
	}

	if bi == 0 && bo == 0 && up == 0 && dl == 0 && vw == 0 && er == 0 && len(vDeltas) == 0 && len(dDeltas) == 0 {
		// Still record hourly storage snapshot once per flush if bucket doesn't exist yet
		return
	}

	hourBucket := time.Now().UTC().Truncate(time.Hour).Unix()
	bucket := db.TrafficBucket{
		BucketTS:   hourBucket,
		BytesIn:    bi,
		BytesOut:   bo,
		Uploads:    up,
		Downloads:  dl,
		Views:      vw,
		Errors:     er,
		LocalBytes: usage.LocalPhysicalBytes,
		OCIBytes:   usage.OCIPhysicalBytes,
	}
	if err := t.db.FlushTraffic(ctx, bucket, vDeltas, dDeltas); err != nil {
		t.logger.Warn("analytics flush failed", "error", err)
	}
}

func (t *Tracker) EvaluateAlert(localUsedBytes int64) *Alert {
	if t.localLimit <= 0 {
		return nil
	}
	pct := int((localUsedBytes * 100) / t.localLimit)
	switch {
	case pct >= t.critPct:
		return &Alert{
			Level:   "critical",
			Percent: pct,
			Message: fmt.Sprintf("Local SSD storage is critically full (%d%% of limit)", pct),
		}
	case pct >= t.highPct:
		return &Alert{
			Level:   "warning",
			Percent: pct,
			Message: fmt.Sprintf("Local SSD storage usage is high (%d%% of limit)", pct),
		}
	case pct >= t.warnPct:
		return &Alert{
			Level:   "info",
			Percent: pct,
			Message: fmt.Sprintf("Local SSD storage usage reached %d%% of limit", pct),
		}
	default:
		return nil
	}
}

func (t *Tracker) sendWebhook(alert *Alert) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	payload := map[string]string{
		"content": fmt.Sprintf("[Claudy %s] %s", alert.Level, alert.Message),
		"text":    fmt.Sprintf("[Claudy %s] %s", alert.Level, alert.Message),
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.webhookURL, bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}
