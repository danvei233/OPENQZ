package hostcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
)

type RemoteDial func(context.Context, hostwire.RemoteRequest) (net.Conn, string, error)
type remoteGrant struct {
	req   hostwire.RemoteRequest
	until time.Time
}
type Remote struct {
	ctx    context.Context
	client *Client
	dir    string
	dial   RemoteDial
	mu     sync.Mutex
	grants map[string]remoteGrant
	slots  chan struct{}
	tls    directTLS
}

func (c *Client) Remote(ctx context.Context, dir string, dial RemoteDial) *Remote {
	return &Remote{ctx: ctx, client: c, dir: dir, dial: dial, grants: make(map[string]remoteGrant), slots: make(chan struct{}, 32)}
}
func (r *Remote) claim(key string) (hostwire.RemoteRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, ok := r.grants[key]
	delete(r.grants, key)
	return g.req, ok && time.Now().Before(g.until)
}
func (r *Remote) Execute(raw json.RawMessage) (json.RawMessage, error) {
	var req hostwire.RemoteRequest
	if err := hostwire.Strict(raw, &req); err != nil {
		return nil, err
	}
	switch req.Operation {
	case "remote":
		if _, err := hostwire.Decode(req.Ticket, 32); err != nil || req.Instance <= 0 || req.Name == "" || req.VM == "" {
			return nil, errors.New("缺少远程实例标识")
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		now := time.Now()
		for k, g := range r.grants {
			if !now.Before(g.until) {
				delete(r.grants, k)
			}
		}
		if len(r.grants) >= 512 {
			return nil, errors.New("等待连接的会话过多")
		}
		r.grants[req.Ticket] = remoteGrant{req, now.Add(3 * time.Minute)}
		return json.Marshal(hostwire.RemoteReply{Direct: r.tls.address()})
	case "relay":
		if _, e := hostwire.Decode(req.Reverse, 32); e != nil {
			return nil, e
		}
		g, ok := r.claim(req.Ticket)
		if !ok {
			return nil, errors.New("连接授权已使用或过期")
		}
		go r.reverse(g, req.Reverse)
		return json.RawMessage(`{}`), nil
	case "remote.csr", "remote.install":
		return r.certificate(req)
	default:
		return nil, errors.New("未知远程连接操作")
	}
}
func (r *Remote) reverse(req hostwire.RemoteRequest, key string) {
	d := *websocket.DefaultDialer
	d.HandshakeTimeout = 10 * time.Second
	if tr, ok := r.client.http.Transport.(*http.Transport); ok {
		d.TLSClientConfig = tr.TLSClientConfig
		d.Proxy = tr.Proxy
	}
	conn, res, err := d.DialContext(r.ctx, "wss://"+strings.TrimPrefix(r.client.base, "https://")+hostwire.RemoteReverse, http.Header{"Authorization": {"Bearer " + key}})
	if err != nil {
		if res != nil {
			res.Body.Close()
		}
		return
	}
	r.serve(conn, req)
}
func (r *Remote) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	p := websocket.Subprotocols(q)
	if q.URL.Path != "/remote" || q.Method != "GET" || q.Header.Get("Origin") != r.client.base || len(p) != 2 || p[0] != "binary" || !strings.HasPrefix(p[1], "oqz.") {
		http.NotFound(w, q)
		return
	}
	up := websocket.Upgrader{Subprotocols: []string{"binary"}, CheckOrigin: func(*http.Request) bool { return true }}
	ws, e := up.Upgrade(w, q, nil)
	if e != nil {
		return
	}
	// An unreachable TLS listener never claims a grant. Wait for confirmation
	// of the browser-side upgrade before committing to the direct path.
	ws.SetReadLimit(64)
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	kind, data, e := ws.ReadMessage()
	if e != nil || kind != websocket.TextMessage || string(data) != "connect" {
		ws.Close()
		return
	}
	req, ok := r.claim(strings.TrimPrefix(p[1], "oqz."))
	if !ok {
		ws.Close()
		return
	}
	r.serve(ws, req)
}
func (r *Remote) serve(ws *websocket.Conn, req hostwire.RemoteRequest) {
	defer ws.Close()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		ws.WriteJSON(map[string]string{"error": "节点远程会话已满"})
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Hour)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	ws.SetReadLimit(4 << 20)
	ws.SetReadDeadline(time.Time{})
	t := time.AfterFunc(45*time.Second, cancel)
	conn, password, e := r.dial(ctx, req)
	t.Stop()
	if e != nil {
		ws.WriteJSON(map[string]string{"error": e.Error()})
		return
	}
	defer conn.Close()
	ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if ws.WriteJSON(map[string]any{"ready": true, "password": password}) != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 64<<10)
		for {
			n, e := conn.Read(buf)
			if n > 0 {
				ws.SetWriteDeadline(time.Now().Add(20 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
					return
				}
			}
			if e != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		ws.SetReadDeadline(time.Now().Add(75 * time.Second))
		ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(75 * time.Second)) })
		for {
			kind, reader, e := ws.NextReader()
			if e != nil || kind != websocket.BinaryMessage {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
			if _, e = io.Copy(conn, reader); e != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-tick.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(4*time.Second)) != nil {
				return
			}
		}
	}
}
