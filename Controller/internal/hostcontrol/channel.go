package hostcontrol

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
)

var ErrBinding = errors.New("主控绑定已失效，请在宿主机重新配对")

// ErrRevoked requires an explicit rejection from the original master.
// Network failures and a changed master identity must preserve credentials.
var ErrRevoked = fmt.Errorf("主控已撤销此身份：%w", ErrBinding)

type Identity struct {
	hostwire.Binding
	key ed25519.PrivateKey
}

type Collect func(context.Context) hostwire.Sample

func (c *Client) Run(ctx context.Context, identity Identity, collect Collect, log func(error), dispatch ...*Dispatcher) error {
	wait := time.Second
	for ctx.Err() == nil {
		info, err := c.connect(ctx, identity, collect, dispatch...)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrBinding) {
			return err
		}
		if log != nil {
			log(err)
		}
		if info {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait + time.Duration(rand.Int64N(int64(wait/2)))):
		}
		wait = min(30*time.Second, 2*wait)
	}
	return nil
}

func (c *Client) connect(parent context.Context, identity Identity, collect Collect, dispatch ...*Dispatcher) (bool, error) {
	purpose := "authenticate"
	if collect == nil {
		purpose = "verify"
	}
	return c.channel(parent, identity, purpose, collect, dispatch...)
}

func (c *Client) Origin() string { return c.base }

func (c *Client) Unbind(ctx context.Context, identity Identity) error {
	_, err := c.channel(ctx, identity, "unbind", nil)
	return err
}

func (c *Client) channel(parent context.Context, identity Identity, purpose string, collect Collect, dispatch ...*Dispatcher) (bool, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	dial := *websocket.DefaultDialer
	dial.HandshakeTimeout = 10 * time.Second
	if tr, ok := c.http.Transport.(*http.Transport); ok {
		dial.TLSClientConfig = tr.TLSClientConfig
		dial.Proxy = tr.Proxy
	}
	conn, response, err := dial.DialContext(ctx, "wss://"+strings.TrimPrefix(c.base, "https://")+hostwire.Channel, nil)
	if err != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		return false, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	conn.SetReadLimit(hostwire.MaxMessage)
	send := func(m hostwire.Message) error {
		m.Version = hostwire.Version
		if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		return conn.WriteJSON(m)
	}
	read := func(limit time.Duration) (hostwire.Message, error) {
		var m hostwire.Message
		if err := conn.SetReadDeadline(time.Now().Add(limit)); err != nil {
			return m, err
		}
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return m, err
		}
		if kind != websocket.TextMessage || hostwire.Strict(raw, &m) != nil || m.Version != hostwire.Version {
			return m, errors.New("invalid version or message from master")
		}
		return m, nil
	}
	ch, err := read(8 * time.Second)
	if err != nil {
		return false, err
	}
	if ch.Kind != "challenge" || ch.Binding.Master != identity.Master {
		return false, ErrBinding
	}
	if _, err := hostwire.Decode(ch.Challenge, 32); err != nil {
		return false, err
	}
	if err := send(hostwire.Message{Kind: purpose, Binding: identity.Binding, Signature: hostwire.Encode(ed25519.Sign(identity.key, identity.Binding.Proof(ch.Challenge, purpose)))}); err != nil {
		return false, err
	}
	m, err := read(10 * time.Second)
	if err != nil {
		return false, err
	}
	if purpose == "unbind" {
		// Older masters reject unknown handshake purposes with binding_invalid.
		if m.Kind != "unbound" {
			return false, errors.New("主控未确认解绑，请升级主控或在主控的节点管理中解绑")
		}
		return true, nil
	}
	if m.Kind == "binding_invalid" {
		return false, ErrRevoked
	}
	if m.Kind != "ready" {
		return false, errors.New("unexpected master confirmation")
	}
	if collect == nil {
		return true, nil
	}
	fail := make(chan error, 1)
	queries := make(chan string, 1)
	operations := make(chan hostwire.Message, 16)
	go func() {
		for {
			m, err := read(hostwire.OnlineWindow + 5*time.Second)
			if err == nil {
				switch m.Kind {
				case "binding_invalid":
					err = ErrRevoked
				case "heartbeat.ack":
				case "sample.request":
					if _, e := hostwire.Decode(m.RequestID, 32); e != nil {
						err = e
						break
					}
					select {
					case queries <- m.RequestID:
					case <-ctx.Done():
						return
					}
				case "operation":
					if _, e := hostwire.Decode(m.RequestID, 32); e != nil || m.Operation == nil {
						err = errors.New("invalid operation request")
						break
					}
					select {
					case operations <- m:
					default:
						err = errors.New("master exceeded host operation concurrency limit")
					}
				default:
					err = errors.New("unrecognized master message")
				}
			}
			if err != nil {
				fail <- err
				return
			}
		}
	}()
	heart := time.NewTicker(hostwire.Heartbeat)
	defer heart.Stop()
	updates := time.NewTicker(30 * time.Second)
	defer updates.Stop()
	samples := make(chan hostwire.Message, 1)
	results := make(chan hostwire.Message, 16)
	executing := make(chan struct{}, 16)
	busy := false
	var pending string
	start := func(id string) {
		busy = true
		go func() {
			sampleCtx, done := context.WithTimeout(ctx, 25*time.Second)
			defer done()
			v := collect(sampleCtx)
			select {
			case samples <- hostwire.Message{Kind: "sample", RequestID: id, Sample: &v}:
			case <-ctx.Done():
			}
		}()
	}
	start("")
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case err := <-fail:
			return true, err
		case <-heart.C:
			if err := send(hostwire.Message{Kind: "heartbeat"}); err != nil {
				return true, err
			}
		case id := <-queries:
			if busy {
				pending = id
			} else {
				start(id)
			}
		case request := <-operations:
			select {
			case executing <- struct{}{}:
			default:
				return true, errors.New("master exceeded host operation concurrency limit")
			}
			go func() {
				defer func() { <-executing }()
				value := hostwire.Outcome{State: "failed", Error: "host operation dispatcher is unavailable"}
				if len(dispatch) == 1 && dispatch[0] != nil {
					value = dispatch[0].Do(ctx, *request.Operation)
				}
				select {
				case results <- hostwire.Message{Kind: "operation.result", RequestID: request.RequestID, Outcome: &value}:
				case <-ctx.Done():
				}
			}()
		case result := <-results:
			if err := send(result); err != nil {
				return true, err
			}
		case <-updates.C:
			if !busy {
				start("")
			}
		case msg := <-samples:
			if err := send(msg); err != nil {
				return true, err
			}
			busy = false
			if pending != "" {
				start(pending)
				pending = ""
			}
		}
	}
}
