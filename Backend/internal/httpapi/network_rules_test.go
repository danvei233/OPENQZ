package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"openqz/domain"
	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

type networkRuleNode struct {
	networkNode
	mu         sync.Mutex
	calls      []string
	steps      []string
	locations  []string
	forwarding []string
}

type networkTimeout struct{}

type portTaken struct{}

func (portTaken) Error() string  { return domain.ErrPortOccupied.Error() }
func (portTaken) Unwrap() error  { return domain.ErrPortOccupied }
func (portTaken) Rejected() bool { return true }

func (networkTimeout) Error() string          { return "timeout fixture-private-response" }
func (networkTimeout) NodeDiagnostic() string { return "请求超时" }

func (n *networkRuleNode) ApplyNetworkRule(_ context.Context, node master.Node, _ master.Instance, rule master.NetworkRule, add bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, fmt.Sprintf("%s/%t", rule.Kind, add))
	n.locations = append(n.locations, fmt.Sprintf("%s/%t/%s", node.URL, add, rule.SourcePort))
	n.forwarding = append(n.forwarding, fmt.Sprint(node.Options["forward_url"]))
	mode := n.mode
	if len(n.steps) > 0 {
		mode, n.steps = n.steps[0], n.steps[1:]
	}
	if mode == "reject" {
		return nodeRejected{}
	}
	if mode == "occupied" {
		return portTaken{}
	}
	if mode == "unknown" {
		return networkTimeout{}
	}
	return nil
}

func (*networkRuleNode) Migrate(context.Context, master.Node, master.Node, master.Instance, master.Operation) (master.NodeResult, error) {
	return master.NodeResult{Pending: true}, nil
}

func (*networkRuleNode) CancelMigration(context.Context, master.Node, master.Node, master.Instance, string) error {
	return nil
}

func ruleFixture(t *testing.T) (*master.Service, *store.Store, *networkRuleNode, master.Node) {
	t.Helper()
	db, err := store.Open("sqlite", t.TempDir()+"/rules.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	nodeClient := &networkRuleNode{}
	service := master.New(db, nodeClient)
	node, err := service.AddNode(context.Background(), master.Node{Name: "node", Type: "hyperv", URL: "http://localhost:8000", APIKey: "test", Options: map[string]any{"forward_url": "http://forward.local:8000"}})
	if err != nil {
		t.Fatal(err)
	}
	return service, db, nodeClient, node
}

func createRuleInstance(t *testing.T, service *master.Service, nodeID string, index int) string {
	t.Helper()
	created, err := service.Create(context.Background(), master.Instance{
		Name: fmt.Sprintf("vm%d", index), NodeID: nodeID, OS: "noble", OSType: "ubuntu", CPU: 1, MemoryMB: 512, DiskGB: 10,
		PortLimit: 2, DomainLimit: 1, FirewallEnabled: true,
		Network: map[string]any{"eth1": map[string]any{"ip": fmt.Sprintf("192.0.2.%d", index), "netmask": "255.255.255.0", "gateway": "192.0.2.1"}},
	}, "password-123", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(context.Background(), created.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	return created.InstanceID
}

func TestNetworkRulesOwnershipQuotaAndConflicts(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	first := createRuleInstance(t, service, node.ID, 10)
	second := createRuleInstance(t, service, node.ID, 11)
	admin := master.Principal{Kind: "admin"}
	rule := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	if _, err := service.AddInstanceNetworkRule(ctx, master.Principal{Kind: "instance", ID: second}, first, rule); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("cross-instance write: %v", err)
	}
	added, err := service.AddInstanceNetworkRule(ctx, admin, first, rule)
	if err != nil || added.State != "succeeded" {
		t.Fatalf("add port: %+v %v", added, err)
	}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, second, rule); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("shared public endpoint port collision: %v", err)
	}
	rule.SourcePort = "10081"
	if _, err := service.AddInstanceNetworkRule(ctx, admin, first, rule); err != nil {
		t.Fatal(err)
	}
	rule.SourcePort = "10082"
	if _, err := service.AddInstanceNetworkRule(ctx, admin, first, rule); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("quota: %v", err)
	}
	current, err := db.Instance(ctx, first)
	if err != nil || current.BusyTask != "" {
		t.Fatalf("quota failure retained busy: %+v %v", current, err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("invalid requests reached node: %v", fake.calls)
	}
	one := 1
	if _, err := service.ManageInstance(ctx, first, master.Operation{Action: "update", CPU: 1, MemoryMB: 512, DiskGB: 10, PortLimit: &one}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("quota reduction below assigned rules: %v", err)
	}
	domain := master.NetworkRule{Kind: "domain", Domain: "Example.com"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, first, domain); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, second, domain); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("shared domain collision: %v", err)
	}
}

func TestUnknownNetworkRulePreservesReservationWithoutManualResolution(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	instance := createRuleInstance(t, service, node.ID, 12)
	admin := master.Principal{Kind: "admin"}
	rule := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	fake.mode = "unknown"
	task, err := service.AddInstanceNetworkRule(ctx, admin, instance, rule)
	if err != nil || task.State != "unknown" {
		t.Fatalf("uncertain addition: %+v %v", task, err)
	}
	if !strings.Contains(task.Message, "请求超时") || strings.Contains(task.Message, "fixture-private-response") {
		t.Fatalf("operation diagnostic absent or sensitive data leaked: %q", task.Message)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	if len(rules) != 1 || rules[0].State != "adding" || rules[0].TaskID != task.ID {
		t.Fatalf("uncertain addition lost reservation: %+v", rules)
	}
	if err := service.Bootstrap(ctx, "root", "sample-root-password"); err != nil {
		t.Fatal(err)
	}
	token, err := service.LoginAdmin(ctx, "root", "sample-root-password")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/instances/"+instance+"/tasks/"+task.ID+"/resolve", strings.NewReader(`{"success":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	out := httptest.NewRecorder()
	httpapi.New(service, httpapi.Config{}).ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("removed resolution endpoint returned %d: %s", out.Code, out.Body)
	}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, rule); !errors.Is(err, master.ErrConflict) || len(fake.calls) != 1 {
		t.Fatalf("ambiguous operation sent a second request: %v, %v", fake.calls, err)
	}
}

func TestNetworkRuleRejectedDispatchReleasesReservation(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	instance := createRuleInstance(t, service, node.ID, 13)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	fake.mode = "reject"
	task, err := service.AddInstanceNetworkRule(ctx, admin, instance, definition)
	if err != nil || task.State != "failed" {
		t.Fatalf("definitive rejection: %+v %v", task, err)
	}
	fake.mode = ""
	task, err = service.AddInstanceNetworkRule(ctx, admin, instance, definition)
	if err != nil || task.State != "succeeded" {
		t.Fatalf("port reuse after definitive rejection: %+v %v", task, err)
	}
	rules, err := db.NetworkRules(ctx, instance)
	if err != nil || len(rules) != 1 || rules[0].State != "ready" {
		t.Fatalf("successful retry rule: %+v %v", rules, err)
	}
	fake.mode = "reject"
	task, err = service.RemoveInstanceNetworkRule(ctx, admin, instance, rules[0].ID)
	if err != nil || task.State != "failed" {
		t.Fatalf("rejected removal: %+v %v", task, err)
	}
	rule, err := db.NetworkRule(ctx, instance, rules[0].ID)
	if err != nil || rule.State != "ready" {
		t.Fatalf("rejected removal lost rule: %+v %v", rule, err)
	}
}

func TestKVMCustomPortsUseVMEndpointAndReserveSharedAllocator(t *testing.T) {
	ctx := context.Background()
	service, _, client, _ := ruleFixture(t)
	createNode := func(name string) master.Node {
		t.Helper()
		node, err := service.AddNode(ctx, master.Node{Name: name, Type: "kvm", URL: "http://" + name + ".local:8000", APIKey: "fixture", Options: map[string]any{"forward_url": "nat.local"}})
		if err != nil {
			t.Fatal(err)
		}
		return node
	}
	firstNode, secondNode := createNode("kvm1"), createNode("kvm2")
	first := createRuleInstance(t, service, firstNode.ID, 15)
	second := createRuleInstance(t, service, secondNode.ID, 16)
	admin := master.Principal{Kind: "admin"}
	definition := master.NetworkRule{Kind: "port", SourcePort: "10080", DestinationPort: "80"}
	task, err := service.AddInstanceNetworkRule(ctx, admin, first, definition)
	if err != nil || task.State != "succeeded" {
		t.Fatalf("custom port: %+v, %v", task, err)
	}
	if len(client.forwarding) != 1 || client.forwarding[0] != "" || !strings.HasPrefix(client.locations[0], firstNode.URL+"/") {
		t.Fatalf("custom port was not sent directly to the VM node: %v %v", client.locations, client.forwarding)
	}
	if _, err = service.AddInstanceNetworkRule(ctx, admin, second, definition); !errors.Is(err, master.ErrConflict) || len(client.locations) != 1 {
		t.Fatalf("shared allocator did not preserve actual public port uniqueness: %v, %v", err, client.locations)
	}
	candidates, err := service.AvailableInstancePorts(ctx, admin, second, "10080", 2)
	if err != nil || len(candidates) != 0 {
		t.Fatalf("allocator advertised reserved port: %v, %v", candidates, err)
	}
}

func TestAutoPortRetriesLateOccupancyOnly(t *testing.T) {
	ctx := context.Background()
	s, db, n, node := ruleFixture(t)
	id := createRuleInstance(t, s, node.ID, 35)
	n.steps = []string{"occupied", "success", "unknown"}
	admin := master.Principal{Kind: "admin"}
	r := master.NetworkRule{Kind: "port", DestinationPort: "443"}
	task, err := s.AddInstanceNetworkRule(ctx, admin, id, r)
	if err != nil || task.State != "succeeded" || len(n.calls) != 2 {
		t.Fatalf("%v %v %v", task, err, n.calls)
	}
	rules, err := db.NetworkRules(ctx, id)
	if err != nil || len(rules) != 1 || rules[0].Rule.SourcePort != "10001" {
		t.Fatalf("%v %v", rules, err)
	}
	task, err = s.AddInstanceNetworkRule(ctx, admin, id, r)
	if err != nil || task.State != "unknown" || len(n.calls) != 3 {
		t.Fatalf("ambiguous result retried: %v %v %v", task, err, n.calls)
	}
}

func TestPortPoolChangePreservesExistingRulesAndRollsBackOnConflict(t *testing.T) {
	ctx := context.Background()
	s, db, _, a := ruleFixture(t)
	b, err := s.AddNode(ctx, master.Node{Name: "other", Type: "kvm", URL: "http://other.local:8800", APIKey: "fixture", Options: map[string]any{"forward_url": "second.local", "port_pool": "same"}})
	if err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	one, two := createRuleInstance(t, s, a.ID, 26), createRuleInstance(t, s, b.ID, 27)
	for _, id := range []string{one, two} {
		if _, err := s.AddInstanceNetworkRule(ctx, admin, id, master.NetworkRule{Kind: "port", SourcePort: "10000", DestinationPort: "80"}); err != nil {
			t.Fatal(err)
		}
	}
	a.Options["port_pool"] = "SAME"
	if _, err := s.UpdateNode(ctx, a); !errors.Is(err, domain.ErrPortOccupied) {
		t.Fatalf("conflicting pool change: %v", err)
	}
	stored, err := db.Node(ctx, a.ID)
	if err != nil || stored.Options["port_pool"] != nil {
		t.Fatal("failed pool change persisted")
	}
	rules, err := db.NetworkRules(ctx, two)
	if err != nil || len(rules) != 1 {
		t.Fatal(err)
	}
	if _, err = s.RemoveInstanceNetworkRule(ctx, admin, two, rules[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateNode(ctx, a); err != nil {
		t.Fatal(err)
	}
	free, err := s.AvailableInstancePorts(ctx, admin, two, "", 1)
	if err != nil || len(free) != 1 || free[0] != "10001" {
		t.Fatalf("free after pool change=%v, err=%v", free, err)
	}
}

func TestConcurrentPortClaimAcrossHyperVAndKVM(t *testing.T) {
	ctx := context.Background()
	s, db, client, hv := ruleFixture(t)
	kvm, err := s.AddNode(ctx, master.Node{Name: "pve", Type: "kvm", URL: "http://pve.local:8030", APIKey: "fixture", Options: map[string]any{"forward_url": "https://FORWARD.local.:9000"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{createRuleInstance(t, s, hv.ID, 22), createRuleInstance(t, s, kvm.ID, 23)}
	admin := master.Principal{Kind: "admin"}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = s.AddInstanceNetworkRule(ctx, admin, id, master.NetworkRule{Kind: "port", SourcePort: "10000", DestinationPort: "80", Protocol: []string{"TCP", "UDP"}[i]})
		}()
	}
	close(start)
	wg.Wait()
	win := 0
	if errs[0] != nil {
		win = 1
	}
	if errs[win] != nil || !errors.Is(errs[1-win], domain.ErrPortOccupied) || len(client.calls) != 1 {
		t.Fatalf("results %v; dispatch %v", errs, client.calls)
	}
	free, err := s.AvailableInstancePorts(ctx, admin, ids[1-win], "", 1)
	if err != nil || len(free) != 1 || free[0] != "10001" {
		t.Fatalf("free=%v err=%v", free, err)
	}
	rules, err := db.NetworkRules(ctx, ids[win])
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules=%v err=%v", rules, err)
	}
	if _, err = s.RemoveInstanceNetworkRule(ctx, admin, ids[win], rules[0].ID); err != nil {
		t.Fatal(err)
	}
	free, err = s.AvailableInstancePorts(ctx, admin, ids[1-win], "", 1)
	if err != nil || len(free) != 1 || free[0] != "10000" {
		t.Fatalf("after delete free=%v err=%v", free, err)
	}
}

func TestNetworkRulesConfigurationAndDeleteCleanup(t *testing.T) {
	ctx := context.Background()
	service, db, fake, node := ruleFixture(t)
	instance := createRuleInstance(t, service, node.ID, 13)
	admin := master.Principal{Kind: "admin"}
	rule := master.NetworkRule{Kind: "firewall", Direction: "in", Method: "accept", Protocol: "TCP", Port: "22", IP: "ANY", Priority: "1000"}
	if _, err := service.AddInstanceNetworkRule(ctx, admin, instance, rule); err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := service.ManageInstance(ctx, instance, master.Operation{Action: "update", CPU: 1, MemoryMB: 512, DiskGB: 10, FirewallEnabled: &disabled}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("disable firewall with active ACL: %v", err)
	}
	fake.mode = "reject"
	if _, err := service.ManageInstance(ctx, instance, master.Operation{Action: "delete"}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("delete with rejected cleanup: %v", err)
	}
	current, _ := db.Instance(ctx, instance)
	if current.BusyTask != "" || current.State != "running" {
		t.Fatalf("cleanup failure changed instance: %+v", current)
	}
	fake.mode = ""
	task, err := service.ManageInstance(ctx, instance, master.Operation{Action: "delete"})
	if err != nil || task.State != "succeeded" {
		t.Fatalf("delete with cleanup: %+v %v", task, err)
	}
	if _, err := db.Instance(ctx, instance); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("deleted instance still present: %v", err)
	}
	rules, _ := db.NetworkRules(ctx, instance)
	if len(rules) != 0 {
		t.Fatalf("delete retained rules: %+v", rules)
	}
}
