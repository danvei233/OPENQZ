package rescue

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"openqz/guest-protocol/internal/vpnkit"
)

const MaxDatagram = vpnkit.UDPBufSize

// ServeUDP runs VPNKit's host-side datagram tracking on the public socket.
func ServeUDP(ctx context.Context, socket *net.UDPConn, dial func() (net.Conn, error), report func(error)) error {
	listener := &udpListener{UDPConn: socket, report: report}
	if socket.LocalAddr().(*net.UDPAddr).IP.IsUnspecified() {
		if err := enableUDPPacketInfo(socket); err != nil {
			return fmt.Errorf("enable UDP destination and interface metadata: %w", err)
		}
		listener.wildcard = true
	}
	proxy := vpnkit.NewUDPProxy(listener, dial, 4)
	defer proxy.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	return proxy.Run(report)
}

type udpListener struct {
	*net.UDPConn
	report   func(error)
	wildcard bool
}

func (s *udpListener) ReadPacket(p []byte) (int, vpnkit.UDPPeer, error) {
	if !s.wildcard {
		n, remote, err := s.ReadFromUDPAddrPort(p)
		return n, vpnkit.UDPPeer{Remote: remote}, err
	}
	var oob [64]byte
	for {
		n, oobn, _, remote, err := s.ReadMsgUDPAddrPort(p, oob[:])
		if err != nil {
			return 0, vpnkit.UDPPeer{}, err
		}
		local, idx := readUDPPacketInfo(oob[:oobn])
		if local.IsValid() && !local.IsUnspecified() && idx > 0 {
			return n, vpnkit.UDPPeer{Remote: remote, LocalIP: local, IfIndex: idx}, nil
		}
		s.report(fmt.Errorf("missing UDP destination or interface for datagram from %s", remote))
	}
}

func (s *udpListener) WritePacket(p []byte, peer vpnkit.UDPPeer) (int, error) {
	if !s.wildcard {
		return s.WriteToUDPAddrPort(p, peer.Remote)
	}
	_, _, err := s.WriteMsgUDPAddrPort(p, writeUDPPacketInfo(peer.LocalIP, peer.IfIndex), peer.Remote)
	if err != nil {
		return 0, err
	}
	// UDP sends are atomic. Winsock can complete WSASendMsg successfully while
	// reporting zero bytes through its overlapped completion.
	return len(p), nil
}

type trackedConn struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func (c *trackedConn) Close() error {
	c.once.Do(func() {
		_ = c.Conn.Close()
		close(c.done)
	})
	return nil
}

// Datagram writes have a bounded I/O wait, separate from the lifetime of the
// host listener. This also keeps one stalled client from blocking the UDP socket.
type boundedWrites struct{ fastCloseTLS }

func (c boundedWrites) Write(p []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return 0, err
	}
	return c.fastCloseTLS.Write(p)
}

type udpTarget struct{ *net.UDPConn }

func (u udpTarget) Write(p []byte) (int, error) {
	if len(p) > 0 {
		return u.UDPConn.Write(p)
	}
	n, _, err := u.WriteMsgUDP(p, nil, nil)
	return n, err
}

func relayDatagrams(ctx context.Context, native *tls.Conn, target *net.UDPConn) error {
	if err := native.SetDeadline(time.Time{}); err != nil {
		return err
	}
	conn := vpnkit.NewUDPConn(boundedWrites{fastCloseTLS{native}})
	closeBoth := func() { _ = conn.Close(); _ = target.Close() }
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	result := make(chan error, 1)
	go func() { result <- copyPackets(conn, target) }()
	err := copyPackets(udpTarget{target}, conn)
	closeBoth()
	return errors.Join(normalDatagramEnd(ctx, err), normalDatagramEnd(ctx, <-result))
}

func copyPackets(dst io.Writer, src io.Reader) error {
	buf := make([]byte, MaxDatagram)
	for {
		n, err := src.Read(buf)
		if err != nil {
			return err
		}
		written, err := dst.Write(buf[:n])
		if err != nil {
			return err
		}
		if written != n {
			return fmt.Errorf("forward UDP datagram to %T: wrote %d of %d bytes: %w", dst, written, n, io.ErrShortWrite)
		}
	}
}

func normalDatagramEnd(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
