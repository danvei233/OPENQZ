package legacyqz

import (
	"testing"
	"time"

	"openqz/internal/master"
)

func TestBuildResourcesRetainsVariantImageAndOccupiedAddresses(t *testing.T) {
	tables := map[string][]map[string]string{
		"servers_area":         {{"id": "1", "area_name": "East", "state": "1"}},
		"servers_line":         {{"id": "7", "line_name": "Hyper-V", "area_id": "1", "state": "1"}},
		"servers_node":         {{"id": "9", "virtual_type": "hyper-v"}},
		"servers_ip_pool":      {{"id": "3", "pool_name": "pool"}},
		"servers_image_config": {{"id": "4", "os_name": "Ubuntu", "file_name": "ubuntu.qcow2", "os_type": "3", "limit_memory": "0.5"}},
		"servers_image_line": {
			{"id": "12", "config_id": "4", "line_id": "7", "os_name": "Ubuntu", "file_name": "ubuntu.hyp", "os_type": "3", "limit_memory": "0.5"},
		},
		"host_vps": {{"id": "42", "host_name": "vm1", "from_type": "1", "node_id": "9", "virtual_type": "hyper-v", "is_delete": "0", "state": "10", "ip": "192.0.2.12"}},
		"servers_ipv4": {
			{"id": "24", "ip": "192.0.2.12", "netmask": "255.255.255.0", "gateway": "192.0.2.1", "ip_pool_id": "3", "v_name": "vm1", "state": "2", "create_time": "2026-12-05 12:00:00"},
			{"id": "25", "ip": "192.0.2.13", "ip_pool_id": "3", "v_name": "old-assignment", "state": "2"},
		},
		"servers_ipv4_nat": {
			{"id": "26", "ip": "10.20.0.10", "state": "1"},
			{"id": "27", "ip": "192.168.9.51", "state": "1"},
		},
	}
	report := &Report{}
	instances := []master.Instance{{ID: ID("instance", "42"), Name: "vm1", Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.12"}}}}
	got, err := buildResources(tables, report, instances)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Resource{}
	for _, row := range got {
		byID[row.ID] = row
	}
	variantID := ID("legacy-line-image", "12")
	if ids := byID[ID("lines", "7")].Data["imageIds"].([]string); len(ids) != 1 || ids[0] != variantID {
		t.Fatalf("line must offer the node-specific image: %v", ids)
	}
	if got := byID[variantID].Data; got["fileName"] != "ubuntu.hyp" || got["osType"] != "ubuntu" || got["limitMemory"] != 0.5 {
		t.Fatalf("wrong image variant: %v", got)
	}
	assigned := byID[ID("public-ips", "24")]
	if assigned.Data["used"] != true || assigned.Data["instanceId"] != ID("instance", "42") || assigned.Data["poolId"] != ID("ip-pools", "3") {
		t.Fatalf("wrong IP ownership: %v", assigned.Data)
	}
	if assigned.CreatedAt == nil || !assigned.CreatedAt.Equal(time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("wrong source clock: %v", assigned.CreatedAt)
	}
	if got := byID[ID("public-ips", "25")].Data; got["used"] != true || got["instanceId"] != nil {
		t.Fatalf("unresolved occupied addresses must stay unavailable: %v", got)
	}
	if _, exists := byID[ID("nat-ips", "26")]; exists {
		t.Fatal("imported out-of-subnet NAT row")
	}
	if got := byID[ID("nat-ips", "27")].Data["ip"]; got != "192.168.9.51" {
		t.Fatalf("wrong imported NAT address: %v", got)
	}
}

func TestBuildAncillaryPreservesProtocolNamesAndServicingEndpoint(t *testing.T) {
	tables := map[string][]map[string]string{
		"snapshot_vps": {
			{"id": "80", "host_id": "42", "host_name": "guest", "name": "hot-original", "state": "2", "create_time": "2026-11-01 00:00:00"},
			{"id": "81", "host_id": "42", "name": "hot-pending", "state": "5"},
			{"id": "82", "host_id": "43", "name": "host-outside-import", "state": "2"},
		},
		"backup_vps":       {{"id": "80", "host_id": "42", "name": "backup-original", "state": "2", "create_time": "2026-11-01 00:00:00"}},
		"firewall_vps":     {{"id": "80", "host_id": "42", "name": "1130450102", "state": "2", "start_ip": "ANY", "start_port": "-1", "direction": "in", "method": "accept", "protocol": "ALL"}},
		"forward_port_vps": {{"id": "80", "host_id": "42", "name": "ssh", "sport": "30422", "dport": "22", "dip": "192.0.2.2", "port_type": "all", "api_url": "forward.old.example", "sys": "2"}},
	}
	node := master.Node{ID: ID("node", "3"), Name: "KVM", Type: "kvm", URL: "http://node.example:8090", Options: map[string]any{"backup_path": "/srv/backups", "forward_url": "forward.new.example"}}
	instance := master.Instance{ID: ID("instance", "42"), NodeID: node.ID, Name: "guest"}
	points, rules, err := buildAncillary(tables, &Report{}, []master.Node{node}, []master.Instance{instance})
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 || points[0].Name != "hot-original" || points[0].State != "ready" || points[1].State != "unverified" || points[2].SourceNodeID != node.ID || points[2].SourcePath != "/srv/backups" {
		t.Fatalf("wrong recovery point mapping: %+v", points)
	}
	if len(rules) != 2 || rules[0].State != "inactive" || rules[0].Rule.Name != "1130450102" || rules[0].Rule.Port != "ANY" || rules[1].State != "ready" || rules[1].Rule.SourcePort != "30422" || rules[1].Location.URL != node.URL || rules[1].Location.ForwardURL != "" {
		t.Fatalf("wrong network rule mapping: %+v", rules)
	}
	if !rules[1].Rule.LegacySystem || rules[1].Rule.LegacyPublicAddress != "forward.old.example" {
		t.Fatalf("wrong archived system port metadata: %+v", rules[1].Rule)
	}
	node.Options["forward_url"] = "forward.old.example"
	_, rules, err = buildAncillary(tables, &Report{}, []master.Node{node}, []master.Instance{instance})
	if err != nil || rules[1].State != "ready" || rules[1].Location.URL != node.URL || rules[1].Location.ForwardURL != "" {
		t.Fatalf("KVM port should use the VM node with a stable display alias: %+v, %v", rules, err)
	}
	tables["forward_port_vps"][0]["api_url"] = "node.example"
	node.Options["forward_url"] = "node.example"
	_, rules, err = buildAncillary(tables, &Report{}, []master.Node{node}, []master.Instance{instance})
	if err != nil || rules[1].State != "ready" || rules[1].Location.URL != node.URL || rules[1].Location.ForwardURL != "" {
		t.Fatalf("KVM forward location that matches the VM node is serviceable: %+v, %v", rules, err)
	}
	tables["forward_port_vps"][0]["api_url"] = "forward.old.example"
	node.Options["forward_url"] = "forward.new.example"
	node.Type = "hyperv"
	_, rules, err = buildAncillary(tables, &Report{}, []master.Node{node}, []master.Instance{instance})
	if err != nil || rules[1].State != "ready" || rules[1].Location.ForwardURL != "forward.new.example" || rules[1].Location.URL != node.URL {
		t.Fatalf("Hyper-V port should use the VM node endpoint: %+v, %v", rules, err)
	}
	if !rules[1].Rule.LegacySystem || rules[1].Rule.LegacyPublicAddress != "forward.old.example" {
		t.Fatalf("wrong archived Hyper-V system port metadata: %+v", rules[1].Rule)
	}
}

func TestLegacyNetworkRulesPreserveUnknownLocationsAndOldFirewallState(t *testing.T) {
	kvm := master.Node{ID: "kvm", Type: "kvm", URL: "http://node.example:8100", Options: map[string]any{"forward_url": "public.example"}}
	hyperv := master.Node{ID: "hyperv", Type: "hyperv", URL: "http://hyperv.example:8100", Options: map[string]any{"forward_url": "forward.example"}}
	noForward := master.Node{ID: "direct", Type: "hyperv", URL: "http://hyperv-direct.example:8100"}
	malformedForward := master.Node{ID: "malformed", Type: "hyperv", URL: hyperv.URL, Options: map[string]any{"forward_url": "forward.example/path"}}
	instance := master.Instance{ID: "guest", Network: map[string]any{"eth1": map[string]any{"ip": "192.0.2.2"}}}
	for _, tc := range []struct {
		name, kind     string
		row            map[string]string
		node           master.Node
		state, forward string
	}{
		{"invalid KVM destination", "port", map[string]string{"sport": "30422", "dport": "22", "dip": "unusable", "api_url": "public.example"}, kvm, "unverified", ""},
		{"KVM destination missing from legacy row", "port", map[string]string{"sport": "30422", "dport": "22", "api_url": "public.example"}, kvm, "unverified", ""},
		{"KVM hash-tag display alias", "port", map[string]string{"sport": "30422", "dport": "22", "dip": "192.0.2.2", "api_url": "public.example#old-label"}, kvm, "ready", ""},
		{"Hyper-V domain on forwarding service", "domain", map[string]string{"domain": "vm.example", "dip": "192.0.2.2", "api_url": "forward.example"}, hyperv, "ready", "forward.example"},
		{"Hyper-V domain with changed service", "domain", map[string]string{"domain": "vm.example", "dip": "192.0.2.2", "api_url": "previous.example"}, hyperv, "unverified", "previous.example"},
		{"Hyper-V domain with missing service", "domain", map[string]string{"domain": "vm.example", "dip": "192.0.2.2", "api_url": "0"}, noForward, "unverified", ""},
		{"Hyper-V domain with malformed service", "domain", map[string]string{"domain": "vm.example", "dip": "192.0.2.2", "api_url": "0"}, malformedForward, "unverified", "forward.example/path"},
		{"KVM domains go to the VM node", "domain", map[string]string{"domain": "vm.example", "dip": "192.0.2.2", "api_url": "public.example"}, kvm, "ready", ""},
		{"enabled firewall", "firewall", map[string]string{"name": "old", "direction": "in", "method": "accept", "state": "1", "start_ip": "ANY", "start_port": "-1"}, hyperv, "ready", "forward.example"},
		{"disabled firewall", "firewall", map[string]string{"name": "old", "direction": "in", "method": "accept", "state": "2", "start_ip": "ANY", "start_port": "-1"}, hyperv, "inactive", "forward.example"},
		{"unrecognized firewall state", "firewall", map[string]string{"name": "old", "direction": "in", "method": "accept", "state": "7"}, hyperv, "unverified", "forward.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := legacyRule(tc.row, tc.kind, instance, tc.node)
			if item.State != tc.state || item.Location.ForwardURL != tc.forward {
				t.Fatalf("state = %q, forwarding endpoint = %q; want %q, %q", item.State, item.Location.ForwardURL, tc.state, tc.forward)
			}
			if item.Rule.LegacySystem || ((tc.kind != "port" || item.State == "ready") && item.Rule.LegacyPublicAddress != "") {
				t.Fatalf("unexpected client-facing metadata: %+v", item.Rule)
			}
		})
	}
}
