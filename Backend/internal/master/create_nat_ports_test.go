package master_test

import (
	"context"
	"errors"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

type natProvisionNode struct {
	nodeStub
	dispatched []master.NetworkRule
}

func (n *natProvisionNode) ApplyNetworkRule(_ context.Context, node master.Node, _ master.Instance, rule master.NetworkRule, add bool) error {
	if rule.LegacySystem && node.Options["forward_url"] != "" {
		return errors.New("port request dispatched to the forwarding alias")
	}
	if add {
		n.dispatched = append(n.dispatched, rule)
	}
	return nil
}

func TestNewNATInstancesSetUpLegacyRemotePortsAfterSuccessfulCreate(t *testing.T) {
	ctx := context.Background()
	repo, err := store.Open("sqlite", t.TempDir()+"/nat.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	client := &natProvisionNode{}
	svc := master.New(repo, client)
	resource := func(kind string, data map[string]any) string {
		t.Helper()
		row, err := svc.SaveResource(ctx, kind, "", data, true)
		if err != nil {
			t.Fatal(err)
		}
		return row["id"].(string)
	}
	pool := resource("ip-pools", map[string]any{"name": "IP pool"})
	node, err := svc.AddNode(ctx, master.Node{
		Type: "kvm", Name: "KVM", URL: "http://node.example:8000", APIKey: "mock-key",
		Options: map[string]any{"ip_pool_id": pool, "min_port": 30000, "max_port": 30006, "no_port": "30000", "forward_url": "nat.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resource("private-ips", map[string]any{"poolId": pool, "ip": "10.0.0.1", "netmask": "255.255.255.0"})
	resource("nat-ips", map[string]any{"ip": "192.168.9.2", "netmask": "255.255.255.0", "gateway": "192.168.9.1"})
	create := func(name string) master.Task {
		t.Helper()
		task, err := svc.CreateWithNetworkAllocation(ctx, master.Instance{
			NodeID: node.ID, Name: name, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, PortLimit: 1,
		}, "system-password", "panel-password", master.NetworkAllocation{Mode: "nat"})
		if err != nil || task.State != "pending" {
			t.Fatalf("create %q: state=%q err=%v", name, task.State, err)
		}
		return task
	}
	failed := create("reject")
	if err := svc.Callback(ctx, failed.ID, "create", false); err != nil || len(client.dispatched) != 0 {
		t.Fatalf("failed create sent mappings: %#v, err=%v", client.dispatched, err)
	}
	task := create("success")
	if len(client.dispatched) != 0 {
		t.Fatal("port changes before create confirmation")
	}
	for range 2 {
		if err := svc.Callback(ctx, task.ID, "create", true); err != nil {
			t.Fatal(err)
		}
	}
	if len(client.dispatched) != 2 {
		t.Fatalf("expected one SSH and one RDP mapping, got %#v", client.dispatched)
	}
	rules, err := repo.NetworkRules(ctx, task.InstanceID)
	if err != nil || len(rules) != 2 {
		t.Fatalf("persisted mappings: %v, err=%v", rules, err)
	}
	mappings := map[string]string{}
	for _, rule := range rules {
		if rule.State != "ready" || !rule.Rule.LegacySystem || rule.Rule.LegacyPublicAddress != "nat.example" ||
			rule.Rule.DestinationIP != "192.168.9.2" || rule.Rule.SourcePort == "30000" {
			t.Fatalf("invalid system mapping: %+v", rule)
		}
		mappings[rule.Rule.DestinationPort] = rule.Rule.SourcePort
	}
	if mappings["22"] == "" || mappings["3389"] == "" || mappings["22"] == mappings["3389"] {
		t.Fatalf("mapping assignments: %v", mappings)
	}
	admin := master.Principal{Kind: "admin"}
	result, err := svc.AddInstanceNetworkRule(ctx, admin, task.InstanceID, master.NetworkRule{Kind: "port", Name: "application", DestinationPort: "8080"})
	if err != nil || result.State != "succeeded" {
		t.Fatalf("system ports consumed customer quota: %s %v", result.State, err)
	}
}
