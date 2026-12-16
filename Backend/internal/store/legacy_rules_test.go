package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

func archivedPortFixture() map[string][]map[string]string {
	return map[string][]map[string]string{
		"servers_node": {{"id": "6", "node_name": "Example", "virtual_type": "kvm", "node_ip": "vm.example:8091",
			"forward_url": "nat.current.example", "apikey": "test-key"}},
		"host_vps": {{"id": "10", "node_id": "6", "host_name": "guest", "virtual_type": "kvm",
			"from_type": "1", "state": "2", "ip": "192.0.2.10"}},
		"forward_port_vps": {{"id": "20", "host_id": "10", "host_name": "guest", "name": "ssh", "sport": "30022",
			"dport": "22", "dip": "192.0.2.10", "port_type": "all", "sys": "2", "api_url": "nat.old.example"}},
		"admin_admin": {{"id": "1", "username": "admin", "password": "dcc3b5aa765d61d8327deb882c", "status": "1"}},
		"admin_role":  {}, "user": {}, "config": {},
	}
}

func TestFreshLegacyImportReservesPortAtDispatchAndPublicAddresses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	repo, err := Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := context.Background()
	report := &legacyqz.Report{}
	batch, err := legacyqz.Prepare(archivedPortFixture(), report)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ImportLegacy(ctx, batch, report); err != nil {
		t.Fatal(err)
	}
	id, iid := legacyqz.ID("legacy-port", "20"), legacyqz.ID("instance", "10")
	rule, err := repo.NetworkRule(ctx, iid, id)
	if err != nil || rule.State != "ready" || rule.Location.ForwardURL != "" || !rule.Rule.LegacySystem || rule.Rule.LegacyPublicAddress != "nat.old.example" {
		t.Fatalf("imported rule: %+v, %v", rule, err)
	}
	assertPortUnavailable(t, repo, rule.InstanceID, "", "nat.old.example", "nat.current.example")
}

func TestReapplyLegacyPortKeepsPublicReservations(t *testing.T) {
	ctx := context.Background()
	repo, err := Open("sqlite", filepath.Join(t.TempDir(), "reapply.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	report := &legacyqz.Report{}
	batch, err := legacyqz.Prepare(archivedPortFixture(), report)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ImportLegacy(ctx, batch, report); err != nil {
		t.Fatal(err)
	}
	sender := &legacyPortTestClient{}
	svc := master.New(repo, sender)
	task, err := svc.ReapplyInstanceNetworkRule(ctx, master.Principal{Kind: "admin"}, batch.Instances[0].ID, batch.Rules[0].ID, "")
	if err != nil || task.State != "succeeded" {
		t.Fatalf("reapply task = %+v, %v", task, err)
	}
	if !slices.Equal(sender.destinations, []string{"http://vm.example:8091|", "http://vm.example:8091|"}) {
		t.Fatalf("old KVM port sent to the wrong node: %v", sender.destinations)
	}
	assertPortUnavailable(t, repo, batch.Instances[0].ID, "", "nat.old.example", "nat.current.example")
}

type legacyPortTestClient struct {
	master.NodeClient
	destinations []string
}

func (c *legacyPortTestClient) ApplyNetworkRule(_ context.Context, node master.Node, _ master.Instance, _ master.NetworkRule, _ bool) error {
	allocation, _ := node.Options["forward_url"].(string)
	c.destinations = append(c.destinations, node.URL+"|"+allocation)
	return nil
}

func TestLegacyPortRepairPreviewsAndUpdatesAnUntouchedRule(t *testing.T) {
	path, repo, original := oldLegacyPortDB(t)
	defer repo.Close()
	ctx := context.Background()
	tables := archivedPortFixture()
	preview, err := ReconcileLegacyPorts(ctx, path, tables, false)
	if err != nil || len(preview) != 1 || preview[0].Outcome != "would_repair" {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	var untouched networkRuleRow
	if err := repo.db.First(&untouched, "id = ?", original.ID).Error; err != nil || untouched != original {
		t.Fatalf("preview changed rule = %+v, %v", untouched, err)
	}
	updated, err := ReconcileLegacyPorts(ctx, path, tables, true)
	if err != nil || len(updated) != 1 || updated[0].Outcome != "repaired" {
		t.Fatalf("repair = %+v, %v", updated, err)
	}
	rule, err := repo.NetworkRule(ctx, original.InstanceID, original.ID)
	if err != nil || rule.State != "ready" || rule.Location.ForwardURL != "" || rule.Location.URL != "http://vm.example:8091" ||
		rule.Rule.DestinationIP != "192.0.2.10" || !rule.Rule.LegacySystem || rule.Rule.LegacyPublicAddress != "nat.old.example" {
		t.Fatalf("repaired rule: %+v, %v", rule, err)
	}
	assertPortUnavailable(t, repo, original.InstanceID, "", "nat.old.example", "nat.current.example")
	instance, err := repo.Instance(ctx, original.InstanceID)
	if err != nil || instance.CustomerID != "retained-owner" {
		t.Fatalf("rule repair changed ownership: %+v, %v", instance, err)
	}
	again, err := ReconcileLegacyPorts(ctx, path, tables, true)
	if err != nil || len(again) != 1 || again[0].Outcome != "already_current" {
		t.Fatalf("repair rerun = %+v, %v", again, err)
	}
	var count int64
	if err := repo.db.Model(&taskRow{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("repair unexpectedly created tasks: %d, %v", count, err)
	}
}

func TestCollidingLegacyPortsKeepTheirOriginalReservations(t *testing.T) {
	tables := archivedPortFixture()
	tables["forward_port_vps"] = append(tables["forward_port_vps"], map[string]string{
		"id": "21", "host_id": "10", "host_name": "guest", "name": "second", "sport": "30022",
		"dport": "2222", "dip": "192.0.2.10", "port_type": "all", "api_url": "nat.second.example",
	})
	ctx := context.Background()
	report := &legacyqz.Report{}
	batch, err := legacyqz.Prepare(tables, report)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "collision.db")
	repo, err := Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if err := repo.ImportLegacy(ctx, batch, report); err != nil {
		t.Fatal(err)
	}
	rules, err := repo.NetworkRules(ctx, batch.Instances[0].ID)
	if err != nil || len(rules) != 2 || rules[0].State != "unverified" || rules[1].State != "unverified" {
		t.Fatalf("imported collision = %+v, %v", rules, err)
	}
	assertPortUnavailable(t, repo, batch.Instances[0].ID, "", "nat.old.example", "nat.current.example", "nat.second.example")
	oldPath, oldRepo, original := oldLegacyPortDB(t)
	defer oldRepo.Close()
	result, err := ReconcileLegacyPorts(ctx, oldPath, tables, true)
	if err != nil || len(result) != 2 || result[0].Outcome != "claim_conflict" || result[1].Outcome != "claim_conflict" {
		t.Fatalf("repair against ambiguous source archive = %+v, %v", result, err)
	}
	var saved networkRuleRow
	if err := oldRepo.db.First(&saved, "id = ?", original.ID).Error; err != nil || saved != original {
		t.Fatalf("repair changed rule = %+v, %v", saved, err)
	}
}

func TestLegacyPortRepairPreservesConflictingOrChangedRules(t *testing.T) {
	for _, tc := range []struct {
		name, expected string
		mutate         func(*Store, networkRuleRow) error
	}{
		{"existing dispatch claim", "claim_conflict", func(repo *Store, original networkRuleRow) error {
			key := networkRuleClaim(master.Node{Type: "kvm", URL: "http://vm.example:8091"}, original.InstanceID, master.NetworkRule{Kind: "port", SourcePort: "30022"})
			return repo.db.Create(&networkRuleClaimRow{ClaimKey: key, RuleID: "other"}).Error
		}},
		{"changed node", "node_changed", func(repo *Store, original networkRuleRow) error {
			return repo.db.Model(&nodeRow{}).Where("id = ?", original.NodeID).Update("url", "http://replacement.example:8091").Error
		}},
		{"busy instance", "instance_changed", func(repo *Store, original networkRuleRow) error {
			return repo.db.Model(&instanceRow{}).Where("id = ?", original.InstanceID).Update("busy_task", "in-flight").Error
		}},
		{"different target IP", "instance_changed", func(repo *Store, original networkRuleRow) error {
			return repo.db.Model(&instanceRow{}).Where("id = ?", original.InstanceID).Update("network_json", `{"eth1":{"ip":"192.0.2.99"}}`).Error
		}},
		{"different saved rule", "rule_changed", func(repo *Store, original networkRuleRow) error {
			return repo.db.Model(&networkRuleRow{}).Where("id = ?", original.ID).Update("message", "operator review").Error
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, repo, original := oldLegacyPortDB(t)
			defer repo.Close()
			if err := tc.mutate(repo, original); err != nil {
				t.Fatal(err)
			}
			var before networkRuleRow
			if err := repo.db.First(&before, "id = ?", original.ID).Error; err != nil {
				t.Fatal(err)
			}
			result, err := ReconcileLegacyPorts(context.Background(), path, archivedPortFixture(), true)
			if err != nil || len(result) != 1 || result[0].Outcome != tc.expected {
				t.Fatalf("repair = %+v, %v", result, err)
			}
			var saved networkRuleRow
			if err := repo.db.First(&saved, "id = ?", original.ID).Error; err != nil || saved != before {
				t.Fatalf("repair changed rule = %+v, %v", saved, err)
			}
			var claims []networkRuleClaimRow
			if err := repo.db.Where("rule_id = ?", original.ID).Find(&claims).Error; err != nil || len(claims) != 1 || claims[0].ClaimKey != original.ClaimKey {
				t.Fatalf("repair changed rule claims = %+v, %v", claims, err)
			}
		})
	}
}

func oldLegacyPortDB(t *testing.T) (string, *Store, networkRuleRow) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	repo, err := Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	id, iid, nid := legacyqz.ID("legacy-port", "20"), legacyqz.ID("instance", "10"), legacyqz.ID("node", "6")
	node := master.Node{ID: nid, Type: "kvm", URL: "http://vm.example:8091", Options: map[string]any{"forward_url": "nat.old.example"}}
	rule := master.NetworkRule{Kind: "port", Name: "ssh", Protocol: "all", SourcePort: "30022", DestinationPort: "22", DestinationIP: "192.0.2.10"}
	encodedRule, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	encodedLocation, err := json.Marshal(master.NetworkRuleLocation(node))
	if err != nil {
		t.Fatal(err)
	}
	row := networkRuleRow{ID: id, InstanceID: iid, Kind: "port", ClaimKey: networkRuleClaim(node, iid, rule), RuleJSON: string(encodedRule),
		State: "unverified", NodeID: nid, LocationJSON: string(encodedLocation), Message: "旧版规则字段需核实，已保留原记录"}
	for _, record := range []any{
		&nodeRow{ID: nid, Name: "Example", Type: node.Type, URL: node.URL, OptionsJSON: `{"forward_url":"nat.current.example"}`},
		&instanceRow{ID: iid, NodeID: nid, Name: "guest", CustomerID: "retained-owner", State: "running", NetworkJSON: `{"eth1":{"ip":"192.0.2.10"}}`},
		&row, &networkRuleClaimRow{ClaimKey: row.ClaimKey, RuleID: id},
	} {
		if err := repo.db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return path, repo, row
}

func assertPortUnavailable(t *testing.T, repo *Store, id string, aliases ...string) {
	t.Helper()
	for _, alias := range aliases {
		node := master.Node{Type: "kvm", URL: "http://vm.example:8091", Options: map[string]any{"forward_url": alias}}
		ports, err := repo.AvailableNetworkPorts(context.Background(), node, id, []string{"30022", "30023"}, 2)
		if err != nil || !slices.Equal(ports, []string{"30023"}) {
			t.Fatalf("available ports for %q = %v, %v", alias, ports, err)
		}
	}
}
