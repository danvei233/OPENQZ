package operations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	guestv1 "openqz/guest-protocol/v1"

	"google.golang.org/protobuf/proto"
)

const (
	maxActive  = 8
	maxRecords = 64
	maxRun     = time.Hour
	defaultRun = 5 * time.Minute
)

type Options struct {
	Exec, Terminal bool
	Files          *Files
}

type Handler struct {
	options Options
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup
	seq     uint32
	epoch   string
	tasks   map[uint32]*processRecord
	terms   map[uint32]*processRecord
}

// A Handler owns the resources of one authenticated connection. Dispatch is
// called by its single control reader; workers own process I/O and completion.
func New(parent context.Context, options Options) *Handler {
	ctx, stop := context.WithCancel(parent)
	var epoch [12]byte
	_, _ = rand.Read(epoch[:])
	return &Handler{options: options, ctx: ctx, stop: stop, epoch: hex.EncodeToString(epoch[:]), tasks: make(map[uint32]*processRecord), terms: make(map[uint32]*processRecord)}
}

func (h *Handler) Close() {
	h.stop()
	h.running.Wait()
	if h.options.Files != nil {
		h.options.Files.closeDownloads(h.epoch)
	}
}

func fault(code string, err error) *guestv1.Error {
	return &guestv1.Error{Code: code, Message: err.Error()}
}

func fail(code string, err error) *guestv1.Response {
	return &guestv1.Response{Result: &guestv1.Response_Error{Error: fault(code, err)}}
}

func ok() *guestv1.Response {
	return &guestv1.Response{Result: &guestv1.Response_Ok{Ok: &guestv1.Empty{}}}
}

func (h *Handler) Handle(_ context.Context, req *guestv1.Request) *guestv1.Response {
	switch {
	case h.options.Exec && req.GetExec() != nil:
		return h.exec(req)
	case h.options.Terminal && req.GetTerminal() != nil:
		if len(req.GetOperationScope()) != 32 {
			return fail("invalid_scope", errors.New("missing controller terminal scope"))
		}
		return h.terminal(string(req.GetOperationScope()), req.GetTerminal())
	case h.options.Files != nil && req.GetFile() != nil:
		if len(req.GetOperationScope()) != 32 {
			return fail("invalid_scope", errors.New("missing controller file scope"))
		}
		return h.options.Files.handle(string(req.GetOperationScope()), h.epoch, req.GetFile())
	case req.GetStreamInput() != nil:
		input := req.GetStreamInput()
		var p *processRecord
		switch input.GetKind() {
		case guestv1.StreamData_KIND_STDIN:
			p = h.tasks[input.GetStreamId()]
		case guestv1.StreamData_KIND_TERMINAL:
			p = h.terms[input.GetStreamId()]
		case guestv1.StreamData_KIND_FILE:
			if h.options.Files != nil && len(req.GetOperationScope()) == 32 {
				return h.options.Files.input(string(req.GetOperationScope()), input)
			}
		}
		if p == nil || p.owner != string(req.GetOperationScope()) {
			return fail("not_found", errors.New("input stream not found"))
		}
		if err := p.enqueue(input); err != nil {
			return &guestv1.Response{Result: &guestv1.Response_Error{Error: err}}
		}
		return ok()
	}
	return nil
}

func formatID(id uint32) string { return strconv.FormatUint(uint64(id), 10) }

func (h *Handler) get(id, owner string) *processRecord {
	id, ok := strings.CutPrefix(id, h.epoch+"-")
	if !ok {
		return nil
	}
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return nil
	}
	if p := h.tasks[uint32(n)]; p != nil && p.owner == owner {
		return p
	}
	return nil
}

func (h *Handler) reserve(records map[uint32]*processRecord) (uint32, error) {
	var active int
	var oldest uint32
	for id, p := range records {
		select {
		case <-p.done:
			if oldest == 0 || id < oldest {
				oldest = id
			}
		default:
			active++
		}
	}
	if active >= maxActive || h.seq == ^uint32(0) {
		return 0, errors.New("guest session resource limit reached")
	}
	if len(records) >= maxRecords && oldest != 0 {
		delete(records, oldest)
	}
	h.seq++
	return h.seq, nil
}

func (h *Handler) exec(req *guestv1.Request) *guestv1.Response {
	var p *processRecord
	owner := string(req.GetOperationScope())
	if len(owner) != 32 {
		return fail("invalid_scope", errors.New("missing controller operation scope"))
	}
	switch op := req.GetExec().GetOperation().(type) {
	case *guestv1.ExecRequest_Run:
		return h.run(req.GetRequestId(), owner, op.Run)
	case *guestv1.ExecRequest_Status:
		p = h.get(op.Status, owner)
	case *guestv1.ExecRequest_Cancel:
		p = h.get(op.Cancel, owner)
		if p != nil {
			p.cancel()
		}
	case *guestv1.ExecRequest_List:
		return h.list(op.List, owner)
	case *guestv1.ExecRequest_Output:
		p = h.get(op.Output.GetProcessId(), owner)
		if p != nil {
			return outputResponse(p, op.Output.GetCursor())
		}
	default:
		return fail("invalid_request", errors.New("missing process operation"))
	}
	if p == nil {
		return fail("not_found", errors.New("process not found in this guest session"))
	}
	return processResponse(p)
}

func (p *processRecord) snapshot() *guestv1.ProcessStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return proto.CloneOf(&p.status)
}

func processResponse(p *processRecord) *guestv1.Response {
	return &guestv1.Response{Result: &guestv1.Response_Process{Process: p.snapshot()}}
}

func outputResponse(p *processRecord, cursor []byte) *guestv1.Response {
	batch, err := p.output(cursor)
	if err != nil {
		return fail("invalid_cursor", err)
	}
	return &guestv1.Response{Result: &guestv1.Response_Output{Output: batch}}
}

func (h *Handler) list(page *guestv1.Page, owner string) *guestv1.Response {
	after, err := decodeCursor(page.GetCursor())
	if err != nil || after > uint64(h.seq) || page.GetLimit() > maxRecords {
		return fail("invalid_page", errors.New("invalid process cursor or page size"))
	}
	limit := int(page.GetLimit())
	if limit == 0 {
		limit = 20
	}
	var ids []uint32
	for id, p := range h.tasks {
		if uint64(id) > after && p.owner == owner {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := &guestv1.ProcessPage{}
	if len(ids) > limit {
		out.NextCursor = encodeCursor(uint64(ids[limit-1]))
	}
	for _, id := range ids[:min(limit, len(ids))] {
		out.Items = append(out.Items, h.tasks[id].snapshot())
	}
	return &guestv1.Response{Result: &guestv1.Response_Processes{Processes: out}}
}

type command struct {
	path string
	args []string
	dir  string
	env  map[string]string
}

func parseCommand(run *guestv1.ExecRun) (command, time.Duration, error) {
	cmd := command{dir: run.GetWorkingDirectory(), env: run.GetEnvironment()}
	if run.GetMode() < guestv1.ExecRun_MODE_SYNC || run.GetMode() > guestv1.ExecRun_MODE_STREAM {
		return cmd, 0, errors.New("choose a supported execution mode")
	}
	timeout := defaultRun
	if ms := run.GetTimeoutMillis(); ms != 0 {
		if ms > uint64(maxRun/time.Millisecond) {
			return cmd, 0, errors.New("process timeout exceeds one hour")
		}
		timeout = time.Duration(ms) * time.Millisecond
	}
	switch op := run.GetCommand().(type) {
	case *guestv1.ExecRun_Program:
		cmd.path, cmd.args = op.Program.GetExecutable(), op.Program.GetArgv()
	case *guestv1.ExecRun_Shell:
		path, args, err := shellInvocation(op.Shell.GetExecutable(), op.Shell.GetScript(), false)
		if err != nil {
			return cmd, 0, err
		}
		cmd.path, cmd.args = path, args
	default:
		return cmd, 0, errors.New("specify a program or shell")
	}
	if !filepath.IsAbs(cmd.path) || (cmd.dir != "" && !filepath.IsAbs(cmd.dir)) {
		return cmd, 0, errors.New("program and working directory require absolute paths")
	}
	for key, value := range cmd.env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return cmd, 0, errors.New("invalid environment variable")
		}
	}
	return cmd, timeout, nil
}

func (h *Handler) run(requestID, owner string, run *guestv1.ExecRun) *guestv1.Response {
	for _, p := range h.tasks {
		if p.owner == owner && p.status.RequestId == requestID {
			return processResponse(p)
		}
	}
	cmd, timeout, err := parseCommand(run)
	if err != nil {
		return fail("invalid_command", err)
	}
	id, err := h.reserve(h.tasks)
	if err != nil {
		return fail("resource_limit", err)
	}
	p := newRecord(id, requestID, run.GetHasStdin())
	p.owner = owner
	p.status.ProcessId = h.epoch + "-" + p.status.ProcessId
	worker, stdin, err := startProcess(cmd, p, run.GetHasStdin())
	if err != nil {
		return fail("start_failed", err)
	}
	h.tasks[id] = p
	ctx, cancel := context.WithTimeout(h.ctx, timeout)
	p.cancel = cancel
	h.watch(ctx, p, worker, stdin, true, nil)
	return processResponse(p)
}

func (h *Handler) terminal(owner string, req *guestv1.TerminalRequest) *guestv1.Response {
	find := func(id uint32) *processRecord {
		if p := h.terms[id]; p != nil && p.owner == owner {
			return p
		}
		return nil
	}
	switch op := req.GetOperation().(type) {
	case *guestv1.TerminalRequest_Open:
		return h.openTerminal(owner, op.Open)
	case *guestv1.TerminalRequest_Resize:
		p := find(op.Resize.GetStreamId())
		if p != nil {
			rows, cols, err := terminalSize(op.Resize.GetSize())
			if err == nil {
				err = p.term.resize(rows, cols)
			}
			if err != nil {
				return fail("terminal_resize_failed", err)
			}
			return ok()
		}
	case *guestv1.TerminalRequest_Close:
		if p := find(op.Close); p != nil {
			p.cancel()
			return ok()
		}
	case *guestv1.TerminalRequest_Output:
		if p := find(op.Output.GetStreamId()); p != nil {
			return outputResponse(p, op.Output.GetCursor())
		}
	default:
		return fail("invalid_request", errors.New("missing terminal operation"))
	}
	return fail("not_found", errors.New("terminal not found in this guest session"))
}

func terminalSize(size *guestv1.TerminalSize) (uint16, uint16, error) {
	rows, cols := size.GetRows(), size.GetColumns()
	if rows < 1 || rows > 500 || cols < 1 || cols > 500 {
		return 0, 0, errors.New("terminal rows and columns must be between 1 and 500")
	}
	return uint16(rows), uint16(cols), nil
}

func (h *Handler) openTerminal(owner string, open *guestv1.TerminalOpen) *guestv1.Response {
	rows, cols, err := terminalSize(open.GetSize())
	if err != nil {
		return fail("invalid_size", err)
	}
	path, args, err := shellInvocation(open.GetShell(), "", true)
	if err != nil {
		return fail("invalid_shell", err)
	}
	id, err := h.reserve(h.terms)
	if err != nil {
		return fail("resource_limit", err)
	}
	term, err := startTerminal(path, args, rows, cols)
	if err != nil {
		return fail("terminal_start_failed", err)
	}
	p := newRecord(id, "", true)
	p.owner = owner
	p.term = term
	h.terms[id] = p
	ctx, cancel := context.WithTimeout(h.ctx, maxRun)
	p.cancel = cancel
	p.space, p.stopRead = make(chan struct{}, 1), ctx.Done()
	h.watch(ctx, p, term, term, false, term)
	return &guestv1.Response{Result: &guestv1.Response_Stream{Stream: &guestv1.StreamHandle{StreamId: id}}}
}

func (h *Handler) watch(ctx context.Context, p *processRecord, worker process, stdin io.WriteCloser, closeInput bool, term terminal) {
	h.running.Go(func() {
		defer close(p.done)
		defer p.cancel()
		var ioWorkers sync.WaitGroup
		var outputDone chan struct{}
		if term != nil {
			outputDone = make(chan struct{})
			ioWorkers.Go(func() {
				defer close(outputDone)
				_, _ = io.Copy(p.writer(guestv1.StreamData_KIND_TERMINAL), term)
			})
		}
		if stdin != nil {
			ioWorkers.Go(func() { p.feed(ctx, stdin, closeInput) })
		}
		killDone := make(chan error, 1)
		stopKill := context.AfterFunc(ctx, func() { killDone <- worker.kill() })
		code, err := worker.wait()
		state := "exited"
		if !stopKill() {
			err = errors.Join(err, <-killDone)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				state = "timed_out"
			} else {
				state = "cancelled"
			}
		}
		p.cancel()
		if term != nil {
			select {
			case <-outputDone:
			case <-time.After(250 * time.Millisecond):
			}
			err = errors.Join(err, term.Close())
		} else if stdin != nil {
			_ = stdin.Close()
		}
		ioWorkers.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		p.status.State = state
		now := uint64(time.Now().UnixMilli())
		p.status.CompletedUnixMillis = &now
		if code >= 0 {
			p.status.ExitCode = &code
		}
		if err != nil {
			p.status.Error = fmt.Sprint(err)
		}
	})
}
