package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"

	"openqz/controller/internal/guestservice"
	hostv1 "openqz/controller/sdk/host/v1"
)

const (
	guestHandleLimit   = 256
	guestInstanceLimit = 16
	guestPluginLimit   = 32
)

var errGuestHandle = errors.New("guest stream handle is missing, closed or outside this grant")

type guestStreams struct {
	mu    sync.Mutex
	items map[string]*guestStream
}

type guestStream struct {
	scope  hostv1.GuestScope
	action guestservice.Operation
	owner  *active
	ctx    context.Context
	cancel context.CancelFunc
	token  chan struct{}

	// Published under guestStreams.mu after native setup succeeds.
	file  *guestservice.FileStream
	term  guestservice.TerminalStream
	ready bool
}

func (s *guestStreams) reserve(g guestCall, action guestservice.Operation) (id string, h *guestStream, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= guestHandleLimit {
		return "", nil, errors.New("controller guest stream limit reached")
	}
	var instance, plugin int
	for _, v := range s.items {
		if v.scope.Instance.ID == g.Scope.Instance.ID {
			instance++
		}
		if v.owner == g.active {
			plugin++
		}
	}
	if instance >= guestInstanceLimit || plugin >= guestPluginLimit {
		return "", nil, errors.New("guest stream limit reached for this instance or plugin")
	}
	if s.items == nil {
		s.items = make(map[string]*guestStream)
	}
	id = rand.Text()
	life, cancel := context.WithDeadline(g.active.ctx, g.Expires)
	h = &guestStream{scope: g.Scope, action: action, owner: g.active, ctx: life, cancel: cancel, token: make(chan struct{}, 1)}
	s.items[id] = h
	return id, h, nil
}

func (s *guestStreams) remove(id string) {
	s.mu.Lock()
	delete(s.items, id)
	s.mu.Unlock()
}

func (s *guestStreams) open(ctx context.Context, g guestCall, ops guestOperations, req hostv1.GuestInvocation) (any, error) {
	id, h, err := s.reserve(g, guestAction(req.Operation))
	if err != nil {
		return nil, err
	}
	var file *guestservice.FileStream
	var term guestservice.TerminalStream
	switch req.Operation {
	case hostv1.GuestTerminalOpenOp:
		if req.Terminal == nil {
			err = errors.New("terminal configuration is required")
		} else {
			term, err = ops.OpenTerminalStream(ctx, h.ctx, g.Scope, *req.Terminal)
		}
	case hostv1.GuestUploadOpen, hostv1.GuestDownloadOpen:
		if req.Transfer == nil {
			err = errors.New("file transfer configuration is required")
		} else if req.Operation == hostv1.GuestUploadOpen {
			file, err = ops.OpenUpload(ctx, g.Scope, *req.Transfer)
		} else {
			file, err = ops.OpenDownload(ctx, g.Scope, *req.Transfer)
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = h.ctx.Err()
	}
	if err != nil {
		h.cancel()
		s.remove(id)
		if file != nil {
			_ = file.Close()
		}
		return nil, err
	}
	handle := hostv1.GuestHandle{ID: id}
	var result any = handle
	var native <-chan struct{}
	if file != nil {
		result = hostv1.GuestFileHandle{GuestHandle: handle, Transfer: file.Transfer()}
		native = file.Done()
	} else {
		native = term.Done()
	}
	s.mu.Lock()
	h.term, h.file, h.ready = term, file, true
	s.mu.Unlock()
	go func() {
		select {
		case <-native:
		case <-h.ctx.Done():
		}
		h.cancel()
		if file != nil {
			// An explicit close takes the same slot. It clears the native
			// handle first, so background cleanup never closes it twice.
			h.token <- struct{}{}
			if h.file != nil {
				_ = h.file.Close()
				h.file = nil
			}
			<-h.token
		}
		s.remove(id)
	}()
	return result, nil
}

func (s *guestStreams) invoke(ctx context.Context, g guestCall, ops guestOperations, req hostv1.GuestInvocation) (any, error) {
	switch req.Operation {
	case hostv1.GuestTerminalOpenOp, hostv1.GuestUploadOpen, hostv1.GuestDownloadOpen:
		return s.open(ctx, g, ops, req)
	case hostv1.GuestUploadStatus:
		return ops.UploadStatus(ctx, g.Scope, req.TransferID)
	}
	s.mu.Lock()
	h := s.items[req.Handle]
	allowed := h != nil && h.owner == g.active && h.scope == g.Scope &&
		h.action == guestAction(req.Operation) && h.ready
	s.mu.Unlock()
	if !allowed {
		return nil, errGuestHandle
	}
	select {
	case h.token <- struct{}{}:
		defer func() { <-h.token }()
	case <-h.ctx.Done():
		return nil, errGuestHandle
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if h.ctx.Err() != nil {
		return nil, errGuestHandle
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	switch req.Operation {
	case hostv1.GuestTerminalRead:
		out, err := h.term.Poll(ctx)
		if out.EOF {
			h.cancel()
		}
		return out, err
	case hostv1.GuestTerminalWrite:
		if len(req.Data) == 0 || len(req.Data) > hostv1.GuestChunkBytes {
			return nil, errors.New("invalid terminal input chunk length")
		}
		_, err := h.term.WriteContext(ctx, req.Data)
		return struct{}{}, err
	case hostv1.GuestTerminalResize:
		if req.Size == nil {
			return nil, errors.New("terminal size is required")
		}
		return struct{}{}, h.term.Resize(ctx, *req.Size)
	case hostv1.GuestTerminalClose:
		h.cancel()
		return struct{}{}, h.term.Close()
	case hostv1.GuestUploadWrite:
		return h.file.WriteChunk(ctx, req.Offset, req.Data)
	case hostv1.GuestUploadCommit:
		return h.file.Commit(ctx)
	case hostv1.GuestDownloadRead:
		return h.file.ReadChunk(ctx, req.Offset)
	case hostv1.GuestUploadClose, hostv1.GuestDownloadClose:
		err := h.file.Close()
		h.file = nil
		h.cancel()
		return struct{}{}, err
	default:
		return nil, guestservice.ErrGuestUnsupported
	}
}
