package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"macshot-go/internal/config"
	"macshot-go/internal/updater"
)

// GET /api/ready — Readiness probe verifying SQLite queryability, local storage accessibility,
// and running version/commit before post-update verification completes.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if s.db == nil {
		jsonError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	if _, err := s.db.GetAllSettings(ctx); err != nil {
		jsonError(w, http.StatusServiceUnavailable, "database not ready")
		return
	}
	if s.local == nil {
		jsonError(w, http.StatusServiceUnavailable, "storage unavailable")
		return
	}
	if info, err := os.Stat(s.local.BaseDir()); err != nil || !info.IsDir() {
		jsonError(w, http.StatusServiceUnavailable, "local storage directory not accessible")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"status":  "ready",
		"version": config.CurrentVersion(),
		"commit":  config.CurrentCommit(),
	})
}

func (s *Server) EnterMaintenance(ctx context.Context) error {
	s.maintenanceMode.Store(true)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		if s.inFlightMutating.Load() == 0 && len(s.uploadSem) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Server) ExitMaintenance() {
	s.maintenanceMode.Store(false)
}

func (s *Server) handleAdminUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		jsonError(w, http.StatusServiceUnavailable, "updater not configured")
		return
	}
	jsonReply(w, http.StatusOK, s.updater.Status(r.Context()))
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		jsonError(w, http.StatusServiceUnavailable, "updater not configured")
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	if !updater.IsValidMode(body.Mode) {
		jsonError(w, http.StatusBadRequest, "invalid update mode (expected manual, notify, auto_patch, or auto_all)")
		return
	}
	if err := s.updater.SetMode(r.Context(), body.Mode); err != nil {
		jsonError(w, http.StatusInternalServerError, "failed to save update mode")
		return
	}
	jsonReply(w, http.StatusOK, s.updater.Status(r.Context()))
}

func (s *Server) handleAdminUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		jsonError(w, http.StatusServiceUnavailable, "updater not configured")
		return
	}
	st, err := s.updater.Check(r.Context())
	if err != nil {
		if errors.Is(err, updater.ErrUpdateInProgress) {
			jsonError(w, http.StatusConflict, err.Error())
			return
		}
		jsonReply(w, http.StatusBadGateway, map[string]any{
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	jsonReply(w, http.StatusOK, st)
}

func (s *Server) handleAdminUpdateInstall(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		jsonError(w, http.StatusServiceUnavailable, "updater not configured")
		return
	}
	if err := s.updater.StartInstall(s.background); err != nil {
		switch {
		case errors.Is(err, updater.ErrUpdateInProgress):
			jsonError(w, http.StatusConflict, err.Error())
		case errors.Is(err, updater.ErrUnsupportedOS),
			errors.Is(err, updater.ErrNoSigningKey),
			errors.Is(err, updater.ErrHelperNotReady),
			errors.Is(err, updater.ErrDowngradeOrSame):
			jsonError(w, http.StatusBadRequest, err.Error())
		default:
			jsonError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	jsonReply(w, http.StatusAccepted, s.updater.Status(r.Context()))
}
