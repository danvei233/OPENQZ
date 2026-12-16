package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"time"

	"openqz/controller/internal/guestservice"
	hostv1 "openqz/controller/sdk/host/v1"
)

type guestBridge struct {
	service guestOperations
	life    context.Context
	streams guestStreams
	forward guestForwardSlot
}

type guestOperations interface {
	hostv1.GuestService
	hostv1.GuestMaintenance
	OpenTerminalStream(context.Context, context.Context, hostv1.GuestScope, hostv1.GuestTerminalOpen) (guestservice.TerminalStream, error)
	OpenUpload(context.Context, hostv1.GuestScope, hostv1.GuestFileTransfer) (*guestservice.FileStream, error)
	OpenDownload(context.Context, hostv1.GuestScope, hostv1.GuestFileTransfer) (*guestservice.FileStream, error)
	StartForward(context.Context, hostv1.GuestScope, uint16) (func(context.Context, func(guestservice.RescueEvent)) error, error)
}

type guestGrantKey struct{}

type guestCall struct {
	GuestGrant
	active *active
}

// GuestGrant is set by the trusted controller after it authorizes the caller.
// It travels in the host context and is never read from plugin input.
type GuestGrant struct {
	Package   string
	Principal string
	Purpose   string
	Scope     hostv1.GuestScope
	Expires   time.Time
	Actions   map[guestservice.Operation]bool
}

func (m *Manager) AttachGuestService(guests *guestservice.Service) (func(), error) {
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, m.ctx.Err()
	}
	if guests == nil || m.guest.service != nil {
		m.mu.Unlock()
		return nil, errors.New("expected one guest service per controller")
	}
	service := guests.Operations(func(ctx context.Context, scope hostv1.GuestScope, action guestservice.Operation) error {
		g, ok := ctx.Value(guestGrantKey{}).(guestCall)
		if !ok || g.Scope != scope || !time.Now().Before(g.Expires) || !g.Actions[action] {
			return guestservice.ErrGuestAccess
		}
		return g.active.ctx.Err()
	})
	m.guest.service = service
	life, cancel := context.WithCancel(m.ctx)
	m.guest.life = life
	m.mu.Unlock()
	if err := m.registerGuestProvider(guests); err != nil {
		cancel()
		m.mu.Lock()
		m.guest.service = nil
		m.guest.life = nil
		m.mu.Unlock()
		return nil, err
	}
	return func() {
		cancel()
		m.mu.Lock()
		if m.guest.service == service {
			m.guest.service = nil
			m.guest.life = nil
		}
		m.mu.Unlock()
	}, nil
}

// CallWithGuestGrant invokes a registered function of an enabled plugin using
// an instance-bound authorization issued by the trusted controller.
func (m *Manager) CallWithGuestGrant(ctx context.Context, grant GuestGrant, name string, input json.RawMessage) (json.RawMessage, error) {
	if grant.Package == "" || grant.Principal == "" || grant.Purpose == "" || grant.Scope.Grant == "" ||
		grant.Scope.Instance.ID <= 0 || !time.Now().Before(grant.Expires) || len(grant.Actions) == 0 ||
		len(grant.Principal) > 256 || len(grant.Purpose) > 128 || len(grant.Scope.Grant) > 256 {
		return nil, guestservice.ErrGuestAccess
	}
	if len(input) == 0 {
		input = json.RawMessage("null")
	}
	if len(input) > 64<<10 || !json.Valid(input) {
		return nil, errors.New("invalid plugin invocation input")
	}
	m.mu.RLock()
	v := m.items[grant.Package]
	if m.guest.service == nil || v == nil || v.active == nil || !v.record.Enabled {
		m.mu.RUnlock()
		return nil, ErrMissing
	}
	fn, known := findFunction(v.archive.Manifest, name)
	method := m.cs.ProtoMethod(v.archive.Manifest.Types, fn.Proto)
	a := v.active
	m.mu.RUnlock()
	if !known {
		return nil, ErrMissing
	}
	grant.Actions = maps.Clone(grant.Actions)
	// Process IDs and file resume tokens are scoped in the agent too. Isolate
	// principals and packages even if an upstream grant ID is reused.
	domain, _ := json.Marshal([]string{grant.Package, grant.Principal, grant.Purpose, grant.Scope.Grant})
	digest := sha256.Sum256(domain)
	grant.Scope.Grant = hex.EncodeToString(digest[:])
	ctx, cancel := context.WithDeadline(ctx, grant.Expires)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	call := context.WithValue(ctx, guestGrantKey{}, guestCall{GuestGrant: grant, active: a})
	return m.invokeFunction(call, grant.Package, a.proc, fn, method, input)
}

func (m *Manager) guestCallback(ctx context.Context, plugin string, raw json.RawMessage) (any, error) {
	g, ok := ctx.Value(guestGrantKey{}).(guestCall)
	if !ok || g.Package != plugin || g.active == nil || g.active.ctx.Err() != nil || !time.Now().Before(g.Expires) || ctx.Err() != nil {
		return nil, guestservice.ErrGuestAccess
	}
	if len(raw) > 128<<10 {
		return nil, errors.New("guest callback exceeds 128 KiB")
	}
	var req hostv1.GuestInvocation
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		return nil, errors.New("invalid guest callback input")
	}
	action := guestAction(req.Operation)
	if !g.Actions[action] {
		return nil, guestservice.ErrGuestAccess
	}
	m.mu.RLock()
	service := m.guest.service
	serviceLife := m.guest.life
	m.mu.RUnlock()
	if service == nil {
		return nil, errors.New("guest service is unavailable")
	}
	var out any
	var err error
	switch action {
	case guestservice.OperationTerminal, guestservice.OperationUpload, guestservice.OperationDownload:
		out, err = m.guest.streams.invoke(ctx, g, service, req)
	case hostv1.GuestRescueAccess:
		out, err = m.guest.forward.invoke(ctx, serviceLife, g, service, req)
	default:
		out, err = invokeGuest(ctx, service, g.Scope, action, req)
	}
	if m.Log != nil && auditGuest(req.Operation, err) {
		// Keep command text, inputs, raw errors and outputs out of audit logs.
		level, outcome := "info", "success"
		if err != nil {
			level, outcome = "warn", "error"
		}
		var detail string
		if process, ok := out.(hostv1.GuestProcess); ok {
			detail = fmt.Sprintf(" state=%s", process.State)
			if process.ExitCode != nil {
				detail += fmt.Sprintf(" exit=%d", *process.ExitCode)
			}
		}
		m.Log.Write(plugin, level, fmt.Sprintf("guest instance=%d actor=%q purpose=%q operation=%q result=%s%s",
			g.Scope.Instance.ID, g.Principal, g.Purpose, req.Operation, outcome, detail))
	}
	return out, err
}

func guestAction(op string) guestservice.Operation {
	switch op {
	case hostv1.GuestTerminalOpenOp, hostv1.GuestTerminalRead, hostv1.GuestTerminalWrite, hostv1.GuestTerminalResize, hostv1.GuestTerminalClose:
		return guestservice.OperationTerminal
	case hostv1.GuestUploadOpen, hostv1.GuestUploadWrite, hostv1.GuestUploadCommit, hostv1.GuestUploadStatus, hostv1.GuestUploadClose:
		return guestservice.OperationUpload
	case hostv1.GuestDownloadOpen, hostv1.GuestDownloadRead, hostv1.GuestDownloadClose:
		return guestservice.OperationDownload
	case hostv1.GuestRescueOpen, hostv1.GuestRescueStatus, hostv1.GuestRescueClose:
		return hostv1.GuestRescueAccess
	default:
		return guestservice.Operation(op)
	}
}

func auditGuest(op string, err error) bool {
	switch op {
	case hostv1.GuestTerminalRead, hostv1.GuestTerminalWrite, hostv1.GuestUploadWrite, hostv1.GuestDownloadRead, hostv1.GuestRescueStatus:
		return err != nil
	default:
		return true
	}
}

func invokeGuest(ctx context.Context, service guestOperations, scope hostv1.GuestScope, action guestservice.Operation, req hostv1.GuestInvocation) (any, error) {
	switch action {
	case guestservice.Operation(guestservice.StatusGet):
		return service.GetStatus(ctx, scope)
	case guestservice.Operation(guestservice.StatusEvents):
		return service.ReadStatusEvents(ctx, scope, req.Page)
	case guestservice.OperationRun:
		if req.Command == nil || len(req.Stdin) > 32<<10 {
			return nil, errors.New("guest command and at most 32 KiB stdin required")
		}
		var stdin io.Reader
		if req.Stdin != nil {
			stdin = bytes.NewReader(req.Stdin)
		}
		return service.Run(ctx, scope, *req.Command, stdin)
	case guestservice.OperationProcess:
		return service.GetProcess(ctx, scope, req.ProcessID)
	case guestservice.OperationCancel:
		return service.CancelProcess(ctx, scope, req.ProcessID)
	case guestservice.OperationOutput:
		var stdout, stderr bytes.Buffer
		batch, err := service.ReadOutput(ctx, scope, req.ProcessID, req.Page.Cursor, &stdout, &stderr)
		return hostv1.GuestOutputBatch{GuestOutput: batch, Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, err
	case guestservice.OperationList:
		return service.ListProcesses(ctx, scope, req.Page)
	case guestservice.OperationFileStat:
		return service.StatFile(ctx, scope, req.Path)
	case guestservice.OperationFileList:
		return service.ListFiles(ctx, scope, req.Path, req.Page)
	case guestservice.OperationFileHash:
		return service.ChecksumFile(ctx, scope, req.Path)
	case guestservice.OperationFileEdit:
		if req.Change == nil {
			return nil, errors.New("guest file change is required")
		}
		return struct{}{}, service.ChangeFile(ctx, scope, *req.Change)
	case guestservice.OperationRestart:
		return struct{}{}, service.RestartAgent(ctx, scope)
	case guestservice.OperationUpdate:
		if req.Release == nil {
			return nil, errors.New("guest release is required")
		}
		return service.UpdateAgent(ctx, scope, *req.Release)
	case guestservice.OperationUpdateStatus:
		return service.GetUpdateStatus(ctx, scope, req.ReleaseID)
	default:
		return nil, guestservice.ErrGuestUnsupported
	}
}
