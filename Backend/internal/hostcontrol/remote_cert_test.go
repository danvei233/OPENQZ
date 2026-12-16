package hostcontrol

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"openqz/domain"
	hostwire "openqz/host-protocol"
)

type certificateNode struct {
	csr      string
	requests []hostwire.RemoteRequest
}

func (*certificateNode) Online(id int64) bool { return id == 7 }
func (n *certificateNode) certRequest(_ context.Context, id int64, q hostwire.RemoteRequest) (hostwire.RemoteReply, error) {
	if id != 7 {
		return hostwire.RemoteReply{}, ErrOffline
	}
	n.requests = append(n.requests, q)
	if q.Operation == "remote.csr" {
		return hostwire.RemoteReply{CSR: n.csr}, nil
	}
	return hostwire.RemoteReply{}, nil
}

func TestCertificateDistribution(t *testing.T) {
	const name = "node.example.org"
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour).Truncate(time.Second)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err = os.Mkdir(filepath.Join(dir, "certificates"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "certificates", name+".crt"), chain, 0600); err != nil {
		t.Fatal(err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: leaf.Subject, DNSNames: leaf.DNSNames}, key)
	if err != nil {
		t.Fatal(err)
	}
	node := &certificateNode{csr: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr}))}
	file := filepath.Join(dir, "config.json")
	b := CertificateBinding{Domain: name, Port: 8108}
	raw, err := json.Marshal(remoteACME{Directory: dir, Command: filepath.Join(dir, "unused"), Email: "admin@example.org", DNS: "cloudflare", Environment: map[string]string{"CF_DNS_API_TOKEN": "demo"}, Hosts: map[int64]CertificateBinding{7: b}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	m := NewCertificates(file, node)
	v, err := m.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Bind(v.Revision, 8, b); err != domain.ErrCertHost {
		t.Fatalf("duplicate: %v", err)
	}
	if err = m.SetIssuer(v.Revision, CertificateIssuer{DNS: "cloudflare", Email: v.Email, Environment: map[string]string{"EXEC_PATH": "invalid"}}); err != domain.ErrCertIssuer {
		t.Fatalf("environment: %v", err)
	}
	if err = m.Queue(7, v.Revision); err != nil {
		t.Fatal(err)
	}
	m.check(context.Background(), 7)
	v, err = m.View()
	if err != nil || v.Status[7].State != "active" || !v.Status[7].ExpiresAt.Equal(leaf.NotAfter) {
		t.Fatalf("status: %v %v", v.Status, err)
	}
	if len(node.requests) != 2 || node.requests[1].Operation != "remote.install" || node.requests[1].Certificate != string(chain) || node.requests[1].Domain != name {
		t.Fatal("incorrect certificate delivery")
	}
	const direct = "wss://node.example.org:8108/remote"
	if !m.Allows(7, direct) || m.Allows(8, direct) {
		t.Fatal("unexpected direct routing")
	}
	b.Paused = true
	if err = m.Bind(v.Revision, 7, b); err != nil {
		t.Fatal(err)
	}
	m.check(context.Background(), 7)
	if len(node.requests) != 2 || m.Allows(7, direct) {
		t.Fatal("paused host still active")
	}
}

func TestRemoteCSRScope(t *testing.T) {
	const name = "node.example.org"
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{{name}, {name, "second.example.org"}, {"second.example.org"}} {
		der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}, DNSNames: names}, key)
		if err != nil {
			t.Fatal(err)
		}
		_, err = validateCSR(name, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})))
		if (len(names) == 1 && names[0] == name) != (err == nil) {
			t.Fatalf("unexpected result for %v: %v", names, err)
		}
	}
}
