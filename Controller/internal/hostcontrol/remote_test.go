package hostcontrol

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
)

func TestRemoteClaimOnce(t *testing.T) {
	r := new(Client).Remote(context.Background(), t.TempDir(), nil)
	key, _ := hostwire.Random()
	b, _ := json.Marshal(hostwire.RemoteRequest{Operation: "remote", Ticket: key, VM: "A", Name: "one", Instance: 1})
	if _, e := r.Execute(b); e != nil {
		t.Fatal(e)
	}
	var hits atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if g, ok := r.claim(key); ok && g.VM == "A" {
				hits.Add(1)
			}
		})
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatal("ticket claimed", hits.Load(), "times")
	}
	r.grants[key] = remoteGrant{until: time.Now().Add(-time.Second)}
	if _, ok := r.claim(key); ok {
		t.Fatal("expired ticket accepted")
	}
}

func TestDirectRemoteTLS(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, _ := New("https://master.example.org")
	r := client.Remote(ctx, t.TempDir(), func(_ context.Context, q hostwire.RemoteRequest) (net.Conn, string, error) {
		a, b := net.Pipe()
		go func() { defer b.Close(); io.Copy(b, b) }()
		return a, "", nil
	})
	server := httptest.NewTLSServer(r)
	defer server.Close()
	key, _ := hostwire.Random()
	req, _ := json.Marshal(hostwire.RemoteRequest{Operation: "remote", Instance: 123, Name: "instance-123", VM: "uuid", Ticket: key})
	if _, e := r.Execute(req); e != nil {
		t.Fatal(e)
	}
	dial := websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig, Subprotocols: []string{"binary", "oqz." + key}}
	url := "wss" + strings.TrimPrefix(server.URL, "https") + "/remote"
	if bad, resp, err := dial.Dial(url, http.Header{"Origin": {"https://wrong.example.org"}}); err == nil || resp == nil || resp.StatusCode != 404 {
		if bad != nil {
			bad.Close()
		}
		t.Fatal("wrong origin accepted")
	}
	for attempt := range 2 {
		c, _, e := dial.Dial(url, http.Header{"Origin": {client.base}})
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(time.Second * 3))
		if attempt == 0 {
			c.Close()
			continue
		}
		if e = c.WriteMessage(websocket.TextMessage, []byte("connect")); e != nil {
			t.Fatal(e)
		}
		var meta struct{ Ready bool }
		if e = c.ReadJSON(&meta); e != nil || !meta.Ready {
			t.Fatal("direct handshake", e)
		}
		if e = c.WriteMessage(websocket.BinaryMessage, []byte("hello")); e != nil {
			t.Fatal(e)
		}
		kind, b, e := c.ReadMessage()
		if e != nil || kind != websocket.BinaryMessage || string(b) != "hello" {
			t.Fatal("stream failed", e)
		}
		if _, ok := r.claim(key); ok {
			t.Fatal("relay can replay a direct ticket")
		}
	}
}
