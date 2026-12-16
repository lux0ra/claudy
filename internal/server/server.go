package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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
)

type Server struct {
	cfgMu            sync.RWMutex
	cfg              config.Config
	db               *db.DB
	local            *storage.LocalStorage
	oci              *storage.OCIStorage
	auth             *auth.Manager
	stats            *sysstats.Collector
	cleaner          *cleaner.Cleaner
	media            *media.Processor
	analytics        *analytics.Tracker
	backups          *backup.Manager
	logger           *slog.Logger
	webFS            fs.FS
	indexHTML        string
	metaCache        *metaCache
	ociLifecycleWarn bool

	uploadSem       chan struct{}
	uploadLimit     *ratelimit.Limiter
	authLimit       *ratelimit.Limiter
	authGlobalLimit *ratelimit.Limiter
	generalLimit    *ratelimit.Limiter
}

type Dependencies struct {
	Config           config.Config
	DB               *db.DB
	Local            *storage.LocalStorage
	OCI              *storage.OCIStorage
	Auth             *auth.Manager
	Stats            *sysstats.Collector
	Cleaner          *cleaner.Cleaner
	Media            *media.Processor
	Analytics        *analytics.Tracker
	Backups          *backup.Manager
	Logger           *slog.Logger
	WebFS            fs.FS
	OCILifecycleWarn bool
}

func New(deps Dependencies) *Server {
	s := &Server{
		cfg:              deps.Config,
		db:               deps.DB,
		local:            deps.Local,
		oci:              deps.OCI,
		auth:             deps.Auth,
		stats:            deps.Stats,
		cleaner:          deps.Cleaner,
		media:            deps.Media,
		analytics:        deps.Analytics,
		backups:          deps.Backups,
		logger:           deps.Logger,
		webFS:            deps.WebFS,
		metaCache:        newMetaCache(512, 30*time.Second),
		ociLifecycleWarn: deps.OCILifecycleWarn,
		uploadSem:        make(chan struct{}, max(1, deps.Config.MaxConcurrentUploads)),
		uploadLimit:      ratelimit.New(45, 15),
		authLimit:        ratelimit.New(10, 5),
		authGlobalLimit:  ratelimit.New(20, 10),
		generalLimit:     ratelimit.New(400, 120),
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
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health, Capabilities & Upload API (only under /api/)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("HEAD /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/info", s.handlePublicInfo)
	mux.HandleFunc("POST /api/upload", s.handleUpload)

	// Initial Setup Wizard API (locked permanently after setup completes)
	mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/setup/oci/discover", s.requireSetupAuth(s.handleOCIDiscover))
	mux.HandleFunc("POST /api/setup/oci/test", s.requireSetupAuth(s.handleOCITest))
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

	// Auth API (/api/auth/*)
	mux.HandleFunc("POST /api/auth/login", s.handleAdminLogin)
	mux.HandleFunc("POST /api/auth/logout", s.requireSameOrigin(s.handleAdminLogout))
	mux.HandleFunc("GET /api/auth/me", s.handleAdminMe)

	// Admin API (/api/admin/*)
	mux.HandleFunc("GET /api/admin/files", s.requireAdmin(s.handleAdminListFiles))
	mux.HandleFunc("PATCH /api/admin/files/{id}", s.requireAdminCSRF(s.handleAdminUpdateFile))
	mux.HandleFunc("DELETE /api/admin/files/{id}", s.requireAdminCSRF(s.handleAdminDeleteFile))
	mux.HandleFunc("POST /api/admin/files/{id}/move", s.requireAdminCSRF(s.handleAdminMoveFile))
	mux.HandleFunc("POST /api/admin/files/bulk", s.requireAdminCSRF(s.handleAdminBulkFiles))
	mux.HandleFunc("POST /api/admin/files/zip", s.requireAdminCSRF(s.handleAdminZipFiles))
	mux.HandleFunc("POST /api/admin/upload", s.requireAdminCSRF(s.handleAdminUpload))
	mux.HandleFunc("POST /api/admin/notes", s.requireAdminCSRF(s.handleAdminCreateNote))
	mux.HandleFunc("GET /api/admin/stats", s.requireAdmin(s.handleAdminStats))
	mux.HandleFunc("GET /api/admin/analytics", s.requireAdmin(s.handleAdminAnalytics))
	mux.HandleFunc("POST /api/admin/sync", s.requireAdminCSRF(s.handleAdminSync))
	mux.HandleFunc("GET /api/admin/tokens", s.requireAdmin(s.handleAdminListTokens))
	mux.HandleFunc("POST /api/admin/tokens", s.requireAdminCSRF(s.handleAdminCreateToken))
	mux.HandleFunc("PATCH /api/admin/tokens/{id}", s.requireAdminCSRF(s.handleAdminRenameToken))
	mux.HandleFunc("DELETE /api/admin/tokens/{id}", s.requireAdminCSRF(s.handleAdminRevokeToken))
	mux.HandleFunc("GET /api/admin/backups", s.requireAdmin(s.handleAdminListBackups))
	mux.HandleFunc("POST /api/admin/backups", s.requireAdminCSRF(s.handleAdminCreateBackup))
	mux.HandleFunc("GET /api/admin/storage", s.requireAdmin(s.handleAdminGetStorage))
	mux.HandleFunc("PATCH /api/admin/storage", s.requireAdminCSRF(s.handleAdminUpdateStorage))
	mux.HandleFunc("POST /api/admin/auth/rehash", s.requireAdminCSRF(s.handleAdminRehashPassword))
	mux.HandleFunc("POST /api/admin/storage/oci/discover", s.requireAdminCSRF(s.handleOCIDiscover))
	mux.HandleFunc("POST /api/admin/storage/oci/test", s.requireAdminCSRF(s.handleOCITest))

	// Catch-all for unknown /api/* routes: ALWAYS JSON 404, never HTML
	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.HandleFunc("/api", s.handleAPINotFound)

	// Preserved legacy public links ONLY for previously published files
	mux.HandleFunc("GET /screenshots/{name}", s.handleLegacyBucketDownload("screenshots"))
	mux.HandleFunc("HEAD /screenshots/{name}", s.handleLegacyBucketDownload("screenshots"))
	mux.HandleFunc("GET /videos/{name}", s.handleLegacyBucketDownload("videos"))
	mux.HandleFunc("HEAD /videos/{name}", s.handleLegacyBucketDownload("videos"))
	mux.HandleFunc("GET /raw/{bucket}/{name}", s.handleLegacyRawDownload)
	mux.HandleFunc("HEAD /raw/{bucket}/{name}", s.handleLegacyRawDownload)
	mux.HandleFunc("GET /v/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !storage.ValidAnyID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		s.handleViewerPage(w, r, id)
	})

	// Root & frontend routes + clean short links (/{id} and /{id}.{ext})
	mux.HandleFunc("/", s.handleRootAndShortLinks)

	return s.withMiddleware(mux)
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		var outWriter http.ResponseWriter = w
		var gz *gzipResponseWriter
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && r.Method == http.MethodGet && r.Header.Get("Range") == "" {
			gz = &gzipResponseWriter{ResponseWriter: w}
			outWriter = gz
			defer gz.Close()
		}

		rw := &statusRecorder{ResponseWriter: outWriter, status: 200}
		next.ServeHTTP(rw, r)

		if rw.status >= 500 && s.analytics != nil {
			s.analytics.IncError()
		}

		if r.URL.Path == "/api/health" && rw.status < 400 {
			return
		}
		s.logger.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"bytes", rw.bytes,
			"duration_ms", time.Since(start).Milliseconds(),
			"ip", ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (s *Server) resolveUseLocal(detected storage.DetectedFormat, override string) bool {
	s.cfgMu.RLock()
	mode := s.cfg.StorageMode
	hasOCI := s.oci != nil
	rImg, rVid, rFiles := s.cfg.RoutingImages, s.cfg.RoutingVideos, s.cfg.RoutingFiles
	s.cfgMu.RUnlock()

	if !hasOCI || mode == config.ModeLocal {
		return true
	}
	if mode == config.ModeObject {
		return false
	}
	// Hybrid mode: respect explicit upload override, then per-type routing rules, then default (images -> OCI, rest -> local)
	if override == storage.TypeLocal {
		return true
	}
	if override == storage.TypeOCI {
		return false
	}
	rule := rFiles
	if detected.IsImage {
		rule = rImg
	} else if detected.IsVideo {
		rule = rVid
	}
	if rule == storage.TypeLocal {
		return true
	}
	if rule == storage.TypeOCI {
		return false
	}
	return !detected.IsImage
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	jsonReply(w, http.StatusOK, map[string]string{"status": "ok", "app": "claudy"})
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
	if !strings.Contains(tok.Scopes, "upload") && !strings.Contains(tok.Scopes, "admin") {
		return false
	}
	go s.db.TouchAPIToken(context.Background(), tok.ID)
	return true
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	if !s.checkUploadAuth(r.Context(), extractToken(r)) {
		jsonError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	s.processUpload(w, r)
}

type finalizeInput struct {
	TempPath      string
	OriginalName  string
	Size          int64
	SHA256        string
	Detected      storage.DetectedFormat
	UseLocal      bool
	RetentionDays int
	Pinned        bool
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
			if targetStorage == storage.TypeLocal {
				_, headErr = s.local.Head(ctx, existingBlob.Bucket, existingBlob.Filename)
			} else if s.oci != nil {
				_, headErr = s.oci.Head(ctx, existingBlob.Bucket, existingBlob.Filename)
			}
			if headErr == nil {
				storagePath = existingBlob.StoragePath
				bucket = existingBlob.Bucket
				storedFilename = existingBlob.Filename
				etag = `"` + in.SHA256[:24] + `"`
				deduped = true
				s.local.RemoveTempFile(in.TempPath)
			}
		}
	}

	if !deduped {
		bucket = in.Detected.Bucket
		storedFilename = filename
		if targetStorage == storage.TypeLocal {
			relPath, meta, err := s.local.CommitTempFile(in.TempPath, bucket, storedFilename)
			if err != nil {
				return db.FileRecord{}, err
			}
			storagePath = relPath
			etag = meta.ETag
		} else {
			f, err := os.Open(in.TempPath)
			if err != nil {
				return db.FileRecord{}, err
			}
			meta, putErr := s.oci.Put(ctx, bucket, storedFilename, f, in.Size, in.Detected.MIME)
			_ = f.Close()
			s.local.RemoveTempFile(in.TempPath)
			if putErr != nil {
				return db.FileRecord{}, putErr
			}
			storagePath = bucket + "/" + storedFilename
			etag = meta.ETag
		}

		if in.SHA256 != "" {
			_ = s.db.UpsertBlob(ctx, db.BlobRecord{
				SHA256:      in.SHA256,
				StorageType: targetStorage,
				StoragePath: storagePath,
				Bucket:      bucket,
				Filename:    storedFilename,
				Size:        in.Size,
				CreatedAt:   time.Now().UTC(),
			})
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
	}
	if err := s.db.InsertFile(ctx, rec); err != nil {
		return db.FileRecord{}, err
	}
	s.metaCache.Set(rec)
	return rec, nil
}

func (s *Server) uploadResponse(rec db.FileRecord) map[string]any {
	shortDirect := s.shortDirectURL(rec)
	viewURL := s.cfg.BaseURL + "/" + rec.ID
	return map[string]any{
		"url":          shortDirect,
		"raw_url":      shortDirect,
		"view_url":     viewURL,
		"id":           rec.ID,
		"filename":     rec.ID + "." + rec.Ext,
		"original_name": rec.OriginalName,
		"size":         rec.Size,
		"type":         rec.MIMEType,
		"kind":         rec.Kind,
		"storage_type": rec.StorageType,
		"expires_at":   rec.ExpiresAt,
		"pinned":       rec.Pinned,
	}
}

func (s *Server) shortDirectURL(rec db.FileRecord) string {
	ext := rec.Ext
	if ext == "" {
		ext = storage.SanitizeExt(rec.Filename)
	}
	return s.cfg.BaseURL + "/" + rec.ID + "." + ext
}

// processUpload streams multipart uploads directly to SSD temp file while hashing SHA-256 on the fly.
func (s *Server) processUpload(w http.ResponseWriter, r *http.Request) {
	select {
	case s.uploadSem <- struct{}{}:
		if s.analytics != nil {
			s.analytics.IncActiveUpload()
		}
		defer func() {
			<-s.uploadSem
			if s.analytics != nil {
				s.analytics.DecActiveUpload()
			}
		}()
	default:
		jsonError(w, http.StatusTooManyRequests, "Too many concurrent uploads, try again shortly")
		return
	}

	maxAllowed := s.cfg.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxAllowed+2<<20)
	defer r.Body.Close()

	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid multipart upload")
		return
	}

	storageOverride := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("storage")))
	retDays := s.cfg.RetentionDays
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
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			storageOverride = strings.ToLower(strings.TrimSpace(string(b)))
			_ = part.Close()
		case "retention_days":
			b, _ := io.ReadAll(io.LimitReader(part, 16))
			if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && v >= 0 {
				retDays = v
			}
			_ = part.Close()
		case "pinned":
			b, _ := io.ReadAll(io.LimitReader(part, 16))
			v := strings.TrimSpace(string(b))
			pinned = v == "1" || v == "true"
			_ = part.Close()
		case "file":
			filePart = part
			origName = sanitizeFilename(part.FileName())
		default:
			_ = part.Close()
		}
		if filePart != nil {
			break
		}
	}

	if filePart == nil {
		jsonError(w, http.StatusBadRequest, "Missing file")
		return
	}

	headBuf := make([]byte, 512)
	n, readErr := io.ReadFull(filePart, headBuf)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		jsonError(w, http.StatusBadRequest, "Failed reading upload stream")
		return
	}
	headBuf = headBuf[:n]
	if n == 0 {
		jsonError(w, http.StatusBadRequest, "Empty file")
		return
	}

	detected := storage.DetectAnyFormat(headBuf, origName)
	typeLimit := s.cfg.MaxFileSizeBytes
	if detected.IsImage {
		typeLimit = s.cfg.MaxImageSizeBytes
	} else if detected.IsVideo {
		typeLimit = s.cfg.MaxVideoSizeBytes
	}

	usage, _ := s.db.StorageUsage(r.Context())
	if err := s.local.CheckSpace(0, usage.LocalPhysicalBytes+usage.TempUploadBytes); err != nil {
		s.logger.Warn("upload rejected: insufficient disk space", "error", err)
		jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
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
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(filePart, typeLimit-int64(n)+1)
	combined := io.MultiReader(bytes.NewReader(headBuf), limited)
	bufPtr := storage.BufferPool.Get().(*[]byte)
	written, err := io.CopyBuffer(io.MultiWriter(tmpFile, hasher), combined, *bufPtr)
	storage.BufferPool.Put(bufPtr)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
			return
		}
		s.logger.Warn("upload stream error", "error", err)
		jsonError(w, http.StatusBadRequest, "Upload interrupted")
		return
	}
	if written <= 0 {
		jsonError(w, http.StatusBadRequest, "Empty file")
		return
	}
	if written > typeLimit {
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
		return
	}
	if err := tmpFile.Sync(); err != nil {
		jsonError(w, http.StatusInternalServerError, "Storage write failed")
		return
	}
	_ = tmpFile.Close()

	// Determine target storage according to STORAGE_MODE (local | object | hybrid) & routing rules
	useLocal := s.resolveUseLocal(detected, storageOverride)

	if useLocal {
		if err := s.local.CheckSpace(written, usage.LocalPhysicalBytes+usage.TempUploadBytes); err != nil {
			jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
			return
		}
	}

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		TempPath:      tmpPath,
		OriginalName:  origName,
		Size:          written,
		SHA256:        shaHex,
		Detected:      detected,
		UseLocal:      useLocal,
		RetentionDays: retDays,
		Pinned:        pinned,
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

	// Serve embedded static assets (e.g. assets/*, favicon.svg)
	if s.webFS != nil && (strings.HasPrefix(clean, "assets/") || clean == "favicon.svg") {
		if f, err := s.webFS.Open(clean); err == nil {
			defer f.Close()
			if stat, err := f.Stat(); err == nil && !stat.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, s.webFS, clean)
				return
			}
		}
	}

	// Single path segment: either /{id} (viewer) or /{id}.{ext} (direct file)
	if !strings.Contains(clean, "/") {
		if dot := strings.LastIndexByte(clean, '.'); dot > 0 {
			idPart := clean[:dot]
			extPart := clean[dot+1:]
			if storage.ValidAnyID.MatchString(idPart) && storage.ValidSafeExt.MatchString(strings.ToLower(extPart)) {
				s.serveByShortID(w, r, idPart)
				return
			}
		} else if storage.ValidAnyID.MatchString(clean) {
			s.handleViewerPage(w, r, clean)
			return
		}
	}

	http.NotFound(w, r)
}

func (s *Server) lookupFileByID(ctx context.Context, id string) (db.FileRecord, error) {
	if rec, ok := s.metaCache.Get(id); ok {
		return rec, nil
	}
	rec, err := s.db.GetByID(ctx, id)
	if err != nil {
		return db.FileRecord{}, err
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

	forceAttachment := r.URL.Query().Get("download") == "1" || storage.IsDangerousInline(rec.MIMEType, rec.Ext)
	mimeToServe := rec.MIMEType
	if rec.IsNote && !forceAttachment {
		mimeToServe = "text/plain; charset=utf-8"
	}
	if storage.IsDangerousInline(mimeToServe, rec.Ext) && !rec.IsNote {
		mimeToServe = "application/octet-stream"
	}

	if rec.StorageType == storage.TypeLocal {
		s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment)
		return
	}
	if rec.StorageType == storage.TypeOCI && s.oci != nil {
		s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment)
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
	if !storage.IsValidBucket(bucket) || !storage.ValidStorageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}

	rec, dbErr := s.db.GetByBucketAndName(r.Context(), bucket, name)
	if dbErr == nil {
		forceAttachment := r.URL.Query().Get("download") == "1" || storage.IsDangerousInline(rec.MIMEType, rec.Ext)
		if rec.StorageType == storage.TypeLocal {
			s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, forceAttachment)
			return
		}
		if rec.StorageType == storage.TypeOCI && s.oci != nil {
			s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, forceAttachment)
			return
		}
	}

	if _, err := s.local.Head(r.Context(), bucket, name); err == nil {
		fmtInfo, _ := storage.FormatFromHint("", name)
		s.serveFromLocal(w, r, "", bucket, name, fmtInfo.MIME, name, storage.IsDangerousInline(fmtInfo.MIME, fmtInfo.Ext))
		return
	}
	if s.oci != nil {
		fmtInfo, _ := storage.FormatFromHint("", name)
		s.serveFromOCI(w, r, "", bucket, name, fmtInfo.MIME, name, storage.IsDangerousInline(fmtInfo.MIME, fmtInfo.Ext))
		return
	}
	http.NotFound(w, r)
}

func (s *Server) serveFromLocal(w http.ResponseWriter, r *http.Request, fileID, bucket, name, mimeType, origName string, forceDownload bool) {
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
		setObjectHeaders(w, mimeType, meta.ETag, origName, forceDownload)
		if r.Header.Get("If-None-Match") != "" && etagHeaderMatches(r.Header.Get("If-None-Match"), meta.ETag) {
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

	res, err := s.local.Get(r.Context(), bucket, name, storage.GetOptions{
		Range:       r.Header.Get("Range"),
		IfNoneMatch: r.Header.Get("If-None-Match"),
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

	setObjectHeaders(w, mimeType, res.Meta.ETag, origName, forceDownload)
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, name, res.Meta.LastModified, res.ReadSeeker)

	if s.analytics != nil && cw.bytes > 0 {
		s.analytics.AddBytesOut(cw.bytes)
		if fileID != "" && r.Header.Get("Range") == "" {
			s.analytics.RecordDownload(fileID)
		}
	}
}

func (s *Server) serveFromOCI(w http.ResponseWriter, r *http.Request, fileID, bucket, name, mimeType, origName string, forceDownload bool) {
	if r.Method == http.MethodHead {
		meta, err := s.oci.Head(r.Context(), bucket, name)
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
		setObjectHeaders(w, mimeType, meta.ETag, origName, forceDownload)
		if r.Header.Get("If-None-Match") != "" && etagHeaderMatches(r.Header.Get("If-None-Match"), meta.ETag) {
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

	res, err := s.oci.Get(r.Context(), bucket, name, storage.GetOptions{
		Range:       r.Header.Get("Range"),
		IfNoneMatch: r.Header.Get("If-None-Match"),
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
	setObjectHeaders(w, mimeType, res.Meta.ETag, origName, forceDownload)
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

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.bytes += int64(n)
	return n, err
}

func (s *Server) handleViewerPage(w http.ResponseWriter, r *http.Request, id string) {
	var ogTags strings.Builder
	if rec, err := s.lookupFileByID(r.Context(), id); err == nil {
		if s.analytics != nil && r.Method == http.MethodGet {
			s.analytics.RecordView(rec.ID)
		}
		directURL := s.shortDirectURL(rec)
		viewURL := s.cfg.BaseURL + "/" + rec.ID
		title := html.EscapeString(rec.OriginalName)
		desc := html.EscapeString(fmt.Sprintf("%s • %s", rec.MIMEType, formatBytes(rec.Size)))

		ogTags.WriteString(`<meta property="og:site_name" content="Claudy" />` + "\n")
		ogTags.WriteString(fmt.Sprintf(`<meta property="og:title" content="%s" />`+"\n", title))
		ogTags.WriteString(fmt.Sprintf(`<meta property="og:description" content="%s" />`+"\n", desc))
		ogTags.WriteString(fmt.Sprintf(`<meta property="og:url" content="%s" />`+"\n", html.EscapeString(viewURL)))

		if rec.Kind == "image" {
			ogTags.WriteString(`<meta property="og:type" content="website" />` + "\n")
			ogTags.WriteString(fmt.Sprintf(`<meta property="og:image" content="%s" />`+"\n", html.EscapeString(directURL)))
			ogTags.WriteString(`<meta name="twitter:card" content="summary_large_image" />` + "\n")
			ogTags.WriteString(fmt.Sprintf(`<meta name="twitter:image" content="%s" />`+"\n", html.EscapeString(directURL)))
		} else if rec.Kind == "video" {
			ogTags.WriteString(`<meta property="og:type" content="video.other" />` + "\n")
			ogTags.WriteString(fmt.Sprintf(`<meta property="og:video" content="%s" />`+"\n", html.EscapeString(directURL)))
			ogTags.WriteString(fmt.Sprintf(`<meta property="og:video:secure_url" content="%s" />`+"\n", html.EscapeString(directURL)))
			ogTags.WriteString(fmt.Sprintf(`<meta property="og:video:type" content="%s" />`+"\n", html.EscapeString(rec.MIMEType)))
			ogTags.WriteString(`<meta name="twitter:card" content="player" />` + "\n")
		} else {
			ogTags.WriteString(`<meta property="og:type" content="website" />` + "\n")
		}
	}
	s.serveIndexHTML(w, ogTags.String())
}

func (s *Server) serveIndexHTML(w http.ResponseWriter, og string) {
	page := strings.Replace(s.indexHTML, "<!-- OG_TAGS -->", og, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, page)
}

func (s *Server) handleFileThumb(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil || rec.ThumbPath == "" {
		http.NotFound(w, r)
		return
	}
	p, err := s.local.SafeThumbPath(rec.ThumbPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	http.ServeFile(w, r, p)
}

func (s *Server) handleFileText(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.lookupFileByID(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusNotFound, "File not found")
		return
	}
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
	} else if s.oci != nil {
		res, err := s.oci.Get(r.Context(), rec.Bucket, rec.Filename, storage.GetOptions{})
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
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func setObjectHeaders(w http.ResponseWriter, mimeType, etag, origName string, forceDownload bool) {
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "public, max-age=3600, stale-while-revalidate=86400")
	if etag != "" {
		w.Header().Set("ETag", etag)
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
	if len(name) > 180 {
		name = name[:180]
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

func jsonReply(w http.ResponseWriter, status int, val any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(val)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	jsonReply(w, status, map[string]string{"error": msg})
}
