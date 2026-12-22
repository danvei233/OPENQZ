package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"
)

func TestSignPinnedRelease(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.StdEncoding.EncodeToString
	seed := encode(private.Seed())
	pinned := []byte(encode(public) + "\n")
	manifest := []byte("# OpenQZ v1.2.3-beta.4\n0123456789  fixture.gz\n")
	sig, err := sign(manifest, pinned, seed)
	if err != nil || len(sig) != 64 || !ed25519.Verify(public, manifest, sig) {
		t.Fatalf("unexpected signature: %v", err)
	}
	if ed25519.Verify(public, manifest[1:], sig) {
		t.Fatal("accepted altered manifest")
	}
	for _, invalid := range []string{"", "!!!", encode(private), encode(make([]byte, 32))} {
		if _, err := sign(manifest, pinned, invalid); err == nil {
			t.Fatal("accepted invalid or unpinned signing key")
		}
	}
}
