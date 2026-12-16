// Package hostwire defines the controller enrollment and monitoring wire format.
package hostwire

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"
)

const (
	Version      = 1
	MaxMessage   = 512 << 10
	Enrollment   = "/api/v1/controller/enrollment"
	Proof        = "/api/v1/controller/enrollment/proof"
	Channel      = "/api/v1/controller/channel"
	Heartbeat    = 15 * time.Second
	OnlineWindow = 45 * time.Second
)

type Offer struct {
	PublicKey string `json:"publicKey"`
	Name      string `json:"name"`
	Platform  string `json:"platform"`
}

type Pairing struct {
	Code      string    `json:"code"`
	Token     string    `json:"token"`
	Master    string    `json:"master"`
	PairingID int64     `json:"pairingId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Claim struct {
	PairingID int64 `json:"pairingId"`
	HostID    int64 `json:"hostId,omitempty"`
}

type Binding struct {
	HostID int64  `json:"hostId"`
	Epoch  int64  `json:"epoch"`
	Master string `json:"master"`
}

type Sample struct {
	At        time.Time       `json:"at"`
	Host      json.RawMessage `json:"host,omitempty"`
	Instances json.RawMessage `json:"instances,omitempty"`
	HostError string          `json:"hostError,omitempty"`
	VMsError  string          `json:"instancesError,omitempty"`
}

type Message struct {
	Version   int        `json:"version"`
	Kind      string     `json:"kind"`
	Challenge string     `json:"challenge,omitempty"`
	Binding   Binding    `json:"binding,omitempty"`
	Signature string     `json:"signature,omitempty"`
	RequestID string     `json:"requestId,omitempty"`
	Sample    *Sample    `json:"sample,omitempty"`
	Operation *Operation `json:"operation,omitempty"`
	Outcome   *Outcome   `json:"outcome,omitempty"`
}

func Random() (string, error) {
	p := make([]byte, 32)
	_, err := rand.Read(p)
	return Encode(p), err
}

func Encode(p []byte) string { return base64.RawURLEncoding.EncodeToString(p) }
func Decode(s string, size int) ([]byte, error) {
	p, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(p) != size || Encode(p) != s {
		return nil, errors.New("invalid credential format")
	}
	return p, nil
}

func (p Pairing) Proof() []byte {
	return transcript("enrollment", p.Master, strconv.FormatInt(p.PairingID, 10), p.Token)
}

func (b Binding) Proof(challenge, purpose string) []byte {
	return transcript("channel", b.Master, strconv.FormatInt(b.HostID, 10), strconv.FormatInt(b.Epoch, 10), purpose, challenge)
}

func transcript(purpose string, fields ...string) []byte {
	data, _ := json.Marshal(append([]string{"openqz-host-v1", purpose}, fields...))
	return data
}

func Check(publicKey string, proof []byte, signature string) bool {
	key, keyErr := Decode(publicKey, ed25519.PublicKeySize)
	sig, sigErr := Decode(signature, ed25519.SignatureSize)
	return keyErr == nil && sigErr == nil && ed25519.Verify(key, proof, sig)
}

func Strict(data []byte, v any) error {
	if len(data) > MaxMessage {
		return errors.New("host message exceeds 512 KiB")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected a single JSON value")
	}
	return nil
}
