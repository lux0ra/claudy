package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"
)

func makeLegacyScryptHash(t *testing.T, password string) string {
	t.Helper()
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	dk, err := scrypt.Key([]byte(password), salt[:], 32768, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt[:]), hex.EncodeToString(dk))
}

func TestArgon2idHashAndVerify(t *testing.T) {
	pw := "correct-horse-battery-staple-42"

	h1, err := HashPassword(pw)
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	h2, err := HashPassword(pw)
	if err != nil {
		t.Fatalf("HashPassword second call failed: %v", err)
	}
	if h1 == h2 {
		t.Fatal("expected unique random salt per hash")
	}
	if !strings.HasPrefix(h1, "$argon2id$v=19$m=32768,t=3,p=1$") {
		t.Fatalf("unexpected PHC format: %s", h1)
	}

	parts := strings.Split(h1, "$")
	if len(parts) != 6 {
		t.Fatalf("expected 6 PHC parts, got %d", len(parts))
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != Argon2SaltLength {
		t.Fatalf("expected %d-byte salt, got len=%d err=%v", Argon2SaltLength, len(salt), err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || uint32(len(key)) != Argon2KeyLength {
		t.Fatalf("expected %d-byte key, got len=%d err=%v", Argon2KeyLength, len(key), err)
	}

	if !VerifyPassword(h1, pw) {
		t.Fatal("expected VerifyPassword to accept valid password")
	}
	if VerifyPassword(h1, pw+"x") {
		t.Fatal("expected VerifyPassword to reject wrong password")
	}
	if VerifyPassword(h1, "") {
		t.Fatal("expected VerifyPassword to reject empty password")
	}
	if VerifyPassword(h1, strings.Repeat("a", maxPasswordBytes+1)) {
		t.Fatal("expected VerifyPassword to reject overlong password")
	}
	if NeedsRehash(h1) {
		t.Fatal("fresh Argon2id hash should not need rehash")
	}
}

func TestArgon2idRejectsMalformedAndExcessiveParams(t *testing.T) {
	saltB64 := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	hashB64 := base64.RawStdEncoding.EncodeToString(make([]byte, 32))

	badHashes := []string{
		"",
		"not-a-hash",
		"$argon2i$v=19$m=65536,t=3,p=1$" + saltB64 + "$" + hashB64,    // wrong variant
		"$argon2id$v=18$m=65536,t=3,p=1$" + saltB64 + "$" + hashB64,   // wrong version
		"$argon2id$v=19$m=1048576,t=3,p=1$" + saltB64 + "$" + hashB64, // 1 GiB memory DoS attempt
		"$argon2id$v=19$m=1024,t=3,p=1$" + saltB64 + "$" + hashB64,    // below min memory
		"$argon2id$v=19$m=65536,t=100,p=1$" + saltB64 + "$" + hashB64, // excessive iterations
		"$argon2id$v=19$m=65536,t=3,p=16$" + saltB64 + "$" + hashB64,  // excessive threads
		"$argon2id$v=19$m=65536,t=3,p=0$" + saltB64 + "$" + hashB64,   // zero threads
		"$argon2id$v=19$m=65536,t=3,p=1$short$" + hashB64,             // short salt
		"$argon2id$v=19$m=65536,t=3,p=1$" + saltB64 + "$short",        // short hash
		"$argon2id$v=19$m=65536,t=3,p=1$!!!invalid!!!$" + hashB64,     // bad base64
		"scrypt$invalidhex$invalidhex",
	}

	for _, h := range badHashes {
		if VerifyPassword(h, "any-password-123") {
			t.Fatalf("expected malformed/unsafe hash to be rejected: %s", h)
		}
	}
}

func TestLegacyScryptCompatibilityAndNeedsRehash(t *testing.T) {
	pw := "legacy-admin-password-2025"
	legacy := makeLegacyScryptHash(t, pw)

	if !VerifyPassword(legacy, pw) {
		t.Fatal("expected legacy scrypt hash to verify")
	}
	if VerifyPassword(legacy, "wrong-password-2025") {
		t.Fatal("expected wrong password to fail against legacy scrypt hash")
	}
	if !NeedsRehash(legacy) {
		t.Fatal("expected legacy scrypt hash to require rehash")
	}
}

func TestOutdatedArgon2idParamsNeedRehash(t *testing.T) {
	pw := "outdated-argon2-password"
	oldHash, err := hashPasswordWithParams(pw, 16*1024, 1, 1, 16, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(oldHash, pw) {
		t.Fatal("expected outdated Argon2id hash to verify")
	}
	if !NeedsRehash(oldHash) {
		t.Fatal("expected outdated Argon2id hash to require rehash")
	}
}

func TestStrongerArgon2id64MiBCompatibleAndNotDowngraded(t *testing.T) {
	pw := "stronger-64mib-password-2026"
	strongHash, err := hashPasswordWithParams(pw, 64*1024, 3, 1, 16, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strongHash, "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("unexpected 64 MiB PHC hash: %s", strongHash)
	}
	if !VerifyPassword(strongHash, pw) {
		t.Fatal("expected existing 64 MiB Argon2id hash to verify")
	}
	if VerifyPassword(strongHash, "wrong-password") {
		t.Fatal("expected wrong password to fail against 64 MiB Argon2id hash")
	}
	if NeedsRehash(strongHash) {
		t.Fatal("stronger 64 MiB Argon2id hash must NEVER be downgraded")
	}
}

func TestHashConcurrencyLimiter(t *testing.T) {
	sec, err := GenerateSessionSecret()
	if err != nil {
		t.Fatal(err)
	}
	pw := "concurrency-test-password-123"
	hash, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager("upload-token-123456789012345678901234567890", "", sec, false)
	mgr.Configure("", "", hash, sec, false)
	mgr.SetMaxConcurrentHashes(1)
	mgr.SetHashAcquireTimeout(15 * time.Millisecond)

	const workers = 6
	var succeeded atomic.Int32
	var busy atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _, checkErr := mgr.CheckAdminPasswordContext(context.Background(), pw)
			if errors.Is(checkErr, ErrHashBusy) {
				busy.Add(1)
				return
			}
			if checkErr == nil && ok {
				succeeded.Add(1)
			}
		}()
	}
	wg.Wait()

	if succeeded.Load() < 1 {
		t.Fatalf("expected at least 1 login to succeed, got %d", succeeded.Load())
	}
	if busy.Load() == 0 {
		t.Fatalf("expected concurrency limiter to shed excess load with ErrHashBusy, got busy=0 (succeeded=%d)", succeeded.Load())
	}
}

func TestIndependentSessionSecretAndHMAC(t *testing.T) {
	s1, err := GenerateSessionSecret()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := GenerateSessionSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(s1) != 32 || len(s2) != 32 {
		t.Fatalf("expected 32-byte secrets, got %d and %d", len(s1), len(s2))
	}
	if bytes.Equal(s1, s2) {
		t.Fatal("expected two random session secrets to differ")
	}

	mgr := NewManager("tok", "", s1, false)
	rec := httptest.NewRecorder()
	csrf, err := mgr.IssueSession(rec)
	if err != nil || csrf == "" {
		t.Fatalf("IssueSession failed: %v", err)
	}

	// Updating password hash must NOT invalidate active session
	mgr.UpdatePasswordHash("$argon2id$v=19$m=65536,t=3,p=1$aaaaaaaaaaaaaaaaaaaaaa$bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

	req := httptest.NewRequest(http.MethodPost, "/api/admin/files", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	req.Header.Set(CSRFHeaderName, csrf)
	if !mgr.ValidateCSRF(req) {
		t.Fatal("expected active session & CSRF to remain valid after password hash update")
	}

	// Different secret must reject the cookie
	otherMgr := NewManager("tok", "", s2, false)
	if otherMgr.IsAdminRequest(req) {
		t.Fatal("expected session cookie signed with different secret to be rejected")
	}
}

func TestAPITokenUsesSHA256(t *testing.T) {
	raw, prefix, hash, err := GenerateAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, "cld_") || prefix != raw[:10] {
		t.Fatalf("unexpected token/prefix: %q / %q", raw, prefix)
	}
	sum := sha256.Sum256([]byte(raw))
	if hash != hex.EncodeToString(sum[:]) {
		t.Fatal("expected API token hash to remain SHA-256")
	}
}

func BenchmarkArgon2idHash(b *testing.B) {
	pw := "benchmark-password-123456"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := HashPassword(pw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkArgon2idVerify(b *testing.B) {
	pw := "benchmark-password-123456"
	h, err := HashPassword(pw)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !VerifyPassword(h, pw) {
			b.Fatal("verify failed")
		}
	}
}

func TestDamagedSessionKeyPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.key")
	if e := os.WriteFile(path, []byte("invalid"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := LoadOrCreateSessionSecretFile(path, nil); e == nil {
		t.Fatal("invalid key accepted")
	}
	if raw, e := os.ReadFile(path); e != nil || string(raw) != "invalid" {
		t.Fatal("key was replaced")
	}
}
