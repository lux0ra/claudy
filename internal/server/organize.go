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
	q := r.URL.Query()
	parentID := strings.TrimSpace(q.Get("parent_id"))
	trashed := q.Get("trashed") == "1" || q.Get("trashed") == "true"
	all := q.Get("all") == "1" || q.Get("all") == "true"

	folders, err := s.db.ListFolders(r.Context(), parentID, trashed, all)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list folders")
		return
	}
	var breadcrumbs []db.FolderRecord
	if parentID != "" && !trashed {
		breadcrumbs, _ = s.db.GetFolderBreadcrumbs(r.Context(), parentID)
	}
	if breadcrumbs == nil {
		breadcrumbs = []db.FolderRecord{}
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"folders":     folders,
		"breadcrumbs": breadcrumbs,
	})
}

func (s *Server) handleAdminCreateFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	folder, err := s.db.CreateFolder(r.Context(), body.Name, body.ParentID)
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
	jsonReply(w, http.StatusCreated, folder)
}

func (s *Server) handleAdminUpdateFolder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Name       *string `json:"name"`
		ParentID   *string `json:"parent_id"`
		Visibility *string `json:"visibility"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	var folder db.FolderRecord
	var err error
	if body.Name != nil {
		folder, err = s.db.RenameFolder(r.Context(), id, *body.Name)
		if err != nil {
			if errors.Is(err, db.ErrInvalidName) {
				jsonError(w, http.StatusBadRequest, err.Error())
			} else if errors.Is(err, db.ErrFolderNotFound) {
				jsonError(w, http.StatusNotFound, "Folder not found")
			} else {
				jsonError(w, http.StatusInternalServerError, "Failed to rename folder")
			}
			return
		}
	}
	if body.ParentID != nil {
		folder, err = s.db.MoveFolder(r.Context(), id, *body.ParentID)
		if err != nil {
			if errors.Is(err, db.ErrFolderCycle) {
				jsonError(w, http.StatusBadRequest, err.Error())
			} else if errors.Is(err, db.ErrFolderNotFound) {
				jsonError(w, http.StatusNotFound, "Target folder not found")
			} else {
				jsonError(w, http.StatusInternalServerError, "Failed to move folder")
			}
			return
		}
		s.metaCache.Clear()
	}
	if body.Visibility != nil {
		folder, err = s.db.SetFolderVisibility(r.Context(), id, *body.Visibility)
		if err != nil {
			if errors.Is(err, db.ErrInvalidVisibility) {
				jsonError(w, http.StatusBadRequest, err.Error())
			} else if errors.Is(err, db.ErrFolderNotFound) {
				jsonError(w, http.StatusNotFound, "Folder not found")
			} else {
				jsonError(w, http.StatusInternalServerError, "Failed to update folder visibility")
			}
			return
		}
		s.metaCache.Clear()
	}
	if body.Name == nil && body.ParentID == nil && body.Visibility == nil {
		folder, err = s.db.GetActiveFolder(r.Context(), id)
		if err != nil {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
	}
	jsonReply(w, http.StatusOK, folder)
}

func (s *Server) handleAdminDeleteFolder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"

	folder, err := s.db.GetFolder(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrFolderNotFound) {
			jsonError(w, http.StatusNotFound, "Folder not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Database error")
		return
	}

	ts := s.db.GetTrashSettings(r.Context())
	if !permanent && ts.Enabled && folder.DeletedAt == nil {
		purgeAt := time.Now().UTC().Add(time.Duration(ts.RetentionDays) * 24 * time.Hour)
		trashedFileIDs, err := s.db.TrashFolder(r.Context(), id, purgeAt)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to move folder to trash")
			return
		}
		for _, fid := range trashedFileIDs {
			s.metaCache.Invalidate(fid)
		}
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
		jsonError(w, http.StatusInternalServerError, "Failed to inspect folder contents")
		return
	}
	recs, err := s.db.GetByIDs(r.Context(), fileIDs)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to load folder files")
		return
	}
	for _, rec := range recs {
		if err := s.deleteFileRecordAndBlob(r, rec); err != nil {
			s.logger.Error("permanent folder file delete failed", "id", rec.ID, "error", err)
			jsonError(w, http.StatusBadGateway, "Failed to permanently delete folder contents")
			return
		}
	}
	if err := s.db.DeleteFoldersByIDs(r.Context(), folderIDs); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to delete folder")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"deleted":       true,
		"id":            id,
		"deleted_files": len(recs),
	})
}

func (s *Server) handleAdminRestoreFolder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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
	jsonReply(w, http.StatusOK, map[string]any{
		"restored":       true,
		"id":             id,
		"restored_files": len(fileIDs),
	})
}

// --- Tags ---

func (s *Server) handleAdminListTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.db.ListTags(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list tags")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleAdminCreateTag(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	tag, err := s.db.CreateTag(r.Context(), body.Name, body.Color)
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
	jsonReply(w, http.StatusCreated, tag)
}

func (s *Server) handleAdminUpdateTag(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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
	jsonReply(w, http.StatusOK, tag)
}

func (s *Server) handleAdminDeleteTag(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.db.DeleteTag(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			jsonError(w, http.StatusNotFound, "Tag not found")
			return
		}
		jsonError(w, http.StatusInternalServerError, "Failed to delete tag")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// --- Trash ---

func (s *Server) handleAdminGetTrashSettings(w http.ResponseWriter, r *http.Request) {
	jsonReply(w, http.StatusOK, s.db.GetTrashSettings(r.Context()))
}

func (s *Server) handleAdminUpdateTrashSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       *bool `json:"enabled"`
		RetentionDays *int  `json:"retention_days"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := s.db.SaveTrashSettings(r.Context(), body.Enabled, body.RetentionDays); err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to save trash settings")
		return
	}
	jsonReply(w, http.StatusOK, s.db.GetTrashSettings(r.Context()))
}

func (s *Server) handleAdminRestoreFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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
	jsonReply(w, http.StatusOK, dto)
}

func (s *Server) handleAdminEmptyTrash(w http.ResponseWriter, r *http.Request) {
	ids, err := s.db.ListAllTrashedFileIDs(r.Context())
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
			if rec.DeletedAt == nil {
				continue
			}
			if err := s.deleteFileRecordAndBlob(r, rec); err == nil {
				purged++
			}
		}
	}
	_ = s.db.DeleteAllTrashedFolders(r.Context())
	jsonReply(w, http.StatusOK, map[string]any{"purged": purged})
}
