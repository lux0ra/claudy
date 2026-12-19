package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"macshot-go/internal/analytics"
	"macshot-go/internal/auth"
	"macshot-go/internal/backup"
	"macshot-go/internal/cleaner"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/server"
	"macshot-go/internal/storage"
	"macshot-go/internal/sysstats"
	"macshot-go/internal/updater"
)

func main() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(64 << 20)
	}

	showVersion := flag.Bool("version", false, "Print Claudy version and exit")
	backupOut := flag.String("backup", "", "Create a consistent SQLite VACUUM INTO backup at the given path and exit")
	applyUpdate := flag.String("apply-update", "", "Apply a staged, verified update manifest and exit")
	applyService := flag.String("apply-service", "", "Pinned systemd service name for --apply-update")
	applyBinary := flag.String("apply-binary", "", "Pinned target binary path for --apply-update")
	applyDB := flag.String("apply-db", "", "Pinned SQLite database path for --apply-update")
	applyBackupDir := flag.String("apply-backup-dir", "", "Pinned backup directory for --apply-update")
	applyHelper := flag.String("apply-helper", "", "Pinned root-owned updater helper path to sync after --apply-update")
	flag.Parse()

	if *showVersion {
		fmt.Println(config.CurrentVersion())
		return
	}

	if *applyUpdate != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		opts := updater.ApplyOptions{
			ServiceName: *applyService,
			BinaryPath:  *applyBinary,
			DBPath:      *applyDB,
			BackupDir:   *applyBackupDir,
			HelperPath:  *applyHelper,
		}
		if err := updater.ApplyUpdate(ctx, *applyUpdate, opts); err != nil {
			fmt.Fprintf(os.Stderr, "update apply failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("update applied and verified")
		return
	}

	if *backupOut != "" {
		dbPath := config.DatabasePath()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := db.BackupExisting(ctx, dbPath, *backupOut); err != nil {
			fmt.Fprintf(os.Stderr, "backup failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("SQLite backup verified: %s\n", *backupOut)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration error", "error", err)
		os.Exit(1)
	}

	var handler slog.Handler
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if cfg.LogFormat == "text" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		logger.Error("database init failed", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	// Merge persisted Setup Wizard / Storage settings from SQLite if present
	if err := applyPersistedSettings(rootCtx, database, &cfg); err != nil {
		logger.Error("cannot load persisted settings", "error", err)
		os.Exit(1)
	}

	localStore, err := storage.NewLocalStorage(cfg.LocalStorageDir, cfg.LocalStorageLimitBytes, cfg.MinFreeDiskBytes)
	if err != nil {
		logger.Error("local storage init failed", "error", err)
		os.Exit(1)
	}

	defer localStore.Close()
	// Only initialize Object Storage backend (S3 or official OCI SDK) when storage mode is object or hybrid (never in local mode!)
	var objStore storage.ObjectBackend
	ociLifecycleWarn := false
	if !cfg.SetupMode && cfg.UsesObjectStorage() {
		if cfg.ObjectProvider == config.ProviderS3 {
			s3Store, s3Err := storage.NewS3Storage(storage.S3Config{
				ProviderPreset:    cfg.S3ProviderPreset,
				Endpoint:          cfg.S3Endpoint,
				Region:            cfg.S3Region,
				AccessKeyID:       cfg.S3AccessKeyID,
				SecretAccessKey:   cfg.S3SecretAccessKey,
				SessionToken:      cfg.S3SessionToken,
				ForcePathStyle:    cfg.S3ForcePathStyle,
				ScreenshotsBucket: cfg.S3ScreenshotsBucket,
				VideosBucket:      cfg.S3VideosBucket,
				FilesBucket:       cfg.S3FilesBucket,
			})
			if s3Err != nil {
				logger.Error("s3 storage init failed", "mode", cfg.StorageMode, "error", s3Err)
				os.Exit(1)
			}
			objStore = s3Store
			logger.Info("s3 object storage connected",
				"storage_mode", cfg.StorageMode,
				"provider_preset", s3Store.ProviderPreset(),
				"region", s3Store.Region(),
				"screenshots_bucket", cfg.S3ScreenshotsBucket,
				"videos_bucket", cfg.S3VideosBucket,
			)
		} else {
			ociStore, ociErr := storage.NewOCIStorage(rootCtx, storage.OCIConfig{
				AuthMode:          cfg.OCIAuthMode,
				ConfigPath:        cfg.OCIConfigPath,
				Profile:           cfg.OCIProfile,
				Region:            cfg.OCIRegion,
				CompartmentOCID:   cfg.OCICompartmentOCID,
				TenancyOCID:       cfg.OCITenancyOCID,
				UserOCID:          cfg.OCIUserOCID,
				Fingerprint:       cfg.OCIFingerprint,
				KeyFile:           cfg.OCIKeyFile,
				ScreenshotsBucket: cfg.OCIScreenshotsBucket,
				VideosBucket:      cfg.OCIVideosBucket,
				FilesBucket:       cfg.OCIFilesBucket,
			})
			if ociErr != nil {
				logger.Error("oci storage init failed", "mode", cfg.StorageMode, "error", ociErr)
				os.Exit(1)
			}
			checkedBuckets := map[string]bool{}
			for _, b := range []string{cfg.OCIScreenshotsBucket, cfg.OCIVideosBucket, cfg.OCIFilesBucket} {
				if b == "" || checkedBuckets[b] {
					continue
				}
				checkedBuckets[b] = true
				hasDel, lcErr := ociStore.HasLifecycleDeleteRules(rootCtx, b)
				if lcErr != nil {
					logger.Warn("oci lifecycle policy check failed", "bucket", b, "error", lcErr)
				} else if hasDel {
					ociLifecycleWarn = true
					logger.Warn("oci bucket has active lifecycle delete rules that may conflict with pinned files", "bucket", b)
				}
			}
			objStore = ociStore
			logger.Info("oci object storage connected",
				"storage_mode", cfg.StorageMode,
				"auth_mode", cfg.OCIAuthMode,
				"screenshots_bucket", cfg.OCIScreenshotsBucket,
				"videos_bucket", cfg.OCIVideosBucket,
			)
		}
	} else {
		logger.Info("running without cloud object storage", "storage_mode", cfg.StorageMode, "setup_mode", cfg.SetupMode)
	}

	authMgr := auth.NewManager(cfg.UploadToken, cfg.AdminPassword, cfg.SessionSecret, cfg.IsHTTPS())
	if err := authMgr.LoadRevocations(rootCtx, database); err != nil {
		logger.Error("cannot load session revocations")
		os.Exit(1)
	}
	authMgr.SetMaxConcurrentHashes(cfg.MaxConcurrentHashes)
	if cfg.AdminPasswordHash != "" {
		authMgr.Configure(cfg.UploadToken, cfg.AdminPassword, cfg.AdminPasswordHash, cfg.SessionSecret, cfg.IsHTTPS())
	}

	statsCollector := sysstats.NewCollector(localStore.BaseDir())
	var workers sync.WaitGroup
	bgCleaner := cleaner.New(database, localStore, objStore, cfg.RetentionDays, cfg.CleanupInterval, logger)
	mediaProc := media.NewProcessor(database, localStore, objStore, logger)
	tracker := analytics.NewTracker(database, logger, cfg.LocalStorageLimitBytes, cfg.AlertWarnPct, cfg.AlertHighPct, cfg.AlertCritPct, cfg.AlertWebhookURL)
	backupMgr := backup.NewManager(database, cfg.BackupDir, cfg.BackupKeepCount, cfg.MinFreeDiskBytes, cfg.BackupInterval, objStore, cfg.BackupOCIBucket, logger)
	updateMgr := updater.NewManager(database, cfg, logger)
	verifyingUpdate := updater.IsVerifyingState(updateMgr.StatePath())
	if !verifyingUpdate {
		updater.RecoverStartup(rootCtx, updateMgr.StatePath(), database, config.CurrentVersion(), logger)
	}

	readyGate := make(chan struct{})
	if !verifyingUpdate {
		close(readyGate)
	}

	if !cfg.SetupMode {
		workers.Go(func() {
			select {
			case <-rootCtx.Done():
				return
			case <-readyGate:
			}
			syncCtx, cancel := context.WithTimeout(rootCtx, 2*time.Minute)
			defer cancel()
			if _, err := bgCleaner.SyncExistingFiles(syncCtx); err != nil {
				logger.Warn("initial metadata sync error", "error", err)
			}
		})
	} else {
		// Print one-time setup token to stderr once for the server operator
		fmt.Fprintf(os.Stderr, "\n==> Claudy Initial Setup Mode Active\n==> Open %s/setup and enter one-time Setup Token: %s\n\n", cfg.ListenAddr, cfg.SetupToken)
	}

	srv := server.New(server.Dependencies{
		Background:       rootCtx,
		Config:           cfg,
		DB:               database,
		Local:            localStore,
		OCI:              objStore,
		Auth:             authMgr,
		Stats:            statsCollector,
		Cleaner:          bgCleaner,
		Media:            mediaProc,
		Analytics:        tracker,
		Backups:          backupMgr,
		Updater:          updateMgr,
		Logger:           logger,
		WebFS:            webDistFS(),
		OCILifecycleWarn: ociLifecycleWarn,
	})
	updateMgr.SetMaintenance(srv)

	// During post-update verification, pause mutating requests and background cleanup
	// until the updater helper finishes readiness verification and marks the update succeeded.
	if verifyingUpdate {
		_ = srv.EnterMaintenance(rootCtx)
		workers.Go(func() {
			defer func() {
				srv.ExitMaintenance()
				close(readyGate)
			}()
			deadline := time.NewTimer(45 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(250 * time.Millisecond)
			defer tick.Stop()
			for {
				if !updater.IsVerifyingState(updateMgr.StatePath()) {
					updater.RecoverStartup(rootCtx, updateMgr.StatePath(), database, config.CurrentVersion(), logger)
					return
				}
				select {
				case <-rootCtx.Done():
					return
				case <-deadline.C:
					updater.RecoverStartup(rootCtx, updateMgr.StatePath(), database, config.CurrentVersion(), logger)
					return
				case <-tick.C:
				}
			}
		})
	}

	workers.Go(func() {
		select {
		case <-rootCtx.Done():
			return
		case <-readyGate:
			bgCleaner.Run(rootCtx)
		}
	})
	workers.Go(func() { mediaProc.Run(rootCtx) })
	trackerCtx, stopTracker := context.WithCancel(context.Background())
	defer stopTracker()
	workers.Go(func() { tracker.Run(trackerCtx) })
	workers.Go(func() { backupMgr.Run(rootCtx) })
	workers.Go(func() { updateMgr.Run(rootCtx) })

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Streaming writes and large request bodies set rolling deadlines in middleware.
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16384,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("claudy listening",
			"version", config.CurrentVersion(),
			"addr", cfg.ListenAddr,
			"storage_mode", cfg.StorageMode,
			"setup_mode", cfg.SetupMode,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-rootCtx.Done():
		logger.Info("shutdown signal received, draining connections")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown error", "error", err)
		} else {
			logger.Info("claudy stopped cleanly")
		}
		stopTracker()
		srv.WaitImports()
		workers.Wait()
	case err := <-errCh:
		if err != nil {
			logger.Error("http server error", "error", err)
			os.Exit(1)
		}
	}
}

func applyPersistedSettings(ctx context.Context, database *db.DB, cfg *config.Config) error {
	settings, err := database.GetAllSettings(ctx)
	if err != nil {
		return err
	}
	if settings == nil {
		settings = map[string]string{}
	}

	// Independent persistent 32-byte SessionSecret stored outside SQLite and its backups (0600 file).
	// Explicit SESSION_SECRET env var always takes precedence.
	if !cfg.SessionSecretFromEnv {
		var legacyDBSecret []byte
		if hexSec := settings["session_secret"]; hexSec != "" {
			if decoded, decErr := hex.DecodeString(hexSec); decErr == nil && len(decoded) >= 32 {
				legacyDBSecret = decoded
			}
		}
		fallback := legacyDBSecret
		if len(fallback) < 32 {
			fallback = cfg.SessionSecret
		}
		loadedSec, secErr := auth.LoadOrCreateSessionSecretFile(cfg.SessionSecretFile, fallback)
		if secErr != nil {
			return fmt.Errorf("session key: %w", secErr)
		}
		cfg.SessionSecret = loadedSec
		if legacyDBSecret != nil {
			if err := database.DeleteSetting(ctx, "session_secret"); err != nil {
				return err
			}
		}
	}

	// Reconcile the authoritative environment credential before accepting requests.
	previous := settings["admin_password_hash"]
	desired := cfg.AdminPasswordHash
	if desired == "" && cfg.AdminPassword != "" {
		if previous != "" && auth.VerifyPassword(previous, cfg.AdminPassword) {
			desired = previous
		} else {
			desired, err = auth.HashPassword(cfg.AdminPassword)
			if err != nil {
				return err
			}
		}
		cfg.AdminPassword = ""
	}
	if desired != "" && desired != previous {
		updates := map[string]string{"admin_password_hash": desired}
		if previous != "" {
			epoch, e := auth.GenerateSessionSecret()
			if e != nil {
				return e
			}
			settings["session_epoch"] = hex.EncodeToString(epoch)
			updates["session_epoch"] = settings["session_epoch"]
		}
		if err := database.SaveSettings(ctx, updates, nil); err != nil {
			return err
		}
		settings["admin_password_hash"] = desired
	}
	if epoch := settings["session_epoch"]; epoch != "" {
		mac := hmac.New(sha256.New, cfg.SessionSecret)
		mac.Write([]byte(epoch))
		cfg.SessionSecret = mac.Sum(nil)
	}
	if settings["setup_completed"] == "true" && cfg.SetupMode {
		cfg.SetupMode = false
		cfg.SetupToken = ""
		if v := settings["base_url"]; v != "" {
			cfg.BaseURL = strings.TrimRight(v, "/")
		}
		if v := settings["admin_password_hash"]; v != "" {
			cfg.AdminPasswordHash = v
		}
	} else if cfg.AdminPasswordHash == "" && settings["admin_password_hash"] != "" {
		cfg.AdminPasswordHash = settings["admin_password_hash"]
	}
	if err := database.EnsureDefaultAdmin(ctx, cfg.AdminPasswordHash); err != nil {
		return fmt.Errorf("ensure default admin: %w", err)
	}
	if desired != "" && desired != previous {
		_ = database.SyncDefaultAdminPasswordHash(ctx, desired)
	}
	// Persisted UI settings take precedence over template defaults in .env (unless OCI_DISABLED explicitly locks local mode).
	if os.Getenv("OCI_DISABLED") == "" && settings["storage_mode"] != "" {
		cfg.StorageMode = settings["storage_mode"]
		cfg.OCIDisabled = cfg.StorageMode == config.ModeLocal
	}
	if v := settings["routing_images"]; v != "" {
		cfg.RoutingImages = v
	}
	if v := settings["routing_videos"]; v != "" {
		cfg.RoutingVideos = v
	}
	if v := settings["routing_files"]; v != "" {
		cfg.RoutingFiles = v
	}
	if v := settings["local_storage_limit"]; v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.LocalStorageLimitBytes = n
		}
	}
	if v := settings["retention_days"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.RetentionDays = n
		}
	}
	if v := settings["oci_auth_mode"]; v != "" {
		cfg.OCIAuthMode = v
	}
	if v := settings["oci_config_path"]; v != "" && os.Getenv("OCI_CONFIG_FILE") == "" {
		cfg.OCIConfigPath = v
	}
	if v := settings["oci_profile"]; v != "" && os.Getenv("OCI_CONFIG_PROFILE") == "" {
		cfg.OCIProfile = v
	}
	if v := settings["oci_region"]; v != "" && os.Getenv("OCI_REGION") == "" {
		cfg.OCIRegion = v
	}
	if v := settings["oci_compartment_ocid"]; v != "" && os.Getenv("OCI_COMPARTMENT_OCID") == "" {
		cfg.OCICompartmentOCID = v
	}
	if v := settings["oci_screenshots_bucket"]; v != "" && os.Getenv("OCI_SCREENSHOTS_BUCKET") == "" {
		cfg.OCIScreenshotsBucket = v
	}
	if v := settings["oci_videos_bucket"]; v != "" && os.Getenv("OCI_VIDEOS_BUCKET") == "" {
		cfg.OCIVideosBucket = v
	}
	if v := settings["oci_files_bucket"]; v != "" && os.Getenv("OCI_FILES_BUCKET") == "" {
		cfg.OCIFilesBucket = v
	}
	if v := settings["object_provider"]; v != "" && os.Getenv("OBJECT_PROVIDER") == "" {
		if strings.EqualFold(v, config.ProviderS3) {
			cfg.ObjectProvider = config.ProviderS3
		} else {
			cfg.ObjectProvider = config.ProviderOCI
		}
	}
	setIfUnset := func(envKey, settingKey string, dst *string) {
		if os.Getenv(envKey) == "" && settings[settingKey] != "" {
			*dst = settings[settingKey]
		}
	}
	setIfUnset("S3_PROVIDER", "s3_provider_preset", &cfg.S3ProviderPreset)
	setIfUnset("S3_ENDPOINT", "s3_endpoint", &cfg.S3Endpoint)
	setIfUnset("S3_REGION", "s3_region", &cfg.S3Region)
	if settings["s3_credentials_file"] != "" && (os.Getenv("S3_ACCESS_KEY_ID") == "" || os.Getenv("S3_SECRET_ACCESS_KEY") == "") {
		if err := database.LoadCredentials(settings); err != nil {
			return err
		}
	}
	setIfUnset("S3_ACCESS_KEY_ID", "s3_access_key_id", &cfg.S3AccessKeyID)
	setIfUnset("S3_SECRET_ACCESS_KEY", "s3_secret_access_key", &cfg.S3SecretAccessKey)
	setIfUnset("S3_SESSION_TOKEN", "s3_session_token", &cfg.S3SessionToken)
	if os.Getenv("S3_FORCE_PATH_STYLE") == "" && settings["s3_force_path_style"] != "" {
		cfg.S3ForcePathStyle = settings["s3_force_path_style"] == "true" || settings["s3_force_path_style"] == "1"
	}
	setIfUnset("S3_SCREENSHOTS_BUCKET", "s3_screenshots_bucket", &cfg.S3ScreenshotsBucket)
	setIfUnset("S3_VIDEOS_BUCKET", "s3_videos_bucket", &cfg.S3VideosBucket)
	setIfUnset("S3_FILES_BUCKET", "s3_files_bucket", &cfg.S3FilesBucket)
	return nil
}
