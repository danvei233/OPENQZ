package guestservice

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	hostv1 "openqz/controller/sdk/host/v1"
)

type Config struct {
	EnrolledCertificate string  `json:"enrolled_certificate,omitempty"`
	EnrolledPrivateKey  string  `json:"enrolled_private_key,omitempty"`
	EnrolledCA          string  `json:"enrolled_ca,omitempty"`
	ControlPort         uint32  `json:"control_port"`
	RescuePort          uint32  `json:"rescue_port,omitempty"`
	FilePort            uint32  `json:"file_port,omitempty"`
	EnrollmentPort      uint32  `json:"enrollment_port,omitempty"`
	PeerCA              string  `json:"peer_ca"`
	Certificate         string  `json:"certificate"`
	PrivateKey          string  `json:"private_key"`
	SigningCA           string  `json:"signing_ca,omitempty"`
	SigningKey          string  `json:"signing_key,omitempty"`
	Guests              []Guest `json:"guests"`
}

type Guest struct {
	ID          hostv1.ID             `json:"id"`
	ProviderRef hostv1.ProviderRef    `json:"provider_ref,omitempty"`
	Peer        string                `json:"peer"`
	Transport   hostv1.GuestTransport `json:"transport"`
	CertSHA256  string                `json:"cert_sha256"`
}

func LoadConfig(path string) (Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Config{}, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	const limit = 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return Config{}, err
	}
	if len(data) > limit {
		return Config{}, errors.New("guest service config exceeds size limit")
	}
	// Strict decoding catches misspelled fields before opening the listener.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("expected a single guest service configuration")
	}
	for _, value := range []*string{&cfg.PeerCA, &cfg.Certificate, &cfg.PrivateKey, &cfg.SigningCA, &cfg.SigningKey, &cfg.EnrolledCertificate, &cfg.EnrolledPrivateKey, &cfg.EnrolledCA} {
		if *value != "" && !filepath.IsAbs(*value) {
			if filepath.VolumeName(*value) != "" {
				return Config{}, errors.New("guest service credential requires an absolute or relative path")
			}
			*value = filepath.Join(filepath.Dir(abs), *value)
		}
	}
	return cfg, nil
}

func (c Config) bindings() ([]Guest, error) {
	if c.EnrolledCertificate != "" || c.EnrolledPrivateKey != "" || c.EnrolledCA != "" {
		if c.EnrolledCertificate == "" || c.EnrolledPrivateKey == "" || c.EnrolledCA == "" || c.EnrollmentPort == 0 {
			return nil, errors.New("incomplete enrolled guest trust profile")
		}
	}
	if c.ControlPort == 0 || c.ControlPort == ^uint32(0) {
		return nil, errors.New("invalid guest control port")
	}
	if c.RescuePort != 0 && (c.RescuePort == c.ControlPort || c.RescuePort == ^uint32(0)) {
		return nil, errors.New("rescue_port must differ from control_port and be a valid native port")
	}
	if c.FilePort != 0 && (c.FilePort == c.ControlPort || c.FilePort == c.RescuePort || c.FilePort == ^uint32(0)) {
		return nil, errors.New("file_port requires a separate valid native port")
	}
	if c.EnrollmentPort != 0 && (c.EnrollmentPort == c.ControlPort || c.EnrollmentPort == c.RescuePort ||
		c.EnrollmentPort == c.FilePort || c.EnrollmentPort == ^uint32(0)) {
		return nil, errors.New("enrollment_port requires a separate valid native port")
	}
	if c.EnrollmentPort != 0 && (strings.TrimSpace(c.SigningCA) == "" || strings.TrimSpace(c.SigningKey) == "") {
		return nil, errors.New("enrollment_port requires signing_ca and signing_key")
	}
	if (c.SigningCA == "") != (c.SigningKey == "") {
		return nil, errors.New("signing_ca and signing_key must be configured together")
	}
	bindings := make([]Guest, 0, len(c.Guests))
	ids := make(map[hostv1.ID]bool)
	peers := make(map[string]bool)
	pins := make(map[string]bool)
	for _, binding := range c.Guests {
		peer, err := normalizePeer(binding.Peer)
		if err != nil {
			return nil, fmt.Errorf("instance %d: %w", binding.ID, err)
		}
		pin, err := hex.DecodeString(binding.CertSHA256)
		if err != nil || len(pin) != 32 {
			return nil, fmt.Errorf("instance %d: invalid guest certificate fingerprint", binding.ID)
		}
		binding.Peer, binding.CertSHA256 = peer, hex.EncodeToString(pin)
		if binding.ID <= 0 || ids[binding.ID] || peers[peer] || pins[binding.CertSHA256] {
			return nil, fmt.Errorf("instance %d: invalid or duplicate instance ID, peer or guest certificate", binding.ID)
		}
		if binding.Transport != hostv1.GuestVSock && binding.Transport != hostv1.GuestHVSocket {
			return nil, fmt.Errorf("instance %d: invalid guest transport", binding.ID)
		}
		ids[binding.ID], peers[peer], pins[binding.CertSHA256] = true, true, true
		bindings = append(bindings, binding)
	}
	if len(bindings) == 0 && c.EnrollmentPort == 0 {
		return nil, errors.New("at least one guest binding is required")
	}
	return bindings, nil
}
