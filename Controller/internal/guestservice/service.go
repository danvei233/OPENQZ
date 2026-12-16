// Package guestservice owns native guest connections, status and authorized
// operations for the controller process.
package guestservice

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime"
	"sort"
	"sync"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/rescue"
	"openqz/guest-protocol/session"
	"openqz/guest-protocol/trust"
	guestv1 "openqz/guest-protocol/v1"
)

type Service struct {
	mu          sync.RWMutex
	rescueMu    sync.Mutex
	byPeer      map[string]*entry
	byID        map[hostv1.ID]*entry
	rescue      map[uint32]*sharedRescueListener
	epoch       string
	filePort    uint32
	rescuePort  uint32
	credentials trust.Credentials
}

type entry struct {
	config         Guest
	tls            *tls.Config
	rescueTLS      *tls.Config
	active         *control
	pending        *control
	fileHandshakes int
	status         hostv1.GuestStatus
	events         statusJournal
}

type control struct {
	net.Conn
	cancel         context.CancelFunc
	rpc            *session.RPC
	fileRPC        *session.RPC
	fileID, ticket []byte
	ticketUntil    time.Time
	fileConn       *fileConnection
	activated      chan struct{}
}

func (c *control) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	_ = c.Close()
}

func New(cfg Config) (*Service, error) {
	bindings, err := cfg.bindings()
	if err != nil {
		return nil, err
	}
	s := &Service{
		byPeer:     make(map[string]*entry, len(bindings)),
		byID:       make(map[hostv1.ID]*entry, len(bindings)),
		rescue:     make(map[uint32]*sharedRescueListener),
		epoch:      newEpoch(),
		filePort:   cfg.FilePort,
		rescuePort: cfg.RescuePort,
	}
	credentials := trust.Credentials{CA: cfg.PeerCA, Certificate: cfg.Certificate, PrivateKey: cfg.PrivateKey}
	s.credentials = credentials
	if cfg.EnrolledCertificate != "" {
		s.credentials = trust.Credentials{CA: cfg.EnrolledCA, Certificate: cfg.EnrolledCertificate, PrivateKey: cfg.EnrolledPrivateKey}
	}
	for _, b := range bindings {
		tlsConfig, err := trust.Server(credentials, b.CertSHA256)
		if err != nil {
			return nil, fmt.Errorf("instance %d: %w", b.ID, err)
		}
		var rescueConfig *tls.Config
		if cfg.RescuePort != 0 {
			rescueConfig, err = trust.RescueServer(credentials, b.CertSHA256)
			if err != nil {
				return nil, fmt.Errorf("instance %d rescue: %w", b.ID, err)
			}
		}
		e := &entry{config: b, tls: tlsConfig, rescueTLS: rescueConfig, status: hostv1.GuestStatus{
			Instance: hostv1.InstanceKey{ID: b.ID, ProviderRef: b.ProviderRef},
			State:    hostv1.GuestOffline, ReasonCode: "waiting_for_guest", ObservedAt: time.Now().UTC(),
		}}
		s.byID[b.ID], s.byPeer[b.Peer] = e, e
	}
	return s, nil
}

// Snapshot is for the controller's local operator CLI. No listener on the
// management network or plugin process has access to this method.
func (s *Service) Snapshot() []hostv1.GuestStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]hostv1.GuestStatus, 0, len(s.byID))
	for _, e := range s.byID {
		out = append(out, cloneStatus(e.status))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Instance.ID < out[j].Instance.ID })
	return out
}

func (s *Service) Listen(controlPort uint32) (net.Listener, error) {
	return listenNative(controlPort)
}

func (s *Service) acquireRescueListener(port uint32) (*sharedRescueListener, error) {
	s.rescueMu.Lock()
	defer s.rescueMu.Unlock()
	if listener := s.rescue[port]; listener != nil {
		listener.refs++
		return listener, nil
	}
	native, err := listenNative(port)
	if err != nil {
		return nil, err
	}
	listener := newSharedRescueListener(native)
	listener.refs = 1
	s.rescue[port] = listener
	return listener, nil
}

func (s *Service) releaseRescueListener(port uint32, listener *sharedRescueListener) {
	s.rescueMu.Lock()
	defer s.rescueMu.Unlock()
	if s.rescue[port] != listener {
		return
	}
	listener.refs--
	if listener.refs == 0 {
		delete(s.rescue, port)
		listener.close()
	}
}

// Serve takes ownership of a listener and the accepted connections.
func (s *Service) Serve(parent context.Context, listener net.Listener) error {
	if s.filePort == 0 {
		return s.serve(parent, listener, nativePeer)
	}
	files, err := listenNative(s.filePort)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen for guest file channel: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	failed := make(chan error, 1)
	go func() {
		failed <- s.serveFiles(ctx, files)
		cancel()
	}()
	controlErr := s.serve(ctx, listener, nativePeer)
	cancel()
	fileErr := <-failed
	if errors.Is(fileErr, context.Canceled) && parent.Err() != nil {
		fileErr = nil
	}
	return errors.Join(controlErr, fileErr)
}

func (s *Service) serve(parent context.Context, listener net.Listener, identify func(net.Addr) string) error {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	var running sync.WaitGroup
	defer func() {
		cancel()
		stop()
		_ = listener.Close()
		running.Wait()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept guest connection: %w", err)
		}
		s.mu.RLock()
		e := s.byPeer[identify(conn.RemoteAddr())]
		s.mu.RUnlock()
		if e == nil {
			_ = conn.Close()
			continue
		}
		controlCtx, stop := context.WithCancel(ctx)
		c := &control{Conn: conn, cancel: stop}
		if !s.reserve(e, c) {
			c.stop()
			continue
		}
		running.Go(func() {
			defer stop()
			s.serveGuest(controlCtx, c, e)
		})
	}
}

func (s *Service) reserve(e *entry, c *control) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.pending != nil {
		return false
	}
	c.activated = make(chan struct{})
	e.pending = c
	if e.active == nil {
		e.transition(hostv1.GuestConnecting, "")
	}
	return true
}

func (s *Service) serveGuest(ctx context.Context, c *control, e *entry) {
	var offer session.FileOffer
	if s.filePort != 0 {
		offer = func(id []byte) []byte { return s.offerFile(e, c, id) }
	}
	err := session.ServeWithFileOffer(ctx, c, e.tls, false, offer, func(info *guestv1.GuestInfo, rpc *session.RPC) error {
		transport := hostv1.GuestTransport(info.GetTransport())
		// Linux exposes Hyper-V sockets through AF_VSOCK. The host has already
		// identified the native VM peer and verified its pinned certificate.
		if transport == "hyperv" || (runtime.GOOS == "windows" && info.GetOs() == "linux" && transport == hostv1.GuestVSock && e.config.Transport == hostv1.GuestHVSocket) {
			transport = hostv1.GuestHVSocket
		}
		if transport != e.config.Transport {
			return fmt.Errorf("%w: guest transport differs from its binding", session.ErrIncompatible)
		}
		env := &hostv1.GuestEnvironment{
			AgentVersion: info.GetAgentVersion(), ProtocolVersion: info.GetProtocolVersion(),
			OS: info.GetOs(), Distribution: info.GetDistribution(), OSVersion: info.GetOsVersion(),
			Arch: info.GetArch(), Hostname: info.GetHostname(), Hypervisor: info.GetHypervisor(),
			Transport: transport, Privilege: info.GetPrivilege(),
			Shells:       append([]string(nil), info.GetShells()...),
			Capabilities: append([]string(nil), info.GetCapabilities()...),
		}
		c.rpc = rpc
		if err := s.activate(ctx, e, c, env); err != nil {
			return err
		}
		if s.rescuePort != 0 && e.rescueTLS != nil {
			go s.warmRemote(ctx, e)
		}
		return nil
	}, func() { s.heartbeat(e, c) })
	if s.disconnect(ctx, e, c, err) && err != nil && ctx.Err() == nil {
		slog.Warn("guest control disconnected", "instance_id", e.config.ID, "error", err)
	}
}

func (s *Service) warmRemote(ctx context.Context, e *entry) {
	native, err := s.acquireRescueListener(s.rescuePort)
	if err != nil {
		return
	}
	defer s.releaseRescueListener(s.rescuePort, native)
	peer := e.config.Peer
	_, remove := native.subscribe(peer)
	defer remove()
	native.mu.Lock()
	raw, warm := native.queues[peer], native.warm[peer]
	native.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-native.done:
			return
		case c := <-raw:
			if err := rescue.Standby(ctx, c, e.rescueTLS, warm); err != nil {
				c.Close()
			}
		}
	}
}

// activate replaces the previous control only after TLS, version, transport
// and the initial ping have all been verified.
func (s *Service) activate(ctx context.Context, e *entry, c *control, env *hostv1.GuestEnvironment) error {
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	if e.pending != c {
		s.mu.Unlock()
		return errors.New("guest handshake is no longer current")
	}
	old := e.active
	if old != nil && old.fileConn != nil {
		_ = old.fileConn.conn.Close()
	}
	e.active, e.pending = c, nil
	e.status.Generation++
	e.status.Environment = env
	e.seen()
	e.transition(hostv1.GuestOnline, "")
	close(c.activated)
	s.mu.Unlock()
	if old != nil {
		old.stop()
	}
	return nil
}

func (s *Service) heartbeat(e *entry, c *control) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.active == c {
		e.seen()
	}
}

func (s *Service) disconnect(ctx context.Context, e *entry, c *control, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch c {
	case e.pending:
		e.pending = nil
		close(c.activated)
		if e.active != nil {
			// A rejected candidate leaves the authenticated connection intact.
			return true
		}
	case e.active:
		e.active = nil
		if c.fileConn != nil {
			_ = c.fileConn.conn.Close()
		}
		if e.pending != nil && ctx.Err() == nil {
			e.transition(hostv1.GuestConnecting, "")
			return true
		}
	default:
		return false // Late result from a superseded connection.
	}
	switch {
	case ctx.Err() != nil:
		e.transition(hostv1.GuestOffline, "host_stopped")
	case errors.Is(err, session.ErrAuthentication):
		e.transition(hostv1.GuestTrustFailed, "authentication_failed")
	case errors.Is(err, session.ErrIncompatible):
		e.transition(hostv1.GuestIncompatible, "protocol_incompatible")
	default:
		e.transition(hostv1.GuestOffline, "control_disconnected")
	}
	return true
}
