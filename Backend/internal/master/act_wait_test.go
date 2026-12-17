package master_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"openqz/internal/master"
	"openqz/internal/store"
)

type slowShutdown struct{ release chan struct{} }

func (n slowShutdown) Execute(ctx context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.Action == "stop" {
		select {
		case <-ctx.Done():
			return master.NodeResult{}, ctx.Err()
		case <-n.release:
			return master.NodeResult{State: "stopped"}, nil
		}
	}
	return master.NodeResult{State: "running"}, nil
}
func TestActWithWaitPreservesPendingTask(t *testing.T) {
	db, e := store.Open("sqlite", filepath.Join(t.TempDir(), "slow.db"), make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	node := slowShutdown{make(chan struct{})}
	s := master.New(db, node)
	ctx := t.Context()
	p := master.Principal{Kind: "admin"}
	n, e := s.AddNode(ctx, master.Node{Type: "kvm", Name: "node", URL: "https://node.example", APIKey: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	create, e := s.Create(ctx, master.Instance{Name: "slow-vm", NodeID: n.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 1024}, "system-password", "panel-password")
	if e != nil {
		t.Fatal(e)
	}
	req, cancel := context.WithTimeout(ctx, time.Second)
	task, e := s.ActWithWait(req, p, create.InstanceID, master.Operation{Action: "stop"}, time.Millisecond)
	cancel()
	close(node.release)
	if e != nil || task.State != "pending" || task.ID == "" {
		t.Fatalf("expected persisted task, got %q %v", task.State, e)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		stored, e := db.Task(ctx, task.ID)
		if e != nil {
			t.Fatal(e)
		}
		if stored.State == "succeeded" {
			return
		}
	}
	t.Fatal("shutdown did not complete after client disconnected")
}
