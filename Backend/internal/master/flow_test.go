package master_test

import (
	"context"
	"errors"
	"openqz/internal/master"
	"openqz/internal/store"
	"testing"
	"time"
)

func TestReinstallLimitResetsAtShanghaiMidnight(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/daily.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := master.New(db, nodeStub{})
	now := time.Date(2026, 12, 8, 15, 59, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	n, err := s.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	limit := 1
	create, err := s.Create(ctx, master.Instance{Name: "daily-1", NodeID: n.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 1024, DiskGB: 10, ReinstallLimit: &limit}, "os-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Callback(ctx, create.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	op := master.Operation{Action: "reinstall", OS: "ubuntu", OSType: "ubuntu", Password: "os-password"}
	job, err := s.Act(ctx, admin, create.InstanceID, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Callback(ctx, job.ID, "reinstall", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Act(ctx, admin, create.InstanceID, op); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("a second request should reach the daily limit: %v", err)
	}
	now = now.Add(time.Minute)
	if _, err := s.Act(ctx, admin, create.InstanceID, op); err != nil {
		t.Fatalf("quota should reset at Shanghai midnight: %v", err)
	}
}

type nodeStub struct{}

func (nodeStub) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "create", "reinstall":
		return master.NodeResult{Pending: true}, nil
	case "stop":
		return master.NodeResult{State: "stopped"}, nil
	default:
		return master.NodeResult{State: "running"}, nil
	}
}

func TestProvisionAndCustomerIsolation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/test.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, nodeStub{})
	image, err := s.SaveResource(ctx, "images", "", map[string]any{"name": "Debian", "fileName": "new", "osType": "debian"}, true)
	if err != nil {
		t.Fatal(err)
	}
	area, err := s.SaveResource(ctx, "areas", "", map[string]any{"name": "area"}, true)
	if err != nil {
		t.Fatal(err)
	}
	line, err := s.SaveResource(ctx, "lines", "", map[string]any{"name": "line", "areaId": area["id"], "imageIds": []any{image["id"]}}, true)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test-key", Options: map[string]any{"line_id": line["id"]}})
	if err != nil {
		t.Fatal(err)
	}
	customer, err := s.AddCustomer(ctx, "alice", "Alice", "sample-password")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddCustomer(ctx, "bob", "Bob", "sample-password")
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.Create(ctx, master.Instance{Name: "vm-one", NodeID: n.ID, OS: "test", OSType: "ubuntu", CPU: 1, MemoryMB: 1024, DiskGB: 20}, "os-password", "panel-password")
	if err != nil || job.State != "pending" {
		t.Fatalf("create: %#v %v", job, err)
	}
	i, err := s.Get(ctx, master.Principal{Kind: "admin"}, job.InstanceID)
	if err != nil || i.State != "provisioning" {
		t.Fatalf("before callback: %#v %v", i, err)
	}
	if err = s.Callback(ctx, job.ID, "reinstall", true); err == nil {
		t.Fatal("wrong action accepted")
	}
	if err = s.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	if err = s.Callback(ctx, job.ID, "create", false); err == nil {
		t.Fatal("conflicting callback accepted")
	}
	if err = s.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	if err = s.Assign(ctx, i.ID, customer.ID); err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginPortal(ctx, "customer", customer.Username, "sample-password")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.Instances(ctx, p)
	if err != nil || len(list) != 1 || list[0].ID != i.ID {
		t.Fatalf("customer list: %#v %v", list, err)
	}
	_, err = s.Get(ctx, master.Principal{Kind: "customer", ID: other.ID}, i.ID)
	if err == nil {
		t.Fatal("customer reached unassigned instance")
	}
	vmToken, err := s.LoginPortal(ctx, "instance", i.Name, "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	vm, err := s.Session(ctx, vmToken)
	if err != nil || vm.Kind != "instance" || vm.ID != i.ID {
		t.Fatalf("single instance session: %#v %v", vm, err)
	}
	stopped, err := s.Act(ctx, vm, i.ID, master.Operation{Action: "stop"})
	if err != nil || stopped.State != "succeeded" {
		t.Fatalf("stop: %#v %v", stopped, err)
	}
	reinstall, err := s.Act(ctx, p, i.ID, master.Operation{Action: "reinstall", OS: "new", OSType: "debian", Password: "os-password"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Callback(ctx, reinstall.ID, "reinstall", true); err != nil {
		t.Fatal(err)
	}
	updated, err := s.Get(ctx, p, i.ID)
	if err != nil || updated.OS != "new" {
		t.Fatalf("after reinstall: %#v %v", updated, err)
	}
}

func TestNodeTypesUseKVMAndHyperVNames(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/types.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, nodeStub{})
	if _, err := s.AddNode(ctx, master.Node{Name: "legacy-label", Type: "pve", URL: "http://127.0.0.1:1234", APIKey: "test-key"}); err == nil {
		t.Fatal("PVE label should not be accepted for the KVM QZ protocol")
	}
	if _, err := s.AddNode(ctx, master.Node{Name: "kvm-node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test-key"}); err != nil {
		t.Fatalf("KVM QZ node rejected: %v", err)
	}
}

func TestExpiredSessionAndInvalidAction(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/test.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := master.New(db, nodeStub{})
	if err = s.Bootstrap(ctx, "admin", "sample-password"); err != nil {
		t.Fatal(err)
	}
	token, err := s.LoginAdmin(ctx, "admin", "sample-password")
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	if _, err = s.Session(ctx, token); err == nil {
		t.Fatal("expired session authenticated")
	}
	if _, err = s.Act(ctx, master.Principal{Kind: "admin"}, "not-real", master.Operation{Action: "destroy"}); err == nil {
		t.Fatal("unexpected action accepted")
	}
}
