package session

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"

	guestv1 "openqz/guest-protocol/v1"
	"openqz/guest-protocol/wire"
)

var (
	ErrAuthentication = errors.New("guest authentication failed")
	ErrIncompatible   = errors.New("incompatible guest protocol")
)

// Probe verifies the startup path using authenticated, read-only requests.
func Probe(ctx context.Context, socket net.Conn, config *tls.Config, once bool, observe func(*guestv1.GuestInfo)) error {
	return Serve(ctx, socket, config, once, func(info *guestv1.GuestInfo) error {
		if observe != nil {
			observe(info)
		}
		return nil
	}, nil)
}

// Serve holds a verified control connection until cancellation, loss of a
// heartbeat, or the observer rejecting the negotiated guest environment.
func Serve(ctx context.Context, socket net.Conn, config *tls.Config, once bool, online func(*guestv1.GuestInfo) error, heartbeat func()) error {
	return ServeWithRPC(ctx, socket, config, once, func(info *guestv1.GuestInfo, _ *RPC) error {
		if online != nil {
			return online(info)
		}
		return nil
	}, heartbeat)
}

func ServeWithRPC(ctx context.Context, socket net.Conn, config *tls.Config, once bool, online func(*guestv1.GuestInfo, *RPC) error, heartbeat func()) error {
	return ServeWithFileOffer(ctx, socket, config, once, nil, online, heartbeat)
}

type FileOffer func(controlID []byte) []byte

func ServeWithFileOffer(ctx context.Context, socket net.Conn, config *tls.Config, once bool, offer FileOffer, online func(*guestv1.GuestInfo, *RPC) error, heartbeat func()) error {
	defer socket.Close()
	unblock := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer unblock()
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
		return fmt.Errorf("read guest hello: %w", err)
	}
	hello := frame.GetHello()
	if hello == nil || hello.GetChannel() != guestv1.Channel_CHANNEL_CONTROL ||
		len(hello.GetControlSession()) != 0 || len(hello.GetChannelTicket()) != 0 ||
		!slices.Contains(hello.GetVersions(), uint32(Version)) {
		return fmt.Errorf("%w: invalid guest hello or version", ErrIncompatible)
	}
	controlSession := make([]byte, SessionIDBytes)
	if _, err := rand.Read(controlSession); err != nil {
		return err
	}
	var ticket []byte
	if offer != nil {
		ticket = offer(controlSession)
	}
	if err := frames.Write(conn, &guestv1.Frame{Body: &guestv1.Frame_Welcome{Welcome: &guestv1.Welcome{
		ProtocolVersion:   Version,
		ControlSession:    controlSession,
		FileChannelTicket: ticket,
		MaxFrameBytes:     wire.MaxFrameBytes,
	}}}); err != nil {
		return err
	}
	rpc := newRPC(conn, frames)
	defer rpc.finish()
	request := func(id string, op *guestv1.AgentRequest) (*guestv1.Response, error) {
		return rpc.Call(ctx, &guestv1.Request{RequestId: id, Operation: &guestv1.Request_Agent{Agent: op}})
	}
	response, err := request("info", &guestv1.AgentRequest{Operation: &guestv1.AgentRequest_Info{Info: &guestv1.Empty{}}})
	if err != nil {
		return err
	}
	info := response.GetInfo()
	if info == nil || info.GetProtocolVersion() != Version || info.GetAgentVersion() == "" {
		return fmt.Errorf("%w: invalid guest info", ErrIncompatible)
	}
	ping := &guestv1.AgentRequest{Operation: &guestv1.AgentRequest_Ping{Ping: &guestv1.Empty{}}}
	checkPing := func(id string) error {
		reply, err := request(id, ping)
		if err != nil {
			return err
		}
		if reply.GetOk() == nil {
			return errors.New("invalid guest ping response")
		}
		return nil
	}
	if err := checkPing("ping-0"); err != nil {
		return err
	}
	if online != nil {
		if err := online(info, rpc); err != nil {
			return err
		}
	}
	if once {
		return nil
	}
	ticker := time.NewTicker(HeartbeatPeriod)
	defer ticker.Stop()
	for seq := uint64(1); ; seq++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if err := checkPing("ping-" + strconv.FormatUint(seq, 10)); err != nil {
			return err
		}
		if heartbeat != nil {
			heartbeat()
		}
	}
}
