// Sign the exact bytes of the release manifest using the CI-only Ed25519 seed.
package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"strings"
)

func sign(manifest, public []byte, secret string) ([]byte, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(secret))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("OPENQZ_SIGNING_KEY must be a base64-encoded 32-byte Ed25519 seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	expected, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(public)))
	if err != nil || !bytes.Equal(expected, key.Public().(ed25519.PublicKey)) {
		return nil, errors.New("signing key does not match the master updater public key")
	}
	return ed25519.Sign(key, manifest), nil
}

func main() {
	public, err := os.ReadFile("Backend/internal/updater/public.key")
	if err != nil {
		log.Fatal(err)
	}
	manifest, err := os.ReadFile("dist/SHA256SUMS")
	if err != nil {
		log.Fatal(err)
	}
	signature, err := sign(manifest, public, os.Getenv("OPENQZ_SIGNING_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("dist/SHA256SUMS.sig", signature, 0644); err != nil {
		log.Fatal(err)
	}
}
