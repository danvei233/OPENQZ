package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/net/http/httpguts"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	plugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const PluginName = "openice"

var Handshake = plugin.HandshakeConfig{ProtocolVersion: 1, MagicCookieKey: "OPENICE_PLUGIN", MagicCookieValue: "openice.grpc.v1"}

// Bridge implements Hashicorp's gRPC plugin contract. The sandbox launcher owns
// the transport; callbacks travel on the invocation stream, so no broker is needed.
type Bridge struct {
	plugin.NetRPCUnsupportedPlugin
	runtime *runtime
}

var _ plugin.GRPCPlugin = (*Bridge)(nil)

func ClientPlugins() plugin.PluginSet { return plugin.PluginSet{PluginName: &Bridge{}} }
func (b *Bridge) GRPCServer(_ *plugin.GRPCBroker, s *grpc.Server) error {
	if b.runtime == nil {
		return errors.New("plugin runtime missing")
	}
	s.RegisterService(&service, b)
	return nil
}
func (b *Bridge) GRPCClient(_ context.Context, _ *plugin.GRPCBroker, c *grpc.ClientConn) (interface{}, error) {
	return &peer{conn: c}, nil
}

type serviceServer interface{ invoke(grpc.ServerStream) error }

var service = grpc.ServiceDesc{ServiceName: "openice.v1.Plugin", HandlerType: (*serviceServer)(nil),
	Streams: []grpc.StreamDesc{{StreamName: "Invoke", ClientStreams: true, ServerStreams: true, Handler: func(s any, stream grpc.ServerStream) error { return s.(serviceServer).invoke(stream) }}}}

type frame struct {
	Kind  string          `json:"kind"`
	Op    string          `json:"op,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}
type stream interface {
	SendMsg(any) error
	RecvMsg(any) error
}

func send(s stream, k, op string, v any, issue error) error {
	f := frame{Kind: k, Op: op}
	if issue != nil {
		f.Error = issue.Error()
		if f.Error == "" {
			f.Error = "operation failed"
		}
	} else {
		d, err := json.Marshal(v)
		if err != nil {
			return err
		}
		f.Data = d
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return s.SendMsg(wrapperspb.Bytes(b))
}
func recv(s stream) (frame, error) {
	var msg wrapperspb.BytesValue
	if err := s.RecvMsg(&msg); err != nil {
		return frame{}, err
	}
	var f frame
	err := json.Unmarshal(msg.Value, &f)
	return f, err
}
func (b *Bridge) invoke(s grpc.ServerStream) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("plugin handler panic: %v", r)
		}
	}()
	req, err := recv(s)
	if err != nil {
		return err
	}
	if req.Kind != "invoke" {
		return errors.New("expected invocation")
	}
	var mu sync.Mutex
	closed := false
	cb := remoteCallback(func(ctx context.Context, op string, in, out any) error {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return errors.New("request completed")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := send(s, "callback", op, in, nil); err != nil {
			return err
		}
		reply, err := recv(s)
		if err != nil {
			return err
		}
		if reply.Kind != "reply" {
			return errors.New("expected host reply")
		}
		if reply.Error != "" {
			return errors.New(reply.Error)
		}
		if out != nil {
			return json.Unmarshal(reply.Data, out)
		}
		return nil
	})
	result, err := b.runtime.run(context.WithValue(s.Context(), callbackKey{}, cb), req.Op, req.Data)
	mu.Lock()
	defer mu.Unlock()
	closed = true
	return send(s, "result", "", result, err)
}

type callback = func(context.Context, string, json.RawMessage) (any, error)
type peer struct {
	conn        *grpc.ClientConn
	mu          sync.RWMutex
	cb          callback
	initialized bool
}

func (p *peer) Close() error { return p.conn.Close() }
func (p *peer) Init(ctx context.Context, cb callback) (Manifest, error) {
	p.mu.Lock()
	if p.initialized {
		p.mu.Unlock()
		return Manifest{}, errors.New("plugin init already attempted")
	}
	p.initialized = true
	p.cb = cb
	p.mu.Unlock()
	var m Manifest
	err := p.do(ctx, "init", struct{}{}, &m)
	return m, err
}
func (p *peer) HTTP(ctx context.Context, r Request) (Response, error) {
	var res Response
	if err := validateRequest(r); err != nil {
		return res, err
	}
	err := p.do(ctx, "http", r, &res)
	if err == nil {
		if res.Status < 200 || res.Status > 599 {
			return Response{}, errors.New("invalid plugin response status")
		}
		if len(res.Body) > 8<<20 {
			return Response{}, errors.New("plugin response body exceeds 8 MiB")
		}
		if err := checkHeaders(res.Header); err != nil {
			return Response{}, err
		}
	}
	return res, err
}
func checkHeaders(h http.Header) error {
	size, count := 0, 0
	for k, vs := range h {
		if !httpguts.ValidHeaderFieldName(k) {
			return errors.New("invalid HTTP header name")
		}
		size += len(k)
		for _, v := range vs {
			count++
			size += len(v)
			if !httpguts.ValidHeaderFieldValue(v) {
				return errors.New("invalid HTTP header value")
			}
		}
		if count > 256 || size > 64<<10 {
			return errors.New("HTTP headers exceed limit")
		}
	}
	return nil
}
func validateRequest(r Request) error {
	if len(r.Body) > 2<<20 {
		return errors.New("request body exceeds 2 MiB")
	}
	if !httpguts.ValidHeaderFieldName(r.Method) || len(r.Method) > 32 {
		return errors.New("invalid HTTP method")
	}
	if len(r.URI) > 16<<10 || !strings.HasPrefix(r.URI, "/") || strings.HasPrefix(r.URI, "//") {
		return errors.New("invalid plugin-relative URI")
	}
	u, e := url.ParseRequestURI(r.URI)
	if e != nil || u.IsAbs() || u.Host != "" {
		return errors.New("invalid plugin-relative URI")
	}
	return checkHeaders(r.Header)
}
func (p *peer) Call(ctx context.Context, name string, in json.RawMessage) (json.RawMessage, error) {
	var res json.RawMessage
	err := p.do(ctx, "call", callRequest{name, in}, &res)
	return res, err
}
func (p *peer) do(ctx context.Context, op string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := p.conn.NewStream(ctx, &service.Streams[0], "/openice.v1.Plugin/Invoke")
	if err != nil {
		return err
	}
	if err := send(s, "invoke", op, in, nil); err != nil {
		return err
	}
	for n := 0; ; n++ {
		f, err := recv(s)
		if err != nil {
			return err
		}
		switch f.Kind {
		case "result":
			if f.Error != "" {
				return errors.New(f.Error)
			}
			return json.Unmarshal(f.Data, out)
		case "callback":
			if n >= 128 {
				return errors.New("invocation callback limit exceeded")
			}
			if len(f.Data) > 2<<20 || len(f.Op) > 32 {
				return errors.New("invalid callback dimensions")
			}
			p.mu.RLock()
			cb := p.cb
			p.mu.RUnlock()
			var result any
			var issue error
			if cb == nil {
				issue = errors.New("host callbacks unavailable")
			} else {
				result, issue = cb(ctx, f.Op, f.Data)
			}
			if err := send(s, "reply", "", result, issue); err != nil {
				return err
			}
		default:
			return errors.New("unexpected plugin frame")
		}
	}
}
