package hyperv

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func webDomain(name string) string {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if len(name) > 253 || !strings.Contains(name, ".") || net.ParseIP(name) != nil {
		return ""
	}
	for _, part := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(part) {
			return ""
		}
	}
	return name
}

type webGateway struct {
	mu    sync.Mutex
	ports map[uint16]*siteListener
}

type siteTarget struct {
	id, instance host.ID
	addr         string
}
type siteListener struct {
	net.Listener
	secure bool
	mu     sync.RWMutex
	routes map[string]siteTarget
	server *http.Server
	stop   func() bool
}

func (n *NativeRescue) startWebsite(ctx context.Context, b Binding, row webForward) error {
	// The private pair is shared by all domains of this guest. Both guest
	// handshakes complete before the first public route is published.
	plain, err := n.start(ctx, b, 80, 0, true)
	if err != nil {
		return err
	}
	secure, err := n.start(ctx, b, 443, 0, true)
	if err != nil {
		return err
	}
	return n.web.publish(n.life, row, plain, secure)
}

func (n *NativeRescue) stopWebsite(row, keep webForward) error {
	if n.web.removeExcept(row, keep) {
		return nil
	}
	return errors.Join(n.stop(row.InstanceID, 80, 0, true), n.stop(row.InstanceID, 443, 0, true))
}

func (g *webGateway) publish(life context.Context, row webForward, plain, secure uint16) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ports == nil {
		g.ports = map[uint16]*siteListener{}
	}
	if life.Err() != nil {
		return life.Err()
	}
	ports := []uint16{row.HostPort, row.HTTPSHostPort}
	var created []uint16
	rollback := func() {
		for _, port := range created {
			g.ports[port].shutdown()
			delete(g.ports, port)
		}
	}
	for i, port := range ports {
		listener := g.ports[port]
		if listener == nil {
			l, err := net.Listen("tcp4", ":"+strconv.Itoa(int(port)))
			if err != nil {
				rollback()
				return domain.ErrWebOccupied
			}
			listener = &siteListener{Listener: l, secure: i == 1, routes: make(map[string]siteTarget)}
			g.ports[port] = listener
			created = append(created, port)
		}
		target, exists := listener.lookup(row.Domain)
		if listener.secure != (i == 1) || exists && (target.id != row.ID || target.instance != row.InstanceID) {
			rollback()
			return domain.ErrWebOccupied
		}
	}
	for i, port := range ports {
		listener := g.ports[port]
		addr := "127.0.0.1:" + strconv.Itoa(int([]uint16{plain, secure}[i]))
		listener.mu.Lock()
		listener.routes[row.Domain] = siteTarget{row.ID, row.InstanceID, addr}
		listener.mu.Unlock()
	}
	for _, port := range created {
		l := g.ports[port]
		if !l.secure {
			l.server = &http.Server{Handler: l, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
			go l.server.Serve(l)
		} else {
			go l.serveTLS(life)
		}
		l.stop = context.AfterFunc(life, l.close)
	}
	return nil
}

func (l *siteListener) close() {
	if l.server != nil {
		_ = l.server.Close()
	}
	_ = l.Listener.Close()
}
func (l *siteListener) shutdown() {
	if l.stop != nil {
		l.stop()
	}
	l.close()
}

// Return whether the guest's private pair is still referenced.
func (g *webGateway) remove(row webForward) bool {
	return g.removeExcept(row, webForward{})
}

func (g *webGateway) removeExcept(row, keep webForward) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	used := false
	for port, l := range g.ports {
		l.mu.Lock()
		retained := keep.Domain == row.Domain && ((!l.secure && port == keep.HostPort) || (l.secure && port == keep.HTTPSHostPort))
		if target, ok := l.routes[row.Domain]; ok && !retained && target.id == row.ID && target.instance == row.InstanceID {
			delete(l.routes, row.Domain)
		}
		for _, target := range l.routes {
			if target.instance == row.InstanceID {
				used = true
			}
		}
		empty := len(l.routes) == 0
		l.mu.Unlock()
		if empty {
			l.shutdown()
			delete(g.ports, port)
		}
	}
	return used
}

func (l *siteListener) lookup(name string) (siteTarget, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	target, ok := l.routes[name]
	return target, ok
}

var webTransport = &http.Transport{
	Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 60 * time.Second,
}

func (l *siteListener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := r.Host
	if h, _, err := net.SplitHostPort(name); err == nil {
		name = h
	}
	target, ok := l.lookup(webDomain(name))
	if !ok || r.Method == http.MethodConnect {
		http.Error(w, "未绑定的网站域名", http.StatusMisdirectedRequest)
		return
	}
	proxy := httputil.ReverseProxy{Transport: webTransport, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host = "http", target.addr
		p.Out.Host = p.In.Host
		p.SetXForwarded()
		ip, _, _ := net.SplitHostPort(p.In.RemoteAddr)
		p.Out.Header.Set("X-Real-IP", ip)
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "来宾网站暂时无法连接", http.StatusBadGateway)
	}}
	proxy.ServeHTTP(w, r)
}

// Let crypto/tls parse fragmented ClientHello records. Suppress handshake
// responses and replay the original bytes, including ALPN, to the guest.
type helloReader struct {
	net.Conn
	input io.Reader
}

func (h helloReader) Read(p []byte) (int, error)  { return h.input.Read(p) }
func (h helloReader) Write(p []byte) (int, error) { return len(p), nil }

func (l *siteListener) serveTLS(life context.Context) {
	slots := make(chan struct{}, 256)
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); l.forwardTLS(life, c) }()
		default:
			_ = c.Close()
		}
	}
}

func (l *siteListener) forwardTLS(life context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	var hello bytes.Buffer
	var name string
	sniffer := tls.Server(helloReader{c, io.TeeReader(io.LimitReader(c, 128<<10), &hello)}, &tls.Config{
		GetConfigForClient: func(info *tls.ClientHelloInfo) (*tls.Config, error) {
			name = webDomain(info.ServerName)
			return nil, io.EOF
		},
	})
	_ = sniffer.HandshakeContext(life)
	target, ok := l.lookup(name)
	if name == "" || !ok {
		return
	}
	up, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(life, "tcp4", target.addr)
	if err != nil {
		return
	}
	defer up.Close()
	stop := context.AfterFunc(life, func() { _ = c.Close(); _ = up.Close() })
	defer stop()
	_ = up.SetWriteDeadline(time.Now().Add(8 * time.Second))
	if _, err = hello.WriteTo(up); err != nil {
		return
	}
	_ = up.SetDeadline(time.Time{})
	_ = c.SetDeadline(time.Time{})
	go func() {
		_, _ = io.Copy(up, c)
		_ = up.(*net.TCPConn).CloseWrite()
	}()
	_, _ = io.Copy(c, up)
}
