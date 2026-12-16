package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

const (
	SessionCookieName = "claudy_session"
	CSRFCookieName    = "claudy_csrf"
	CSRFHeaderName    = "X-CSRF-Token"
	SessionTTL        = 7 * 24 * time.Hour
)

type Manager struct {
	mu                sync.RWMutex
	uploadToken       string
	adminPassword     string
	adminPasswordHash string
	secret            []byte
	secureCookie      bool
}

func NewManager(uploadToken, adminPassword string, secret []byte, secureCookie bool) *Manager {
	return &Manager{
		uploadToken:   uploadToken,
		adminPassword: adminPassword,
		secret:        secret,
		secureCookie:  secureCookie,
	}
}

// Configure updates credentials at runtime (used when loading DB settings or completing Setup Wizard).
func (m *Manager) Configure(uploadToken, adminPassword, adminPasswordHash string, secret []byte, secureCookie bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if uploadToken != "" {
		m.uploadToken = uploadToken
	}
	if adminPassword != "" {
		m.adminPassword = adminPassword
	}
	if adminPasswordHash != "" {
		m.adminPasswordHash = adminPasswordHash
	}
	if len(secret) > 0 {
		m.secret = secret
	}
	m.secureCookie = secureCookie
}

func ConstantTimeEqual(expected, actual string) bool {
	if expected == "" || actual == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func HashPassword(password string) (string, error) {
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", err
	}
	dk, err := scrypt.Key([]byte(password), salt[:], 32768, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt[:]), hex.EncodeToString(dk)), nil
}

func VerifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	dk, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(expected, dk) == 1
}

func GenerateAPIToken() (raw, prefix, hash string, err error) {
	var b [24]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", "", err
	}
	raw = "cld_" + base64.RawURLEncoding.EncodeToString(b[:])
	prefix = raw[:10]
	hash = HashToken(raw)
	return raw, prefix, hash, nil
}

func (m *Manager) CheckUploadToken(token string) bool {
	m.mu.RLock()
	expected := m.uploadToken
	m.mu.RUnlock()
	return ConstantTimeEqual(expected, token)
}

func (m *Manager) CheckAdminPassword(password string) bool {
	m.mu.RLock()
	plain := m.adminPassword
	hash := m.adminPasswordHash
	m.mu.RUnlock()
	if hash != "" {
		return VerifyPassword(hash, password)
	}
	return ConstantTimeEqual(plain, password)
}

func (m *Manager) IssueSession(w http.ResponseWriter) (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	nonceHex := hex.EncodeToString(nonce[:])
	exp := time.Now().Add(SessionTTL).Unix()
	payload := nonceHex + "." + strconv.FormatInt(exp, 10)
	sig := m.sign("sess:" + payload)
	val := payload + "." + sig

	csrfToken := m.sign("csrf:" + nonceHex)

	m.mu.RLock()
	secure := m.secureCookie
	m.mu.RUnlock()

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(SessionTTL.Seconds()),
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    csrfToken,
		Path:     "/",
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(SessionTTL.Seconds()),
	})
	return csrfToken, nil
}

func (m *Manager) ClearSession(w http.ResponseWriter) {
	m.mu.RLock()
	secure := m.secureCookie
	m.mu.RUnlock()

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (m *Manager) ValidateSession(r *http.Request) (string, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return "", false
	}
	nonceHex := parts[0]
	payload := nonceHex + "." + parts[1]
	expectedSig := m.sign("sess:" + payload)
	if !ConstantTimeEqual(expectedSig, parts[2]) {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return m.sign("csrf:" + nonceHex), true
}

func (m *Manager) IsAdminRequest(r *http.Request) bool {
	_, ok := m.ValidateSession(r)
	return ok
}

func (m *Manager) ValidateCSRF(r *http.Request) bool {
	expectedToken, ok := m.ValidateSession(r)
	if !ok {
		return false
	}
	headerToken := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
	if !ConstantTimeEqual(expectedToken, headerToken) {
		return false
	}
	csrfCookie, err := r.Cookie(CSRFCookieName)
	if err != nil || !ConstantTimeEqual(expectedToken, csrfCookie.Value) {
		return false
	}
	return true
}

func (m *Manager) sign(payload string) string {
	m.mu.RLock()
	sec := m.secret
	m.mu.RUnlock()
	mac := hmac.New(sha256.New, sec)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
