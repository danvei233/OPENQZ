package hyperv

import (
	"context"
	"errors"
	"testing"

	host "openqz/controller/sdk/host/v1"
)

type webListeners struct {
	ports     map[uint16]uint16
	failHTTPS bool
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
