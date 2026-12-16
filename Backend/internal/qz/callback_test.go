package qz

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
)

func TestVerifyCallbackSignatureChecksExactTimestamp(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	const timestamp = "1796400001"
	digest := sha1.Sum([]byte(timestamp))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signed := base64.StdEncoding.EncodeToString(signature)
	if err := VerifyCallbackSignature(publicKey, timestamp, signed); err != nil {
		t.Fatalf("valid callback signature: %v", err)
	}
	for _, tc := range []struct {
		name, timestamp, signature string
		key                        []byte
	}{
		{"changed timestamp", "1796400002", signed, publicKey},
		{"invalid base64", timestamp, "???", publicKey},
		{"wrong key", timestamp, signed, LegacyCallbackPublicKey()},
		{"invalid key", timestamp, signed, []byte("broken")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := VerifyCallbackSignature(tc.key, tc.timestamp, tc.signature); err == nil {
				t.Error("accepted invalid callback")
			}
		})
	}
}
