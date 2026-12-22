package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"macshot-go/internal/db"
)

// --- Folders ---

func (s *Server) handleAdminListFolders(w http.ResponseWriter, r *http.Request) {
	_, u, _, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	parentID := strings.TrimSpace(q.Get("parent_id"))
	trashed := q.Get("trashed") == "1" || q.Get("trashed") == "true"
	all := q.Get("all") == "1" || q.Get("all") == "true"

	ownerFilter := u.ID
	var sharedPerm string
	if parentID != "" && !trashed {
		f, perm, can := s.canAccessFolder(r.Context(), u.ID, parentID, false)
		if !can {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		if perm != "owner" {
			ownerFilter = normalizeOwnerID(f.OwnerID)
			sharedPerm = perm
		}
	}

	folders, err := s.db.ListFoldersForOwner(r.Context(), ownerFilter, parentID, trashed, all)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list folders")
		return
	}
	var breadcrumbs []db.FolderRecord
	if parentID != "" && !trashed {
		breadcrumbs, _ = s.db.GetFolderBreadcrumbs(r.Context(), parentID)
		// For shared folders, slice breadcrumbs from the first shared ancestor in a single query (O(1) instead of O(depth^2)).
		if sharedPerm != "" && len(breadcrumbs) > 0 {
			sharedList, _ := s.db.ListSharedFoldersForUser(r.Context(), u.ID)
			sharedSet := make(map[string]struct{}, len(sharedList))
			for _, sf := range sharedList {
				sharedSet[sf.FolderID] = struct{}{}
			}
			startIdx := len(breadcrumbs) - 1
			for i, bc := range breadcrumbs {
				if _, ok := sharedSet[bc.ID]; ok {
					startIdx = i
					break
				}
			}
			breadcrumbs = breadcrumbs[startIdx:]
		}
	}
	if breadcrumbs == nil {
		breadcrumbs = []db.FolderRecord{}
	}
	resp := map[string]any{
		"folders":     folders,
		"breadcrumbs": breadcrumbs,
	}
	if sharedPerm != "" {
		resp["shared_permission"] = sharedPerm
	}
	jsonReply(w, http.StatusOK, resp)
}

func (s *Server) handleAdminCreateFolder(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	var body struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ownerID := u.ID
	if parentID := strings.TrimSpace(body.ParentID); parentID != "" {
		parent, _, can := s.canAccessFolder(r.Context(), u.ID, parentID, true)
		if !can || parent.DeletedAt != nil {
			jsonError(w, http.StatusNotFound, "Parent folder not found")
			return
		}
		ownerID = normalizeOwnerID(parent.OwnerID)
	}
	folder, err := s.db.CreateFolderForOwner(r.Context(), ownerID, body.Name, body.ParentID)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidName):
			jsonError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrFolderNotFound):
			jsonError(w, http.StatusNotFound, "Parent folder not found")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to create folder")
		}
		return
	}
	s.logManagedAction(r.Context(), actor, u, managed, "create_folder", "folder", folder.ID, "ok")
	jsonReply(w, http.StatusCreated, folder)
}

func (s *Server) handleAdminUpdateFolder(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	curFolder, perm, can := s.canAccessFolder(r.Context(), u.ID, id, true)
	if !can || curFolder.DeletedAt != nil {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	var body struct {
		Name       *string `json:"name"`
		ParentID   *string `json:"parent_id"`
		Visibility *string `json:"visibility"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	// Only the folder owner may change visibility or move to a different parent.
	if perm != "owner" && (body.Visibility != nil || body.ParentID != nil) {
		jsonError(w, http.StatusForbidden, "Only the folder owner can move or change visibility")
		return
	}
	if body.ParentID != nil && strings.TrimSpace(*body.ParentID) != "" {
		dest, err := s.db.GetActiveFolder(r.Context(), strings.TrimSpace(*body.ParentID))
		if err != nil || normalizeOwnerID(dest.OwnerID) != u.ID {
			jsonError(w, http.StatusNotFound, "Destination folder not found")
			return
		}
	}

	if body.Name == nil && body.ParentID == nil && body.Visibility == nil {
		folder, err := s.db.GetActiveFolder(r.Context(), id)
		if err != nil {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		jsonReply(w, http.StatusOK, folder)
		return
	}
	folder, err := s.db.UpdateFolder(r.Context(), id, body.Name, body.ParentID, body.Visibility)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidName), errors.Is(err, db.ErrFolderCycle), errors.Is(err, db.ErrInvalidVisibility):
			jsonError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrFolderNotFound):
			jsonError(w, http.StatusNotFound, "Folder not found")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to update folder")
		}
		return
	}
	if body.ParentID != nil || body.Visibility != nil {
		s.metaCache.Clear()
	}
	s.logManagedAction(r.Context(), actor, u, managed, "update_folder", "folder", folder.ID, "ok")
	jsonReply(w, http.StatusOK, folder)
}

func (s *Server) handleAdminDeleteFolder(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true" || mode == "permanent"

	folder, err := s.db.GetFolder(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrFolderNotFound) {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}
	if normalizeOwnerID(folder.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}

	ts := s.effectiveTrashSettings(r.Context(), u.ID)
	if mode == "trash" && !ts.Enabled {
		s.logManagedAction(r.Context(), actor, u, managed, "trash_folder", "folder", id, "rejected")
		jsonError(w, http.StatusConflict, "Trash is disabled; confirm permanent deletion instead")
		return
	}
	if !permanent && ts.Enabled {
		if folder.DeletedAt != nil {
			// Idempotent: already in Trash, never fall through to permanent subtree deletion.
			jsonReply(w, http.StatusOK, map[string]any{
				"trashed":       true,
				"id":            id,
				"trashed_files": 0,
			})
			return
		}
		purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
		trashedFileIDs, err := s.db.TrashFolder(r.Context(), id, purgeAt)
		if err != nil {
			s.logManagedAction(r.Context(), actor, u, managed, "trash_folder", "folder", id, "error")
			jsonError(w, http.StatusInternalServerError, "Failed to move folder to trash")
			return
		}
		for _, fid := range trashedFileIDs {
			s.metaCache.Invalidate(fid)
		}
		s.logManagedAction(r.Context(), actor, u, managed, "trash_folder", "folder", id, "ok")
		jsonReply(w, http.StatusOK, map[string]any{
			"trashed":       true,
			"id":            id,
			"trashed_files": len(trashedFileIDs),
		})
		return
	}

	// Permanent deletion: delete all files inside subtree safely (respecting blob refs), then delete folders.
	folderIDs, fileIDs, err := s.db.ListFolderSubtreeFileIDs(r.Context(), id)
	if err != nil {
		s.logManagedAction(r.Context(), actor, u, managed, "delete_folder_permanent", "folder", id, "error")
		jsonError(w, http.StatusInternalServerError, "Failed to inspect folder contents")
		return
	}
	recs, err := s.db.GetByIDs(r.Context(), fileIDs)
	if err != nil {
		s.logManagedAction(r.Context(), actor, u, managed, "delete_folder_permanent", "folder", id, "error")
		jsonError(w, http.StatusInternalServerError, "Failed to load folder files")
		return
	}
	type deleteResult struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	results := make([]deleteResult, 0, len(recs))
	deletedCount := 0
	pendingCount := 0
	failedCount := 0
	for _, rec := range recs {
		metaDeleted, pendingCleanup, delErr := s.deleteFileRecordAndBlob(r, rec)
		if !metaDeleted {
			failedCount++
			results = append(results, deleteResult{ID: rec.ID, Status: "failed"})
			s.logger.Error("permanent folder file metadata delete failed", "id", rec.ID, "error", delErr)
			continue
		}
		deletedCount++
		if pendingCleanup {
			pendingCount++
			results = append(results, deleteResult{ID: rec.ID, Status: "pending_cleanup"})
			s.logger.Warn("permanent folder file physical cleanup pending", "id", rec.ID, "error", delErr)
		} else {
			results = append(results, deleteResult{ID: rec.ID, Status: "deleted"})
		}
	}
	if failedCount > 0 {
		s.logManagedAction(r.Context(), actor, u, managed, "delete_folder_permanent", "folder", id, "partial")
		jsonReply(w, http.StatusConflict, map[string]any{
			"error":                 "Some files could not be removed; folder retained",
			"deleted":               false,
			"id":                    id,
			"deleted_files":         deletedCount,
			"pending_cleanup_files": pendingCount,
			"failed_files":          failedCount,
			"results":               results,
		})
		return
	}
	if err := s.db.DeleteFoldersByIDs(r.Context(), folderIDs); err != nil {
		s.logManagedAction(r.Context(), actor, u, managed, "delete_folder_permanent", "folder", id, "error")
		jsonError(w, http.StatusInternalServerError, "Failed to delete folder")
		return
	}
	status := "deleted"
	auditResult := "ok"
	if pendingCount > 0 {
		status = "pending_cleanup"
		auditResult = "partial"
	}
	s.logManagedAction(r.Context(), actor, u, managed, "delete_folder_permanent", "folder", id, auditResult)
	jsonReply(w, http.StatusOK, map[string]any{
		"deleted":               true,
		"status":                status,
		"pending_cleanup":       pendingCount > 0,
		"id":                    id,
		"deleted_files":         deletedCount,
		"pending_cleanup_files": pendingCount,
		"results":               results,
	})
}

func (s *Server) handleAdminRestoreFolder(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	folder, err := s.db.GetFolder(r.Context(), id)
	if err != nil || normalizeOwnerID(folder.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Folder not found")
		return
	}
	fileIDs, err := s.db.RestoreFolder(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrFolderNotFound) {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to restore folder")
		return
	}
	for _, fid := range fileIDs {
		s.metaCache.Invalidate(fid)
	}
	s.logManagedAction(r.Context(), actor, u, managed, "restore_folder", "folder", id, "ok")
	jsonReply(w, http.StatusOK, map[string]any{
		"restored":       true,
		"id":             id,
		"restored_files": len(fileIDs),
	})
}

// --- Tags ---

func (s *Server) handleAdminListTags(w http.ResponseWriter, r *http.Request) {
	_, u, _, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	tags, err := s.db.ListTagsForOwner(r.Context(), u.ID, r.URL.Query().Get("q"))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list tags")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleAdminCreateTag(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	tag, err := s.db.CreateTagForOwner(r.Context(), u.ID, body.Name, body.Color)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidName), errors.Is(err, db.ErrInvalidColor):
			jsonError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrTagExists):
			jsonError(w, http.StatusConflict, err.Error())
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to create tag")
		}
		return
	}
	s.logManagedAction(r.Context(), actor, u, managed, "create_tag", "tag", tag.ID, "ok")
	jsonReply(w, http.StatusCreated, tag)
}

func (s *Server) handleAdminUpdateTag(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	existing, err := s.db.GetTag(r.Context(), id)
	if err != nil || normalizeOwnerID(existing.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Tag not found")
		return
	}
	var body struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	tag, err := s.db.UpdateTag(r.Context(), id, body.Name, body.Color)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrInvalidName), errors.Is(err, db.ErrInvalidColor):
			jsonError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, db.ErrTagExists):
			jsonError(w, http.StatusConflict, err.Error())
		case errors.Is(err, db.ErrNotFound):
			jsonError(w, http.StatusNotFound, "Tag not found")
		default:
			jsonError(w, http.StatusInternalServerError, "Failed to update tag")
		}
		return
	}
	s.logManagedAction(r.Context(), actor, u, managed, "update_tag", "tag", tag.ID, "ok")
	jsonReply(w, http.StatusOK, tag)
}

func (s *Server) handleAdminDeleteTag(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	existing, err := s.db.GetTag(r.Context(), id)
	if err != nil || normalizeOwnerID(existing.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "Tag not found")
		return
	}
	if err := s.db.DeleteTag(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Tag not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to delete tag")
		return
	}
	s.logManagedAction(r.Context(), actor, u, managed, "delete_tag", "tag", id, "ok")
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// --- Trash ---

func (s *Server) handleAdminGetTrashSettings(w http.ResponseWriter, r *http.Request) {
	jsonReply(w, http.StatusOK, s.db.GetTrashSettings(r.Context()))
}

func (s *Server) handleAdminUpdateTrashSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled          *bool `json:"enabled"`
		RetentionDays    *int  `json:"retention_days"`
		MaxRetentionDays *int  `json:"max_retention_days"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := s.db.SaveTrashPolicy(r.Context(), body.Enabled, body.RetentionDays, body.MaxRetentionDays); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to save trash settings")
		return
	}
	jsonReply(w, http.StatusOK, s.db.GetTrashSettings(r.Context()))
}

func (s *Server) handleAdminRestoreFile(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	existing, err := s.db.GetByID(r.Context(), id)
	if err != nil || normalizeOwnerID(existing.OwnerID) != u.ID {
		jsonError(w, http.StatusNotFound, "File not found in trash")
		return
	}
	n, err := s.db.RestoreFiles(r.Context(), []string{id})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to restore file")
		return
	}
	if n == 0 {
		jsonError(w, http.StatusNotFound, "File not found in trash")
		return
	}
	s.metaCache.Invalidate(id)
	rec, err := s.db.GetByID(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to reload file")
		return
	}
	dto := s.toDTO(rec)
	if tagsByFile, err := s.db.GetTagsForFiles(r.Context(), []string{id}); err == nil {
		dto.Tags = tagsByFile[id]
	}
	s.logManagedAction(r.Context(), actor, u, managed, "restore_file", "file", id, "ok")
	jsonReply(w, http.StatusOK, dto)
}

func (s *Server) handleAdminEmptyTrash(w http.ResponseWriter, r *http.Request) {
	actor, u, managed, ok := s.resolveFileOwner(w, r)
	if !ok {
		return
	}
	ids, err := s.db.ListTrashedFileIDsByOwner(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list trashed files")
		return
	}
	purged := 0
	for i := 0; i < len(ids); i += 100 {
		end := min(i+100, len(ids))
		recs, err := s.db.GetByIDs(r.Context(), ids[i:end])
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to load trashed files")
			return
		}
		for _, rec := range recs {
			if rec.DeletedAt == nil || normalizeOwnerID(rec.OwnerID) != u.ID {
				continue
			}
			if metaDeleted, _, _ := s.deleteFileRecordAndBlob(r, rec); metaDeleted {
				purged++
			}
		}
	}
	_ = s.db.DeleteTrashedFoldersByOwner(r.Context(), u.ID)
	s.logManagedAction(r.Context(), actor, u, managed, "empty_trash", "trash", u.ID, "ok")
	jsonReply(w, http.StatusOK, map[string]any{"purged": purged})
}
