package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
)

const (
	COSEAlgES256 = -7
	COSEAlgEdDSA = -8
	COSEAlgRS256 = -257
)

type WebAuthnClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

type VerifiedRegistration struct {
	CredentialID  string
	PublicKeySPKI []byte
	Alg           int
	SignCount     uint32
}

// GenerateWebAuthnChallenge creates a 32-byte cryptographically random base64url challenge.
func GenerateWebAuthnChallenge() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// VerifyWebAuthnRegistration validates a WebAuthn attestation response from navigator.credentials.create
// and returns the verified credential ID, SPKI public key, COSE algorithm, and initial sign count.
func VerifyWebAuthnRegistration(clientDataJSON, attestationObject []byte, expectedChallenge, expectedOrigin, expectedRPID string) (VerifiedRegistration, error) {
	if err := verifyClientData(clientDataJSON, "webauthn.create", expectedChallenge, expectedOrigin); err != nil {
		return VerifiedRegistration{}, err
	}
	top, rest, err := decodeCBOR(attestationObject)
	if err != nil || len(rest) != 0 {
		return VerifiedRegistration{}, errors.New("invalid attestationObject CBOR")
	}
	topMap, ok := top.(map[any]any)
	if !ok {
		return VerifiedRegistration{}, errors.New("attestationObject is not a CBOR map")
	}
	authData, ok := topMap["authData"].([]byte)
	if !ok || len(authData) < 55 {
		return VerifiedRegistration{}, errors.New("missing or truncated authData")
	}

	if err := verifyRPIDHash(authData[:32], expectedRPID); err != nil {
		return VerifiedRegistration{}, err
	}
	flags := authData[32]
	if flags&0x01 == 0 {
		return VerifiedRegistration{}, errors.New("user presence flag not set")
	}
	if flags&0x40 == 0 {
		return VerifiedRegistration{}, errors.New("attested credential data flag not set")
	}
	signCount := binary.BigEndian.Uint32(authData[33:37])

	// authData layout after byte 37: 16-byte AAGUID + 2-byte credIdLen + credId + COSE key
	credLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if credLen <= 0 || credLen > 1024 || 55+credLen >= len(authData) {
		return VerifiedRegistration{}, errors.New("invalid credential id length")
	}
	credIDBytes := authData[55 : 55+credLen]
	coseBytes := authData[55+credLen:]

	pubKey, alg, err := parseCOSEPublicKey(coseBytes)
	if err != nil {
		return VerifiedRegistration{}, err
	}
	spki, err := x509.MarshalPKIXPublicKey(pubKey)
	if err != nil {
		return VerifiedRegistration{}, fmt.Errorf("marshal public key: %w", err)
	}

	return VerifiedRegistration{
		CredentialID:  base64.RawURLEncoding.EncodeToString(credIDBytes),
		PublicKeySPKI: spki,
		Alg:           alg,
		SignCount:     signCount,
	}, nil
}

// VerifyWebAuthnAssertion validates a WebAuthn assertion response from navigator.credentials.get
// and returns the new sign count (enforcing monotonic counter when non-zero).
func VerifyWebAuthnAssertion(clientDataJSON, authData, signature, pubKeySPKI []byte, alg int, prevSignCount uint32, expectedChallenge, expectedOrigin, expectedRPID string) (uint32, error) {
	if err := verifyClientData(clientDataJSON, "webauthn.get", expectedChallenge, expectedOrigin); err != nil {
		return 0, err
	}
	if len(authData) < 37 {
		return 0, errors.New("truncated authenticatorData")
	}
	if err := verifyRPIDHash(authData[:32], expectedRPID); err != nil {
		return 0, err
	}
	if authData[32]&0x01 == 0 {
		return 0, errors.New("user presence flag not set")
	}
	// Passwordless sign-in uses passkey as sole factor, so require User Verification (UV = 0x04).
	if authData[32]&0x04 == 0 {
		return 0, errors.New("user verification flag not set")
	}
	newCount := binary.BigEndian.Uint32(authData[33:37])
	if (prevSignCount > 0 || newCount > 0) && newCount <= prevSignCount {
		return 0, errors.New("authenticator sign count did not advance")
	}

	pub, err := x509.ParsePKIXPublicKey(pubKeySPKI)
	if err != nil {
		return 0, fmt.Errorf("parse stored public key: %w", err)
	}

	clientHash := sha256.Sum256(clientDataJSON)
	signed := make([]byte, len(authData)+len(clientHash))
	copy(signed, authData)
	copy(signed[len(authData):], clientHash[:])

	switch alg {
	case COSEAlgES256:
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return 0, errors.New("public key type mismatch for ES256")
		}
		digest := sha256.Sum256(signed)
		if !ecdsa.VerifyASN1(ecPub, digest[:], signature) {
			return 0, errors.New("invalid ES256 signature")
		}
	case COSEAlgRS256:
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return 0, errors.New("public key type mismatch for RS256")
		}
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], signature); err != nil {
			return 0, errors.New("invalid RS256 signature")
		}
	case COSEAlgEdDSA:
		edPub, ok := pub.(ed25519.PublicKey)
		if !ok {
			return 0, errors.New("public key type mismatch for EdDSA")
		}
		if !ed25519.Verify(edPub, signed, signature) {
			return 0, errors.New("invalid EdDSA signature")
		}
	default:
		return 0, fmt.Errorf("unsupported WebAuthn algorithm %d", alg)
	}

	return newCount, nil
}

func verifyClientData(raw []byte, wantType, wantChallenge, wantOrigin string) error {
	var cd WebAuthnClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return errors.New("invalid clientDataJSON")
	}
	if cd.Type != wantType {
		return errors.New("unexpected WebAuthn ceremony type")
	}
	if !ConstantTimeEqual(wantChallenge, cd.Challenge) {
		return errors.New("WebAuthn challenge mismatch")
	}
	if cd.CrossOrigin {
		return errors.New("cross-origin WebAuthn ceremonies are not allowed")
	}
	if !ConstantTimeEqual(wantOrigin, cd.Origin) {
		return fmt.Errorf("WebAuthn origin mismatch: got %q want %q", cd.Origin, wantOrigin)
	}
	return nil
}

func verifyRPIDHash(got []byte, rpID string) error {
	want := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(got, want[:]) != 1 {
		return errors.New("RP ID hash mismatch")
	}
	return nil
}

func parseCOSEPublicKey(coseBytes []byte) (crypto.PublicKey, int, error) {
	val, _, err := decodeCBOR(coseBytes)
	if err != nil {
		return nil, 0, fmt.Errorf("decode COSE key: %w", err)
	}
	m, ok := val.(map[any]any)
	if !ok {
		return nil, 0, errors.New("COSE key is not a map")
	}
	kty, ok := cborInt(m[int64(1)])
	if !ok {
		return nil, 0, errors.New("COSE key missing kty")
	}
	alg, ok := cborInt(m[int64(3)])
	if !ok {
		return nil, 0, errors.New("COSE key missing alg")
	}

	switch {
	case kty == 2 && alg == COSEAlgES256:
		crv, _ := cborInt(m[int64(-1)])
		xBytes, okX := m[int64(-2)].([]byte)
		yBytes, okY := m[int64(-3)].([]byte)
		if crv != 1 || !okX || !okY || len(xBytes) != 32 || len(yBytes) != 32 {
			return nil, 0, errors.New("invalid ES256 COSE key parameters")
		}
		x := new(big.Int).SetBytes(xBytes)
		y := new(big.Int).SetBytes(yBytes)
		curve := elliptic.P256()
		if !curve.IsOnCurve(x, y) {
			return nil, 0, errors.New("ES256 public key point is not on P-256 curve")
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, COSEAlgES256, nil

	case kty == 3 && alg == COSEAlgRS256:
		nBytes, okN := m[int64(-1)].([]byte)
		eBytes, okE := m[int64(-2)].([]byte)
		if !okN || !okE || len(nBytes) < 256 || len(nBytes) > 1024 || len(eBytes) == 0 || len(eBytes) > 4 {
			return nil, 0, errors.New("invalid RS256 COSE key parameters")
		}
		n := new(big.Int).SetBytes(nBytes)
		if n.BitLen() < 2048 || n.BitLen() > 8192 {
			return nil, 0, errors.New("RSA modulus bit length out of range (2048..8192)")
		}
		eBig := new(big.Int).SetBytes(eBytes)
		if !eBig.IsInt64() {
			return nil, 0, errors.New("invalid RSA exponent")
		}
		eVal := eBig.Int64()
		if eVal < 3 || eVal%2 == 0 || eVal > math.MaxInt32 {
			return nil, 0, errors.New("invalid RSA exponent")
		}
		return &rsa.PublicKey{N: n, E: int(eVal)}, COSEAlgRS256, nil

	case kty == 1 && alg == COSEAlgEdDSA:
		crv, _ := cborInt(m[int64(-1)])
		xBytes, okX := m[int64(-2)].([]byte)
		if crv != 6 || !okX || len(xBytes) != ed25519.PublicKeySize {
			return nil, 0, errors.New("invalid EdDSA COSE key parameters")
		}
		pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
		copy(pub, xBytes)
		return pub, COSEAlgEdDSA, nil

	default:
		return nil, 0, fmt.Errorf("unsupported COSE key type=%d alg=%d", kty, alg)
	}
}

func cborInt(v any) (int, bool) {
	switch n := v.(type) {
	case int64:
		return int(n), true
	case uint64:
		return int(n), true
	default:
		return 0, false
	}
}

// Minimal RFC 8949 CBOR decoder covering WebAuthn attestationObject and COSE keys.
func decodeCBOR(data []byte) (any, []byte, error) {
	return decodeCBORDepth(data, 0)
}

func decodeCBORDepth(data []byte, depth int) (any, []byte, error) {
	if depth > 16 || len(data) == 0 {
		return nil, nil, errors.New("invalid or deeply nested CBOR")
	}
	ib := data[0]
	major := ib >> 5
	ai := ib & 0x1f
	rest := data[1:]

	readArg := func() (uint64, error) {
		switch {
		case ai < 24:
			return uint64(ai), nil
		case ai == 24:
			if len(rest) < 1 {
				return 0, errors.New("truncated CBOR uint8")
			}
			v := uint64(rest[0])
			rest = rest[1:]
			return v, nil
		case ai == 25:
			if len(rest) < 2 {
				return 0, errors.New("truncated CBOR uint16")
			}
			v := uint64(binary.BigEndian.Uint16(rest[:2]))
			rest = rest[2:]
			return v, nil
		case ai == 26:
			if len(rest) < 4 {
				return 0, errors.New("truncated CBOR uint32")
			}
			v := uint64(binary.BigEndian.Uint32(rest[:4]))
			rest = rest[4:]
			return v, nil
		case ai == 27:
			if len(rest) < 8 {
				return 0, errors.New("truncated CBOR uint64")
			}
			v := binary.BigEndian.Uint64(rest[:8])
			rest = rest[8:]
			return v, nil
		default:
			return 0, errors.New("unsupported CBOR additional info")
		}
	}

	switch major {
	case 0: // unsigned int
		v, err := readArg()
		if err != nil || v > math.MaxInt64 {
			return nil, nil, errors.New("invalid CBOR unsigned int")
		}
		return int64(v), rest, nil
	case 1: // negative int
		v, err := readArg()
		if err != nil || v > math.MaxInt64 {
			return nil, nil, errors.New("invalid CBOR negative int")
		}
		return -1 - int64(v), rest, nil
	case 2: // byte string
		n, err := readArg()
		if err != nil || n > uint64(len(rest)) {
			return nil, nil, errors.New("truncated CBOR bytes")
		}
		out := make([]byte, n)
		copy(out, rest[:n])
		return out, rest[n:], nil
	case 3: // text string
		n, err := readArg()
		if err != nil || n > uint64(len(rest)) {
			return nil, nil, errors.New("truncated CBOR string")
		}
		return string(rest[:n]), rest[n:], nil
	case 4: // array
		n, err := readArg()
		if err != nil || n > 1024 || n > uint64(len(rest)) {
			return nil, nil, errors.New("invalid CBOR array length")
		}
		arr := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			item, r, err := decodeCBORDepth(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			arr = append(arr, item)
			rest = r
		}
		return arr, rest, nil
	case 5: // map
		n, err := readArg()
		if err != nil || n > 1024 || n > uint64(len(rest)/2) {
			return nil, nil, errors.New("invalid CBOR map length")
		}
		m := make(map[any]any, n)
		for i := uint64(0); i < n; i++ {
			k, r1, err := decodeCBORDepth(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			// Guard against runtime panic on unhashable CBOR map keys ([]byte, []any, map).
			switch k.(type) {
			case string, int64, bool:
			default:
				return nil, nil, errors.New("unsupported CBOR map key type")
			}
			v, r2, err := decodeCBORDepth(r1, depth+1)
			if err != nil {
				return nil, nil, err
			}
			m[k] = v
			rest = r2
		}
		return m, rest, nil
	case 7: // simple values (false, true, null)
		switch ai {
		case 20:
			return false, rest, nil
		case 21:
			return true, rest, nil
		case 22:
			return nil, rest, nil
		default:
			return nil, nil, errors.New("unsupported CBOR simple value")
		}
	default:
		return nil, nil, errors.New("unsupported CBOR major type")
	}
}
