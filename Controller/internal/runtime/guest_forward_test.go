package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"openqz/controller/internal/guestservice"
	hostv1 "openqz/controller/sdk/host/v1"
)

type forwardFixture struct {
	guestOperations
	closed chan struct{}
}

func (f *forwardFixture) StartForward(_ context.Context, _ hostv1.GuestScope, _ uint16) (func(context.Context, func(guestservice.RescueEvent)) error, error) {
	return func(ctx context.Context, observe func(guestservice.RescueEvent)) error {
		defer close(f.closed)
		observe(guestservice.RescueEvent{State: "ready", HostPort: 12345, Address: "0.0.0.0:12345"})
		<-ctx.Done()
		return nil
	}, nil
}

func TestGuestForwardLifetimeBelongsToPlugin(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	plugin, stopPlugin := context.WithCancel(ctx)
	defer stopPlugin()
	service, stopService := context.WithCancel(ctx)
	defer stopService()
	slot := new(guestForwardSlot)
	f := &forwardFixture{closed: make(chan struct{})}
	g := guestCall{GuestGrant: GuestGrant{
		Expires: time.Now().Add(200 * time.Millisecond), Scope: hostv1.GuestScope{Grant: "test"},
	}, active: &active{ctx: plugin}}

	invocation, finish := context.WithDeadline(ctx, g.Expires)
	out, err := slot.open(invocation, service, g, f, 3389)
	finish()
	if err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(time.Until(g.Expires))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-f.closed:
		t.Fatal("forward closed with the original authorization")
	default:
	}

	g.Expires = time.Now().Add(time.Second)
	read := hostv1.GuestInvocation{Operation: hostv1.GuestRescueStatus, Handle: out.ID}
	for {
		resp, err := slot.invoke(ctx, service, g, f, read)
		if err != nil {
			t.Fatal(err)
		}
		if resp.(hostv1.GuestForward).HostPort == 12345 {
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	foreign := g
	foreign.active = &active{ctx: plugin}
	if _, err := slot.invoke(ctx, service, foreign, f, read); !errors.Is(err, errGuestHandle) {
		t.Fatalf("different plugin process inherited a forward: %v", err)
	}
	stopService()
	select {
	case <-f.closed:
	case <-ctx.Done():
		t.Fatal("forward remained active after GuestService stopped")
	}
}
