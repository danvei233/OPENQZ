package guestservice

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/trust"
)

func TestRegisterVerifiedGuestIsIdempotentAndRejectsIdentityReuse(t *testing.T) {
	credentials, pin := registrationCredentials(t)
	service, err := New(Config{
		ControlPort: 1000,
		PeerCA:      credentials.CA, Certificate: credentials.Certificate, PrivateKey: credentials.PrivateKey,
		Guests: []Guest{{ID: 1, Peer: registrationPeer(), Transport: nativeGuestTransport(), CertSHA256: pin}},
	})
	if err != nil {
		t.Fatal(err)
	}

	guest := Guest{ID: 2, Peer: registrationPeerTwo(), ProviderRef: "vm-two", Transport: nativeGuestTransport(), CertSHA256: secondRegistrationPin()}
	if err := service.Register(guest); err != nil {
		t.Fatal(err)
	}
	if err := service.Register(guest); err != nil {
		t.Fatalf("same registration should be idempotent: %v", err)
	}
	if got := len(service.Snapshot()); got != 2 {
		t.Fatalf("registered guest count = %d, want 2", got)
	}

	changed := guest
	changed.ProviderRef = "different-provider"
	if err := service.Register(changed); err == nil {
		t.Fatal("accepted a changed provider identity")
	}
	collision := guest
	collision.ID = 3
	if err := service.Register(collision); err == nil {
		t.Fatal("accepted reuse of a guest certificate")
	}
}

func registrationCredentials(t *testing.T) (trust.Credentials, string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, typ string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	caPublic, caPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "registration-test-ca"},
		NotBefore: now, NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caPublic, caPrivate)
	if err != nil {
		t.Fatal(err)
	}
	hostPublic, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "registration-test-host"},
		NotBefore: now, NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	hostDER, err := x509.CreateCertificate(rand.Reader, hostTemplate, caTemplate, hostPublic, caPrivate)
	if err != nil {
		t.Fatal(err)
	}
	hostKeyDER, err := x509.MarshalPKCS8PrivateKey(hostPrivate)
	if err != nil {
		t.Fatal(err)
	}
	return trust.Credentials{
		CA:          write("ca.pem", "CERTIFICATE", caDER),
		Certificate: write("host.pem", "CERTIFICATE", hostDER),
		PrivateKey:  write("host.key", "PRIVATE KEY", hostKeyDER),
	}, testGuestCertificatePin(t, caTemplate, caPrivate, now)
}

func testGuestCertificatePin(t *testing.T, ca *x509.Certificate, caPrivate ed25519.PrivateKey, now time.Time) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "guest-registration-test"},
		NotBefore: now, NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, public, caPrivate)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func secondRegistrationPin() string {
	sum := sha256.Sum256([]byte("second registration certificate"))
	return hex.EncodeToString(sum[:])
}

func registrationPeer() string {
	if runtime.GOOS == "windows" {
		return "d98dbd9c-b066-4f32-8358-6bebd9915aa8"
	}
	return "3"
}

func registrationPeerTwo() string {
	if runtime.GOOS == "windows" {
		return "5917021b-ecb4-45a7-8aa3-3e10d476b19c"
	}
	return "4"
}

func nativeGuestTransport() hostv1.GuestTransport {
	if runtime.GOOS == "windows" {
		return hostv1.GuestHVSocket
	}
	return hostv1.GuestVSock
}
