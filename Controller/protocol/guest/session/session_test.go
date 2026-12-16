package session

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openqz/guest-protocol/trust"
	guestv1 "openqz/guest-protocol/v1"
)

func TestControlSessionMutualTLS(t *testing.T) {
	host, hostPin, guest, guestPin := fixtures(t)
	for _, test := range []struct {
		name      string
		hostName  string
		hostPin   string
		guestPin  string
		wantReady bool
	}{
		{"paired", "test-host", hostPin, guestPin, true},
		{"wrong-host", "another-host", hostPin, guestPin, false},
		{"wrong-host-pin", "test-host", strings.Repeat("00", sha256.Size), guestPin, false},
		{"wrong-guest-pin", "test-host", hostPin, strings.Repeat("00", sha256.Size), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, err := trust.Client(guest, test.hostName, test.hostPin)
			if err != nil {
				t.Fatal(err)
			}
			server, err := trust.Server(host, test.guestPin)
			if err != nil {
				t.Fatal(err)
			}
			connect := func(ctx context.Context, conn net.Conn, tlsConfig *tls.Config) error {
				return Client(ctx, conn, tlsConfig, &guestv1.GuestInfo{
					AgentVersion: "test", ProtocolVersion: Version, Transport: "test",
				}, nil)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// TLS 1.3 can send encrypted post-handshake data while the peer is
			// writing. A buffered loopback socket matches native socket behavior.
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			clientSocket, err := (&net.Dialer{}).DialContext(ctx, "tcp4", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer clientSocket.Close()
			serverSocket, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			clientDone := make(chan error, 1)
			go func() { clientDone <- connect(ctx, clientSocket, client) }()
			var info *guestv1.GuestInfo
			err = Probe(ctx, serverSocket, server, true, func(received *guestv1.GuestInfo) { info = received })
			clientErr := <-clientDone
			if ctx.Err() != nil {
				t.Fatalf("test timed out: server=%v, guest=%v", err, clientErr)
			}
			if test.wantReady {
				if err != nil || info == nil || info.GetTransport() != "test" {
					t.Fatalf("expected authenticated info and ping; got info=%v, server=%v, guest=%v", info, err, clientErr)
				}
			} else if err == nil || info != nil {
				t.Fatalf("unexpected authenticated session: %v", info)
			}
		})
	}
}

func TestControlRequestDeadline(t *testing.T) {
	req := &guestv1.Request{
		RequestId:          "late",
		DeadlineUnixMillis: uint64(time.Now().Add(-time.Second).UnixMilli()),
		Operation: &guestv1.Request_Agent{
			Agent: &guestv1.AgentRequest{Operation: &guestv1.AgentRequest_Ping{Ping: &guestv1.Empty{}}},
		},
	}
	got := respond(req, &guestv1.GuestInfo{})
	if got.GetRequestId() != req.GetRequestId() || got.GetError().GetCode() != "deadline_exceeded" {
		t.Fatalf("unexpected response to expired request: %v", got)
	}
}

func TestDiagnosticsBeforeClockSync(t *testing.T) {
	req := &guestv1.Request{
		RequestId: "info",
		Operation: &guestv1.Request_Agent{
			Agent: &guestv1.AgentRequest{Operation: &guestv1.AgentRequest_Info{Info: &guestv1.Empty{}}},
		},
	}
	if got := respond(req, &guestv1.GuestInfo{AgentVersion: "test"}); got.GetInfo().GetAgentVersion() != "test" {
		t.Fatalf("clock-independent info exchange failed: %v", got)
	}
}

func fixtures(t *testing.T) (trust.Credentials, string, trust.Credentials, string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, typ string, der []byte) string {
		t.Helper()
		path := filepath.Join(dir, name+".pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	caPath := write("ca", "CERTIFICATE", der)
	issue := func(name string, serial int64, usage x509.ExtKeyUsage) (trust.Credentials, string) {
		t.Helper()
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(serial), DNSNames: []string{name}, KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{usage}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		}
		der, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		pin := sha256.Sum256(der)
		return trust.Credentials{
			CA: caPath, Certificate: write(name, "CERTIFICATE", der),
			PrivateKey: write(name+"-key", "PRIVATE KEY", keyDER),
		}, hex.EncodeToString(pin[:])
	}
	host, hostPin := issue("test-host", 2, x509.ExtKeyUsageServerAuth)
	guest, guestPin := issue("test-guest", 3, x509.ExtKeyUsageClientAuth)
	return host, hostPin, guest, guestPin
}
