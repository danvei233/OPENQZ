package hyperv

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"openqz/controller/internal/guestservice"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type terminalHub struct {
	sync.Mutex
	life    context.Context
	handles map[string]*terminalHandle
}
type terminalHandle struct {
	owner  string
	vm     string
	stream guestservice.TerminalStream
	last   time.Time
}
type TerminalInput struct {
	Owner  string `json:"owner"`
	Op     string `json:"op"`
	Handle string `json:"handle"`
	Data   []byte `json:"data"`
	Rows   uint16 `json:"rows"`
	Cols   uint16 `json:"cols"`
}

func (n NativeGuest) Terminal(ctx context.Context, b Binding, p TerminalInput) (any, error) {
	h := n.terminals
	if h == nil || p.Owner == "" || len(p.Owner) > 256 || len(p.Data) > 16384 {
		return nil, domain.ErrTerminalInput
	}
	scope := host.GuestScope{Instance: b.Key(), Grant: "openqz-hyperv"}
	ctx = context.WithValue(ctx, guestScopeKey{}, scope)
	h.Lock()
	if p.Op == "open" {
		if len(h.handles) >= 32 {
			h.Unlock()
			return nil, domain.ErrTerminalLimit
		}
		id := uuid.NewString()
		t := &terminalHandle{owner: p.Owner, vm: b.VMID, last: time.Now()}
		h.handles[id] = t
		h.Unlock()
		life, stop := context.WithCancel(context.WithValue(h.life, guestScopeKey{}, scope))
		stream, err := n.Ops.OpenTerminalStream(ctx, life, scope, host.GuestTerminalOpen{Size: host.GuestTerminalSize{Rows: 30, Cols: 100}})
		if err != nil {
			stop()
			h.Lock()
			delete(h.handles, id)
			h.Unlock()
			return nil, err
		}
		h.Lock()
		t.stream = stream
		h.Unlock()
		go func() {
			defer stop()
			defer stream.Close()
			defer func() { h.Lock(); delete(h.handles, id); h.Unlock() }()
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			for {
				select {
				case <-stream.Done():
					return
				case <-tick.C:
					h.Lock()
					idle := time.Since(t.last)
					h.Unlock()
					if idle > 10*time.Minute {
						return
					}
				}
			}
		}()
		return map[string]string{"handle": id}, nil
	}
	t := h.handles[p.Handle]
	if t == nil || t.owner != p.Owner || t.vm != b.VMID || t.stream == nil {
		h.Unlock()
		return nil, domain.ErrTerminalSession
	}
	t.last = time.Now()
	stream := t.stream
	h.Unlock()
	switch p.Op {
	case "read":
		return stream.Poll(ctx)
	case "write":
		_, err := stream.WriteContext(ctx, p.Data)
		return true, err
	case "resize":
		if p.Rows < 2 || p.Cols < 2 || p.Rows > 500 || p.Cols > 1000 {
			return nil, domain.ErrTerminalSize
		}
		return true, stream.Resize(ctx, host.GuestTerminalSize{Rows: p.Rows, Cols: p.Cols})
	case "close":
		return true, stream.Close()
	}
	return nil, errors.New("unknown terminal operation")
}
