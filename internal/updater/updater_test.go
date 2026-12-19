package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"macshot-go/internal/config"
	"macshot-go/internal/db"
)

func TestSemVerOrderingAndModes(t *testing.T) {
	ordered := []string{
		"2.2.0",
		"2.2.1-alpha.1",
		"2.2.1-beta.1",
		"2.2.1-rc.1",
		"2.2.1",
		"2.2.1-hotfix.1",
		"2.2.1-hotfix.2",
		"2.2.2-rc.1",
		"2.2.2",
		"2.2.2-hotfix.1",
		"2.3.0",
		"3.0.0",
	}
	parsed := make([]SemVer, len(ordered))
	for i, s := range ordered {
		v, err := ParseVersion("v" + s)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", s, err)
		}
		parsed[i] = v
		if v.String() != s {
			t.Fatalf("normalized %q != %q", v.String(), s)
		}
	}

	for i := range parsed {
		if Compare(parsed[i], parsed[i]) != 0 {
			t.Fatalf("expected %s == %s", parsed[i], parsed[i])
		}
		for j := i + 1; j < len(parsed); j++ {
			if Compare(parsed[i], parsed[j]) >= 0 {
				t.Fatalf("expected %s < %s", parsed[i], parsed[j])
			}
			if Compare(parsed[j], parsed[i]) <= 0 {
				t.Fatalf("expected %s > %s", parsed[j], parsed[i])
			}
		}
	}

	// Patch vs minor/major & prerelease classification
	v221, _ := ParseVersion("2.2.1")
	v221hf, _ := ParseVersion("2.2.1-hotfix.1")
	v222rc, _ := ParseVersion("2.2.2-rc.1")
	v222, _ := ParseVersion("2.2.2")
	v230, _ := ParseVersion("2.3.0")

	if !IsPatchUpdate(v221, v221hf) {
		t.Fatal("2.2.1 -> 2.2.1-hotfix.1 should be a patch update")
	}
	if !IsPatchUpdate(v221hf, v222) {
		t.Fatal("2.2.1-hotfix.1 -> 2.2.2 should be a patch update")
	}
	if IsPatchUpdate(v221hf, v221) {
		t.Fatal("2.2.1-hotfix.1 -> 2.2.1 is a downgrade and must not be a patch update")
	}
	if IsPatchUpdate(v221, v222rc) || IsStableUpdate(v221, v222rc) {
		t.Fatal("prerelease 2.2.2-rc.1 must not trigger stable/patch auto-update")
	}
	if IsPatchUpdate(v222, v230) {
		t.Fatal("2.2.2 -> 2.3.0 is a minor update, not a patch update")
	}
	if !IsStableUpdate(v222, v230) {
		t.Fatal("2.2.2 -> 2.3.0 should be a stable update")
	}
}

func TestSignatureChecksumAndURLValidation(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)

	payload := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  claudy-linux-amd64\n")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))

	if err := VerifyChecksumsSignature(payload, []byte(sig), pub); err != nil {
		t.Fatalf("expected valid signature: %v", err)
	}
	if err := VerifyChecksumsSignature(payload, []byte(sig), otherPub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature with wrong key, got %v", err)
	}
	tampered := append([]byte(nil), payload...)
	tampered[0] = 'f'
	if err := VerifyChecksumsSignature(tampered, []byte(sig), pub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on tampered checksums, got %v", err)
	}
	if err := VerifyChecksumsSignature(payload, []byte("not-base64!!!"), pub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on corrupt sig, got %v", err)
	}
	if _, err := ParsePublicKey(""); !errors.Is(err, ErrNoSigningKey) {
		t.Fatalf("expected ErrNoSigningKey for empty key, got %v", err)
	}

	gotSum, err := ParseChecksum(payload, "claudy-linux-amd64")
	if err != nil || gotSum != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("ParseChecksum failed: %q err=%v", gotSum, err)
	}
	if _, err := ParseChecksum(payload, "claudy-linux-arm64"); !errors.Is(err, ErrChecksumNotFound) {
		t.Fatalf("expected ErrChecksumNotFound, got %v", err)
	}

	// Trusted URL checks
	for _, good := range []string{
		"https://api.github.com/repos/lux0ra/claudy/releases",
		"https://github.com/lux0ra/claudy/releases/download/v2.2.2/claudy-linux-amd64",
		"https://objects.githubusercontent.com/github-production-release-asset-123/asset",
	} {
		if err := TrustedDownloadURL(good); err != nil {
			t.Fatalf("expected trusted URL %q, got %v", good, err)
		}
	}
	for _, bad := range []string{
		"http://github.com/lux0ra/claudy/releases/download/v2.2.2/claudy-linux-amd64",
		"https://github.com/evil/claudy/releases/download/v2.2.2/claudy-linux-amd64",
		"https://api.github.com/repos/evil/claudy/releases",
		"https://evil.example.com/claudy-linux-amd64",
	} {
		if err := TrustedDownloadURL(bad); !errors.Is(err, ErrUntrustedHost) {
			t.Fatalf("expected ErrUntrustedHost for %q, got %v", bad, err)
		}
	}
}

func makeMinimalELF64(machine uint16) []byte {
	buf := make([]byte, 64)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2 // ELFCLASS64
	buf[5] = 1 // ELFDATA2LSB
	buf[6] = 1 // EV_CURRENT
	binary.LittleEndian.PutUint16(buf[16:18], 2) // ET_EXEC
	binary.LittleEndian.PutUint16(buf[18:20], machine)
	binary.LittleEndian.PutUint32(buf[20:24], 1)
	return buf
}

func TestVerifyLinuxELF(t *testing.T) {
	dir := t.TempDir()
	amd := filepath.Join(dir, "amd64")
	arm := filepath.Join(dir, "arm64")
	bad := filepath.Join(dir, "bad")
	_ = os.WriteFile(amd, makeMinimalELF64(62), 0o700)
	_ = os.WriteFile(arm, makeMinimalELF64(183), 0o700)
	_ = os.WriteFile(bad, []byte("not an elf binary"), 0o700)

	if err := VerifyLinuxELF(amd, "amd64"); err != nil {
		t.Fatalf("amd64 ELF should pass: %v", err)
	}
	if err := VerifyLinuxELF(arm, "arm64"); err != nil {
		t.Fatalf("arm64 ELF should pass: %v", err)
	}
	if err := VerifyLinuxELF(amd, "arm64"); !errors.Is(err, ErrIncompatibleBuild) {
		t.Fatalf("expected ErrIncompatibleBuild for arch mismatch, got %v", err)
	}
	if err := VerifyLinuxELF(bad, "amd64"); !errors.Is(err, ErrIncompatibleBuild) {
		t.Fatalf("expected ErrIncompatibleBuild for non-ELF, got %v", err)
	}
}

func setupTestUpdaterEnv(t *testing.T, curVer string) (*db.DB, config.Config, string, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "claudy.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	// Seed a token and a setting to verify preservation across update/rollback.
	ctx := context.Background()
	if err := database.SaveSettings(ctx, map[string]string{
		"storage_mode":        "local",
		"s3_credentials_file": ".claudy-s3-test.json",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claudy-s3-test.json"), []byte(`{"k":"v"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.key"), []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("STORAGE_MODE=local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateAPIToken(ctx, db.APIToken{
		ID:        "tok1",
		Name:      "MacShot",
		Prefix:    "cld_test",
		TokenHash: "deadbeef",
		Scopes:    "upload",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	exePath := filepath.Join(dir, "claudy")
	if err := os.WriteFile(exePath, []byte("old-binary-v"+curVer), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		ListenAddr:        "127.0.0.1:18081",
		DBPath:            dbPath,
		BackupDir:         filepath.Join(dir, "backups"),
		SessionSecretFile: filepath.Join(dir, "session.key"),
		UpdateServiceName: "macshot-go",
		UpdateTriggerFile: filepath.Join(dir, ".update-trigger"),
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return database, cfg, exePath, pub, priv
}

func TestCheckPreventsReofferingInstalledAndHandlesNetworkError(t *testing.T) {
	database, cfg, exePath, pub, _ := setupTestUpdaterEnv(t, "2.2.1-hotfix.1")

	var failMode atomic.Bool
	var remoteTag atomic.Value
	remoteTag.Store("v2.2.1-hotfix.1")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode([]githubRelease{
			{TagName: "v2.2.2-rc.1", Prerelease: true, Body: "rc"},
			{TagName: remoteTag.Load().(string), Body: "release notes"},
			{TagName: "v2.2.1", Body: "older"},
		})
	}))
	defer ts.Close()

	mgr := NewManager(database, cfg, nil)
	mgr.apiBaseURL = ts.URL
	mgr.currentVersion = "2.2.1-hotfix.1"
	mgr.goos = "linux"
	mgr.goarch = "amd64"
	mgr.exePath = exePath
	mgr.pubKey = pub
	mgr.skipHostCheck = true

	// 1. Same version installed -> must NOT offer update, and MUST return idle/checking=false.
	st, err := mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if st.UpdateAvailable || st.AvailableVersion != "" {
		t.Fatalf("must not re-offer installed version: %+v", st)
	}
	if st.Checking || st.State != StateIdle || st.Message != "" {
		t.Fatalf("Check() must return idle/checking=false after completion, got checking=%v state=%q msg=%q", st.Checking, st.State, st.Message)
	}
	if st.Mode != ModeNotify {
		t.Fatalf("default mode should be notify, got %q", st.Mode)
	}

	// 2. Newer stable version -> offered with notes, state still idle.
	remoteTag.Store("v2.2.2")
	st, err = mgr.Check(context.Background())
	if err != nil {
		t.Fatalf("Check newer: %v", err)
	}
	if !st.UpdateAvailable || st.AvailableVersion != "2.2.2" || st.ReleaseNotes != "release notes" || st.Checking || st.State != StateIdle {
		t.Fatalf("expected 2.2.2 available with idle state, got %+v", st)
	}

	// 3. Network error -> returns error, persists last_error, and still clears checking=false / state=idle.
	failMode.Store(true)
	st, err = mgr.Check(context.Background())
	if err == nil || st.LastError == "" || st.Checking || st.State != StateIdle {
		t.Fatalf("expected error with idle/checking=false on upstream 502, got st=%+v err=%v", st, err)
	}
}

func TestEndToEndUpdateSuccessAndRollback(t *testing.T) {
	for _, tc := range []struct {
		name           string
		healthSucceeds bool
		wantState      string
		wantBinPrefix  string
	}{
		{name: "success", healthSucceeds: true, wantState: StateSucceeded, wantBinPrefix: "\x7fELF"},
		{name: "rollback_on_health_failure", healthSucceeds: false, wantState: StateRolledBack, wantBinPrefix: "old-binary-v2.2.1-hotfix.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, cfg, exePath, pub, priv := setupTestUpdaterEnv(t, "2.2.1-hotfix.1")

			newBin := append(makeMinimalELF64(62), []byte("claudy-2.2.2-payload")...)
			sum := sha256.Sum256(newBin)
			sumHex := hex.EncodeToString(sum[:])
			checksumsTxt := fmt.Sprintf("%s  claudy-linux-amd64\n", sumHex)
			sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(checksumsTxt)))

			var runningVer atomic.Value
			runningVer.Store("2.2.1-hotfix.1")
			var healthy atomic.Bool
			healthy.Store(true)

			// Mock local Claudy health/info server.
			localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !healthy.Load() {
					http.Error(w, "unhealthy", http.StatusServiceUnavailable)
					return
				}
				switch r.URL.Path {
				case "/api/health":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"status":"ok"}`))
				case "/api/ready":
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready", "version": runningVer.Load().(string)})
				case "/api/info":
					_ = json.NewEncoder(w).Encode(map[string]string{"version": runningVer.Load().(string)})
				}
			}))
			defer localSrv.Close()
			cfg.ListenAddr = strings.TrimPrefix(localSrv.URL, "http://")

			// Mock GitHub Releases + asset server.
			var ghSrv *httptest.Server
			ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/lux0ra/claudy/releases":
					_ = json.NewEncoder(w).Encode([]githubRelease{{
						TagName: "v2.2.2",
						Body:    "Claudy 2.2.2 changelog",
						HTMLURL: "https://github.com/lux0ra/claudy/releases/tag/v2.2.2",
						Assets: []githubAsset{
							{Name: "claudy-linux-amd64", Size: int64(len(newBin)), BrowserDownloadURL: ghSrv.URL + "/assets/claudy-linux-amd64"},
							{Name: "checksums.txt", Size: int64(len(checksumsTxt)), BrowserDownloadURL: ghSrv.URL + "/assets/checksums.txt"},
							{Name: "checksums.txt.sig", Size: int64(len(sigB64)), BrowserDownloadURL: ghSrv.URL + "/assets/checksums.txt.sig"},
						},
					}})
				case "/assets/claudy-linux-amd64":
					_, _ = w.Write(newBin)
				case "/assets/checksums.txt":
					_, _ = w.Write([]byte(checksumsTxt))
				case "/assets/checksums.txt.sig":
					_, _ = w.Write([]byte(sigB64))
				default:
					http.NotFound(w, r)
				}
			}))
			defer ghSrv.Close()

			mgr := NewManager(database, cfg, nil)
			mgr.apiBaseURL = ghSrv.URL
			mgr.currentVersion = "2.2.1-hotfix.1"
			mgr.goos = "linux"
			mgr.goarch = "amd64"
			mgr.exePath = exePath
			mgr.pubKey = pub
			mgr.skipHostCheck = true
			mgr.skipVerExec = true // fake ELF cannot be executed on host OS

			done := make(chan error, 1)
			mgr.applyHook = func(ctx context.Context, statePath string) error {
				err := ApplyUpdate(ctx, statePath, ApplyOptions{
					ServiceName:   "macshot-go",
					BinaryPath:    exePath,
					DBPath:        cfg.DBPath,
					BackupDir:     cfg.BackupDir,
					PubKey:        pub,
					HealthTimeout: 400 * time.Millisecond,
					PollInterval:  30 * time.Millisecond,
					ServiceCtl: func(ctx context.Context, action, service string) error {
						if service != "macshot-go" {
							return fmt.Errorf("unexpected service name %q", service)
						}
						if action == "start" {
							data, _ := os.ReadFile(exePath)
							if strings.HasPrefix(string(data), "\x7fELF") {
								if tc.healthSucceeds {
									runningVer.Store("2.2.2")
									healthy.Store(true)
								} else {
									// Simulate corrupted DB + failing health on new version.
									_ = os.WriteFile(cfg.DBPath+"-wal", []byte("corrupt-wal"), 0o600)
									healthy.Store(false)
								}
							} else {
								runningVer.Store("2.2.1-hotfix.1")
								healthy.Store(true)
							}
						}
						return nil
					},
				})
				done <- err
				return err
			}

			if err := mgr.StartInstall(context.Background()); err != nil {
				t.Fatalf("StartInstall: %v", err)
			}
			applyErr := <-done
			if tc.healthSucceeds && applyErr != nil {
				t.Fatalf("expected successful apply, got %v", applyErr)
			}
			if !tc.healthSucceeds && applyErr == nil {
				t.Fatal("expected rollback error when health fails")
			}

			m, err := readManifest(mgr.StatePath())
			if err != nil {
				t.Fatalf("readManifest: %v", err)
			}
			if m.State != tc.wantState {
				t.Fatalf("manifest state = %q, want %q", m.State, tc.wantState)
			}

			binBytes, err := os.ReadFile(exePath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(binBytes), tc.wantBinPrefix) {
				t.Fatalf("binary prefix mismatch: got %q", string(binBytes[:min(24, len(binBytes))]))
			}

			// Verify startup recovery & preservation of DB tokens/settings.
			if !tc.healthSucceeds {
				if _, err := os.Stat(cfg.DBPath + "-wal"); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("stale WAL file should be removed during rollback")
				}
			}
			// Re-open DB to verify integrity after backup/restore.
			reopened, err := db.Open(cfg.DBPath)
			if err != nil {
				t.Fatalf("reopen DB: %v", err)
			}
			defer reopened.Close()

			bootVer := "2.2.2"
			if !tc.healthSucceeds {
				bootVer = "2.2.1-hotfix.1"
			}
			RecoverStartup(context.Background(), mgr.StatePath(), reopened, bootVer, nil)

			tokens, err := reopened.ListAPITokens(context.Background())
			if err != nil || len(tokens) != 1 || tokens[0].Name != "MacShot" {
				t.Fatalf("API tokens not preserved: %+v err=%v", tokens, err)
			}
			settings, _ := reopened.GetAllSettings(context.Background())
			if settings["storage_mode"] != "local" {
				t.Fatalf("storage_mode not preserved: %v", settings["storage_mode"])
			}
			if tc.healthSucceeds && !strings.Contains(settings["update_last_result"], "Updated to v2.2.2") {
				t.Fatalf("unexpected update_last_result: %q", settings["update_last_result"])
			}
			if !tc.healthSucceeds && !strings.Contains(settings["update_last_result"], "Rolled back to v2.2.1-hotfix.1") {
				t.Fatalf("unexpected rollback update_last_result: %q", settings["update_last_result"])
			}
		})
	}
}

func TestRecoverStartupAfterPowerLoss(t *testing.T) {
	database, cfg, _, _, _ := setupTestUpdaterEnv(t, "2.2.1-hotfix.1")
	statePath := filepath.Join(filepath.Dir(cfg.DBPath), "update-state.json")
	staged := filepath.Join(filepath.Dir(cfg.DBPath), "partial.tmp")
	_ = os.WriteFile(staged, []byte("partial"), 0o600)

	_ = writeManifestAtomic(statePath, Manifest{
		State:       "verifying",
		FromVersion: "2.2.1-hotfix.1",
		ToVersion:   "2.2.2",
		StagedPath:  staged,
	})

	// Simulate power loss where old binary came back up.
	RecoverStartup(context.Background(), statePath, database, "2.2.1-hotfix.1", nil)
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("leftover staged file should be cleaned up on recovery")
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("state file should be removed after recovery")
	}
	settings, _ := database.GetAllSettings(context.Background())
	if !strings.Contains(settings["update_last_error"], "interrupted") {
		t.Fatalf("expected interrupted recovery message, got %q", settings["update_last_error"])
	}
}

func TestApplyUpdateSecurityBoundaries(t *testing.T) {
	database, cfg, exePath, pub, priv := setupTestUpdaterEnv(t, "2.2.1-hotfix.1")
	dir := filepath.Dir(cfg.DBPath)
	bDir := filepath.Join(cfg.BackupDir, "update-test")
	sDir := filepath.Join(cfg.BackupDir, "staging")
	_ = os.MkdirAll(bDir, 0o700)
	_ = os.MkdirAll(sDir, 0o700)

	newBin := append(makeMinimalELF64(62), []byte("claudy-2.2.2")...)
	sum := sha256.Sum256(newBin)
	sumHex := hex.EncodeToString(sum[:])
	checksumsTxt := fmt.Sprintf("%s  claudy-linux-amd64\n", sumHex)
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(checksumsTxt)))

	staged := filepath.Join(sDir, "claudy-linux-amd64-2.2.2.tmp")
	csPath := filepath.Join(sDir, "checksums.txt")
	sigPath := filepath.Join(sDir, "checksums.txt.sig")
	prevBin := filepath.Join(bDir, "binary.prev")
	dbBak := filepath.Join(bDir, "db.sqlite")
	_ = os.WriteFile(staged, newBin, 0o700)
	_ = os.WriteFile(csPath, []byte(checksumsTxt), 0o600)
	_ = os.WriteFile(sigPath, []byte(sigB64), 0o600)
	_ = os.WriteFile(prevBin, []byte("old-binary"), 0o700)
	if err := database.Backup(context.Background(), dbBak); err != nil {
		t.Fatal(err)
	}

	statePath := filepath.Join(dir, "update-state.json")
	baseManifest := Manifest{
		State:          "pending_apply",
		FromVersion:    "2.2.1-hotfix.1",
		ToVersion:      "2.2.2",
		Arch:           "amd64",
		BinaryPath:     exePath,
		StagedPath:     staged,
		ChecksumsPath:  csPath,
		SignaturePath:  sigPath,
		ExpectedSHA256: sumHex,
		DBPath:         cfg.DBPath,
		BackupDir:      bDir,
		PrevBinaryPath: prevBin,
		DBBackupPath:   dbBak,
		ServiceName:    "macshot-go",
	}

	var svcCalled atomic.Bool
	noStopCtl := func(ctx context.Context, action, service string) error {
		svcCalled.Store(true)
		return nil
	}

	// 1. Tampered signature right before ApplyUpdate must be rejected BEFORE stopping service.
	_ = os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))), 0o600)
	_ = writeManifestAtomic(statePath, baseManifest)
	if err := ApplyUpdate(context.Background(), statePath, ApplyOptions{
		ServiceName: "macshot-go", BinaryPath: exePath, DBPath: cfg.DBPath, BackupDir: cfg.BackupDir,
		PubKey: pub, ServiceCtl: noStopCtl,
	}); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("expected signature re-verification failure, got %v", err)
	}
	if svcCalled.Load() {
		t.Fatal("service must NOT be stopped when signature re-verification fails")
	}
	_ = os.WriteFile(sigPath, []byte(sigB64), 0o600)

	// 2. Symlinked staged file must be rejected.
	symPath := filepath.Join(sDir, "sym.tmp")
	_ = os.Symlink(staged, symPath)
	mSym := baseManifest
	mSym.StagedPath = symPath
	_ = writeManifestAtomic(statePath, mSym)
	if err := ApplyUpdate(context.Background(), statePath, ApplyOptions{
		ServiceName: "macshot-go", BinaryPath: exePath, DBPath: cfg.DBPath, BackupDir: cfg.BackupDir,
		PubKey: pub, ServiceCtl: noStopCtl,
	}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}

	// 3. Corrupted SQLite backup must block update BEFORE stopping service.
	badBak := filepath.Join(bDir, "corrupt.sqlite")
	_ = os.WriteFile(badBak, []byte("not a valid sqlite database"), 0o600)
	mBadBak := baseManifest
	mBadBak.DBBackupPath = badBak
	_ = writeManifestAtomic(statePath, mBadBak)
	if err := ApplyUpdate(context.Background(), statePath, ApplyOptions{
		ServiceName: "macshot-go", BinaryPath: exePath, DBPath: cfg.DBPath, BackupDir: cfg.BackupDir,
		PubKey: pub, ServiceCtl: noStopCtl,
	}); err == nil || !strings.Contains(err.Error(), "backup integrity") {
		t.Fatalf("expected backup integrity rejection, got %v", err)
	}
	if svcCalled.Load() {
		t.Fatal("service must NOT be stopped when SQLite backup is invalid")
	}

	// 4. /api/ready failure (even when /api/health returns 200) must trigger rollback.
	readyFailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			w.WriteHeader(http.StatusOK)
		case "/api/ready":
			http.Error(w, "not ready", http.StatusServiceUnavailable)
		case "/api/info":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "2.2.2"})
		}
	}))
	defer readyFailSrv.Close()

	mReady := baseManifest
	mReady.HealthURL = readyFailSrv.URL + "/api/health"
	mReady.ReadyURL = readyFailSrv.URL + "/api/ready"
	mReady.InfoURL = readyFailSrv.URL + "/api/info"
	_ = writeManifestAtomic(statePath, mReady)
	err := ApplyUpdate(context.Background(), statePath, ApplyOptions{
		ServiceName: "macshot-go", BinaryPath: exePath, DBPath: cfg.DBPath, BackupDir: cfg.BackupDir,
		PubKey: pub, HealthTimeout: 150 * time.Millisecond, PollInterval: 25 * time.Millisecond,
		ServiceCtl: func(ctx context.Context, action, service string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "readiness") {
		t.Fatalf("expected readiness failure & rollback, got %v", err)
	}
	gotBin, _ := os.ReadFile(exePath)
	if string(gotBin) != "old-binary" {
		t.Fatalf("expected binary rolled back to old-binary, got %q", string(gotBin))
	}

	// 5. TOCTOU protection: overwriting staged file DURING stop must NOT alter the installed binary.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			w.WriteHeader(http.StatusOK)
		case "/api/ready":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready", "version": "2.2.2"})
		case "/api/info":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "2.2.2"})
		}
	}))
	defer okSrv.Close()

	_ = os.WriteFile(staged, newBin, 0o700)
	_ = os.WriteFile(csPath, []byte(checksumsTxt), 0o600)
	_ = os.WriteFile(sigPath, []byte(sigB64), 0o600)
	mTOCTOU := baseManifest
	mTOCTOU.HealthURL = okSrv.URL + "/api/health"
	mTOCTOU.ReadyURL = okSrv.URL + "/api/ready"
	mTOCTOU.InfoURL = okSrv.URL + "/api/info"
	_ = writeManifestAtomic(statePath, mTOCTOU)

	err = ApplyUpdate(context.Background(), statePath, ApplyOptions{
		ServiceName: "macshot-go", BinaryPath: exePath, DBPath: cfg.DBPath, BackupDir: cfg.BackupDir,
		PubKey: pub, HealthTimeout: 500 * time.Millisecond, PollInterval: 25 * time.Millisecond,
		ServiceCtl: func(ctx context.Context, action, service string) error {
			if action == "stop" {
				// Attacker swaps staged file in staging dir right before install!
				_ = os.WriteFile(staged, []byte("EVIL-PAYLOAD-SWAPPED-AFTER-VERIFY"), 0o700)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected TOCTOU-safe update to succeed, got %v", err)
	}
	installed, _ := os.ReadFile(exePath)
	if string(installed) != string(newBin) {
		t.Fatalf("TOCTOU attack succeeded! Installed binary did not match verified bytes")
	}

	// 6. World-writable parent directory must be rejected.
	wwDir := filepath.Join(t.TempDir(), "world-writable")
	_ = os.MkdirAll(wwDir, 0o777)
	_ = os.Chmod(wwDir, 0o777)
	wwBin := filepath.Join(wwDir, "claudy")
	_ = os.WriteFile(wwBin, []byte("old"), 0o755)
	if err := checkParentDirSafety(wwBin, false); err == nil || !strings.Contains(err.Error(), "world-writable") {
		t.Fatalf("expected world-writable parent dir rejection, got %v", err)
	}
}

type mockMaint struct {
	active atomic.Bool
}

func (m *mockMaint) EnterMaintenance(ctx context.Context) error {
	m.active.Store(true)
	return nil
}

func (m *mockMaint) ExitMaintenance() {
	m.active.Store(false)
}

func TestAuditV251_HP01_TriggerAckTimeoutExitsMaintenance(t *testing.T) {
	database, cfg, exePath, pub, priv := setupTestUpdaterEnv(t, "2.5.0")
	binBytes := append(makeMinimalELF64(62), []byte("claudy-2.5.1")...)
	sum := sha256.Sum256(binBytes)
	assetName := "claudy-linux-amd64"
	checksumsTxt := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName)
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(checksumsTxt)))

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/lux0ra/claudy/releases":
			_ = json.NewEncoder(w).Encode([]githubRelease{{
				TagName: "v2.5.1",
				Body:    "Bug fixes",
				Assets: []githubAsset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/" + assetName},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/checksums.txt"},
					{Name: "checksums.txt.sig", BrowserDownloadURL: srv.URL + "/checksums.txt.sig"},
				},
			}})
		case "/" + assetName:
			_, _ = w.Write(binBytes)
		case "/checksums.txt":
			_, _ = w.Write([]byte(checksumsTxt))
		case "/checksums.txt.sig":
			_, _ = w.Write([]byte(sigB64))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	triggerPath := filepath.Join(t.TempDir(), ".update-trigger")
	cfg.UpdateServiceName = "claudy"
	cfg.UpdateTriggerFile = triggerPath

	mgr := NewManager(database, cfg, nil)
	mgr.apiBaseURL = srv.URL
	mgr.currentVersion = "2.5.0"
	mgr.goos = "linux"
	mgr.goarch = "amd64"
	mgr.exePath = exePath
	mgr.pubKey = pub
	mgr.skipHostCheck = true
	mgr.skipVerExec = true
	mgr.triggerAckTimeout = 120 * time.Millisecond
	maint := &mockMaint{}
	mgr.SetMaintenance(maint)

	// No helper is watching triggerPath -> runInstall must time out, exit maintenance, and remove trigger.
	err := mgr.runInstall(context.Background())
	if err == nil || !strings.Contains(err.Error(), "helper") {
		t.Fatalf("expected helper ack timeout error, got %v", err)
	}
	if maint.active.Load() {
		t.Fatal("server remained stuck in maintenance mode after helper ack timeout")
	}
	if _, statErr := os.Stat(triggerPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected trigger file removed on timeout, statErr=%v", statErr)
	}
	mState, readErr := readManifest(mgr.StatePath())
	if readErr != nil || mState.State != "failed" {
		t.Fatalf("expected manifest state=failed after timeout, got %+v err=%v", mState, readErr)
	}
}
