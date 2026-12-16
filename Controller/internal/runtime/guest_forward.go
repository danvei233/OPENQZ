package runtime

import (
	"context"
	"crypto/rand"
	"sync"

	"openqz/controller/internal/guestservice"
	hostv1 "openqz/controller/sdk/host/v1"
)

// Each plugin process owns its own forwarding handles. The GuestService
// listener is shared underneath so one instance can forward several ports.
type guestForwardSlot struct {
	mu    sync.Mutex
	items map[string]*guestForward
}

type guestForward struct {
	value  hostv1.GuestForward
	owner  *active
	scope  hostv1.GuestScope
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *guestForwardSlot) invoke(ctx, serviceLife context.Context, g guestCall, ops guestOperations, req hostv1.GuestInvocation) (any, error) {
	if req.Operation == hostv1.GuestRescueOpen {
		return s.open(ctx, serviceLife, g, ops, req.GuestPort)
	}
	s.mu.Lock()
	f := s.items[req.Handle]
	if f == nil || f.owner != g.active || f.scope != g.Scope {
		s.mu.Unlock()
		return nil, errGuestHandle
	}
	state := f.value
	s.mu.Unlock()
	if req.Operation == hostv1.GuestRescueStatus {
		return state, nil
	}
	if req.Operation == hostv1.GuestRescueClose {
		f.cancel()
		select {
		case <-f.done:
			s.mu.Lock()
			delete(s.items, req.Handle)
			s.mu.Unlock()
			return struct{}{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, guestservice.ErrGuestUnsupported
}

func (s *guestForwardSlot) open(ctx, serviceLife context.Context, g guestCall, ops guestOperations, port uint16) (hostv1.GuestForward, error) {
	run, err := ops.StartForward(ctx, g.Scope, port)
	if err != nil {
		return hostv1.GuestForward{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return hostv1.GuestForward{}, err
	}
	if err := serviceLife.Err(); err != nil {
		return hostv1.GuestForward{}, err
	}
	if s.items == nil {
		s.items = make(map[string]*guestForward)
	}
	life, cancel := context.WithCancel(g.active.ctx)
	stop := context.AfterFunc(serviceLife, cancel)
	f := &guestForward{
		value: hostv1.GuestForward{GuestHandle: hostv1.GuestHandle{ID: rand.Text()}, GuestPort: port, State: "starting"},
		owner: g.active, scope: g.Scope, cancel: cancel, done: make(chan struct{}),
	}
	s.items[f.value.ID] = f
	go func() {
		defer stop()
		err := run(life, func(e guestservice.RescueEvent) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if e.State == "connection_failed" {
				f.value.Error = e.Error
				return
			}
			f.value.State, f.value.Address, f.value.HostPort = e.State, e.Address, uint16(e.HostPort)
			f.value.Error = ""
		})
		s.mu.Lock()
		defer s.mu.Unlock()
		defer close(f.done)
		switch {
		case life.Err() != nil:
			f.value.State, f.value.Error = "closed", ""
		case err != nil:
			f.value.State, f.value.Error = "failed", err.Error()
		default:
			f.value.State = "closed"
		}
		f.value.Address, f.value.HostPort = "", 0
		cancel()
	}()
	return f.value, nil
}
