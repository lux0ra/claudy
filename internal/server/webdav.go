package server

import (
	"bufio"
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
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/media"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

const webdavPrefix = "/dav"

func (s *Server) authenticateWebDAV(r *http.Request) (db.UserRecord, bool) {
	username, secret, ok := r.BasicAuth()
	if !ok || strings.TrimSpace(secret) == "" {
		return db.UserRecord{}, false
	}
	username = strings.TrimSpace(username)
	secret = strings.TrimSpace(secret)

	// 1. Legacy global UPLOAD_TOKEN maps to default admin
	if s.auth.CheckUploadToken(secret) {
		u, err := s.db.GetUserByID(r.Context(), db.DefaultAdminID)
		if err != nil || u.Disabled {
			return db.UserRecord{}, false
		}
		if username != "" && !strings.EqualFold(username, u.Username) {
			return db.UserRecord{}, false
		}
		return u, true
	}

	// 2. Scoped DB API token bound to its owner
	hash := auth.HashToken(secret)
	tok, err := s.db.FindAPITokenByHash(r.Context(), hash)
	if err != nil || tok.Revoked {
		return db.UserRecord{}, false
	}
	if tok.ExpiresAt != nil && time.Now().UTC().After(*tok.ExpiresAt) {
		return db.UserRecord{}, false
	}
	if !strings.Contains(","+tok.Scopes+",", ",upload,") && tok.Scopes != "all" {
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
	go s.db.TouchAPIToken(context.Background(), tok.ID)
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

func (s *Server) listFilesInFolderForOwner(ctx context.Context, ownerID, folderID string) ([]db.FileRecord, error) {
	fParam := folderID
	if fParam == "" {
		fParam = "root"
	}
	files, _, err := s.db.ListFiles(ctx, db.ListFilter{
		OwnerID:  ownerID,
		FolderID: fParam,
		SortBy:   "name",
		SortDir:  "asc",
		Limit:    2000,
	})
	return files, err
}

func (s *Server) resolveWebDAVPath(ctx context.Context, ownerID string, segments []string) (davNode, bool, error) {
	if len(segments) == 0 {
		return davNode{isRoot: true, isFolder: true, parentID: "", segments: nil}, true, nil
	}
	parentID := ""
	for i := 0; i < len(segments)-1; i++ {
		folders, err := s.db.ListFoldersForOwner(ctx, ownerID, parentID, false, false)
		if err != nil {
			return davNode{}, false, err
		}
		var matched *db.FolderRecord
		for idx := range folders {
			if folders[idx].Name == segments[i] {
				matched = &folders[idx]
				break
			}
		}
		if matched == nil {
			return davNode{}, false, nil
		}
		parentID = matched.ID
	}

	leaf := segments[len(segments)-1]
	folders, err := s.db.ListFoldersForOwner(ctx, ownerID, parentID, false, false)
	if err != nil {
		return davNode{}, false, err
	}
	for idx := range folders {
		if folders[idx].Name == leaf {
			return davNode{
				isFolder: true,
				folder:   folders[idx],
				parentID: parentID,
				segments: segments,
			}, true, nil
		}
	}

	files, err := s.listFilesInFolderForOwner(ctx, ownerID, parentID)
	if err != nil {
		return davNode{}, false, err
	}
	for idx := range files {
		if files[idx].OriginalName == leaf || files[idx].Filename == leaf {
			return davNode{
				isFolder: false,
				file:     files[idx],
				parentID: parentID,
				segments: segments,
			}, true, nil
		}
	}
	return davNode{parentID: parentID, segments: segments}, false, nil
}

func (s *Server) resolveWebDAVParent(ctx context.Context, ownerID string, segments []string) (parentID string, leaf string, ok bool, err error) {
	if len(segments) == 0 {
		return "", "", false, nil
	}
	if len(segments) == 1 {
		return "", segments[0], true, nil
	}
	node, found, err := s.resolveWebDAVPath(ctx, ownerID, segments[:len(segments)-1])
	if err != nil || !found || !node.isFolder {
		return "", "", false, err
	}
	if node.isRoot {
		return "", segments[len(segments)-1], true, nil
	}
	return node.folder.ID, segments[len(segments)-1], true, nil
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

	u, ok := s.authenticateWebDAV(r)
	if !ok {
		if r.Header.Get("Authorization") != "" && !s.authLimit.Allow(ip) {
			http.Error(w, "Too many failed authentication attempts", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Claudy WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if r.Method == http.MethodOptions {
		w.Header().Set("DAV", "1")
		w.Header().Set("MS-Author-Via", "DAV")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, MKCOL, MOVE")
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
	case http.MethodGet, http.MethodHead:
		s.webdavGet(w, r, u.ID, segments)
	case http.MethodPut:
		s.webdavPut(w, r, u.ID, segments)
	case "MKCOL":
		s.webdavMkcol(w, r, u.ID, segments)
	case http.MethodDelete:
		s.webdavDelete(w, r, u.ID, segments)
	case "MOVE":
		s.webdavMove(w, r, u.ID, segments)
	default:
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, MKCOL, MOVE")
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
	ResourceType     *davResourceType `xml:"d:resourcetype"`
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

func makeFileDAVResponse(href string, f db.FileRecord) davResponse {
	size := f.Size
	etag := f.ETag
	if etag == "" && f.SHA256 != "" {
		etag = `"` + f.SHA256[:min(24, len(f.SHA256))] + `"`
	}
	return davResponse{
		Href: href,
		Propstat: davPropstat{
			Prop: davProp{
				DisplayName:      f.OriginalName,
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
			childFolders, err := s.db.ListFoldersForOwner(r.Context(), ownerID, folderID, false, false)
			if err != nil {
				http.Error(w, "Database error", http.StatusInternalServerError)
				return
			}
			for _, cf := range childFolders {
				childSegs := append(append([]string{}, segments...), cf.Name)
				ms.Responses = append(ms.Responses, makeFolderDAVResponse(encodeWebDAVHref(childSegs, true), cf.Name, cf.UpdatedAt))
			}

			childFiles, err := s.listFilesInFolderForOwner(r.Context(), ownerID, folderID)
			if err != nil {
				http.Error(w, "Database error", http.StatusInternalServerError)
				return
			}
			seenNames := make(map[string]struct{}, len(childFiles))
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
				ms.Responses = append(ms.Responses, makeFileDAVResponse(encodeWebDAVHref(childSegs, false), f))
			}
		}
	} else {
		ms.Responses = append(ms.Responses, makeFileDAVResponse(encodeWebDAVHref(segments, false), node.file))
	}

	payload, err := xml.MarshalIndent(ms, "", "  ")
	if err != nil {
		http.Error(w, "Failed to encode XML", http.StatusInternalServerError)
		return
	}
	out := append([]byte(xml.Header), payload...)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(out)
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
	if rec.StorageType == storage.TypeLocal {
		s.serveFromLocal(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, false, true)
	} else {
		s.serveFromOCI(w, r, rec.ID, rec.Bucket, rec.Filename, rec.MIMEType, rec.OriginalName, false, true)
	}
}

func (s *Server) webdavPut(w http.ResponseWriter, r *http.Request, ownerID string, segments []string) {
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

	// Reject overwriting a folder with a file
	existing, exists, err := s.resolveWebDAVPath(r.Context(), ownerID, segments)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	if exists && existing.isFolder {
		http.Error(w, "Destination is a collection", http.StatusMethodNotAllowed)
		return
	}

	origName := sanitizeFilename(leafName)
	if origName == "" {
		http.Error(w, "Invalid filename", http.StatusBadRequest)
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
	// Allow empty files via WebDAV by treating them as plain octet-stream.
	headBuf := headArr[:hn]
	detected := storage.DetectAnyFormat(headBuf, origName)
	if blockedExt := s.blockedExtensionFor(r.Context(), origName, detected.Ext); blockedExt != "" {
		http.Error(w, fmt.Sprintf("File extension .%s is blocked by server policy", blockedExt), http.StatusForbidden)
		return
	}
	typeLimit := s.typeLimit(detected)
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

	releaseQuota, qErr := s.reserveUserQuota(r.Context(), ownerID, written)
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
		_, _, _ = s.deleteFileRecordAndBlob(r, existing.file)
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
	if _, exists, err := s.resolveWebDAVPath(r.Context(), ownerID, segments); err != nil {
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
	destExisting, destExists, err := s.resolveWebDAVPath(r.Context(), ownerID, destSegments)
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
		if destParentID != srcNode.folder.ParentID {
			if _, err := s.db.MoveFolder(r.Context(), srcNode.folder.ID, destParentID); err != nil {
				http.Error(w, "Failed to move folder", http.StatusConflict)
				return
			}
		}
		if destName != srcNode.folder.Name {
			if _, err := s.db.RenameFolder(r.Context(), srcNode.folder.ID, destName); err != nil {
				http.Error(w, "Failed to rename folder", http.StatusConflict)
				return
			}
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
		_, _, _ = s.deleteFileRecordAndBlob(r, destExisting.file)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}
