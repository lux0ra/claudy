package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type sessionState struct {
	Epoch   string
	Revoked map[string]int64
}

const revocationsKey = "session_revocations"

func (m *Manager) LoadRevocations(ctx context.Context, store interface {
	GetSetting(context.Context, string) (string, bool, error)
}) error {
	raw, ok, err := store.GetSetting(ctx, revocationsKey)
	if err != nil || !ok {
		return err
	}
	var state sessionState
	if json.Unmarshal([]byte(raw), &state) != nil {
		return errors.New("invalid session revocation state")
	}
	m.sessionMu.Lock()
	m.sessions = state
	m.sessionMu.Unlock()
	return nil
}

// RevokeCurrentCookie revokes the single session nonce in the request cookie (caller must validate CSRF first).
func (m *Manager) RevokeCurrentCookie(r *http.Request, save func(context.Context, string, string) error) error {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	nonce, _, _ := strings.Cut(cookie.Value, ".")
	if nonce == "" {
		return nil
	}
	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()
	next := sessionState{Epoch: m.sessions.Epoch, Revoked: make(map[string]int64)}
	now := time.Now()
	for id, until := range m.sessions.Revoked {
		if until >= now.Unix() {
			next.Revoked[id] = until
		}
	}
	next.Revoked[nonce] = now.Add(SessionTTL).Unix()
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = save(r.Context(), revocationsKey, string(raw)); err != nil {
		return err
	}
	m.sessions = next
	return nil
}

// Only logout writes to SQLite. ValidateSession checks the in-memory snapshot.
func (m *Manager) Revoke(r *http.Request, all bool, save func(context.Context, string, string) error) error {
	if !m.ValidateCSRF(r) {
		return errors.New("invalid session")
	}
	cookie, _ := r.Cookie(SessionCookieName)
	nonce, _, _ := strings.Cut(cookie.Value, ".")
	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()
	next := sessionState{Epoch: m.sessions.Epoch, Revoked: make(map[string]int64)}
	now := time.Now()
	for id, until := range m.sessions.Revoked {
		if until >= now.Unix() {
			next.Revoked[id] = until
		}
	}
	if all {
		epoch, err := GenerateSessionSecret()
		if err != nil {
			return err
		}
		next = sessionState{Epoch: hex.EncodeToString(epoch)}
	} else {
		next.Revoked[nonce] = now.Add(SessionTTL).Unix()
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = save(r.Context(), revocationsKey, string(raw)); err != nil {
		return err
	}
	m.sessions = next
	return nil
}
