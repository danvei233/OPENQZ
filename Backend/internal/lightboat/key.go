package lightboat

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

type KeyStatus struct {
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"`
	digest  string
}

func keyDigest(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

func ValidKey(key string) bool {
	return len(key) >= 24 && strings.TrimSpace(key) == key && !strings.ContainsAny(key, "\r\n\x00")
}

func (k KeyStatus) Accepts(key string) bool {
	return k.Enabled && subtle.ConstantTimeCompare([]byte(k.digest), []byte(keyDigest(key))) == 1
}

func (s *Service) KeyStatus(ctx context.Context, env string) (KeyStatus, error) {
	digest, found, err := s.repo.LightboatDigest(ctx)
	if err != nil {
		return KeyStatus{}, err
	}
	if found {
		return KeyStatus{Enabled: digest != "", Source: "panel", digest: digest}, nil
	}
	if ValidKey(env) {
		return KeyStatus{Enabled: true, Source: "environment", digest: keyDigest(env)}, nil
	}
	return KeyStatus{Source: "none"}, nil
}

func (s *Service) SetKey(ctx context.Context, key string) error {
	digest := ""
	if key != "" {
		digest = keyDigest(key)
	}
	return s.repo.SaveLightboatDigest(ctx, digest)
}
