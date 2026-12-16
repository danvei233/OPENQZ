package hyperv

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"openqz/controller/internal/guestservice"
	host "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/enrollment"
	"openqz/guest-protocol/trust"

	"openqz/domain"
)

type guestScopeKey struct{}
type NativeGuest struct {
	terminals  *terminalHub
	Ops        *guestservice.Operations
	service    *guestservice.Service
	ledger     *Ledger
	config     Config
	issuer     *guestservice.CertificateIssuer
	rescuePort uint32
}

func (n NativeGuest) GuestService() *guestservice.Service { return n.service }

func StartNativeGuest(ctx context.Context, c Config, path string, ledger *Ledger) (NativeGuest, <-chan error, error) {
	cfg, e := guestservice.LoadConfig(path)
	if e != nil {
		return NativeGuest{}, nil, e
	}
	for _, g := range cfg.Guests {
		if g.Transport != c.guestTransport() {
			return NativeGuest{}, nil, domain.ErrGuestBindingMismatch
		}
		if e = c.CheckGuest(g.ID, g.Peer, g.ProviderRef); e != nil {
			return NativeGuest{}, nil, e
		}
	}
	service, e := guestservice.New(cfg)
	if e != nil {
		return NativeGuest{}, nil, e
	}
	if ledger == nil {
		return NativeGuest{}, nil, errors.New("guest enrollment ledger is required")
	}
	var issuer *guestservice.CertificateIssuer
	if cfg.EnrollmentPort != 0 {
		cert, ca := cfg.Certificate, cfg.PeerCA
		if cfg.EnrolledCertificate != "" {
			cert, ca = cfg.EnrolledCertificate, cfg.EnrolledCA
		}
		issuer, e = guestservice.NewCertificateIssuer(cfg.SigningCA, cfg.SigningKey, cert, ca)
		if e != nil {
			return NativeGuest{}, nil, e
		}
	}
	registered, e := ledger.guestEnrollments(ctx)
	if e != nil {
		return NativeGuest{}, nil, e
	}
	hostService := &Service{Config: c, Ledger: ledger}
	for _, guest := range registered {
		bound, err := hostService.binding(ctx, guest.ID)
		if err != nil {
			var record instanceRecord
			lookupErr := ledger.db.WithContext(ctx).Where("host_id = ? AND id = ?", c.HostID, guest.ID).Take(&record).Error
			if lookupErr == nil && (record.State == "deleted" || record.State == "retained" || record.State == "deleting") {
				continue
			}
			return NativeGuest{}, nil, err
		}
		if !c.matchesPeer(bound, guest.Peer) || guest.Transport != c.guestTransport() || guest.ProviderRef != bound.Key().ProviderRef {
			return NativeGuest{}, nil, fmt.Errorf("stored guest binding does not match VM %d", guest.ID)
		}
		var profileErr error
		if cfg.EnrolledCA != "" && cfg.EnrolledCA != cfg.PeerCA {
			var row guestEnrollment
			if err := ledger.db.WithContext(ctx).Where("host_id = ? AND instance_id = ?", c.HostID, guest.ID).Take(&row).Error; err != nil {
				return NativeGuest{}, nil, err
			}
			oldRoots, err := os.ReadFile(cfg.PeerCA)
			if err != nil {
				return NativeGuest{}, nil, err
			}
			if signedBy(row.CertificatePEM, oldRoots) {
				profileErr = service.RegisterWithCredentials(guest, trust.Credentials{CA: cfg.PeerCA, Certificate: cfg.Certificate, PrivateKey: cfg.PrivateKey})
			} else {
				profileErr = service.Register(guest)
			}
		} else {
			profileErr = service.Register(guest)
		}
		if profileErr != nil {
			return NativeGuest{}, nil, profileErr
		}
	}
	l, e := service.Listen(cfg.ControlPort)
	if e != nil {
		return NativeGuest{}, nil, e
	}
	ops := service.Operations(func(ctx context.Context, scope host.GuestScope, op guestservice.Operation) error {
		a, _ := ctx.Value(guestScopeKey{}).(host.GuestScope)
		if a != scope || scope.Grant != "openqz-hyperv" {
			return guestservice.ErrGuestAccess
		}
		switch op {
		case guestservice.OperationTerminal, guestservice.OperationRun, guestservice.OperationOutput, host.GuestStatusGet:
			return nil
		default:
			return guestservice.ErrGuestAccess
		}
	})
	native := NativeGuest{terminals: &terminalHub{life: ctx, handles: make(map[string]*terminalHandle)}, Ops: ops, service: service, ledger: ledger, config: c, issuer: issuer, rescuePort: cfg.RescuePort}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		defer close(done)
		results := make(chan error, 2)
		go func() { results <- service.Serve(serveCtx, l) }()
		servers := 1
		if cfg.EnrollmentPort != 0 {
			servers++
			go func() {
				results <- service.ServeEnrollment(serveCtx, cfg.EnrollmentPort, native.enrollmentHandler)
			}()
		}
		first := <-results
		cancel()
		var second error
		if servers == 2 {
			second = <-results
		}
		done <- errors.Join(first, second)
	}()
	return native, done, nil
}

func signedBy(certPEM string, rootsPEM []byte) bool {
	b, _ := pem.Decode([]byte(certPEM))
	if b == nil {
		return false
	}
	cert, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return false
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootsPEM) {
		return false
	}
	_, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err == nil
}

func (n NativeGuest) enrollmentHandler(ctx context.Context, peer string, request enrollment.Request) (enrollment.Response, error) {
	_, response, err := n.EnrollGuest(ctx, peer, request.CSR, n.issuer)
	return response, err
}

func (n NativeGuest) Status(ctx context.Context, b Binding) (host.GuestStatus, error) {
	scope := host.GuestScope{Instance: b.Key(), Grant: "openqz-hyperv"}
	status, err := n.Ops.GetStatus(context.WithValue(ctx, guestScopeKey{}, scope), scope)
	if errors.Is(err, domain.ErrGuestNotFound) {
		return host.GuestStatus{Instance: b.Key(), State: host.GuestNotConfigured, ReasonCode: "awaiting_enrollment", ObservedAt: time.Now().UTC()}, nil
	}
	return status, err
}
func (n NativeGuest) Run(ctx context.Context, b Binding, script string, input io.Reader) (json.RawMessage, error) {
	status, err := n.Status(ctx, b)
	if err != nil {
		return nil, err
	}
	if status.Environment != nil && status.Environment.OS != "" && status.Environment.OS != b.GuestOS {
		return nil, domain.ErrGuestOSMismatch
	}
	if b.GuestOS != "windows" {
		script = strings.ReplaceAll(script, "\r\n", "\n")
	}
	scope := host.GuestScope{Instance: b.Key(), Grant: "openqz-hyperv"}
	ctx = context.WithValue(ctx, guestScopeKey{}, scope)
	if b.GuestOS == "windows" {
		script = "$ProgressPreference='SilentlyContinue';[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);" + script
	}
	cmd := host.GuestCommand{Mode: host.GuestExecSync, Script: script, Timeout: 40 * time.Second}
	if b.GuestOS == "windows" {
		cmd.Program = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
		cmd.Args = []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", encoded(script)}
		cmd.Script = ""
	}
	p, e := n.Ops.Run(ctx, scope, cmd, input)
	if e != nil {
		return nil, e
	}
	var out, stderr bytes.Buffer
	cursor := ""
	complete := false
	for range 40 {
		b, e := n.Ops.ReadOutput(ctx, scope, p.ID, cursor, &out, &stderr)
		if e != nil {
			return nil, e
		}
		if b.Truncated || out.Len()+stderr.Len() > 128<<10 {
			return nil, domain.ErrGuestOutput
		}
		cursor = b.NextCursor
		if b.Complete {
			complete = true
			break
		}
	}
	if p.ExitCode == nil || *p.ExitCode != 0 {
		return nil, fmt.Errorf("GuestAgent process %s (%v): %s %s", p.State, p.Error, bytes.TrimSpace(stderr.Bytes()), bytes.TrimSpace(out.Bytes()))
	}
	if !complete {
		return nil, domain.ErrGuestIncomplete
	}
	if !json.Valid(bytes.TrimSpace(out.Bytes())) {
		return nil, domain.ErrGuestReadback
	}
	return json.RawMessage(bytes.TrimSpace(out.Bytes())), nil
}

type NativeRescue struct {
	web     webGateway
	life    context.Context
	service *guestservice.Service
	mu      sync.Mutex
	active  map[nativeForwardKey]*runningForward
}

func (n NativeGuest) Rescue(ctx context.Context) *NativeRescue {
	if n.rescuePort == 0 {
		return nil
	}
	return &NativeRescue{life: ctx, service: n.service, active: make(map[nativeForwardKey]*runningForward)}
}

type nativeForwardKey struct {
	private   bool
	ID        host.ID
	GuestPort uint16
	HostPort  uint16
}
type runningForward struct {
	ID        host.ID
	GuestPort uint16
	Stop      context.CancelFunc
	Done      chan struct{}
	Ready     uint16
}

func NewNativeRescue(ctx context.Context, c Config, path string) (*NativeRescue, error) {
	cfg, e := guestservice.LoadConfig(path)
	if e != nil {
		return nil, e
	}
	for _, g := range cfg.Guests {
		if e = c.CheckGuest(g.ID, g.Peer, g.ProviderRef); e != nil {
			return nil, e
		}
	}
	if cfg.RescuePort == 0 {
		return nil, domain.ErrFailoverPort
	}
	service, e := guestservice.New(cfg)
	if e != nil {
		return nil, e
	}
	return &NativeRescue{life: ctx, service: service, active: make(map[nativeForwardKey]*runningForward)}, nil
}
func (n *NativeRescue) Start(ctx context.Context, b Binding, guest, hostPort uint16) (uint16, error) {
	return n.start(ctx, b, guest, hostPort, false)
}
func (n *NativeRescue) start(ctx context.Context, b Binding, guest, hostPort uint16, private bool) (uint16, error) {
	if n.life.Err() != nil {
		return 0, n.life.Err()
	}
	key := nativeForwardKey{ID: b.ID, GuestPort: guest, HostPort: hostPort, private: private}
	n.mu.Lock()
	if existing := n.active[key]; existing != nil {
		ready := existing.Ready
		n.mu.Unlock()
		if ready != 0 {
			return ready, nil
		}
		return 0, domain.ErrForwardConflict
	}
	life, cancel := context.WithCancel(n.life)
	f := &runningForward{ID: b.ID, GuestPort: guest, Stop: cancel, Done: make(chan struct{})}
	n.active[key] = f
	n.mu.Unlock()
	ready := make(chan uint16, 1)
	result := make(chan error, 1)
	go func() {
		defer func() {
			n.mu.Lock()
			if n.active[key] == f {
				delete(n.active, key)
			}
			n.mu.Unlock()
			close(f.Done)
		}()
		notify := func(e guestservice.RescueEvent) {
			if e.State == "ready" {
				n.mu.Lock()
				f.Ready = uint16(e.HostPort)
				n.mu.Unlock()
				select {
				case ready <- uint16(e.HostPort):
				default:
				}
			}
		}
		if private {
			result <- n.service.StartWebForward(life, b.ID, guest, notify)
		} else {
			result <- n.service.StartNativeForward(life, b.ID, guest, hostPort, notify)
		}
	}()
	// The guest's native dial backoff can be up to 30 seconds while the
	// on-demand host listener is closed.
	wait, t := context.WithTimeout(ctx, 40*time.Second)
	defer t()
	select {
	case p := <-ready:
		return p, nil
	case e := <-result:
		if e == nil {
			e = domain.ErrForwardStart
		}
		return 0, e
	case <-wait.Done():
		cancel()
		return 0, wait.Err()
	}
}
func (n *NativeRescue) Stop(id host.ID, p uint16) error {
	return n.stop(id, p, 0, false)
}

func (n *NativeRescue) StopForward(id host.ID, guestPort, hostPort uint16) error {
	return n.stop(id, guestPort, hostPort, false)
}

func (n *NativeRescue) stop(id host.ID, p, hostPort uint16, private bool) error {
	n.mu.Lock()
	var forwards []*runningForward
	for key, forward := range n.active {
		if key.private == private && key.ID == id && key.GuestPort == p && (hostPort == 0 || key.HostPort == hostPort) {
			forwards = append(forwards, forward)
		}
	}
	n.mu.Unlock()
	if len(forwards) == 0 {
		return nil
	}
	for _, forward := range forwards {
		forward.Stop()
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for _, forward := range forwards {
		select {
		case <-forward.Done:
		case <-timer.C:
			return errors.New("native listener did not stop in time")
		}
	}
	return nil
}
