package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/netpolicy"
)

const maxDeltaEntries = 10_000

type Alert struct {
	Level   string `json:"level"` // "info", "warning", "critical"
	Percent int    `json:"percent"`
	Message string `json:"message"`
}

type Tracker struct {
	flushMu    sync.Mutex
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

	mu              sync.Mutex
	viewDeltas      map[string]int64
	dlDeltas        map[string]int64
	lastAlertLevel  string
	lastAlertGen    uint64
	lastAlertCheck  time.Time
	dirty           atomic.Bool
	lastFlushUnixNs atomic.Int64
	webhookClient   *http.Client
}

func NewTracker(database *db.DB, logger *slog.Logger, localLimit int64, warnPct, highPct, critPct int, webhookURL string) *Tracker {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("webhook dns resolve failed")
			}
			var safeIP netip.Addr
			for _, ip := range ips {
				if isBlockedWebhookIP(ip) {
					return nil, fmt.Errorf("webhook target IP blocked")
				}
				if !safeIP.IsValid() {
					safeIP = ip
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(safeIP.String(), port))
		},
	}
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Tracker{
		db:            database,
		logger:        logger,
		localLimit:    localLimit,
		warnPct:       warnPct,
		highPct:       highPct,
		critPct:       critPct,
		webhookURL:    webhookURL,
		viewDeltas:    make(map[string]int64, 64),
		dlDeltas:      make(map[string]int64, 64),
		webhookClient: client,
	}
}

func (t *Tracker) AddBytesIn(n int64) {
	if n > 0 {
		t.bytesIn.Add(n)
		t.dirty.Store(true)
	}
}
func (t *Tracker) AddBytesOut(n int64) {
	if n > 0 {
		t.bytesOut.Add(n)
		t.dirty.Store(true)
	}
}
func (t *Tracker) IncUpload()           { t.uploads.Add(1); t.dirty.Store(true) }
func (t *Tracker) IncError()            { t.apiErrors.Add(1); t.dirty.Store(true) }
func (t *Tracker) IncActiveUpload()     { t.activeUploads.Add(1) }
func (t *Tracker) DecActiveUpload()     { t.activeUploads.Add(-1) }
func (t *Tracker) ActiveUploads() int64 { return t.activeUploads.Load() }
func (t *Tracker) HasPending() bool     { return t.dirty.Load() }

func (t *Tracker) RecordView(id string) {
	t.views.Add(1)
	t.dirty.Store(true)
	t.mu.Lock()
	if _, ok := t.viewDeltas[id]; ok || len(t.viewDeltas) < maxDeltaEntries {
		t.viewDeltas[id]++
	}
	t.mu.Unlock()
}

func (t *Tracker) RecordDownload(id string) {
	t.downloads.Add(1)
	t.dirty.Store(true)
	t.mu.Lock()
	if _, ok := t.dlDeltas[id]; ok || len(t.dlDeltas) < maxDeltaEntries {
		t.dlDeltas[id]++
	}
	t.mu.Unlock()
}

// FlushIfDue flushes pending counters for dashboard reads without hammering SQLite on idle bursts.
func (t *Tracker) FlushIfDue(ctx context.Context) {
	if !t.dirty.Load() {
		return
	}
	nowNs := time.Now().UnixNano()
	lastNs := t.lastFlushUnixNs.Load()
	if nowNs-lastNs < int64(time.Second) {
		return
	}
	t.Flush(ctx)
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
	t.flushMu.Lock()
	defer t.flushMu.Unlock()
	t.dirty.Store(false)
	t.lastFlushUnixNs.Store(time.Now().UnixNano())

	bi := t.bytesIn.Swap(0)
	bo := t.bytesOut.Swap(0)
	up := t.uploads.Swap(0)
	dl := t.downloads.Swap(0)
	vw := t.views.Swap(0)
	er := t.apiErrors.Swap(0)

	t.mu.Lock()
	var vDeltas, dDeltas map[string]int64
	if len(t.viewDeltas) > 0 {
		vDeltas = t.viewDeltas
		t.viewDeltas = make(map[string]int64, 64)
	}
	if len(t.dlDeltas) > 0 {
		dDeltas = t.dlDeltas
		t.dlDeltas = make(map[string]int64, 64)
	}
	t.mu.Unlock()

	restore := func() {
		t.bytesIn.Add(bi)
		t.bytesOut.Add(bo)
		t.uploads.Add(up)
		t.downloads.Add(dl)
		t.views.Add(vw)
		t.apiErrors.Add(er)
		t.mu.Lock()
		for id, n := range vDeltas {
			if len(t.viewDeltas) < 10000 || t.viewDeltas[id] != 0 {
				t.viewDeltas[id] += n
			}
		}
		for id, n := range dDeltas {
			if len(t.dlDeltas) < 10000 || t.dlDeltas[id] != 0 {
				t.dlDeltas[id] += n
			}
		}
		t.mu.Unlock()
		t.dirty.Store(true)
	}
	idle := bi == 0 && bo == 0 && up == 0 && dl == 0 && vw == 0 && er == 0 && len(vDeltas) == 0 && len(dDeltas) == 0
	curGen := t.db.UsageGen()
	if idle {
		// Skip expensive full StorageUsage scans every 30s when traffic and storage are unchanged.
		t.mu.Lock()
		sameGen := t.lastAlertGen == curGen && !t.lastAlertCheck.IsZero() && time.Since(t.lastAlertCheck) < 5*time.Minute
		t.mu.Unlock()
		if sameGen {
			return
		}
		localUsed, err := t.db.LocalPhysicalUsedBytes(ctx)
		if err != nil {
			return
		}
		t.mu.Lock()
		t.lastAlertGen = curGen
		t.lastAlertCheck = time.Now()
		t.mu.Unlock()
		t.applyAlert(localUsed)
		return
	}

	usage, err := t.db.StorageUsage(ctx)
	if err != nil {
		restore()
		return
	}
	t.mu.Lock()
	t.lastAlertGen = curGen
	t.lastAlertCheck = time.Now()
	t.mu.Unlock()
	t.applyAlert(usage.LocalPhysicalBytes + usage.TempUploadBytes)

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
		restore()
		t.logger.Warn("analytics flush failed", "error", err)
	}
}

func (t *Tracker) applyAlert(localUsed int64) {
	if alert := t.EvaluateAlert(localUsed); alert != nil {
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
}

// SetLocalLimit updates the local storage quota used for alert evaluation at runtime.
func (t *Tracker) SetLocalLimit(limitBytes int64) {
	t.mu.Lock()
	t.localLimit = limitBytes
	t.mu.Unlock()
}

func (t *Tracker) EvaluateAlert(localUsedBytes int64) *Alert {
	t.mu.Lock()
	limit := t.localLimit
	t.mu.Unlock()
	if limit <= 0 {
		return nil
	}
	pct := int((localUsedBytes * 100) / limit)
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

func isBlockedWebhookIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return netpolicy.Blocked(ip) || ip.IsLoopback() || ip.IsPrivate()
}

func validateWebhookURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || host == "metadata.google.internal" || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local") {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil && isBlockedWebhookIP(addr) {
		return false
	}
	return true
}

func (t *Tracker) sendWebhook(alert *Alert) {
	if !validateWebhookURL(t.webhookURL) {
		return
	}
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
	client := t.webhookClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}
