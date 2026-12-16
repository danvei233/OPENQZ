package guestservice

import (
	"context"
	"net"
	"sync"
)

type sharedRescueListener struct {
	listener   net.Listener
	queues     map[string]chan net.Conn
	warm       map[string]chan net.Conn
	refsByPeer map[string]int
	mu         sync.Mutex
	done       chan struct{}
	once       sync.Once
	refs       int
}

func newSharedRescueListener(listener net.Listener) *sharedRescueListener {
	shared := &sharedRescueListener{
		listener: listener,
		queues:   make(map[string]chan net.Conn),
		warm:     make(map[string]chan net.Conn),
		done:     make(chan struct{}),
	}
	go shared.accept()
	return shared
}

func (s *sharedRescueListener) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			// A closed listener or transient fatal accept error must not
			// spin forever. Closing the pool wakes all waiting consumers.
			s.close()
			return
		}
		s.mu.Lock()
		q := s.queues[nativePeer(conn.RemoteAddr())]
		select {
		case q <- conn:
		default:
			_ = conn.Close()
		}
		s.mu.Unlock()
	}
}

// Route by the transport peer before TLS so concurrent VMs never consume
// each other's channels. Each forward still checks the pinned certificate.
func (s *sharedRescueListener) subscribe(peer string) (func(context.Context) (net.Conn, error), func()) {
	s.mu.Lock()
	q := s.queues[peer]
	if q == nil {
		// A guest starts its TLS timeout on dial. Do not leave unclaimed
		// raw connections in a queue until they have already timed out.
		q = make(chan net.Conn)
		s.queues[peer] = q
		s.warm[peer] = make(chan net.Conn)
	}
	if s.refsByPeer == nil {
		s.refsByPeer = map[string]int{}
	}
	s.refsByPeer[peer]++
	warm := s.warm[peer]
	s.mu.Unlock()
	return func(ctx context.Context) (net.Conn, error) {
			select {
			case c := <-warm:
				return c, nil
			default:
			}
			select {
			case c := <-warm:
				return c, nil
			case c := <-q:
				return c, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-s.done:
				return nil, net.ErrClosed
			}
		}, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.refsByPeer[peer]--
			if s.refsByPeer[peer] == 0 {
				delete(s.refsByPeer, peer)
				delete(s.queues, peer)
				delete(s.warm, peer)
			}
		}
}
func (s *sharedRescueListener) close() {
	s.once.Do(func() { close(s.done); _ = s.listener.Close() })
}
