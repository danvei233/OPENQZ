package master_test

import (
	"context"
	"errors"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

type deletedVMProof struct{}

func (deletedVMProof) Error() string         { return "Unable to find the Virtual Machine." }
func (deletedVMProof) InstanceMissing() bool { return true }

type rejectedDelete struct{}

func (rejectedDelete) Error() string  { return "node rejected deletion" }
func (rejectedDelete) Rejected() bool { return true }

type deleteObservationNode struct {
	nodeStub
	dispatchError    error
	observedState    string
	observationError error
	deleteCalls      int
	observationCalls int
}

func (n *deleteObservationNode) Execute(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "delete":
		n.deleteCalls++
		return master.NodeResult{Pending: true}, n.dispatchError
	case "state":
		n.observationCalls++
		return master.NodeResult{State: n.observedState}, n.observationError
	default:
		return n.nodeStub.Execute(ctx, node, instance, op)
	}
}

func TestDeletionFailureReconcilesOnlyExplicitNodeAbsence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		dispatchError error
		state         string
		probeError    error
		want          string
		removed       bool
	}{
		{name: "failed callback and absent", probeError: deletedVMProof{}, want: "succeeded", removed: true},
		{name: "uncertain dispatch and absent", dispatchError: errors.New("response interrupted"), probeError: deletedVMProof{}, want: "succeeded", removed: true},
		{name: "rejected dispatch and absent", dispatchError: rejectedDelete{}, probeError: deletedVMProof{}, want: "succeeded", removed: true},
		{name: "failed callback and running", state: "running", want: "failed"},
		{name: "failed callback and unavailable probe", probeError: errors.New("HTTP 501 service failed"), want: "failed"},
		{name: "uncertain dispatch and running", dispatchError: errors.New("response interrupted"), state: "running", want: "unknown"},
		{name: "uncertain dispatch and unavailable probe", dispatchError: errors.New("response interrupted"), probeError: errors.New("network timeout"), want: "unknown"},
		{name: "rejected dispatch and running", dispatchError: rejectedDelete{}, state: "running", want: "failed"},
		{name: "failed callback and untyped missing text", probeError: errors.New("Unable to find the Virtual Machine."), want: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo, err := store.Open("sqlite", t.TempDir()+"/deletion.db", make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = repo.Close() })
			client := &deleteObservationNode{dispatchError: tc.dispatchError, observedState: tc.state, observationError: tc.probeError}
			service := master.New(repo, client)
			save := func(kind string, data map[string]any) string {
				t.Helper()
				row, err := service.SaveResource(ctx, kind, "", data, true)
				if err != nil {
					t.Fatal(err)
				}
				return row["id"].(string)
			}
			pool := save("ip-pools", map[string]any{"name": "pool"})
			save("private-ips", map[string]any{"poolId": pool, "ip": "172.26.0.2", "netmask": "255.255.0.0"})
			save("public-ips", map[string]any{"poolId": pool, "ip": "192.0.2.2", "netmask": "255.255.255.0", "gateway": "192.0.2.1"})
			node, err := service.AddNode(ctx, master.Node{Name: "R620", Type: "hyperv", URL: "http://node.example:8000", APIKey: "fixture-key", Options: map[string]any{"ip_pool_id": pool}})
			if err != nil {
				t.Fatal(err)
			}
			create, err := service.CreateWithNetworkAllocation(ctx, master.Instance{Name: "delete-fixture", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 1, MemoryMB: 512}, "system-password", "panel-password", master.NetworkAllocation{Mode: "public"})
			if err != nil {
				t.Fatal(err)
			}
			if err = service.Callback(ctx, create.ID, "create", true); err != nil {
				t.Fatal(err)
			}
			task, err := service.ManageInstance(ctx, create.InstanceID, master.Operation{Action: "delete"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.dispatchError == nil {
				if task.State != "pending" {
					t.Fatalf("before callback: %+v", task)
				}
				if err = service.Callback(ctx, task.ID, "delete", false); err != nil {
					t.Fatal(err)
				}
			}
			task, err = repo.Task(ctx, task.ID)
			if err != nil || task.State != tc.want {
				t.Fatalf("task = %+v, error = %v; want %s", task, err, tc.want)
			}
			if client.deleteCalls != 1 || client.observationCalls != 1 {
				t.Fatalf("commands = %d, probes = %d", client.deleteCalls, client.observationCalls)
			}
			instance, err := repo.Instance(ctx, create.InstanceID)
			candidates, stockErr := service.ProvisioningNetworkCandidates(ctx, node.ID)
			if stockErr != nil {
				t.Fatal(stockErr)
			}
			if tc.removed {
				if !errors.Is(err, master.ErrNotFound) {
					t.Fatalf("deleted instance still present: %+v, %v", instance, err)
				}
				if candidates.PublicAvailable != 1 || candidates.PrivateAvailable != 1 {
					t.Fatalf("claims or stock retained: %+v", candidates)
				}
				for _, kind := range []string{"public-ips", "private-ips"} {
					rows, err := service.Resources(ctx, kind)
					if err != nil || len(rows) != 1 || rows[0]["used"] != false || rows[0]["instanceId"] != "" {
						t.Fatalf("%s stock = %+v, %v", kind, rows, err)
					}
				}
				if err = service.Callback(ctx, task.ID, "delete", false); err != nil {
					t.Fatalf("duplicate failed callback after confirmed deletion: %v", err)
				}
			} else {
				expectedState := "running"
				if tc.want == "unknown" {
					expectedState = "deleting"
				}
				if err != nil || instance.State != expectedState {
					t.Fatalf("retained instance = %+v, %v; want %s", instance, err, expectedState)
				}
				if candidates.PublicAvailable != 0 || candidates.PrivateAvailable != 0 {
					t.Fatalf("released unconfirmed addresses: %+v", candidates)
				}
				if tc.want == "unknown" && instance.BusyTask != task.ID {
					t.Fatalf("uncertain delete lost its lock: %+v", instance)
				}
			}
		})
	}
}
