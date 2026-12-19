package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"macshot-go/internal/config"
	"macshot-go/internal/db"
)

const (
	OfficialRepo  = "lux0ra/claudy"
	ModeManual    = "manual"
	ModeNotify    = "notify"
	ModeAutoPatch = "auto_patch"
	ModeAutoAll   = "auto_all"

	StateIdle        = "idle"
	StateChecking    = "checking"
	StateDownloading = "downloading"
	StateVerifying   = "verifying"
	StateBackingUp   = "backing_up"
	StateApplying    = "applying"
	StateRestarting  = "restarting"
	StateSucceeded   = "succeeded"
	StateRolledBack  = "rolled_back"
	StateFailed      = "failed"

	checkInterval       = 24 * time.Hour
	maxChecksumsBytes   = 64 << 10
	maxSigBytes         = 4 << 10
	maxBinaryBytes      = 128 << 20
	minUpdateHeadroom   = 128 << 20
)

var (
	ErrUpdateInProgress = errors.New("an update operation is already in progress")
	ErrDowngradeOrSame  = errors.New("target release is not newer than the installed version")
	ErrUnsupportedOS    = errors.New("automatic updates are only supported on Linux AMD64 and ARM64")
	ErrHelperNotReady   = errors.New("systemd update helper is not configured on this host")
	ErrInsufficientDisk = errors.New("insufficient free disk space for safe update")
)

// MaintenanceController allows the updater to quiesce mutating HTTP requests before backup & restart.
type MaintenanceController interface {
	EnterMaintenance(ctx context.Context) error
	ExitMaintenance()
}

// Status is the JSON representation returned by GET /api/admin/update.
type Status struct {
	CurrentVersion       string `json:"current_version"`
	AvailableVersion     string `json:"available_version,omitempty"`
	UpdateAvailable      bool   `json:"update_available"`
	Mode                 string `json:"mode"`
	LastCheck            string `json:"last_check,omitempty"`
	LastResult           string `json:"last_result,omitempty"`
	LastError            string `json:"last_error,omitempty"`
	ReleaseNotes         string `json:"release_notes,omitempty"`
	ReleaseURL           string `json:"release_url,omitempty"`
	PublishedAt          string `json:"published_at,omitempty"`
	Checking             bool   `json:"checking"`
	State                string `json:"state"`
	Progress             int    `json:"progress"`
	Message              string `json:"message,omitempty"`
	OS                   string `json:"os"`
	Arch                 string `json:"arch"`
	Supported            bool   `json:"supported"`
	HelperReady          bool   `json:"helper_ready"`
	SigningKeyConfigured bool   `json:"signing_key_configured"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type Manager struct {
	db          *db.DB
	cfg         config.Config
	logger      *slog.Logger
	maintenance MaintenanceController
	client      *http.Client
	pubKey      ed25519.PublicKey

	// Overridable in tests only.
	apiBaseURL     string
	currentVersion string
	goos           string
	goarch         string
	exePath        string
	statePath      string
	triggerFile    string
	skipHostCheck  bool
	skipELFCheck   bool
	skipVerExec       bool
	applyHook         func(ctx context.Context, statePath string) error
	triggerAckTimeout time.Duration // defaults to 20s; overridable in tests

	mu          sync.Mutex
	checking    bool
	busy        bool
	state       string
	progress    int
	message     string
	lastRelease *githubRelease
}

func NewManager(database *db.DB, cfg config.Config, logger *slog.Logger) *Manager {
	pubKey, _ := ParsePublicKey(ReleasePublicKeyBase64)
	exePath, _ := os.Executable()
	dataDir := filepath.Dir(cfg.DBPath)
	statePath := filepath.Join(dataDir, "update-state.json")
	triggerFile := cfg.UpdateTriggerFile
	if triggerFile == "" {
		triggerFile = filepath.Join(dataDir, ".update-trigger")
	}

	m := &Manager{
		db:             database,
		cfg:            cfg,
		logger:         logger,
		pubKey:         pubKey,
		apiBaseURL:     "https://api.github.com",
		currentVersion: config.CurrentVersion(),
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		exePath:        exePath,
		statePath:      statePath,
		triggerFile:    triggerFile,
		state:          StateIdle,
	}
	m.client = &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !m.skipHostCheck {
				if err := TrustedDownloadURL(req.URL.String()); err != nil {
					return err
				}
			}
			return nil
		},
	}
	return m
}

func (m *Manager) SetMaintenance(mc MaintenanceController) {
	m.mu.Lock()
	m.maintenance = mc
	m.mu.Unlock()
}

// StatePath returns the path to the crash/power-loss recovery manifest.
func (m *Manager) StatePath() string {
	return m.statePath
}

// IsValidMode checks whether mode is one of manual, notify, auto_patch, auto_all.
func IsValidMode(mode string) bool {
	switch mode {
	case ModeManual, ModeNotify, ModeAutoPatch, ModeAutoAll:
		return true
	default:
		return false
	}
}

func (m *Manager) isPlatformSupported() bool {
	return m.goos == "linux" && (m.goarch == "amd64" || m.goarch == "arm64")
}

func (m *Manager) isHelperReady() bool {
	if m.applyHook != nil {
		return true
	}
	// Trigger helper is considered ready when explicitly configured via UPDATE_TRIGGER_FILE
	// or when a systemd path unit exists for the configured service.
	if strings.TrimSpace(m.cfg.UpdateTriggerFile) != "" {
		return true
	}
	svc := m.serviceName()
	if _, err := os.Stat(fmt.Sprintf("/etc/systemd/system/%s-update.path", svc)); err == nil {
		return true
	}
	return false
}

func (m *Manager) serviceName() string {
	if m.cfg.UpdateServiceName != "" {
		return m.cfg.UpdateServiceName
	}
	return "claudy"
}

// Status returns the current update status merged with persisted settings.
func (m *Manager) Status(ctx context.Context) Status {
	settings, _ := m.db.GetAllSettings(ctx)
	if settings == nil {
		settings = map[string]string{}
	}

	mode := settings["update_mode"]
	if !IsValidMode(mode) {
		mode = ModeNotify
	}

	m.mu.Lock()
	curVer := m.currentVersion
	checking := m.checking
	state := m.state
	progress := m.progress
	msg := m.message
	pubKeyOK := len(m.pubKey) == ed25519.PublicKeySize
	m.mu.Unlock()

	availVer := settings["update_available_version"]
	updateAvail := false
	if availVer != "" {
		if cur, err1 := ParseVersion(curVer); err1 == nil {
			if avail, err2 := ParseVersion(availVer); err2 == nil && Compare(avail, cur) > 0 {
				updateAvail = true
			} else {
				// Never re-offer an already installed or older version.
				availVer = ""
			}
		}
	}

	return Status{
		CurrentVersion:       curVer,
		AvailableVersion:     availVer,
		UpdateAvailable:      updateAvail,
		Mode:                 mode,
		LastCheck:            settings["update_last_check"],
		LastResult:           settings["update_last_result"],
		LastError:            settings["update_last_error"],
		ReleaseNotes:         settings["update_available_notes"],
		ReleaseURL:           settings["update_available_url"],
		PublishedAt:          settings["update_available_published_at"],
		Checking:             checking,
		State:                state,
		Progress:             progress,
		Message:              msg,
		OS:                   m.goos,
		Arch:                 m.goarch,
		Supported:            m.isPlatformSupported(),
		HelperReady:          m.isHelperReady(),
		SigningKeyConfigured: pubKeyOK,
	}
}

// SetMode updates the persisted update mode.
func (m *Manager) SetMode(ctx context.Context, mode string) error {
	if !IsValidMode(mode) {
		return fmt.Errorf("invalid update mode %q", mode)
	}
	return m.db.SaveSettings(ctx, map[string]string{"update_mode": mode}, nil)
}

// Check queries GitHub Releases for lux0ra/claudy and updates persisted status.
// Checking is tracked separately from installation state so the UI never confuses
// a release check with an active update installation.
func (m *Manager) Check(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.busy || m.checking {
		m.mu.Unlock()
		return m.Status(ctx), ErrUpdateInProgress
	}
	m.checking = true
	m.mu.Unlock()

	finishCheck := func() {
		m.mu.Lock()
		m.checking = false
		m.mu.Unlock()
	}
	defer finishCheck()

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	rel, ver, err := m.fetchLatestStableRelease(checkCtx)
	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		_ = m.db.SaveSettings(ctx, map[string]string{
			"update_last_check": now,
			"update_last_error": err.Error(),
		}, nil)
		finishCheck()
		return m.Status(ctx), err
	}

	cur, err := ParseVersion(m.currentVersion)
	if err != nil {
		finishCheck()
		return m.Status(ctx), err
	}

	updates := map[string]string{
		"update_last_check": now,
		"update_last_error": "",
	}
	if rel != nil && Compare(ver, cur) > 0 {
		updates["update_available_version"] = ver.String()
		updates["update_available_notes"] = strings.TrimSpace(rel.Body)
		updates["update_available_url"] = rel.HTMLURL
		updates["update_available_published_at"] = rel.PublishedAt
		m.mu.Lock()
		m.lastRelease = rel
		m.mu.Unlock()
	} else {
		updates["update_available_version"] = ""
		updates["update_available_notes"] = ""
		updates["update_available_url"] = ""
		updates["update_available_published_at"] = ""
		m.mu.Lock()
		m.lastRelease = nil
		m.mu.Unlock()
	}

	if err := m.db.SaveSettings(ctx, updates, nil); err != nil {
		finishCheck()
		return m.Status(ctx), err
	}
	finishCheck()
	return m.Status(ctx), nil
}

// StartInstall begins an asynchronous download, verification, backup, and apply flow.
func (m *Manager) StartInstall(bgCtx context.Context) error {
	if !m.isPlatformSupported() {
		return ErrUnsupportedOS
	}
	if len(m.pubKey) != ed25519.PublicKeySize {
		return ErrNoSigningKey
	}
	if !m.isHelperReady() {
		return ErrHelperNotReady
	}

	m.mu.Lock()
	if m.busy || m.checking {
		m.mu.Unlock()
		return ErrUpdateInProgress
	}
	m.busy = true
	m.state = StateDownloading
	m.progress = 5
	m.message = "Preparing update..."
	m.mu.Unlock()

	go func() {
		if err := m.runInstall(bgCtx); err != nil {
			m.mu.Lock()
			m.state = StateFailed
			m.message = err.Error()
			m.busy = false
			m.mu.Unlock()
			_ = m.db.SaveSettings(context.Background(), map[string]string{
				"update_last_error": err.Error(),
			}, nil)
			if m.logger != nil {
				m.logger.Error("software update failed", "error", err)
			}
		}
	}()
	return nil
}

// Run executes periodic background update checks (every 24h when mode != manual).
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	// Perform an initial check shortly after startup if overdue.
	select {
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
		m.maybeScheduledCheck(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.maybeScheduledCheck(ctx)
		}
	}
}

func (m *Manager) maybeScheduledCheck(ctx context.Context) {
	st := m.Status(ctx)
	if st.Mode == ModeManual {
		return
	}
	if st.LastCheck != "" {
		if t, err := time.Parse(time.RFC3339, st.LastCheck); err == nil && time.Since(t) < checkInterval {
			return
		}
	}
	updated, err := m.Check(ctx)
	if err != nil || !updated.UpdateAvailable {
		return
	}
	if !updated.Supported || !updated.HelperReady || !updated.SigningKeyConfigured {
		return
	}
	cur, err1 := ParseVersion(updated.CurrentVersion)
	cand, err2 := ParseVersion(updated.AvailableVersion)
	if err1 != nil || err2 != nil {
		return
	}
	shouldAuto := (updated.Mode == ModeAutoPatch && IsPatchUpdate(cur, cand)) ||
		(updated.Mode == ModeAutoAll && IsStableUpdate(cur, cand))
	if shouldAuto {
		if m.logger != nil {
			m.logger.Info("auto-update triggered", "mode", updated.Mode, "from", cur.String(), "to", cand.String())
		}
		_ = m.StartInstall(ctx)
	}
}

func (m *Manager) setProgress(state string, progress int, msg string) {
	m.mu.Lock()
	m.state = state
	m.progress = progress
	m.message = msg
	m.mu.Unlock()
}

func (m *Manager) runInstall(ctx context.Context) error {
	rel, targetVer, err := m.fetchLatestStableRelease(ctx)
	if err != nil {
		return fmt.Errorf("fetch release: %w", err)
	}
	if rel == nil {
		return ErrDowngradeOrSame
	}
	curVer, err := ParseVersion(m.currentVersion)
	if err != nil {
		return err
	}
	if Compare(targetVer, curVer) <= 0 {
		return ErrDowngradeOrSame
	}

	assetName := fmt.Sprintf("claudy-linux-%s", m.goarch)
	var binAsset, checksumsAsset, sigAsset *githubAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		switch a.Name {
		case assetName:
			binAsset = a
		case "checksums.txt":
			checksumsAsset = a
		case "checksums.txt.sig":
			sigAsset = a
		}
	}
	if binAsset == nil {
		return fmt.Errorf("release %s does not include asset %s", targetVer.String(), assetName)
	}
	if checksumsAsset == nil || sigAsset == nil {
		return fmt.Errorf("release %s is missing checksums.txt or checksums.txt.sig", targetVer.String())
	}
	if binAsset.Size > maxBinaryBytes {
		return fmt.Errorf("release binary exceeds maximum allowed size (%d bytes)", maxBinaryBytes)
	}

	// Check free disk space on both executable directory and backup directory.
	requiredBytes := uint64(max(minUpdateHeadroom, binAsset.Size*3))
	if err := checkFreeSpace(filepath.Dir(m.exePath), requiredBytes); err != nil {
		return err
	}
	if err := checkFreeSpace(m.cfg.BackupDir, requiredBytes); err != nil {
		return err
	}

	m.setProgress(StateVerifying, 15, "Downloading and verifying release signature...")
	checksumsBytes, err := m.downloadBytes(ctx, checksumsAsset.BrowserDownloadURL, maxChecksumsBytes)
	if err != nil {
		return fmt.Errorf("download checksums.txt: %w", err)
	}
	sigBytes, err := m.downloadBytes(ctx, sigAsset.BrowserDownloadURL, maxSigBytes)
	if err != nil {
		return fmt.Errorf("download checksums.txt.sig: %w", err)
	}
	if err := VerifyChecksumsSignature(checksumsBytes, sigBytes, m.pubKey); err != nil {
		return err
	}
	expectedSHA, err := ParseChecksum(checksumsBytes, assetName)
	if err != nil {
		return err
	}

	// Stream binary directly to disk while computing SHA-256.
	stagingDir := filepath.Join(m.cfg.BackupDir, "staging")
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	checksumsPath := filepath.Join(stagingDir, fmt.Sprintf("checksums-%s.txt", targetVer.String()))
	sigPath := filepath.Join(stagingDir, fmt.Sprintf("checksums-%s.txt.sig", targetVer.String()))
	if err := os.WriteFile(checksumsPath, checksumsBytes, 0o600); err != nil {
		return fmt.Errorf("stage checksums.txt: %w", err)
	}
	if err := os.WriteFile(sigPath, sigBytes, 0o600); err != nil {
		_ = os.Remove(checksumsPath)
		return fmt.Errorf("stage checksums.txt.sig: %w", err)
	}
	stagedPath := filepath.Join(stagingDir, fmt.Sprintf("%s-%s.tmp", assetName, targetVer.String()))
	m.setProgress(StateDownloading, 20, fmt.Sprintf("Downloading %s...", assetName))
	if err := m.streamDownloadAndVerify(ctx, binAsset.BrowserDownloadURL, stagedPath, binAsset.Size, expectedSHA); err != nil {
		_ = os.Remove(stagedPath)
		_ = os.Remove(checksumsPath)
		_ = os.Remove(sigPath)
		return err
	}

	m.setProgress(StateVerifying, 75, "Verifying binary architecture and version...")
	if err := os.Chmod(stagedPath, 0o700); err != nil {
		_ = os.Remove(stagedPath)
		return err
	}
	if !m.skipELFCheck {
		if err := VerifyLinuxELF(stagedPath, m.goarch); err != nil {
			_ = os.Remove(stagedPath)
			return err
		}
	}
	if !m.skipVerExec {
		if err := VerifyBinaryVersion(ctx, stagedPath, targetVer.String()); err != nil {
			_ = os.Remove(stagedPath)
			return err
		}
	}

	// Enter maintenance mode: block new mutating requests and drain active writes.
	m.setProgress(StateBackingUp, 82, "Waiting for active operations and creating backup...")
	if m.maintenance != nil {
		drainCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.maintenance.EnterMaintenance(drainCtx)
		cancel()
		if err != nil {
			m.maintenance.ExitMaintenance()
			_ = os.Remove(stagedPath)
			return fmt.Errorf("cannot quiesce server: %w", err)
		}
	}

	abortCleanup := func() {
		if m.maintenance != nil {
			m.maintenance.ExitMaintenance()
		}
		_ = os.Remove(stagedPath)
		_ = os.Remove(checksumsPath)
		_ = os.Remove(sigPath)
	}

	manifest, err := m.createBackupAndManifest(ctx, curVer.String(), targetVer.String(), stagedPath, checksumsPath, sigPath, expectedSHA)
	if err != nil {
		abortCleanup()
		return err
	}

	if err := writeManifestAtomic(m.statePath, manifest); err != nil {
		abortCleanup()
		return fmt.Errorf("write update manifest: %w", err)
	}

	m.setProgress(StateRestarting, 95, "Applying update and restarting service...")
	if m.applyHook != nil {
		if err := m.applyHook(ctx, m.statePath); err != nil {
			if m.maintenance != nil {
				m.maintenance.ExitMaintenance()
			}
			return err
		}
		m.mu.Lock()
		m.state = StateSucceeded
		m.progress = 100
		m.message = fmt.Sprintf("Updated to v%s", targetVer.String())
		m.busy = false
		m.mu.Unlock()
		if m.maintenance != nil {
			m.maintenance.ExitMaintenance()
		}
		return nil
	}

	// Signal systemd path-activated updater unit (zero root privileges in web server).
	if err := os.MkdirAll(filepath.Dir(m.triggerFile), 0o700); err != nil {
		abortCleanup()
		return fmt.Errorf("prepare trigger dir: %w", err)
	}
	if err := os.WriteFile(m.triggerFile, []byte(m.statePath+"\n"), 0o600); err != nil {
		abortCleanup()
		return fmt.Errorf("write update trigger: %w", err)
	}

	// Confirm the systemd helper picked up the trigger so an inactive watcher cannot strand the server in maintenance mode.
	ackTimeout := m.triggerAckTimeout
	if ackTimeout <= 0 {
		ackTimeout = 20 * time.Second
	}
	deadline := time.NewTimer(ackTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = os.Remove(m.triggerFile)
			abortCleanup()
			return ctx.Err()
		case <-deadline.C:
			if err := os.Remove(m.triggerFile); os.IsNotExist(err) {
				// Helper already consumed the trigger file; do not race with it.
				return nil
			}
			if curM, readErr := readManifest(m.statePath); readErr == nil && curM.State != "pending_apply" {
				return nil
			}
			manifest.State = "failed"
			manifest.Error = "update helper did not pick up trigger"
			_ = writeManifestAtomic(m.statePath, manifest)
			abortCleanup()
			return fmt.Errorf("update helper did not pick up trigger within %s (check systemd %s-update.path)", ackTimeout, m.serviceName())
		case <-ticker.C:
			if _, statErr := os.Stat(m.triggerFile); os.IsNotExist(statErr) {
				return nil
			}
			if curM, readErr := readManifest(m.statePath); readErr == nil && curM.State != "pending_apply" {
				return nil
			}
		}
	}
}

func (m *Manager) createBackupAndManifest(ctx context.Context, fromVer, toVer, stagedPath, checksumsPath, sigPath, expectedSHA string) (Manifest, error) {
	ts := time.Now().UTC().Format("20060102_150405")
	bDir := filepath.Join(m.cfg.BackupDir, "update-"+ts)
	if err := os.MkdirAll(bDir, 0o700); err != nil {
		return Manifest{}, fmt.Errorf("create update backup dir: %w", err)
	}

	dbBackup := filepath.Join(bDir, "db.sqlite")
	if err := m.db.Backup(ctx, dbBackup); err != nil {
		return Manifest{}, fmt.Errorf("backup sqlite: %w", err)
	}

	prevBin := filepath.Join(bDir, "binary.prev")
	if err := copyFileToPath(m.exePath, prevBin, 0o700); err != nil {
		return Manifest{}, fmt.Errorf("backup current binary: %w", err)
	}

	baseURL := "http://" + m.cfg.ListenAddr
	if strings.HasPrefix(m.cfg.ListenAddr, ":") {
		baseURL = "http://127.0.0.1" + m.cfg.ListenAddr
	}
	manifest := Manifest{
		State:          "pending_apply",
		FromVersion:    fromVer,
		ToVersion:      toVer,
		Arch:           m.goarch,
		BinaryPath:     m.exePath,
		StagedPath:     stagedPath,
		ChecksumsPath:  checksumsPath,
		SignaturePath:  sigPath,
		ExpectedSHA256: expectedSHA,
		DBPath:         m.cfg.DBPath,
		BackupDir:      bDir,
		PrevBinaryPath: prevBin,
		DBBackupPath:   dbBackup,
		ServiceName:    m.serviceName(),
		TriggerFile:    m.triggerFile,
		HealthURL:      baseURL + "/api/health",
		ReadyURL:       baseURL + "/api/ready",
		InfoURL:        baseURL + "/api/info",
		StartedAt:      time.Now().UTC(),
	}

	// Backup .env if present beside DB or working dir.
	for _, candidate := range []string{".env", filepath.Join(filepath.Dir(m.cfg.DBPath), ".env")} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			abs, _ := filepath.Abs(candidate)
			dst := filepath.Join(bDir, "env.bak")
			if err := copyFileToPath(abs, dst, 0o600); err != nil {
				return Manifest{}, fmt.Errorf("backup .env: %w", err)
			}
			manifest.EnvPath = abs
			manifest.EnvBackupPath = dst
			break
		}
	}

	// Backup session secret file if present.
	if m.cfg.SessionSecretFile != "" {
		if info, err := os.Stat(m.cfg.SessionSecretFile); err == nil && !info.IsDir() {
			abs, _ := filepath.Abs(m.cfg.SessionSecretFile)
			dst := filepath.Join(bDir, "session.key.bak")
			if err := copyFileToPath(abs, dst, 0o600); err != nil {
				return Manifest{}, fmt.Errorf("backup session key: %w", err)
			}
			manifest.SessPath = abs
			manifest.SessBackupPath = dst
		}
	}

	// Backup externalized S3 credentials file if configured in SQLite.
	if settings, err := m.db.GetAllSettings(ctx); err == nil {
		if credName := settings["s3_credentials_file"]; credName != "" {
			credPath := filepath.Join(filepath.Dir(m.cfg.DBPath), filepath.Base(credName))
			if info, err := os.Stat(credPath); err == nil && !info.IsDir() {
				abs, _ := filepath.Abs(credPath)
				dst := filepath.Join(bDir, "s3-credentials.bak")
				if err := copyFileToPath(abs, dst, 0o600); err != nil {
					return Manifest{}, fmt.Errorf("backup s3 credentials: %w", err)
				}
				manifest.S3CredPath = abs
				manifest.S3CredBackup = dst
			}
		}
	}

	return manifest, nil
}

func (m *Manager) fetchLatestStableRelease(ctx context.Context) (*githubRelease, SemVer, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases?per_page=10", strings.TrimRight(m.apiBaseURL, "/"), OfficialRepo)
	if !m.skipHostCheck {
		if err := TrustedDownloadURL(endpoint); err != nil {
			return nil, SemVer{}, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, SemVer{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Claudy/"+m.currentVersion)

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, SemVer{}, fmt.Errorf("github api request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, SemVer{}, fmt.Errorf("github api returned HTTP %d", resp.StatusCode)
	}

	var releases []githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&releases); err != nil {
		return nil, SemVer{}, fmt.Errorf("decode github releases: %w", err)
	}

	var bestRel *githubRelease
	var bestVer SemVer
	for i := range releases {
		r := &releases[i]
		if r.Draft || r.Prerelease {
			continue
		}
		v, err := ParseVersion(r.TagName)
		if err != nil || !v.IsStable() {
			continue
		}
		if bestRel == nil || Compare(v, bestVer) > 0 {
			bestRel = r
			bestVer = v
		}
	}
	return bestRel, bestVer, nil
}

func (m *Manager) downloadBytes(ctx context.Context, rawURL string, maxSize int64) ([]byte, error) {
	if !m.skipHostCheck {
		if err := TrustedDownloadURL(rawURL); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Claudy/"+m.currentVersion)
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("response exceeds limit (%d bytes)", maxSize)
	}
	return data, nil
}

func (m *Manager) streamDownloadAndVerify(ctx context.Context, rawURL, dstPath string, totalSize int64, expectedSHA string) error {
	if !m.skipHostCheck {
		if err := TrustedDownloadURL(rawURL); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Claudy/"+m.currentVersion)
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}
	if totalSize <= 0 && resp.ContentLength > 0 {
		totalSize = resp.ContentLength
	}
	if totalSize > maxBinaryBytes {
		return fmt.Errorf("download exceeds maximum allowed size (%d bytes)", maxBinaryBytes)
	}

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	h := sha256.New()
	buf := make([]byte, 64<<10)
	var written int64
	limited := io.LimitReader(resp.Body, maxBinaryBytes+1)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if written+int64(n) > maxBinaryBytes {
				return fmt.Errorf("download exceeds maximum allowed size (%d bytes)", maxBinaryBytes)
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			if totalSize > 0 {
				pct := 20 + int((written*50)/totalSize)
				if pct > 70 {
					pct = 70
				}
				m.setProgress(StateDownloading, pct, fmt.Sprintf("Downloading... (%d%%)", int((written*100)/totalSize)))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("stream download interrupted: %w", rerr)
		}
	}
	if err := out.Sync(); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(strings.ToLower(expectedSHA))) != 1 {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedSHA, actual)
	}
	return nil
}

func checkFreeSpace(dir string, requiredBytes uint64) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return err
	}
	if st.Bavail <= 0 || st.Bsize <= 0 {
		return fmt.Errorf("%w: unable to determine available disk space in %s", ErrInsufficientDisk, dir)
	}
	avail := uint64(st.Bavail) * uint64(st.Bsize)
	if avail < requiredBytes {
		return fmt.Errorf("%w: need %d bytes, available %d bytes in %s", ErrInsufficientDisk, requiredBytes, avail, dir)
	}
	return nil
}
