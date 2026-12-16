package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"openqz/internal/master"
)

func TestMigrationRejectsIncompatibleNetworkBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  map[string]any
		target  map[string]any
		message string
	}{
		{"pool", map[string]any{"ip_pool_id": "pool-a"}, map[string]any{"ip_pool_id": "pool-b"}, "IP 池"},
		{"switch", map[string]any{"switch1": "External"}, map[string]any{"switch1": "Private"}, "虚拟交换机"},
		{"vlan", map[string]any{"vlanid1": 100}, map[string]any{"vlanid1": 200}, "VLAN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service, db, _, source := ruleFixture(t)
			for key, value := range tc.source {
				source.Options[key] = value
			}
			if err := db.UpdateNode(ctx, source); err != nil {
				t.Fatal(err)
			}
			target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://target.local:8000", APIKey: "test", Options: tc.target})
			if err != nil {
				t.Fatal(err)
			}
			id := createRuleInstance(t, service, source.ID, 27)
			_, err = service.Migrate(ctx, master.Principal{Kind: "admin"}, id, target.ID, "")
			if !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("network mismatch: %v", err)
			}
			instance, _ := db.Instance(ctx, id)
			if instance.BusyTask != "" || instance.State != "running" {
				t.Fatalf("validation reserved migration: %+v", instance)
			}
		})
	}
}

func TestMigrationChecksAssignedIPPoolWithLegacyNodeSettings(t *testing.T) {
	ctx := context.Background()
	service, db, _, source := ruleFixture(t)
	poolID := "pool-source"
	if err := db.SaveResource(ctx, "ip-pools", poolID, map[string]any{"name": "source pool"}, true); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveResource(ctx, "public-ips", "imported-ip", map[string]any{"ip": "192.0.2.28", "poolId": poolID, "netmask": "255.255.255.0", "gateway": "192.0.2.1"}, true); err != nil {
		t.Fatal(err)
	}
	instance := createRuleInstance(t, service, source.ID, 28)
	target, err := service.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://target.local:8000", APIKey: "test", Options: map[string]any{"ip_pool_id": "pool-target"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Migrate(ctx, master.Principal{Kind: "admin"}, instance, target.ID, ""); !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), "所属地址池") {
		t.Fatalf("assigned pool mismatch: %v", err)
	}
	// A legacy node with no configured pool remains valid when the target
	// likewise relies on matching actual switch/VLAN settings.
	target.Options = map[string]any{}
	if err := db.UpdateNode(ctx, target); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Migrate(ctx, master.Principal{Kind: "admin"}, instance, target.ID, ""); err != nil {
		t.Fatalf("legacy compatible migration: %v", err)
	}
}
