package guestservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/domain"
	"openqz/guest-protocol/session"
	guestv1 "openqz/guest-protocol/v1"
)

type Operation string

const (
	OperationRun          Operation = hostv1.GuestExecRun
	OperationProcess      Operation = hostv1.GuestExecStatus
	OperationOutput       Operation = hostv1.GuestExecOutput
	OperationCancel       Operation = hostv1.GuestExecCancel
	OperationList         Operation = hostv1.GuestExecList
	OperationTerminal     Operation = hostv1.GuestTerminalAccess
	OperationUpload       Operation = hostv1.GuestUploadAccess
	OperationDownload     Operation = hostv1.GuestDownloadAccess
	OperationFileStat     Operation = hostv1.GuestFileStat
	OperationFileList     Operation = hostv1.GuestFileList
	OperationFileEdit     Operation = hostv1.GuestFileEdit
	OperationFileHash     Operation = hostv1.GuestFileHash
	OperationRestart      Operation = hostv1.GuestAgentRestart
	OperationUpdate       Operation = hostv1.GuestAgentUpdate
	OperationUpdateStatus Operation = hostv1.GuestAgentUpdateStatus
)

var (
	ErrGuestAccess      = domain.ErrGuestAccess
	ErrGuestOffline     = domain.ErrGuestOffline
	ErrGuestUnsupported = domain.ErrGuestUnsupported
	ErrGuestChanged     = domain.ErrGuestChanged
)

// OperationAuthorizer checks the controller-issued instance, caller and action
// grant. Its context must be supplied by the trusted host runtime.
type OperationAuthorizer func(context.Context, hostv1.GuestScope, Operation) error

type Operations struct {
	service   *Service
	authorize OperationAuthorizer
}

var _ hostv1.GuestService = (*Operations)(nil)

func (s *Service) Operations(authorize OperationAuthorizer) *Operations {
	return &Operations{service: s, authorize: authorize}
}

func (o *Operations) GetStatus(ctx context.Context, scope hostv1.GuestScope) (hostv1.GuestStatus, error) {
	return o.service.StatusReader(o.statusAuthorization).GetStatus(ctx, scope)
}

func (o *Operations) ReadStatusEvents(ctx context.Context, scope hostv1.GuestScope, page hostv1.Page) (hostv1.GuestStatusPage, error) {
	return o.service.StatusReader(o.statusAuthorization).ReadStatusEvents(ctx, scope, page)
}

func (o *Operations) statusAuthorization(ctx context.Context, scope hostv1.GuestScope, action StatusAction) error {
	return o.authorizeAction(ctx, scope, Operation(action))
}

func (o *Operations) authorizeAction(ctx context.Context, scope hostv1.GuestScope, op Operation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.authorize == nil || scope.Instance.ID <= 0 || scope.Grant == "" {
		return ErrGuestAccess
	}
	if err := o.authorize(ctx, scope, op); err != nil {
		return errors.Join(ErrGuestAccess, err)
	}
	return ctx.Err()
}

func (o *Operations) check(ctx context.Context, scope hostv1.GuestScope, op Operation) (*session.RPC, error) {
	if err := o.authorizeAction(ctx, scope, op); err != nil {
		return nil, err
	}
	o.service.mu.RLock()
	defer o.service.mu.RUnlock()
	entry := o.service.byID[scope.Instance.ID]
	if entry == nil || entry.config.ProviderRef != scope.Instance.ProviderRef {
		return nil, ErrStatusNotFound
	}
	if entry.active == nil || entry.active.rpc == nil || entry.status.Environment == nil {
		return nil, ErrGuestOffline
	}
	capability := "exec"
	switch op {
	case OperationTerminal:
		capability = "terminal"
	case OperationUpload, OperationDownload, OperationFileStat, OperationFileList, OperationFileEdit, OperationFileHash:
		capability = "file"
	case OperationRestart, OperationUpdate, OperationUpdateStatus:
		capability = string(op)
	}
	if !slices.Contains(entry.status.Environment.Capabilities, capability) {
		return nil, fmt.Errorf("%w: %s", ErrGuestUnsupported, capability)
	}
	if op == OperationTerminal && !slices.Contains(entry.status.Environment.Capabilities, "terminal.scope") {
		return nil, fmt.Errorf("%w: scoped terminal", ErrGuestUnsupported)
	}
	if (op == OperationUpload || op == OperationDownload) && o.service.filePort != 0 {
		if entry.active.fileRPC == nil {
			return nil, domain.ErrGuestFileOffline
		}
		return entry.active.fileRPC, nil
	}
	return entry.active.rpc, nil
}

func (o *Operations) call(ctx context.Context, scope hostv1.GuestScope, op Operation, pinned *session.RPC, req *guestv1.Request) (*guestv1.Response, error) {
	rpc, err := o.check(ctx, scope, op)
	if err != nil {
		return nil, err
	}
	if pinned != nil && pinned != rpc {
		return nil, ErrGuestChanged
	}
	req.OperationScope = o.scopeKey(scope)
	return rpc.Call(ctx, req)
}

func (o *Operations) scopeKey(scope hostv1.GuestScope) []byte {
	mac := hmac.New(sha256.New, []byte(o.service.epoch))
	_, _ = io.WriteString(mac, strconv.FormatInt(int64(scope.Instance.ID), 10)+"\x00"+scope.Grant)
	return mac.Sum(nil)
}

func execRequest(op *guestv1.ExecRequest) *guestv1.Request {
	return &guestv1.Request{Operation: &guestv1.Request_Exec{Exec: op}}
}

func terminalRequest(op *guestv1.TerminalRequest) *guestv1.Request {
	return &guestv1.Request{Operation: &guestv1.Request_Terminal{Terminal: op}}
}

func inputRequest(data *guestv1.StreamData) *guestv1.Request {
	return &guestv1.Request{Operation: &guestv1.Request_StreamInput{StreamInput: data}}
}

func (o *Operations) Run(ctx context.Context, scope hostv1.GuestScope, cmd hostv1.GuestCommand, stdin io.Reader) (hostv1.GuestProcess, error) {
	rpc, err := o.check(ctx, scope, OperationRun)
	if err != nil {
		return hostv1.GuestProcess{}, err
	}
	mode := map[hostv1.GuestExecMode]guestv1.ExecRun_Mode{
		hostv1.GuestExecSync: guestv1.ExecRun_MODE_SYNC, hostv1.GuestExecAsync: guestv1.ExecRun_MODE_ASYNC,
		hostv1.GuestExecStream: guestv1.ExecRun_MODE_STREAM,
	}[cmd.Mode]
	if mode == 0 || cmd.Timeout < 0 || cmd.Timeout > time.Hour ||
		(cmd.Program != "" && (cmd.Shell != "" || cmd.Script != "")) || (cmd.Program == "" && len(cmd.Args) != 0) {
		return hostv1.GuestProcess{}, domain.ErrGuestCommand
	}
	run := &guestv1.ExecRun{Mode: mode, HasStdin: stdin != nil, WorkingDirectory: cmd.WorkingDir, Environment: cmd.Env}
	if cmd.Timeout > 0 {
		run.TimeoutMillis = uint64(max(1, cmd.Timeout.Milliseconds()))
	}
	if cmd.Program != "" {
		run.Command = &guestv1.ExecRun_Program{Program: &guestv1.Program{Executable: cmd.Program, Argv: cmd.Args}}
	} else {
		run.Command = &guestv1.ExecRun_Shell{Shell: &guestv1.Shell{Executable: cmd.Shell, Script: cmd.Script}}
	}
	req := execRequest(&guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Run{Run: run}})
	req.RequestId = cmd.RequestID
	if len(req.RequestId) > 128 {
		return hostv1.GuestProcess{}, errors.New("request ID exceeds 128 bytes")
	}
	response, err := o.call(ctx, scope, OperationRun, rpc, req)
	result, err := guestProcess(response.GetProcess(), err)
	if err != nil {
		return result, err
	}
	complete := false
	defer func() {
		if !complete {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			req := execRequest(&guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Cancel{Cancel: result.ID}})
			req.OperationScope = o.scopeKey(scope)
			_, _ = rpc.Call(ctx, req)
		}
	}()
	if stdin != nil {
		if err := o.sendStdin(ctx, scope, rpc, response.GetProcess().GetStreamId(), stdin); err != nil {
			return result, err
		}
	}
	if mode == guestv1.ExecRun_MODE_SYNC {
		for result.State == "running" {
			if err := pause(ctx); err != nil {
				return result, err
			}
			next, err := o.process(ctx, scope, OperationRun, rpc, &guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Status{Status: result.ID}})
			if err != nil {
				return result, err
			}
			result = next
		}
	}
	complete = true
	return result, nil
}

func guestProcess(p *guestv1.ProcessStatus, err error) (hostv1.GuestProcess, error) {
	if err != nil {
		return hostv1.GuestProcess{}, err
	}
	if p == nil {
		return hostv1.GuestProcess{}, errors.New("missing process status from guest")
	}
	status := hostv1.GuestProcess{ID: p.GetProcessId(), RequestID: p.GetRequestId(), State: p.GetState(), Error: p.GetError()}
	if p.ExitCode != nil {
		code := int(p.GetExitCode())
		status.ExitCode = &code
	}
	at := time.UnixMilli(int64(p.GetStartedUnixMillis())).UTC()
	status.StartedAt = &at
	if p.CompletedUnixMillis != nil {
		at := time.UnixMilli(int64(p.GetCompletedUnixMillis())).UTC()
		status.CompletedAt = &at
	}
	return status, nil
}

func (o *Operations) process(ctx context.Context, scope hostv1.GuestScope, action Operation, rpc *session.RPC, op *guestv1.ExecRequest) (hostv1.GuestProcess, error) {
	r, err := o.call(ctx, scope, action, rpc, execRequest(op))
	return guestProcess(r.GetProcess(), err)
}

func (o *Operations) GetProcess(ctx context.Context, scope hostv1.GuestScope, id string) (hostv1.GuestProcess, error) {
	return o.process(ctx, scope, OperationProcess, nil, &guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Status{Status: id}})
}

func (o *Operations) CancelProcess(ctx context.Context, scope hostv1.GuestScope, id string) (hostv1.GuestProcess, error) {
	return o.process(ctx, scope, OperationCancel, nil, &guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Cancel{Cancel: id}})
}

func (o *Operations) ListProcesses(ctx context.Context, scope hostv1.GuestScope, page hostv1.Page) (hostv1.ResultPage[hostv1.GuestProcess], error) {
	var out hostv1.ResultPage[hostv1.GuestProcess]
	cursor, err := base64.RawURLEncoding.DecodeString(page.Cursor)
	if err != nil || page.Limit < 0 || page.Limit > 64 {
		return out, errors.New("invalid guest process page")
	}
	res, err := o.call(ctx, scope, OperationList, nil, execRequest(&guestv1.ExecRequest{Operation: &guestv1.ExecRequest_List{
		List: &guestv1.Page{Cursor: cursor, Limit: uint32(page.Limit)},
	}}))
	if err != nil {
		return out, err
	}
	processes := res.GetProcesses()
	if processes == nil {
		return out, errors.New("missing guest process page")
	}
	out.NextCursor = base64.RawURLEncoding.EncodeToString(processes.GetNextCursor())
	for _, item := range processes.GetItems() {
		p, err := guestProcess(item, nil)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, p)
	}
	return out, nil
}

func (o *Operations) ReadOutput(ctx context.Context, scope hostv1.GuestScope, id, cursor string, stdout, stderr io.Writer) (hostv1.GuestOutput, error) {
	c, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return hostv1.GuestOutput{}, err
	}
	res, err := o.call(ctx, scope, OperationOutput, nil, execRequest(&guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Output{
		Output: &guestv1.ExecOutput{ProcessId: id, Cursor: c},
	}}))
	if err != nil {
		return hostv1.GuestOutput{}, err
	}
	out := res.GetOutput()
	if out == nil {
		return hostv1.GuestOutput{}, errors.New("missing guest output batch")
	}
	for _, chunk := range out.GetChunks() {
		var dst io.Writer
		switch chunk.GetKind() {
		case guestv1.StreamData_KIND_STDOUT:
			dst = stdout
		case guestv1.StreamData_KIND_STDERR:
			dst = stderr
		default:
			return hostv1.GuestOutput{}, errors.New("unexpected guest execution stream")
		}
		if dst != nil {
			n, err := dst.Write(chunk.GetData())
			if err == nil && n != len(chunk.GetData()) {
				err = io.ErrShortWrite
			}
			if err != nil {
				return hostv1.GuestOutput{}, err
			}
		}
	}
	return hostv1.GuestOutput{NextCursor: base64.RawURLEncoding.EncodeToString(out.GetNextCursor()), Complete: out.GetComplete(), Truncated: out.GetTruncated()}, nil
}

const dataChunk = hostv1.GuestChunkBytes

func (o *Operations) sendStdin(ctx context.Context, scope hostv1.GuestScope, rpc *session.RPC, stream uint32, input io.Reader) error {
	var offset uint64
	buf := make([]byte, dataChunk)
	for {
		n, err := input.Read(buf)
		if n > 0 || errors.Is(err, io.EOF) {
			if sendErr := o.send(ctx, scope, OperationRun, rpc, &guestv1.StreamData{
				StreamId: stream, Kind: guestv1.StreamData_KIND_STDIN, Offset: offset,
				Data: buf[:n], EndOfStream: errors.Is(err, io.EOF),
			}); sendErr != nil {
				return sendErr
			}
			offset += uint64(n)
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		case n == 0:
			if err := pause(ctx); err != nil {
				return err
			}
		}
	}
}

func (o *Operations) send(ctx context.Context, scope hostv1.GuestScope, op Operation, rpc *session.RPC, data *guestv1.StreamData) error {
	for {
		response, err := o.call(ctx, scope, op, rpc, inputRequest(data))
		if err == nil {
			if response.GetOk() == nil {
				return errors.New("missing guest input acknowledgement")
			}
			return nil
		}
		var remote *session.RemoteError
		if !errors.As(err, &remote) || remote.Code != "input_busy" || !remote.Retryable {
			return err
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
}

func pause(ctx context.Context) error {
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type guestTerminal struct {
	ops       *Operations
	scope     hostv1.GuestScope
	rpc       *session.RPC
	stream    uint32
	ctx       context.Context
	cancel    context.CancelFunc
	rmu       sync.Mutex
	wmu       sync.Mutex
	cursor    []byte
	buffer    []byte
	eof       bool
	offset    uint64
	closeOnce sync.Once
	closeErr  error
}

func (o *Operations) OpenTerminal(ctx context.Context, scope hostv1.GuestScope, args hostv1.GuestTerminalOpen) (hostv1.GuestTerminal, error) {
	return o.OpenTerminalStream(ctx, ctx, scope, args)
}

// TerminalStream provides bounded polls to invocation-based plugins.
type TerminalStream interface {
	hostv1.GuestTerminal
	Done() <-chan struct{}
	Poll(context.Context) (hostv1.GuestChunk, error)
	WriteContext(context.Context, []byte) (int, error)
}

func (o *Operations) OpenTerminalStream(ctx, lifetime context.Context, scope hostv1.GuestScope, args hostv1.GuestTerminalOpen) (TerminalStream, error) {
	rpc, err := o.check(ctx, scope, OperationTerminal)
	if err != nil {
		return nil, err
	}
	req := terminalRequest(&guestv1.TerminalRequest{Operation: &guestv1.TerminalRequest_Open{Open: &guestv1.TerminalOpen{
		Shell: args.Shell, Size: terminalSize(args.Size),
	}}})
	res, err := o.call(ctx, scope, OperationTerminal, rpc, req)
	if err != nil {
		return nil, err
	}
	stream := res.GetStream().GetStreamId()
	if stream == 0 {
		return nil, domain.ErrTerminalStream
	}
	run, cancel := context.WithCancel(lifetime)
	t := &guestTerminal{ops: o, scope: scope, rpc: rpc, stream: stream, ctx: run, cancel: cancel}
	// Direct callers and the plugin handle store both reap on disconnect.
	go func() {
		select {
		case <-rpc.Done():
			cancel()
		case <-run.Done():
		}
	}()
	context.AfterFunc(run, func() { _ = t.closeRemote() })
	return t, nil
}

func terminalSize(size hostv1.GuestTerminalSize) *guestv1.TerminalSize {
	return &guestv1.TerminalSize{Rows: uint32(size.Rows), Columns: uint32(size.Cols)}
}

func (t *guestTerminal) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	for {
		out, err := t.poll(t.ctx, min(len(dst), dataChunk))
		if err != nil {
			return 0, err
		}
		if len(out.Data) > 0 {
			return copy(dst, out.Data), nil
		}
		if out.EOF {
			return 0, io.EOF
		}
		if err := pause(t.ctx); err != nil {
			return 0, err
		}
	}
}

func (t *guestTerminal) Done() <-chan struct{} { return t.ctx.Done() }

func (t *guestTerminal) Poll(ctx context.Context) (hostv1.GuestChunk, error) {
	return t.poll(ctx, dataChunk)
}

func (t *guestTerminal) poll(ctx context.Context, limit int) (hostv1.GuestChunk, error) {
	ctx, stop := t.withLifetime(ctx)
	defer stop()
	t.rmu.Lock()
	defer t.rmu.Unlock()
	if err := ctx.Err(); err != nil {
		return hostv1.GuestChunk{}, err
	}
	if len(t.buffer) == 0 && !t.eof {
		res, err := t.ops.call(ctx, t.scope, OperationTerminal, t.rpc, terminalRequest(&guestv1.TerminalRequest{
			Operation: &guestv1.TerminalRequest_Output{Output: &guestv1.TerminalOutput{StreamId: t.stream, Cursor: t.cursor}},
		}))
		if err != nil {
			return hostv1.GuestChunk{}, err
		}
		out := res.GetOutput()
		if out == nil {
			t.cancel()
			return hostv1.GuestChunk{}, domain.ErrTerminalOutput
		}
		if out.GetTruncated() {
			// Older agents overwrite their ring without waiting for a cursor.
			// Report the gap and continue from the first available chunk.
			t.buffer = append(t.buffer, "\r\n[Guest 终端输出过快，部分内容已丢失]\r\n"...)
		}
		t.cursor, t.eof = out.GetNextCursor(), out.GetComplete()
		for _, chunk := range out.GetChunks() {
			if chunk.GetKind() != guestv1.StreamData_KIND_TERMINAL || chunk.GetStreamId() != t.stream {
				t.cancel()
				return hostv1.GuestChunk{}, domain.ErrTerminalOutput
			}
			t.buffer = append(t.buffer, chunk.GetData()...)
		}
	}
	n := min(limit, len(t.buffer))
	out := hostv1.GuestChunk{Data: t.buffer[:n], EOF: t.eof && n == len(t.buffer)}
	t.buffer = t.buffer[n:]
	return out, nil
}

func (t *guestTerminal) Write(data []byte) (int, error) {
	return t.WriteContext(t.ctx, data)
}

func (t *guestTerminal) WriteContext(ctx context.Context, data []byte) (int, error) {
	ctx, stop := t.withLifetime(ctx)
	defer stop()
	t.wmu.Lock()
	defer t.wmu.Unlock()
	var sent int
	for sent < len(data) {
		n := min(dataChunk, len(data)-sent)
		err := t.ops.send(ctx, t.scope, OperationTerminal, t.rpc, &guestv1.StreamData{
			StreamId: t.stream, Kind: guestv1.StreamData_KIND_TERMINAL, Offset: t.offset, Data: data[sent : sent+n],
		})
		if err != nil {
			// On a failed write the committed offset may be unknown.
			// Close the terminal instead of duplicating input.
			t.cancel()
			return sent, err
		}
		t.offset += uint64(n)
		sent += n
	}
	return sent, nil
}

func (t *guestTerminal) Resize(ctx context.Context, size hostv1.GuestTerminalSize) error {
	ctx, stop := t.withLifetime(ctx)
	defer stop()
	res, err := t.ops.call(ctx, t.scope, OperationTerminal, t.rpc, terminalRequest(&guestv1.TerminalRequest{
		Operation: &guestv1.TerminalRequest_Resize{Resize: &guestv1.TerminalResize{StreamId: t.stream, Size: terminalSize(size)}},
	}))
	if err == nil && res.GetOk() == nil {
		err = domain.ErrTerminalResize
	}
	return err
}

func (t *guestTerminal) withLifetime(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(t.ctx, cancel)
	if t.ctx.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

func (t *guestTerminal) Close() error {
	t.cancel()
	return t.closeRemote()
}

func (t *guestTerminal) closeRemote() error {
	// The handle authorizes ending this specific terminal even after revocation.
	t.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		req := terminalRequest(&guestv1.TerminalRequest{Operation: &guestv1.TerminalRequest_Close{Close: t.stream}})
		req.OperationScope = t.ops.scopeKey(t.scope)
		res, err := t.rpc.Call(ctx, req)
		if err == nil && res.GetOk() == nil {
			err = domain.ErrTerminalClose
		}
		t.closeErr = err
	})
	return t.closeErr
}
