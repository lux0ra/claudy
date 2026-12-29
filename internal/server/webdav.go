package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

const webdavPrefix = "/dav"

// davAuthFailTracker blocks brute-force IPs BEFORE checking credentials, while allowing
// legitimate WebDAV clients (macOS Finder / rclone) to send bursty valid requests unimpeded.
type davAuthFailTracker struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func newDAVAuthFailTracker() *davAuthFailTracker {
	return &davAuthFailTracker{fails: make(map[string][]time.Time)}
}

func (t *davAuthFailTracker) IsBlocked(ip string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-2 * time.Minute)
	ts := t.fails[ip]
	if len(ts) == 0 {
		return false
	}
	kept := ts[:0]
	for _, x := range ts {
		if x.After(cutoff) {
			kept = append(kept, x)
		}
	}
	if len(kept) == 0 {
		delete(t.fails, ip)
		return false
	}
	t.fails[ip] = kept
	return len(kept) >= 10
}

func (t *davAuthFailTracker) RecordFailure(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if len(t.fails) > 1024 {
		cutoff := now.Add(-2 * time.Minute)
		for k, v := range t.fails {
			if len(v) == 0 || v[len(v)-1].Before(cutoff) {
				delete(t.fails, k)
			}
		}
	}
	t.fails[ip] = append(t.fails[ip], now)
}

// webdavLockStore provides minimal WebDAV Class 2 (LOCK/UNLOCK) state so macOS Finder
// mounts /dav/ read-write instead of forcing read-only mode.
type webdavLockEntry struct {
	Token     string
	Path      string
	OwnerID   string
	ExpiresAt time.Time
}

type webdavLockStore struct {
	mu    sync.Mutex
	locks map[string]webdavLockEntry
}

func newWebDAVLockStore() *webdavLockStore {
	return &webdavLockStore{locks: make(map[string]webdavLockEntry)}
}

func (ls *webdavLockStore) Create(ownerID, davPath string) (string, error) {
	id, err := storage.GenerateShortID()
	if err != nil {
		return "", err
	}
	token := "urn:uuid:claudy-" + id
	ls.mu.Lock()
	defer ls.mu.Unlock()
	now := time.Now()
	for k, v := range ls.locks {
		if now.After(v.ExpiresAt) {
			delete(ls.locks, k)
		}
	}
	if len(ls.locks) >= 256 {
		for k := range ls.locks {
			delete(ls.locks, k)
			if len(ls.locks) < 200 {
				break
			}
		}
	}
	ls.locks[token] = webdavLockEntry{
		Token:     token,
		Path:      davPath,
		OwnerID:   ownerID,
		ExpiresAt: now.Add(5 * time.Minute),
	}
	return token, nil
}

func (ls *webdavLockStore) Delete(ownerID, token string) {
	token = strings.Trim(strings.TrimSpace(token), "<>")
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if e, ok := ls.locks[token]; ok && e.OwnerID == ownerID {
		delete(ls.locks, token)
	}
}

// davPathLocker serializes concurrent PUT/MOVE mutations to the same (owner, parent, name).
type davPathLocker struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newDAVPathLocker() *davPathLocker {
	return &davPathLocker{locks: make(map[string]*sync.Mutex)}
}

func (pl *davPathLocker) Lock(key string) func() {
	pl.mu.Lock()
	if len(pl.locks) > 512 {
		// Evict unlocked entries lazily so the map never grows unboundedly.
		for k, m := range pl.locks {
			if m.TryLock() {
				delete(pl.locks, k)
				m.Unlock()
			}
		}
	}
	m := pl.locks[key]
	if m == nil {
		m = &sync.Mutex{}
		pl.locks[key] = m
	}
	pl.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func hasWebDAVScope(scopes string) bool {
	for s := range strings.FieldsFuncSeq(scopes, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		if s == "webdav" || s == "all" || s == "admin" {
			return true
		}
	}
	return false
}

// authenticateWebDAV verifies Basic Auth using an owner's scoped API token (scope: webdav / all / admin).
// Upload-only tokens and legacy global UPLOAD_TOKEN are deliberately rejected to prevent privilege escalation.
func (s *Server) authenticateWebDAV(r *http.Request) (db.UserRecord, bool) {
	username, secret, ok := r.BasicAuth()
	if !ok || strings.TrimSpace(secret) == "" {
		return db.UserRecord{}, false
	}
	username = strings.TrimSpace(username)
	secret = strings.TrimSpace(secret)

	hash := auth.HashToken(secret)
	tok, err := s.db.FindAPITokenByHash(r.Context(), hash)
	if err != nil || tok.Revoked {
		return db.UserRecord{}, false
	}
	if tok.ExpiresAt != nil && time.Now().UTC().After(*tok.ExpiresAt) {
		return db.UserRecord{}, false
	}
	if !hasWebDAVScope(tok.Scopes) {
		return db.UserRecord{}, false
	}
	owner := normalizeOwnerID(tok.OwnerID)
	u, err := s.db.GetUserByID(r.Context(), owner)
	if err != nil || u.Disabled {
		return db.UserRecord{}, false
	}
	if u.Role != db.RoleAdmin && !s.db.GetMultiUserSettings(r.Context()).Enabled {
		return db.UserRecord{}, false
	}
	if username != "" && !strings.EqualFold(username, u.Username) {
		return db.UserRecord{}, false
	}
	// Debounced token touch matching server.go: avoids spawning unbounded goroutines per Finder request.
	if tok.LastUsedAt == nil || time.Since(*tok.LastUsedAt) > time.Minute {
		touchCtx, cancel := context.WithTimeout(r.Context(), 250*time.Millisecond)
		s.db.TouchAPIToken(touchCtx, tok.ID)
		cancel()
	}
	return u, true
}

func cleanWebDAVSegments(rawPath string) ([]string, error) {
	p := strings.TrimPrefix(rawPath, webdavPrefix)
	if strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return nil, errors.New("invalid path")
	}
	p = strings.Trim(p, "/")
	if p == "" {
		return nil, nil
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return nil, errors.New("invalid path segment")
		}
		out = append(out, seg)
	}
	return out, nil
}

func encodeWebDAVHref(segments []string, isDir bool) string {
	var b strings.Builder
	b.WriteString(webdavPrefix)
	b.WriteByte('/')
	for i, seg := range segments {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(url.PathEscape(seg))
	}
	if isDir && len(segments) > 0 {
		b.WriteByte('/')
	}
	return b.String()
}

type davNode struct {
	isRoot   bool
	isFolder bool
	folder   db.FolderRecord
	file     db.FileRecord
	parentID string
	segments []string
}

func (s *Server) resolveWebDAVParent(ctx context.Context, ownerID string, segments []string) (parentID string, leaf string, ok bool, err error) {
	if len(segments) == 0 {
		return "", "", false, nil
	}
	parentID = ""
	for i := 0; i < len(segments)-1; i++ {
		fl, ferr := s.db.FindFolderByName(ctx, ownerID, parentID, segments[i])
		if ferr != nil {
			if errors.Is(ferr, db.ErrFolderNotFound) {
				return "", "", false, nil
			}
			return "", "", false, ferr
		}
		parentID = fl.ID
	}
	return parentID, segments[len(segments)-1], true, nil
}

func (s *Server) lookupLeafInParent(ctx context.Context, ownerID, parentID, leaf string, segments []string) (davNode, bool, error) {
	if fl, err := s.db.FindFolderByName(ctx, ownerID, parentID, leaf); err == nil {
		return davNode{
			isFolder: true,
			folder:   fl,
			parentID: parentID,
			segments: segments,
		}, true, nil
	} else if !errors.Is(err, db.ErrFolderNotFound) {
		return davNode{}, false, err
	}

	if rec, err := s.db.FindFileInFolderByName(ctx, ownerID, parentID, leaf); err == nil {
		return davNode{
			isFolder: false,
			file:     rec,
			parentID: parentID,
			segments: segments,
		}, true, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return davNode{}, false, err
	}

	return davNode{parentID: parentID, segments: segments}, false, nil
}

func (s *Server) resolveWebDAVPath(ctx context.Context, ownerID string, segments []string) (davNode, bool, error) {
	if len(segments) == 0 {
		return davNode{isRoot: true, isFolder: true, parentID: "", segments: nil}, true, nil
	}
	parentID, leaf, ok, err := s.resolveWebDAVParent(ctx, ownerID, segments)
	if err != nil || !ok {
		return davNode{}, false, err
	}
	return s.lookupLeafInParent(ctx, ownerID, parentID, leaf, segments)
}

func (s *Server) handleWebDAV(w http.ResponseWriter, r *http.Request) {
	if !s.getUploadPolicy(r.Context()).WebDAVEnabled {
		http.NotFound(w, r)
		return
	}

	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
		return
	}

	// Enforce failed-auth lockout BEFORE credential verification to prevent brute force.
	if r.Header.Get("Authorization") != "" && s.davFailTracker != nil && s.davFailTracker.IsBlocked(ip) {
		w.Header().Set("Retry-After", "120")
		http.Error(w, "Too many failed authentication attempts", http.StatusTooManyRequests)
		return
	}

	u, ok := s.authenticateWebDAV(r)
	if !ok {
		if r.Header.Get("Authorization") != "" {
			if s.davFailTracker != nil {
				s.davFailTracker.RecordFailure(ip)
			}
			if !s.authGlobalLimit.Allow("global") {
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too many failed authentication attempts", http.StatusTooManyRequests)
				return
			}
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Claudy WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if r.Method == http.MethodOptions {
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("MS-Author-Via", "DAV")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, MKCOL, MOVE, LOCK, UNLOCK")
		w.WriteHeader(http.StatusOK)
		return
	}

	segments, err := cleanWebDAVSegments(r.URL.Path)
	if err != nil {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case "PROPFIND":
		s.webdavPropfind(w, r, u.ID, segments)
	case "PROPPATCH":
		s.webdavProppatch(w, r, u.ID, segments)
	case "LOCK":
		s.webdavLock(w, r, u.ID, segments)
	case "UNLOCK":
		s.webdavUnlock(w, r, u.ID)
	case http.MethodGet, http.MethodHead:
		s.webdavGet(w, r, u.ID, segments)
	case http.MethodPut:
		s.webdavPut(w, r, u.ID, ip, segments)
	case "MKCOL":
		s.webdavMkcol(w, r, u.ID, segments)
	case http.MethodDelete:
		s.webdavDelete(w, r, u.ID, segments)
	case "MOVE":
		s.webdavMove(w, r, u.ID, segments)
	default:
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, MKCOL, MOVE, LOCK, UNLOCK")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

type davMultistatus struct {
	XMLName   xml.Name      `xml:"d:multistatus"`
	XmlnsD    string        `xml:"xmlns:d,attr"`
	Responses []davResponse `xml:"d:response"`
}

type davResponse struct {
	Href     string      `xml:"d:href"`
	Propstat davPropstat `xml:"d:propstat"`
}

type davPropstat struct {
	Prop   davProp `xml:"d:prop"`
	Status string  `xml:"d:status"`
}

type davProp struct {
	DisplayName      string           `xml:"d:displayname,omitempty"`
	ResourceType     *davResourceType `xml:"d:resourcetype,omitempty"`
	GetContentLength *int64           `xml:"d:getcontentlength,omitempty"`
	GetContentType   string           `xml:"d:getcontenttype,omitempty"`
	GetLastModified  string           `xml:"d:getlastmodified,omitempty"`
	GetETag          string           `xml:"d:getetag,omitempty"`
}

type davResourceType struct {
	Collection *struct{} `xml:"d:collection,omitempty"`
}

func makeFolderDAVResponse(href, name string, mod time.Time) davResponse {
	if mod.IsZero() {
		mod = time.Now().UTC()
	}
	return davResponse{
		Href: href,
		Propstat: davPropstat{
			Prop: davProp{
				DisplayName:     name,
				ResourceType:    &davResourceType{Collection: &struct{}{}},
				GetLastModified: mod.UTC().Format(http.TimeFormat),
			},
			Status: "HTTP/1.1 200 OK",
		},
	}
}

func makeFileDAVResponse(href, displayName string, f db.FileRecord) davResponse {
	size := f.Size
	etag := f.ETag
	if etag == "" && f.SHA256 != "" {
		etag = `"` + f.SHA256[:min(24, len(f.SHA256))] + `"`
	}
	if displayName == "" {
		displayName = f.OriginalName
	}
	return davResponse{
		Href: href,
		Propstat: davPropstat{
			Prop: davProp{
				DisplayName:      displayName,
				ResourceType:     &davResourceType{},
				GetContentLength: &size,
				GetContentType:   f.MIMEType,
				GetLastModified:  f.UploadedAt.UTC().Format(http.TimeFormat),
				GetETag:          etag,
			},
			Status: "HTTP/1.1 200 OK",
		},
	}
}

func writeDAVMultistatus(w http.ResponseWriter, ms davMultistatus) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	if err := xml.NewEncoder(&buf).Encode(ms); err != nil {
		http.Error(w, "Failed to encode XML", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) webdavPropfind(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	depth := strings.ToLower(strings.TrimSpace(r.Header.Get("Depth")))
	if depth == "" {
		depth = "1"
	}
	if depth != "0" && depth != "1" {
		http.Error(w, "Depth infinity is not allowed", http.StatusForbidden)
		return
	}

	node, found, err := s.resolveWebDAVPath(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}

	ms := davMultistatus{XmlnsD: "DAV:"}
	if node.isFolder {
		name := "Claudy"
		mod := time.Now().UTC()
		folderID := ""
		if !node.isRoot {
			name = node.folder.Name
			mod = node.folder.UpdatedAt
			folderID = node.folder.ID
		}
		ms.Responses = append(ms.Responses, makeFolderDAVResponse(encodeWebDAVHref(segments, true), name, mod))

		if depth == "1" {
			childFolders, err := s.db.ListChildFoldersLite(r.Context(), ownerID, folderID)
			if err != nil {
				http.Error(w, "Database error", http.StatusInternalServerError)
				return
			}
			// Seed seenNames with child folder names so a file sharing a folder name uses its unique filename.
			seenNames := make(map[string]struct{}, len(childFolders))
			for _, cf := range childFolders {
				seenNames[cf.Name] = struct{}{}
				childSegs := append(append([]string{}, segments...), cf.Name)
				ms.Responses = append(ms.Responses, makeFolderDAVResponse(encodeWebDAVHref(childSegs, true), cf.Name, cf.UpdatedAt))
			}

			childFiles, err := s.db.ListFolderFilesAll(r.Context(), ownerID, folderID, 5000)
			if err != nil {
				http.Error(w, "Database error", http.StatusInternalServerError)
				return
			}
			for _, f := range childFiles {
				display := f.OriginalName
				if display == "" {
					display = f.Filename
				}
				if _, dup := seenNames[display]; dup {
					display = f.Filename
				}
				seenNames[display] = struct{}{}
				childSegs := append(append([]string{}, segments...), display)
				ms.Responses = append(ms.Responses, makeFileDAVResponse(encodeWebDAVHref(childSegs, false), display, f))
			}
		}
	} else {
		ms.Responses = append(ms.Responses, makeFileDAVResponse(encodeWebDAVHref(segments, false), node.file.OriginalName, node.file))
	}

	writeDAVMultistatus(w, ms)
}

func (s *Server) webdavProppatch(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	node, found, err := s.resolveWebDAVPath(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	ms := davMultistatus{
		XmlnsD: "DAV:",
		Responses: []davResponse{{
			Href: encodeWebDAVHref(segments, node.isFolder),
			Propstat: davPropstat{
				Status: "HTTP/1.1 200 OK",
			},
		}},
	}
	writeDAVMultistatus(w, ms)
}

func (s *Server) webdavLock(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	if s.davLocks == nil {
		http.Error(w, "Locking unavailable", http.StatusMethodNotAllowed)
		return
	}
	href := encodeWebDAVHref(segments, false)
	token, err := s.davLocks.Create(ownerID, href)
	if err != nil {
		http.Error(w, "Failed to create lock", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Lock-Token", "<"+token+">")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>`+
		`<d:prop xmlns:d="DAV:"><d:lockdiscovery><d:activelock>`+
		`<d:locktype><d:write/></d:locktype>`+
		`<d:lockscope><d:exclusive/></d:lockscope>`+
		`<d:depth>0</d:depth>`+
		`<d:timeout>Second-300</d:timeout>`+
		`<d:locktoken><d:href>%s</d:href></d:locktoken>`+
		`</d:activelock></d:lockdiscovery></d:prop>`, token)
}

func (s *Server) webdavUnlock(w http.ResponseWriter, r *http.Request, ownerID string) {
	if s.davLocks != nil {
		s.davLocks.Delete(ownerID, r.Header.Get("Lock-Token"))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) webdavGet(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	node, found, err := s.resolveWebDAVPath(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	if node.isFolder {
		http.Error(w, "Cannot GET a collection", http.StatusMethodNotAllowed)
		return
	}
	rec := node.file
	// Prevent same-origin Stored XSS when opening uploaded HTML/SVG via /dav/ in a browser.
	mimeToServe := rec.MIMEType
	forceAttachment := storage.IsDangerousInline(mimeToServe, rec.Ext)
	if forceAttachment && !rec.IsNote {
		mimeToServe = "application/octet-stream"
	}
	w.Header().Set("Content-Security-Policy", "sandbox")
	if rec.StorageType == storage.TypeLocal {
		s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, true)
	} else {
		s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, mimeToServe, rec.OriginalName, forceAttachment, true)
	}
}

func (s *Server) webdavPut(w http.ResponseWriter, r *http.Request, ownerID, ip string, segments []string) {
	if !s.uploadLimit.Allow(ip) {
		http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	if len(segments) == 0 {
		http.Error(w, "Cannot PUT to root collection", http.StatusMethodNotAllowed)
		return
	}
	parentID, leafName, ok, err := s.resolveWebDAVParent(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Parent collection does not exist", http.StatusConflict)
		return
	}

	origName := sanitizeFilename(leafName)
	if origName == "" {
		http.Error(w, "Invalid filename", http.StatusBadRequest)
		return
	}

	// Serialize concurrent PUTs to the same logical path to prevent TOCTOU duplicate files.
	if s.davPathLocks != nil {
		unlock := s.davPathLocks.Lock(ownerID + "/" + parentID + "/" + origName)
		defer unlock()
	}

	// Look up leaf directly inside already-resolved parentID (no duplicate tree walk).
	existing, exists, err := s.lookupLeafInParent(r.Context(), ownerID, parentID, leafName, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if exists && existing.isFolder {
		http.Error(w, "Destination is a collection", http.StatusMethodNotAllowed)
		return
	}

	var replacedSize int64
	if exists && !existing.isFolder {
		replacedSize = existing.file.Size
	}

	// Early quota check before writing to SSD (accounting for bytes freed if overwriting).
	remQuota, quotaLimited, qErr := s.remainingUserQuota(r.Context(), ownerID)
	if qErr != nil {
		http.Error(w, "Quota check failed", http.StatusInternalServerError)
		return
	}
	effectiveQuota := remQuota + replacedSize
	if quotaLimited && r.ContentLength > 0 && r.ContentLength > effectiveQuota {
		http.Error(w, "Account storage quota exceeded", http.StatusInsufficientStorage)
		return
	}

	release := s.uploadSlot(w)
	if release == nil {
		return
	}
	defer release()

	maxAllowed := s.configSnapshot().MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxAllowed+1<<20)
	defer r.Body.Close()

	var headArr [512]byte
	hn, readErr := io.ReadFull(r.Body, headArr[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		http.Error(w, "Failed reading request body", http.StatusBadRequest)
		return
	}
	// macOS Finder creates 0-byte placeholder files before writing real content.
	headBuf := headArr[:hn]
	detected := storage.DetectAnyFormat(headBuf, origName)
	if blockedExt := s.blockedExtensionFor(r.Context(), origName, detected.Ext); blockedExt != "" {
		http.Error(w, fmt.Sprintf("File extension .%s is blocked by server policy", blockedExt), http.StatusForbidden)
		return
	}
	typeLimit := s.typeLimit(detected)
	if quotaLimited && effectiveQuota < typeLimit {
		typeLimit = effectiveQuota
	}
	if int64(hn) > typeLimit {
		http.Error(w, "File exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}

	reservation := &diskReservation{s: s}
	defer reservation.release()
	if hn > 0 {
		if err := reservation.grow(r.Context(), int64(hn)); err != nil {
			http.Error(w, "Insufficient storage space", http.StatusInsufficientStorage)
			return
		}
	}

	tmpFile, err := s.local.CreateTempFile()
	if err != nil {
		http.Error(w, "Temporary storage error", http.StatusInternalServerError)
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
	var writeErr error
	if hn > 0 {
		_, _ = hasher.Write(headBuf)
		_, writeErr = bw.Write(headBuf)
	}
	written := int64(hn)
	tooLarge := written > typeLimit

	bufPtr := storage.BufferPool.Get().(*[]byte)
	buf := *bufPtr
	var streamErr error
	if !tooLarge && writeErr == nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		for {
			nr, rerr := r.Body.Read(buf)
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
		if quotaLimited && written > effectiveQuota {
			http.Error(w, "Account storage quota exceeded", http.StatusInsufficientStorage)
			return
		}
		http.Error(w, "File exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}
	if streamErr != nil {
		http.Error(w, "Upload interrupted", http.StatusBadRequest)
		return
	}
	if errors.Is(writeErr, storage.ErrInsufficientSpace) {
		http.Error(w, "Insufficient storage space", http.StatusInsufficientStorage)
		return
	}
	if writeErr != nil {
		http.Error(w, "Storage write failed", http.StatusInternalServerError)
		return
	}
	if s.cfg.SyncUploads {
		if err := tmpFile.Sync(); err != nil {
			http.Error(w, "Storage write failed", http.StatusInternalServerError)
			return
		}
	}
	if err := tmpFile.Close(); err != nil {
		http.Error(w, "Storage write failed", http.StatusInternalServerError)
		return
	}

	netQuotaDelta := written - replacedSize
	if netQuotaDelta < 0 {
		netQuotaDelta = 0
	}
	releaseQuota, qErr := s.reserveUserQuota(r.Context(), ownerID, netQuotaDelta)
	if qErr != nil {
		if errors.Is(qErr, errQuotaExceeded) {
			http.Error(w, "Account storage quota exceeded", http.StatusInsufficientStorage)
			return
		}
		http.Error(w, "Quota check failed", http.StatusInternalServerError)
		return
	}
	defer releaseQuota()

	useLocal := s.resolveUseLocalWithRules(detected, written, "")
	rec, err := s.finalizeUploadedTempFile(r.Context(), finalizeInput{
		TempPath:      tmpPath,
		OriginalName:  origName,
		Size:          written,
		SHA256:        hex.EncodeToString(hasher.Sum(nil)),
		Detected:      detected,
		UseLocal:      useLocal,
		RetentionDays: s.configSnapshot().RetentionDays,
		FolderID:      parentID,
		OwnerID:       ownerID,
	})
	if err != nil {
		if errors.Is(err, storage.ErrInsufficientSpace) {
			http.Error(w, "Insufficient storage space", http.StatusInsufficientStorage)
			return
		}
		http.Error(w, "Failed to store file", http.StatusInternalServerError)
		return
	}
	removeTmp = false
	s.metaCache.Invalidate(rec.ID)
	if s.analytics != nil {
		s.analytics.AddBytesIn(rec.Size)
		s.analytics.IncUpload()
	}
	if s.media != nil && rec.Size > 0 {
		s.media.Enqueue(media.Job{
			FileID:      rec.ID,
			StorageType: rec.StorageType,
			Bucket:      rec.Bucket,
			Filename:    rec.Filename,
			Kind:        rec.Kind,
		})
	}

	// Replace old file record with the same name AFTER the new upload succeeds (atomic swap, no data loss).
	if exists && !existing.isFolder && existing.file.ID != rec.ID {
		if deleted, _, delErr := s.deleteFileRecordAndBlob(r, existing.file); !deleted {
			s.logger.Warn("webdav replace old record failed", "old_id", existing.file.ID, "error", delErr)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) webdavMkcol(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	if len(segments) == 0 {
		http.Error(w, "Collection already exists", http.StatusMethodNotAllowed)
		return
	}
	parentID, leafName, ok, err := s.resolveWebDAVParent(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Parent collection does not exist", http.StatusConflict)
		return
	}
	if _, exists, err := s.lookupLeafInParent(r.Context(), ownerID, parentID, leafName, segments); err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	} else if exists {
		http.Error(w, "Resource already exists", http.StatusMethodNotAllowed)
		return
	}
	if _, err := s.db.CreateFolderForOwner(r.Context(), ownerID, leafName, parentID); err != nil {
		http.Error(w, "Failed to create folder", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) webdavDelete(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
	if len(segments) == 0 {
		http.Error(w, "Cannot delete root collection", http.StatusForbidden)
		return
	}
	node, found, err := s.resolveWebDAVPath(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	ts := s.effectiveTrashSettings(r.Context(), ownerID)
	if node.isFolder {
		if ts.Enabled {
			purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
			ids, err := s.db.TrashFolder(r.Context(), node.folder.ID, purgeAt)
			if err != nil {
				http.Error(w, "Failed to delete folder", http.StatusInternalServerError)
				return
			}
			for _, id := range ids {
				s.metaCache.Invalidate(id)
			}
		} else {
			folderIDs, fileIDs, err := s.db.ListFolderSubtreeFileIDs(r.Context(), node.folder.ID)
			if err != nil {
				http.Error(w, "Failed to inspect folder", http.StatusInternalServerError)
				return
			}
			recs, err := s.db.GetByIDs(r.Context(), fileIDs)
			if err != nil {
				http.Error(w, "Failed to load folder files", http.StatusInternalServerError)
				return
			}
			for _, rec := range recs {
				if deleted, _, _ := s.deleteFileRecordAndBlob(r, rec); !deleted {
					http.Error(w, "Failed to delete folder contents", http.StatusInternalServerError)
					return
				}
			}
			if err := s.db.DeleteFoldersByIDs(r.Context(), folderIDs); err != nil {
				http.Error(w, "Failed to delete folder", http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if ts.Enabled {
		purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
		if _, err := s.db.TrashFiles(r.Context(), []string{node.file.ID}, purgeAt); err != nil {
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
			return
		}
		s.metaCache.Invalidate(node.file.ID)
	} else {
		if deleted, _, _ := s.deleteFileRecordAndBlob(r, node.file); !deleted {
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) webdavMove(w http.ResponseWriter, r *http.Request, ownerID string, srcSegments []string) {
	if len(srcSegments) == 0 {
		http.Error(w, "Cannot move root collection", http.StatusForbidden)
		return
	}
	destHdr := strings.TrimSpace(r.Header.Get("Destination"))
	if destHdr == "" {
		http.Error(w, "Missing Destination header", http.StatusBadRequest)
		return
	}
	destURL, err := url.Parse(destHdr)
	if err != nil {
		http.Error(w, "Invalid Destination header", http.StatusBadRequest)
		return
	}
	if destURL.Scheme != "" && !strings.EqualFold(destURL.Scheme, "http") && !strings.EqualFold(destURL.Scheme, "https") {
		http.Error(w, "Invalid Destination scheme", http.StatusBadGateway)
		return
	}
	if destURL.Host != "" && !strings.EqualFold(destURL.Host, r.Host) {
		if baseU, berr := url.Parse(s.configSnapshot().BaseURL); berr != nil || !strings.EqualFold(destURL.Host, baseU.Host) {
			http.Error(w, "Destination host mismatch", http.StatusBadGateway)
			return
		}
	}
	destPath := destURL.Path
	if !strings.HasPrefix(destPath, webdavPrefix+"/") && destPath != webdavPrefix {
		http.Error(w, "Destination outside WebDAV scope", http.StatusBadGateway)
		return
	}
	destSegments, err := cleanWebDAVSegments(destPath)
	if err != nil || len(destSegments) == 0 {
		http.Error(w, "Invalid Destination path", http.StatusBadRequest)
		return
	}
	// RFC 4918 §9.9.4: moving a resource onto itself is forbidden.
	if len(srcSegments) == len(destSegments) {
		same := true
		for i := range srcSegments {
			if srcSegments[i] != destSegments[i] {
				same = false
				break
			}
		}
		if same {
			http.Error(w, "Source and destination are identical", http.StatusForbidden)
			return
		}
	}

	srcNode, found, err := s.resolveWebDAVPath(r.Context(), ownerID, srcSegments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}

	destParentID, destName, ok, err := s.resolveWebDAVParent(r.Context(), ownerID, destSegments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Destination parent does not exist", http.StatusConflict)
		return
	}

	overwrite := !strings.EqualFold(strings.TrimSpace(r.Header.Get("Overwrite")), "F")
	destExisting, destExists, err := s.lookupLeafInParent(r.Context(), ownerID, destParentID, destName, destSegments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if destExists && !overwrite {
		http.Error(w, "Destination already exists", http.StatusPreconditionFailed)
		return
	}

	if srcNode.isFolder {
		if destExists {
			http.Error(w, "Cannot overwrite existing resource with folder", http.StatusPreconditionFailed)
			return
		}
		// Atomic move + rename in one DB call (also enforces cycle protection).
		if _, err := s.db.UpdateFolder(r.Context(), srcNode.folder.ID, &destName, &destParentID, nil); err != nil {
			http.Error(w, "Failed to move folder", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusCreated)
		return
	}

	cleanName := sanitizeFilename(destName)
	if cleanName == "" {
		http.Error(w, "Invalid filename", http.StatusBadRequest)
		return
	}
	if blockedExt := s.blockedExtensionFor(r.Context(), cleanName, path.Ext(cleanName)); blockedExt != "" {
		http.Error(w, fmt.Sprintf("File extension .%s is blocked by server policy", blockedExt), http.StatusForbidden)
		return
	}
	if destExists && destExisting.isFolder {
		http.Error(w, "Destination is a collection", http.StatusMethodNotAllowed)
		return
	}

	if err := s.db.UpdateFileAtomic(r.Context(), srcNode.file.ID, db.UpdateFileInput{
		OriginalName: &cleanName,
		FolderID:     &destParentID,
	}); err != nil {
		http.Error(w, "Failed to move file", http.StatusInternalServerError)
		return
	}
	s.metaCache.Invalidate(srcNode.file.ID)
	if destExists && !destExisting.isFolder && destExisting.file.ID != srcNode.file.ID {
		if deleted, _, delErr := s.deleteFileRecordAndBlob(r, destExisting.file); !deleted {
			s.logger.Warn("webdav move overwrite delete failed", "old_id", destExisting.file.ID, "error", delErr)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}
