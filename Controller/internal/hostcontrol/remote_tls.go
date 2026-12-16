package hostcontrol

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	hostwire "openqz/host-protocol"
)

func remoteKey(dir, domain string) (*ecdsa.PrivateKey, error) {
	path := filepath.Join(dir, "remote-"+domain+".key")
	if data, e := os.ReadFile(path); e == nil {
		if err := CheckFile(path); err != nil {
			return nil, err
		}
		return x509.ParseECPrivateKey(data)
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return nil, e
	}
	data, e := x509.MarshalECPrivateKey(key)
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	_, e = f.Write(data)
	return key, errors.Join(e, f.Close())
}

type directTLS struct {
	mu     sync.Mutex
	domain string
	port   int
	key    *ecdsa.PrivateKey
	cert   *tls.Certificate
	srv    *http.Server
}

func (t *directTLS) address() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.srv == nil || t.cert == nil || time.Until(t.cert.Leaf.NotAfter) < time.Minute {
		return ""
	}
	return "wss://" + net.JoinHostPort(t.domain, strconv.Itoa(t.port)) + "/remote"
}
func (t *directTLS) current(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cert, nil
}
func (r *Remote) certificate(req hostwire.RemoteRequest) (json.RawMessage, error) {
	t := &r.tls
	t.mu.Lock()
	defer t.mu.Unlock()
	if req.Port == 0 {
		req.Port = 8108
	}
	if req.Port < 8000 || req.Port > 8111 || !regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`).MatchString(req.Domain) {
		return nil, errors.New("远程域名或端口无效")
	}
	if t.domain != req.Domain || t.port != req.Port {
		if t.srv != nil {
			t.srv.Close()
		}
		t.domain, t.port, t.srv, t.cert, t.key = req.Domain, req.Port, nil, nil, nil
	}
	if req.Operation == "remote.csr" {
		if t.srv != nil && time.Until(t.cert.Leaf.NotAfter) > 30*24*time.Hour {
			return json.RawMessage(`{}`), nil
		}
		if t.key == nil {
			key, e := remoteKey(r.dir, req.Domain)
			if e != nil {
				return nil, e
			}
			t.key = key
		}
		csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: req.Domain}, DNSNames: []string{req.Domain}}, t.key)
		if e != nil {
			return nil, e
		}
		return json.Marshal(hostwire.RemoteReply{CSR: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr}))})
	}
	if t.key == nil {
		return nil, errors.New("缺少节点签名申请")
	}
	d, e := x509.MarshalECPrivateKey(t.key)
	if e != nil {
		return nil, e
	}
	pair, e := tls.X509KeyPair([]byte(req.Certificate), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: d}))
	if e != nil {
		return nil, e
	}
	pair.Leaf, e = x509.ParseCertificate(pair.Certificate[0])
	if e != nil {
		return nil, e
	}
	chain := x509.NewCertPool()
	for _, b := range pair.Certificate[1:] {
		if x, e := x509.ParseCertificate(b); e == nil {
			chain.AddCert(x)
		}
	}
	if _, e = pair.Leaf.Verify(x509.VerifyOptions{DNSName: req.Domain, Intermediates: chain}); e != nil {
		return nil, e
	}
	t.cert = &pair
	if t.srv == nil {
		ln, e := net.Listen("tcp", ":"+strconv.Itoa(t.port))
		if e != nil {
			return nil, e
		}
		srv := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10}
		t.srv = srv
		go func() {
			stop := context.AfterFunc(r.ctx, func() { srv.Close() })
			defer stop()
			srv.Serve(tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: t.current}))
			t.mu.Lock()
			if t.srv == srv {
				t.srv = nil
			}
			t.mu.Unlock()
		}()
	}
	return json.RawMessage(`{}`), nil
}
