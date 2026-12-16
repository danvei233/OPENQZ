package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"openqz/internal/master"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestUnknownOperationsExpireWithoutReleasingReservations(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/unknown.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&instanceRow{}, &taskRow{}, &resourceRow{}, &ipClaimRow{}, &networkPlanRow{}, &networkRuleRow{}, &networkRuleClaimRow{}, &networkRuleReapplyRow{}); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	ctx := context.Background()
	now := time.Now().UTC()
	actions := []string{"password", "sync-time", "iso-mount", "boot-order", "ip_add", "ip_remove", "ip_primary", "rule_add", "rule_remove", "rule_reapply"}
	for idx, action := range actions {
		id := strconv.Itoa(idx + 1)
		task := taskRow{ID: id, InstanceID: id, Action: action, State: "unknown", PreviousState: "running", Message: "original interrupted response", CreatedAt: now, UpdatedAt: now}
		instance := instanceRow{ID: id, Name: action, State: "running", BusyTask: id, NetworkJSON: `{"eth1":{"ip":"192.0.2.1"}}`, SystemPassword: "previous-secret", MountedISO: "original.iso", BootMode: "IDE"}
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&instance).Error; err != nil {
			t.Fatal(err)
		}
	}
	held := resourceRow{ID: "20", Kind: "public-ips", Identity: "192.0.2.2", DataJSON: `{"ip":"192.0.2.2","pendingTask":"5"}`}
	claim := ipClaimRow{Address: "192.0.2.2", InstanceID: "5", TaskID: "5"}
	plan := networkPlanRow{ID: "5", PlanJSON: `{"task":{"id":"5"},"network":{"intended":"unchanged"}}`}
	rule := networkRuleRow{ID: "30", InstanceID: "8", State: "adding", TaskID: "8", Kind: "port", ClaimKey: "held-port", RuleJSON: `{"kind":"port","sourcePort":"20000"}`}
	endpoint := networkRuleClaimRow{ClaimKey: "held-port", RuleID: "30"}
	reapply := networkRuleReapplyRow{ID: "10", PlanJSON: `{"phase":"add","targetRule":{"sourcePort":"20001"}}`}
	for _, row := range []any{&held, &claim, &plan, &rule, &endpoint, &reapply} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Historical tasks may outlive their instance lock. Retain a newer owner.
	if err := db.Model(&instanceRow{}).Where("id = ?", "2").Update("busy_task", "99").Error; err != nil {
		t.Fatal(err)
	}
	unsupported := taskRow{ID: "50", InstanceID: "1", Action: "reinstall", State: "unknown", CreatedAt: now.Add(-time.Hour)}
	pending := taskRow{ID: "51", InstanceID: "1", Action: "password", State: "pending", CreatedAt: now.Add(-time.Hour)}
	for _, row := range []any{&unsupported, &pending} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ExpireUnknownOperations(ctx, now.Add(89*time.Second), 20); err != nil {
		t.Fatal(err)
	}
	var task taskRow
	if err := db.First(&task, "id = ?", "1").Error; err != nil || task.State != "unknown" {
		t.Fatalf("early expiry: %+v %v", task, err)
	}
	if err := s.ExpireUnknownOperations(ctx, now.Add(90*time.Second), 20); err != nil {
		t.Fatal(err)
	}
	for idx, action := range actions {
		id := strconv.Itoa(idx + 1)
		var actual taskRow
		var instance instanceRow
		if err := db.First(&actual, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&instance, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		wantLock := "0"
		if id == "2" {
			wantLock = "99"
		}
		if actual.State != "failed" || !strings.Contains(actual.Message, "original interrupted response") || !strings.Contains(actual.Message, "未确认") || instance.BusyTask != wantLock || instance.State != "running" || instance.MountedISO != "original.iso" || instance.BootMode != "IDE" || instance.SystemPassword != "previous-secret" {
			t.Fatalf("%s expiry: %+v %+v", action, actual, instance)
		}
	}
	for _, original := range []any{&held, &claim, &plan, &endpoint, &reapply} {
		copy := reflect.New(reflect.TypeOf(original).Elem()).Interface()
		if err := db.First(copy, original).Error; err != nil {
			t.Fatal(err)
		}
		beforeJSON, _ := json.Marshal(original)
		afterJSON, _ := json.Marshal(copy)
		if !bytes.Equal(beforeJSON, afterJSON) {
			t.Fatalf("reservation changed: %#v %#v", original, copy)
		}
	}
	var savedRule networkRuleRow
	if err := db.First(&savedRule, "id = ?", rule.ID).Error; err != nil {
		t.Fatal(err)
	}
	if savedRule.State != "reapply_failed" || savedRule.TaskID != "8" || savedRule.RuleJSON != rule.RuleJSON {
		t.Fatalf("unconfirmed rule lost recovery identity: %+v", savedRule)
	}
	if err := db.Create(&networkRuleClaimRow{ClaimKey: endpoint.ClaimKey, RuleID: "40"}).Error; err == nil {
		t.Fatal("expired rule released its occupied endpoint")
	}
	if err := db.Create(&ipClaimRow{Address: claim.Address, InstanceID: "40"}).Error; err == nil {
		t.Fatal("expired IP change released its address")
	}
	for _, id := range []string{"50", "51"} {
		var saved taskRow
		if err := db.First(&saved, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if saved.State == "failed" {
			t.Fatalf("out of scope task expired: %+v", saved)
		}
	}
	if err := s.ExpireUnknownOperations(ctx, now.Add(5*time.Minute), 20); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredIPReservationTransferRejectsStaleAndChangedPlans(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ip-retry.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&instanceRow{}, &taskRow{}, &resourceRow{}, &ipClaimRow{}, &networkPlanRow{}, &networkRuleRow{}); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	ctx := context.Background()
	now := time.Now().UTC()
	before := map[string]any{"id": "2", "ip": "192.0.2.2", "netmask": "255.255.255.0"}
	after := map[string]any{"id": "2", "ip": "192.0.2.2", "netmask": "255.255.255.0", "instanceId": "1", "instanceName": "test", "used": true}
	network := map[string]any{"eth1": map[string]any{"ip": "192.0.2.1"}}
	target := map[string]any{"eth1": map[string]any{"ip": "192.0.2.1", "attachip": []any{map[string]any{"ip": "192.0.2.2", "mask": "255.255.255.0"}}}}
	old := master.NetworkPlan{Task: master.Task{ID: "3", InstanceID: "1", Action: "ip_add", State: "unknown", CreatedAt: now, UpdatedAt: now}, Network: target, AddedAddress: "192.0.2.2", Changes: []master.NetworkResourceChange{{ID: "2", Before: before, After: after}}}
	encoded, _ := json.Marshal(old)
	networkJSON, _ := json.Marshal(network)
	for _, row := range []any{
		&instanceRow{ID: "1", NodeID: "7", Name: "test", State: "running", BusyTask: "3", NetworkJSON: string(networkJSON)},
		&taskRow{ID: "3", InstanceID: "1", Action: "ip_add", State: "unknown", CreatedAt: now, UpdatedAt: now, Message: "interrupted"},
		&networkPlanRow{ID: "3", PlanJSON: string(encoded)},
		&resourceRow{ID: "2", Kind: "public-ips", Identity: "192.0.2.2", DataJSON: `{"ip":"192.0.2.2","netmask":"255.255.255.0","pendingTask":"3"}`},
		&ipClaimRow{Address: "192.0.2.2", InstanceID: "1", TaskID: "3"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ExpireUnknownOperations(ctx, now.Add(90*time.Second), 10); err != nil {
		t.Fatal(err)
	}
	instance := master.Instance{ID: "1", NodeID: "7", Name: "test", State: "running", Network: network}
	retry := old
	retry.Task = master.Task{ID: "4", InstanceID: "1", Action: "ip_add", State: "pending", CreatedAt: now.Add(91 * time.Second), UpdatedAt: now.Add(91 * time.Second)}
	retry.RetryOf = "3"
	// An altered target or node must roll back both the lock and the claim owner.
	changed := retry
	changed.AddedAddress = "192.0.2.3"
	if err := s.BeginNetworkChange(ctx, instance, changed); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("changed plan accepted: %v", err)
	}
	moved := instance
	moved.NodeID = "8"
	if err := s.BeginNetworkChange(ctx, moved, retry); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("stale node accepted: %v", err)
	}
	if err := s.BeginNetworkChange(ctx, instance, retry); err != nil {
		t.Fatal(err)
	}
	var claim ipClaimRow
	if err := db.First(&claim, "address = ?", old.AddedAddress).Error; err != nil || claim.TaskID != "4" {
		t.Fatalf("claim was not transferred: %+v %v", claim, err)
	}
	// A second admission using the earlier observation cannot acquire the lock.
	concurrent := retry
	concurrent.Task.ID = "5"
	if err := s.BeginNetworkChange(ctx, instance, concurrent); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("concurrent retry accepted: %v", err)
	}
	var lateTask taskRow
	if err := db.First(&lateTask, "id = ?", "3").Error; err != nil {
		t.Fatal(err)
	}
	for _, success := range []bool{false, true} {
		if err := s.FinishNetworkChange(ctx, old, success, "late result", now.Add(92*time.Second)); !errors.Is(err, master.ErrConflict) {
			t.Fatalf("late result accepted: %v", err)
		}
	}
	var current instanceRow
	var historical taskRow
	if err := db.First(&current, "id = ?", "1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&historical, "id = ?", "3").Error; err != nil {
		t.Fatal(err)
	}
	if current.BusyTask != "4" || !reflect.DeepEqual(historical, lateTask) {
		t.Fatalf("late result changed new lock or old evidence: %+v %+v", current, historical)
	}
	if err := s.FinishNetworkChange(ctx, retry, true, "", now.Add(93*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PendingNetworkChange(ctx, instance.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("completed claim still appears pending: %v", err)
	}
	// The prior record can outlive later removal of the IP resource.
	if err := db.Delete(&resourceRow{}, "id = ?", "2").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.PendingNetworkChange(ctx, instance.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("historical resource deletion blocked new operations: %v", err)
	}
}
