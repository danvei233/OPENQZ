package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

type networkNode struct{ mode string }
type nodeRejected struct{}

func (nodeRejected) Error() string  { return "rejected" }
func (nodeRejected) Rejected() bool { return true }
func (n *networkNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.Action == "create" {
		return master.NodeResult{Pending: true}, nil
	}
	if n.mode == "reject" {
		return master.NodeResult{}, nodeRejected{}
	}
	if n.mode == "unknown" {
		return master.NodeResult{}, errors.New("timeout")
	}
	return master.NodeResult{State: "running"}, nil
}

func TestNetworkAllocationAndFailures(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/network.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fake := &networkNode{}
	service := master.New(db, fake)
	pool, err := service.SaveResource(ctx, "ip-pools", "", map[string]any{"name": "test-pool"}, true)
	if err != nil {
		t.Fatal(err)
	}
	ip := func(address string) map[string]any {
		t.Helper()
		row, err := service.SaveResource(ctx, "public-ips", "", map[string]any{"ip": address, "netmask": "255.255.255.0", "gateway": "192.0.2.1", "poolId": pool["id"]}, true)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	first, second := ip("192.0.2.10"), ip("192.0.2.11")
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "test", Options: map[string]any{"ip_pool_id": pool["id"]}})
	if err != nil {
		t.Fatal(err)
	}
	instance := master.Instance{Name: "vm", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10, Network: map[string]any{"eth1": map[string]any{"ip": first["ip"], "netmask": "255.255.255.0", "gateway": "192.0.2.1"}}}
	created, err := service.Create(ctx, instance, "password-123", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	reserved, _ := db.Resource(ctx, "public-ips", first["id"].(string))
	if reserved["pendingTask"] != created.ID {
		t.Fatalf("creation did not reserve address: %#v", reserved)
	}
	if err := service.Callback(ctx, created.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	assigned, _ := db.Resource(ctx, "public-ips", first["id"].(string))
	if assigned["instanceId"] != created.InstanceID || assigned["used"] != true {
		t.Fatalf("creation did not assign address: %#v", assigned)
	}
	secondID := second["id"].(string)
	fake.mode = "reject"
	rejected, err := service.ChangeInstanceIP(ctx, created.InstanceID, "add", secondID)
	if err != nil || rejected.State != "failed" {
		t.Fatalf("rejected operation: %+v %v", rejected, err)
	}
	free, _ := db.Resource(ctx, "public-ips", secondID)
	if free["pendingTask"] != nil || free["used"] == true {
		t.Fatalf("rejection did not release address: %#v", free)
	}
	fake.mode = ""
	added, err := service.ChangeInstanceIP(ctx, created.InstanceID, "add", secondID)
	if err != nil || added.State != "succeeded" {
		t.Fatalf("add: %+v %v", added, err)
	}
	promoted, err := service.ChangeInstanceIP(ctx, created.InstanceID, "primary", secondID)
	if err != nil || promoted.State != "succeeded" {
		t.Fatalf("primary: %+v %v", promoted, err)
	}
	saved, _ := db.Instance(ctx, created.InstanceID)
	eth1 := saved.Network["eth1"].(map[string]any)
	if eth1["ip"] != second["ip"] {
		t.Fatalf("primary not updated: %#v", eth1)
	}
	removed, err := service.ChangeInstanceIP(ctx, created.InstanceID, "remove", first["id"].(string))
	if err != nil || removed.State != "succeeded" {
		t.Fatalf("remove: %+v %v", removed, err)
	}
	fake.mode = "unknown"
	pending, err := service.ChangeInstanceIP(ctx, created.InstanceID, "add", first["id"].(string))
	if err != nil || pending.State != "unknown" {
		t.Fatalf("unknown: %+v %v", pending, err)
	}
	reserved, _ = db.Resource(ctx, "public-ips", first["id"].(string))
	if reserved["pendingTask"] != pending.ID {
		t.Fatalf("unknown did not hold reservation: %#v", reserved)
	}
	if _, err := service.ChangeInstanceIP(ctx, created.InstanceID, "add", first["id"].(string)); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("ambiguous address change allowed a second request: %v", err)
	}
}

func TestConcurrentCreateIPReservation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/network.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, &networkNode{})
	row, err := service.SaveResource(ctx, "public-ips", "", map[string]any{
		"ip": "192.0.2.20", "netmask": "255.255.255.0", "gateway": "192.0.2.1",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://localhost", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	tasks := make(chan master.Task, 2)
	errorsFound := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			task, err := service.Create(ctx, master.Instance{Name: fmt.Sprintf("vm%d", i), NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10, Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.20"}}}, "password-123", "panel-password")
			if err != nil {
				errorsFound <- err
			} else {
				tasks <- task
			}
		}(i)
	}
	wg.Wait()
	if len(tasks) != 1 || len(errorsFound) != 1 {
		t.Fatalf("expected one success and one conflict, got %d successes and %d errors", len(tasks), len(errorsFound))
	}
	task := <-tasks
	if err := service.Callback(ctx, task.ID, "create", false); err != nil {
		t.Fatal(err)
	}
	released, _ := db.Resource(ctx, "public-ips", row["id"].(string))
	if released["pendingTask"] != nil || released["used"] == true {
		t.Fatalf("failed create did not release address: %#v", released)
	}
	_, err = service.Create(ctx, master.Instance{Name: "replacement", NodeID: node.ID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10, Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.20"}}}, "password-123", "panel-password")
	if err != nil {
		t.Fatalf("reuse after failure: %v", err)
	}
}
