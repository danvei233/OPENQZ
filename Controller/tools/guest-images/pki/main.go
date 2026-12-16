// Generate the enrollment-only CA and server credential on the target host.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func put(dir, name, kind string, b []byte) {
	f, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	must(pem.Encode(f, &pem.Block{Type: kind, Bytes: b}))
	must(f.Close())
}
func main() {
	if len(os.Args) != 3 {
		panic("usage: pki new-directory host-dns-name")
	}
	d, name := os.Args[1], os.Args[2]
	must(os.Mkdir(d, 0700))
	now := time.Now()
	validUntil := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	key := func() (ed25519.PublicKey, ed25519.PrivateKey) {
		p, k, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		return p, k
	}
	serial := func() *big.Int {
		i, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
		must(e)
		return i.Add(i, big.NewInt(1))
	}
	p, k := key()
	ca := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: name + " guest enrollment"}, NotBefore: now.Add(-time.Hour), NotAfter: validUntil, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	b, e := x509.CreateCertificate(rand.Reader, ca, ca, p, k)
	must(e)
	put(d, "ca.pem", "CERTIFICATE", b)
	der, e := x509.MarshalPKCS8PrivateKey(k)
	must(e)
	put(d, "signing-key.pem", "PRIVATE KEY", der)
	p2, k2 := key()
	leaf := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: now.Add(-time.Hour), NotAfter: validUntil, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	b, e = x509.CreateCertificate(rand.Reader, leaf, ca, p2, k)
	must(e)
	put(d, "server.pem", "CERTIFICATE", b)
	der, e = x509.MarshalPKCS8PrivateKey(k2)
	must(e)
	put(d, "server-key.pem", "PRIVATE KEY", der)
}
