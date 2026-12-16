package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
		"version":        config.Version,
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

	ociStore, err := storage.NewOCIStorage(r.Context(), body.toOCIConfig())
	if err != nil {
		jsonReply(w, http.StatusOK, map[string]any{
			"ok":           false,
			"error":        err.Error(),
			"compartments": []any{},
			"buckets":      []any{},
		})
		return
	}

	compartments, compErr := ociStore.ListCompartments(r.Context())
	buckets, buckErr := ociStore.ListBuckets(r.Context(), body.CompartmentOCID)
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

func (s *Server) handleOCITest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var body ociInputPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	ociStore, err := storage.NewOCIStorage(r.Context(), body.toOCIConfig())
	if err != nil {
		jsonReply(w, http.StatusOK, storage.OCITestResult{
			OK:    false,
			Error: err.Error(),
		})
		return
	}
	bucket := body.TestBucket
	if bucket == "" {
		bucket = body.ScreenshotsBucket
	}
	res := ociStore.TestBucketAccess(r.Context(), bucket)
	jsonReply(w, http.StatusOK, res)
}

// POST /api/setup/complete — Completes initial Setup Wizard and locks setup endpoints permanently.
func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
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
		LocalStorageLimit string          `json:"local_storage_limit"`
		RetentionDays     int             `json:"retention_days"`
		RoutingImages     string          `json:"routing_images"`
		RoutingVideos     string          `json:"routing_videos"`
		RoutingFiles      string          `json:"routing_files"`
		OCI               ociInputPayload `json:"oci"`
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

	var ociStore *storage.OCIStorage
	if mode == config.ModeObject || mode == config.ModeHybrid {
		var err error
		ociStore, err = storage.NewOCIStorage(r.Context(), body.OCI.toOCIConfig())
		if err != nil {
			jsonError(w, http.StatusBadRequest, "Oracle Object Storage connection failed: "+err.Error())
			return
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
	tokID, _ := storage.GenerateShortID()
	_ = s.db.CreateAPIToken(r.Context(), db.APIToken{
		ID:        tokID,
		Name:      "Initial Upload Token",
		TokenHash: tokHash,
		Prefix:    prefix,
		Scopes:    "upload",
		CreatedAt: time.Now().UTC(),
	})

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
		"local_storage_limit":    strconv.FormatInt(limitBytes, 10),
		"retention_days":         strconv.Itoa(retDays),
		"routing_images":         defaultRoute(body.RoutingImages),
		"routing_videos":         defaultRoute(body.RoutingVideos),
		"routing_files":          defaultRoute(body.RoutingFiles),
		"oci_auth_mode":          body.OCI.AuthMode,
		"oci_region":             body.OCI.Region,
		"oci_compartment_ocid":   body.OCI.CompartmentOCID,
		"oci_screenshots_bucket": body.OCI.ScreenshotsBucket,
		"oci_videos_bucket":      body.OCI.VideosBucket,
		"oci_files_bucket":       body.OCI.FilesBucket,
	}
	for k, v := range settings {
		if err := s.db.SetSetting(r.Context(), k, v); err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed saving setup settings")
			return
		}
	}

	s.cfgMu.Lock()
	s.cfg.SetupMode = false
	s.cfg.SetupToken = ""
	s.cfg.BaseURL = baseURL
	s.cfg.StorageMode = mode
	s.cfg.OCIDisabled = mode == config.ModeLocal
	s.cfg.LocalStorageLimitBytes = limitBytes
	s.cfg.RetentionDays = retDays
	s.cfg.RoutingImages = settings["routing_images"]
	s.cfg.RoutingVideos = settings["routing_videos"]
	s.cfg.RoutingFiles = settings["routing_files"]
	s.cfg.OCIScreenshotsBucket = body.OCI.ScreenshotsBucket
	s.cfg.OCIVideosBucket = body.OCI.VideosBucket
	s.cfg.OCIFilesBucket = body.OCI.FilesBucket
	s.oci = ociStore
	s.cfgMu.Unlock()

	s.auth.Configure(rawTok, "", pwHash, sessSecret, strings.HasPrefix(baseURL, "https://"))

	// Optional opt-in import of existing OCI objects (never automatic during setup!)
	if body.ImportExisting && s.cleaner != nil && ociStore != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = s.cleaner.SyncExistingFiles(ctx)
		}()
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
	usage, _ := s.db.StorageUsage(r.Context())
	s.cfgMu.RLock()
	cfg := s.cfg
	ociConnected := s.oci != nil
	ociNamespace := ""
	ociRegion := cfg.OCIRegion
	if s.oci != nil {
		ociNamespace = s.oci.Namespace()
		if s.oci.Region() != "" {
			ociRegion = s.oci.Region()
		}
	}
	s.cfgMu.RUnlock()

	jsonReply(w, http.StatusOK, map[string]any{
		"mode":                   cfg.StorageMode,
		"oci_connected":          ociConnected,
		"oci_auth_mode":          cfg.OCIAuthMode,
		"oci_namespace":          ociNamespace,
		"oci_region":             ociRegion,
		"oci_compartment_ocid":   cfg.OCICompartmentOCID,
		"oci_screenshots_bucket": cfg.OCIScreenshotsBucket,
		"oci_videos_bucket":      cfg.OCIVideosBucket,
		"oci_files_bucket":       cfg.OCIFilesBucket,
		"oci_lifecycle_warn":     s.ociLifecycleWarn,
		"local_dir":              cfg.LocalStorageDir,
		"local_limit_bytes":      cfg.LocalStorageLimitBytes,
		"min_free_disk":          cfg.MinFreeDiskBytes,
		"routing": map[string]string{
			"images": cfg.RoutingImages,
			"videos": cfg.RoutingVideos,
			"files":  cfg.RoutingFiles,
		},
		"usage": usage,
	})
}

// PATCH /api/admin/storage — Safely updates storage mode & routing without deleting/moving files.
func (s *Server) handleAdminUpdateStorage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var body struct {
		Mode          *string `json:"mode"`
		RoutingImages *string `json:"routing_images"`
		RoutingVideos *string `json:"routing_videos"`
		RoutingFiles  *string `json:"routing_files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	if body.Mode != nil {
		target := strings.ToLower(strings.TrimSpace(*body.Mode))
		if target != config.ModeLocal && target != config.ModeObject && target != config.ModeHybrid {
			jsonError(w, http.StatusBadRequest, "Mode must be local, object, or hybrid")
			return
		}
		// Prevent disabling a storage backend while files still reside in it
		if target == config.ModeLocal {
			if cnt, _ := s.db.CountByStorageType(r.Context(), storage.TypeOCI); cnt > 0 {
				jsonError(w, http.StatusConflict, "Cannot switch to local-only mode while files remain in Oracle Object Storage; move or delete them first")
				return
			}
			s.cfg.OCIDisabled = true
		} else if target == config.ModeObject {
			if s.oci == nil {
				jsonError(w, http.StatusBadRequest, "Oracle Object Storage is not configured")
				return
			}
			if cnt, _ := s.db.CountByStorageType(r.Context(), storage.TypeLocal); cnt > 0 {
				jsonError(w, http.StatusConflict, "Cannot switch to object-only mode while files remain on local SSD; move or delete them first")
				return
			}
			s.cfg.OCIDisabled = false
		} else if target == config.ModeHybrid {
			if s.oci == nil {
				jsonError(w, http.StatusBadRequest, "Oracle Object Storage is not configured")
				return
			}
			s.cfg.OCIDisabled = false
		}
		s.cfg.StorageMode = target
		_ = s.db.SetSetting(r.Context(), "storage_mode", target)
	}

	if body.RoutingImages != nil {
		s.cfg.RoutingImages = defaultRoute(*body.RoutingImages)
		_ = s.db.SetSetting(r.Context(), "routing_images", s.cfg.RoutingImages)
	}
	if body.RoutingVideos != nil {
		s.cfg.RoutingVideos = defaultRoute(*body.RoutingVideos)
		_ = s.db.SetSetting(r.Context(), "routing_videos", s.cfg.RoutingVideos)
	}
	if body.RoutingFiles != nil {
		s.cfg.RoutingFiles = defaultRoute(*body.RoutingFiles)
		_ = s.db.SetSetting(r.Context(), "routing_files", s.cfg.RoutingFiles)
	}

	jsonReply(w, http.StatusOK, map[string]any{
		"mode": s.cfg.StorageMode,
		"routing": map[string]string{
			"images": s.cfg.RoutingImages,
			"videos": s.cfg.RoutingVideos,
			"files":  s.cfg.RoutingFiles,
		},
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
