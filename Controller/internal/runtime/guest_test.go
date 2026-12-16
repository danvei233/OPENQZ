package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"openqz/controller/internal/bundle"
	"openqz/controller/internal/guestservice"
	"openqz/controller/sdk"
	hostv1 "openqz/controller/sdk/host/v1"
)

type guestStatusFixture struct {
	guestOperations
	scope hostv1.GuestScope
}

func (s *guestStatusFixture) GetStatus(_ context.Context, scope hostv1.GuestScope) (hostv1.GuestStatus, error) {
	if scope.Instance != s.scope.Instance || scope.Grant == "" {
		return hostv1.GuestStatus{}, errors.New("unexpected guest identity")
	}
	return hostv1.GuestStatus{Instance: scope.Instance, State: hostv1.GuestOnline}, nil
}

type guestCallbackProcess struct {
	Process
	manager *Manager
}

func (p guestCallbackProcess) Call(ctx context.Context, _ string, body json.RawMessage) (json.RawMessage, error) {
	out, err := p.manager.callback(ctx, "vm-plugin", "guest", body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func TestGuestBridgeRequiresCallerInstanceAndAction(t *testing.T) {
	ctx := t.Context()
	m := New(t.TempDir(), nil, nil, nil, nil)
	defer m.Cancel()
	scope := hostv1.GuestScope{Instance: hostv1.InstanceKey{ID: 44, ProviderRef: "vm44"}, Grant: "host-issued"}
	m.guest.service = &guestStatusFixture{scope: scope}
	m.items["vm-plugin"] = &entry{
		archive: bundle.Archive{Manifest: sdk.Manifest{Functions: []sdk.Function{{Name: "status"}}}},
		record:  Record{Enabled: true},
		active:  &active{ctx: m.ctx, proc: guestCallbackProcess{manager: m}},
	}
	req := json.RawMessage(`{"operation":"getStatus"}`)
	if _, err := m.callback(ctx, "vm-plugin", "guest", req); !errors.Is(err, guestservice.ErrGuestAccess) {
		t.Fatalf("plugin originated a grant: %v", err)
	}
	grant := GuestGrant{Package: "vm-plugin", Principal: "test operator", Purpose: "status",
		Scope: scope, Expires: time.Now().Add(time.Minute), Actions: map[guestservice.Operation]bool{"getStatus": true}}
	out, err := m.CallWithGuestGrant(ctx, grant, "status", req)
	var status hostv1.GuestStatus
	if err != nil || json.Unmarshal(out, &status) != nil || status.Instance != scope.Instance || status.State != hostv1.GuestOnline {
		t.Fatalf("authorized status callback: %s %v", out, err)
	}
	_, err = m.CallWithGuestGrant(ctx, grant, "status", json.RawMessage(`{"operation":"getStatus","instance":45}`))
	if err == nil {
		t.Fatal("plugin supplied its own instance")
	}
	_, err = m.CallWithGuestGrant(ctx, grant, "status", json.RawMessage(`{"operation":"exec.run"}`))
	if !errors.Is(err, guestservice.ErrGuestAccess) {
		t.Fatalf("status grant used for execution: %v", err)
	}
	if _, err := m.callback(context.WithValue(ctx, guestGrantKey{}, guestCall{GuestGrant: grant, active: m.items["vm-plugin"].active}), "different-plugin", "guest", req); !errors.Is(err, guestservice.ErrGuestAccess) {
		t.Fatalf("grant reused in a different plugin: %v", err)
	}
}
