package server

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/netpolicy"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

var errSSRFBlocked = errors.New("outbound address is blocked")

func isPublicRemoteIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if netpolicy.Blocked(ip) {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return true
}

func validateRemoteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return nil, errors.New("invalid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("only http and https URLs are allowed")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("missing URL host")
	}
	if u.User != nil {
		return nil, errors.New("URLs with embedded credentials are not allowed")
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return nil, errSSRFBlocked
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !isPublicRemoteIP(ip) {
		return nil, errSSRFBlocked
	}
	return u, nil
}

func newSafeURLFetchClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		Proxy:                 nil, // never bypass IP policy via ambient proxy
		DisableCompression:    true, // prevent gzip bombs and preserve .tar.gz / Content-Length checks
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if port != "80" && port != "443" {
				return nil, errSSRFBlocked
			}
			// Resolve and verify EVERY returned IP before dialing to defeat DNS rebinding.
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("failed to resolve host: %w", err)
			}
			v4 := make([]netip.Addr, 0, len(ips))
			v6 := make([]netip.Addr, 0, len(ips))
			for _, ip := range ips {
				if !isPublicRemoteIP(ip) {
					return nil, errSSRFBlocked
				}
				u := ip.Unmap()
				if u.Is4() {
					v4 = append(v4, u)
				} else {
					v6 = append(v6, u)
				}
			}
			// Try IPv4 first then IPv6 so IPv4-only VPS hosts never fail on dual-stack domains.
			candidates := append(v4, v6...)
			if len(candidates) == 0 {
				return nil, errSSRFBlocked
			}
			var lastErr error
			for _, cand := range candidates {
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(cand.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if _, err := validateRemoteURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func filenameFromURLResponse(resp *http.Response) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := strings.TrimSpace(params["filename"]); fn != "" {
				return sanitizeFilename(fn)
			}
		}
	}
	if resp.Request != nil && resp.Request.URL != nil {
		// resp.Request.URL.Path is already unescaped by net/url; do not double-unescape.
		base := path.Base(resp.Request.URL.Path)
		if base != "" && base != "/" && base != "." {
			return sanitizeFilename(base)
		}
	}
	return ""
}

func extHintFromContentType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil || mt == "" || mt == "application/octet-stream" {
		return ""
	}
	switch strings.ToLower(mt) {
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "image/svg+xml":
		return "svg"
	case "application/pdf":
		return "pdf"
	case "application/json":
		return "json"
	case "text/markdown":
		return "md"
	case "text/csv":
		return "csv"
	case "text/plain":
		return "txt"
	case "video/mp4":
		return "mp4"
	case "video/webm":
		return "webm"
	case "audio/mpeg":
		return "mp3"
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return strings.TrimPrefix(exts[0], ".")
	}
	return ""
}

// POST /api/admin/upload-url (authenticated user + CSRF)
func (s *Server) handleAdminUploadFromURL(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.uploadLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	_, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	if managed {
		jsonError(w, http.StatusForbidden, "Uploads are not allowed in managed mode")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var body struct {
		URL           string `json:"url"`
		FolderID      string `json:"folder_id"`
		Storage       string `json:"storage"`
		RetentionDays *int   `json:"retention_days"`
		Pinned        bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	parsedURL, err := validateRemoteURL(body.URL)
	if err != nil {
		if errors.Is(err, errSSRFBlocked) {
			jsonErrorCode(w, http.StatusBadRequest, "url_blocked", "Target URL address is not allowed")
			return
		}
		jsonErrorCode(w, http.StatusBadRequest, "url_invalid", err.Error())
		return
	}

	folderID := strings.TrimSpace(body.FolderID)
	fileOwnerID := u.ID
	if folderID != "" {
		folder, _, canWrite := s.canAccessFolder(r.Context(), u.ID, folderID, true)
		if !canWrite || folder.DeletedAt != nil {
			jsonError(w, http.StatusForbidden, "No write access to target folder")
			return
		}
		fileOwnerID = normalizeOwnerID(folder.OwnerID)
	}

	// Early quota check BEFORE fetching remote bytes so quota-exhausted accounts cannot burn bandwidth/SSD.
	remQuota, quotaLimited, qErr := s.remainingUserQuota(r.Context(), fileOwnerID)
	if qErr != nil {
		jsonError(w, http.StatusInternalServerError, "Quota check failed")
		return
	}
	if quotaLimited && remQuota <= 0 {
		jsonError(w, http.StatusRequestEntityTooLarge, "Account storage quota exceeded")
		return
	}

	// Dedicated 2-slot semaphore prevents slow external hosts from starving local/resumable uploads.
	select {
	case s.urlUploadSem <- struct{}{}:
		defer func() { <-s.urlUploadSem }()
	default:
		jsonError(w, http.StatusTooManyRequests, "Too many concurrent URL downloads")
		return
	}

	client := s.urlFetchClient
	if client == nil {
		client = newSafeURLFetchClient()
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		jsonErrorCode(w, http.StatusBadRequest, "url_invalid", "Invalid URL")
		return
	}
	req.Header.Set("User-Agent", "Claudy-Fetch/1.0")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errSSRFBlocked) {
			jsonErrorCode(w, http.StatusBadRequest, "url_blocked", "Target URL address is not allowed")
			return
		}
		jsonErrorCode(w, http.StatusBadGateway, "url_fetch_failed", "Failed to download file from URL")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		jsonErrorCode(w, http.StatusBadGateway, "url_fetch_failed", fmt.Sprintf("Remote server returned HTTP %d", resp.StatusCode))
		return
	}

	maxAllowed := s.configSnapshot().MaxUploadBytes()
	if quotaLimited && remQuota < maxAllowed {
		maxAllowed = remQuota
	}
	if resp.ContentLength > 0 && resp.ContentLength > maxAllowed {
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(maxAllowed)))
		return
	}

	var headArr [512]byte
	hn, readErr := io.ReadFull(resp.Body, headArr[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		jsonErrorCode(w, http.StatusBadGateway, "url_fetch_failed", "Failed reading remote response")
		return
	}
	if hn == 0 {
		jsonError(w, http.StatusBadRequest, "Empty file")
		return
	}
	headBuf := headArr[:hn]
	origName := filenameFromURLResponse(resp)
	if path.Ext(origName) == "" {
		if ctExt := extHintFromContentType(resp.Header.Get("Content-Type")); ctExt != "" {
			if origName == "" {
				origName = "download." + ctExt
			} else {
				origName += "." + ctExt
			}
		}
	}
	detected := storage.DetectAnyFormat(headBuf, origName)
	if origName == "" {
		ext := detected.Ext
		if ext == "" {
			ext = "bin"
		}
		origName = "download." + ext
	} else if path.Ext(origName) == "" && detected.Ext != "" {
		origName += "." + detected.Ext
	}
	if blockedExt := s.blockedExtensionFor(r.Context(), origName, detected.Ext); blockedExt != "" {
		jsonErrorCode(w, http.StatusBadRequest, "extension_blocked", fmt.Sprintf("File extension .%s is blocked by server policy", blockedExt))
		return
	}
	typeLimit := s.typeLimit(detected)
	if quotaLimited && remQuota < typeLimit {
		typeLimit = remQuota
	}
	if resp.ContentLength > 0 && resp.ContentLength > typeLimit {
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File exceeds maximum allowed size (%s)", formatBytes(typeLimit)))
		return
	}

	reservation := &diskReservation{s: s}
	defer reservation.release()
	if err := reservation.grow(r.Context(), int64(hn)); err != nil {
		jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
		return
	}

	tmpFile, err := s.local.CreateTempFile()
	if err != nil {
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
	tooLarge := written > typeLimit

	bufPtr := storage.BufferPool.Get().(*[]byte)
	buf := *bufPtr
	var streamErr error
	if !tooLarge && writeErr == nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		for {
			nr, rerr := resp.Body.Read(buf)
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
		jsonErrorCode(w, http.StatusBadGateway, "url_fetch_failed", "Remote download interrupted")
		return
	}
	if errors.Is(writeErr, storage.ErrInsufficientSpace) {
		jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
		return
	}
	if writeErr != nil {
		jsonError(w, http.StatusInternalServerError, "Storage write failed")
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

	// Re-verify folder write access after potentially long download (prevents TOCTOU revoke).
	if folderID != "" {
		if folder, _, canWrite := s.canAccessFolder(r.Context(), u.ID, folderID, true); !canWrite || folder.DeletedAt != nil {
			jsonError(w, http.StatusConflict, "Target folder is no longer writable")
			return
		}
	}

	releaseQuota, qErr := s.reserveUserQuota(r.Context(), fileOwnerID, written)
	if qErr != nil {
		if errors.Is(qErr, errQuotaExceeded) {
			jsonError(w, http.StatusRequestEntityTooLarge, "Account storage quota exceeded")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Quota check failed")
		return
	}
	defer releaseQuota()

	retDays := s.configSnapshot().RetentionDays
	if body.RetentionDays != nil && *body.RetentionDays >= 0 {
		retDays = *body.RetentionDays
	}
	useLocal := s.resolveUseLocalWithRules(detected, written, strings.ToLower(strings.TrimSpace(body.Storage)))
	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		TempPath:      tmpPath,
		OriginalName:  origName,
		Size:          written,
		SHA256:        hex.EncodeToString(hasher.Sum(nil)),
		Detected:      detected,
		UseLocal:      useLocal,
		RetentionDays: retDays,
		Pinned:        body.Pinned,
		FolderID:      folderID,
		OwnerID:       fileOwnerID,
	})
	if err != nil {
		if errors.Is(err, storage.ErrInsufficientSpace) {
			jsonError(w, http.StatusInsufficientStorage, "Insufficient storage space")
			return
		}
		if errors.Is(err, db.ErrFolderNotFound) {
			jsonError(w, http.StatusConflict, "Target folder not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to store downloaded file")
		return
	}
	removeTmp = false
	s.metaCache.Invalidate(rec.ID)
	if s.analytics != nil {
		s.analytics.AddBytesIn(rec.Size)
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
