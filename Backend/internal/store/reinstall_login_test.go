package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/managednode"
	"openqz/internal/master"
)

// Exercise the real durable task queue; only the VM and router are simulated.
type loginHub struct {
	*hostcontrol.Hub
	port string
}

func (h *loginHub) Query(_ context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if host != 1 || op.InstanceID != 2057 || op.Action != "nat.list" {
		return hostwire.Outcome{}, errors.New("unexpected host query")
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage("[" + loginReceipt(h.port) + "]")}, nil
}

func loginReceipt(port string) string {
	return fmt.Sprintf(`{"id":501,"state":"normal","rule":{"wan_port":"22001","lan_addr":"192.168.9.2","lan_port":%q}}`, port)
}

type loginNode struct{ *managednode.Client }

type loginPreflightError struct{}

func (loginPreflightError) Error() string         { return "系统盘容量不足" }
func (loginPreflightError) MutationStarted() bool { return false }
func (loginPreflightError) Rejected() bool        { return true }

func (loginNode) ExecuteManagedProvision(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	if op.OS == "debian.vhdx" {
		return master.NodeResult{}, loginPreflightError{}
	}
	return master.NodeResult{State: "running"}, nil
}

func TestManagedReinstallRetargetsOnlySystemLogin(t *testing.T) {
	ctx := t.Context()
	repo, err := Open("sqlite", t.TempDir()+"/login.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	hosts, err := repo.HostControl()
	if err != nil {
		t.Fatal(err)
	}
	service, err := hostcontrol.New(hosts, make([]byte, 32), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	hub := &loginHub{Hub: hostcontrol.NewHub(service, hosts), port: "3389"}
	now := time.Now().UTC()
	restart := func() *master.Service {
		s := master.New(repo, loginNode{&managednode.Client{Hub: hub}})
		s.Now = func() time.Time { return now }
		return s
	}
	svc := restart()
	node, err := svc.AddNode(ctx, master.Node{Name: "node", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	vm := instanceRow{ID: "2057", Name: "login", State: "running", OS: "win.vhdx", OSType: "windows", NodeID: node.ID,
		ControllerHostID: 1, ControllerInstanceID: 2057, NetworkJSON: `{"is_nat":true,"eth1":{"ip":"192.168.9.2"}}`}
	if err := repo.db.Create(&managedHost{ID: 1, Epoch: 1, Name: "host"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Create(&vm).Error; err != nil {
		t.Fatal(err)
	}
	add := func(id, external, dest, proto string, system bool) {
		t.Helper()
		raw, err := json.Marshal(master.NetworkRule{Kind: "port", Name: "远程桌面", LegacySystem: system, Protocol: proto,
			SourcePort: external, DestinationPort: dest, DestinationIP: "192.168.9.2", LegacyPublicAddress: "nat.example"})
		if err != nil {
			t.Fatal(err)
		}
		row := networkRuleRow{ID: id, NodeID: node.ID, InstanceID: vm.ID, State: "ready", Kind: "port", ClaimKey: external, RuleJSON: string(raw)}
		if err := repo.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	add("501", "22001", "3389", "ALL", true)
	add("502", "22002", "3389", "ALL", false)
	add("503", "22003", "8080", "TCP", true)
	add("504", "22004", "22", "UDP", true)
	admin := master.Principal{Kind: "admin"}
	reinstall := func(os string) (master.Task, error) {
		return svc.Act(ctx, admin, vm.ID, master.Operation{Action: "reinstall", OS: os + ".vhdx", OSType: os, Password: "test-password"})
	}
	tick := func() {
		t.Helper()
		now = now.Add(time.Minute)
		if err := restart().ReconcileManagedProvisions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check := func(task master.Task, state, os, port, name string) {
		t.Helper()
		got, err := repo.Task(ctx, task.ID)
		if err != nil || got.State != state {
			t.Fatalf("task: %s %s, %v", got.State, got.Message, err)
		}
		i, err := repo.Instance(ctx, vm.ID)
		if err != nil || i.OSType != os || (state == "pending") != (i.BusyTask == task.ID) {
			t.Fatalf("instance: %s, %s, %v", i.OSType, i.State, err)
		}
		result, err := svc.InstanceNetworkRules(ctx, admin, vm.ID)
		if err != nil {
			t.Fatal(err)
		}
		rows := result["rules"].([]master.InstanceNetworkRule)
		if len(rows) != 4 || rows[0].ID != "501" || rows[0].Rule.DestinationPort != port || rows[0].Rule.Name != name ||
			rows[1].Rule.DestinationPort != "3389" || rows[2].Rule.DestinationPort != "8080" || rows[3].Rule.DestinationPort != "22" {
			t.Fatalf("rules: %+v", rows)
		}
		details, err := svc.PortalConsole(ctx, i)
		if err != nil || details.RemoteAddress != "nat.example:22001" {
			t.Fatalf("remote: %q, %v", details.RemoteAddress, err)
		}
	}
	preflight, err := reinstall("debian")
	if err != nil {
		t.Fatal(err)
	}
	tick()
	check(preflight, "failed", "windows", "3389", "远程桌面")
	if before, err := repo.Instance(ctx, vm.ID); err != nil || before.State != "running" {
		t.Errorf("rejected preflight changed instance state: %s, %v", before.State, err)
	}
	hub.port = "4444"
	if _, err := reinstall("ubuntu"); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("expected misdirected port rejection before reinstall, got %v", err)
	}
	hub.port = "3389"
	for _, step := range []struct{ os, target, name, failure string }{
		{"ubuntu", "22", "ssh", ""},
		{"windows", "3389", "远程桌面", ""},
		{"ubuntu", "22", "ssh", "router rejected"},
	} {
		task, err := reinstall(step.os)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Callback(ctx, task.ID, "reinstall", true); !errors.Is(err, master.ErrConflict) {
			t.Fatal("legacy callback completed managed reinstall")
		}
		tick()
		tick()
		queue, err := hosts.ReadyTasks(ctx, []int64{1}, 10)
		if err != nil || len(queue) != 1 || queue[0].Action != "nat.update" {
			t.Fatalf("queue: %v, %v", queue, err)
		}
		var p map[string]int
		if err := json.Unmarshal(queue[0].Operation.Params, &p); err != nil || len(p) != 2 || p["id"] != 501 || fmt.Sprint(p["internalPort"]) != step.target {
			t.Fatalf("unexpected NAT update: %v, %v", p, err)
		}
		oldOS, oldName := "windows", "远程桌面"
		if hub.port == "22" {
			oldOS, oldName = "ubuntu", "ssh"
		}
		check(task, "pending", oldOS, hub.port, oldName)
		out := hostwire.Outcome{State: "succeeded", Result: json.RawMessage(loginReceipt(step.target))}
		if step.failure != "" {
			out = hostwire.Outcome{State: "failed", Error: step.failure}
		} else {
			oldPort := hub.port
			hub.port = step.target
			tick()
			check(task, "pending", oldOS, oldPort, oldName)
		}
		if err := hosts.FinishTask(ctx, queue[0].ID, out, now); err != nil {
			t.Fatal(err)
		}
		tick()
		if step.failure != "" {
			check(task, "failed", oldOS, hub.port, oldName)
		} else {
			check(task, "succeeded", step.os, step.target, step.name)
		}
	}
	add("505", "22005", "3389", "TCP", true)
	if _, err := reinstall("debian"); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("accepted ambiguous system login: %v", err)
	}
}
