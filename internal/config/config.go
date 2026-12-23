package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Version and Commit are overridden at build time via -ldflags.
var (
	Version = "2.7.7"
	Commit  = "dev"
)

// CurrentVersion returns the normalized application version without a leading "v".
func CurrentVersion() string {
	v := strings.TrimSpace(Version)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return "0.0.0"
	}
	return v
}

// CurrentCommit returns the build commit SHA (or "dev" for local builds).
func CurrentCommit() string {
	c := strings.TrimSpace(Commit)
	if c == "" {
		return "dev"
	}
	return c
}

const (
	APIVersion = "2"

	ModeLocal  = "local"
	ModeObject = "object"
	ModeHybrid = "hybrid"

	ProviderOCI = "oci"
	ProviderS3  = "s3"

	OCIAuthInstancePrincipal = "instance_principal"
	OCIAuthConfig            = "config"
)

type Config struct {
	ListenAddr             string
	BaseURL                string
	UploadToken            string
	AdminPassword          string
	AdminPasswordHash      string
	SessionSecret          []byte
	SessionSecretFromEnv   bool
	SessionSecretFile      string
	SetupMode              bool
	SetupToken             string
	DBPath                 string
	LocalStorageDir        string
	BackupDir              string
	LocalStorageLimitBytes int64
	MinFreeDiskBytes       int64
	MaxImageSizeBytes      int64
	MaxVideoSizeBytes      int64
	MaxFileSizeBytes       int64
	MaxNoteSizeBytes       int64
	UploadChunkSizeBytes   int64
	MaxConcurrentUploads   int
	MaxConcurrentHashes    int
	RetentionDays          int
	CleanupInterval        time.Duration
	BackupInterval         time.Duration
	BackupKeepCount        int
	BackupOCIBucket        string
	AlertWarnPct           int
	AlertHighPct           int
	AlertCritPct           int
	AlertWebhookURL        string

	// Universal Storage Mode: "local", "object", or "hybrid"
	StorageMode          string
	ObjectProvider       string // "oci" or "s3"
	RoutingImages        string // "auto", "local", "oci"
	RoutingVideos        string // "auto", "local", "oci"
	RoutingFiles         string // "auto", "local", "oci"
	StorageRulesJSON     string // persisted JSON for category/size/fallback rules
	OCIAuthMode          string // "instance_principal" or "config"
	OCIConfigPath        string
	OCIProfile           string
	OCIRegion            string
	OCICompartmentOCID   string
	OCITenancyOCID       string
	OCIUserOCID          string
	OCIFingerprint       string
	OCIKeyFile           string
	OCIScreenshotsBucket string
	OCIVideosBucket      string
	OCIFilesBucket       string
	OCIDisabled          bool

	// Universal S3-compatible storage (when ObjectProvider == "s3")
	S3ProviderPreset    string
	S3Endpoint          string
	S3Region            string
	S3AccessKeyID       string
	S3SecretAccessKey   string
	S3SessionToken      string
	S3ForcePathStyle    bool
	S3ScreenshotsBucket string
	S3VideosBucket      string
	S3FilesBucket       string

	SyncUploads       bool
	LogRequests       bool
	TrustProxyHeaders bool
	LogFormat         string
	SourceURL         string
	UpdateTriggerFile string
	UpdateServiceName string
}

// Load reads configuration from environment variables.
// If required credentials are absent, Claudy enters SetupMode (protected by a one-time SetupToken)
// unless setup was already completed and persisted in SQLite.
func DatabasePath() string {
	if path := strings.TrimSpace(os.Getenv("DB_PATH")); path != "" {
		return path
	}
	if _, err := os.Stat("./data/luxora.db"); err == nil {
		return "./data/luxora.db"
	}
	return "./data/claudy.db"
}

func Load() (Config, error) {
	cfg := Config{
		ListenAddr:             envStr("LISTEN_ADDR", "127.0.0.1:8081"),
		BaseURL:                strings.TrimRight(os.Getenv("BASE_URL"), "/"),
		UploadToken:            os.Getenv("UPLOAD_TOKEN"),
		AdminPassword:          os.Getenv("ADMIN_PASSWORD"),
		AdminPasswordHash:      strings.TrimSpace(os.Getenv("ADMIN_PASSWORD_HASH")),
		SessionSecretFile:      strings.TrimSpace(os.Getenv("SESSION_SECRET_FILE")),
		SetupToken:             strings.TrimSpace(os.Getenv("SETUP_TOKEN")),
		DBPath:                 DatabasePath(),
		LocalStorageDir:        envStr("LOCAL_STORAGE_DIR", "./data/files"),
		BackupDir:              envStr("BACKUP_DIR", "./data/backups"),
		LocalStorageLimitBytes: 30 << 30, // 30 GiB
		MinFreeDiskBytes:       5 << 30,  // 5 GiB reserved for OS
		MaxImageSizeBytes:      50 << 20, // 50 MiB
		MaxVideoSizeBytes:      2 << 30,  // 2 GiB
		MaxFileSizeBytes:       2 << 30,  // 2 GiB
		MaxNoteSizeBytes:       2 << 20,  // 2 MiB
		UploadChunkSizeBytes:   8 << 20,  // 8 MiB
		MaxConcurrentUploads:   envInt("MAX_CONCURRENT_UPLOADS", 3),
		MaxConcurrentHashes:    envInt("MAX_CONCURRENT_HASHES", 1),
		RetentionDays:          envInt("RETENTION_DAYS", 30),
		CleanupInterval:        envDuration("CLEANUP_INTERVAL", 30*time.Minute),
		BackupInterval:         envDuration("BACKUP_INTERVAL", 24*time.Hour),
		BackupKeepCount:        envInt("BACKUP_KEEP_COUNT", 7),
		BackupOCIBucket:        envStr("BACKUP_OCI_BUCKET", ""),
		AlertWarnPct:           envInt("ALERT_INFO_PCT", 70),
		AlertHighPct:           envInt("ALERT_WARN_PCT", 85),
		AlertCritPct:           envInt("ALERT_CRIT_PCT", 95),
		AlertWebhookURL:        strings.TrimSpace(os.Getenv("ALERT_WEBHOOK_URL")),
		RoutingImages:          strings.ToLower(envStr("ROUTING_IMAGES", "auto")),
		RoutingVideos:          strings.ToLower(envStr("ROUTING_VIDEOS", "auto")),
		RoutingFiles:           strings.ToLower(envStr("ROUTING_FILES", "auto")),
		OCIAuthMode:            strings.ToLower(envStr("OCI_AUTH_MODE", OCIAuthInstancePrincipal)),
		OCIConfigPath:          envStr("OCI_CONFIG_FILE", ""),
		OCIProfile:             envStr("OCI_CONFIG_PROFILE", "DEFAULT"),
		OCIRegion:              envStr("OCI_REGION", ""),
		OCICompartmentOCID:     envStr("OCI_COMPARTMENT_OCID", ""),
		OCITenancyOCID:         envStr("OCI_TENANCY_OCID", ""),
		OCIUserOCID:            envStr("OCI_USER_OCID", ""),
		OCIFingerprint:         envStr("OCI_FINGERPRINT", ""),
		OCIKeyFile:             envStr("OCI_KEY_FILE", ""),
		OCIScreenshotsBucket:   envStr("OCI_SCREENSHOTS_BUCKET", "screenshots"),
		OCIVideosBucket:        envStr("OCI_VIDEOS_BUCKET", "videos"),
		OCIFilesBucket:         envStr("OCI_FILES_BUCKET", ""),
		OCIDisabled:            envBool("OCI_DISABLED", false),
		S3ProviderPreset:       strings.ToLower(envStr("S3_PROVIDER", envStr("S3_PROVIDER_PRESET", "custom"))),
		S3Endpoint:             envStr("S3_ENDPOINT", ""),
		S3Region:               envStr("S3_REGION", "auto"),
		S3AccessKeyID:          envStr("S3_ACCESS_KEY_ID", ""),
		S3SecretAccessKey:      envStr("S3_SECRET_ACCESS_KEY", ""),
		S3SessionToken:         envStr("S3_SESSION_TOKEN", ""),
		S3ForcePathStyle:       envBool("S3_FORCE_PATH_STYLE", false),
		SyncUploads:            envBool("SYNC_UPLOADS", true),
		LogRequests:            envBool("LOG_REQUESTS", false),
		TrustProxyHeaders:      envBool("TRUST_PROXY_HEADERS", true),
		LogFormat:              strings.ToLower(envStr("LOG_FORMAT", "json")),
		SourceURL:              strings.TrimSpace(os.Getenv("SOURCE_URL")),
		UpdateTriggerFile:      strings.TrimSpace(os.Getenv("UPDATE_TRIGGER_FILE")),
		UpdateServiceName:      strings.TrimSpace(os.Getenv("UPDATE_SERVICE_NAME")),
	}

	if cfg.OCIFilesBucket == "" {
		cfg.OCIFilesBucket = cfg.OCIScreenshotsBucket
	}

	s3DefaultBucket := envStr("S3_BUCKET", "")
	cfg.S3ScreenshotsBucket = envStr("S3_SCREENSHOTS_BUCKET", "")
	if cfg.S3ScreenshotsBucket == "" {
		if s3DefaultBucket != "" {
			cfg.S3ScreenshotsBucket = s3DefaultBucket
		} else {
			cfg.S3ScreenshotsBucket = "screenshots"
		}
	}
	cfg.S3VideosBucket = envStr("S3_VIDEOS_BUCKET", "")
	if cfg.S3VideosBucket == "" {
		if s3DefaultBucket != "" {
			cfg.S3VideosBucket = s3DefaultBucket
		} else {
			cfg.S3VideosBucket = "videos"
		}
	}
	cfg.S3FilesBucket = envStr("S3_FILES_BUCKET", "")
	if cfg.S3FilesBucket == "" {
		cfg.S3FilesBucket = cfg.S3ScreenshotsBucket
	}

	explicitProvider := strings.ToLower(envStr("OBJECT_PROVIDER", ""))
	switch explicitProvider {
	case ProviderS3:
		cfg.ObjectProvider = ProviderS3
	case ProviderOCI:
		cfg.ObjectProvider = ProviderOCI
	default:
		if cfg.S3AccessKeyID != "" && cfg.S3SecretAccessKey != "" {
			cfg.ObjectProvider = ProviderS3
		} else {
			cfg.ObjectProvider = ProviderOCI
		}
	}

	// Parse human-readable sizes
	var err error
	if v := os.Getenv("LOCAL_STORAGE_LIMIT"); v != "" {
		if cfg.LocalStorageLimitBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid LOCAL_STORAGE_LIMIT: %w", err)
		}
	}
	if v := os.Getenv("MIN_FREE_DISK"); v != "" {
		if cfg.MinFreeDiskBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid MIN_FREE_DISK: %w", err)
		}
	}
	if v := os.Getenv("MAX_IMAGE_SIZE"); v != "" {
		if cfg.MaxImageSizeBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid MAX_IMAGE_SIZE: %w", err)
		}
	}
	if v := os.Getenv("MAX_VIDEO_SIZE"); v != "" {
		if cfg.MaxVideoSizeBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid MAX_VIDEO_SIZE: %w", err)
		}
	}
	if v := os.Getenv("MAX_FILE_SIZE"); v != "" {
		if cfg.MaxFileSizeBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid MAX_FILE_SIZE: %w", err)
		}
	}
	if v := os.Getenv("MAX_NOTE_SIZE"); v != "" {
		if cfg.MaxNoteSizeBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid MAX_NOTE_SIZE: %w", err)
		}
	}
	if v := os.Getenv("UPLOAD_CHUNK_SIZE"); v != "" {
		if cfg.UploadChunkSizeBytes, err = ParseBytes(v); err != nil {
			return cfg, fmt.Errorf("invalid UPLOAD_CHUNK_SIZE: %w", err)
		}
	}

	if cfg.UploadChunkSizeBytes < 1<<20 {
		cfg.UploadChunkSizeBytes = 1 << 20
	}
	if cfg.MaxConcurrentUploads < 1 {
		cfg.MaxConcurrentUploads = 1
	}
	if cfg.RetentionDays < 0 {
		cfg.RetentionDays = 0
	}
	if cfg.CleanupInterval < time.Minute {
		cfg.CleanupInterval = time.Minute
	}
	if cfg.BackupKeepCount < 1 {
		cfg.BackupKeepCount = 7
	}

	if abs, err := filepath.Abs(cfg.LocalStorageDir); err == nil {
		cfg.LocalStorageDir = abs
	}
	if abs, err := filepath.Abs(cfg.DBPath); err == nil && !strings.HasPrefix(cfg.DBPath, "file:") && cfg.DBPath != ":memory:" {
		cfg.DBPath = abs
	}
	if abs, err := filepath.Abs(cfg.BackupDir); err == nil {
		cfg.BackupDir = abs
	}
	if cfg.SessionSecretFile == "" {
		path := cfg.DBPath
		if strings.HasPrefix(path, "file:") {
			raw, _, _ := strings.Cut(strings.TrimPrefix(path, "file:"), "?")
			decoded, err := url.PathUnescape(raw)
			if err != nil {
				return cfg, err
			}
			path = decoded
		}
		cfg.SessionSecretFile = filepath.Join(filepath.Dir(path), "session.key")
	}
	if abs, err := filepath.Abs(cfg.SessionSecretFile); err == nil {
		cfg.SessionSecretFile = abs
	}

	// Determine if headless env configuration is provided or if we should allow SetupMode
	hasAnyEnvAuth := cfg.UploadToken != "" || cfg.AdminPassword != "" || cfg.AdminPasswordHash != "" || cfg.BaseURL != ""
	if !hasAnyEnvAuth {
		cfg.SetupMode = true
		if cfg.SetupToken == "" {
			cfg.SetupToken = randomHex(16)
		}
		cfg.StorageMode = normalizeMode(os.Getenv("STORAGE_MODE"), ModeLocal)
		cfg.OCIDisabled = cfg.StorageMode == ModeLocal
		if sec := os.Getenv("SESSION_SECRET"); sec != "" {
			if len(sec) < 32 {
				return cfg, errors.New("SESSION_SECRET must be at least 32 bytes")
			}
			cfg.SessionSecret = []byte(sec)
			cfg.SessionSecretFromEnv = true
		} else {
			secBytes, err := randomBytes(32)
			if err != nil {
				return cfg, fmt.Errorf("generate session secret: %w", err)
			}
			cfg.SessionSecret = secBytes
		}
		return cfg, nil
	}

	// Headless / existing production .env validation
	if len(cfg.UploadToken) < 32 {
		return cfg, errors.New("UPLOAD_TOKEN must be at least 32 characters")
	}
	allowInsecure := envBool("ALLOW_INSECURE_BASE_URL", false)
	if !strings.HasPrefix(cfg.BaseURL, "https://") && !(allowInsecure && strings.HasPrefix(cfg.BaseURL, "http://")) {
		return cfg, errors.New("BASE_URL must start with https://")
	}
	if cfg.AdminPasswordHash == "" && (strings.HasPrefix(cfg.AdminPassword, "$argon2id$") || strings.HasPrefix(cfg.AdminPassword, "scrypt$")) {
		cfg.AdminPasswordHash = cfg.AdminPassword
		cfg.AdminPassword = ""
	}
	if cfg.AdminPasswordHash == "" {
		if len(cfg.AdminPassword) < 12 {
			return cfg, errors.New("ADMIN_PASSWORD is required and must be at least 12 characters")
		}
		if cfg.AdminPassword == cfg.UploadToken {
			return cfg, errors.New("ADMIN_PASSWORD must be different from UPLOAD_TOKEN")
		}
	}

	// Resolve STORAGE_MODE with 100% backward compatibility for existing production servers:
	// If STORAGE_MODE is unset on an already-configured server (and OCI_DISABLED != true), keep hybrid!
	explicitMode := strings.ToLower(strings.TrimSpace(os.Getenv("STORAGE_MODE")))
	switch explicitMode {
	case ModeLocal, ModeObject, ModeHybrid:
		cfg.StorageMode = explicitMode
	case "":
		if cfg.OCIDisabled {
			cfg.StorageMode = ModeLocal
		} else {
			cfg.StorageMode = ModeHybrid
		}
	default:
		return cfg, fmt.Errorf("invalid STORAGE_MODE %q (use local, object, or hybrid)", explicitMode)
	}
	if cfg.StorageMode == ModeLocal {
		cfg.OCIDisabled = true
	}

	// Clamp concurrent password hashing slots to bound Argon2id RAM usage.
	if cfg.MaxConcurrentHashes < 1 {
		cfg.MaxConcurrentHashes = 1
	} else if cfg.MaxConcurrentHashes > 8 {
		cfg.MaxConcurrentHashes = 8
	}

	// Independent 32-byte cryptographically random SessionSecret (never derived from password or hash).
	if sec := os.Getenv("SESSION_SECRET"); sec != "" {
		if len(sec) < 32 {
			return cfg, errors.New("SESSION_SECRET must be at least 32 bytes")
		}
		cfg.SessionSecret = []byte(sec)
		cfg.SessionSecretFromEnv = true
	} else {
		secBytes, err := randomBytes(32)
		if err != nil {
			return cfg, fmt.Errorf("generate session secret: %w", err)
		}
		cfg.SessionSecret = secBytes
	}

	return cfg, nil
}

func (c Config) UsesOCI() bool {
	return c.UsesObjectStorage()
}

func (c Config) UsesObjectStorage() bool {
	return !c.OCIDisabled && (c.StorageMode == ModeObject || c.StorageMode == ModeHybrid)
}

func (c Config) MaxUploadBytes() int64 {
	m := c.MaxFileSizeBytes
	if c.MaxVideoSizeBytes > m {
		m = c.MaxVideoSizeBytes
	}
	if c.MaxImageSizeBytes > m {
		m = c.MaxImageSizeBytes
	}
	return m
}

func (c Config) IsHTTPS() bool {
	return strings.HasPrefix(c.BaseURL, "https://")
}

func normalizeMode(raw, def string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ModeLocal:
		return ModeLocal
	case ModeObject:
		return ModeObject
	case ModeHybrid:
		return ModeHybrid
	default:
		return def
	}
}

func randomBytes(nBytes int) ([]byte, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func randomHex(nBytes int) string {
	b, _ := randomBytes(nBytes)
	return hex.EncodeToString(b)
}

// ParseBytes parses human-readable sizes like "2GB", "500MB", "10GiB", or plain integers.
func ParseBytes(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, errors.New("empty size")
	}
	suffixes := []struct {
		suffix string
		mult   int64
	}{
		{"TIB", 1 << 40}, {"TB", 1 << 40}, {"T", 1 << 40},
		{"GIB", 1 << 30}, {"GB", 1 << 30}, {"G", 1 << 30},
		{"MIB", 1 << 20}, {"MB", 1 << 20}, {"M", 1 << 20},
		{"KIB", 1 << 10}, {"KB", 1 << 10}, {"K", 1 << 10},
		{"B", 1},
	}
	for _, item := range suffixes {
		if strings.HasSuffix(s, item.suffix) {
			numStr := strings.TrimSpace(strings.TrimSuffix(s, item.suffix))
			val, err := strconv.ParseFloat(numStr, 64)
			if err != nil || val < 0 {
				return 0, fmt.Errorf("invalid size %q", s)
			}
			return int64(val * float64(item.mult)), nil
		}
	}
	val, err := strconv.ParseInt(s, 10, 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return val, nil
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes"
}

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}
