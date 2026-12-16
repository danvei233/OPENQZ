package guestservice

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCertificateIssuerRestrictsIdentityToVerifiedVMContext(t *testing.T) {
	directory := t.TempDir()
	now := time.Now()
	caPublic, caPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "OpenQZ test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caPublic, caPrivate)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caKeyDER, err := x509.MarshalPKCS8PrivateKey(caPrivate)
	if err != nil {
		t.Fatal(err)
	}

	hostPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "controller.test"},
		DNSNames: []string{"controller.test"}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	hostDER, err := x509.CreateCertificate(rand.Reader, hostTemplate, caTemplate, hostPublic, caPrivate)
	if err != nil {
		t.Fatal(err)
	}
	hostPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: hostDER})

	caPath := filepath.Join(directory, "signing-ca.pem")
	keyPath := filepath.Join(directory, "signing-key.pem")
	hostPath := filepath.Join(directory, "host.pem")
	trustPath := filepath.Join(directory, "trust.pem")
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(caPath, caPEM)
	write(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: caKeyDER}))
	write(hostPath, hostPEM)
	write(trustPath, caPEM)

	issuer, err := NewCertificateIssuer(caPath, keyPath, hostPath, trustPath)
	if err != nil {
		t.Fatal(err)
	}
	guestPublic, guestPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "guest.test"},
	}, guestPrivate)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	response, pin, err := issuer.Issue(csrPEM, 7, 42, "vm-ref-42")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(response.Certificate)
	guestCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !guestCert.PublicKey.(ed25519.PublicKey).Equal(guestPublic) {
		t.Fatal("issued certificate did not preserve the CSR public key")
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(response.CACertificate)
	if _, err := guestCert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("verify issued guest certificate: %v", err)
	}
	if len(guestCert.URIs) != 1 || guestCert.URIs[0].Scheme != "spiffe" ||
		guestCert.URIs[0].Path != "/host/7/instance/42" ||
		guestCert.URIs[0].Query().Get("providerRef") != "vm-ref-42" {
		t.Fatalf("issued certificate identity scope is incorrect: %v", guestCert.URIs)
	}
	if len(pin) != 64 || response.HostName != "controller.test" {
		t.Fatalf("unexpected issued identity metadata: pin length %d, host %q", len(pin), response.HostName)
	}
	if _, err := url.Parse(guestCert.URIs[0].String()); err != nil {
		t.Fatal(err)
	}

	if _, _, err := issuer.Issue(csrPEM, 0, 42, "vm-ref-42"); err == nil {
		t.Fatal("issuer accepted an incomplete verified VM identity")
	}
}
