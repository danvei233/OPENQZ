package guestservice

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"strings"
	"time"

	"openqz/guest-protocol/enrollment"
)

type CertificateIssuer struct {
	caCert      *x509.Certificate
	caKey       crypto.Signer
	trustPEM    []byte
	signingPEM  []byte
	hostCertPEM []byte
	hostName    string
}

func (i *CertificateIssuer) Bundle(certificate []byte) enrollment.Response {
	return enrollment.Response{Certificate: certificate, CACertificate: i.trustPEM, SigningCertificate: i.signingPEM,
		HostCertificate: i.hostCertPEM, HostName: i.hostName}
}

func (i *CertificateIssuer) Current(certPEM string) bool {
	b, _ := pem.Decode([]byte(certPEM))
	if b == nil {
		return false
	}
	cert, err := x509.ParseCertificate(b.Bytes)
	return err == nil && cert.CheckSignatureFrom(i.caCert) == nil && cert.NotAfter.Equal(i.caCert.NotAfter)
}

func NewCertificateIssuer(caPath, keyPath, hostCertPath, trustPath string) (*CertificateIssuer, error) {
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("read guest signing CA: %w", err)
	}
	caBlock, caRest := pem.Decode(caPEM)
	if caBlock == nil || caBlock.Type != "CERTIFICATE" {
		return nil, errors.New("guest signing CA file must contain a certificate")
	}
	signingIntermediates, err := certificatePool(caRest)
	if err != nil {
		return nil, fmt.Errorf("parse guest signing CA chain: %w", err)
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse guest signing CA: %w", err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read guest signing key: %w", err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, errors.New("guest signing key is not PEM encoded")
	}
	keyValue, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse guest signing key: %w", err)
	}
	signer, ok := keyValue.(crypto.Signer)
	if !ok || !caCert.IsCA || !caCert.BasicConstraintsValid || caCert.KeyUsage&x509.KeyUsageCertSign == 0 ||
		!publicKeysEqual(caCert.PublicKey, signer.Public()) {
		return nil, errors.New("guest signing certificate and key are not a matching CA pair")
	}
	now := time.Now()
	if now.Before(caCert.NotBefore) || !now.Before(caCert.NotAfter) {
		return nil, errors.New("guest signing CA is outside its validity period")
	}
	trustPEM, err := os.ReadFile(trustPath)
	if err != nil {
		return nil, fmt.Errorf("read GuestService trust CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(trustPEM) {
		return nil, errors.New("GuestService trust CA bundle has no valid certificates")
	}
	if _, err := caCert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: signingIntermediates,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return nil, fmt.Errorf("verify guest signing CA: %w", err)
	}
	hostCertPEM, err := os.ReadFile(hostCertPath)
	if err != nil {
		return nil, fmt.Errorf("read GuestService host certificate: %w", err)
	}
	hostBlock, hostRest := pem.Decode(hostCertPEM)
	if hostBlock == nil || hostBlock.Type != "CERTIFICATE" {
		return nil, errors.New("GuestService host certificate file must contain a certificate")
	}
	hostIntermediates, err := certificatePool(hostRest)
	if err != nil {
		return nil, fmt.Errorf("parse GuestService host certificate chain: %w", err)
	}
	hostCert, err := x509.ParseCertificate(hostBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse GuestService host certificate: %w", err)
	}
	if _, err := hostCert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: hostIntermediates,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return nil, fmt.Errorf("verify GuestService host certificate: %w", err)
	}
	hostName := ""
	if len(hostCert.DNSNames) > 0 {
		hostName = hostCert.DNSNames[0]
	}
	if strings.TrimSpace(hostName) == "" {
		return nil, errors.New("GuestService host certificate requires a DNS SAN")
	}
	return &CertificateIssuer{caCert: caCert, caKey: signer, trustPEM: trustPEM,
		signingPEM: caPEM, hostCertPEM: hostCertPEM, hostName: hostName}, nil
}

func certificatePool(data []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	for len(strings.TrimSpace(string(data))) > 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errors.New("expected PEM certificates")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		pool.AddCert(certificate)
		data = rest
	}
	return pool, nil
}

func (i *CertificateIssuer) Issue(csrPEM []byte, hostID, instanceID int64, providerRef string) (enrollment.Response, string, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return enrollment.Response{}, "", errors.New("guest must send a PEM encoded certificate request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return enrollment.Response{}, "", fmt.Errorf("parse Guest CSR: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return enrollment.Response{}, "", fmt.Errorf("verify Guest CSR: %w", err)
	}
	if _, ok := csr.PublicKey.(ed25519.PublicKey); !ok {
		return enrollment.Response{}, "", errors.New("guest certificate request must use an Ed25519 key")
	}
	if hostID <= 0 || instanceID <= 0 || strings.TrimSpace(providerRef) == "" {
		return enrollment.Response{}, "", errors.New("verified VM identity is incomplete")
	}
	uri := &url.URL{Scheme: "spiffe", Host: "openqz", Path: fmt.Sprintf("/host/%d/instance/%d", hostID, instanceID),
		RawQuery: url.Values{"providerRef": []string{providerRef}}.Encode()}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return enrollment.Response{}, "", err
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	now := time.Now()
	notAfter := i.caCert.NotAfter
	certificate := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: fmt.Sprintf("OpenQZ Guest %d", instanceID)},
		NotBefore:    now.Add(-5 * time.Minute), NotAfter: notAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:        []*url.URL{uri},
	}
	der, err := x509.CreateCertificate(rand.Reader, certificate, i.caCert, csr.PublicKey, i.caKey)
	if err != nil {
		return enrollment.Response{}, "", fmt.Errorf("issue Guest certificate: %w", err)
	}
	sum := sha256.Sum256(der)
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return i.Bundle(certificatePEM), hex.EncodeToString(sum[:]), nil
}

func publicKeysEqual(left, right any) bool {
	leftDER, leftErr := x509.MarshalPKIXPublicKey(left)
	rightDER, rightErr := x509.MarshalPKIXPublicKey(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftDER, rightDER)
}
