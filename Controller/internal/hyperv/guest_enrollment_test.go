package hyperv

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"openqz/controller/internal/guestservice"
)

func TestGuestCSREnrollmentIsBoundToRecordedVMAndIdempotent(t *testing.T) {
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
	keyPEM, err := x509.MarshalPKCS8PrivateKey(caPrivate)
	if err != nil {
		t.Fatal(err)
	}

	hostPublic, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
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
	writeFile := func(name string, contents []byte) string {
		t.Helper()
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	caPath := writeFile("ca.pem", caPEM)
	signingKeyPath := writeFile("signing-key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyPEM}))
	hostCertPath := writeFile("host.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: hostDER}))
	hostKeyDER, err := x509.MarshalPKCS8PrivateKey(hostPrivate)
	if err != nil {
		t.Fatal(err)
	}
	hostKeyPath := writeFile("host-key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: hostKeyDER}))

	issuer, err := guestservice.NewCertificateIssuer(caPath, signingKeyPath, hostCertPath, caPath)
	if err != nil {
		t.Fatal(err)
	}
	service, err := guestservice.New(guestservice.Config{
		ControlPort: 47123, EnrollmentPort: 47126,
		PeerCA: caPath, Certificate: hostCertPath, PrivateKey: hostKeyPath,
		SigningCA: caPath, SigningKey: signingKeyPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	config, ledger := fixture(t)
	peer := config.Instances[0].VMID
	if runtime.GOOS == "linux" {
		config.VSOCK = map[string]string{peer: "101"}
		peer = "101"
	}
	native := NativeGuest{service: service, ledger: ledger, config: config, issuer: issuer}
	createCSR := func() []byte {
		t.Helper()
		_, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "guest.test"}}, privateKey)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	}
	csr := createCSR()
	ctx := context.Background()
	ledger.resourcesMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, _, err := native.EnrollGuest(ctx, peer, csr, issuer)
		done <- err
	}()
	select {
	case err := <-done:
		ledger.resourcesMu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		ledger.resourcesMu.Unlock()
		<-done
		t.Fatal("enrollment blocked behind an unrelated disk copy")
	}
	guest, first, err := native.EnrollGuest(ctx, peer, csr, issuer)
	if err != nil {
		t.Fatal(err)
	}
	if guest.Peer != peer || guest.ID != config.Instances[0].ID || guest.ProviderRef != config.Instances[0].Key().ProviderRef {
		t.Fatalf("enrollment resolved unexpected instance identity: %+v", guest)
	}
	_, repeated, err := native.EnrollGuest(ctx, peer, csr, issuer)
	if err != nil {
		t.Fatal(err)
	}
	if string(first.Certificate) != string(repeated.Certificate) {
		t.Fatal("repeated enrollment did not return the persisted certificate")
	}
	if _, _, err := native.EnrollGuest(ctx, peer, createCSR(), issuer); err == nil {
		t.Fatal("enrolled VM accepted a different private key")
	}
	if err := ledger.db.Model(&guestEnrollment{}).Where("instance_id=?", guest.ID).Update("reinstall_pending", true).Error; err != nil {
		t.Fatal(err)
	}
	next := createCSR()
	_, second, err := native.EnrollGuest(ctx, peer, next, issuer)
	if err != nil || string(first.Certificate) == string(second.Certificate) {
		t.Fatal("replacement disk did not receive a new certificate", err)
	}
	if _, _, err = native.EnrollGuest(ctx, peer, csr, issuer); err == nil {
		t.Fatal("old key accepted after completed reinstall")
	}
	if _, _, err = native.EnrollGuest(ctx, peer, next, issuer); err != nil {
		t.Fatal(err)
	}
}
