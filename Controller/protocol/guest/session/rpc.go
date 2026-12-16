package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest-protocol/wire"
)

// RPC serializes control exchanges with the heartbeat. Application operations
// are bounded exchanges; waiting for a process happens through status polls.
type RPC struct {
	conn   net.Conn
	frames wire.Frames
	token  chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newRPC(conn net.Conn, frames wire.Frames) *RPC {
	return &RPC{conn: conn, frames: frames, token: make(chan struct{}, 1), done: make(chan struct{})}
}

func (r *RPC) Done() <-chan struct{} { return r.done }
func (r *RPC) finish()               { r.once.Do(func() { close(r.done) }) }

type RemoteError struct {
	Code, Message string
	Retryable     bool
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("guest %s: %s", e.Code, e.Message)
}

func (r *RPC) Call(ctx context.Context, request *guestv1.Request) (*guestv1.Response, error) {
	select {
	case r.token <- struct{}{}:
		defer func() { <-r.token }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.done:
		return nil, net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-r.done:
		return nil, net.ErrClosed
	default:
	}
	// Finish a request already on the wire to preserve frame alignment.
	// This exchange has a short transport deadline regardless of caller expiry.
	return r.exchange(request)
}

func (r *RPC) exchange(req *guestv1.Request) (*guestv1.Response, error) {
	if req.RequestId == "" {
		var id [16]byte
		_, _ = rand.Read(id[:])
		req.RequestId = hex.EncodeToString(id[:])
	}
	failed := true
	defer func() {
		if failed {
			_ = r.conn.Close()
			r.finish()
		}
	}()
	if err := r.conn.SetDeadline(time.Now().Add(HandshakeTimeout)); err != nil {
		return nil, err
	}
	if err := r.frames.Write(r.conn, &guestv1.Frame{Body: &guestv1.Frame_Request{Request: req}}); err != nil {
		return nil, fmt.Errorf("send guest request: %w", err)
	}
	var frame guestv1.Frame
	if err := r.frames.Read(r.conn, &frame); err != nil {
		return nil, fmt.Errorf("read guest response: %w", err)
	}
	reply := frame.GetResponse()
	if reply.GetRequestId() != req.GetRequestId() || reply.GetResult() == nil {
		return nil, errors.New("unexpected guest response")
	}
	failed = false
	if failure := reply.GetError(); failure != nil {
		return nil, &RemoteError{Code: failure.GetCode(), Message: failure.GetMessage(), Retryable: failure.GetRetryable()}
	}
	return reply, nil
}
