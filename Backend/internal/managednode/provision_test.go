package managednode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
)

type provisionHub struct {
	operations  []hostwire.Operation
	keys        []string
	guestState  string
	noBootstrap bool
}

func (h *provisionHub) Query(_ context.Context, _ int64, op hostwire.Operation) (hostwire.Outcome, error) {
	var result string
	switch op.Action {
	case "media.list":
		result = `{"items":[{"id":4,"ref":"image-4","kind":"image","name":"ubuntu-guest.vhdx","guestOs":"linux"}]}`
	case "capabilities":
		result = `{"guest-bootstrap.v1":{"identityInjection":true}}`
		if h.noBootstrap {
			result = `{}`
		}
	case "guest.status":
		result = `{"state":"` + h.guestState + `"}`
	case "get":
		result = `{"nics":[{"id":7,"mac":"001122334455"}]}`
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(result)}, nil
}

func TestReinstallRequiresGuestIdentityBeforeMutating(t *testing.T) {
	hub := &provisionHub{noBootstrap: true}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	_, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op)
	if err == nil || !strings.Contains(err.Error(), "Guest") || len(hub.operations) != 0 {
		t.Fatalf("unexpected identity preflight: %v, %+v", err, hub.operations)
	}
}

type rebuildHub struct{ provisionHub }

func (h *rebuildHub) Query(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	switch op.Action {
	case "media.list":
		return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`{"items":[{"id":4,"kind":"image","name":"windows11-guest.vhdx","generation":1,"virtualSize":42949672960,"guestOs":"windows"}]}`)}, nil
	case "network.catalog":
		return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(`[{"id":9002,"role":"nat","natPool":"192.168.9.0/24"}]`)}, nil
	}
	return h.provisionHub.Query(ctx, id, op)
}
func (h *rebuildHub) Submit(ctx context.Context, id int64, scope, key string, op hostwire.Operation) (hostcontrol.Task, error) {
	t, err := h.provisionHub.Submit(ctx, id, scope, key, op)
	if op.Action == "instance.create" {
		t.Result = json.RawMessage(`{"name":"vm-test","guid":"example","state":"Running"}`)
	}
	return t, err
}
func TestRecreateUsesOriginalTemplateAndBindings(t *testing.T) {
	h := &rebuildHub{}
	c := Client{Hub: h}
	vm := master.Instance{Name: "vm-test", ControllerHostID: 1, ControllerInstanceID: 3566, State: "failed", OS: "windows11-guest.vhdx", OSType: "windows", CPU: 4, MemoryMB: 4096, DiskGB: 30, Network: map[string]any{
		"eth1":                 map[string]any{"ip": "192.168.9.62", "netmask": "255.255.255.0", "gateway": "192.168.9.1"},
		"_qz_creation_options": map[string]any{"managed_pool_id": 9001, "managed_network_id": 9002, "managed_nic_id": 3569, "managed_system_id": 3567, "managed_data_id": 3568},
	}}
	op := master.Operation{Action: "recreate", TaskID: "retry", Password: "test-password"}
	for range 2 {
		_, err := c.ExecuteManagedProvision(context.Background(), master.Node{Type: "hyperv"}, vm, op)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(h.operations) != 2 || h.keys[0] != h.keys[1] || h.operations[0].Action != "instance.create" || h.operations[0].InstanceID != 3566 {
		t.Fatal("unstable rebuild")
	}
	var p struct {
		RebuildFailed                                   bool
		AttachmentID, DataDiskID, SystemDiskID, MediaID int
		InitialNetwork                                  struct{ CIDR string }
	}
	if json.Unmarshal(h.operations[0].Params, &p) != nil || !p.RebuildFailed || p.AttachmentID != 3569 || p.SystemDiskID != 3567 || p.DataDiskID != 3568 || p.MediaID != 4 || p.InitialNetwork.CIDR != "192.168.9.62/24" {
		t.Fatal(p)
	}
}

func (h *provisionHub) Submit(_ context.Context, _ int64, _, key string, op hostwire.Operation) (hostcontrol.Task, error) {
	h.operations = append(h.operations, op)
	h.keys = append(h.keys, key)
	return hostcontrol.Task{State: "succeeded", Result: json.RawMessage(`true`)}, nil
}

func (*provisionHub) Task(context.Context, int64, int64) (hostcontrol.Task, error) {
	panic("fixture tasks complete immediately")
}

func TestReinstallResumesWithStableKeysAndInitializesGuest(t *testing.T) {
	hub := &provisionHub{guestState: "online"}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2, Network: map[string]any{
		"eth1": map[string]any{"ip": "192.168.9.9", "netmask": "255.255.255.0", "mac": "00:11:22:33:44:55"},
	}}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	for range 2 {
		if _, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op); err != nil {
			t.Fatal(err)
		}
	}
	if len(hub.operations) != 10 {
		t.Fatalf("unexpected stages: %+v", hub.operations)
	}
	for i := 0; i < 5; i++ {
		if hub.keys[i] != hub.keys[i+5] {
			t.Fatalf("stage %d used a different retry key", i)
		}
	}
	for i, action := range []string{"power", "disk.reinstall", "power", "guest.password", "network.apply"} {
		if hub.operations[i].Action != action {
			t.Fatalf("stage %d: %s", i, hub.operations[i].Action)
		}
	}
}

func TestReinstallWaitsForGuestBeforeInitializing(t *testing.T) {
	hub := &provisionHub{guestState: "offline"}
	client := &Client{Hub: hub}
	instance := master.Instance{OSType: "ubuntu", ControllerHostID: 1, ControllerInstanceID: 2}
	op := master.Operation{Action: "reinstall", TaskID: "task", OS: "ubuntu-guest.vhdx", OSType: "ubuntu", Password: "password123"}
	_, err := client.ExecuteManagedProvision(context.Background(), master.Node{}, instance, op)
	var started interface{ MutationStarted() bool }
	if !errors.Is(err, domain.ErrGuestRestarting) || !errors.As(err, &started) || !started.MutationStarted() || len(hub.operations) != 3 {
		t.Fatalf("unexpected guest wait: %v, %+v", err, hub.operations)
	}
}
