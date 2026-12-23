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
		return nil, errors.New("UPDATE_SIGNING_KEY must be a base64-encoded 32-byte Ed25519 seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	expected, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(public)))
	if err != nil || len(expected) != ed25519.PublicKeySize {
		return nil, errors.New("invalid embedded update public key")
	}
	// The key built into every executable is authoritative. A separately
	// configured public key is an additional check, never a replacement.
	if !bytes.Equal(expected, key.Public().(ed25519.PublicKey)) {
		return nil, errors.New("UPDATE_SIGNING_KEY does not match Update/updater/public.key")
	}
	if value := os.Getenv("UPDATE_PUBLIC_KEY"); value != "" {
		configured, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
		if err != nil || !bytes.Equal(expected, configured) {
			return nil, errors.New("UPDATE_PUBLIC_KEY must match Update/updater/public.key when set")
		}
	}
	return ed25519.Sign(key, manifest), nil
}

func main() {
	public, err := os.ReadFile("Update/updater/public.key")
	if err != nil {
		log.Fatal(err)
	}
	secret := os.Getenv("UPDATE_SIGNING_KEY")
	if len(os.Args) == 2 && os.Args[1] == "--check" {
		if _, err := sign([]byte("OpenQZ publisher key check"), public, secret); err != nil {
			log.Fatal(err)
		}
		log.Print("Publisher keys match the embedded update key")
		return
	}
	manifest, err := os.ReadFile("dist/SHA256SUMS")
	if err != nil {
		log.Fatal(err)
	}
	signature, err := sign(manifest, public, secret)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("dist/SHA256SUMS.sig", signature, 0644); err != nil {
		log.Fatal(err)
	}
}
