package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/scrypt"
)

const (
	SessionCookieName = "claudy_session"
	CSRFCookieName    = "claudy_csrf"
	CSRFHeaderName    = "X-CSRF-Token"
	SessionTTL        = 7 * 24 * time.Hour

	// Argon2id parameters tuned for 1 GiB RAM servers (32 MiB, 3 iterations, parallelism 1).
	Argon2Memory     uint32 = 32 * 1024 // 32 MiB in KiB
	Argon2Time       uint32 = 3
	Argon2Threads    uint8  = 1
	Argon2SaltLength        = 16
	Argon2KeyLength  uint32 = 32

	// Upper bounds when parsing stored PHC hashes to prevent memory/CPU DoS from malformed entries.
	minArgon2Memory  uint32 = 8 * 1024   // 8 MiB
	maxArgon2Memory  uint32 = 256 * 1024 // 256 MiB
	maxArgon2Time    uint32 = 16
	maxArgon2Threads uint8  = 4
	maxPasswordBytes        = 1024

	// DefaultMaxConcurrentHashes caps simultaneous Argon2id/scrypt operations to 1 (32 MiB max) for low-RAM servers.
	DefaultMaxConcurrentHashes = 1
	DefaultHashAcquireTimeout  = 2 * time.Second
)

// ErrHashBusy is returned when all concurrent password hashing slots are occupied.
var ErrHashBusy = errors.New("password hashing capacity exceeded")

type Manager struct {
	sessionMu         sync.RWMutex
	sessions          sessionState
	mu                sync.RWMutex
	uploadToken       string
	adminPassword     string
	adminPasswordHash string
	secret            []byte
	secureCookie      bool
	hashSem           chan struct{}
	hashAcquireWait   time.Duration
}

func NewManager(uploadToken, adminPassword string, secret []byte, secureCookie bool) *Manager {
	return &Manager{
		uploadToken:     uploadToken,
		adminPassword:   adminPassword,
		secret:          secret,
		secureCookie:    secureCookie,
		hashSem:         make(chan struct{}, DefaultMaxConcurrentHashes),
		hashAcquireWait: DefaultHashAcquireTimeout,
	}
}

// SetMaxConcurrentHashes configures the concurrency limit for password hashing operations.
func (m *Manager) SetMaxConcurrentHashes(n int) {
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	m.mu.Lock()
	m.hashSem = make(chan struct{}, n)
	m.mu.Unlock()
}

// SetHashAcquireTimeout overrides how long callers wait for a hashing slot before receiving ErrHashBusy.
func (m *Manager) SetHashAcquireTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultHashAcquireTimeout
	}
	m.mu.Lock()
	m.hashAcquireWait = d
	m.mu.Unlock()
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

// UpdatePasswordHash replaces the stored admin password hash without disturbing active sessions.
func (m *Manager) UpdatePasswordHash(newHash string) {
	if newHash == "" {
		return
	}
	m.mu.Lock()
	m.adminPasswordHash = newHash
	m.adminPassword = ""
	m.mu.Unlock()
}

// SessionSecretHex returns the current session signing secret as hex (used to preserve sessions across hash migrations).
func (m *Manager) SessionSecretHex() string {
	m.mu.RLock()
	sec := m.secret
	m.mu.RUnlock()
	if len(sec) == 0 {
		return ""
	}
	return hex.EncodeToString(sec)
}

func ConstantTimeEqual(expected, actual string) bool {
	if expected == "" || actual == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

// HashToken hashes API tokens using SHA-256 (high-entropy random tokens do not need slow KDFs).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// HashPassword hashes a password using Argon2id (32 MiB, 3 iterations, parallelism 1, 16-byte salt, 32-byte key)
// and encodes it in standard PHC string format.
func HashPassword(password string) (string, error) {
	return hashPasswordWithParams(password, Argon2Memory, Argon2Time, Argon2Threads, Argon2SaltLength, Argon2KeyLength)
}

func hashPasswordWithParams(password string, memory, iterations uint32, threads uint8, saltLen int, keyLen uint32) (string, error) {
	if len(password) == 0 {
		return "", errors.New("password must not be empty")
	}
	if len(password) > maxPasswordBytes {
		return "", errors.New("password exceeds maximum length")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := argon2.IDKey([]byte(password), salt, iterations, memory, threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		memory,
		iterations,
		threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

type argon2Params struct {
	version uint32
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	hash    []byte
}

func parseArgon2Hash(stored string) (argon2Params, error) {
	var p argon2Params
	parts := strings.Split(stored, "$")
	// Standard PHC string: $argon2id$v=19$m=65536,t=3,p=1$<salt>$<hash>
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, errors.New("invalid argon2id format")
	}
	if !strings.HasPrefix(parts[2], "v=") {
		return p, errors.New("missing argon2id version")
	}
	v, err := strconv.ParseUint(strings.TrimPrefix(parts[2], "v="), 10, 32)
	if err != nil || uint32(v) != argon2.Version {
		return p, errors.New("unsupported argon2id version")
	}
	p.version = uint32(v)

	var mem, iter, par uint64
	paramParts := strings.Split(parts[3], ",")
	if len(paramParts) != 3 {
		return p, errors.New("invalid argon2id parameters")
	}
	if !strings.HasPrefix(paramParts[0], "m=") || !strings.HasPrefix(paramParts[1], "t=") || !strings.HasPrefix(paramParts[2], "p=") {
		return p, errors.New("invalid argon2id parameter keys")
	}
	mem, err = strconv.ParseUint(strings.TrimPrefix(paramParts[0], "m="), 10, 32)
	if err != nil {
		return p, errors.New("invalid argon2id memory")
	}
	iter, err = strconv.ParseUint(strings.TrimPrefix(paramParts[1], "t="), 10, 32)
	if err != nil {
		return p, errors.New("invalid argon2id time")
	}
	par, err = strconv.ParseUint(strings.TrimPrefix(paramParts[2], "p="), 10, 8)
	if err != nil {
		return p, errors.New("invalid argon2id parallelism")
	}
	if uint32(mem) < minArgon2Memory || uint32(mem) > maxArgon2Memory {
		return p, errors.New("argon2id memory out of allowed bounds")
	}
	if uint32(iter) < 1 || uint32(iter) > maxArgon2Time {
		return p, errors.New("argon2id time out of allowed bounds")
	}
	if uint8(par) < 1 || uint8(par) > maxArgon2Threads {
		return p, errors.New("argon2id parallelism out of allowed bounds")
	}
	p.memory = uint32(mem)
	p.time = uint32(iter)
	p.threads = uint8(par)

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return p, errors.New("invalid argon2id salt")
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) < 16 || len(hash) > 64 {
		return p, errors.New("invalid argon2id hash")
	}
	p.salt = salt
	p.hash = hash
	return p, nil
}

// VerifyPassword verifies a password against an Argon2id PHC hash or a legacy scrypt hash.
func VerifyPassword(stored, password string) bool {
	if len(password) == 0 || len(password) > maxPasswordBytes {
		return false
	}
	if strings.HasPrefix(stored, "$argon2id$") {
		p, err := parseArgon2Hash(stored)
		if err != nil {
			return false
		}
		dk := argon2.IDKey([]byte(password), p.salt, p.time, p.memory, p.threads, uint32(len(p.hash)))
		return subtle.ConstantTimeCompare(p.hash, dk) == 1
	}
	if strings.HasPrefix(stored, "scrypt$") {
		return verifyLegacyScrypt(stored, password)
	}
	return false
}

func verifyLegacyScrypt(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil || len(expected) == 0 {
		return false
	}
	dk, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(expected, dk) == 1
}

// NeedsRehash reports whether a stored hash is weaker than the current Argon2id parameters.
// Stronger hashes (e.g. m=65536) are never automatically downgraded.
func NeedsRehash(stored string) bool {
	if strings.HasPrefix(stored, "scrypt$") {
		return true
	}
	if strings.HasPrefix(stored, "$argon2id$") {
		p, err := parseArgon2Hash(stored)
		if err != nil {
			return false
		}
		return p.version != argon2.Version ||
			p.memory < Argon2Memory ||
			p.time < Argon2Time ||
			p.threads < Argon2Threads ||
			len(p.salt) < Argon2SaltLength ||
			uint32(len(p.hash)) < Argon2KeyLength
	}
	return false
}

// IsPasswordHash reports whether s looks like a supported password hash format.
func IsPasswordHash(s string) bool {
	return strings.HasPrefix(s, "$argon2id$") || strings.HasPrefix(s, "scrypt$")
}

func (m *Manager) acquireHashSlot(ctx context.Context) (func(), error) {
	m.mu.RLock()
	sem := m.hashSem
	wait := m.hashAcquireWait
	m.mu.RUnlock()

	if sem == nil {
		return func() {}, nil
	}

	// Fast path: non-blocking acquire
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	default:
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-timer.C:
		return nil, ErrHashBusy
	case <-ctx.Done():
		return nil, ErrHashBusy
	}
}

// HashPassword hashes a password using Argon2id while respecting the Manager's concurrency limiter.
func (m *Manager) HashPassword(ctx context.Context, password string) (string, error) {
	release, err := m.acquireHashSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return HashPassword(password)
}

// VerifyPasswordHash verifies a password against a stored hash while respecting the concurrency limiter.
func (m *Manager) VerifyPasswordHash(ctx context.Context, storedHash, password string) (bool, error) {
	release, err := m.acquireHashSlot(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return VerifyPassword(storedHash, password), nil
}

// GenerateSessionSecret generates a cryptographically random 32-byte secret for HMAC-SHA256 session signing.
func GenerateSessionSecret() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// LoadOrCreateSessionSecretFile reads a 32-byte hex-encoded session secret from path,
// or atomically creates it with 0600 permissions if absent (stored outside SQLite and its backups).
func LoadOrCreateSessionSecretFile(path string, fallback []byte) ([]byte, error) {
	if info, lerr := os.Lstat(path); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, errors.New("session secret path must be a regular non-symlink file")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(decoded) < 32 {
			return nil, errors.New("invalid session secret file")
		}
		if err = os.Chmod(path, 0600); err != nil {
			return nil, err
		}
		return decoded, nil
	} else if !os.IsNotExist(lerr) {
		return nil, lerr
	}
	sec := fallback
	if len(sec) < 32 {
		var err error
		sec, err = GenerateSessionSecret()
		if err != nil {
			return nil, err
		}
	}
	if err := WriteSessionSecretFile(path, sec); err != nil {
		return nil, err
	}
	return sec, nil
}

// WriteSessionSecretFile atomically writes a session secret (hex-encoded) with 0600 permissions.
func WriteSessionSecretFile(path string, secret []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-key-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		_ = f.Close()
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.Write([]byte(hex.EncodeToString(secret) + "\n")); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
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

// CheckAdminPassword verifies the admin password (backwards-compatible wrapper).
func (m *Manager) CheckAdminPassword(password string) bool {
	ok, _, err := m.CheckAdminPasswordContext(context.Background(), password)
	return err == nil && ok
}

// CheckAdminPasswordContext verifies the admin password under the concurrency limiter and reports
// whether the stored password should be transparently migrated to current Argon2id parameters.
func (m *Manager) CheckAdminPasswordContext(ctx context.Context, password string) (ok bool, needsRehash bool, err error) {
	if len(password) == 0 || len(password) > maxPasswordBytes {
		return false, false, nil
	}
	m.mu.RLock()
	plain := m.adminPassword
	hash := m.adminPasswordHash
	m.mu.RUnlock()

	if hash != "" {
		release, acqErr := m.acquireHashSlot(ctx)
		if acqErr != nil {
			return false, false, acqErr
		}
		defer release()
		matched := VerifyPassword(hash, password)
		if matched {
			return true, NeedsRehash(hash), nil
		}
		return false, false, nil
	}
	// Legacy plaintext ADMIN_PASSWORD from .env: verify and trigger one-time migration to Argon2id
	if ConstantTimeEqual(plain, password) {
		return true, true, nil
	}
	return false, false, nil
}

// VerifyPasswordHashContext verifies a password against a stored PHC hash under the concurrency semaphore.
func (m *Manager) VerifyPasswordHashContext(ctx context.Context, hash, password string) (ok bool, needsRehash bool, err error) {
	if len(password) == 0 || len(password) > maxPasswordBytes || hash == "" {
		return false, false, nil
	}
	release, acqErr := m.acquireHashSlot(ctx)
	if acqErr != nil {
		return false, false, acqErr
	}
	defer release()
	if VerifyPassword(hash, password) {
		return true, NeedsRehash(hash), nil
	}
	return false, false, nil
}

// HashPasswordContext hashes a password with Argon2id under the concurrency semaphore.
func (m *Manager) HashPasswordContext(ctx context.Context, password string) (string, error) {
	if len(password) == 0 || len(password) > maxPasswordBytes {
		return "", errors.New("invalid password length")
	}
	release, acqErr := m.acquireHashSlot(ctx)
	if acqErr != nil {
		return "", acqErr
	}
	defer release()
	return HashPassword(password)
}

func (m *Manager) IssueSession(w http.ResponseWriter) (string, error) {
	return m.IssueUserSession(w, "", "")
}

// IssueUserSession issues an HttpOnly session cookie bound to userID and userEpoch.
// When userID and userEpoch are empty, it emits the legacy 3-part admin cookie format.
func (m *Manager) IssueUserSession(w http.ResponseWriter, userID, userEpoch string) (string, error) {
	m.sessionMu.RLock()
	defer m.sessionMu.RUnlock()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	nonceHex := hex.EncodeToString(nonce[:])
	exp := time.Now().Add(SessionTTL).Unix()
	var val string
	if userID == "" {
		payload := nonceHex + "." + strconv.FormatInt(exp, 10)
		sig := m.sign(m.sessions.Epoch + "sess:" + payload)
		val = payload + "." + sig
	} else {
		payload := nonceHex + "." + strconv.FormatInt(exp, 10) + "." + userID
		sig := m.sign(m.sessions.Epoch + ":" + userEpoch + ":usess:" + payload)
		val = payload + "." + sig
	}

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
	_, csrf, ok := m.ValidateUserSession(r, nil)
	return csrf, ok
}

// ValidateUserSession validates either a 3-part legacy admin cookie or a 4-part multi-user cookie.
// If lookup is non-nil, it verifies the user is active and checks the per-user session epoch.
func (m *Manager) ValidateUserSession(r *http.Request, lookup func(userID string) (userEpoch string, active bool)) (string, string, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return "", "", false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 && len(parts) != 4 {
		return "", "", false
	}
	nonceHex := parts[0]
	expStr := parts[1]
	if nonceHex == "" || expStr == "" {
		return "", "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", "", false
	}

	m.sessionMu.RLock()
	if _, revoked := m.sessions.Revoked[nonceHex]; revoked {
		m.sessionMu.RUnlock()
		return "", "", false
	}
	globalEpoch := m.sessions.Epoch
	m.sessionMu.RUnlock()

	if len(parts) == 3 {
		sig := parts[2]
		if sig == "" {
			return "", "", false
		}
		expectedSig := m.signParts(globalEpoch+"sess:", nonceHex, ".", expStr)
		if !ConstantTimeEqual(expectedSig, sig) {
			return "", "", false
		}
		if lookup != nil {
			if _, active := lookup("admin"); !active {
				return "", "", false
			}
		}
		return "admin", m.signParts("csrf:", nonceHex, "", ""), true
	}

	// 4-part multi-user cookie: nonce.exp.userID.sig
	userID, sig := parts[2], parts[3]
	if userID == "" || sig == "" || lookup == nil {
		return "", "", false
	}
	userEpoch, active := lookup(userID)
	if !active {
		return "", "", false
	}
	expectedSig := m.sign(globalEpoch + ":" + userEpoch + ":usess:" + nonceHex + "." + expStr + "." + userID)
	if !ConstantTimeEqual(expectedSig, sig) {
		return "", "", false
	}
	return userID, m.signParts("csrf:", nonceHex, "", ""), true
}

func (m *Manager) ValidateUserCSRF(r *http.Request, lookup func(userID string) (string, bool)) (string, bool) {
	userID, expectedToken, ok := m.ValidateUserSession(r, lookup)
	if !ok {
		return "", false
	}
	headerToken := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
	if !ConstantTimeEqual(expectedToken, headerToken) {
		return "", false
	}
	csrfCookie, err := r.Cookie(CSRFCookieName)
	if err != nil || !ConstantTimeEqual(expectedToken, csrfCookie.Value) {
		return "", false
	}
	return userID, true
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
	return m.signParts(payload, "", "", "")
}

func (m *Manager) signParts(a, b, c, d string) string {
	m.mu.RLock()
	sec := m.secret
	m.mu.RUnlock()
	mac := hmac.New(sha256.New, sec)
	if a != "" {
		_, _ = mac.Write([]byte(a))
	}
	if b != "" {
		_, _ = mac.Write([]byte(b))
	}
	if c != "" {
		_, _ = mac.Write([]byte(c))
	}
	if d != "" {
		_, _ = mac.Write([]byte(d))
	}
	var sum [sha256.Size]byte
	return base64.RawURLEncoding.EncodeToString(mac.Sum(sum[:0]))
}

const shareUnlockTTL = 24 * time.Hour

// SetShareUnlockCookie issues an HttpOnly HMAC-signed unlock cookie scoped to a specific share link and version stamp.
func (m *Manager) SetShareUnlockCookie(w http.ResponseWriter, shareID, versionStamp string) {
	exp := time.Now().Add(shareUnlockTTL).Unix()
	payload := shareID + "." + strconv.FormatInt(exp, 10)
	sig := m.sign("share:" + payload + ":" + versionStamp)

	m.mu.RLock()
	secure := m.secureCookie
	m.mu.RUnlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "claudy_share_" + shareID,
		Value:    payload + "." + sig,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(shareUnlockTTL.Seconds()),
	})
}

// ValidateShareUnlockCookie checks whether the request carries a valid unlock cookie for the share link.
func (m *Manager) ValidateShareUnlockCookie(r *http.Request, shareID, versionStamp string) bool {
	c, err := r.Cookie("claudy_share_" + shareID)
	if err != nil || c.Value == "" {
		return false
	}
	sid, rest, ok := strings.Cut(c.Value, ".")
	if !ok || sid != shareID {
		return false
	}
	expStr, sig, ok := strings.Cut(rest, ".")
	if !ok || expStr == "" || sig == "" || strings.IndexByte(sig, '.') >= 0 {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	expected := m.sign("share:" + sid + "." + expStr + ":" + versionStamp)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) == 1
}
