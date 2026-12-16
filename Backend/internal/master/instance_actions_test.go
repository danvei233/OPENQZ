package master_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

type administrativeNode struct{}

func (administrativeNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "create", "recreate":
		return master.NodeResult{Pending: true}, nil
	case "lock":
		return master.NodeResult{State: "locked"}, nil
	case "unlock":
		return master.NodeResult{State: "running"}, nil
	case "poweroff":
		return master.NodeResult{State: "stopped"}, nil
	default:
		return master.NodeResult{}, nil
	}
}

func TestAdministrativeActionsAndRecreateCallback(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/instances.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := master.New(db, administrativeNode{})
	node, err := svc.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := svc.Create(ctx, master.Instance{Name: "vm-one", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	if _, err = svc.Act(ctx, master.Principal{Kind: "instance", ID: job.InstanceID}, job.InstanceID, master.Operation{Action: "lock"}); !errors.Is(err, master.ErrForbidden) {
		t.Fatalf("portal lock: %v", err)
	}
	if _, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "lock"}); err != nil {
		t.Fatal(err)
	}
	if task, err := svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "lock"}); err != nil || task.State != "succeeded" {
		t.Fatalf("repeat lock: %+v %v", task, err)
	}
	instance, err := svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "locked" {
		t.Fatalf("lock: %+v %v", instance, err)
	}
	if _, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "start"}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("start locked: %v", err)
	} else if !strings.Contains(err.Error(), "已锁定") {
		t.Fatalf("missing state detail: %v", err)
	}
	if _, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "unlock"}); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "running" {
		t.Fatalf("unlock: %+v %v", instance, err)
	}
	if task, err := svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "unlock"}); err != nil || task.State != "succeeded" {
		t.Fatalf("repeat unlock: %+v %v", task, err)
	}
	recreate, err := svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "recreate", Password: "new-password"})
	if err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "recreating" {
		t.Fatalf("recreate: %+v %v", instance, err)
	}
	if _, err := svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "start"}); !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), recreate.ID) || !strings.Contains(err.Error(), "重建") {
		t.Fatalf("busy task detail: %v", err)
	}
	if err = svc.Callback(ctx, recreate.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "running" {
		t.Fatalf("callback: %+v %v", instance, err)
	}
	if err = svc.Callback(ctx, recreate.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "poweroff"}); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "stopped" {
		t.Fatalf("poweroff: %+v %v", instance, err)
	}
	recreate, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "recreate", Password: "new-password"})
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Callback(ctx, recreate.ID, "create", false); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.State != "failed" {
		t.Fatalf("failed recreate: %+v %v", instance, err)
	}
	if _, err = svc.Act(ctx, admin, job.InstanceID, master.Operation{Action: "recreate", Password: "new-password"}); err != nil {
		t.Fatalf("retry failed recreate: %v", err)
	}
}
