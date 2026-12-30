package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"macshot-go/internal/analytics"
	"macshot-go/internal/auth"
	"macshot-go/internal/backup"
	"macshot-go/internal/cleaner"
	"macshot-go/internal/config"
	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
	"macshot-go/internal/sysstats"
	"macshot-go/internal/updater"
)

type Server struct {
	background          context.Context
	imports             sync.WaitGroup
	setupMu             sync.Mutex
	spaceMu             sync.Mutex
	reserved, unwritten int64
	cfgMu               sync.RWMutex
	cfg                 config.Config
	db                  *db.DB
	local               *storage.LocalStorage
	objectRef           atomic.Pointer[storage.ObjectHolder]
	auth                *auth.Manager
	stats               *sysstats.Collector
	cleaner             *cleaner.Cleaner
	media               *media.Processor
	analytics           *analytics.Tracker
	backups             *backup.Manager
	updater             *updater.Manager
	logger              *slog.Logger
	maintenanceMode     atomic.Bool
	inFlightMutating    atomic.Int64
	webFS               fs.FS
	indexHTML           string
	indexPrefix         string
	indexSuffix         string
	indexHasMarker      bool
	indexPlainBytes     []byte
	metaCache           *metaCache
	ociLifecycleWarn    atomic.Bool

	uploadSem       chan struct{}
	uploadLimit     *ratelimit.Limiter
	authLimit       *ratelimit.Limiter
	authGlobalLimit *ratelimit.Limiter
	generalLimit    *ratelimit.Limiter

	quotaMu       sync.Mutex
	ownerQuotaMu  map[string]*sync.Mutex
	reservedQuota map[string]int64

	moveJobs          *moveJobManager
	integrityJobs     *integrityManager
	passkeyChallenges *passkeyChallengeStore
	policyCache       atomic.Pointer[uploadPolicy]
	urlFetchClient    *http.Client
	urlUploadSem      chan struct{}
	davFailTracker    *davAuthFailTracker
	davLocks          *webdavLockStore
	davPathLocks      *davPathLocker
}

// SetURLFetchClientForTest overrides the outbound HTTP client used by URL uploads in tests.
func (s *Server) SetURLFetchClientForTest(c *http.Client) {
	s.urlFetchClient = c
}

type Dependencies struct {
	Background       context.Context
	Config           config.Config
	DB               *db.DB
	Local            *storage.LocalStorage
	OCI              storage.ObjectBackend
	Auth             *auth.Manager
	Stats            *sysstats.Collector
	Cleaner          *cleaner.Cleaner
	Media            *media.Processor
	Analytics        *analytics.Tracker
	Backups          *backup.Manager
	Updater          *updater.Manager
	Logger           *slog.Logger
	WebFS            fs.FS
	OCILifecycleWarn bool
}

func New(deps Dependencies) *Server {
	if deps.Background == nil {
		deps.Background = context.Background()
	}
	s := &Server{
		background:      deps.Background,
		cfg:             deps.Config,
		db:              deps.DB,
		local:           deps.Local,
		auth:            deps.Auth,
		stats:           deps.Stats,
		cleaner:         deps.Cleaner,
		media:           deps.Media,
		analytics:       deps.Analytics,
		backups:         deps.Backups,
		updater:         deps.Updater,
		logger:          deps.Logger,
		webFS:           deps.WebFS,
		metaCache:       newMetaCache(512, 30*time.Second),
		uploadSem:         make(chan struct{}, max(1, deps.Config.MaxConcurrentUploads)),
		urlUploadSem:      make(chan struct{}, 2),
		urlFetchClient:    newSafeURLFetchClient(),
		passkeyChallenges: newPasskeyChallengeStore(),
		davFailTracker:    newDAVAuthFailTracker(),
		davLocks:          newWebDAVLockStore(),
		davPathLocks:      newDAVPathLocker(),
		uploadLimit:     ratelimit.New(45, 15),
		authLimit:       ratelimit.New(10, 5),
		authGlobalLimit: ratelimit.New(20, 10),
		generalLimit:    ratelimit.New(400, 120),
		moveJobs:        newMoveJobManager(),
		integrityJobs:   newIntegrityManager(),
	}
	s.setObject(deps.OCI)
	s.ociLifecycleWarn.Store(deps.OCILifecycleWarn)

	if deps.Cleaner != nil {
		deps.Cleaner.Invalidate = s.metaCache.Invalidate
	}
	if deps.Media != nil {
		deps.Media.SetOnUpdate(s.metaCache.Invalidate)
	}
	if deps.WebFS != nil {
		if b, err := fs.ReadFile(deps.WebFS, "index.html"); err == nil {
			s.indexHTML = string(b)
		}
	}
	if s.indexHTML == "" {
		s.indexHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Claudy</title><!-- OG_TAGS --></head><body><div id="app">Claudy</div></body></html>`
	}
	if idx := strings.Index(s.indexHTML, "<!-- OG_TAGS -->"); idx >= 0 {
		s.indexHasMarker = true
		s.indexPrefix = s.indexHTML[:idx]
		s.indexSuffix = s.indexHTML[idx+len("<!-- OG_TAGS -->"):]
		s.indexPlainBytes = []byte(s.indexPrefix + s.indexSuffix)
	} else {
		s.indexPlainBytes = []byte(s.indexHTML)
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health, Capabilities & Upload API (only under /api/)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("HEAD /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/ready", s.handleReady)
	mux.HandleFunc("GET /api/info", s.handlePublicInfo)
	mux.HandleFunc("POST /api/upload", s.handleUpload)

	// Initial Setup Wizard API (locked permanently after setup completes)
	mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/setup/oci/discover", s.requireSetupAuth(s.handleOCIDiscover))
	mux.HandleFunc("POST /api/setup/oci/test", s.requireSetupAuth(s.handleOCITest))
	mux.HandleFunc("POST /api/setup/s3/discover", s.requireSetupAuth(s.handleS3Discover))
	mux.HandleFunc("POST /api/setup/s3/test", s.requireSetupAuth(s.handleS3Test))
	mux.HandleFunc("POST /api/setup/complete", s.requireSetupAuth(s.handleSetupComplete))

	// Resumable Uploads (/api/uploads/*)
	mux.HandleFunc("POST /api/uploads", s.handleResumableInit)
	mux.HandleFunc("HEAD /api/uploads/{id}", s.handleResumableHead)
	mux.HandleFunc("PATCH /api/uploads/{id}", s.handleResumablePatch)
	mux.HandleFunc("POST /api/uploads/{id}/complete", s.handleResumableComplete)
	mux.HandleFunc("DELETE /api/uploads/{id}", s.handleResumableDelete)

	// Public File API (/api/files/*)
	mux.HandleFunc("GET /api/files/{id}", s.handlePublicFileMeta)
	mux.HandleFunc("GET /api/files/{id}/thumb", s.handleFileThumb)
	mux.HandleFunc("GET /api/files/{id}/text", s.handleFileText)
	mux.HandleFunc("GET /api/files/{id}/archive", s.handleFileArchive)

	// Public Share Links (/api/shares/*)
	mux.HandleFunc("GET /api/shares/{key}", s.handlePublicShareMeta)
	mux.HandleFunc("POST /api/shares/{key}/unlock", s.requireSameOrigin(s.handlePublicShareUnlock))
	mux.HandleFunc("GET /api/shares/{key}/download", s.handlePublicShareDownload)
	mux.HandleFunc("HEAD /api/shares/{key}/download", s.handlePublicShareDownload)
	mux.HandleFunc("GET /api/shares/{key}/files/{fileID}", s.handlePublicShareDownload)
	mux.HandleFunc("HEAD /api/shares/{key}/files/{fileID}", s.handlePublicShareDownload)
	mux.HandleFunc("GET /api/shares/{key}/thumb", s.handlePublicShareThumb)
	// Public share & oEmbed endpoints
	mux.HandleFunc("GET /api/oembed", s.handleOEmbed)
	mux.HandleFunc("GET /api/shares/{key}/thumb/{fileID}", s.handlePublicShareThumb)
	mux.HandleFunc("GET /api/shares/{key}/text", s.handlePublicShareText)
	mux.HandleFunc("GET /api/shares/{key}/text/{fileID}", s.handlePublicShareText)
	mux.HandleFunc("GET /api/shares/{key}/archive", s.handlePublicShareArchive)
	mux.HandleFunc("GET /api/shares/{key}/archive/{fileID}", s.handlePublicShareArchive)
	mux.HandleFunc("GET /api/shares/{key}/zip", s.handlePublicShareZIP)

	// Auth & Account API (/api/auth/*, /api/account/*)
	mux.HandleFunc("POST /api/auth/login", s.handleAdminLogin)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/logout", s.requireSameOrigin(s.handleAdminLogout))
	mux.HandleFunc("GET /api/auth/me", s.handleAdminMe)
	mux.HandleFunc("GET /api/auth/passkey/status", s.handlePasskeyStatus)
	mux.HandleFunc("POST /api/auth/passkey/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkey/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("POST /api/account/password", s.handleAccountChangePassword)
	mux.HandleFunc("GET /api/account/passkeys", s.requireUser(s.handleListPasskeys))
	mux.HandleFunc("POST /api/account/passkeys/register/begin", s.requireUserCSRF(s.handlePasskeyRegisterBegin))
	mux.HandleFunc("POST /api/account/passkeys/register/finish", s.requireUserCSRF(s.handlePasskeyRegisterFinish))
	mux.HandleFunc("DELETE /api/account/passkeys/{id}", s.requireUserCSRF(s.handleDeletePasskey))

	// Workspace API (/api/admin/* — personal scope for users & admins; shared folder access where granted)
	mux.HandleFunc("GET /api/admin/files", s.requireUser(s.handleAdminListFiles))
	mux.HandleFunc("PATCH /api/admin/files/{id}", s.requireUserCSRF(s.handleAdminUpdateFile))
	mux.HandleFunc("DELETE /api/admin/files/{id}", s.requireUserCSRF(s.handleAdminDeleteFile))
	mux.HandleFunc("POST /api/admin/files/{id}/restore", s.requireUserCSRF(s.handleAdminRestoreFile))
	mux.HandleFunc("POST /api/admin/files/{id}/move", s.requireUserCSRF(s.handleAdminMoveFile))
	mux.HandleFunc("GET /api/admin/files/{id}/neighbors", s.requireUser(s.handleAdminFileNeighbors))
	mux.HandleFunc("POST /api/admin/files/bulk", s.requireUserCSRF(s.handleAdminBulkFiles))
	mux.HandleFunc("POST /api/admin/files/zip", s.zipDownload)
	mux.HandleFunc("GET /api/admin/folders", s.requireUser(s.handleAdminListFolders))
	mux.HandleFunc("POST /api/admin/folders", s.requireUserCSRF(s.handleAdminCreateFolder))
	mux.HandleFunc("PATCH /api/admin/folders/{id}", s.requireUserCSRF(s.handleAdminUpdateFolder))
	mux.HandleFunc("DELETE /api/admin/folders/{id}", s.requireUserCSRF(s.handleAdminDeleteFolder))
	mux.HandleFunc("POST /api/admin/folders/{id}/restore", s.requireUserCSRF(s.handleAdminRestoreFolder))
	mux.HandleFunc("GET /api/admin/folders/{id}/shares", s.handleAdminListFolderShares)
	mux.HandleFunc("POST /api/admin/folders/{id}/shares", s.handleAdminUpsertFolderShare)
	mux.HandleFunc("DELETE /api/admin/folders/{id}/shares/{userId}", s.handleAdminDeleteFolderShare)
	mux.HandleFunc("GET /api/admin/shared-folders", s.handleAdminListSharedFolders)
	mux.HandleFunc("GET /api/admin/tags", s.requireUser(s.handleAdminListTags))
	mux.HandleFunc("POST /api/admin/tags", s.requireUserCSRF(s.handleAdminCreateTag))
	mux.HandleFunc("PATCH /api/admin/tags/{id}", s.requireUserCSRF(s.handleAdminUpdateTag))
	mux.HandleFunc("DELETE /api/admin/tags/{id}", s.requireUserCSRF(s.handleAdminDeleteTag))
	mux.HandleFunc("GET /api/admin/shares", s.requireUser(s.handleAdminListShares))
	mux.HandleFunc("POST /api/admin/shares", s.requireUserCSRF(s.handleAdminCreateShare))
	mux.HandleFunc("PATCH /api/admin/shares/{id}", s.requireUserCSRF(s.handleAdminUpdateShare))
	mux.HandleFunc("DELETE /api/admin/shares/{id}", s.requireUserCSRF(s.handleAdminDeleteShare))
	mux.HandleFunc("GET /api/admin/trash/settings", s.requireUser(s.handleAdminGetTrashSettings))
	mux.HandleFunc("PATCH /api/admin/trash/settings", s.requireAdminCSRF(s.handleAdminUpdateTrashSettings))
	mux.HandleFunc("GET /api/admin/policies/upload", s.requireUser(s.handleGetUploadPolicy))
	mux.HandleFunc("PATCH /api/admin/policies/upload", s.requireAdminCSRF(s.handleUpdateUploadPolicy))
	mux.HandleFunc("GET /api/account/trash", s.requireUser(s.handleAccountGetTrash))
	mux.HandleFunc("PATCH /api/account/trash", s.requireUserCSRF(s.handleAccountUpdateTrash))
	mux.HandleFunc("POST /api/admin/trash/empty", s.requireUserCSRF(s.handleAdminEmptyTrash))
	mux.HandleFunc("POST /api/admin/upload", s.requireUserCSRF(s.handleAdminUpload))
	mux.HandleFunc("POST /api/admin/upload-url", s.requireUserCSRF(s.handleAdminUploadFromURL))
	mux.HandleFunc("POST /api/admin/notes", s.requireUserCSRF(s.handleAdminCreateNote))
	mux.HandleFunc("GET /api/admin/stats", s.requireUser(s.handleAdminStats))
	mux.HandleFunc("GET /api/admin/analytics", s.requireUser(s.handleAdminAnalytics))
	mux.HandleFunc("GET /api/admin/analytics/users", s.handleAdminAnalyticsUsers)
	mux.HandleFunc("GET /api/admin/analytics/users/{id}", s.handleAdminAnalyticsUserDetail)
	mux.HandleFunc("GET /api/admin/audit-log", s.handleAdminListAuditLog)
	mux.HandleFunc("POST /api/admin/sync", s.requireAdminCSRF(s.handleAdminSync))
	mux.HandleFunc("GET /api/admin/tokens", s.requireUser(s.handleAdminListTokens))
	mux.HandleFunc("POST /api/admin/tokens", s.requireUserCSRF(s.handleAdminCreateToken))
	mux.HandleFunc("PATCH /api/admin/tokens/{id}", s.requireUserCSRF(s.handleAdminRenameToken))
	mux.HandleFunc("DELETE /api/admin/tokens/{id}", s.requireUserCSRF(s.handleAdminRevokeToken))
	mux.HandleFunc("GET /api/admin/multiuser", s.handleAdminGetMultiUser)
	mux.HandleFunc("PATCH /api/admin/multiuser", s.handleAdminUpdateMultiUser)
	mux.HandleFunc("GET /api/admin/users", s.handleAdminListUsers)
	mux.HandleFunc("POST /api/admin/users", s.handleAdminCreateUser)
	mux.HandleFunc("PATCH /api/admin/users/{id}", s.handleAdminUpdateUser)
	mux.HandleFunc("DELETE /api/admin/users/{id}", s.handleAdminDeleteUser)
	mux.HandleFunc("GET /api/admin/invites", s.handleAdminListInvites)
	mux.HandleFunc("POST /api/admin/invites", s.handleAdminCreateInvite)
	mux.HandleFunc("DELETE /api/admin/invites/{id}", s.handleAdminDeleteInvite)
	mux.HandleFunc("GET /api/admin/backups", s.requireAdmin(s.handleAdminListBackups))
	mux.HandleFunc("POST /api/admin/backups", s.requireAdminCSRF(s.handleAdminCreateBackup))
	mux.HandleFunc("GET /api/admin/storage", s.requireAdmin(s.handleAdminGetStorage))
	mux.HandleFunc("PATCH /api/admin/storage", s.requireAdminCSRF(s.handleAdminUpdateStorage))
	mux.HandleFunc("POST /api/admin/storage/moves", s.requireUserCSRF(s.handleAdminStartBulkMove))
	mux.HandleFunc("GET /api/admin/storage/moves", s.requireUser(s.handleAdminGetMoveJob))
	mux.HandleFunc("POST /api/admin/storage/moves/{id}/cancel", s.requireUserCSRF(s.handleAdminCancelMoveJob))
	mux.HandleFunc("POST /api/admin/storage/moves/{id}/retry", s.requireUserCSRF(s.handleAdminRetryMoveJob))
	mux.HandleFunc("POST /api/admin/storage/integrity", s.requireUserCSRF(s.handleAdminStartIntegrity))
	mux.HandleFunc("GET /api/admin/storage/integrity", s.requireUser(s.handleAdminGetIntegrity))
	mux.HandleFunc("POST /api/admin/storage/integrity/{id}/cancel", s.requireUserCSRF(s.handleAdminCancelIntegrity))
	mux.HandleFunc("POST /api/admin/storage/orphans/scan", s.requireAdminCSRF(s.handleAdminScanOrphans))
	mux.HandleFunc("DELETE /api/admin/storage/orphans", s.requireAdminCSRF(s.handleAdminDeleteOrphan))
	mux.HandleFunc("POST /api/admin/auth/rehash", s.requireAdminCSRF(s.handleAdminRehashPassword))
	mux.HandleFunc("POST /api/admin/storage/oci/discover", s.requireAdminCSRF(s.handleOCIDiscover))
	mux.HandleFunc("POST /api/admin/storage/oci/test", s.requireAdminCSRF(s.handleOCITest))
	mux.HandleFunc("POST /api/admin/storage/s3/discover", s.requireAdminCSRF(s.handleS3Discover))
	mux.HandleFunc("POST /api/admin/storage/s3/test", s.requireAdminCSRF(s.handleS3Test))
	mux.HandleFunc("GET /api/admin/update", s.requireAdmin(s.handleAdminUpdateStatus))
	mux.HandleFunc("PATCH /api/admin/update/settings", s.requireAdminCSRF(s.handleAdminUpdateSettings))
	mux.HandleFunc("POST /api/admin/update/check", s.requireAdminCSRF(s.handleAdminUpdateCheck))
	mux.HandleFunc("POST /api/admin/update/install", s.requireAdminCSRF(s.handleAdminUpdateInstall))

	// Catch-all for unknown /api/* routes: ALWAYS JSON 404, never HTML
	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.HandleFunc("/api", s.handleAPINotFound)

	// Optional WebDAV endpoint (/dav/*) — opt-in via Settings -> Policies
	mux.HandleFunc("/dav/", s.handleWebDAV)
	mux.HandleFunc("/dav", s.handleWebDAV)

	// Preserved legacy public links ONLY for previously published files
	mux.HandleFunc("GET /screenshots/{name}", s.handleLegacyBucketDownload("screenshots"))
	mux.HandleFunc("HEAD /screenshots/{name}", s.handleLegacyBucketDownload("screenshots"))
	mux.HandleFunc("GET /videos/{name}", s.handleLegacyBucketDownload("videos"))
	mux.HandleFunc("HEAD /videos/{name}", s.handleLegacyBucketDownload("videos"))
	mux.HandleFunc("GET /raw/{bucket}/{name}", s.handleLegacyRawDownload)
	mux.HandleFunc("HEAD /raw/{bucket}/{name}", s.handleLegacyRawDownload)
	mux.HandleFunc("GET /v/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !storage.IsValidAnyID(id) {
			http.NotFound(w, r)
			return
		}
		s.handleViewerPage(w, r, id)
	})

	// Optional build-tag pprof endpoints (-tags pprof)
	registerPprof(mux)

	// Root & frontend routes + clean short links (/{id} and /{id}.{ext})
	mux.HandleFunc("/", s.handleRootAndShortLinks)

	return s.withMiddleware(mux)
}

func isBinaryPath(p string) bool {
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || dot+1 >= len(p) {
		return false
	}
	ext := p[dot+1:]
	switch len(ext) {
	case 2:
		return strings.EqualFold(ext, "7z") || strings.EqualFold(ext, "xz") || strings.EqualFold(ext, "gz")
	case 3:
		return strings.EqualFold(ext, "png") || strings.EqualFold(ext, "jpg") || strings.EqualFold(ext, "gif") ||
			strings.EqualFold(ext, "mp4") || strings.EqualFold(ext, "mov") || strings.EqualFold(ext, "mkv") ||
			strings.EqualFold(ext, "avi") || strings.EqualFold(ext, "mp3") || strings.EqualFold(ext, "wav") ||
			strings.EqualFold(ext, "ogg") || strings.EqualFold(ext, "m4a") || strings.EqualFold(ext, "zip") ||
			strings.EqualFold(ext, "tgz") || strings.EqualFold(ext, "bz2") || strings.EqualFold(ext, "rar") ||
			strings.EqualFold(ext, "zst") || strings.EqualFold(ext, "pdf") || strings.EqualFold(ext, "bin") ||
			strings.EqualFold(ext, "exe") || strings.EqualFold(ext, "dmg")
	case 4:
		return strings.EqualFold(ext, "jpeg") || strings.EqualFold(ext, "webp") || strings.EqualFold(ext, "avif") ||
			strings.EqualFold(ext, "heic") || strings.EqualFold(ext, "webm") || strings.EqualFold(ext, "opus") ||
			strings.EqualFold(ext, "flac")
	default:
		return false
	}
}

func (s *Server) httpsBase() bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg.IsHTTPS()
}

const transferIdle = 90 * time.Second

type transferBody struct {
	io.ReadCloser
	controller *http.ResponseController
	remaining  int
}

func (b *transferBody) Read(p []byte) (int, error) {
	// A trickle of individual bytes must not renew an upload indefinitely.
	if b.remaining <= 0 {
		_ = b.controller.SetReadDeadline(time.Now().Add(transferIdle))
		b.remaining = 256 << 10
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= n
	return n, err
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if r.TLS != nil || s.httpsBase() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}

		p := r.URL.Path
		if p == "/api/health" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			s.handleHealth(w, r)
			return
		}

		isMutating := r.Method != http.MethodGet && r.Method != http.MethodHead
		if isMutating {
			if s.maintenanceMode.Load() {
				w.Header().Set("Retry-After", "10")
				jsonError(w, http.StatusServiceUnavailable, "server is updating, please retry shortly")
				return
			}
			if p != "/api/admin/update/install" {
				s.inFlightMutating.Add(1)
				defer s.inFlightMutating.Add(-1)
			}
		}

		needLog := s.cfg.LogRequests || (r.Method != http.MethodGet && r.Method != http.MethodHead)
		var start time.Time
		if needLog {
			start = time.Now()
		}

		if r.Body != nil && (p == "/api/upload" || p == "/api/admin/upload" || (r.Method == "PATCH" && strings.HasPrefix(p, "/api/uploads/")) || (r.Method == http.MethodPut && strings.HasPrefix(p, "/dav/"))) {
			r.Body = &transferBody{ReadCloser: r.Body, controller: http.NewResponseController(w)}
		}
		var outWriter http.ResponseWriter = w
		var gz *gzipResponseWriter
		if r.Method == http.MethodGet &&
			r.Header.Get("Range") == "" &&
			!strings.HasSuffix(p, "/thumb") &&
			!strings.HasSuffix(p, "/zip") &&
			!isBinaryPath(p) &&
			strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			gz = &gzipResponseWriter{ResponseWriter: w}
			outWriter = gz
			defer gz.Close()
		}

		rw := &statusRecorder{ResponseWriter: outWriter, status: 200}
		next.ServeHTTP(rw, r)

		if rw.status >= 500 && s.analytics != nil {
			s.analytics.IncError()
		}

		if needLog || rw.status >= 400 {
			if start.IsZero() {
				start = time.Now()
			}
			s.logger.Info("http_request",
				"method", r.Method,
				"path", redactLogPath(p),
				"status", rw.status,
				"bytes", rw.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
				"ip", ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders),
			)
		}
	})
}

func redactLogPath(p string) string {
	if strings.HasPrefix(p, "/s/") {
		return "/s/[redacted]"
	}
	if strings.HasPrefix(p, "/api/shares/") {
		rest := strings.TrimPrefix(p, "/api/shares/")
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			return "/api/shares/[redacted]" + rest[idx:]
		}
		return "/api/shares/[redacted]"
	}
	return p
}

type statusRecorder struct {
	http.ResponseWriter
	refresh time.Time
	status  int
	bytes   int64
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *statusRecorder) refreshWrite() {
	if now := time.Now(); !now.Before(r.refresh) {
		_ = http.NewResponseController(r.ResponseWriter).SetWriteDeadline(now.Add(transferIdle))
		r.refresh = now.Add(10 * time.Second)
	}
}

func (r *statusRecorder) WriteHeader(code int) {
	r.refreshWrite()
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	r.refreshWrite()
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) ReadFrom(src io.Reader) (int64, error) {
	// Keep sendfile available for ServeContent, renewing the write deadline
	// between bounded segments without wrapping the underlying file.
	if limited, ok := src.(*io.LimitedReader); ok {
		if rf, ok := r.ResponseWriter.(io.ReaderFrom); ok {
			var total int64
			for limited.N > 0 {
				r.refreshWrite()
				count := min(limited.N, 1<<20)
				n, err := rf.ReadFrom(io.LimitReader(limited.R, count))
				total += n
				r.bytes += n
				limited.N -= n
				if err != nil || n < count {
					return total, err
				}
			}
			return total, nil
		}
	}
	buf := storage.BufferPool.Get().(*[]byte)
	defer storage.BufferPool.Put(buf)
	return io.CopyBuffer(struct{ io.Writer }{r}, src, *buf)
}

func (s *Server) configSnapshot() config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}
func (s *Server) getObject() storage.ObjectBackend {
	h := s.objectRef.Load()
	if h == nil {
		return nil
	}
	return h.Backend
}

func (s *Server) setObject(b storage.ObjectBackend) {
	if b == nil {
		s.objectRef.Store(nil)
	} else {
		s.objectRef.Store(&storage.ObjectHolder{Backend: b})
	}
	if s.cleaner != nil {
		s.cleaner.SetObjectBackend(b)
	} else if s.db != nil && s.local != nil {
		s.db.SetDestinations(s.local.BaseDir(), b)
	}
	if s.media != nil {
		s.media.SetObjectBackend(b)
	}
	if s.backups != nil {
		s.backups.SetObjectBackend(b)
	}
}

func (s *Server) resolveUseLocal(detected storage.DetectedFormat, override string) bool {
	return s.resolveUseLocalWithRules(detected, 0, override)
}

var (
	healthJSON   = []byte("{\"app\":\"claudy\",\"status\":\"ok\"}\n")
	healthLenStr = strconv.Itoa(len(healthJSON))
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", healthLenStr)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(healthJSON)
}

func extractToken(r *http.Request) string {
	if tok := strings.TrimSpace(r.Header.Get("X-Upload-Token")); tok != "" {
		return tok
	}
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}

func (s *Server) checkUploadAuth(ctx context.Context, rawToken string) bool {
	if rawToken == "" {
		return false
	}
	if s.auth.CheckUploadToken(rawToken) {
		return true
	}
	hash := auth.HashToken(rawToken)
	tok, err := s.db.FindAPITokenByHash(ctx, hash)
	if err != nil || tok.Revoked {
		return false
	}
	if tok.ExpiresAt != nil && time.Now().UTC().After(*tok.ExpiresAt) {
		return false
	}
	allowed := false
	for scope := range strings.FieldsFuncSeq(tok.Scopes, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		if scope == "upload" || scope == "admin" {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	if tok.LastUsedAt == nil || time.Since(*tok.LastUsedAt) > time.Minute {
		touch, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		s.db.TouchAPIToken(touch, tok.ID)
	}
	return true
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	ownerID, _, ok := s.resolveUploadAuth(r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	s.processUpload(w, r, ownerID)
}

type finalizeInput struct {
	SessionID     string
	TempPath      string
	OriginalName  string
	Size          int64
	SHA256        string
	Detected      storage.DetectedFormat
	UseLocal      bool
	RetentionDays int
	Pinned        bool
	FolderID      string
	OwnerID       string
	Language      string
	IsNote        bool
}

func (s *Server) generateUniqueID(ctx context.Context) (string, error) {
	for i := 0; i < 8; i++ {
		id, err := storage.GenerateShortID()
		if err != nil {
			return "", err
		}
		exists, err := s.db.ExistsID(ctx, id)
		if err != nil {
			return "", err
		}
		if !exists {
			return id, nil
		}
	}
	return "", errors.New("could not generate unique short id")
}

func (s *Server) finalizeUploadedTempFile(ctx context.Context, in finalizeInput) (db.FileRecord, error) {
	origTempPath := in.TempPath
	var derivedPaths []string
	succeeded := false
	defer func() {
		// On error, clean up derived temp files while preserving origTempPath so callers
		// (and resumable upload sessions) can clean up or retry cleanly.
		if !succeeded {
			for _, p := range derivedPaths {
				if p != "" && p != origTempPath {
					s.local.RemoveTempFile(p)
				}
			}
			return
		}
		for _, p := range derivedPaths {
			if p != "" && p != in.TempPath {
				s.local.RemoveTempFile(p)
			}
		}
		if origTempPath != "" && origTempPath != in.TempPath {
			s.local.RemoveTempFile(origTempPath)
		}
	}()

	if in.TempPath != "" && in.Detected.Kind == "image" {
		pol := s.getUploadPolicy(ctx)
		syncUploads := s.configSnapshot().SyncUploads
		optimized := false
		if pol.OptimizeImages {
			// Run optimization first: Go jpeg/png re-encoding drops EXIF/GPS/XMP while baking
			// EXIF Orientation into pixels and preserving ICC_PROFILE, avoiding double I/O.
			if optPath, newSize, newSHA, didOpt, err := media.OptimizeImageFileSynced(in.TempPath, in.Detected.Ext, syncUploads); err == nil && didOpt {
				derivedPaths = append(derivedPaths, optPath)
				in.TempPath = optPath
				in.Size = newSize
				in.SHA256 = newSHA
				optimized = true
			}
		}
		if pol.StripEXIF && !optimized {
			if cleanPath, newSize, newSHA, stripped, err := media.StripImageMetadataFileSynced(in.TempPath, in.Detected.Ext, syncUploads); err == nil && stripped {
				derivedPaths = append(derivedPaths, cleanPath)
				in.TempPath = cleanPath
				in.Size = newSize
				in.SHA256 = newSHA
			}
		}
	}
	defer s.db.BeginObject()()
	defer s.db.LockBlob(in.SHA256)()
	if err := ctx.Err(); err != nil {
		return db.FileRecord{}, err
	}
	mode := s.configSnapshot().StorageMode
	if mode == config.ModeLocal {
		in.UseLocal = true
	} else if mode == config.ModeObject {
		in.UseLocal = false
	}
	id, err := s.generateUniqueID(ctx)
	if err != nil {
		return db.FileRecord{}, err
	}

	targetStorage := storage.TypeOCI
	if in.UseLocal {
		targetStorage = storage.TypeLocal
	}

	ext := in.Detected.Ext
	if ext == "" {
		ext = "bin"
	}
	filename := id + "." + ext
	origName := in.OriginalName
	if origName == "" {
		origName = filename
	}

	var storagePath, bucket, storedFilename, etag string
	deduped := false

	// Check SHA-256 deduplication for the target storage backend
	if in.SHA256 != "" {
		if existingBlob, err := s.db.FindBlob(ctx, in.SHA256, targetStorage); err == nil && existingBlob.Size == in.Size {
			// Verify physical object still exists before deduplicating
			var headErr error
			var head storage.ObjectMeta
			if targetStorage == storage.TypeLocal {
				head, headErr = s.local.Head(ctx, existingBlob.Bucket, existingBlob.Filename)
			} else if obj := s.getObject(); obj != nil {
				head, headErr = obj.Head(ctx, existingBlob.Bucket, existingBlob.Filename)
			} else {
				headErr = storage.ErrNotFound
			}
			if headErr == nil && head.Size == in.Size {
				storagePath = existingBlob.StoragePath
				bucket = existingBlob.Bucket
				storedFilename = existingBlob.Filename
				etag = `"` + in.SHA256[:24] + `"`
				deduped = true
			}
		}
	}

	if !deduped {
		bucket = in.Detected.Bucket
		storedFilename = filename
		defer s.db.LockTarget(filename)()
		if s.db.Pending(ctx, bucket, filename) {
			return db.FileRecord{}, errors.New("target pending deletion")
		}
		if refs, e := s.db.CountBlobRefs(ctx, targetStorage, bucket+"/"+filename); e != nil || refs != 0 {
			return db.FileRecord{}, errors.New("target unavailable")
		}
		if targetStorage == storage.TypeLocal {
			relPath, meta, err := s.local.CommitTempFile(in.TempPath, bucket, storedFilename)
			if err != nil {
				// Optional safe space-only fallback: only when enabled, in hybrid mode, and object storage is available.
				if isInsufficientSpaceErr(err) && s.configSnapshot().StorageMode == config.ModeHybrid && s.currentStorageRules().FallbackEnabled {
					if obj := s.getObject(); obj != nil {
						f, openErr := s.local.OpenTemp(in.TempPath, os.O_RDONLY)
						if openErr == nil {
							meta, putErr := obj.Put(ctx, bucket, storedFilename, f, in.Size, in.Detected.MIME)
							_ = f.Close()
							if putErr == nil {
								targetStorage = storage.TypeOCI
								storagePath = bucket + "/" + storedFilename
								etag = meta.ETag
								err = nil
							}
						}
					}
				}
				if err != nil {
					return db.FileRecord{}, err
				}
			} else {
				storagePath = relPath
				etag = meta.ETag
			}
		} else {
			obj := s.getObject()
			if obj == nil {
				return db.FileRecord{}, errors.New("object storage is not configured")
			}
			f, err := s.local.OpenTemp(in.TempPath, os.O_RDONLY)
			if err != nil {
				return db.FileRecord{}, err
			}
			meta, putErr := obj.Put(ctx, bucket, storedFilename, f, in.Size, in.Detected.MIME)
			_ = f.Close()

			if putErr != nil {
				// Optional safe space-only fallback to Local SSD when OS reserve/limit allows it.
				if isInsufficientSpaceErr(putErr) && s.configSnapshot().StorageMode == config.ModeHybrid && s.currentStorageRules().FallbackEnabled {
					if s.checkReservation(ctx, in.Size) == nil {
						if relPath, lMeta, lErr := s.local.CommitTempFile(in.TempPath, bucket, storedFilename); lErr == nil {
							targetStorage = storage.TypeLocal
							storagePath = relPath
							etag = lMeta.ETag
							putErr = nil
						}
					}
				}
				if putErr != nil {
					return db.FileRecord{}, putErr
				}
			} else {
				storagePath = bucket + "/" + storedFilename
				etag = meta.ETag
			}
		}

	}

	now := time.Now().UTC()
	var expiresAt *time.Time
	if !in.Pinned && in.RetentionDays > 0 {
		t := now.Add(time.Duration(in.RetentionDays) * 24 * time.Hour)
		expiresAt = &t
	}

	lang := in.Language
	if lang == "" {
		lang = in.Detected.Language
	}

	rec := db.FileRecord{
		ID:           id,
		Bucket:       bucket,
		Filename:     storedFilename,
		Ext:          ext,
		Kind:         in.Detected.Kind,
		OriginalName: origName,
		MIMEType:     in.Detected.MIME,
		Size:         in.Size,
		UploadedAt:   now,
		ExpiresAt:    expiresAt,
		StorageType:  targetStorage,
		StoragePath:  storagePath,
		ETag:         etag,
		Pinned:       in.Pinned,
		SHA256:       in.SHA256,
		Language:     lang,
		IsNote:       in.IsNote,
		FolderID:     in.FolderID,
		OwnerID:      normalizeOwnerID(in.OwnerID),
	}
	s.spaceMu.Lock()
	err = s.db.CommitFile(ctx, rec, in.SessionID)
	s.spaceMu.Unlock()
	if err != nil {
		if !deduped {
			compIn := in
			compIn.TempPath = origTempPath
			s.compensate(rec, compIn)
		}
		return db.FileRecord{}, err
	}
	succeeded = true
	s.local.RemoveTempFile(in.TempPath)
	s.metaCache.Set(rec)
	return rec, nil
}

func (s *Server) uploadResponse(rec db.FileRecord) map[string]any {
	shortDirect := s.shortDirectURL(rec)
	viewURL := s.configSnapshot().BaseURL + "/" + rec.ID
	return map[string]any{
		"url":           shortDirect,
		"raw_url":       shortDirect,
		"view_url":      viewURL,
		"id":            rec.ID,
		"filename":      rec.ID + "." + rec.Ext,
		"original_name": rec.OriginalName,
		"size":          rec.Size,
		"type":          rec.MIMEType,
		"kind":          rec.Kind,
		"storage_type":  rec.StorageType,
		"expires_at":    rec.ExpiresAt,
		"pinned":        rec.Pinned,
	}
}

func (s *Server) shortDirectURL(rec db.FileRecord) string {
	ext := rec.Ext
	if ext == "" {
		ext = storage.SanitizeExt(rec.Filename)
	}
	return s.configSnapshot().BaseURL + "/" + rec.ID + "." + ext
}

func readCappedFormField(r io.Reader, maxLen int) (string, bool) {
	var buf [4097]byte
	if maxLen > 4096 {
		maxLen = 4096
	}
	n, err := io.ReadFull(r, buf[:maxLen+1])
	if n > maxLen {
		return "", false
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", false
	}
	return string(buf[:n]), true
}

// processUpload streams multipart uploads directly to SSD temp file while hashing SHA-256 on the fly.
func (s *Server) processUpload(w http.ResponseWriter, r *http.Request, ownerID string) {
	release := s.uploadSlot(w)
	if release == nil {
		return
	}
	defer release()
	maxAllowed := s.configSnapshot().MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxAllowed+2<<20)
	defer r.Body.Close()

	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid multipart upload")
		return
	}

	storageOverride := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("storage")))
	folderID := strings.TrimSpace(r.URL.Query().Get("folder_id"))
	retDays := s.configSnapshot().RetentionDays
	if qRet := strings.TrimSpace(r.URL.Query().Get("retention_days")); qRet != "" {
		if v, err := strconv.Atoi(qRet); err == nil && v >= 0 {
			retDays = v
		}
	}
	pinned := r.URL.Query().Get("pinned") == "1" || r.URL.Query().Get("pinned") == "true"

	var filePart io.Reader
	var origName string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			jsonError(w, http.StatusBadRequest, "Invalid multipart stream")
			return
		}
		switch part.FormName() {
		case "storage":
			val, ok := readCappedFormField(part, 4096)
			_ = part.Close()
			if !ok {
				jsonError(w, http.StatusBadRequest, "Oversized form field")
				return
			}
			storageOverride = strings.ToLower(strings.TrimSpace(val))
		case "retention_days":
			val, ok := readCappedFormField(part, 4096)
			_ = part.Close()
			if !ok {
				jsonError(w, http.StatusBadRequest, "Oversized form field")
				return
			}
			if v, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && v >= 0 {
				retDays = v
			}
		case "pinned":
			val, ok := readCappedFormField(part, 4096)
			_ = part.Close()
			if !ok {
				jsonError(w, http.StatusBadRequest, "Oversized form field")
				return
			}
			v := strings.TrimSpace(val)
			pinned = v == "1" || v == "true"
		case "folder_id":
			val, ok := readCappedFormField(part, 4096)
			_ = part.Close()
			if !ok {
				jsonError(w, http.StatusBadRequest, "Oversized form field")
				return
			}
			folderID = strings.TrimSpace(val)
		case "file":
			filePart = part
			origName = sanitizeFilename(part.FileName())
		default:
			_, ok := readCappedFormField(part, 4096)
			_ = part.Close()
			if !ok {
				jsonError(w, http.StatusBadRequest, "Oversized form field")
				return
			}
		}
		if filePart != nil {
			break
		}
	}

	if filePart == nil {
		jsonError(w, http.StatusBadRequest, "Missing file")
		return
	}

	var headArr [512]byte
	hn, readErr := io.ReadFull(filePart, headArr[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		jsonError(w, http.StatusBadRequest, "Failed reading upload stream")
		return
	}
	headBuf := headArr[:hn]
	if hn == 0 {
		jsonError(w, http.StatusBadRequest, "Empty file")
		return
	}

	detected := storage.DetectAnyFormat(headBuf, origName)
	if blockedExt := s.blockedExtensionFor(r.Context(), origName, detected.Ext); blockedExt != "" {
		jsonErrorCode(w, http.StatusBadRequest, "extension_blocked", fmt.Sprintf("File extension .%s is blocked by server policy", blockedExt))
		return
	}
	typeLimit := s.typeLimit(detected)
	if int64(hn) > typeLimit {
		jsonError(w, 413, "File exceeds type limit")
		return
	}
	reservation := &diskReservation{s: s}
	defer reservation.release()
	if err := reservation.grow(r.Context(), int64(hn)); err != nil {
		jsonError(w, 507, "Insufficient storage space")
		return
	}
	tmpFile, err := s.local.CreateTempFile()
	if err != nil {
		s.logger.Error("create temp file failed", "error", err)
		jsonError(w, http.StatusInternalServerError, "Failed to allocate temporary storage")
		return
	}
	tmpPath := tmpFile.Name()
	removeTmp := true
	defer func() {
		_ = tmpFile.Close()
		if removeTmp {
			s.local.RemoveTempFile(tmpPath)
		}
	}()

	hasher := sha256.New()
	bw := storage.BufWriterPool.Get().(*bufio.Writer)
	bw.Reset(reservation.writer(tmpFile))
	_, _ = hasher.Write(headBuf)
	_, writeErr := bw.Write(headBuf)
	written := int64(hn)
	if written > typeLimit {
		bw.Reset(io.Discard)
		storage.BufWriterPool.Put(bw)
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
		return
	}

	bufPtr := storage.BufferPool.Get().(*[]byte)
	buf := *bufPtr
	var streamErr error
	tooLarge := false
	if writeErr == nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		for {
			nr, rerr := filePart.Read(buf)
			if nr > 0 {
				written += int64(nr)
				if written > typeLimit {
					tooLarge = true
					break
				}
				if writeErr = reservation.grow(r.Context(), written); writeErr != nil {
					break
				}
				_, _ = hasher.Write(buf[:nr])
				if _, werr := bw.Write(buf[:nr]); werr != nil {
					writeErr = werr
					break
				}
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					streamErr = rerr
				}
				break
			}
		}
	}
	storage.BufferPool.Put(bufPtr)
	if writeErr == nil && streamErr == nil && !tooLarge {
		writeErr = bw.Flush()
	}
	bw.Reset(io.Discard)
	storage.BufWriterPool.Put(bw)

	if tooLarge {
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
		return
	}
	if streamErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(streamErr, &maxErr) {
			jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
			return
		}
		s.logger.Warn("upload stream error", "error", streamErr)
		jsonError(w, http.StatusBadRequest, "Upload interrupted")
		return
	}
	if errors.Is(writeErr, storage.ErrInsufficientSpace) {
		jsonError(w, 507, "Insufficient storage space")
		return
	}
	if writeErr != nil {
		jsonError(w, http.StatusInternalServerError, "Storage write failed")
		return
	}
	if written <= 0 {
		jsonError(w, http.StatusBadRequest, "Empty file")
		return
	}
	if s.cfg.SyncUploads {
		if err := tmpFile.Sync(); err != nil {
			jsonError(w, http.StatusInternalServerError, "Storage write failed")
			return
		}
	}
	if err := tmpFile.Close(); err != nil {
		jsonError(w, http.StatusInternalServerError, "Storage write failed")
		return
	}

	// Determine target storage according to STORAGE_MODE (local | object | hybrid), storage rules & legacy routing
	useLocal := s.resolveUseLocalWithRules(detected, written, storageOverride)

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	effectiveOwner := normalizeOwnerID(ownerID)
	if folderID != "" {
		folder, _, ok := s.canAccessFolder(r.Context(), effectiveOwner, folderID, true)
		if !ok || folder.DeletedAt != nil {
			jsonError(w, http.StatusBadRequest, "Target folder not found or read-only")
			return
		}
		effectiveOwner = normalizeOwnerID(folder.OwnerID)
	}

	releaseQuota, qErr := s.reserveUserQuota(r.Context(), ownerID, written)
	if qErr != nil {
		if errors.Is(qErr, errQuotaExceeded) {
			jsonError(w, http.StatusRequestEntityTooLarge, "Storage quota exceeded")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Quota check failed")
		return
	}
	defer releaseQuota()

	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		TempPath:      tmpPath,
		OriginalName:  origName,
		Size:          written,
		SHA256:        shaHex,
		Detected:      detected,
		UseLocal:      useLocal,
		RetentionDays: retDays,
		Pinned:        pinned,
		FolderID:      folderID,
		OwnerID:       effectiveOwner,
	})
	if err != nil {
		s.logger.Error("finalize upload failed", "error", err)
		jsonError(w, http.StatusBadGateway, "Storage upload failed")
		return
	}
	removeTmp = false

	if s.analytics != nil {
		s.analytics.AddBytesIn(written)
		s.analytics.IncUpload()
	}
	if s.media != nil {
		s.media.Enqueue(media.Job{
			FileID:      rec.ID,
			StorageType: rec.StorageType,
			Bucket:      rec.Bucket,
			Filename:    rec.Filename,
			Kind:        rec.Kind,
		})
	}

	jsonReply(w, http.StatusOK, s.uploadResponse(rec))
}

// handleRootAndShortLinks routes static assets, SPA pages (/, /login, /analytics, /settings),
// short viewer pages (/{id}), and short direct files (/{id}.{ext}) without path conflicts.
func (s *Server) handleRootAndShortLinks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if clean == "" || clean == "." || clean == "login" || clean == "analytics" || clean == "settings" || clean == "setup" {
		s.serveIndexHTML(w, "")
		return
	}

	// Serve embedded static assets (e.g. assets/*, favicon.svg, PWA manifest & service worker)
	if s.webFS != nil && (strings.HasPrefix(clean, "assets/") || clean == "favicon.svg" || clean == "theme.js" || clean == "manifest.webmanifest" || clean == "sw.js" || clean == "icon-192.png" || clean == "icon-512.png" || clean == "apple-touch-icon.png") {
		if f, err := s.webFS.Open(clean); err == nil {
			defer f.Close()
			if stat, err := f.Stat(); err == nil && !stat.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else if clean == "sw.js" {
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Service-Worker-Allowed", "/")
				} else if clean == "manifest.webmanifest" {
					w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
				}
				http.ServeFileFS(w, r, s.webFS, clean)
				return
			}
		}
	}

	// Share link route: /s/{tokenOrSlug}
	if strings.HasPrefix(clean, "s/") {
		key := strings.TrimPrefix(clean, "s/")
		if key != "" && !strings.Contains(key, "/") {
			s.handleSharePage(w, r, key)
			return
		}
	}

	// Single path segment: /{id} (viewer), /{id}.{ext} (direct file), or /{slug} (custom share short URL)
	if !strings.Contains(clean, "/") {
		if dot := strings.LastIndexByte(clean, '.'); dot > 0 {
			idPart := clean[:dot]
			extPart := clean[dot+1:]
			if storage.IsValidAnyID(idPart) && storage.IsValidSafeExt(strings.ToLower(extPart)) {
				s.serveByShortID(w, r, idPart)
				return
			}
		} else {
			if storage.IsValidAnyID(clean) {
				if _, err := s.lookupFileByID(r.Context(), clean); err == nil {
					s.handleViewerPage(w, r, clean)
					return
				}
			}
			if _, err := s.db.GetShareLinkByKey(r.Context(), clean); err == nil {
				s.handleSharePage(w, r, clean)
				return
			}
		}
	}

	http.NotFound(w, r)
}

func (s *Server) lookupFileByID(ctx context.Context, id string) (db.FileRecord, error) {
	if rec, ok := s.metaCache.Get(id); ok {
		if rec.DeletedAt != nil {
			s.metaCache.Invalidate(id)
			return db.FileRecord{}, db.ErrNotFound
		}
		return rec, nil
	}
	rec, err := s.db.GetByID(ctx, id)
	if err != nil {
		return db.FileRecord{}, err
	}
	if rec.DeletedAt != nil {
		return db.FileRecord{}, db.ErrNotFound
	}

	s.metaCache.Set(rec)
	return rec, nil
}

func (s *Server) serveByShortID(w http.ResponseWriter, r *http.Request, id string) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}

	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil || !allowed {
		http.NotFound(w, r)
		return
	}

	forceAttachment := r.URL.Query().Get("download") == "1" || storage.IsDangerousInline(rec.MIMEType, rec.Ext)
	mimeToServe := rec.MIMEType
	if rec.IsNote && !forceAttachment {
		mimeToServe = "text/plain; charset=utf-8"
	}
	if storage.IsDangerousInline(mimeToServe, rec.Ext) && !rec.IsNote {
		mimeToServe = "application/octet-stream"
	}

	if rec.StorageType == storage.TypeLocal {
		s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, isPrivate)
		return
	}
	if rec.StorageType == storage.TypeOCI && s.getObject() != nil {
		s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, isPrivate)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleLegacyRawDownload(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	name := r.PathValue("name")
	s.serveLegacyBucket(w, r, bucket, name)
}

func (s *Server) handleLegacyBucketDownload(bucket string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveLegacyBucket(w, r, bucket, r.PathValue("name"))
	}
}

func (s *Server) serveLegacyBucket(w http.ResponseWriter, r *http.Request, bucket, name string) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	if !storage.IsValidBucket(bucket) || !storage.IsValidStorageName(name) {
		http.NotFound(w, r)
		return
	}

	// Prevent privacy/deduplication bypass on legacy routes: check ALL file rows referencing this blob.
	hasAny, hasPublic, pubRec, err := s.db.HasPublicFileForBlob(r.Context(), bucket, name)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if hasAny {
		var rec db.FileRecord
		isPrivate := false
		if hasPublic {
			rec = pubRec
		} else {
			if !s.isAdminRequest(r) {
				http.NotFound(w, r)
				return
			}
			r2, dbErr := s.db.GetByBucketAndName(r.Context(), bucket, name)
			if dbErr != nil || r2.DeletedAt != nil {
				http.NotFound(w, r)
				return
			}
			rec = r2
			isPrivate = true
		}
		forceAttachment := r.URL.Query().Get("download") == "1" || storage.IsDangerousInline(rec.MIMEType, rec.Ext)
		if rec.StorageType == storage.TypeLocal {
			s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, forceAttachment, isPrivate)
			return
		}
		if rec.StorageType == storage.TypeOCI && s.getObject() != nil {
			s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, forceAttachment, isPrivate)
			return
		}
		http.NotFound(w, r)
		return
	}

	if s.db.Pending(r.Context(), bucket, name) {
		http.NotFound(w, r)
		return
	}
	if _, err := s.local.Head(r.Context(), bucket, name); err == nil {
		fmtInfo, _ := storage.FormatFromHint("", name)
		s.serveFromLocal(w, r, "", bucket, name, fmtInfo.MIME, name, storage.IsDangerousInline(fmtInfo.MIME, fmtInfo.Ext), false)
		return
	}
	if s.getObject() != nil {
		fmtInfo, _ := storage.FormatFromHint("", name)
		s.serveFromOCI(w, r, "", bucket, name, fmtInfo.MIME, name, storage.IsDangerousInline(fmtInfo.MIME, fmtInfo.Ext), false)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) serveFromLocal(w http.ResponseWriter, r *http.Request, fileID, bucket, name, mimeType, origName string, forceDownload, isPrivate bool) {
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	if r.Method == http.MethodHead {
		meta, err := s.local.Head(r.Context(), bucket, name)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			jsonError(w, http.StatusInternalServerError, "Storage read failed")
			return
		}
		setObjectHeaders(w, mimeType, meta.ETag, origName, forceDownload, isPrivate)
		if !isPrivate && r.Header.Get("If-None-Match") != "" && etagHeaderMatches(r.Header.Get("If-None-Match"), meta.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		if !meta.LastModified.IsZero() {
			w.Header().Set("Last-Modified", meta.LastModified.UTC().Format(http.TimeFormat))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	ifNoneMatch := r.Header.Get("If-None-Match")
	if isPrivate {
		ifNoneMatch = ""
	}
	res, err := s.local.Get(r.Context(), bucket, name, storage.GetOptions{
		Range:       r.Header.Get("Range"),
		IfNoneMatch: ifNoneMatch,
	})
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrNotModified):
			w.WriteHeader(http.StatusNotModified)
		case errors.Is(err, storage.ErrNotFound):
			http.NotFound(w, r)
		default:
			s.logger.Error("local read failed", "bucket", bucket, "name", name, "error", err)
			jsonError(w, http.StatusInternalServerError, "Storage read failed")
		}
		return
	}
	defer res.Body.Close()

	setObjectHeaders(w, mimeType, res.Meta.ETag, origName, forceDownload, isPrivate)
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, name, res.Meta.LastModified, res.ReadSeeker)

	if s.analytics != nil && cw.bytes > 0 {
		s.analytics.AddBytesOut(cw.bytes)
		if fileID != "" && r.Header.Get("Range") == "" {
			s.analytics.RecordDownload(fileID)
		}
	}
}

func (s *Server) serveFromOCI(w http.ResponseWriter, r *http.Request, fileID, bucket, name, mimeType, origName string, forceDownload, isPrivate bool) {
	obj := s.getObject()
	if obj == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodHead {
		meta, err := obj.Head(r.Context(), bucket, name)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			s.logger.Error("oci head failed", "bucket", bucket, "name", name, "error", err)
			jsonError(w, http.StatusBadGateway, "Storage read failed")
			return
		}
		if mimeType == "" && meta.ContentType != "" {
			mimeType = meta.ContentType
		}
		setObjectHeaders(w, mimeType, meta.ETag, origName, forceDownload, isPrivate)
		if !isPrivate && r.Header.Get("If-None-Match") != "" && etagHeaderMatches(r.Header.Get("If-None-Match"), meta.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		if !meta.LastModified.IsZero() {
			w.Header().Set("Last-Modified", meta.LastModified.UTC().Format(http.TimeFormat))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	ifNoneMatch := r.Header.Get("If-None-Match")
	if isPrivate {
		ifNoneMatch = ""
	}
	res, err := obj.Get(r.Context(), bucket, name, storage.GetOptions{
		Range:       r.Header.Get("Range"),
		IfNoneMatch: ifNoneMatch,
	})
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrNotModified):
			w.WriteHeader(http.StatusNotModified)
		case errors.Is(err, storage.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, storage.ErrRangeNotSatisfied):
			jsonError(w, http.StatusRequestedRangeNotSatisfiable, "Range not satisfiable")
		default:
			s.logger.Error("oci get failed", "bucket", bucket, "name", name, "error", err)
			jsonError(w, http.StatusBadGateway, "Storage read failed")
		}
		return
	}
	defer res.Body.Close()

	if mimeType == "" && res.Meta.ContentType != "" {
		mimeType = res.Meta.ContentType
	}
	setObjectHeaders(w, mimeType, res.Meta.ETag, origName, forceDownload, isPrivate)
	if res.Meta.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.Meta.Size, 10))
	}
	if res.ContentRange != "" {
		w.Header().Set("Content-Range", res.ContentRange)
	}
	if !res.Meta.LastModified.IsZero() {
		w.Header().Set("Last-Modified", res.Meta.LastModified.UTC().Format(http.TimeFormat))
	}
	w.WriteHeader(res.StatusCode)

	bufPtr := storage.BufferPool.Get().(*[]byte)
	written, err := io.CopyBuffer(w, res.Body, *bufPtr)
	storage.BufferPool.Put(bufPtr)
	if err != nil && !isClientDisconnect(err) {
		s.logger.Warn("oci stream error", "error", err)
	}
	if s.analytics != nil && written > 0 {
		s.analytics.AddBytesOut(written)
		if fileID != "" && r.Header.Get("Range") == "" {
			s.analytics.RecordDownload(fileID)
		}
	}
}

type countingWriter struct {
	http.ResponseWriter
	bytes int64
}

func (c *countingWriter) Unwrap() http.ResponseWriter {
	return c.ResponseWriter
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.bytes += int64(n)
	return n, err
}

func (c *countingWriter) ReadFrom(src io.Reader) (int64, error) {
	if rf, ok := c.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(src)
		c.bytes += n
		return n, err
	}
	bufPtr := storage.BufferPool.Get().(*[]byte)
	n, err := io.CopyBuffer(c.ResponseWriter, src, *bufPtr)
	storage.BufferPool.Put(bufPtr)
	c.bytes += n
	return n, err
}

func (s *Server) handleViewerPage(w http.ResponseWriter, r *http.Request, id string) {
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil || !allowed {
		http.NotFound(w, r)
		return
	}
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	}
	var ogTags string
	if !isPrivate {
		if s.analytics != nil && r.Method == http.MethodGet {
			s.analytics.RecordView(rec.ID)
		}
		base := s.configSnapshot().BaseURL
		directURL := s.shortDirectURL(rec)
		viewURL := base + "/" + rec.ID
		thumbURL := ""
		if rec.ThumbPath != "" {
			thumbURL = base + "/api/files/" + rec.ID + "/thumb"
		}
		ogTags = buildRichFileOGTags(base, viewURL, directURL, thumbURL, rec)
	}
	s.serveIndexHTML(w, ogTags)
}

func (s *Server) serveIndexHTML(w http.ResponseWriter, og string) {
	s.serveIndexHTMLWithStatus(w, og, http.StatusOK)
}

func (s *Server) serveIndexHTMLWithStatus(w http.ResponseWriter, og string, status int) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'self'; form-action 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; media-src 'self' blob:; worker-src 'self' blob:; frame-src 'self' blob:")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(status)
	if og == "" || !s.indexHasMarker {
		_, _ = w.Write(s.indexPlainBytes)
		return
	}
	_, _ = io.WriteString(w, s.indexPrefix)
	_, _ = io.WriteString(w, og)
	_, _ = io.WriteString(w, s.indexSuffix)
}

func (s *Server) handleFileThumb(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil || rec.ThumbPath == "" {
		http.NotFound(w, r)
		return
	}
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil || !allowed {
		http.NotFound(w, r)
		return
	}
	f, err := s.local.OpenThumb(rec.ThumbPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	}
	defer f.Close()
	http.ServeContent(w, r, rec.ThumbPath, time.Time{}, f)
}

func (s *Server) handleFileText(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	allowed, isPrivate, err := s.canAccessFileDirect(r.Context(), r, rec)
	if err != nil || !allowed {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
	s.serveFileTextContent(w, r, rec, isPrivate)
}

func (s *Server) serveFileTextContent(w http.ResponseWriter, r *http.Request, rec db.FileRecord, isPrivate bool) {
	if rec.Kind != "text" && rec.Kind != "code" && !rec.IsNote {
		jsonError(w, http.StatusBadRequest, "Not a text or code file")
		return
	}
	if rec.Size > s.cfg.MaxNoteSizeBytes {
		jsonError(w, http.StatusRequestEntityTooLarge, "File too large for inline text preview")
		return
	}

	var rc io.ReadCloser
	if rec.StorageType == storage.TypeLocal {
		res, err := s.local.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			jsonError(w, http.StatusNotFound, "File content unavailable")
			return
		}
		rc = res.Body
	} else if obj := s.getObject(); obj != nil {
		res, err := obj.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			jsonError(w, http.StatusBadGateway, "Storage read failed")
			return
		}
		rc = res.Body
	} else {
		jsonError(w, http.StatusNotFound, "File content unavailable")
		return
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, s.cfg.MaxNoteSizeBytes+1))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Read failed")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func setObjectHeaders(w http.ResponseWriter, mimeType, etag, origName string, forceDownload, isPrivate bool) {
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	if w.Header().Get("Accept-Ranges") == "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=86400")
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
	}
	if forceDownload {
		safe := sanitizeFilename(origName)
		if safe == "" {
			safe = "download"
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safe))
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
}

func etagHeaderMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if p == target {
			return true
		}
	}
	return false
}

func isClientDisconnect(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "broken pipe") || strings.Contains(msg, "connection reset by peer") || errors.Is(err, context.Canceled)
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "/" || name == `\` {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '\\' || r == '/' {
			return '_'
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > 180 {
		name = string(runes[:180])
	}
	return name
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

var jsonBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 1024))
	},
}

func jsonReply(w http.ResponseWriter, status int, val any) {
	buf := jsonBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(val)
	b := buf.Bytes()
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	_, _ = w.Write(b)
	if buf.Cap() <= 64*1024 {
		buf.Reset()
		jsonBufPool.Put(buf)
	}
}

func errorCodeFor(status int, msg string) string {
	low := strings.ToLower(msg)
	switch {
	case status == http.StatusUnauthorized:
		if strings.Contains(low, "password") || strings.Contains(low, "credential") || strings.Contains(low, "invalid") {
			return "auth.invalid_credentials"
		}
		return "auth.unauthorized"
	case status == http.StatusForbidden:
		if strings.Contains(low, "csrf") || strings.Contains(low, "origin") {
			return "auth.csrf_rejected"
		}
		if strings.Contains(low, "disabled") {
			return "auth.account_disabled"
		}
		return "auth.forbidden"
	case status == http.StatusTooManyRequests:
		return "common.rate_limited"
	case status == http.StatusRequestEntityTooLarge || strings.Contains(low, "quota"):
		return "upload.quota_exceeded"
	case status == http.StatusConflict:
		if strings.Contains(low, "trash is disabled") {
			return "trash.disabled"
		}
		if strings.Contains(low, "slug") || strings.Contains(low, "short url") {
			return "share.slug_conflict"
		}
		if strings.Contains(low, "username") {
			return "users.username_taken"
		}
		return "common.conflict"
	case status == http.StatusNotFound:
		if strings.Contains(low, "share") || strings.Contains(low, "link") {
			return "share.not_found"
		}
		if strings.Contains(low, "folder") {
			return "folder.not_found"
		}
		if strings.Contains(low, "file") {
			return "file.not_found"
		}
		if strings.Contains(low, "user") {
			return "users.not_found"
		}
		return "common.not_found"
	case status == http.StatusBadRequest:
		if strings.Contains(low, "password") {
			return "auth.invalid_password"
		}
		if strings.Contains(low, "slug") || strings.Contains(low, "short url") {
			return "share.invalid_slug"
		}
		if strings.Contains(low, "visibility") {
			return "file.invalid_visibility"
		}
		return "common.bad_request"
	case status == http.StatusServiceUnavailable:
		if strings.Contains(low, "password") || strings.Contains(low, "hash") {
			return "auth.busy"
		}
		return "common.unavailable"
	case status >= 500:
		return "common.server_error"
	default:
		return "common.error"
	}
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	jsonReply(w, status, map[string]string{
		"error": msg,
		"code":  errorCodeFor(status, msg),
	})
}

func (s *Server) compensate(rec db.FileRecord, in finalizeInput) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if rec.StorageType == storage.TypeLocal && in.SessionID != "" && s.local.RestoreTemp(rec.Bucket, rec.Filename, in.TempPath) == nil {
		return
	}
	if err := s.db.QueueDelete(ctx, rec); err != nil {
		s.logger.Error("cannot queue rollback", "error", err)
		return
	}
	if err := cleaner.DeletePhysical(ctx, s.db, s.local, s.getObject(), rec); err != nil {
		s.logger.Error("upload rollback pending", "error", err)
	}
}

func (s *Server) WaitImports() { s.imports.Wait() }
