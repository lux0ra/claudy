package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

type passkeyChallenge struct {
	Challenge string
	Kind      string // "register" | "login"
	UserID    string
	Origin    string
	RPID      string
	ExpiresAt time.Time
}

type passkeyChallengeStore struct {
	mu    sync.Mutex
	items map[string]passkeyChallenge
}

func newPasskeyChallengeStore() *passkeyChallengeStore {
	return &passkeyChallengeStore{items: make(map[string]passkeyChallenge)}
}

func (st *passkeyChallengeStore) Put(token string, ch passkeyChallenge) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	for k, v := range st.items {
		if now.After(v.ExpiresAt) {
			delete(st.items, k)
		}
	}
	// Cap in-memory challenge table against DoS on 1 GiB servers by evicting the oldest entries.
	for len(st.items) >= 256 {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, v := range st.items {
			if first || v.ExpiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.ExpiresAt
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(st.items, oldestKey)
	}
	st.items[token] = ch
}

// Take consumes a challenge once (replay-proof).
func (st *passkeyChallengeStore) Take(token, kind string) (passkeyChallenge, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	ch, ok := st.items[token]
	if !ok {
		return passkeyChallenge{}, false
	}
	delete(st.items, token)
	if ch.Kind != kind || time.Now().After(ch.ExpiresAt) {
		return passkeyChallenge{}, false
	}
	return ch, true
}

func normalizeOriginHost(scheme, host string) string {
	h := host
	if scheme == "https" && strings.HasSuffix(h, ":443") {
		h = strings.TrimSuffix(h, ":443")
	} else if scheme == "http" && strings.HasSuffix(h, ":80") {
		h = strings.TrimSuffix(h, ":80")
	}
	return h
}

// webAuthnOriginAndRPID derives the expected WebAuthn origin and RP ID from the configured BaseURL,
// falling back to the request Origin/Host for localhost development previews.
// Requires a WebAuthn Secure Context (https:// or loopback http://).
func (s *Server) webAuthnOriginAndRPID(r *http.Request) (origin, rpID string, ok bool) {
	base := s.configSnapshot().BaseURL
	if u, err := url.Parse(base); err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
		scheme := strings.ToLower(u.Scheme)
		rpID = u.Hostname()
		if scheme != "https" && !isLoopbackHost(rpID) {
			return "", "", false
		}
		origin = scheme + "://" + normalizeOriginHost(scheme, u.Host)
		// Allow matching loopback alias (localhost vs 127.0.0.1) during local development.
		if reqOrigin := strings.TrimSpace(r.Header.Get("Origin")); reqOrigin != "" {
			if ru, err := url.Parse(reqOrigin); err == nil && (ru.Scheme == "https" || ru.Scheme == "http") && isLoopbackHost(ru.Hostname()) && isLoopbackHost(rpID) {
				rs := strings.ToLower(ru.Scheme)
				origin = rs + "://" + normalizeOriginHost(rs, ru.Host)
				rpID = ru.Hostname()
			}
		}
		return origin, rpID, true
	}
	return "", "", false
}

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// GET /api/auth/passkey/status
func (s *Server) handlePasskeyStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, _, available := s.webAuthnOriginAndRPID(r)
	hasAny, _ := s.db.HasAnyPasskeys(r.Context())
	jsonReply(w, http.StatusOK, map[string]any{
		"available":    available,
		"has_passkeys": hasAny,
	})
}

// GET /api/account/passkeys
func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, false)
	if !ok {
		return
	}
	list, err := s.db.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to list passkeys")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"passkeys": list})
}

// POST /api/account/passkeys/register/begin
func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow("pkreg:" + u.ID + ":" + ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	origin, rpID, okOrigin := s.webAuthnOriginAndRPID(r)
	if !okOrigin {
		jsonError(w, http.StatusBadRequest, "Passkeys require a valid server origin")
		return
	}
	existing, _ := s.db.ListPasskeys(r.Context(), u.ID)
	if len(existing) >= 20 {
		jsonError(w, http.StatusBadRequest, "Maximum number of passkeys reached (20)")
		return
	}
	challenge, err := auth.GenerateWebAuthnChallenge()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate challenge")
		return
	}
	token, err := storage.GenerateShortID()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate token")
		return
	}

	exclude := make([]map[string]any, 0, len(existing))
	for _, pk := range existing {
		exclude = append(exclude, map[string]any{
			"type": "public-key",
			"id":   pk.CredentialID,
		})
	}

	s.passkeyChallenges.Put(token, passkeyChallenge{
		Challenge: challenge,
		Kind:      "register",
		UserID:    u.ID,
		Origin:    origin,
		RPID:      rpID,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	})

	jsonReply(w, http.StatusOK, map[string]any{
		"challenge_token": token,
		"publicKey": map[string]any{
			"challenge": challenge,
			"rp": map[string]any{
				"name": "Claudy",
				"id":   rpID,
			},
			"user": map[string]any{
				"id":          base64.RawURLEncoding.EncodeToString([]byte(u.ID)),
				"name":        u.Username,
				"displayName": u.Username,
			},
			"pubKeyCredParams": []map[string]any{
				{"type": "public-key", "alg": auth.COSEAlgES256},
				{"type": "public-key", "alg": auth.COSEAlgEdDSA},
				{"type": "public-key", "alg": auth.COSEAlgRS256},
			},
			"timeout":     60000,
			"attestation": "none",
			"authenticatorSelection": map[string]any{
				"residentKey":      "required",
				"userVerification": "required",
			},
			"excludeCredentials": exclude,
		},
	})
}

// POST /api/account/passkeys/register/finish
func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var body struct {
		ChallengeToken    string   `json:"challenge_token"`
		Name              string   `json:"name"`
		ClientDataJSON    string   `json:"client_data_json"`
		AttestationObject string   `json:"attestation_object"`
		Transports        []string `json:"transports"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ch, ok := s.passkeyChallenges.Take(body.ChallengeToken, "register")
	if !ok || ch.UserID != u.ID {
		jsonErrorCode(w, http.StatusBadRequest, "passkey_challenge_expired", "Passkey registration session expired")
		return
	}
	clientData, err1 := decodeBase64URL(body.ClientDataJSON)
	attestObj, err2 := decodeBase64URL(body.AttestationObject)
	if err1 != nil || err2 != nil {
		jsonError(w, http.StatusBadRequest, "Malformed WebAuthn payload")
		return
	}
	verified, err := auth.VerifyWebAuthnRegistration(clientData, attestObj, ch.Challenge, ch.Origin, ch.RPID)
	if err != nil {
		s.logger.Warn("passkey registration verification failed", "user_id", u.ID, "error", err)
		jsonErrorCode(w, http.StatusBadRequest, "passkey_invalid", "Passkey verification failed")
		return
	}

	if existing, _ := s.db.ListPasskeys(r.Context(), u.ID); len(existing) >= 20 {
		jsonError(w, http.StatusBadRequest, "Maximum number of passkeys reached (20)")
		return
	}
	pkID, err := storage.GenerateShortID()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate passkey id")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "Passkey"
	}
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64])
	}
	allowedTransports := make([]string, 0, len(body.Transports))
	seenTransports := make(map[string]struct{}, 5)
	for _, tr := range body.Transports {
		tr = strings.ToLower(strings.TrimSpace(tr))
		switch tr {
		case "usb", "nfc", "ble", "internal", "hybrid":
			if _, dup := seenTransports[tr]; !dup {
				seenTransports[tr] = struct{}{}
				allowedTransports = append(allowedTransports, tr)
			}
		}
	}

	rec := db.PasskeyRecord{
		ID:            pkID,
		UserID:        u.ID,
		CredentialID:  verified.CredentialID,
		PublicKeySPKI: verified.PublicKeySPKI,
		Alg:           verified.Alg,
		SignCount:     verified.SignCount,
		Name:          name,
		Transports:    strings.Join(allowedTransports, ","),
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.db.CreatePasskey(r.Context(), rec); err != nil {
		jsonError(w, http.StatusConflict, "This passkey is already registered")
		return
	}
	jsonReply(w, http.StatusCreated, map[string]any{"passkey": rec})
}

// DELETE /api/account/passkeys/{id}
func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	u, ok := s.mustUser(w, r, true)
	if !ok {
		return
	}
	id := r.PathValue("id")
	deleted, err := s.db.DeletePasskey(r.Context(), id, u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to delete passkey")
		return
	}
	if !deleted {
		jsonError(w, http.StatusNotFound, "Passkey not found")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{"deleted": true})
}

// POST /api/auth/passkey/login/begin
func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.isSameOrigin(r) {
		jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	origin, rpID, okOrigin := s.webAuthnOriginAndRPID(r)
	if !okOrigin {
		jsonError(w, http.StatusBadRequest, "Passkeys require a valid server origin")
		return
	}

	challenge, err := auth.GenerateWebAuthnChallenge()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate challenge")
		return
	}
	token, err := storage.GenerateShortID()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to generate token")
		return
	}

	s.passkeyChallenges.Put(token, passkeyChallenge{
		Challenge: challenge,
		Kind:      "login",
		Origin:    origin,
		RPID:      rpID,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	})

	// Discoverable credentials (resident keys): never return allowCredentials on unauthenticated
	// requests so usernames and credential IDs cannot be enumerated.
	pkOpts := map[string]any{
		"challenge":        challenge,
		"rpId":             rpID,
		"timeout":          60000,
		"userVerification": "required",
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"challenge_token": token,
		"publicKey":       pkOpts,
	})
}

// POST /api/auth/passkey/login/finish
func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.isSameOrigin(r) {
		jsonError(w, http.StatusForbidden, "Cross-origin request rejected")
		return
	}
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.authLimit.Allow(ip) || !s.authGlobalLimit.Allow("global") {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var body struct {
		ChallengeToken    string `json:"challenge_token"`
		CredentialID      string `json:"credential_id"`
		ClientDataJSON    string `json:"client_data_json"`
		AuthenticatorData string `json:"authenticator_data"`
		Signature         string `json:"signature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ch, ok := s.passkeyChallenges.Take(body.ChallengeToken, "login")
	if !ok {
		jsonErrorCode(w, http.StatusBadRequest, "passkey_challenge_expired", "Passkey sign-in session expired")
		return
	}

	pk, err := s.db.GetPasskeyByCredentialID(r.Context(), body.CredentialID)
	if err != nil {
		jsonError(w, http.StatusUnauthorized, "Passkey not recognized")
		return
	}
	user, err := s.db.GetUserByID(r.Context(), pk.UserID)
	if err != nil || user.Disabled {
		jsonError(w, http.StatusUnauthorized, "Account disabled or not found")
		return
	}
	muCfg := s.db.GetMultiUserSettings(r.Context())
	if user.Role != db.RoleAdmin && !muCfg.Enabled {
		jsonError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	clientData, err1 := decodeBase64URL(body.ClientDataJSON)
	authData, err2 := decodeBase64URL(body.AuthenticatorData)
	sig, err3 := decodeBase64URL(body.Signature)
	if err1 != nil || err2 != nil || err3 != nil {
		jsonError(w, http.StatusBadRequest, "Malformed WebAuthn assertion")
		return
	}

	newCount, err := auth.VerifyWebAuthnAssertion(
		clientData, authData, sig,
		pk.PublicKeySPKI, pk.Alg, pk.SignCount,
		ch.Challenge, ch.Origin, ch.RPID,
	)
	if err != nil {
		s.logger.Warn("passkey assertion failed", "user_id", user.ID, "error", err)
		jsonError(w, http.StatusUnauthorized, "Passkey authentication failed")
		return
	}
	_ = s.db.TouchPasskeyUsage(r.Context(), pk.ID, newCount)

	var csrfToken string
	if user.ID == db.DefaultAdminID && (!muCfg.Enabled || user.SessionEpoch == "") {
		csrfToken, err = s.auth.IssueSession(w)
	} else {
		csrfToken, err = s.auth.IssueUserSession(w, user.ID, user.SessionEpoch)
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Failed to issue session")
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"csrf_token":    csrfToken,
		"user": map[string]any{
			"id":          user.ID,
			"username":    user.Username,
			"role":        user.Role,
			"quota_bytes": user.QuotaBytes,
		},
		"multi_user": map[string]any{
			"enabled":           muCfg.Enabled,
			"registration_mode": muCfg.RegistrationMode,
		},
	})
}

func decodeBase64URL(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}
