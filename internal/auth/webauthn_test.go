package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestWebAuthnES256RegistrationAndAssertion(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	rpID := "cdn.luxora.lol"
	origin := "https://cdn.luxora.lol"
	challenge, err := GenerateWebAuthnChallenge()
	if err != nil {
		t.Fatal(err)
	}

	// Build COSE P-256 map: {1: 2, 3: -7, -1: 1, -2: x(32), -3: y(32)}
	xPad := make([]byte, 32)
	yPad := make([]byte, 32)
	priv.X.FillBytes(xPad)
	priv.Y.FillBytes(yPad)

	var cose bytes.Buffer
	cose.WriteByte(0xa5)           // map(5)
	cose.Write([]byte{0x01, 0x02}) // 1: 2 (EC2)
	cose.Write([]byte{0x03, 0x26}) // 3: -7 (ES256)
	cose.Write([]byte{0x20, 0x01}) // -1: 1 (P-256)
	cose.Write([]byte{0x21, 0x58, 32})
	cose.Write(xPad)
	cose.Write([]byte{0x22, 0x58, 32})
	cose.Write(yPad)

	credID := []byte("cred-touchid-001")
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x41) // UP | AT
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], 1)
	authData.Write(sc[:])
	authData.Write(make([]byte, 16)) // AAGUID
	var cl [2]byte
	binary.BigEndian.PutUint16(cl[:], uint16(len(credID)))
	authData.Write(cl[:])
	authData.Write(credID)
	authData.Write(cose.Bytes())

	// attestationObject CBOR map: {"fmt": "none", "authData": <bytes>}
	var attObj bytes.Buffer
	attObj.WriteByte(0xa2)
	attObj.WriteByte(0x63)
	attObj.WriteString("fmt")
	attObj.WriteByte(0x64)
	attObj.WriteString("none")
	attObj.WriteByte(0x68)
	attObj.WriteString("authData")
	ad := authData.Bytes()
	attObj.Write([]byte{0x59, byte(len(ad) >> 8), byte(len(ad))})
	attObj.Write(ad)

	regClientData, _ := json.Marshal(WebAuthnClientData{
		Type:      "webauthn.create",
		Challenge: challenge,
		Origin:    origin,
	})

	reg, err := VerifyWebAuthnRegistration(regClientData, attObj.Bytes(), challenge, origin, rpID)
	if err != nil {
		t.Fatalf("registration verify failed: %v", err)
	}
	if reg.Alg != COSEAlgES256 || reg.SignCount != 1 {
		t.Fatalf("unexpected registration result: alg=%d count=%d", reg.Alg, reg.SignCount)
	}

	// Now build assertion with signCount = 2.
	loginChallenge, _ := GenerateWebAuthnChallenge()
	loginClientData, _ := json.Marshal(WebAuthnClientData{
		Type:      "webauthn.get",
		Challenge: loginChallenge,
		Origin:    origin,
	})
	var getAuth bytes.Buffer
	getAuth.Write(rpHash[:])
	getAuth.WriteByte(0x05) // UP | UV
	binary.BigEndian.PutUint32(sc[:], 2)
	getAuth.Write(sc[:])

	cdHash := sha256.Sum256(loginClientData)
	signed := append(append([]byte{}, getAuth.Bytes()...), cdHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	newCount, err := VerifyWebAuthnAssertion(loginClientData, getAuth.Bytes(), sig, reg.PublicKeySPKI, reg.Alg, reg.SignCount, loginChallenge, origin, rpID)
	if err != nil {
		t.Fatalf("assertion verify failed: %v", err)
	}
	if newCount != 2 {
		t.Fatalf("expected signCount=2, got %d", newCount)
	}

	// Replaying with stale signCount=2 must fail (clone protection).
	if _, err := VerifyWebAuthnAssertion(loginClientData, getAuth.Bytes(), sig, reg.PublicKeySPKI, reg.Alg, 2, loginChallenge, origin, rpID); err == nil {
		t.Fatal("expected signCount rollback rejection")
	}
	// Wrong origin must fail.
	if _, err := VerifyWebAuthnAssertion(loginClientData, getAuth.Bytes(), sig, reg.PublicKeySPKI, reg.Alg, 1, loginChallenge, "https://evil.example", rpID); err == nil {
		t.Fatal("expected origin mismatch rejection")
	}
	// Missing UV flag (0x01 without 0x04) must fail for passwordless login.
	noUVAuth := append([]byte{}, getAuth.Bytes()...)
	noUVAuth[32] = 0x01
	if _, err := VerifyWebAuthnAssertion(loginClientData, noUVAuth, sig, reg.PublicKeySPKI, reg.Alg, 1, loginChallenge, origin, rpID); err == nil {
		t.Fatal("expected UV-missing assertion rejection")
	}
	// crossOrigin=true must fail.
	crossOriginCD, _ := json.Marshal(WebAuthnClientData{
		Type:        "webauthn.get",
		Challenge:   loginChallenge,
		Origin:      origin,
		CrossOrigin: true,
	})
	if _, err := VerifyWebAuthnAssertion(crossOriginCD, getAuth.Bytes(), sig, reg.PublicKeySPKI, reg.Alg, 1, loginChallenge, origin, rpID); err == nil {
		t.Fatal("expected crossOrigin rejection")
	}
}

func TestWebAuthnCBORUnhashableMapKeyNoPanic(t *testing.T) {
	// CBOR map with []byte key: { h'00': 0 } = 0xa1 0x41 0x00 0x00
	malicious := []byte{0xa1, 0x41, 0x00, 0x00}
	cd, _ := json.Marshal(WebAuthnClientData{
		Type:      "webauthn.create",
		Challenge: "abc",
		Origin:    "https://cdn.example.com",
	})
	if _, err := VerifyWebAuthnRegistration(cd, malicious, "abc", "https://cdn.example.com", "cdn.example.com"); err == nil {
		t.Fatal("expected error for CBOR map with unhashable byte-string key")
	}
}
