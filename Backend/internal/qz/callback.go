package qz

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha1" // Required by the legacy QZ callback protocol.
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
)

const legacyPublicKey = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA39KGJloywY5qmv9Dd27h
jyrHKfonzb01sWbnbC7l6HImgHGGSVyw+VMI8SY34K2YgIBX+07qeQWFXOLgY4YB
yPqazXJWym4kI7gc/bSXy8Anda/kQcEq6Z8LA5vxB6ho98yeFBSh++Kjp7G/lINL
oAsQIxn10I7rvSOhFNWQvNFM+EXAN+3y+Q8nkxwLadli27mVJJCO1EN8GSTlgOev
C2pvua2tYRB8OPumEQgvch8+BgxhnTqUcSwRiQ20Bh8iZMpA4L7/WaMp1KcwElqC
QHZVLDPMUhfzDnV8bvP356vKhOhJq8iLvKwR3R3s70u/zrRmJp8GmxyYPcamJUED
hQIDAQAB
-----END PUBLIC KEY-----
`

// LegacyCallbackPublicKey returns the public verification key shipped in the QZ
// PHP callback controller. It is shared by nodes using that legacy protocol.
func LegacyCallbackPublicKey() []byte {
	return []byte(legacyPublicKey)
}

// VerifyCallbackSignature checks the legacy PKCS#1 v1.5 SHA-1 signature over the
// exact timestamp text. The caller checks its freshness and validates the task,
// action, and result separately; the legacy signature covers only the timestamp.
func VerifyCallbackSignature(publicKeyPEM []byte, timestamp, sign string) error {
	if timestamp == "" || sign == "" {
		return errors.New("callback timestamp and signature are required")
	}
	block, _ := pem.Decode(publicKeyPEM)
	if block == nil {
		return errors.New("invalid callback public key PEM")
	}
	var key *rsa.PublicKey
	switch block.Type {
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return fmt.Errorf("parse callback public key: %w", err)
		}
		var ok bool
		key, ok = parsed.(*rsa.PublicKey)
		if !ok {
			return errors.New("callback public key must use RSA")
		}
	case "RSA PUBLIC KEY":
		var err error
		key, err = x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return fmt.Errorf("parse callback public key: %w", err)
		}
	default:
		return errors.New("callback public key must use RSA")
	}
	signature, err := base64.StdEncoding.DecodeString(sign)
	if err != nil {
		return fmt.Errorf("decode callback signature: %w", err)
	}
	digest := sha1.Sum([]byte(timestamp))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA1, digest[:], signature); err != nil {
		return fmt.Errorf("verify callback signature: %w", err)
	}
	return nil
}
