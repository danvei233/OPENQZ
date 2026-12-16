package guestservice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"openqz/guest-protocol/rescue"
	"openqz/guest-protocol/trust"
)

func TestForwardTCPAndUDP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tcp, udp, err := listenForward(0)
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	defer udp.Close()
	targetPort := uint16(tcp.Addr().(*net.TCPAddr).Port)
	received := make(chan struct{})
	go func() {
		for {
			c, err := tcp.AcceptTCP()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				first := make([]byte, 1)
				if _, err := io.ReadFull(c, first); err != nil {
					return
				}
				if first[0] == 's' {
					close(received)
				}
				rest, err := io.ReadAll(c)
				if err == nil {
					_, _ = c.Write(append(append([]byte("reply:"), first...), rest...))
				}
			}()
		}
	}()
	go func() {
		buf := make([]byte, rescue.MaxDatagram)
		for {
			n, addr, err := udp.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if _, err := udp.WriteToUDPAddrPort(buf[:n], addr); err != nil {
				t.Logf("UDP target reply: %v", err)
			}
		}
	}()
	cfg, guestTLS := rescueTLS(t)
	native, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	ready := make(chan int, 1)
	finished := make(chan error, 1)
	go func() {
		finished <- runForward(ctx, Guest{ID: 3, Peer: "selected"}, cfg, native,
			func(net.Addr) string { return "selected" }, targetPort, 0, func(event RescueEvent) {
				if event.Error != "" {
					t.Logf("forward %s: %s", event.State, event.Error)
				}
				if event.State == "ready" {
					ready <- event.HostPort
				}
			})
	}()
	go func() {
		for ctx.Err() == nil {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", native.Addr().String())
			if err != nil {
				return
			}
			attached := make(chan struct{})
			go func() {
				if err := rescue.Guest(ctx, conn, guestTLS, map[uint16]bool{targetPort: true}, func() { close(attached) }); err != nil && ctx.Err() == nil {
					t.Logf("guest forwarding: %v", err)
				}
			}()
			select {
			case <-attached:
			case <-ctx.Done():
				return
			}
		}
	}()
	var address string
	select {
	case port := <-ready:
		address = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	case <-ctx.Done():
		t.Fatal("guest did not become ready")
	}
	dial := func(network string) net.Conn {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			t.Fatal(err)
		}
		deadline, _ := ctx.Deadline()
		_ = conn.SetDeadline(deadline)
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	one, two := dial("udp4").(*net.UDPConn), dial("udp4").(*net.UDPConn)
	packets := []struct {
		conn    *net.UDPConn
		payload []byte
	}{
		{one, bytes.Repeat([]byte{1}, rescue.MaxDatagram)},
		{two, []byte("second client")},
		{one, nil},
		{one, []byte("empty packet did not end the flow")},
	}
	for index, p := range packets {
		if _, _, err := p.conn.WriteMsgUDPAddrPort(p.payload, nil, netip.AddrPort{}); err != nil {
			t.Fatal(err)
		}
		out := make([]byte, rescue.MaxDatagram)
		n, err := p.conn.Read(out)
		if err != nil || !bytes.Equal(out[:n], p.payload) {
			t.Fatalf("UDP packet %d (%d bytes) round trip: %d bytes, %v", index, len(p.payload), n, err)
		}
	}
	client := dial("tcp4").(*net.TCPConn)
	if _, err := client.Write([]byte("from the host")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(client)
	if err != nil || !bytes.Equal(out, []byte("reply:from the host")) {
		t.Fatalf("TCP half-close round trip: %q, %v", out, err)
	}
	held := dial("tcp4")
	if _, err := held.Write([]byte("still open")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("TCP connection did not reach the guest")
	}
	cancel()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if _, err := net.DialTimeout("tcp4", address, time.Second); err == nil {
		t.Fatal("host port still listening after cancellation")
	}
	rebound, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: one.RemoteAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatalf("UDP host port not released after cancellation: %v", err)
	}
	defer rebound.Close()
	if n, err := held.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatalf("connection remained open after cancellation: %d, %v", n, err)
	}
}

func rescueTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, typ string, b []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	caPath := write("ca.pem", "CERTIFICATE", der)
	issue := func(name string, number int64, usage x509.ExtKeyUsage) (trust.Credentials, string) {
		p, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		c := &x509.Certificate{
			SerialNumber: big.NewInt(number), DNSNames: []string{name},
			NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		}
		der, err := x509.CreateCertificate(rand.Reader, c, ca, p, key)
		if err != nil {
			t.Fatal(err)
		}
		secret, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return trust.Credentials{
				CA: caPath, Certificate: write(name+".pem", "CERTIFICATE", der),
				PrivateKey: write(name+".key", "PRIVATE KEY", secret),
			},
			fingerprint(der)
	}
	hostCert, hostPin := issue("host.test", 2, x509.ExtKeyUsageServerAuth)
	guestCert, guestPin := issue("guest.test", 3, x509.ExtKeyUsageClientAuth)
	host, err := trust.RescueServer(hostCert, guestPin)
	if err != nil {
		t.Fatal(err)
	}
	guest, err := trust.RescueClient(guestCert, "host.test", hostPin)
	if err != nil {
		t.Fatal(err)
	}
	return host, guest
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func TestStandbyRechecksGuestBindingAndPort(t *testing.T) {
	for _, tc := range []struct {
		name      string
		changePin bool
		port      uint16
		wantReady bool
	}{
		{"same guest", false, 3389, true}, {"rebound", true, 3389, false}, {"denied service", false, 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			server, client := rescueTLS(t)
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			queue := make(chan net.Conn, 1)
			go rescue.Guest(ctx, b, client, map[uint16]bool{3389: true}, nil)
			if err := rescue.Standby(ctx, a, server, queue); err != nil {
				t.Fatal(err)
			}
			if tc.changePin {
				server, _ = rescueTLS(t)
			}
			ready := false
			err := rescue.Host(ctx, <-queue, server, make(chan rescue.Flow), tc.port, func() { ready = true; cancel() }, nil)
			if ready != tc.wantReady || (!tc.wantReady && err == nil) {
				t.Fatalf("ready=%v, err=%v", ready, err)
			}
		})
	}
}
