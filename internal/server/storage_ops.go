package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"macshot-go/internal/cleaner"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

const (
	maxBulkMoveFiles  = 500
	maxIntegrityFiles = 500
	maxOrphanResults  = 500
)

type apiStatusErr struct {
	status int
	code   string
	msg    string
}

func (e *apiStatusErr) Error() string { return e.msg }

// moveFile moves a single file between local SSD and object storage safely:
// streaming copy -> double SHA-256 verification -> refcount check -> atomic DB switch -> deferred source delete.
func (s *Server) moveFile(ctx context.Context, ownerID, id, target string) (db.FileRecord, *apiStatusErr) {
	if target != storage.TypeLocal && target != storage.TypeOCI {
		return db.FileRecord{}, &apiStatusErr{http.StatusBadRequest, "storage.invalid_target", "Target must be 'local' or 'oci'"}
	}
	defer s.db.BeginObject()()
	if target == storage.TypeOCI && s.getObject() == nil {
		return db.FileRecord{}, &apiStatusErr{http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled"}
	}

	rec, err := s.db.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return db.FileRecord{}, &apiStatusErr{http.StatusNotFound, "file.not_found", "File not found"}
		}
		return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "common.db_error", "Database error"}
	}
	if normalizeOwnerID(rec.OwnerID) != ownerID {
		return db.FileRecord{}, &apiStatusErr{http.StatusNotFound, "file.not_found", "File not found"}
	}
	defer s.db.LockRecord(rec)()
	rec, err = s.db.GetByID(ctx, id)
	if err != nil {
		return db.FileRecord{}, &apiStatusErr{http.StatusConflict, "storage.file_changed", "File changed during move"}
	}
	if rec.StorageType == target {
		return rec, nil
	}
	if err := ctx.Err(); err != nil {
		return db.FileRecord{}, &apiStatusErr{http.StatusRequestTimeout, "storage.cancelled", "Operation cancelled"}
	}

	newFilename := rec.ID + "." + rec.Ext
	if rec.Ext == "" {
		newFilename = rec.Filename
	}
	newBucket := rec.Bucket
	if !storage.IsValidBucket(newBucket) {
		newBucket = "files"
	}

	if refs, e := s.db.CountBlobRefs(ctx, target, newBucket+"/"+newFilename); e != nil {
		return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.target_check_failed", "Failed checking target"}
	} else if refs > 0 {
		fresh, e := s.generateUniqueID(ctx)
		if e != nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.target_alloc_failed", "Failed allocating target"}
		}
		newFilename = fresh + filepath.Ext(newFilename)
	}
	defer s.db.LockTarget(newFilename)()
	if refs, e := s.db.CountBlobRefs(ctx, target, newBucket+"/"+newFilename); e != nil || refs != 0 {
		return db.FileRecord{}, &apiStatusErr{http.StatusConflict, "storage.target_unavailable", "Target unavailable"}
	}
	if s.db.Pending(ctx, newBucket, newFilename) {
		return db.FileRecord{}, &apiStatusErr{http.StatusConflict, "storage.pending_delete", "Previous removal pending"}
	}

	var newPath, newETag string
	if target == storage.TypeLocal {
		obj := s.getObject()
		if obj == nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled"}
		}
		reservation := &diskReservation{s: s}
		defer reservation.release()
		if err := reservation.grow(ctx, rec.Size); err != nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusInsufficientStorage, "storage.insufficient_space", "Insufficient local SSD space for move"}
		}
		res, err := obj.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusBadGateway, "storage.source_read_failed", "Failed reading source from object storage"}
		}
		tmp, err := s.local.CreateNamedTempFile("move")
		if err != nil {
			_ = res.Body.Close()
			return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.temp_alloc_failed", "Failed to allocate temp file"}
		}
		tmpPath := tmp.Name()
		digest, copyErr := copyMove(reservation.writer(tmp), res.Body, rec.Size, rec.SHA256)
		_ = res.Body.Close()
		if copyErr == nil {
			if _, copyErr = tmp.Seek(0, io.SeekStart); copyErr == nil {
				_, copyErr = copyMove(io.Discard, tmp, rec.Size, digest)
			}
		}
		syncErr := tmp.Sync()
		closeErr := tmp.Close()
		if syncErr != nil || closeErr != nil {
			s.local.RemoveTempFile(tmpPath)
			return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.write_failed", "Move write failed"}
		}
		if copyErr != nil {
			s.local.RemoveTempFile(tmpPath)
			if errors.Is(copyErr, context.Canceled) {
				return db.FileRecord{}, &apiStatusErr{http.StatusRequestTimeout, "storage.cancelled", "Operation cancelled"}
			}
			return db.FileRecord{}, &apiStatusErr{http.StatusBadGateway, "storage.integrity_failed", "Integrity verification failed during move"}
		}
		rel, meta, err := s.local.CommitTempFile(tmpPath, newBucket, newFilename)
		if err != nil {
			s.local.RemoveTempFile(tmpPath)
			return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.commit_failed", "Failed committing local file"}
		}
		newPath = rel
		newETag = meta.ETag
	} else {
		obj := s.getObject()
		if obj == nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled"}
		}
		res, err := s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
		if err != nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusNotFound, "storage.source_missing", "Source local file missing"}
		}
		digest, verifyErr := copyMove(io.Discard, res.Body, rec.Size, rec.SHA256)
		if verifyErr == nil {
			_, verifyErr = res.ReadSeeker.Seek(0, io.SeekStart)
		}
		if verifyErr != nil {
			res.Body.Close()
			return db.FileRecord{}, &apiStatusErr{http.StatusBadGateway, "storage.integrity_failed", "Source integrity verification failed"}
		}
		meta, err := obj.Put(ctx, newBucket, newFilename, res.ReadSeeker, rec.Size, rec.MIMEType)
		_ = res.Body.Close()
		if err != nil {
			return db.FileRecord{}, &apiStatusErr{http.StatusBadGateway, "storage.put_failed", "Failed uploading to object storage"}
		}
		check, verifyErr := obj.Get(ctx, newBucket, newFilename, storage.GetOptions{})
		if verifyErr == nil {
			_, verifyErr = copyMove(io.Discard, check.Body, rec.Size, digest)
			_ = check.Body.Close()
		}
		if verifyErr != nil {
			s.compensate(db.FileRecord{StorageType: target, Bucket: newBucket, Filename: newFilename, Size: rec.Size}, finalizeInput{})
			return db.FileRecord{}, &apiStatusErr{http.StatusBadGateway, "storage.integrity_failed", "Object storage integrity verification failed"}
		}
		newPath = newBucket + "/" + newFilename
		newETag = meta.ETag
	}

	next := rec
	next.StorageType = target
	next.StoragePath = newPath
	next.Bucket = newBucket
	next.Filename = newFilename
	next.ETag = newETag
	unused, err := s.db.MoveFile(ctx, rec, next)
	if err != nil {
		s.compensate(next, finalizeInput{})
		return db.FileRecord{}, &apiStatusErr{http.StatusInternalServerError, "storage.metadata_failed", "Failed updating metadata"}
	}
	s.metaCache.Invalidate(rec.ID)
	if unused {
		if err := cleaner.DeletePhysical(ctx, s.db, s.local, s.getObject(), rec); err != nil {
			s.logger.Warn("move cleanup pending", "error", err)
		}
	}
	return next, nil
}

// --- Bounded Bulk Move Queue ---

type moveJobItem struct {
	FileID   string `json:"file_id"`
	Status   string `json:"status"` // pending, running, completed, failed, cancelled
	Error    string `json:"error,omitempty"`
	Code     string `json:"code,omitempty"`
	Filename string `json:"filename,omitempty"`
}

type moveJobState struct {
	ID         string        `json:"id"`
	OwnerID    string        `json:"-"`
	Target     string        `json:"target"`
	Status     string        `json:"status"` // running, completed, cancelled
	Total      int           `json:"total"`
	Completed  int           `json:"completed"`
	Pending    int           `json:"pending"`
	Failed     int           `json:"failed"`
	Cancelled  int           `json:"cancelled"`
	Items      []moveJobItem `json:"items"`
	CreatedAt  time.Time     `json:"created_at"`
	FinishedAt *time.Time    `json:"finished_at,omitempty"`
	cancelFn   context.CancelFunc
}

type moveJobManager struct {
	mu   sync.Mutex
	seq  atomic.Uint64
	jobs map[string]*moveJobState // ownerID -> latest job
}

func newMoveJobManager() *moveJobManager {
	return &moveJobManager{jobs: make(map[string]*moveJobState)}
}

func snapshotMoveJob(j *moveJobState) *moveJobState {
	if j == nil {
		return nil
	}
	items := make([]moveJobItem, len(j.Items))
	copy(items, j.Items)
	cp := *j
	cp.Items = items
	cp.cancelFn = nil
	return &cp
}

func recountMoveJob(j *moveJobState) {
	j.Completed, j.Pending, j.Failed, j.Cancelled = 0, 0, 0, 0
	for _, it := range j.Items {
		switch it.Status {
		case "completed":
			j.Completed++
		case "pending", "running":
			j.Pending++
		case "failed":
			j.Failed++
		case "cancelled":
			j.Cancelled++
		}
	}
}

func (s *Server) startMoveJob(ownerID, target string, fileIDs []string) (*moveJobState, *apiStatusErr) {
	if len(fileIDs) == 0 {
		return nil, &apiStatusErr{http.StatusBadRequest, "storage.empty_selection", "No files selected"}
	}
	if len(fileIDs) > maxBulkMoveFiles {
		return nil, &apiStatusErr{http.StatusBadRequest, "storage.too_many_files", fmt.Sprintf("Maximum %d files per move batch", maxBulkMoveFiles)}
	}
	seen := make(map[string]struct{}, len(fileIDs))
	items := make([]moveJobItem, 0, len(fileIDs))
	for _, id := range fileIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		items = append(items, moveJobItem{FileID: id, Status: "pending"})
	}
	if len(items) == 0 {
		return nil, &apiStatusErr{http.StatusBadRequest, "storage.empty_selection", "No files selected"}
	}

	s.moveJobs.mu.Lock()
	if cur := s.moveJobs.jobs[ownerID]; cur != nil && cur.Status == "running" {
		s.moveJobs.mu.Unlock()
		return nil, &apiStatusErr{http.StatusConflict, "storage.job_running", "A storage move job is already running"}
	}
	jobCtx, cancel := context.WithCancel(s.background)
	job := &moveJobState{
		ID:        fmt.Sprintf("mv-%d-%d", time.Now().Unix(), s.moveJobs.seq.Add(1)),
		OwnerID:   ownerID,
		Target:    target,
		Status:    "running",
		Total:     len(items),
		Pending:   len(items),
		Items:     items,
		CreatedAt: time.Now().UTC(),
		cancelFn:  cancel,
	}
	s.moveJobs.jobs[ownerID] = job
	snap := snapshotMoveJob(job)
	s.moveJobs.mu.Unlock()

	go s.runMoveJob(jobCtx, job)
	return snap, nil
}

func (s *Server) runMoveJob(ctx context.Context, job *moveJobState) {
	defer func() {
		s.moveJobs.mu.Lock()
		now := time.Now().UTC()
		job.FinishedAt = &now
		if job.Status == "running" {
			job.Status = "completed"
		}
		recountMoveJob(job)
		if job.cancelFn != nil {
			job.cancelFn()
			job.cancelFn = nil
		}
		s.moveJobs.mu.Unlock()
	}()

	for i := range job.Items {
		s.moveJobs.mu.Lock()
		if ctx.Err() != nil {
			for k := i; k < len(job.Items); k++ {
				if job.Items[k].Status == "pending" {
					job.Items[k].Status = "cancelled"
				}
			}
			job.Status = "cancelled"
			recountMoveJob(job)
			s.moveJobs.mu.Unlock()
			return
		}
		job.Items[i].Status = "running"
		fileID := job.Items[i].FileID
		target := job.Target
		ownerID := job.OwnerID
		recountMoveJob(job)
		s.moveJobs.mu.Unlock()

		rec, moveErr := s.moveFile(ctx, ownerID, fileID, target)

		s.moveJobs.mu.Lock()
		if moveErr != nil {
			if ctx.Err() != nil || moveErr.code == "storage.cancelled" {
				job.Items[i].Status = "cancelled"
			} else {
				job.Items[i].Status = "failed"
			}
			job.Items[i].Error = moveErr.msg
			job.Items[i].Code = moveErr.code
		} else {
			job.Items[i].Status = "completed"
			job.Items[i].Filename = rec.OriginalName
		}
		recountMoveJob(job)
		s.moveJobs.mu.Unlock()
	}
}

// POST /api/admin/storage/moves
func (s *Server) handleAdminStartBulkMove(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		FileIDs []string `json:"file_ids"`
		Target  string   `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErrorCode(w, http.StatusBadRequest, "common.invalid_json", "Invalid request body")
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target != storage.TypeLocal && target != storage.TypeOCI {
		jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_target", "Target must be 'local' or 'oci'")
		return
	}
	if target == storage.TypeOCI && s.getObject() == nil {
		jsonErrorCode(w, http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled")
		return
	}
	snap, err := s.startMoveJob(u.ID, target, req.FileIDs)
	if err != nil {
		jsonErrorCode(w, err.status, err.code, err.msg)
		return
	}
	jsonReply(w, http.StatusAccepted, snap)
}

// GET /api/admin/storage/moves
func (s *Server) handleAdminGetMoveJob(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	s.moveJobs.mu.Lock()
	snap := snapshotMoveJob(s.moveJobs.jobs[u.ID])
	s.moveJobs.mu.Unlock()
	jsonReply(w, http.StatusOK, map[string]any{"job": snap})
}

// POST /api/admin/storage/moves/{id}/cancel
func (s *Server) handleAdminCancelMoveJob(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	id := r.PathValue("id")
	s.moveJobs.mu.Lock()
	j := s.moveJobs.jobs[u.ID]
	if j == nil || j.ID != id {
		s.moveJobs.mu.Unlock()
		jsonErrorCode(w, http.StatusNotFound, "storage.job_not_found", "Move job not found")
		return
	}
	if j.cancelFn != nil {
		j.cancelFn()
	}
	j.Status = "cancelled"
	snap := snapshotMoveJob(j)
	s.moveJobs.mu.Unlock()
	jsonReply(w, http.StatusOK, snap)
}

// POST /api/admin/storage/moves/{id}/retry
func (s *Server) handleAdminRetryMoveJob(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	id := r.PathValue("id")
	s.moveJobs.mu.Lock()
	j := s.moveJobs.jobs[u.ID]
	if j == nil || j.ID != id {
		s.moveJobs.mu.Unlock()
		jsonErrorCode(w, http.StatusNotFound, "storage.job_not_found", "Move job not found")
		return
	}
	if j.Status == "running" {
		s.moveJobs.mu.Unlock()
		jsonErrorCode(w, http.StatusConflict, "storage.job_running", "Move job is still running")
		return
	}
	target := j.Target
	var retryIDs []string
	for _, it := range j.Items {
		if it.Status == "failed" || it.Status == "cancelled" {
			retryIDs = append(retryIDs, it.FileID)
		}
	}
	s.moveJobs.mu.Unlock()
	snap, err := s.startMoveJob(u.ID, target, retryIDs)
	if err != nil {
		jsonErrorCode(w, err.status, err.code, err.msg)
		return
	}
	jsonReply(w, http.StatusAccepted, snap)
}

// --- Manual Streaming SHA-256 Integrity Check ---

type integrityItem struct {
	FileID   string `json:"file_id"`
	Filename string `json:"filename,omitempty"`
	Status   string `json:"status"` // pending, running, ok, mismatch, missing, skipped_no_hash, error
	Error    string `json:"error,omitempty"`
}

type integrityJobState struct {
	ID         string          `json:"id"`
	OwnerID    string          `json:"-"`
	Status     string          `json:"status"` // running, completed, cancelled
	Total      int             `json:"total"`
	Checked    int             `json:"checked"`
	OKCount    int             `json:"ok_count"`
	Mismatch   int             `json:"mismatch_count"`
	Missing    int             `json:"missing_count"`
	ErrorCount int             `json:"error_count"`
	Items      []integrityItem `json:"items"`
	CreatedAt  time.Time       `json:"created_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	cancelFn   context.CancelFunc
}

type integrityManager struct {
	mu   sync.Mutex
	seq  atomic.Uint64
	jobs map[string]*integrityJobState
}

func newIntegrityManager() *integrityManager {
	return &integrityManager{jobs: make(map[string]*integrityJobState)}
}

func snapshotIntegrityJob(j *integrityJobState) *integrityJobState {
	if j == nil {
		return nil
	}
	items := make([]integrityItem, len(j.Items))
	copy(items, j.Items)
	cp := *j
	cp.Items = items
	cp.cancelFn = nil
	return &cp
}

// POST /api/admin/storage/integrity
func (s *Server) handleAdminStartIntegrity(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		FileIDs []string `json:"file_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErrorCode(w, http.StatusBadRequest, "common.invalid_json", "Invalid request body")
		return
	}
	if len(req.FileIDs) == 0 || len(req.FileIDs) > maxIntegrityFiles {
		jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_selection", fmt.Sprintf("Select between 1 and %d files", maxIntegrityFiles))
		return
	}
	seen := make(map[string]struct{}, len(req.FileIDs))
	items := make([]integrityItem, 0, len(req.FileIDs))
	for _, id := range req.FileIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		items = append(items, integrityItem{FileID: id, Status: "pending"})
	}
	if len(items) == 0 {
		jsonErrorCode(w, http.StatusBadRequest, "storage.empty_selection", "No files selected")
		return
	}

	s.integrityJobs.mu.Lock()
	if cur := s.integrityJobs.jobs[u.ID]; cur != nil && cur.Status == "running" {
		s.integrityJobs.mu.Unlock()
		jsonErrorCode(w, http.StatusConflict, "storage.integrity_running", "An integrity check is already running")
		return
	}
	jobCtx, cancel := context.WithCancel(s.background)
	job := &integrityJobState{
		ID:        fmt.Sprintf("chk-%d-%d", time.Now().Unix(), s.integrityJobs.seq.Add(1)),
		OwnerID:   u.ID,
		Status:    "running",
		Total:     len(items),
		Items:     items,
		CreatedAt: time.Now().UTC(),
		cancelFn:  cancel,
	}
	s.integrityJobs.jobs[u.ID] = job
	snap := snapshotIntegrityJob(job)
	s.integrityJobs.mu.Unlock()

	go s.runIntegrityJob(jobCtx, job)
	jsonReply(w, http.StatusAccepted, snap)
}

func (s *Server) runIntegrityJob(ctx context.Context, job *integrityJobState) {
	defer func() {
		s.integrityJobs.mu.Lock()
		now := time.Now().UTC()
		job.FinishedAt = &now
		if job.Status == "running" {
			job.Status = "completed"
		}
		if job.cancelFn != nil {
			job.cancelFn()
			job.cancelFn = nil
		}
		s.integrityJobs.mu.Unlock()
	}()

	for i := range job.Items {
		if ctx.Err() != nil {
			s.integrityJobs.mu.Lock()
			job.Status = "cancelled"
			s.integrityJobs.mu.Unlock()
			return
		}
		s.integrityJobs.mu.Lock()
		job.Items[i].Status = "running"
		fid := job.Items[i].FileID
		ownerID := job.OwnerID
		s.integrityJobs.mu.Unlock()

		status, name, errMsg := s.checkFileIntegrity(ctx, ownerID, fid)

		s.integrityJobs.mu.Lock()
		job.Items[i].Status = status
		job.Items[i].Filename = name
		job.Items[i].Error = errMsg
		job.Checked++
		switch status {
		case "ok":
			job.OKCount++
		case "mismatch":
			job.Mismatch++
		case "missing":
			job.Missing++
		case "error":
			job.ErrorCount++
		}
		s.integrityJobs.mu.Unlock()
	}
}

func (s *Server) checkFileIntegrity(ctx context.Context, ownerID, fileID string) (status, name, errMsg string) {
	rec, err := s.db.GetByID(ctx, fileID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "missing", "", "File record not found"
		}
		return "error", "", "Database error"
	}
	if normalizeOwnerID(rec.OwnerID) != ownerID {
		return "missing", "", "File not found"
	}
	name = rec.OriginalName
	if rec.SHA256 == "" {
		return "skipped_no_hash", name, ""
	}
	var res *storage.ObjectResult
	if rec.StorageType == storage.TypeLocal {
		res, err = s.local.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
	} else if obj := s.getObject(); obj != nil {
		res, err = obj.Get(ctx, rec.Bucket, rec.Filename, storage.GetOptions{})
	} else {
		return "error", name, "Object storage is not enabled"
	}
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return "missing", name, "Physical object missing"
		}
		return "error", name, "Failed reading object"
	}
	defer res.Body.Close()

	h := sha256.New()
	bufPtr := storage.BufferPool.Get().(*[]byte)
	n, copyErr := io.CopyBuffer(h, res.Body, *bufPtr)
	storage.BufferPool.Put(bufPtr)
	if copyErr != nil {
		if ctx.Err() != nil {
			return "error", name, "Cancelled"
		}
		return "error", name, "Read error during verification"
	}
	got := hex.EncodeToString(h.Sum(nil))
	if n != rec.Size || !strings.EqualFold(got, rec.SHA256) {
		return "mismatch", name, "SHA-256 or size mismatch"
	}
	return "ok", name, ""
}

// GET /api/admin/storage/integrity
func (s *Server) handleAdminGetIntegrity(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	s.integrityJobs.mu.Lock()
	snap := snapshotIntegrityJob(s.integrityJobs.jobs[u.ID])
	s.integrityJobs.mu.Unlock()
	jsonReply(w, http.StatusOK, map[string]any{"job": snap})
}

// POST /api/admin/storage/integrity/{id}/cancel
func (s *Server) handleAdminCancelIntegrity(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.currentUser(r)
	if !ok {
		jsonErrorCode(w, http.StatusUnauthorized, "auth.unauthorized", "Unauthorized")
		return
	}
	id := r.PathValue("id")
	s.integrityJobs.mu.Lock()
	j := s.integrityJobs.jobs[u.ID]
	if j == nil || j.ID != id {
		s.integrityJobs.mu.Unlock()
		jsonErrorCode(w, http.StatusNotFound, "storage.job_not_found", "Integrity job not found")
		return
	}
	if j.cancelFn != nil {
		j.cancelFn()
	}
	j.Status = "cancelled"
	snap := snapshotIntegrityJob(j)
	s.integrityJobs.mu.Unlock()
	jsonReply(w, http.StatusOK, snap)
}

// --- Admin Orphaned Objects (explicit scan, no auto-import, no auto-delete) ---

type orphanObject struct {
	StorageType string     `json:"storage_type"`
	Bucket      string     `json:"bucket"`
	Name        string     `json:"name"`
	Size        int64      `json:"size"`
	ModifiedAt  *time.Time `json:"modified_at,omitempty"`
}

// POST /api/admin/storage/orphans/scan
func (s *Server) handleAdminScanOrphans(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Scope string `json:"scope"` // "local" (default) or "cloud"
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErrorCode(w, http.StatusBadRequest, "common.invalid_json", "Invalid request body")
			return
		}
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = storage.TypeLocal
	}
	if scope != storage.TypeLocal && scope != "cloud" {
		jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_scope", "Scope must be 'local' or 'cloud'")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var orphans []orphanObject
	truncated := false
	buckets := []string{"screenshots", "videos", "files"}

	if scope == storage.TypeLocal {
		for _, bucket := range buckets {
			if truncated {
				break
			}
			entries, err := s.local.ReadBucket(bucket)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				name := ent.Name()
				refs, err := s.db.CountBlobRefs(ctx, storage.TypeLocal, bucket+"/"+name)
				if err != nil || refs > 0 || s.db.Pending(ctx, bucket, name) {
					continue
				}
				info, err := ent.Info()
				if err != nil {
					continue
				}
				mt := info.ModTime().UTC()
				orphans = append(orphans, orphanObject{
					StorageType: storage.TypeLocal,
					Bucket:      bucket,
					Name:        name,
					Size:        info.Size(),
					ModifiedAt:  &mt,
				})
				if len(orphans) >= maxOrphanResults {
					truncated = true
					break
				}
			}
		}
	} else {
		obj := s.getObject()
		if obj == nil {
			jsonErrorCode(w, http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled")
			return
		}
		for _, bucket := range buckets {
			if truncated {
				break
			}
			err := obj.ListPages(ctx, bucket, func(items []storage.OCIObjectInfo) error {
				for _, it := range items {
					if it.Name == "" || strings.HasPrefix(it.Name, ".backups/") || strings.HasPrefix(it.Name, "thumbs/") {
						continue
					}
					refs, err := s.db.CountBlobRefs(ctx, storage.TypeOCI, bucket+"/"+it.Name)
					if err != nil || refs > 0 || s.db.Pending(ctx, bucket, it.Name) {
						continue
					}
					var mt *time.Time
					if !it.LastModified.IsZero() {
						t := it.LastModified.UTC()
						mt = &t
					}
					orphans = append(orphans, orphanObject{
						StorageType: storage.TypeOCI,
						Bucket:      bucket,
						Name:        it.Name,
						Size:        it.Size,
						ModifiedAt:  mt,
					})
					if len(orphans) >= maxOrphanResults {
						truncated = true
						return errors.New("orphan_limit")
					}
				}
				return nil
			})
			if err != nil && !truncated {
				s.logger.Warn("orphan cloud scan bucket error", "bucket", bucket, "error", err)
			}
		}
	}

	if orphans == nil {
		orphans = []orphanObject{}
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"scope":     scope,
		"orphans":   orphans,
		"truncated": truncated,
	})
}

// DELETE /api/admin/storage/orphans — Explicitly delete one confirmed orphan after re-checking refs.
func (s *Server) handleAdminDeleteOrphan(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		StorageType string `json:"storage_type"`
		Bucket      string `json:"bucket"`
		Name        string `json:"name"`
		Confirm     bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErrorCode(w, http.StatusBadRequest, "common.invalid_json", "Invalid request body")
		return
	}
	if !req.Confirm {
		jsonErrorCode(w, http.StatusBadRequest, "storage.confirm_required", "Explicit confirmation required")
		return
	}
	st := strings.ToLower(strings.TrimSpace(req.StorageType))
	if st != storage.TypeLocal && st != storage.TypeOCI {
		jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_target", "Invalid storage type")
		return
	}
	if !storage.IsValidBucket(req.Bucket) || req.Name == "" || strings.Contains(req.Name, "/") || strings.Contains(req.Name, "\\") || strings.Contains(req.Name, "..") {
		jsonErrorCode(w, http.StatusBadRequest, "storage.invalid_object", "Invalid bucket or object name")
		return
	}

	defer s.db.BeginObject()()
	defer s.db.LockTarget(req.Name)()

	refs, err := s.db.CountBlobRefs(r.Context(), st, req.Bucket+"/"+req.Name)
	if err != nil {
		jsonErrorCode(w, http.StatusInternalServerError, "common.db_error", "Failed checking references")
		return
	}
	if refs > 0 {
		jsonErrorCode(w, http.StatusConflict, "storage.object_referenced", "Object is referenced by active files")
		return
	}
	if s.db.Pending(r.Context(), req.Bucket, req.Name) {
		jsonErrorCode(w, http.StatusConflict, "storage.pending_delete", "Object already pending deletion")
		return
	}

	if st == storage.TypeLocal {
		if err := s.local.Delete(r.Context(), req.Bucket, req.Name); err != nil && !errors.Is(err, storage.ErrNotFound) {
			jsonErrorCode(w, http.StatusInternalServerError, "storage.delete_failed", "Failed deleting local object")
			return
		}
	} else {
		obj := s.getObject()
		if obj == nil {
			jsonErrorCode(w, http.StatusBadRequest, "storage.object_disabled", "Object storage is not enabled")
			return
		}
		if err := obj.Delete(r.Context(), req.Bucket, req.Name); err != nil && !errors.Is(err, storage.ErrNotFound) {
			jsonErrorCode(w, http.StatusBadGateway, "storage.delete_failed", "Failed deleting cloud object")
			return
		}
	}
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "bucket": req.Bucket, "name": req.Name})
}
