// Package rescue carries TCP and UDP traffic to approved guest-local ports
// over independently authenticated native sockets.
package rescue

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
	"unicode/utf8"

	"openqz/guest-protocol/internal/vpnkit"
)

// MaxChannels includes the authenticated channel waiting for the next flow.
const MaxChannels = 9

const (
	ping byte = iota + 1
	pong
	openTCP
	ok
	failed
	openUDP
	checkPort

	handshakeTimeout = 5 * time.Second
	heartbeat        = 10 * time.Second
)

type Flow struct {
	TCP net.Conn
	UDP chan<- UDPResult
}

type UDPResult struct {
	Conn net.Conn
	Err  error
}

// Host owns native until it is closed. incoming supplies operator-side
// connections. The destination service keeps its own authentication.
func Host(ctx context.Context, native net.Conn, config *tls.Config, incoming <-chan Flow, port uint16, ready, consumed func()) error {
	defer native.Close()
	stop := context.AfterFunc(ctx, func() { _ = native.Close() })
	defer stop()
	conn, err := authenticate(ctx, native, config)
	if err != nil {
		return err
	}
	return hostFlows(ctx, conn, incoming, port, ready, consumed)
}

type standby struct {
	net.Conn
	tls    *tls.Conn
	config *tls.Config
}

func authenticate(ctx context.Context, native net.Conn, config *tls.Config) (*tls.Conn, error) {
	if warm, ok := native.(*standby); ok {
		if warm.config != config {
			return nil, errors.New("guest binding changed")
		}
		return warm.tls, nil
	}
	conn := tls.Server(native, config)
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return nil, err
	}
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("authenticate forwarding guest: %w", err)
	}
	return conn, nil
}

// Standby authenticates one guest channel without opening a guest service.
// A successful handoff transfers ownership, including the live TLS state.
func Standby(ctx context.Context, native net.Conn, config *tls.Config, ready chan<- net.Conn) error {
	conn, err := authenticate(ctx, native, config)
	if err != nil {
		return err
	}
	warm := &standby{native, conn, config}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ready <- warm:
			return nil
		case <-ticker.C:
			if err := request(conn, ping); err != nil {
				return err
			}
			if reply, err := readByte(conn); err != nil || reply != pong {
				return errors.New("guest standby heartbeat failed")
			}
		}
	}
}

func hostFlows(ctx context.Context, conn *tls.Conn, incoming <-chan Flow, port uint16, ready, consumed func()) error {
	// Confirm the peer speaks the forwarding protocol before taking a connection.
	probe := func() error {
		if err := request(conn, ping); err != nil {
			return err
		}
		reply, err := readByte(conn)
		if err == nil && reply != pong {
			return errors.New("invalid forwarding heartbeat")
		}
		return err
	}
	if err := requestPort(conn, checkPort, port); err != nil {
		return err
	}
	if err := portResponse(conn, port); err != nil {
		return err
	}
	if ready != nil {
		ready()
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := probe(); err != nil {
				return err
			}
		case flow, alive := <-incoming:
			if !alive {
				return nil
			}
			if flow.TCP != nil {
				defer flow.TCP.Close()
			}
			op := openTCP
			if flow.UDP != nil {
				op = openUDP
			}
			err := requestPort(conn, op, port)
			if consumed != nil {
				consumed()
			}
			if err == nil {
				err = portResponse(conn, port)
			}
			if flow.UDP != nil {
				if err == nil {
					err = conn.SetDeadline(time.Time{})
				}
				// Keep the native socket registered with the host until VPNKit
				// expires or closes this client's UDP flow.
				if err != nil {
					flow.UDP <- UDPResult{Err: err}
					return err
				}
				tracked := &trackedConn{Conn: boundedWrites{fastCloseTLS{conn}}, done: make(chan struct{})}
				flow.UDP <- UDPResult{Conn: vpnkit.NewUDPConn(tracked)}
				select {
				case <-tracked.done:
				case <-ctx.Done():
				}
				return nil
			}
			if err != nil {
				return err
			}
			return relay(ctx, conn, flow.TCP)
		}
	}
}

// Guest waits for one host request and returns after the connection ends.
func Guest(ctx context.Context, native net.Conn, config *tls.Config, allowed map[uint16]bool, consumed func()) error {
	return GuestWithPolicy(ctx, native, config, func(port uint16) bool { return allowed[port] }, consumed)
}

func GuestWithPolicy(ctx context.Context, native net.Conn, config *tls.Config, allowed func(uint16) bool, consumed func()) error {
	defer native.Close()
	stop := context.AfterFunc(ctx, func() { _ = native.Close() })
	defer stop()
	conn := tls.Client(native, config)
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return err
	}
	if err := conn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("authenticate forwarding host: %w", err)
	}
	for {
		if err := conn.SetDeadline(time.Now().Add(3 * heartbeat)); err != nil {
			return err
		}
		op, err := readByte(conn)
		if err != nil {
			return err
		}
		switch op {
		case ping:
			if _, err := conn.Write([]byte{pong}); err != nil {
				return err
			}
		case checkPort, openTCP, openUDP:
			var raw [2]byte
			if _, err := io.ReadFull(conn, raw[:]); err != nil {
				return err
			}
			port := binary.BigEndian.Uint16(raw[:])
			if port == 0 || allowed == nil || !allowed(port) {
				return rejectPort(conn, fmt.Errorf("port %d is not allowed by the guest configuration", port))
			}
			if op == checkPort {
				if _, err := conn.Write([]byte{ok}); err != nil {
					return err
				}
				continue
			}
			if consumed != nil {
				consumed()
			}
			address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
			network := "tcp4"
			if op == openUDP {
				network = "udp4"
			}
			target, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, address)
			if err != nil {
				return rejectPort(conn, err)
			}
			defer target.Close()
			if _, err := conn.Write([]byte{ok}); err != nil {
				return err
			}
			if op == openUDP {
				return relayDatagrams(ctx, conn, target.(*net.UDPConn))
			}
			return relay(ctx, conn, target)
		default:
			return errors.New("invalid forwarding request")
		}
	}
}

func request(conn net.Conn, payload ...byte) error {
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return err
	}
	_, err := conn.Write(payload)
	return err
}

func requestPort(conn net.Conn, op byte, port uint16) error {
	return request(conn, op, byte(port>>8), byte(port))
}

func portResponse(conn net.Conn, port uint16) error {
	reply, err := readByte(conn)
	if err != nil {
		return err
	}
	switch reply {
	case ok:
		return nil
	case failed:
		size, err := readByte(conn)
		if err != nil {
			return err
		}
		detail := make([]byte, size)
		if _, err := io.ReadFull(conn, detail); err != nil {
			return err
		}
		return fmt.Errorf("guest port %d: %s", port, detail)
	default:
		return errors.New("invalid forwarding response")
	}
}

func rejectPort(conn net.Conn, err error) error {
	detail := err.Error()
	if len(detail) > 255 {
		detail = detail[:255]
	}
	for !utf8.ValidString(detail) && len(detail) > 0 {
		detail = detail[:len(detail)-1]
	}
	_, writeErr := conn.Write(append([]byte{failed, byte(len(detail))}, detail...))
	return errors.Join(err, writeErr)
}

func readByte(conn net.Conn) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(conn, b[:])
	return b[0], err
}

// TLS CloseWrite sends a close_notify; TCP CloseWrite emits a FIN. Both
// preserve the reverse direction until it also finishes or is cancelled.
func relay(ctx context.Context, native *tls.Conn, local net.Conn) error {
	if err := native.SetDeadline(time.Time{}); err != nil {
		return err
	}
	tcp, ok := local.(*net.TCPConn)
	if !ok {
		return errors.New("forwarding peer is not TCP")
	}
	err := vpnkit.ProxyStream(tcp, fastCloseTLS{native}, ctx.Done())
	if ctx.Err() != nil {
		return nil
	}
	return err
}

type fastCloseTLS struct{ *tls.Conn }

func (c fastCloseTLS) Close() error { return c.NetConn().Close() }
