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
	t.Setenv("UPDATE_PUBLIC_KEY", encode(public))
	sig, err := sign(manifest, pinned, seed)
	if err != nil || len(sig) != 64 || !ed25519.Verify(public, manifest, sig) {
		t.Fatalf("unexpected signature: %v", err)
	}
	if ed25519.Verify(public, manifest[1:], sig) {
		t.Fatal("accepted altered manifest")
	}
	t.Setenv("UPDATE_PUBLIC_KEY", "")
	if sig, err := sign(manifest, pinned, seed); err != nil || !ed25519.Verify(public, manifest, sig) {
		t.Fatalf("missing optional CI public key should use the embedded key: %v", err)
	}
	if _, err := sign(manifest, pinned, encode(make([]byte, 32))); err == nil {
		t.Fatal("accepted a different signing key without the optional CI public key")
	}
	t.Setenv("UPDATE_PUBLIC_KEY", encode(public))
	for _, invalid := range []string{"", "!!!", encode(private), encode(make([]byte, 32))} {
		if _, err := sign(manifest, pinned, invalid); err == nil {
			t.Fatal("accepted invalid or unpinned signing key")
		}
		if invalid == "" {
			continue
		}
		t.Setenv("UPDATE_PUBLIC_KEY", invalid)
		if _, err := sign(manifest, pinned, seed); err == nil {
			t.Fatal("ignored invalid UPDATE_PUBLIC_KEY")
		}
		t.Setenv("UPDATE_PUBLIC_KEY", encode(public))
	}
	if _, err := sign(manifest, []byte(encode(make([]byte, 32))), seed); err == nil {
		t.Fatal("accepted a CI key not embedded in the binaries")
	}
}
