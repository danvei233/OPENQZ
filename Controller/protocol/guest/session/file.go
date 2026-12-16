package session

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"slices"
	"time"

	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest-protocol/wire"
)

// ServeFile authenticates separately and consumes a one-time control ticket
// before making the negotiated RPC client available.
func ServeFile(ctx context.Context, socket net.Conn, config *tls.Config, accept func(*guestv1.Hello) error, ready func(*RPC) error) error {
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	if err := socket.SetDeadline(time.Now().Add(HandshakeTimeout)); err != nil {
		return err
	}
	conn := tls.Server(socket, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrAuthentication, err)
	}
	frames, _ := wire.NewFrames(wire.MaxFrameBytes)
	var frame guestv1.Frame
	if err := frames.Read(conn, &frame); err != nil {
		return fmt.Errorf("read file hello: %w", err)
	}
	hello := frame.GetHello()
	if hello.GetChannel() != guestv1.Channel_CHANNEL_FILE || !slices.Contains(hello.GetVersions(), uint32(Version)) ||
		len(hello.GetControlSession()) != SessionIDBytes || len(hello.GetChannelTicket()) != SessionIDBytes {
		return fmt.Errorf("%w: invalid file channel hello", ErrIncompatible)
	}
	if err := accept(hello); err != nil {
		return err
	}
	if err := frames.Write(conn, &guestv1.Frame{Body: &guestv1.Frame_Welcome{Welcome: &guestv1.Welcome{
		ProtocolVersion: Version, ControlSession: hello.GetControlSession(), MaxFrameBytes: wire.MaxFrameBytes,
	}}}); err != nil {
		return err
	}
	rpc := newRPC(conn, frames)
	defer rpc.finish()
	if err := ready(rpc); err != nil {
		return err
	}
	ticker := time.NewTicker(HeartbeatPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			req := &guestv1.Request{Operation: &guestv1.Request_Agent{Agent: &guestv1.AgentRequest{
				Operation: &guestv1.AgentRequest_Ping{Ping: &guestv1.Empty{}},
			}}}
			response, err := rpc.Call(ctx, req)
			if err != nil {
				return err
			}
			if response.GetOk() == nil {
				return fmt.Errorf("%w: invalid file channel heartbeat", ErrIncompatible)
			}
		}
	}
}
