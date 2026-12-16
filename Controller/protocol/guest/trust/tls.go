package trust

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

const protocolName = "openqz-guest"
const rescueProtocol = "openqz-rescue/2"

type Credentials struct {
	CA          string
	Certificate string
	PrivateKey  string
}

func Client(credentials Credentials, hostName, pin string) (*tls.Config, error) {
	return client(credentials, hostName, pin, protocolName)
}

func RescueClient(credentials Credentials, hostName, pin string) (*tls.Config, error) {
	return client(credentials, hostName, pin, rescueProtocol)
}

func client(credentials Credentials, hostName, pin, protocol string) (*tls.Config, error) {
	if strings.TrimSpace(hostName) == "" {
		return nil, errors.New("host_name must be configured")
	}
	cfg, roots, err := load(credentials, pin, protocol)
	if err != nil {
		return nil, err
	}
	cfg.RootCAs, cfg.ServerName = roots, hostName
	return cfg, nil
}

func Server(credentials Credentials, pin string) (*tls.Config, error) {
	return server(credentials, pin, protocolName)
}

func RescueServer(credentials Credentials, pin string) (*tls.Config, error) {
	return server(credentials, pin, rescueProtocol)
}

func server(credentials Credentials, pin, protocol string) (*tls.Config, error) {
	cfg, roots, err := load(credentials, pin, protocol)
	if err != nil {
		return nil, err
	}
	cfg.ClientCAs, cfg.ClientAuth = roots, tls.RequireAndVerifyClientCert
	return cfg, nil
}

func load(credentials Credentials, pin, protocol string) (*tls.Config, *x509.CertPool, error) {
	peerPin, err := hex.DecodeString(pin)
	if err != nil || len(peerPin) != sha256.Size {
		return nil, nil, errors.New("peer certificate fingerprint must be 64 hex digits")
	}
	pem, err := os.ReadFile(credentials.CA)
	if err != nil {
		return nil, nil, fmt.Errorf("read CA certificate: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, nil, errors.New("invalid CA certificate")
	}
	cert, err := tls.LoadX509KeyPair(credentials.Certificate, credentials.PrivateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("load local certificate and key: %w", err)
	}
	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		NextProtos:             []string{protocol},
		Certificates:           []tls.Certificate{cert},
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != protocol {
				return errors.New("guest TLS application protocol mismatch")
			}
			if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
				return errors.New("peer certificate is unverified")
			}
			got := sha256.Sum256(state.PeerCertificates[0].Raw)
			if subtle.ConstantTimeCompare(peerPin, got[:]) != 1 {
				return errors.New("peer certificate fingerprint mismatch")
			}
			return nil
		},
	}
	return cfg, roots, nil
}
