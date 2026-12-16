package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"openqz/guest-protocol/enrollment"
	"openqz/guest/internal/config"
	"openqz/guest/internal/transport"
)

type enrollmentState struct {
	HostName       string `json:"hostName"`
	HostCertSHA256 string `json:"hostCertSha256"`
}

func ensureEnrollment(ctx context.Context, cfg *config.Config) error {
	if cfg.EnrollmentPort == 0 {
		return nil
	}
	delay := time.Second
	for ctx.Err() == nil {
		err := enrollOnce(ctx, cfg)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errEnrollmentUnavailable) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, 30*time.Second)
	}
	return ctx.Err()
}

var errEnrollmentUnavailable = errors.New("native Guest enrollment service is unavailable")

func enrollOnce(ctx context.Context, cfg *config.Config) error {
	identityDir := filepath.Dir(cfg.PrivateKey)
	statePath := filepath.Join(identityDir, "enrollment.json")
	if data, err := os.ReadFile(statePath); err == nil {
		var state enrollmentState
		if err := json.Unmarshal(data, &state); err != nil {
			return fmt.Errorf("decode Guest enrollment state: %w", err)
		}
		cfg.HostName, cfg.HostCertSHA256 = state.HostName, state.HostCertSHA256
		if fileExists(cfg.PeerCA) && fileExists(cfg.Certificate) && fileExists(cfg.PrivateKey) {
			return nil
		}
		return errors.New("Guest enrollment state exists but its credential files are incomplete")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read Guest enrollment state: %w", err)
	}
	if cfg.HostName != "" && cfg.HostCertSHA256 != "" &&
		fileExists(cfg.PeerCA) && fileExists(cfg.Certificate) && fileExists(cfg.PrivateKey) {
		return nil
	}

	if err := os.MkdirAll(identityDir, 0700); err != nil {
		return fmt.Errorf("create Guest identity directory: %w", err)
	}
	privateKey, err := loadOrCreateGuestKey(cfg.PrivateKey)
	if err != nil {
		return err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("read hostname for Guest enrollment: %w", err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: hostname},
	}, privateKey)
	if err != nil {
		return fmt.Errorf("create Guest enrollment CSR: %w", err)
	}
	conn, _, err := transport.DialGuest(ctx, cfg.Transport, cfg.EnrollmentPort)
	if err != nil {
		slog.Warn("native Guest enrollment service unavailable", "error", err)
		return fmt.Errorf("%w: %v", errEnrollmentUnavailable, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	if err := enrollment.Write(conn, enrollment.Request{CSR: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})}); err != nil {
		slog.Warn("Guest enrollment connection failed while sending CSR", "error", err)
		return fmt.Errorf("%w: %v", errEnrollmentUnavailable, err)
	}
	var response enrollment.Response
	if err := enrollment.Read(conn, &response); err != nil {
		var networkError net.Error
		if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, io.EOF) ||
			errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &networkError) {
			slog.Warn("Guest enrollment connection closed before response", "error", err)
			return fmt.Errorf("%w: %v", errEnrollmentUnavailable, err)
		}
		return fmt.Errorf("read Guest enrollment response: %w", err)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	ca, guestCertificate, hostCertificate, err := validateEnrollmentResponse(response, privateKey)
	if err != nil {
		return err
	}
	// The host certificate pin binds subsequent TLS sessions to the same native host.
	sum := sha256.Sum256(hostCertificate.Raw)
	state := enrollmentState{HostName: response.HostName, HostCertSHA256: hex.EncodeToString(sum[:])}
	for path, value := range map[string][]byte{
		cfg.PeerCA:      ca,
		cfg.Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: guestCertificate.Raw}),
	} {
		if err := atomicWrite(path, value, 0600); err != nil {
			return fmt.Errorf("save Guest identity file: %w", err)
		}
	}
	stateBytes, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := atomicWrite(statePath, stateBytes, 0600); err != nil {
		return fmt.Errorf("save Guest enrollment state: %w", err)
	}
	cfg.HostName, cfg.HostCertSHA256 = state.HostName, state.HostCertSHA256
	return nil
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func loadOrCreateGuestKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "PRIVATE KEY" {
			return nil, errors.New("invalid Guest private key PEM")
		}
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse Guest private key: %w", err)
		}
		privateKey, ok := key.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New("Guest private key must use Ed25519")
		}
		return privateKey, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read Guest private key: %w", err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		return nil, fmt.Errorf("save Guest private key: %w", err)
	}
	return privateKey, nil
}

func validateEnrollmentResponse(response enrollment.Response, privateKey ed25519.PrivateKey) ([]byte, *x509.Certificate, *x509.Certificate, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(response.CACertificate) {
		return nil, nil, nil, errors.New("enrollment response has an invalid CA bundle")
	}
	intermediates, err := parseCertificatePool(response.SigningCertificate)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse Guest signing certificate chain: %w", err)
	}
	guestCert, err := parseSingleCertificate(response.Certificate)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse enrolled Guest certificate: %w", err)
	}
	publicKey, ok := guestCert.PublicKey.(ed25519.PublicKey)
	if !ok || !publicKey.Equal(privateKey.Public()) {
		return nil, nil, nil, errors.New("enrolled Guest certificate does not match its private key")
	}
	if _, err := guestCert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, nil, nil, fmt.Errorf("verify enrolled Guest certificate: %w", err)
	}
	hostCerts, err := parseCertificateChain(response.HostCertificate)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse enrolled host certificate: %w", err)
	}
	hostIntermediates := x509.NewCertPool()
	for _, cert := range hostCerts[1:] {
		hostIntermediates.AddCert(cert)
	}
	if response.HostName == "" {
		return nil, nil, nil, errors.New("enrollment response omitted host TLS name")
	}
	hostCert := hostCerts[0]
	if _, err := hostCert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: hostIntermediates,
		DNSName: response.HostName, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return nil, nil, nil, fmt.Errorf("verify host certificate from enrollment: %w", err)
	}
	return response.CACertificate, guestCert, hostCert, nil
}

func parseSingleCertificate(data []byte) (*x509.Certificate, error) {
	certs, err := parseCertificateChain(data)
	if err != nil {
		return nil, err
	}
	if len(certs) != 1 {
		return nil, errors.New("expected one PEM certificate")
	}
	return certs[0], nil
}

func parseCertificateChain(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for len(strings.TrimSpace(string(data))) > 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errors.New("expected PEM certificates")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
		data = rest
	}
	if len(certs) == 0 {
		return nil, errors.New("expected one PEM certificate")
	}
	return certs, nil
}

func parseCertificatePool(data []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	certs, err := parseCertificateChain(data)
	if err != nil {
		return nil, err
	}
	for _, cert := range certs {
		pool.AddCert(cert)
	}
	return pool, nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".identity-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
