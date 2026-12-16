package sdk

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	plugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const maxHello = 4096
const maxMessage = 16 << 20

type hello struct {
	Cookie  string
	Version uint
	Cert    []byte
}

func identity() (tls.Certificate, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "openice-pipe"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, DNSNames: []string{"openice-pipe"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
func writeHello(c net.Conn, cert tls.Certificate) error {
	b, err := json.Marshal(hello{Handshake.MagicCookieValue, Handshake.ProtocolVersion, cert.Certificate[0]})
	if err != nil {
		return err
	}
	packet := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(packet, uint16(len(b)))
	copy(packet[2:], b)
	for len(packet) > 0 {
		n, err := c.Write(packet)
		if err != nil {
			return err
		}
		if n < 1 {
			return io.ErrShortWrite
		}
		packet = packet[n:]
	}
	return nil
}
func readHello(c net.Conn) (*x509.CertPool, error) {
	var n uint16
	if err := binary.Read(c, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if n == 0 || n > maxHello {
		return nil, errors.New("invalid plugin handshake size")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(c, data); err != nil {
		return nil, err
	}
	var h hello
	if err := json.Unmarshal(data, &h); err != nil {
		return nil, err
	}
	if h.Cookie != Handshake.MagicCookieValue || h.Version != Handshake.ProtocolVersion {
		return nil, errors.New("incompatible OPENICE plugin handshake")
	}
	cert, err := x509.ParseCertificate(h.Cert)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return pool, nil
}

// Connect owns a private, already-connected sandbox pipe. The process association
// is established by the launcher; the handshake pins fresh certificates to it.
func Connect(ctx context.Context, conn net.Conn) (Peer, error) {
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(setup, func() { conn.Close() })
	defer stop()
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	cert, err := identity()
	if err != nil {
		return nil, err
	}
	if err := writeHello(conn, cert); err != nil {
		return nil, err
	}
	roots, err := readHello(conn)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "openice-pipe", RootCAs: roots, Certificates: []tls.Certificate{cert}}
	var once sync.Once
	dial := func(context.Context, string) (net.Conn, error) {
		var c net.Conn
		once.Do(func() { c = conn })
		if c == nil {
			return nil, net.ErrClosed
		}
		return c, nil
	}
	cc, err := grpc.DialContext(setup, "passthrough:///openice-pipe", grpc.WithContextDialer(dial), grpc.WithTransportCredentials(credentials.NewTLS(cfg)), grpc.WithBlock(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessage), grpc.MaxCallSendMsgSize(maxMessage)))
	if err != nil {
		return nil, err
	}
	dispatcher := &plugin.GRPCClient{Conn: cc, Plugins: ClientPlugins()}
	client, err := dispatcher.Dispense(PluginName)
	if err != nil {
		cc.Close()
		return nil, err
	}
	ok = true
	return client.(Peer), nil
}

type pipeAddr string

func (p pipeAddr) Network() string { return "pipe" }
func (p pipeAddr) String() string  { return string(p) }

type stdio struct {
	r, w *os.File
	once sync.Once
}

func (c *stdio) Read(b []byte) (int, error)  { return c.r.Read(b) }
func (c *stdio) Write(b []byte) (int, error) { return c.w.Write(b) }
func (c *stdio) Close() error                { c.once.Do(func() { c.r.Close(); c.w.Close() }); return nil }
func (c *stdio) LocalAddr() net.Addr         { return pipeAddr("plugin") }
func (c *stdio) RemoteAddr() net.Addr        { return pipeAddr("host") }
func (c *stdio) SetDeadline(t time.Time) error {
	return errors.Join(c.r.SetReadDeadline(t), c.w.SetWriteDeadline(t))
}
func (c *stdio) SetReadDeadline(t time.Time) error  { return c.r.SetReadDeadline(t) }
func (c *stdio) SetWriteDeadline(t time.Time) error { return c.w.SetWriteDeadline(t) }

type watched struct {
	net.Conn
	end func()
}

func (w *watched) Read(b []byte) (int, error) {
	n, e := w.Conn.Read(b)
	if e != nil {
		w.end()
	}
	return n, e
}
func (w *watched) Close() error { w.end(); return w.Conn.Close() }

type listener struct {
	c            net.Conn
	done         chan struct{}
	take, finish sync.Once
}

func (l *listener) end() { l.finish.Do(func() { close(l.done) }) }
func (l *listener) Accept() (net.Conn, error) {
	var c net.Conn
	l.take.Do(func() { c = &watched{l.c, l.end} })
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}
func (l *listener) Close() error   { l.end(); return l.c.Close() }
func (l *listener) Addr() net.Addr { return l.c.LocalAddr() }
func serveConn(conn net.Conn, m Manifest, setup Setup) error {
	defer conn.Close()
	cert, err := identity()
	if err != nil {
		return err
	}
	roots, err := readHello(conn)
	if err != nil {
		return err
	}
	if err := writeHello(conn, cert); err != nil {
		return err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(cfg)), grpc.MaxRecvMsgSize(maxMessage), grpc.MaxSendMsgSize(maxMessage))
	defer server.Stop()
	r := &runtime{manifest: m, setup: setup}
	defer func() {
		r.mu.RLock()
		defer r.mu.RUnlock()
		if r.app != nil {
			if db, e := r.app.DB().DB(); e == nil {
				db.Close()
			}
		}
	}()
	if err := (&Bridge{runtime: r}).GRPCServer(nil, server); err != nil {
		return err
	}
	err = server.Serve(&listener{c: conn, done: make(chan struct{})})
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Serve reserves stdin/stdout for the host and redirects application stdout to stderr.
// The embedded manifest must match the manifest registered with OPENICE.
func Serve(manifestJSON []byte, setup Setup) error {
	var m Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return fmt.Errorf("decode manifest: %w", err)
	}
	c := &stdio{r: os.Stdin, w: os.Stdout}
	os.Stdout = os.Stderr
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = os.Stderr
	gin.DefaultErrorWriter = os.Stderr
	return serveConn(c, m, setup)
}
