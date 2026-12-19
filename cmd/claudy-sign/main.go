package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		die(err)
		fmt.Printf("CLAUDY_RELEASE_SIGNING_KEY=%s\n", base64.StdEncoding.EncodeToString(priv))
		fmt.Printf("CLAUDY_RELEASE_PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
	case "pubkey":
		priv := readPrivateKey()
		pub := priv.Public().(ed25519.PublicKey)
		fmt.Print(base64.StdEncoding.EncodeToString(pub))
	case "sign":
		if len(os.Args) < 3 {
			usage()
		}
		priv := readPrivateKey()
		data, err := os.ReadFile(os.Args[2])
		die(err)
		sig := ed25519.Sign(priv, data)
		outPath := os.Args[2] + ".sig"
		die(os.WriteFile(outPath, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644))
	case "verify":
		if len(os.Args) < 5 {
			usage()
		}
		data, err := os.ReadFile(os.Args[2])
		die(err)
		sigB64, err := os.ReadFile(os.Args[3])
		die(err)
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
		die(err)
		pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Args[4]))
		die(err)
		if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
			fmt.Fprintln(os.Stderr, "signature verification failed")
			os.Exit(1)
		}
		fmt.Println("signature verified")
	default:
		usage()
	}
}

func readPrivateKey() ed25519.PrivateKey {
	raw := strings.TrimSpace(os.Getenv("CLAUDY_RELEASE_SIGNING_KEY"))
	if raw == "" {
		fmt.Fprintln(os.Stderr, "CLAUDY_RELEASE_SIGNING_KEY environment variable is required")
		os.Exit(1)
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	die(err)
	if len(b) != ed25519.PrivateKeySize {
		fmt.Fprintf(os.Stderr, "invalid Ed25519 private key length: %d\n", len(b))
		os.Exit(1)
	}
	return ed25519.PrivateKey(b)
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: claudy-sign <keygen|pubkey|sign <file>|verify <file> <sigfile> <pubkey-b64>>")
	os.Exit(2)
}
