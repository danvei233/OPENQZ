package hyperv

import (
	"context"
	"errors"
	"maps"
	"testing"

	host "openqz/controller/sdk/host/v1"
)

type webListeners struct {
	ports     map[uint16]uint16
	failHTTPS bool
}

func TestWebUpdateRestoresOriginalListenerAndOwnership(t *testing.T) {
	config, ledger := fixture(t)
	ctx := context.Background()
	b := config.Instances[0]
	f := &webListeners{ports: map[uint16]uint16{}}
	s := Service{Config: config, Ledger: ledger, Guest: &failoverGuest{online: true}, Rescue: f}
	web := func(action string, b Binding, id host.ID, guest, local, secure uint16) error {
		t.Helper()
		_, err := s.web(ctx, b, Request{Action: action, Params: marshal(map[string]any{
			"id": id, "name": "service", "guestPort": guest, "hostPort": local, "httpsHostPort": secure,
		})})
		return err
	}
	if err := web("web.create", b, 1, 81, 8080, 0); err != nil {
		t.Fatal(err)
	}
	if err := web("web.create", b, 2, 22, 8022, 0); err != nil {
		t.Fatal(err)
	}
	f.failHTTPS = true
	if web("web.update", Binding{ID: b.ID + 1}, 1, 80, 8082, 0) == nil || web("web.update", b, 1, 80, 8080, 8022) == nil ||
		web("web.update", b, 1, 80, 8080, 8443) == nil {
		t.Fatal("accepted another VM, reserved port or partial replacement")
	}
	if !maps.Equal(f.ports, map[uint16]uint16{8080: 81, 8022: 22}) {
		t.Fatalf("original listeners not restored: %v", f.ports)
	}
	f.failHTTPS = false
	if err := web("web.update", b, 1, 80, 8080, 8443); err != nil {
		t.Fatal(err)
	}
	if err := web("web.update", b, 1, 8081, 9090, 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !maps.Equal(f.ports, map[uint16]uint16{9090: 8081, 8022: 22}) {
			t.Fatalf("stale active or persisted ports: %v", f.ports)
		}
		clear(f.ports)
		if err := s.reconcileWeb(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
}

func (w *webListeners) Start(_ context.Context, _ Binding, guest, local uint16) (uint16, error) {
	if w.failHTTPS && guest == 443 {
		return 0, errors.New("port busy")
	}
	w.ports[local] = guest
	return local, nil
}
func (*webListeners) Stop(host.ID, uint16) error { return errors.New("unspecific stop") }
func (w *webListeners) StopForward(_ host.ID, guest, local uint16) error {
	if w.ports[local] == guest {
		delete(w.ports, local)
	}
	return nil
}

func TestWebPairedReservationAndRollback(t *testing.T) {
	config, ledger := fixture(t)
	f := &webListeners{ports: map[uint16]uint16{}, failHTTPS: true}
	s := Service{Config: config, Ledger: ledger, Guest: &failoverGuest{online: true}, Rescue: f}
	b := config.Instances[0]
	web := func(action string, id host.ID, http, https uint16) error {
		_, err := s.web(context.Background(), b, Request{Action: action, Params: marshal(map[string]any{"id": id, "name": "site", "guestPort": 80, "hostPort": http, "httpsHostPort": https})})
		return err
	}
	if web("web.create", 1, 8080, 8443) == nil || len(f.ports) != 0 {
		t.Fatal("partial site leaked after failure")
	}
	f.failHTTPS = false
	if err := web("web.create", 1, 8080, 8443); err != nil {
		t.Fatal(err)
	}
	for _, port := range []uint16{8080, 8443} {
		next := config
		next.ForwardPortStart, next.ForwardPortEnd = 3000, 3009
		next.VsockPortStart, next.VsockPortEnd = port-9, port
		if err := s.CheckPortPairs(context.Background(), next); err == nil {
			t.Fatalf("vsock pool overlapped Web port %d", port)
		}
	}
	if web("web.create", 2, 8443, 0) == nil || web("web.create", 3, 9090, 8080) == nil {
		t.Fatal("cross-column port conflict ignored")
	}
	clear(f.ports)
	if err := s.reconcileWeb(context.Background(), b); err != nil || f.ports[8080] != 80 || f.ports[8443] != 443 {
		t.Fatalf("restart: %v %v", err, f.ports)
	}
	if err := web("web.delete", 1, 0, 0); err != nil || len(f.ports) != 0 {
		t.Fatalf("delete: %v %v", err, f.ports)
	}
}
