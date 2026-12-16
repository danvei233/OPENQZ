// Derived from moby/vpnkit, go/pkg/libproxy/udp_proxy.go (Apache-2.0).
package vpnkit

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	UDPConnTrackTimeout = 90 * time.Second
	UDPBufSize          = 65507
)

// UDPPeer identifies both ends of a flow on a wildcard listener.
type UDPPeer struct {
	Remote  netip.AddrPort
	LocalIP netip.Addr
	IfIndex uint32
}

type UDPListener interface {
	ReadPacket([]byte) (int, UDPPeer, error)
	WritePacket([]byte, UDPPeer) (int, error)
	Close() error
}

// UDPProxy maintains one VPNKit datagram connection per frontend flow.
type UDPProxy struct {
	listener       UDPListener
	dial           func() (net.Conn, error)
	connTrackTable map[UDPPeer]net.Conn
	connTrackLock  sync.Mutex
	replyLoops     sync.WaitGroup
	limit          int
	closed         bool
}

func NewUDPProxy(listener UDPListener, dial func() (net.Conn, error), limit int) *UDPProxy {
	return &UDPProxy{
		listener:       listener,
		dial:           dial,
		connTrackTable: make(map[UDPPeer]net.Conn),
		limit:          limit,
	}
}

func (proxy *UDPProxy) replyLoop(proxyConn net.Conn, client UDPPeer, report func(error)) {
	defer proxy.replyLoops.Done()
	defer func() {
		proxy.connTrackLock.Lock()
		delete(proxy.connTrackTable, client)
		proxy.connTrackLock.Unlock()
		_ = proxyConn.Close()
	}()

	readBuf := make([]byte, UDPBufSize)
	for {
		if err := proxyConn.SetReadDeadline(time.Now().Add(UDPConnTrackTimeout)); err != nil {
			return
		}
		read, err := proxyConn.Read(readBuf)
		if err != nil {
			var timeout net.Error
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !(errors.As(err, &timeout) && timeout.Timeout()) {
				report(err)
			}
			return
		}
		written, err := proxy.listener.WritePacket(readBuf[:read], client)
		if err == nil && written != read {
			err = io.ErrShortWrite
		}
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				report(err)
			}
			return
		}
	}
}

func (proxy *UDPProxy) Run(report func(error)) error {
	readBuf := make([]byte, UDPBufSize)
	for {
		read, from, err := proxy.listener.ReadPacket(readBuf)
		if err != nil {
			return err
		}
		proxy.connTrackLock.Lock()
		proxyConn, hit := proxy.connTrackTable[from]
		limitReached := len(proxy.connTrackTable) >= proxy.limit
		proxy.connTrackLock.Unlock()
		if !hit {
			if limitReached {
				continue
			}
			proxyConn, err = proxy.dial()
			if err != nil {
				report(err)
				continue
			}
			proxy.connTrackLock.Lock()
			if proxy.closed {
				proxy.connTrackLock.Unlock()
				_ = proxyConn.Close()
				return net.ErrClosed
			}
			proxy.connTrackTable[from] = proxyConn
			proxy.replyLoops.Add(1)
			proxy.connTrackLock.Unlock()
			go proxy.replyLoop(proxyConn, from, report)
		}
		// Refresh on inbound traffic too, including one-way UDP streams.
		if err = proxyConn.SetReadDeadline(time.Now().Add(UDPConnTrackTimeout)); err == nil {
			var written int
			written, err = proxyConn.Write(readBuf[:read])
			if err == nil && written != read {
				err = io.ErrShortWrite
			}
		}
		if err != nil && !errors.Is(err, net.ErrClosed) {
			report(err)
		}
	}
}

func (proxy *UDPProxy) Close() {
	_ = proxy.listener.Close()
	proxy.connTrackLock.Lock()
	proxy.closed = true
	for _, conn := range proxy.connTrackTable {
		_ = conn.Close()
	}
	proxy.connTrackLock.Unlock()
	proxy.replyLoops.Wait()
}
