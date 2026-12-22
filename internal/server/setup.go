package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

// GET /api/info — Safe public server capabilities for Swift app, CLI, and clients.
// Never exposes internal config, cloud credentials, or private statistics.
func (s *Server) handlePublicInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=60")
	jsonReply(w, http.StatusOK, map[string]any{
		"app":            "claudy",
		"version":        config.CurrentVersion(),
		"commit":         config.CurrentCommit(),
		"api_version":    config.APIVersion,
		"license":        "AGPL-3.0-only",
		"source_url":     s.cfg.SourceURL,
		"max_file_size":  s.cfg.MaxFileSizeBytes,
		"max_image_size": s.cfg.MaxImageSizeBytes,
		"max_video_size": s.cfg.MaxVideoSizeBytes,
		"max_note_size":  s.cfg.MaxNoteSizeBytes,
		"chunk_size":     s.cfg.UploadChunkSizeBytes,
		"features": []string{
			"short_links",
			"resumable_uploads",
			"deduplication",
			"markdown",
			"mermaid",
			"katex",
			"notes",
			"thumbnails",
			"api_tokens",
		},
	})
}

func (s *Server) isSetupNeeded() bool {
	s.cfgMu.RLock()
	needed := s.cfg.SetupMode
	s.cfgMu.RUnlock()
	return needed
}

func (s *Server) requireSetupAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.isSetupNeeded() {
			jsonError(w, http.StatusForbidden, "Setup is already completed")
			return
		}
		if !s.isSameOrigin(r) {
			jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
			return
		}
		s.cfgMu.RLock()
		expected := s.cfg.SetupToken
		s.cfgMu.RUnlock()
		provided := strings.TrimSpace(r.Header.Get("X-Setup-Token"))
		if !auth.ConstantTimeEqual(expected, provided) {
			jsonError(w, http.StatusUnauthorized, "Invalid or missing X-Setup-Token")
			return
		}
		next(w, r)
	}
}

// GET /api/setup/status — Publicly tells the frontend whether initial setup is needed.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	jsonReply(w, http.StatusOK, map[string]any{
		"needed": s.isSetupNeeded(),
	})
}

type ociInputPayload struct {
	AuthMode          string `json:"auth_mode"`
	ConfigPath        string `json:"config_path"`
	Profile           string `json:"profile"`
	Region            string `json:"region"`
	CompartmentOCID   string `json:"compartment_ocid"`
	TenancyOCID       string `json:"tenancy_ocid"`
	UserOCID          string `json:"user_ocid"`
	Fingerprint       string `json:"fingerprint"`
	KeyFile           string `json:"key_file"`
	PrivateKeyPEM     string `json:"private_key_pem"`
	ScreenshotsBucket string `json:"screenshots_bucket"`
	VideosBucket      string `json:"videos_bucket"`
	FilesBucket       string `json:"files_bucket"`
	TestBucket        string `json:"test_bucket"`
}

// API callers may select the operator-configured files or the standard
// ~/.oci directory. Environment paths are trusted operator configuration.
func checkedOCIPath(path, configured string) (string, error) {
	if path == "" {
		return "", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	expand := func(p string) string {
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
		return p
	}
	path = expand(path)
	if configured != "" && path == expand(configured) {
		path = filepath.Clean(path)
		configured = path
	}
	denied := errors.New("OCI path denied")
	if filepath.Clean(path) != path {
		return "", denied
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return "", denied
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return "", denied
	}
	if configured != "" && path == expand(configured) {
		return path, nil
	}
	rel, err := filepath.Rel(filepath.Join(home, ".oci"), path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return "", denied
	}
	return path, nil
}

func (s *Server) apiOCI(ctx context.Context, p ociInputPayload) (*storage.OCIStorage, error) {
	cfg := s.configSnapshot()
	var err error
	if p.ConfigPath, err = checkedOCIPath(p.ConfigPath, cfg.OCIConfigPath); err != nil {
		return nil, err
	}
	if p.KeyFile, err = checkedOCIPath(p.KeyFile, cfg.OCIKeyFile); err != nil {
		return nil, err
	}
	if strings.Trim(p.Region, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return nil, errors.New("invalid OCI region")
	}
	return storage.NewOCIStorage(ctx, p.toOCIConfig())
}

func (p ociInputPayload) toOCIConfig() storage.OCIConfig {
	return storage.OCIConfig{
		AuthMode:          p.AuthMode,
		ConfigPath:        p.ConfigPath,
		Profile:           p.Profile,
		Region:            p.Region,
		CompartmentOCID:   p.CompartmentOCID,
		TenancyOCID:       p.TenancyOCID,
		UserOCID:          p.UserOCID,
		Fingerprint:       p.Fingerprint,
		KeyFile:           p.KeyFile,
		PrivateKeyPEM:     p.PrivateKeyPEM,
		ScreenshotsBucket: p.ScreenshotsBucket,
		VideosBucket:      p.VideosBucket,
		FilesBucket:       p.FilesBucket,
	}
}

func (s *Server) handleOCIDiscover(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body ociInputPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	ociStore, err := s.apiOCI(r.Context(), body)
	if err != nil {
		jsonReply(w, http.StatusOK, map[string]any{
			"ok":           false,
			"error":        "Check storage credentials and configuration",
			"compartments": []any{},
			"buckets":      []any{},
		})
		return
	}

	compartments, compErr := ociStore.ListCompartments(r.Context())
	if compartments == nil {
		compartments = []storage.OCICompartmentInfo{}
	}
	buckets, buckErr := ociStore.ListBuckets(r.Context(), body.CompartmentOCID)
	if buckets == nil {
		buckets = []storage.OCIBucketInfo{}
	}
	warnings := make([]string, 0)
	if compErr != nil {
		warnings = append(warnings, "Could not list compartments automatically (insufficient IAM permissions); enter Compartment OCID manually.")
	}
	if buckErr != nil {
		warnings = append(warnings, "Could not list buckets automatically (insufficient IAM permissions); enter bucket names manually.")
	}

	jsonReply(w, http.StatusOK, map[string]any{
		"ok":           true,
		"namespace":    ociStore.Namespace(),
		"region":       ociStore.Region(),
		"compartments": compartments,
		"buckets":      buckets,
		"warnings":     warnings,
	})
}

type s3InputPayload struct {
	ProviderPreset    string `json:"provider_preset"`
	Endpoint          string `json:"endpoint"`
	Region            string `json:"region"`
	AccessKeyID       string `json:"access_key_id"`
	SecretAccessKey   string `json:"secret_access_key"`
	SessionToken      string `json:"session_token"`
	ForcePathStyle    bool   `json:"force_path_style"`
	ScreenshotsBucket string `json:"screenshots_bucket"`
	VideosBucket      string `json:"videos_bucket"`
	FilesBucket       string `json:"files_bucket"`
	TestBucket        string `json:"test_bucket"`
}

func (p s3InputPayload) apply(cfg *config.Config) {
	cfg.S3ProviderPreset = p.ProviderPreset
	cfg.S3Endpoint = p.Endpoint
	cfg.S3Region = p.Region
	cfg.S3AccessKeyID = p.AccessKeyID
	cfg.S3SecretAccessKey = p.SecretAccessKey
	cfg.S3SessionToken = p.SessionToken
	cfg.S3ForcePathStyle = p.ForcePathStyle
	cfg.S3ScreenshotsBucket = p.ScreenshotsBucket
	cfg.S3VideosBucket = p.VideosBucket
	cfg.S3FilesBucket = p.FilesBucket

}
func (p s3InputPayload) settings(values map[string]string) {
	values["s3_provider_preset"] = p.ProviderPreset
	values["s3_endpoint"] = p.Endpoint
	values["s3_region"] = p.Region
	values["s3_access_key_id"] = p.AccessKeyID
	values["s3_secret_access_key"] = p.SecretAccessKey
	values["s3_session_token"] = p.SessionToken
	values["s3_force_path_style"] = strconv.FormatBool(p.ForcePathStyle)
	values["s3_screenshots_bucket"] = p.ScreenshotsBucket
	values["s3_videos_bucket"] = p.VideosBucket
	values["s3_files_bucket"] = p.FilesBucket
}

func (p s3InputPayload) toS3Config() storage.S3Config {
	files := p.FilesBucket
	if files == "" {
		files = p.ScreenshotsBucket
	}
	return storage.S3Config{
		ProviderPreset:    p.ProviderPreset,
		Endpoint:          p.Endpoint,
		Region:            p.Region,
		AccessKeyID:       p.AccessKeyID,
		SecretAccessKey:   p.SecretAccessKey,
		SessionToken:      p.SessionToken,
		ForcePathStyle:    p.ForcePathStyle,
		ScreenshotsBucket: p.ScreenshotsBucket,
		VideosBucket:      p.VideosBucket,
		FilesBucket:       files,
	}
}

func (s *Server) handleS3Discover(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body s3InputPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	store, err := storage.NewS3Storage(body.toS3Config())
	if err != nil {
		jsonReply(w, http.StatusOK, map[string]any{
			"ok":           false,
			"error":        "Check storage credentials and configuration",
			"compartments": []any{},
			"buckets":      []any{},
		})
		return
	}
	warnings := make([]string, 0)
	buckets, bErr := store.ListBuckets(r.Context())
	if bErr != nil {
		warnings = append(warnings, "Could not list buckets. Enter the bucket manually.")
		buckets = []storage.OCIBucketInfo{}
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"ok":           true,
		"namespace":    "",
		"region":       store.Region(),
		"endpoint":     store.Endpoint(),
		"compartments": []any{},
		"buckets":      buckets,
		"warnings":     warnings,
	})
}

func (s *Server) handleS3Test(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body s3InputPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	store, err := storage.NewS3Storage(body.toS3Config())
	if err != nil {
		jsonReply(w, http.StatusOK, storage.OCITestResult{
			OK:    false,
			Error: "Check storage credentials and configuration",
		})
		return
	}
	bucket := body.TestBucket
	if bucket == "" {
		bucket = body.ScreenshotsBucket
	}
	replyProbe(w, store.TestBucketAccess(r.Context(), bucket))
}

func (s *Server) handleOCITest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body ociInputPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	ociStore, err := s.apiOCI(r.Context(), body)
	if err != nil {
		jsonReply(w, http.StatusOK, storage.OCITestResult{
			OK:    false,
			Error: "Check storage credentials and configuration",
		})
		return
	}
	bucket := body.TestBucket
	if bucket == "" {
		bucket = body.ScreenshotsBucket
	}
	res := ociStore.TestBucketAccess(r.Context(), bucket)
	replyProbe(w, res)
}

func replyProbe(w http.ResponseWriter, res storage.OCITestResult) {
	if res.Error != "" {
		res.Error = "Bucket access failed. Check credentials and permissions."
	}
	jsonReply(w, http.StatusOK, res)
}

// POST /api/setup/complete — Completes initial Setup Wizard and locks setup endpoints permanently.
func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if !s.isSetupNeeded() {
		jsonError(w, 403, "Setup already completed")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many setup attempts")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var body struct {
		AdminPassword     string          `json:"admin_password"`
		BaseURL           string          `json:"base_url"`
		StorageMode       string          `json:"storage_mode"` // local, object, hybrid
		ObjectProvider    string          `json:"object_provider"`
		LocalStorageLimit string          `json:"local_storage_limit"`
		RetentionDays     int             `json:"retention_days"`
		RoutingImages     string          `json:"routing_images"`
		RoutingVideos     string          `json:"routing_videos"`
		RoutingFiles      string          `json:"routing_files"`
		OCI               ociInputPayload `json:"oci"`
		S3                s3InputPayload  `json:"s3"`
		ImportExisting    bool            `json:"import_existing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(body.AdminPassword) < 12 {
		jsonError(w, http.StatusBadRequest, "Admin password must be at least 12 characters")
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
	if !strings.HasPrefix(baseURL, "https://") && !strings.HasPrefix(baseURL, "http://") {
		jsonError(w, http.StatusBadRequest, "Valid public URL (https:// or http://) is required")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(body.StorageMode))
	if mode != config.ModeLocal && mode != config.ModeObject && mode != config.ModeHybrid {
		mode = config.ModeLocal
	}
	provider := config.ProviderOCI
	if strings.EqualFold(strings.TrimSpace(body.ObjectProvider), config.ProviderS3) {
		provider = config.ProviderS3
	}

	var objStore storage.ObjectBackend
	if mode == config.ModeObject || mode == config.ModeHybrid {
		var err error
		if provider == config.ProviderS3 {
			objStore, err = storage.NewS3Storage(body.S3.toS3Config())
			if err != nil {
				jsonError(w, http.StatusBadRequest, "S3 Object Storage setup failed")
				return
			}
		} else {
			objStore, err = s.apiOCI(r.Context(), body.OCI)
			if err != nil {
				jsonError(w, http.StatusBadRequest, "Oracle Object Storage connection failed")
				return
			}
		}
	}

	pwHash, err := s.auth.HashPassword(r.Context(), body.AdminPassword)
	if err != nil {
		if errors.Is(err, auth.ErrHashBusy) {
			w.Header().Set("Retry-After", "2")
			jsonError(w, http.StatusTooManyRequests, "Server busy, please retry")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed hashing password")
		return
	}

	// Independent 32-byte cryptographically random secret for HMAC-SHA256 session signing,
	// persisted in a dedicated 0600 file outside SQLite and its backups.
	sessSecret, err := auth.GenerateSessionSecret()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed generating session secret")
		return
	}
	if s.cfg.SessionSecretFile != "" {
		if err := auth.WriteSessionSecretFile(s.cfg.SessionSecretFile, sessSecret); err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed persisting session secret")
			return
		}
	}

	// Generate initial API upload token (returned once!)
	rawTok, prefix, tokHash, err := auth.GenerateAPIToken()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed generating upload token")
		return
	}
	tokID, err := storage.GenerateShortID()
	if err != nil {
		jsonError(w, 500, "Token generation failed")
		return
	}
	token := db.APIToken{
		ID:        tokID,
		Name:      "Initial Upload Token",
		TokenHash: tokHash,
		Prefix:    prefix,
		Scopes:    "upload",
		CreatedAt: time.Now().UTC(),
	}

	limitBytes := s.cfg.LocalStorageLimitBytes
	if body.LocalStorageLimit != "" {
		if parsed, err := config.ParseBytes(body.LocalStorageLimit); err == nil && parsed > 0 {
			limitBytes = parsed
		}
	}
	retDays := body.RetentionDays
	if retDays < 0 {
		retDays = 0
	}

	// Persist setup configuration in SQLite app_settings (never store plaintext admin password or session secret)
	settings := map[string]string{
		"setup_completed":        "true",
		"admin_password_hash":    pwHash,
		"base_url":               baseURL,
		"storage_mode":           mode,
		"object_provider":        provider,
		"local_storage_limit":    strconv.FormatInt(limitBytes, 10),
		"retention_days":         strconv.Itoa(retDays),
		"routing_images":         defaultRoute(body.RoutingImages),
		"routing_videos":         defaultRoute(body.RoutingVideos),
		"routing_files":          defaultRoute(body.RoutingFiles),
		"oci_auth_mode":          body.OCI.AuthMode,
		"oci_config_path":        body.OCI.ConfigPath,
		"oci_profile":            body.OCI.Profile,
		"oci_region":             body.OCI.Region,
		"oci_compartment_ocid":   body.OCI.CompartmentOCID,
		"oci_screenshots_bucket": body.OCI.ScreenshotsBucket,
		"oci_videos_bucket":      body.OCI.VideosBucket,
		"oci_files_bucket":       body.OCI.FilesBucket,
	}
	body.S3.settings(settings)
	if err := s.db.SaveSettings(r.Context(), settings, &token); err != nil {
		jsonError(w, 500, "Failed saving setup settings")
		return
	}
	_ = s.db.EnsureDefaultAdmin(r.Context(), pwHash)
	_ = s.db.SyncDefaultAdminPasswordHash(r.Context(), pwHash)
	s.cfgMu.Lock()
	s.cfg.SetupMode = false
	s.cfg.SetupToken = ""
	s.cfg.BaseURL = baseURL
	s.cfg.StorageMode = mode
	s.cfg.ObjectProvider = provider
	s.cfg.OCIDisabled = mode == config.ModeLocal
	s.cfg.LocalStorageLimitBytes = limitBytes
	s.local.SetLimit(limitBytes)
	if s.analytics != nil {
		s.analytics.SetLocalLimit(limitBytes)
	}
	s.cfg.RetentionDays = retDays
	s.cfg.RoutingImages = settings["routing_images"]
	s.cfg.RoutingVideos = settings["routing_videos"]
	s.cfg.RoutingFiles = settings["routing_files"]
	s.cfg.OCIScreenshotsBucket = body.OCI.ScreenshotsBucket
	s.cfg.OCIVideosBucket = body.OCI.VideosBucket
	s.cfg.OCIFilesBucket = body.OCI.FilesBucket
	body.S3.apply(&s.cfg)
	s.setObject(objStore)
	s.auth.Configure("", "", pwHash, sessSecret, strings.HasPrefix(baseURL, "https://"))
	s.cfgMu.Unlock()

	// Optional opt-in import of existing OCI/S3 objects (never automatic during setup!)
	if body.ImportExisting && s.cleaner != nil && objStore != nil {
		s.imports.Go(func() {
			ctx, cancel := context.WithTimeout(s.background, 2*time.Minute)
			defer cancel()
			_, _ = s.cleaner.SyncExistingFiles(ctx)
		})
	}

	csrfToken, _ := s.auth.IssueSession(w)
	s.logger.Info("initial setup completed", "storage_mode", mode, "base_url", baseURL)
	jsonReply(w, http.StatusOK, map[string]any{
		"completed":     true,
		"authenticated": true,
		"csrf_token":    csrfToken,
		"upload_token":  rawTok,
	})
}

// GET /api/admin/storage — Compact Storage Settings view (no secrets exposed).
func (s *Server) handleAdminGetStorage(w http.ResponseWriter, r *http.Request) {
	usage, err := s.db.StorageUsage(r.Context())
	if err != nil {
		jsonError(w, 500, "Could not read storage usage")
		return
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	obj := s.getObject()
	ociConnected := obj != nil
	ociNamespace := ""
	ociRegion := cfg.OCIRegion
	if obj != nil {
		ociNamespace = obj.Namespace()
		if obj.Region() != "" {
			ociRegion = obj.Region()
		}
	}
	s.cfgMu.RUnlock()

	if usage.LocalFreeBytes == 0 {
		usage.LocalFreeBytes = localFreeBytes(cfg.LocalStorageDir)
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"mode":                   cfg.StorageMode,
		"object_provider":        cfg.ObjectProvider,
		"oci_connected":          ociConnected,
		"oci_auth_mode":          cfg.OCIAuthMode,
		"oci_namespace":          ociNamespace,
		"oci_region":             ociRegion,
		"oci_compartment_ocid":   cfg.OCICompartmentOCID,
		"oci_screenshots_bucket": cfg.OCIScreenshotsBucket,
		"oci_videos_bucket":      cfg.OCIVideosBucket,
		"oci_files_bucket":       cfg.OCIFilesBucket,
		"oci_lifecycle_warn":     s.ociLifecycleWarn.Load(),
		"s3_provider_preset":     cfg.S3ProviderPreset,
		"s3_endpoint":            cfg.S3Endpoint,
		"s3_region":              cfg.S3Region,
		"s3_force_path_style":    cfg.S3ForcePathStyle,
		"s3_screenshots_bucket":  cfg.S3ScreenshotsBucket,
		"s3_videos_bucket":       cfg.S3VideosBucket,
		"s3_files_bucket":        cfg.S3FilesBucket,
		"local_dir":              cfg.LocalStorageDir,
		"local_limit_bytes":      cfg.LocalStorageLimitBytes,
		"min_free_disk":          cfg.MinFreeDiskBytes,
		"routing": map[string]string{
			"images": cfg.RoutingImages,
			"videos": cfg.RoutingVideos,
			"files":  cfg.RoutingFiles,
		},
		"storage_rules": parseStorageRules(cfg.StorageRulesJSON),
		"usage":         usage,
	})
}

// PATCH /api/admin/storage — Safely updates storage mode, provider & routing without deleting/moving files.
func (s *Server) handleAdminUpdateStorage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body struct {
		Mode           *string         `json:"mode"`
		RoutingImages  *string         `json:"routing_images"`
		RoutingVideos  *string         `json:"routing_videos"`
		RoutingFiles   *string         `json:"routing_files"`
		StorageRules   *StorageRules   `json:"storage_rules"`
		ObjectProvider *string         `json:"object_provider"`
		S3             *s3InputPayload `json:"s3"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	var newS3 *storage.S3Storage
	if body.S3 != nil {
		st, err := storage.NewS3Storage(body.S3.toS3Config())
		if err != nil {
			jsonError(w, http.StatusBadRequest, "Check storage credentials and configuration")
			return
		}
		newS3 = st
	}

	unlock := s.db.TryConfigure()
	if unlock == nil {
		jsonError(w, 409, "Storage operations in progress")
		return
	}
	defer unlock()
	next := s.configSnapshot()
	values := map[string]string{}

	if newS3 != nil {
		next.ObjectProvider = config.ProviderS3
		next.OCIDisabled = false
		values["object_provider"] = config.ProviderS3
		body.S3.settings(values)
	}

	if body.Mode != nil {
		target := strings.ToLower(strings.TrimSpace(*body.Mode))
		if target != config.ModeLocal && target != config.ModeObject && target != config.ModeHybrid {
			jsonError(w, http.StatusBadRequest, "Mode must be local, object, or hybrid")
			return
		}
		hasObj := s.getObject() != nil || newS3 != nil
		// Prevent disabling a storage backend while files still reside in it
		if target == config.ModeLocal {
			if cnt, err := s.db.CountByStorageType(r.Context(), storage.TypeOCI); err != nil || cnt > 0 || s.db.PendingCloud(r.Context()) {
				jsonError(w, http.StatusConflict, "Cannot switch to local-only mode while files remain in object storage; move or delete them first")
				return
			}
			next.OCIDisabled = true
		} else if target == config.ModeObject {
			if !hasObj {
				jsonError(w, http.StatusBadRequest, "Object storage is not configured")
				return
			}
			if cnt, err := s.db.CountByStorageType(r.Context(), storage.TypeLocal); err != nil || cnt > 0 {
				jsonError(w, http.StatusConflict, "Cannot switch to object-only mode while files remain on local SSD; move or delete them first")
				return
			}
			next.OCIDisabled = false
		} else if target == config.ModeHybrid {
			if !hasObj {
				jsonError(w, http.StatusBadRequest, "Object storage is not configured")
				return
			}
			next.OCIDisabled = false
		}
		next.StorageMode = target
		values["storage_mode"] = target
	}

	if body.RoutingImages != nil {
		next.RoutingImages = defaultRoute(*body.RoutingImages)
		values["routing_images"] = next.RoutingImages
	}
	if body.RoutingVideos != nil {
		next.RoutingVideos = defaultRoute(*body.RoutingVideos)
		values["routing_videos"] = next.RoutingVideos
	}
	if body.RoutingFiles != nil {
		next.RoutingFiles = defaultRoute(*body.RoutingFiles)
		values["routing_files"] = next.RoutingFiles
	}
	if body.StorageRules != nil {
		norm := normalizeStorageRules(*body.StorageRules)
		b, err := json.Marshal(norm)
		if err != nil {
			jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_rules", "Invalid storage rules")
			return
		}
		next.StorageRulesJSON = string(b)
		values["storage_rules"] = next.StorageRulesJSON
	}
	if body.ObjectProvider != nil {
		if strings.EqualFold(strings.TrimSpace(*body.ObjectProvider), config.ProviderS3) {
			next.ObjectProvider = config.ProviderS3
		} else if strings.EqualFold(strings.TrimSpace(*body.ObjectProvider), config.ProviderOCI) {
			next.ObjectProvider = config.ProviderOCI
		} else {
			jsonError(w, 400, "Invalid provider")
			return
		}
		values["object_provider"] = next.ObjectProvider
	}

	current := s.getObject()
	if newS3 != nil && next.ObjectProvider != config.ProviderS3 || newS3 == nil && body.ObjectProvider != nil && (current == nil || current.Provider() != next.ObjectProvider) {
		jsonError(w, 400, "Provider configuration required")
		return
	}
	if newS3 != nil {
		old, ok := current.(*storage.S3Storage)
		if !ok || !old.SameLocation(newS3) {
			if n, e := s.db.CountByStorageType(r.Context(), storage.TypeOCI); e != nil || n != 0 || s.db.PendingCloud(r.Context()) {
				jsonError(w, 409, "Move existing objects and finish pending deletes first")
				return
			}
		}
	}
	if err := s.db.SaveSettings(r.Context(), values, nil); err != nil {
		jsonError(w, 500, "Failed saving storage configuration")
		return
	}
	s.cfgMu.Lock()
	if newS3 != nil {
		s.setObject(newS3)
	}
	s.cfg.OCIDisabled = next.OCIDisabled
	s.cfg.ObjectProvider = next.ObjectProvider
	s.cfg.RoutingFiles = next.RoutingFiles
	s.cfg.RoutingImages = next.RoutingImages
	s.cfg.RoutingVideos = next.RoutingVideos
	s.cfg.StorageRulesJSON = next.StorageRulesJSON
	if newS3 != nil {
		body.S3.apply(&s.cfg)
	}
	s.cfg.StorageMode = next.StorageMode
	s.cfgMu.Unlock()
	jsonReply(w, http.StatusOK, map[string]any{
		"mode": next.StorageMode,
		"routing": map[string]string{
			"images": next.RoutingImages,
			"videos": next.RoutingVideos,
			"files":  next.RoutingFiles,
		},
		"storage_rules": parseStorageRules(next.StorageRulesJSON),
	})
}

func defaultRoute(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case storage.TypeLocal, storage.TypeOCI:
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "auto"
	}
}
