package guestservice

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/rescue"
	"openqz/guest-protocol/trust"
)

type RescueEvent struct {
	Instance hostv1.ID `json:"instance"`
	State    string    `json:"state"`
	Address  string    `json:"address,omitempty"`
	HostPort int       `json:"host_port,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// StartNativeForward starts a host-port forward for a configured guest while
// sharing the authenticated native rescue listener with other forwards.
func (s *Service) StartNativeForward(ctx context.Context, instance hostv1.ID, port, hostPort uint16, notify func(RescueEvent)) error {
	return s.startForward(ctx, instance, port, hostPort, notify, false)
}

// Website upstreams must only be reachable through the Host/SNI gateway.
func (s *Service) StartWebForward(ctx context.Context, instance hostv1.ID, port uint16, notify func(RescueEvent)) error {
	return s.startForward(ctx, instance, port, 0, notify, true)
}

func (s *Service) StartRemoteForward(ctx context.Context, id hostv1.ID, ref string, port uint16, notify func(RescueEvent)) error {
	s.mu.RLock()
	e := s.byID[id]
	s.mu.RUnlock()
	if e == nil || ref == "" || e.config.ProviderRef != hostv1.ProviderRef(ref) || s.rescuePort == 0 || (port != 22 && port != 3389) {
		return ErrStatusNotFound
	}
	native, err := s.acquireRescueListener(s.rescuePort)
	if err != nil {
		return err
	}
	defer s.releaseRescueListener(s.rescuePort, native)
	accept, remove := native.subscribe(e.config.Peer)
	defer remove()
	return serveForward(ctx, e.config, e.rescueTLS, accept, nativePeer, port, 0, notify, true)
}

func (s *Service) startForward(ctx context.Context, instance hostv1.ID, port, hostPort uint16, notify func(RescueEvent), private bool) error {
	s.mu.RLock()
	e := s.byID[instance]
	s.mu.RUnlock()
	if e == nil {
		return ErrStatusNotFound
	}
	if s.rescuePort == 0 || port == 0 {
		return errors.New("rescue_port and a guest port are required")
	}
	native, err := s.acquireRescueListener(s.rescuePort)
	if err != nil {
		return err
	}
	defer s.releaseRescueListener(s.rescuePort, native)
	accept, remove := native.subscribe(e.config.Peer)
	defer remove()
	return serveForward(ctx, e.config, e.rescueTLS, accept, nativePeer, port, hostPort, notify, private)
}

// StartForward prepares an authenticated native listener for one approved
// VM. The returned function owns it until the supplied lifetime is cancelled.
func (o *Operations) StartForward(ctx context.Context, scope hostv1.GuestScope, port uint16) (func(context.Context, func(RescueEvent)) error, error) {
	if err := o.authorizeAction(ctx, scope, hostv1.GuestRescueAccess); err != nil {
		return nil, err
	}
	o.service.mu.RLock()
	e := o.service.byID[scope.Instance.ID]
	o.service.mu.RUnlock()
	if e == nil || e.config.ProviderRef != scope.Instance.ProviderRef {
		return nil, ErrStatusNotFound
	}
	if o.service.rescuePort == 0 || port == 0 {
		return nil, errors.New("rescue_port and a guest port are required")
	}
	native, err := o.service.acquireRescueListener(o.service.rescuePort)
	if err != nil {
		return nil, err
	}
	return func(life context.Context, notify func(RescueEvent)) error {
		defer o.service.releaseRescueListener(o.service.rescuePort, native)
		accept, remove := native.subscribe(e.config.Peer)
		defer remove()
		return runForwardWithAccept(life, e.config, e.rescueTLS, accept, nativePeer, port, 0, notify)
	}, nil
}

// RescueForward creates a host port for one configured VM and guest port.
// Cancelling ctx closes the listener and all established connections.
func RescueForward(ctx context.Context, cfg Config, instance hostv1.ID, port, hostPort uint16, notify func(RescueEvent)) error {
	bindings, err := cfg.bindings()
	if err != nil {
		return err
	}
	if cfg.RescuePort == 0 || port == 0 {
		return errors.New("rescue_port and a guest port are required")
	}
	for _, b := range bindings {
		if b.ID != instance {
			continue
		}
		config, err := trust.RescueServer(trust.Credentials{
			CA: cfg.PeerCA, Certificate: cfg.Certificate, PrivateKey: cfg.PrivateKey,
		}, b.CertSHA256)
		if err != nil {
			return err
		}
		native, err := listenNative(cfg.RescuePort)
		if err != nil {
			return err
		}
		return runForward(ctx, b, config, native, nativePeer, port, hostPort, notify)
	}
	return ErrStatusNotFound
}

func runForward(parent context.Context, binding Guest, config *tls.Config, native net.Listener, identify func(net.Addr) string, port, fixedHostPort uint16, notify func(RescueEvent)) error {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { _ = native.Close() })
	defer func() {
		cancel()
		stop()
		_ = native.Close()
	}()
	accept := func(context.Context) (net.Conn, error) {
		return native.Accept()
	}
	return runForwardWithAccept(ctx, binding, config, accept, identify, port, fixedHostPort, notify)
}

func runForwardWithAccept(parent context.Context, binding Guest, config *tls.Config, accept func(context.Context) (net.Conn, error), identify func(net.Addr) string, port, fixedHostPort uint16, notify func(RescueEvent)) error {
	return serveForward(parent, binding, config, accept, identify, port, fixedHostPort, notify, false)
}

func serveForward(parent context.Context, binding Guest, config *tls.Config, accept func(context.Context) (net.Conn, error), identify func(net.Addr) string, port, fixedHostPort uint16, notify func(RescueEvent), private bool) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ip := net.IPv4zero
	if private {
		ip = net.IPv4(127, 0, 0, 1)
	}
	local, udp, err := listenForwardIP(fixedHostPort, ip)
	if err != nil {
		return err
	}
	defer local.Close()
	defer udp.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = local.Close()
		_ = udp.Close()
	})
	defer stop()
	hostPort := local.Addr().(*net.TCPAddr).Port
	incoming := make(chan rescue.Flow)
	slots := make(chan struct{}, rescue.MaxChannels)
	var workers sync.WaitGroup
	var reportMu sync.Mutex
	report := func(event RescueEvent) {
		if notify != nil {
			event.Instance = binding.ID
			reportMu.Lock()
			defer reportMu.Unlock()
			notify(event)
		}
	}
	defer func() {
		cancel()
		workers.Wait()
	}()
	localFailure := make(chan error, 1)
	fail := func(err error) {
		if ctx.Err() == nil {
			select {
			case localFailure <- err:
			default:
			}
			cancel()
		}
	}
	workers.Go(func() {
		for {
			client, err := local.Accept()
			if err != nil {
				fail(err)
				return
			}
			timer := time.NewTimer(3 * time.Second)
			select {
			case incoming <- rescue.Flow{TCP: client}:
			case <-ctx.Done():
				_ = client.Close()
			case <-timer.C:
				_ = client.Close()
			}
			timer.Stop()
		}
	})
	workers.Go(func() {
		dial := func() (net.Conn, error) {
			reply := make(chan rescue.UDPResult, 1)
			timer := time.NewTimer(3 * time.Second)
			defer timer.Stop()
			select {
			case incoming <- rescue.Flow{UDP: reply}:
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
				return nil, errors.New("no guest forwarding channel available")
			}
			result := <-reply // Once handed off, the host handshake always replies.
			return result.Conn, result.Err
		}
		notifyUDPError := func(err error) {
			if ctx.Err() == nil {
				report(RescueEvent{State: "connection_failed", Error: err.Error()})
			}
		}
		if err := rescue.ServeUDP(ctx, udp, dial, notifyUDPError); err != nil {
			fail(err)
		}
	})
	report(RescueEvent{State: "waiting_for_guest"})
	var published sync.Once
	for ctx.Err() == nil {
		peer, err := accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		if identify(peer.RemoteAddr()) != binding.Peer {
			_ = peer.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			_ = peer.Close()
			continue
		}
		next := make(chan struct{})
		var once sync.Once
		replenish := func() { once.Do(func() { close(next) }) }
		workers.Go(func() {
			defer replenish()
			defer func() { <-slots }()
			ready := func() {
				published.Do(func() {
					report(RescueEvent{State: "ready", Address: net.JoinHostPort(ip.String(), strconv.Itoa(hostPort)), HostPort: hostPort})
				})
			}
			if err := rescue.Host(ctx, peer, config, incoming, port, ready, replenish); err != nil && ctx.Err() == nil {
				report(RescueEvent{State: "connection_failed", Error: err.Error()})
			}
		})
		select {
		case <-next:
		case <-ctx.Done():
		}
	}
	select {
	case err := <-localFailure:
		return err
	default:
		return nil
	}
}

func listenForward(fixedPort uint16) (*net.TCPListener, *net.UDPConn, error) {
	return listenForwardIP(fixedPort, net.IPv4zero)
}

func listenForwardIP(fixedPort uint16, ip net.IP) (*net.TCPListener, *net.UDPConn, error) {
	// Hyper-V can reserve different, contiguous ranges for TCP and UDP.
	// Alternate the allocator so consecutive TCP ports inside a large UDP
	// reservation do not consume the entire retry budget.
	var last error
	for attempt := range 32 {
		if fixedPort == 0 && attempt%2 == 1 {
			udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
			if err != nil {
				return nil, nil, err
			}
			tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: udp.LocalAddr().(*net.UDPAddr).Port})
			if err == nil {
				return tcp, udp, nil
			}
			udp.Close()
			last = err
			continue
		}
		tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: int(fixedPort)})
		if err != nil {
			return nil, nil, err
		}
		port := tcp.Addr().(*net.TCPAddr).Port
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
		if err == nil {
			return tcp, udp, nil
		}
		tcp.Close()
		if fixedPort != 0 {
			return nil, nil, err
		}
		last = err
	}
	return nil, nil, last
}
