package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"macshot-go/internal/db"
)

// TestF07RollbackFailsWhenRestoredServiceUnhealthy verifies that ApplyUpdate does not mark
// StateRolledBack when the restored service fails readiness/version verification.
func TestF07RollbackFailsWhenRestoredServiceUnhealthy(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "claudy")
	dbPath := filepath.Join(dir, "claudy.db")
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stagedPath := filepath.Join(backupDir, "staged.bin")
	checksumsPath := filepath.Join(backupDir, "checksums.txt")
	sigPath := filepath.Join(backupDir, "checksums.txt.sig")
	statePath := filepath.Join(backupDir, "update-state.json")

	if err := os.WriteFile(binPath, []byte("old-binary-v2.6.13"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a valid SQLite DB so BackupExisting succeeds before rollback.
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	newBin := append(makeMinimalELF64(62), []byte("claudy-2.6.14")...)
	if err := os.WriteFile(stagedPath, newBin, 0o755); err != nil {
		t.Fatal(err)
	}
	prevBinPath := filepath.Join(backupDir, "prev-bin")
	if err := os.WriteFile(prevBinPath, []byte("old-binary-v2.6.13"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbBackupPath := filepath.Join(backupDir, "prev-db.sqlite")
	if err := db.BackupExisting(context.Background(), dbPath, dbBackupPath); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(newBin)
	checksums := hex.EncodeToString(sum[:]) + "  claudy-linux-amd64\n"
	if err := os.WriteFile(checksumsPath, []byte(checksums), 0o600); err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, []byte(checksums))
	if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Health server always returns 503 (restored service fails to come up).
	unhealthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unhealthySrv.Close()

	m := &Manifest{
		State:          "pending_apply",
		FromVersion:    "2.6.13",
		ToVersion:      "2.6.14",
		Arch:           "amd64",
		StagedPath:     stagedPath,
		ChecksumsPath:  checksumsPath,
		SignaturePath:  sigPath,
		BinaryPath:     binPath,
		DBPath:         dbPath,
		BackupDir:      backupDir,
		PrevBinaryPath: prevBinPath,
		DBBackupPath:   dbBackupPath,
		ServiceName:    "claudy-test",
		HealthURL:      unhealthySrv.URL + "/api/health",
		ReadyURL:       unhealthySrv.URL + "/api/ready",
		InfoURL:        unhealthySrv.URL + "/api/info",
		ExpectedSHA256: hex.EncodeToString(sum[:]),
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	startCalls := 0
	opts := ApplyOptions{
		ServiceName:   "claudy-test",
		BinaryPath:    binPath,
		DBPath:        dbPath,
		BackupDir:     backupDir,
		PubKey:        pub,
		HTTPClient:    unhealthySrv.Client(),
		HealthTimeout: 120 * time.Millisecond,
		PollInterval:  30 * time.Millisecond,
		ServiceCtl: func(ctx context.Context, action, service string) error {
			if action == "start" {
				startCalls++
				if startCalls == 1 {
					return errors.New("new version failed to start")
				}
			}
			return nil
		},
	}

	err = ApplyUpdate(context.Background(), statePath, opts)
	if err == nil {
		t.Fatalf("expected ApplyUpdate to return error when rollback readiness fails")
	}
	t.Logf("ApplyUpdate returned: %v", err)

	afterBytes, readErr := os.ReadFile(statePath)
	if readErr != nil {
		t.Fatalf("read statePath: %v", readErr)
	}
	var after Manifest
	if err := json.Unmarshal(afterBytes, &after); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if after.State != StateFailed {
		t.Fatalf("expected state=%q when restored service fails readiness, got %q (error=%q)", StateFailed, after.State, after.Error)
	}
	if !strings.Contains(after.Error, "manual intervention") {
		t.Fatalf("expected manual intervention message in manifest error, got %q", after.Error)
	}
	restoredBytes, _ := os.ReadFile(binPath)
	if string(restoredBytes) != "old-binary-v2.6.13" {
		t.Fatalf("expected old binary restored on disk, got %q", string(restoredBytes))
	}
}

// TestRollbackResetsFailedStateBeforeRestart verifies that rollback invokes reset-failed
// before restarting the restored service and preserves any reset-failed warning without
// failing an otherwise healthy rollback.
func TestRollbackResetsFailedStateBeforeRestart(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "claudy")
	dbPath := filepath.Join(dir, "claudy.db")
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stagedPath := filepath.Join(backupDir, "staged.bin")
	checksumsPath := filepath.Join(backupDir, "checksums.txt")
	sigPath := filepath.Join(backupDir, "checksums.txt.sig")
	statePath := filepath.Join(backupDir, "update-state.json")

	if err := os.WriteFile(binPath, []byte("old-binary-v2.6.13"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	newBin := append(makeMinimalELF64(62), []byte("claudy-2.6.14")...)
	if err := os.WriteFile(stagedPath, newBin, 0o755); err != nil {
		t.Fatal(err)
	}
	prevBinPath := filepath.Join(backupDir, "prev-bin")
	if err := os.WriteFile(prevBinPath, []byte("old-binary-v2.6.13"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbBackupPath := filepath.Join(backupDir, "prev-db.sqlite")
	if err := db.BackupExisting(context.Background(), dbPath, dbBackupPath); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(newBin)
	checksums := hex.EncodeToString(sum[:]) + "  claudy-linux-amd64\n"
	if err := os.WriteFile(checksumsPath, []byte(checksums), 0o600); err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, []byte(checksums))
	if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	readySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/ready":
			_, _ = w.Write([]byte(`{"status":"ready","version":"2.6.13"}`))
		case "/api/info":
			_, _ = w.Write([]byte(`{"version":"2.6.13"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer readySrv.Close()

	m := &Manifest{
		State:          "pending_apply",
		FromVersion:    "2.6.13",
		ToVersion:      "2.6.14",
		Arch:           "amd64",
		StagedPath:     stagedPath,
		ChecksumsPath:  checksumsPath,
		SignaturePath:  sigPath,
		BinaryPath:     binPath,
		DBPath:         dbPath,
		BackupDir:      backupDir,
		PrevBinaryPath: prevBinPath,
		DBBackupPath:   dbBackupPath,
		ServiceName:    "claudy-test",
		HealthURL:      readySrv.URL + "/api/health",
		ReadyURL:       readySrv.URL + "/api/ready",
		InfoURL:        readySrv.URL + "/api/info",
		ExpectedSHA256: hex.EncodeToString(sum[:]),
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	var actions []string
	startCalls := 0
	opts := ApplyOptions{
		ServiceName:   "claudy-test",
		BinaryPath:    binPath,
		DBPath:        dbPath,
		BackupDir:     backupDir,
		PubKey:        pub,
		HTTPClient:    readySrv.Client(),
		HealthTimeout: 300 * time.Millisecond,
		PollInterval:  20 * time.Millisecond,
		ServiceCtl: func(ctx context.Context, action, service string) error {
			actions = append(actions, action)
			switch action {
			case "start":
				startCalls++
				if startCalls == 1 {
					return errors.New("new version hit StartLimitBurst")
				}
			case "reset-failed":
				return errors.New("unit not loaded in failed state")
			}
			return nil
		},
	}

	if err := ApplyUpdate(context.Background(), statePath, opts); err == nil {
		t.Fatal("expected rollback error from ApplyUpdate")
	}

	// Verify exact action order: stop -> start (fail) -> stop -> reset-failed -> start (restored)
	want := []string{"stop", "start", "stop", "reset-failed", "start"}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected service action order: got %v, want %v", actions, want)
	}

	afterBytes, readErr := os.ReadFile(statePath)
	if readErr != nil {
		t.Fatalf("read statePath: %v", readErr)
	}
	var after Manifest
	if err := json.Unmarshal(afterBytes, &after); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if after.State != StateRolledBack {
		t.Fatalf("expected state=%q after healthy rollback with reset-failed warning, got %q (error=%q)", StateRolledBack, after.State, after.Error)
	}
	if !strings.Contains(after.Error, "reset-failed warning") {
		t.Fatalf("expected reset-failed diagnostic warning to be preserved, got %q", after.Error)
	}
}
