package master_test

import (
	"errors"
	"net/url"
	"testing"

	"openqz/internal/lightboat"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestLightboatAndAdminUpdateManagedBandwidth(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open("sqlite", t.TempDir()+"/bandwidth.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	core := master.New(db, nodeStub{})
	node, err := core.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	vm := master.Instance{
		Name: "vm-bandwidth", NodeID: node.ID, OS: "ubuntu-guest.qcow2", OSType: "ubuntu", CPU: 2, MemoryMB: 2048, DiskGB: 20,
		ControllerHostID: 1, StoragePoolID: 2, NetworkID: 3,
		Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.10"}}, Configuration: map[string]any{"bandwidth": 12},
	}
	create, err := core.Create(ctx, vm, "os-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Callback(ctx, create.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	billing, err := lightboat.New(ctx, core, db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(bandwidth float64) {
		t.Helper()
		got, err := db.Instance(ctx, create.InstanceID)
		if err != nil || got.State != "running" || got.CPU != 2 || got.MemoryMB != 2048 || got.DiskGB != 20 ||
			got.Network["bandwidth"] != bandwidth || got.Network["_qz_creation_options"].(map[string]any)["bandwidth"] != bandwidth {
			t.Fatalf("expected %v Mbps, got network %+v, state %q: %v", bandwidth, got.Network, got.State, err)
		}
	}
	if _, err := billing.Execute(ctx, "elastic_update", url.Values{"host_id": {create.InstanceID}, "bandwidth": {"23"}}); err != nil {
		t.Fatal(err)
	}
	check(23)
	op := master.Operation{Action: "update", CPU: 2, MemoryMB: 2048, DiskGB: 20, Configuration: map[string]any{"bandwidth": float64(0)}}
	if task, err := core.ManageInstance(ctx, create.InstanceID, op); err != nil || task.State != "succeeded" {
		t.Fatalf("remove limit: %s %v", task.State, err)
	}
	check(0)
	for _, invalid := range []map[string]any{{"bandwidth_in": 20}, {"bandwidth": -1}, {"bandwidth": 0.9}, {"bandwidth": 10000001}} {
		op.Configuration = invalid
		if _, err := core.ManageInstance(ctx, create.InstanceID, op); !errors.Is(err, master.ErrInvalid) {
			t.Fatalf("accepted invalid or unsupported update %+v: %v", invalid, err)
		}
	}
	check(0)
}
