package session

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"time"

	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest-protocol/wire"
)

const (
	Version          = 1
	SessionIDBytes   = 32
	HandshakeTimeout = 5 * time.Second
	HeartbeatPeriod  = 10 * time.Second
	IdleTimeout      = 30 * time.Second
)

func Client(ctx context.Context, socket net.Conn, config *tls.Config, info *guestv1.GuestInfo, ready func()) error {
	return ClientWithHandler(ctx, socket, config, info, ready, nil)
}

// Handler handles negotiated extensions after mutual TLS has authenticated the host.
type Handler func(context.Context, *guestv1.Request) *guestv1.Response

func ClientWithHandler(ctx context.Context, socket net.Conn, config *tls.Config, info *guestv1.GuestInfo, ready func(), handler Handler) error {
	return ClientChannel(ctx, socket, config, info, ready, handler, nil)
}

// ClientChannel joins either a control session or its separately authenticated file channel.
func ClientChannel(ctx context.Context, socket net.Conn, config *tls.Config, info *guestv1.GuestInfo, ready func(), handler Handler, file *guestv1.Hello) error {
	return ClientWithWelcome(ctx, socket, config, info, ready, handler, file, nil)
}

func ClientWithWelcome(ctx context.Context, socket net.Conn, config *tls.Config, info *guestv1.GuestInfo, ready func(), handler Handler, file *guestv1.Hello, welcomeFn func(*guestv1.Welcome)) error {
	return ClientWithHealth(ctx, socket, config, info, ready, handler, file, welcomeFn, nil)
}

func ClientWithHealth(ctx context.Context, socket net.Conn, config *tls.Config, info *guestv1.GuestInfo, ready func(), handler Handler, file *guestv1.Hello, welcomeFn func(*guestv1.Welcome), healthy func() error) error {
	defer socket.Close()
	unblock := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer unblock()
	if err := socket.SetDeadline(time.Now().Add(HandshakeTimeout)); err != nil {
		return err
	}
	conn := tls.Client(socket, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("authenticate host: %w", err)
	}
	frames, _ := wire.NewFrames(wire.MaxFrameBytes)
	hello := &guestv1.Hello{
		Versions: []uint32{Version},
		Channel:  guestv1.Channel_CHANNEL_CONTROL,
	}
	if file != nil {
		hello.Channel, hello.ControlSession, hello.ChannelTicket = guestv1.Channel_CHANNEL_FILE, file.GetControlSession(), file.GetChannelTicket()
	}
	if err := frames.Write(conn, &guestv1.Frame{Body: &guestv1.Frame_Hello{Hello: hello}}); err != nil {
		return fmt.Errorf("send guest hello: %w", err)
	}
	var frame guestv1.Frame
	if err := frames.Read(conn, &frame); err != nil {
		return fmt.Errorf("read host welcome: %w", err)
	}
	welcome := frame.GetWelcome()
	if welcome == nil || welcome.GetProtocolVersion() != Version || len(welcome.GetControlSession()) != SessionIDBytes {
		return errors.New("invalid host welcome or incompatible guest version")
	}
	if file != nil && (!bytes.Equal(welcome.GetControlSession(), file.GetControlSession()) || len(welcome.GetFileChannelTicket()) != 0) {
		return errors.New("file channel welcome differs from the control session")
	}
	frames, err := wire.NewFrames(welcome.GetMaxFrameBytes())
	if err != nil {
		return err
	}
	if ready != nil {
		ready()
	}
	if welcomeFn != nil {
		welcomeFn(welcome)
	}
	for {
		if err := conn.SetDeadline(time.Now().Add(IdleTimeout)); err != nil {
			return err
		}
		if err := frames.Read(conn, &frame); err != nil {
			return fmt.Errorf("read host request: %w", err)
		}
		req := frame.GetRequest()
		if req == nil || len(req.GetRequestId()) == 0 || len(req.GetRequestId()) > 128 {
			return errors.New("invalid host request")
		}
		response := respond(req, info)
		if file != nil && req.GetAgent() != nil {
			if _, ping := req.GetAgent().GetOperation().(*guestv1.AgentRequest_Ping); !ping {
				return errors.New("unexpected agent request on file channel")
			}
		}
		if handler != nil && response.GetError().GetCode() == "unsupported" {
			if handled := handler(ctx, req); handled != nil {
				response = handled
				response.RequestId = req.GetRequestId()
			}
		}
		if err := conn.SetWriteDeadline(time.Now().Add(HandshakeTimeout)); err != nil {
			return err
		}
		if err := frames.Write(conn, &guestv1.Frame{Body: &guestv1.Frame_Response{Response: response}}); err != nil {
			return fmt.Errorf("send guest response: %w", err)
		}
		if _, ping := req.GetAgent().GetOperation().(*guestv1.AgentRequest_Ping); healthy != nil && ping && response.GetOk() != nil {
			if err := healthy(); err != nil {
				return err
			}
		}
	}
}

func respond(req *guestv1.Request, info *guestv1.GuestInfo) *guestv1.Response {
	response := &guestv1.Response{RequestId: req.GetRequestId()}
	fail := func(code, message string) *guestv1.Response {
		response.Result = &guestv1.Response_Error{Error: &guestv1.Error{Code: code, Message: message}}
		return response
	}
	// The diagnostic operations below complete in memory and are bounded by
	// socket deadlines on both peers. They work before guest time sync.
	if req.GetDeadlineUnixMillis() != 0 && req.GetDeadlineUnixMillis() <= uint64(time.Now().UnixMilli()) {
		return fail("deadline_exceeded", "request deadline elapsed")
	}
	switch req.GetAgent().GetOperation().(type) {
	case *guestv1.AgentRequest_Ping:
		response.Result = &guestv1.Response_Ok{Ok: &guestv1.Empty{}}
	case *guestv1.AgentRequest_Info, *guestv1.AgentRequest_Capabilities:
		response.Result = &guestv1.Response_Info{Info: info}
	default:
		return fail("unsupported", "operation is not available in this agent")
	}
	return response
}
