package hyperv

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	host "openqz/controller/sdk/host/v1"
)

type failoverGuest struct{ online, reachable bool }

func (g *failoverGuest) Run(context.Context, Binding, string, io.Reader) (json.RawMessage, error) {
	return marshal(map[string]bool{"reachable": g.reachable}), nil
}

type pausedProbe struct {
	failoverGuest
	started, release chan struct{}
}

func (g *pausedProbe) Run(ctx context.Context, _ Binding, _ string, _ io.Reader) (json.RawMessage, error) {
	close(g.started)
	select {
	case <-g.release:
		return marshal(map[string]bool{"reachable": false}), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestDisableWhileProbingDiscardsLateFailure(t *testing.T) {
	config, ledger := fixture(t)
	guest := &pausedProbe{failoverGuest: failoverGuest{online: true}, started: make(chan struct{}), release: make(chan struct{})}
	s := &Service{Config: config, Ledger: ledger, Guest: guest}
	id := config.Instances[0].ID
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.saveFailoverPolicy(ctx, FailoverPolicy{HostID: config.HostID, InstanceID: id, Mode: "auto", Ports: "all", ProbeTarget: "192.0.2.1", Failures: 2}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Execute(ctx, Request{Action: "guest.failover.check", InstanceID: id}); done <- err }()
	select {
	case <-guest.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err := s.Execute(ctx, Request{Action: "guest.failover.set", InstanceID: id, TaskID: 101, Params: marshal(map[string]string{"mode": "disabled", "ports": "all"})})
	close(guest.release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p, err := s.failoverPolicy(ctx, config.Instances[0])
	if err != nil || p.Mode != "disabled" || p.Active || p.Pending != nil || p.Failures != 0 {
		t.Fatalf("late probe changed policy: %+v %v", p, err)
	}
}
func (g *failoverGuest) Status(context.Context, Binding) (host.GuestStatus, error) {
	state := host.GuestOffline
	if g.online {
		state = host.GuestOnline
	}
	return host.GuestStatus{State: state}, nil
}
func TestFailoverDebouncesResetsOfflineAndManualOverrides(t *testing.T) {
	config, ledger := fixture(t)
	config.ForwardPortStart = 20000
	config.ForwardPortEnd = 20009
	config.VsockPortStart = 30000
	config.VsockPortEnd = 30009
	guest := &failoverGuest{online: true}
	service := &Service{Config: config, Ledger: ledger, Guest: guest}
	binding := config.Instances[0]
	ctx := context.Background()
	policy := FailoverPolicy{HostID: config.HostID, InstanceID: binding.ID, Mode: "auto", Ports: "all", ProbeTarget: "192.168.9.1"}
	if err := service.saveFailoverPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	check := func() FailoverPolicy {
		t.Helper()
		result, err := service.failover(ctx, binding, Request{Action: "guest.failover.check"})
		if err != nil {
			t.Fatal(err)
		}
		return result.(FailoverPolicy)
	}
	if value := check(); value.Active || value.Failures != 1 {
		t.Fatalf("first sample %+v", value)
	}
	if value := check(); value.Active || value.Failures != 2 {
		t.Fatalf("second sample %+v", value)
	}
	guest.online = false
	if value := check(); value.Failures != 0 {
		t.Fatalf("offline reset %+v", value)
	}
	guest.online = true
	check()
	check()
	if value := check(); !value.Active {
		t.Fatalf("three failures %+v", value)
	}
	guest.reachable = true
	check()
	check()
	if value := check(); value.Active {
		t.Fatalf("three successes %+v", value)
	}
	// Explicit manual state remains in effect through later probe results.
	policy, _ = service.failoverPolicy(ctx, binding)
	policy.Mode = "manual"
	policy.Active = true
	if err := service.saveFailoverPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if value := check(); !value.Active || value.Mode != "manual" {
		t.Fatalf("manual override %+v", value)
	}
}
