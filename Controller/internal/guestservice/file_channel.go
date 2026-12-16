package guestservice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"openqz/guest-protocol/session"
	guestv1 "openqz/guest-protocol/v1"
)

type fileConnection struct {
	conn net.Conn
}

func (s *Service) offerFile(e *entry, c *control, id []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.pending != c {
		return nil
	}
	c.fileID, c.ticket = id, make([]byte, session.SessionIDBytes)
	_, _ = rand.Read(c.ticket)
	c.ticketUntil = time.Now().Add(30 * time.Second)
	return c.ticket
}

func (s *Service) serveFiles(parent context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	var wg sync.WaitGroup
	defer func() {
		cancel()
		stop()
		_ = listener.Close()
		wg.Wait()
	}()
	for {
		socket, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			_ = listener.Close()
			return fmt.Errorf("accept guest file channel: %w", err)
		}
		s.mu.Lock()
		e := s.byPeer[nativePeer(socket.RemoteAddr())]
		if e == nil || (e.active == nil && e.pending == nil) || e.fileHandshakes >= 2 {
			s.mu.Unlock()
			_ = socket.Close()
			continue
		}
		e.fileHandshakes++
		s.mu.Unlock()
		wg.Go(func() {
			var c *control
			f := &fileConnection{conn: socket}
			handshake := true
			err := session.ServeFile(ctx, socket, e.tls, func(hello *guestv1.Hello) error {
				c = s.fileControl(ctx, e, hello.GetControlSession())
				s.mu.Lock()
				defer s.mu.Unlock()
				if c == nil || e.active != c || c.fileConn != nil || e.status.Environment == nil ||
					!slices.Contains(e.status.Environment.Capabilities, "file.channel") ||
					time.Now().After(c.ticketUntil) || subtle.ConstantTimeCompare(c.fileID, hello.GetControlSession()) != 1 ||
					subtle.ConstantTimeCompare(c.ticket, hello.GetChannelTicket()) != 1 {
					return errors.New("guest file ticket was rejected")
				}
				c.ticket = nil
				c.fileConn = f
				return nil
			}, func(rpc *session.RPC) error {
				s.mu.Lock()
				defer s.mu.Unlock()
				e.fileHandshakes--
				handshake = false
				if e.active != c || c.fileConn != f {
					return ErrGuestChanged
				}
				c.fileRPC = rpc
				return nil
			})
			s.mu.Lock()
			if handshake {
				e.fileHandshakes--
			}
			if c != nil && c.fileConn == f {
				c.fileConn, c.fileRPC = nil, nil
			}
			s.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				slog.Debug("guest file channel disconnected", "instance_id", e.config.ID, "error", err)
			}
		})
	}
}

// The file connection can arrive before the first control ping completes.
// Wait only for the pending control named by this authenticated file client.
func (s *Service) fileControl(ctx context.Context, e *entry, id []byte) *control {
	s.mu.RLock()
	if c := e.active; c != nil && bytes.Equal(c.fileID, id) {
		s.mu.RUnlock()
		return c
	}
	c := e.pending
	if c == nil || !bytes.Equal(c.fileID, id) {
		s.mu.RUnlock()
		return nil
	}
	s.mu.RUnlock()
	wait, cancel := context.WithTimeout(ctx, session.HandshakeTimeout)
	defer cancel()
	select {
	case <-c.activated:
		return c // The caller verifies that it became and remains active.
	case <-wait.Done():
		return nil
	}
}
