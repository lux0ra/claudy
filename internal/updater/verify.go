package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"debug/elf"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ReleasePublicKeyBase64 holds the permanent trusted Ed25519 release-signing public key (32 bytes, base64).
// Can be overridden at build time via -ldflags "-X macshot-go/internal/updater.ReleasePublicKeyBase64=...".
var ReleasePublicKeyBase64 = "riv/nlPWYohlhq7yOJ5zdLWkTwiEg1jE8hWlKFNBCY0="

var (
	ErrNoSigningKey      = errors.New("release signing public key is not configured in this build")
	ErrInvalidSignature  = errors.New("release signature verification failed")
	ErrChecksumMismatch  = errors.New("release SHA-256 checksum mismatch")
	ErrChecksumNotFound  = errors.New("asset checksum not found in checksums.txt")
	ErrUntrustedHost     = errors.New("download URL is not on an official GitHub release host")
	ErrIncompatibleBuild = errors.New("downloaded binary is not a compatible Linux executable")
	ErrSymlinkNotAllowed = errors.New("symlink path is not allowed during update")
)

func ensureRegularFileNoSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrSymlinkNotAllowed, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", path)
	}
	return nil
}

var trustedDownloadHosts = map[string]struct{}{
	"api.github.com":                        {},
	"github.com":                            {},
	"objects.githubusercontent.com":         {},
	"release-assets.githubusercontent.com":  {},
	"github-releases.githubusercontent.com": {},
}

// ParsePublicKey decodes a base64-encoded 32-byte Ed25519 public key.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" {
		return nil, ErrNoSigningKey
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid signing public key encoding: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid signing public key length: got %d, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// VerifyChecksumsSignature verifies a base64-encoded Ed25519 signature over checksums.txt.
func VerifyChecksumsSignature(checksums, sigBytes []byte, pubKey ed25519.PublicKey) error {
	if len(pubKey) != ed25519.PublicKeySize {
		return ErrNoSigningKey
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigBytes)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	if !ed25519.Verify(pubKey, checksums, sig) {
		return ErrInvalidSignature
	}
	return nil
}

// ParseChecksum extracts the 64-char hex SHA-256 checksum for filename from sha256sum output.
func ParseChecksum(checksums []byte, filename string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(checksums))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name != filename {
			continue
		}
		if len(sum) != 64 {
			return "", fmt.Errorf("malformed checksum length for %s", filename)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", fmt.Errorf("malformed checksum hex for %s", filename)
		}
		return sum, nil
	}
	return "", fmt.Errorf("%w: %s", ErrChecksumNotFound, filename)
}

// VerifyFileSHA256 verifies a file on disk against an expected 64-char hex SHA-256 digest.
func VerifyFileSHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(strings.ToLower(expectedHex))) != 1 {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedHex, actual)
	}
	return nil
}

// VerifyLinuxELF ensures path is a 64-bit Linux ELF executable matching expectedArch ("amd64" or "arm64").
func VerifyLinuxELF(path, expectedArch string) error {
	ef, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIncompatibleBuild, err)
	}
	defer ef.Close()

	if ef.Class != elf.ELFCLASS64 {
		return fmt.Errorf("%w: expected 64-bit ELF", ErrIncompatibleBuild)
	}
	if ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN {
		return fmt.Errorf("%w: unexpected ELF type %v", ErrIncompatibleBuild, ef.Type)
	}
	switch expectedArch {
	case "amd64":
		if ef.Machine != elf.EM_X86_64 {
			return fmt.Errorf("%w: expected amd64 (EM_X86_64), got %v", ErrIncompatibleBuild, ef.Machine)
		}
	case "arm64":
		if ef.Machine != elf.EM_AARCH64 {
			return fmt.Errorf("%w: expected arm64 (EM_AARCH64), got %v", ErrIncompatibleBuild, ef.Machine)
		}
	default:
		return fmt.Errorf("%w: unsupported architecture %q", ErrIncompatibleBuild, expectedArch)
	}
	return nil
}

// VerifyBinaryVersion runs `<path> --version` with a short timeout and confirms the reported version.
func VerifyBinaryVersion(ctx context.Context, path, expectedVersion string) error {
	vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vCtx, path, "--version").Output()
	if err != nil {
		return fmt.Errorf("staged binary failed --version check: %w", err)
	}
	got, err := ParseVersion(strings.TrimSpace(string(out)))
	if err != nil {
		return fmt.Errorf("staged binary returned invalid version %q: %w", strings.TrimSpace(string(out)), err)
	}
	want, err := ParseVersion(expectedVersion)
	if err != nil {
		return err
	}
	if Compare(got, want) != 0 {
		return fmt.Errorf("staged binary version mismatch: got %s, want %s", got.String(), want.String())
	}
	return nil
}

// TrustedDownloadURL validates that a URL uses HTTPS on an official GitHub release host.
func TrustedDownloadURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUntrustedHost, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("%w: scheme must be https", ErrUntrustedHost)
	}
	host := strings.ToLower(u.Hostname())
	if _, ok := trustedDownloadHosts[host]; !ok {
		return fmt.Errorf("%w: %s", ErrUntrustedHost, host)
	}
	if host == "github.com" && !strings.HasPrefix(u.Path, "/"+OfficialRepo+"/") {
		return fmt.Errorf("%w: path %s outside %s", ErrUntrustedHost, u.Path, OfficialRepo)
	}
	if host == "api.github.com" && !strings.HasPrefix(u.Path, "/repos/"+OfficialRepo+"/") {
		return fmt.Errorf("%w: api path %s outside %s", ErrUntrustedHost, u.Path, OfficialRepo)
	}
	return nil
}
