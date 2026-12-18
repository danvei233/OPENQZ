package master_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"openqz/internal/master"
	"openqz/internal/store"
)

type expiryNode struct {
	mu              sync.Mutex
	state           string
	networkDisabled bool
	actions         []string
	failAction      string
}

func (n *expiryNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.actions = append(n.actions, op.Action)
	if n.failAction == op.Action {
		n.failAction = ""
		return master.NodeResult{}, errors.New("simulated node failure")
	}
	switch op.Action {
	case "create":
		n.state = "running"
		return master.NodeResult{Pending: true}, nil
	case "state":
		return master.NodeResult{State: n.state}, nil
	case "stop":
		n.state = "stopped"
		return master.NodeResult{State: n.state}, nil
	case "start":
		n.state = "running"
		return master.NodeResult{State: n.state}, nil
	case "disconnect":
		n.networkDisabled = true
		return master.NodeResult{State: n.state}, nil
	case "connect":
		n.networkDisabled = false
		return master.NodeResult{State: n.state}, nil
	default:
		return master.NodeResult{State: n.state}, nil
	}
}

func expiryFixture(t *testing.T, expiresAt time.Time) (context.Context, *master.Service, *expiryNode, master.Instance, *time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/expiry.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	node := &expiryNode{state: "running"}
	service := master.New(db, node)
	service.Now = func() time.Time { return expiresAt }
	qzNode, err := service.AddNode(ctx, master.Node{Name: "expiry-node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	expiry := expiresAt.Add(time.Hour)
	task, err := service.Create(ctx, master.Instance{
		Name: "expiry-vm", NodeID: qzNode.ID, OS: "ubuntu", OSType: "ubuntu",
		CPU: 2, MemoryMB: 2048, DiskGB: 40, ExpiresAt: &expiry,
	}, "system-pass", "panel-pass")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Callback(ctx, task.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	instance, err := service.Get(ctx, master.Principal{Kind: "admin"}, task.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, service, node, instance, &expiry
}

func TestExpiryShutdownAndRenewalRestorePriorRunningState(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, node, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{
		Enabled: true, Action: "shutdown", GracePeriodHours: 72,
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "suspended" || current.ExpiryStatus != "applied" {
		t.Fatalf("expired instance: %#v, %v", current, err)
	}
	assertExpiryActions(t, node, "create", "state", "stop")

	renewed := now.Add(30 * 24 * time.Hour)
	*expiry = renewed
	if err := service.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, instance.ID, expiry); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err = service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "running" || current.ExpiryStatus != "" {
		t.Fatalf("renewed instance: %#v, %v", current, err)
	}
	assertLastExpiryActions(t, node, "start")
}

func TestDeleteAfterExpiryPolicyApplied(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, _, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{Enabled: true, Action: "shutdown"}); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := service.ManageInstance(ctx, instance.ID, master.Operation{Action: "delete"})
	if err != nil || task.State != "succeeded" {
		t.Fatalf("delete task = %+v, error = %v", task, err)
	}
	if _, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("deleted instance lookup: %v", err)
	}
}

func TestExpiryDisconnectAndRenewalRestorePriorNetworkState(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, node, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{
		Enabled: true, Action: "disconnect", GracePeriodHours: 24,
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "suspended" || !current.NetworkDisabled {
		t.Fatalf("disconnected instance: %#v, %v", current, err)
	}
	renewed := now.Add(30 * 24 * time.Hour)
	if err := service.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, instance.ID, &renewed); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err = service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "running" || current.NetworkDisabled || current.ExpiryStatus != "" {
		t.Fatalf("restored instance: %#v, %v", current, err)
	}
	assertLastExpiryActions(t, node, "connect")
}

func TestExpiryNodeRuleOverridesGlobalAndLateRenewalKeepsInstanceSuspended(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, node, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{
		Enabled: false, Action: "shutdown", GracePeriodHours: 72,
		Rules: []master.ExpiryRule{{NodeID: instance.NodeID, Enabled: true, Action: "disconnect", GracePeriodHours: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "suspended" || current.ExpiryAction != "disconnect" {
		t.Fatalf("node override was not applied: %#v, %v", current, err)
	}

	late := now.Add(3 * time.Hour)
	service.Now = func() time.Time { return late }
	renewed := late.Add(30 * 24 * time.Hour)
	if err := service.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, instance.ID, &renewed); err != nil {
		t.Fatal(err)
	}
	current, err = service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "suspended" || !current.NetworkDisabled || current.ExpiryStatus != "applied" {
		t.Fatalf("late renewal should keep the instance suspended: %#v, %v", current, err)
	}
	assertExpiryActions(t, node, "create", "state", "disconnect")
	if err := service.ReleaseExpiry(ctx, master.Principal{Kind: "admin"}, instance.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err = service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "running" || current.NetworkDisabled || !current.ExpiresAt.Equal(renewed) {
		t.Fatalf("manual restoration should retain renewal: %#v, %v", current, err)
	}
}

func TestExpirySettingsRejectInvalidActionsAndDuplicateNodeRules(t *testing.T) {
	ctx, service, _, instance, _ := expiryFixture(t, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	for _, settings := range []master.ExpirySettings{
		{Enabled: true, Action: "shutdown", StopAfterDays: -1},
		{Enabled: true, Action: "shutdown", DeleteAfterDays: -1},
		{Enabled: true, Action: "disconnect", StopAfterDays: 7, DeleteAfterDays: 7},
		{Enabled: true, Action: "disconnect", DeleteAfterDays: 3651},
		{Action: "shutdown", Rules: []master.ExpiryRule{{NodeID: instance.NodeID, Enabled: true, Action: "shutdown", StopAfterDays: 7, DeleteAfterDays: 6}}},
		{Enabled: true, Action: "delete", GracePeriodHours: 24},
		{Enabled: true, Action: "shutdown", GracePeriodHours: 8761},
		{Enabled: true, Action: "shutdown", GracePeriodHours: 24, Rules: []master.ExpiryRule{
			{NodeID: instance.NodeID, Enabled: true, Action: "shutdown", GracePeriodHours: 1},
			{NodeID: instance.NodeID, Enabled: true, Action: "disconnect", GracePeriodHours: 2},
		}},
	} {
		if err := service.SaveExpirySettings(ctx, settings); err == nil {
			t.Fatalf("invalid settings accepted: %#v", settings)
		}
	}
}

func TestExpiryStagesUseOriginalDeadlineAndRespectGuards(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, svc, node, vm, expiry := expiryFixture(t, now)
	svc.Now = func() time.Time { return now }
	settings := master.ExpirySettings{Action: "shutdown", Rules: []master.ExpiryRule{{
		NodeID: vm.NodeID, Enabled: true, Action: "disconnect", StopAfterDays: 7, DeleteAfterDays: 14,
	}}}
	save := func() {
		t.Helper()
		if err := svc.SaveExpirySettings(ctx, settings); err != nil {
			t.Fatal(err)
		}
	}
	run := func(at time.Time) {
		t.Helper()
		now = at
		if err := svc.ProcessExpiry(ctx); err != nil {
			t.Fatal(err)
		}
	}
	save()
	stop, remove := expiry.AddDate(0, 0, 7), expiry.AddDate(0, 0, 14)
	run(stop.Add(-time.Second))
	svc.ExpiryGuard.ArmOnSave = true
	run(stop)
	assertExpiryActions(t, node, "create")
	svc.ExpiryGuard.ArmOnSave = false
	run(stop)
	save()
	run(remove.Add(-time.Second))
	svc.ExpiryGuard.BlockDelete = true
	run(remove)
	assertExpiryActions(t, node, "create", "state", "disconnect")
	svc.ExpiryGuard.BlockDelete = false
	run(remove)
	run(remove.Add(time.Minute))
	assertExpiryActions(t, node, "create", "state", "disconnect", "delete")
	if _, err := svc.Get(ctx, master.Principal{Kind: "admin"}, vm.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("expected deleted VM, got %v", err)
	}
}

func TestExpiryFirstSaveExcludesBacklog(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, svc, node, vm, expiry := expiryFixture(t, now)
	svc.Now = func() time.Time { return now }
	settings := master.ExpirySettings{Enabled: true, Action: "shutdown"}
	if err := svc.SaveExpirySettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	svc.ExpiryGuard.ArmOnSave = true
	now = expiry.Add(time.Hour)
	if err := svc.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	settings.EffectiveFrom = expiry
	if err := svc.SaveExpirySettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	assertExpiryActions(t, node, "create")
	next := now.Add(time.Hour)
	if err := svc.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, vm.ID, &next); err != nil {
		t.Fatal(err)
	}
	now = next
	if err := svc.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	assertExpiryActions(t, node, "create", "state", "stop")
}

func TestExpiryDeletionCancelled(t *testing.T) {
	for _, scenario := range []string{"overdue", "disabled", "renewed", "late renewal", "cleared", "old policy", "node override"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			ctx, svc, node, vm, expiry := expiryFixture(t, now)
			svc.Now = func() time.Time { return now }
			settings := master.ExpirySettings{Enabled: true, Action: "shutdown", StopAfterDays: 7, DeleteAfterDays: 14, GracePeriodHours: 72}
			if scenario == "overdue" {
				now = expiry.Add(time.Hour)
				forged := expiry.Add(-time.Hour)
				settings.DeleteFrom = &forged
			}
			if scenario == "old policy" {
				settings.StopAfterDays, settings.DeleteAfterDays = 0, 0
			}
			if err := svc.SaveExpirySettings(ctx, settings); err != nil {
				t.Fatal(err)
			}
			now = expiry.AddDate(0, 0, 7)
			if err := svc.ProcessExpiry(ctx); err != nil {
				t.Fatal(err)
			}
			assertExpiryActions(t, node, "create", "state", "stop")
			switch scenario {
			case "disabled", "node override":
				if scenario == "disabled" {
					settings.DeleteAfterDays = 0
				} else {
					settings.Rules = []master.ExpiryRule{{NodeID: vm.NodeID, Action: "shutdown"}}
				}
				if err := svc.SaveExpirySettings(ctx, settings); err != nil {
					t.Fatal(err)
				}
			case "renewed", "late renewal", "cleared":
				if scenario == "late renewal" {
					now = now.AddDate(0, 0, 5)
				}
				next := expiry.AddDate(0, 0, 30)
				date := &next
				if scenario == "cleared" {
					date = nil
				}
				if err := svc.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, vm.ID, date); err != nil {
					t.Fatal(err)
				}
			}
			now = expiry.AddDate(0, 0, 15)
			if err := svc.ProcessExpiry(ctx); err != nil {
				t.Fatal(err)
			}
			if scenario == "renewed" || scenario == "cleared" {
				assertExpiryActions(t, node, "create", "state", "stop", "start")
			} else {
				assertExpiryActions(t, node, "create", "state", "stop")
			}
		})
	}
}

func TestExpiryDoesNotChangePreviouslyStoppedInstance(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, node, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	node.mu.Lock()
	node.state = "stopped"
	node.mu.Unlock()
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{Enabled: true, Action: "shutdown", GracePeriodHours: 72}); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	renewed := now.Add(time.Hour)
	if err := service.SetInstanceExpiry(ctx, master.Principal{Kind: "admin"}, instance.ID, &renewed); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || current.State != "stopped" {
		t.Fatalf("previously stopped instance changed after renewal: %#v, %v", current, err)
	}
	assertLastExpiryActions(t, node, "state")
}

func TestExpiryRetriesNodeActionFailureWithoutLosingSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ctx, service, node, instance, expiry := expiryFixture(t, now)
	now = expiry.Add(time.Minute)
	service.Now = func() time.Time { return now }
	if err := service.SaveExpirySettings(ctx, master.ExpirySettings{Enabled: true, Action: "shutdown", GracePeriodHours: 72}); err != nil {
		t.Fatal(err)
	}
	node.mu.Lock()
	node.failAction = "stop"
	node.mu.Unlock()
	if err := service.ProcessExpiry(ctx); err == nil {
		t.Fatal("failed QZ action should be surfaced")
	}
	pending, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || pending.ExpiryStatus != "applying" || pending.State != "running" || pending.ExpiryPreviousState != "running" {
		t.Fatalf("failed expiry action lost its recovery data: %#v, %v", pending, err)
	}
	if err := service.ProcessExpiry(ctx); err != nil {
		t.Fatal(err)
	}
	applied, err := service.Get(ctx, master.Principal{Kind: "admin"}, instance.ID)
	if err != nil || applied.ExpiryStatus != "applied" || applied.State != "suspended" {
		t.Fatalf("expiry retry did not complete: %#v, %v", applied, err)
	}
	assertLastExpiryActions(t, node, "stop")
}

func assertExpiryActions(t *testing.T, node *expiryNode, want ...string) {
	t.Helper()
	node.mu.Lock()
	defer node.mu.Unlock()
	if len(node.actions) != len(want) {
		t.Fatalf("node actions = %v, want %v", node.actions, want)
	}
	for i := range want {
		if node.actions[i] != want[i] {
			t.Fatalf("node actions = %v, want %v", node.actions, want)
		}
	}
}

func assertLastExpiryActions(t *testing.T, node *expiryNode, want ...string) {
	t.Helper()
	node.mu.Lock()
	defer node.mu.Unlock()
	if len(node.actions) < len(want) {
		t.Fatalf("node actions = %v, want suffix %v", node.actions, want)
	}
	got := node.actions[len(node.actions)-len(want):]
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("node actions = %v, want suffix %v", node.actions, want)
		}
	}
}
