package updater

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"macshot-go/internal/db"
)

// Manifest persists the update transaction across service restart, rollback, or power loss.
type Manifest struct {
	State          string    `json:"state"`
	FromVersion    string    `json:"from_version"`
	ToVersion      string    `json:"to_version"`
	Arch           string    `json:"arch"`
	BinaryPath     string    `json:"binary_path"`
	StagedPath     string    `json:"staged_path"`
	ChecksumsPath  string    `json:"checksums_path"`
	SignaturePath  string    `json:"signature_path"`
	ExpectedSHA256 string    `json:"expected_sha256"`
	DBPath         string    `json:"db_path"`
	BackupDir      string    `json:"backup_dir"`
	PrevBinaryPath string    `json:"prev_binary_path"`
	DBBackupPath   string    `json:"db_backup_path"`
	EnvPath        string    `json:"env_path,omitempty"`
	EnvBackupPath  string    `json:"env_backup_path,omitempty"`
	SessPath       string    `json:"session_key_path,omitempty"`
	SessBackupPath string    `json:"session_key_backup_path,omitempty"`
	S3CredPath     string    `json:"s3_cred_path,omitempty"`
	S3CredBackup   string    `json:"s3_cred_backup_path,omitempty"`
	ServiceName    string    `json:"service_name"`
	TriggerFile    string    `json:"trigger_file,omitempty"`
	HealthURL      string    `json:"health_url"`
	ReadyURL       string    `json:"ready_url,omitempty"`
	InfoURL        string    `json:"info_url"`
	StartedAt      time.Time `json:"started_at"`
	CompletedAt    time.Time `json:"completed_at,omitempty"`
	Error          string    `json:"error,omitempty"`
}

// ApplyOptions pins trusted system paths from the root-owned systemd unit so
// a compromised web server cannot redirect the helper to arbitrary targets.
type ApplyOptions struct {
	ServiceName   string
	BinaryPath    string
	DBPath        string
	BackupDir     string
	HelperPath    string
	PubKey        ed25519.PublicKey
	ServiceCtl    func(ctx context.Context, action, service string) error
	HTTPClient    *http.Client
	HealthTimeout time.Duration
	PollInterval  time.Duration
	SkipELFCheck  bool
}

type fileOwnership struct {
	uid   int
	gid   int
	mode  os.FileMode
	valid bool
}

func captureOwnership(path string) fileOwnership {
	info, err := os.Lstat(path)
	if err != nil {
		return fileOwnership{}
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileOwnership{mode: info.Mode().Perm()}
	}
	return fileOwnership{
		uid:   int(st.Uid),
		gid:   int(st.Gid),
		mode:  info.Mode().Perm(),
		valid: true,
	}
}

func (o fileOwnership) apply(path string, fallbackMode os.FileMode) {
	mode := o.mode
	if mode == 0 {
		mode = fallbackMode
	}
	_ = os.Chmod(path, mode)
	if o.valid {
		_ = os.Chown(path, o.uid, o.gid)
	}
}

func defaultServiceCtl(ctx context.Context, action, service string) error {
	if service == "" {
		return errors.New("service name is empty")
	}
	switch action {
	case "stop", "start", "restart", "reset-failed":
	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
	cmd := exec.CommandContext(ctx, "systemctl", action, service)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s %s failed: %w (%s)", action, service, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// IsVerifyingState reports whether statePath indicates an active post-update verification window.
func IsVerifyingState(statePath string) bool {
	if ensureRegularFileNoSymlink(statePath) != nil {
		return false
	}
	m, err := readManifest(statePath)
	if err != nil {
		return false
	}
	return m.State == "verifying"
}

// ApplyUpdate executes the privileged-helper side of an update (claudy --apply-update <statePath>).
// It holds an exclusive file lock, enforces pinned paths, re-verifies the Ed25519 signature,
// SHA-256, ELF arch, anti-downgrade, and SQLite backup integrity BEFORE stopping the service,
// atomically swaps the binary, verifies /api/health + /api/ready + /api/info, and automatically
// rolls back binary + DB (preserving ownership & permissions) on any failure.
func ApplyUpdate(ctx context.Context, statePath string, opts ApplyOptions) error {
	if opts.ServiceCtl == nil {
		opts.ServiceCtl = defaultServiceCtl
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 3 * time.Second}
	}
	if opts.HealthTimeout <= 0 {
		opts.HealthTimeout = 30 * time.Second
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 500 * time.Millisecond
	}
	if len(opts.PubKey) == 0 {
		pk, err := ParsePublicKey(ReleasePublicKeyBase64)
		if err != nil {
			return fmt.Errorf("signing key unavailable: %w", err)
		}
		opts.PubKey = pk
	}

	// Exclusive lock prevents concurrent --apply-update runs.
	lockPath := statePath + ".lock"
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open update lock: %w", err)
	}
	defer func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		_ = os.Remove(lockPath)
	}()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ErrUpdateInProgress
	}

	if err := ensureRegularFileNoSymlink(statePath); err != nil {
		return fmt.Errorf("invalid update manifest path: %w", err)
	}
	m, err := readManifest(statePath)
	if err != nil {
		return fmt.Errorf("read update manifest: %w", err)
	}
	if m.TriggerFile != "" {
		_ = os.Remove(m.TriggerFile)
	}
	if m.State != "pending_apply" {
		return fmt.Errorf("unexpected update state %q", m.State)
	}

	// Pin sensitive target paths to trusted values from the root-owned systemd unit when provided.
	if opts.ServiceName != "" {
		m.ServiceName = opts.ServiceName
	}
	if opts.BinaryPath != "" {
		m.BinaryPath = opts.BinaryPath
	}
	if opts.DBPath != "" {
		m.DBPath = opts.DBPath
	}
	if opts.BackupDir != "" {
		if err := ensurePathWithin(m.StagedPath, opts.BackupDir); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("staged binary outside backup dir: %v", err))
		}
		if err := ensurePathWithin(m.ChecksumsPath, opts.BackupDir); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("checksums outside backup dir: %v", err))
		}
		if err := ensurePathWithin(m.SignaturePath, opts.BackupDir); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("signature outside backup dir: %v", err))
		}
		if err := ensurePathWithin(m.DBBackupPath, opts.BackupDir); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("db backup outside backup dir: %v", err))
		}
		if err := ensurePathWithin(m.PrevBinaryPath, opts.BackupDir); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("prev binary outside backup dir: %v", err))
		}
	}

	// Reject symlinks on all input and target files.
	for _, p := range []string{m.StagedPath, m.ChecksumsPath, m.SignaturePath, m.DBBackupPath, m.PrevBinaryPath, m.BinaryPath, m.DBPath} {
		if p == "" {
			return failManifest(statePath, m, "incomplete update manifest (missing required path)")
		}
		if err := ensureRegularFileNoSymlink(p); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("invalid file %s: %v", p, err))
		}
	}

	// Reject world-writable or symlinked parent directories for target binaries.
	if err := checkParentDirSafety(m.BinaryPath, false); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("unsafe binary parent directory: %v", err))
	}
	if opts.HelperPath != "" {
		if err := checkParentDirSafety(opts.HelperPath, os.Geteuid() == 0); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("unsafe helper parent directory: %v", err))
		}
	}

	// Anti-downgrade check.
	fromV, err1 := ParseVersion(m.FromVersion)
	toV, err2 := ParseVersion(m.ToVersion)
	if err1 != nil || err2 != nil || Compare(toV, fromV) <= 0 {
		return failManifest(statePath, m, fmt.Sprintf("invalid or downgrade version transition %q -> %q", m.FromVersion, m.ToVersion))
	}

	// Eliminate TOCTOU: copy all untrusted staging/backup artifacts into a private 0700
	// directory owned by the helper's EUID using O_NOFOLLOW BEFORE verification, and
	// install/rollback exclusively from those private copies.
	workDir, err := os.MkdirTemp("", "claudy-apply-*")
	if err != nil {
		return failManifest(statePath, m, fmt.Sprintf("create private workdir: %v", err))
	}
	defer os.RemoveAll(workDir)
	if err := os.Chmod(workDir, 0o700); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("secure private workdir: %v", err))
	}

	privChecksums := filepath.Join(workDir, "checksums.txt")
	privSig := filepath.Join(workDir, "checksums.txt.sig")
	privStaged := filepath.Join(workDir, "staged.bin")
	privDBBackup := filepath.Join(workDir, "db.sqlite")
	privPrevBin := filepath.Join(workDir, "binary.prev")

	for _, pair := range [][2]string{
		{m.ChecksumsPath, privChecksums},
		{m.SignaturePath, privSig},
		{m.StagedPath, privStaged},
		{m.DBBackupPath, privDBBackup},
		{m.PrevBinaryPath, privPrevBin},
	} {
		if err := copyNoFollow(pair[0], pair[1], 0o600); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("snapshot %s into private dir: %v", filepath.Base(pair[0]), err))
		}
	}

	// Re-verify Ed25519 signature over the private copy of checksums.txt right before install!
	checksumsBytes, err := os.ReadFile(privChecksums)
	if err != nil {
		return failManifest(statePath, m, fmt.Sprintf("read private checksums.txt: %v", err))
	}
	sigBytes, err := os.ReadFile(privSig)
	if err != nil {
		return failManifest(statePath, m, fmt.Sprintf("read private checksums.txt.sig: %v", err))
	}
	if err := VerifyChecksumsSignature(checksumsBytes, sigBytes, opts.PubKey); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("pre-install signature re-verification failed: %v", err))
	}
	assetName := fmt.Sprintf("claudy-linux-%s", m.Arch)
	expectedSHA, err := ParseChecksum(checksumsBytes, assetName)
	if err != nil {
		return failManifest(statePath, m, fmt.Sprintf("parse checksum for %s: %v", assetName, err))
	}
	if err := VerifyFileSHA256(privStaged, expectedSHA); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("pre-install SHA-256 re-verification failed: %v", err))
	}
	if !opts.SkipELFCheck {
		if err := VerifyLinuxELF(privStaged, m.Arch); err != nil {
			return failManifest(statePath, m, fmt.Sprintf("pre-install ELF check failed: %v", err))
		}
	}

	// Refuse update without a verified SQLite backup!
	if err := db.VerifyBackupFile(ctx, privDBBackup); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("pre-install backup integrity check failed: %v", err))
	}

	// Capture original ownership & permissions so install and rollback preserve them.
	binOwner := captureOwnership(m.BinaryPath)
	dbOwner := captureOwnership(m.DBPath)
	s3Owner := captureOwnership(m.S3CredPath)
	sessOwner := captureOwnership(m.SessPath)
	envOwner := captureOwnership(m.EnvPath)
	stateOwner := captureOwnership(statePath)

	m.State = StateApplying
	if err := writeManifestAtomic(statePath, m); err != nil {
		return fmt.Errorf("persist applying state: %w", err)
	}
	stateOwner.apply(statePath, 0o600)

	if err := opts.ServiceCtl(ctx, "stop", m.ServiceName); err != nil {
		return failManifest(statePath, m, fmt.Sprintf("cannot stop service: %v", err))
	}

	// Atomically replace the binary strictly from our verified private copy.
	if err := atomicCopyReplace(privStaged, m.BinaryPath, binOwner, 0o755); err != nil {
		return rollbackAndReport(ctx, statePath, m, privPrevBin, privDBBackup, opts, binOwner, dbOwner, s3Owner, sessOwner, envOwner, stateOwner, fmt.Sprintf("binary swap failed: %v", err))
	}

	m.State = "verifying"
	_ = writeManifestAtomic(statePath, m)
	stateOwner.apply(statePath, 0o600)

	if err := opts.ServiceCtl(ctx, "start", m.ServiceName); err != nil {
		return rollbackAndReport(ctx, statePath, m, privPrevBin, privDBBackup, opts, binOwner, dbOwner, s3Owner, sessOwner, envOwner, stateOwner, fmt.Sprintf("service start failed: %v", err))
	}

	if err := waitReadyAndVersion(ctx, opts.HTTPClient, m.HealthURL, m.ReadyURL, m.InfoURL, m.ToVersion, opts.HealthTimeout, opts.PollInterval); err != nil {
		return rollbackAndReport(ctx, statePath, m, privPrevBin, privDBBackup, opts, binOwner, dbOwner, s3Owner, sessOwner, envOwner, stateOwner, fmt.Sprintf("post-update readiness check failed: %v", err))
	}

	// Keep the root-owned helper binary in sync from the same verified private copy.
	if opts.HelperPath != "" && opts.HelperPath != m.BinaryPath {
		helperOwner := captureOwnership(opts.HelperPath)
		_ = atomicCopyReplace(privStaged, opts.HelperPath, helperOwner, 0o755)
	}

	_ = os.Remove(m.StagedPath)
	_ = os.Remove(m.ChecksumsPath)
	_ = os.Remove(m.SignaturePath)
	m.State = StateSucceeded
	m.Error = ""
	m.CompletedAt = time.Now().UTC()
	if err := writeManifestAtomic(statePath, m); err != nil {
		return err
	}
	stateOwner.apply(statePath, 0o600)
	return nil
}

func failManifest(statePath string, m Manifest, reason string) error {
	stateOwner := captureOwnership(statePath)
	m.State = StateFailed
	m.Error = reason
	m.CompletedAt = time.Now().UTC()
	_ = writeManifestAtomic(statePath, m)
	stateOwner.apply(statePath, 0o600)
	return errors.New(reason)
}

func rollbackAndReport(
	ctx context.Context,
	statePath string,
	m Manifest,
	privPrevBin string,
	privDBBackup string,
	opts ApplyOptions,
	binOwner, dbOwner, s3Owner, sessOwner, envOwner, stateOwner fileOwnership,
	reason string,
) error {
	_ = opts.ServiceCtl(ctx, "stop", m.ServiceName)

	var rbErrs []string
	if privPrevBin != "" {
		if err := atomicCopyReplace(privPrevBin, m.BinaryPath, binOwner, 0o755); err != nil {
			rbErrs = append(rbErrs, "binary restore: "+err.Error())
		}
	}
	if privDBBackup != "" && m.DBPath != "" {
		if err := restoreSQLiteBackup(privDBBackup, m.DBPath, dbOwner); err != nil {
			rbErrs = append(rbErrs, "db restore: "+err.Error())
		}
	}
	if m.S3CredBackup != "" && m.S3CredPath != "" {
		if err := atomicCopyReplace(m.S3CredBackup, m.S3CredPath, s3Owner, 0o600); err != nil {
			rbErrs = append(rbErrs, "s3 credentials restore: "+err.Error())
		}
	}
	if m.SessBackupPath != "" && m.SessPath != "" {
		if err := atomicCopyReplace(m.SessBackupPath, m.SessPath, sessOwner, 0o600); err != nil {
			rbErrs = append(rbErrs, "session key restore: "+err.Error())
		}
	}
	if m.EnvBackupPath != "" && m.EnvPath != "" {
		if err := atomicCopyReplace(m.EnvBackupPath, m.EnvPath, envOwner, 0o600); err != nil {
			rbErrs = append(rbErrs, "env restore: "+err.Error())
		}
	}

	// Reset systemd failed state and StartLimitBurst counter before starting the restored binary.
	var resetNote string
	if err := opts.ServiceCtl(ctx, "reset-failed", m.ServiceName); err != nil {
		resetNote = "reset-failed warning: " + err.Error()
		fmt.Fprintf(os.Stderr, "updater rollback %s\n", resetNote)
	}

	restoredReady := false
	if err := opts.ServiceCtl(ctx, "start", m.ServiceName); err != nil {
		rbErrs = append(rbErrs, "service restart: "+err.Error())
	} else if err := waitReadyAndVersion(ctx, opts.HTTPClient, m.HealthURL, m.ReadyURL, m.InfoURL, m.FromVersion, opts.HealthTimeout, opts.PollInterval); err != nil {
		rbErrs = append(rbErrs, "restored service readiness check failed: "+err.Error())
	} else {
		restoredReady = true
	}

	_ = os.Remove(m.StagedPath)
	_ = os.Remove(m.ChecksumsPath)
	_ = os.Remove(m.SignaturePath)
	if restoredReady && len(rbErrs) == 0 {
		m.State = StateRolledBack
		m.Error = reason
		if resetNote != "" {
			m.Error += "; " + resetNote
		}
	} else {
		// Never report a clean rollback unless the previous service started and passed readiness/version checks.
		m.State = StateFailed
		if resetNote != "" {
			rbErrs = append([]string{resetNote}, rbErrs...)
		}
		m.Error = reason + "; rollback requires manual intervention: " + strings.Join(rbErrs, "; ")
	}
	m.CompletedAt = time.Now().UTC()
	_ = writeManifestAtomic(statePath, m)
	stateOwner.apply(statePath, 0o600)
	return errors.New(m.Error)
}

func waitReadyAndVersion(ctx context.Context, client *http.Client, healthURL, readyURL, infoURL, wantVersion string, timeout, interval time.Duration) error {
	want, err := ParseVersion(wantVersion)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := checkReadyOnce(ctx, client, healthURL, readyURL, infoURL, want); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("timed out waiting for readiness check")
	}
	return lastErr
}

func checkReadyOnce(ctx context.Context, client *http.Client, healthURL, readyURL, infoURL string, want SemVer) error {
	if err := checkHTTP200(ctx, client, healthURL); err != nil {
		return fmt.Errorf("health: %w", err)
	}
	// Check /api/ready (verifies DB readable, migrations applied, local storage accessible).
	if readyURL != "" {
		rreq, err := http.NewRequestWithContext(ctx, http.MethodGet, readyURL, nil)
		if err != nil {
			return err
		}
		rresp, err := client.Do(rreq)
		if err != nil {
			return fmt.Errorf("ready: %w", err)
		}
		var readyBody struct {
			Status string `json:"status"`
		}
		_ = json.NewDecoder(io.LimitReader(rresp.Body, 16<<10)).Decode(&readyBody)
		rresp.Body.Close()
		// Fall back gracefully only if rolling back to a pre-2.2.2 binary that lacks /api/ready (404).
		if rresp.StatusCode != http.StatusNotFound {
			if rresp.StatusCode != http.StatusOK || readyBody.Status != "ready" {
				return fmt.Errorf("ready check failed: status=%d body=%q", rresp.StatusCode, readyBody.Status)
			}
		}
	}

	ireq, err := http.NewRequestWithContext(ctx, http.MethodGet, infoURL, nil)
	if err != nil {
		return err
	}
	iresp, err := client.Do(ireq)
	if err != nil {
		return err
	}
	defer iresp.Body.Close()
	if iresp.StatusCode != http.StatusOK {
		return fmt.Errorf("info status %d", iresp.StatusCode)
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(iresp.Body, 64<<10)).Decode(&payload); err != nil {
		return fmt.Errorf("decode info: %w", err)
	}
	got, err := ParseVersion(payload.Version)
	if err != nil {
		return fmt.Errorf("invalid info version %q: %w", payload.Version, err)
	}
	if Compare(got, want) != 0 {
		return fmt.Errorf("running version %s does not match expected %s", got.String(), want.String())
	}
	return nil
}

func checkHTTP200(ctx context.Context, client *http.Client, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// RecoverStartup reconciles any persisted update-state.json after restart, rollback, or power loss.
func RecoverStartup(ctx context.Context, statePath string, database *db.DB, currentVersion string, logger *slog.Logger) {
	m, err := readManifest(statePath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && logger != nil {
			logger.Warn("cannot read update state on startup", "error", err)
		}
		return
	}

	updates := map[string]string{}
	curV, curErr := ParseVersion(currentVersion)
	toV, toErr := ParseVersion(m.ToVersion)

	switch m.State {
	case StateSucceeded:
		updates["update_last_result"] = fmt.Sprintf("Updated to v%s", m.ToVersion)
		updates["update_last_error"] = ""
		updates["update_available_version"] = ""
	case StateRolledBack:
		updates["update_last_result"] = fmt.Sprintf("Rolled back to v%s", m.FromVersion)
		updates["update_last_error"] = m.Error
	case StateFailed:
		updates["update_last_result"] = "Update failed"
		updates["update_last_error"] = m.Error
	default:
		// Power loss or interrupted update recovery.
		if curErr == nil && toErr == nil && Compare(curV, toV) == 0 {
			updates["update_last_result"] = fmt.Sprintf("Updated to v%s (recovered after interruption)", m.ToVersion)
			updates["update_last_error"] = ""
			updates["update_available_version"] = ""
		} else {
			updates["update_last_result"] = fmt.Sprintf("Recovered on v%s after interrupted update", currentVersion)
			updates["update_last_error"] = "Previous update was interrupted before completion"
		}
	}

	for _, tmp := range []string{m.StagedPath, m.ChecksumsPath, m.SignaturePath, m.TriggerFile} {
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}
	if database != nil && len(updates) > 0 {
		if err := database.SaveSettings(ctx, updates, nil); err != nil && logger != nil {
			logger.Warn("failed to persist recovered update status", "error", err)
		}
	}
	_ = os.Remove(statePath)
	if logger != nil {
		logger.Info("reconciled update state on startup", "previous_state", m.State, "result", updates["update_last_result"])
	}
}

func ensurePathWithin(target, baseDir string) error {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside %s", target, baseDir)
	}
	return nil
}

func restoreSQLiteBackup(backupPath, dbPath string, owner fileOwnership) error {
	dir := filepath.Dir(dbPath)
	staged, err := os.CreateTemp(dir, ".claudy-db-restore-*")
	if err != nil {
		return err
	}
	stagedPath := staged.Name()
	if err := copyFileContents(backupPath, staged); err != nil {
		staged.Close()
		_ = os.Remove(stagedPath)
		return err
	}
	if err := staged.Sync(); err != nil {
		staged.Close()
		_ = os.Remove(stagedPath)
		return err
	}
	if err := staged.Close(); err != nil {
		_ = os.Remove(stagedPath)
		return err
	}
	owner.apply(stagedPath, 0o600)
	// Remove stale WAL/SHM files from the failed run before swapping DB.
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
	if err := os.Rename(stagedPath, dbPath); err != nil {
		_ = os.Remove(stagedPath)
		return err
	}
	return syncDir(dir)
}

func atomicCopyReplace(src, dst string, owner fileOwnership, fallbackMode os.FileMode) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".claudy-swap-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := copyFileContents(src, tmp); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	owner.apply(tmpPath, fallbackMode)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return syncDir(dir)
}

func copyFileContents(src string, dst *os.File) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(dst, in)
	return err
}

func copyFileToPath(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if err := copyFileContents(src, out); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// copyNoFollow opens src with O_NOFOLLOW, verifies it is a regular file, and copies it to dst.
func copyNoFollow(src, dst string, mode os.FileMode) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", src)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func checkParentDirSafety(targetPath string, requireRootOnly bool) error {
	dir := filepath.Dir(targetPath)
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: parent directory %s", ErrSymlinkNotAllowed, dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("parent %s is not a directory", dir)
	}
	perm := info.Mode().Perm()
	if perm&0o002 != 0 {
		return fmt.Errorf("parent directory %s is world-writable (%04o)", dir, perm)
	}
	if requireRootOnly {
		if perm&0o022 != 0 {
			return fmt.Errorf("helper parent directory %s must not be group/world-writable (%04o)", dir, perm)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			return fmt.Errorf("helper parent directory %s must be owned by root (uid=0, got %d)", dir, st.Uid)
		}
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	return d.Sync()
}

func readManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func writeManifestAtomic(path string, m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".update-state-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return syncDir(dir)
}
