package legacyqz

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"openqz/internal/master"
)

func TestAdoptLegacyNodesAndInstancesWithoutReplayingTasks(t *testing.T) {
	tables := map[string][]map[string]string{
		"servers_node": {{
			"id": "4", "node_name": "Example", "virtual_type": "hyper-v", "node_ip": "192.0.2.4", "apikey": "node-secret",
			"line_id": "3", "area_id": "2", "ip_pool_id": "1", "state": "1", "cpu_limit": "0", "vlan_id1": "11",
			"host_delete_day": "0", "myrtille_enabled": "1", "hypervadmin_password": "ignored-secret", "switch3": "nat",
		}},
		"servers_line":         {{"id": "3"}},
		"servers_area":         {{"id": "2"}},
		"servers_ip_pool":      {{"id": "1"}},
		"servers_image_config": {{"id": "8", "os_name": "Ubuntu 22.04", "file_name": "ubuntu-2204", "os_type": "3"}},
		"host_vps": {
			{"id": "50", "node_id": "4", "line_id": "3", "host_name": "machine-50", "from_type": "1", "state": "10", "virtual_type": "hyper-v",
				"close_network": "2", "memory": "1.5", "cpu": "2", "hard_disks": "0", "os_name": "Ubuntu 22.04", "panel_password": "short",
				"os_password": "ignored-os-password", "is_nat": "1", "ip": "198.51.100.50", "local_ip": "192.0.2.50", "end_time": "2026-12-06 08:30:00",
				"buy_time": "2024-12-06 08:30:00", "bios": "CD", "now_iso": "installer.iso", "remark": "Keep"},
			{"id": "51", "node_id": "0", "host_name": "not-provisioned", "from_type": "1", "state": "1"},
			{"id": "52", "node_id": "4", "host_name": "old-delete", "from_type": "1", "state": "2", "is_delete": "1"},
			{"id": "53", "node_id": "4", "host_name": "wrong-platform", "from_type": "1", "state": "2", "virtual_type": "kvm"},
		},
		"servers_ipv4_nat":     {{"ip": "198.51.100.50", "v_name": "machine-50", "state": "2", "netmask": "255.255.255.0", "gateway": "198.51.100.1"}},
		"servers_ipv4_private": {{"ip": "192.0.2.50", "v_name": "machine-50", "state": "2", "netmask": "255.255.255.0"}},
	}
	report := &Report{}
	nodes, err := buildNodes(tables, report)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("nodes=%d err=%v", len(nodes), err)
	}
	n := nodes[0]
	if n.URL != "http://192.0.2.4:8000" || n.Options["line_id"] != ID("lines", "3") || n.Options["vlanid1"] != 11 || n.Options["cpu_limit"] != 100 {
		t.Fatalf("unexpected node endpoint or options: %s %#v", n.URL, n.Options)
	}
	for _, key := range []string{"apikey", "host_delete_day", "hypervadmin_password", "myrtille_enabled"} {
		if _, found := n.Options[key]; found {
			t.Fatalf("unsafe legacy option copied: %s", key)
		}
	}
	instances, history, err := buildInstances(tables, report)
	if err != nil || len(instances) != 1 || len(history) != 1 {
		t.Fatalf("instances=%d history=%d err=%v", len(instances), len(history), err)
	}
	i := instances[0]
	if i.Name != "machine-50" || i.NodeID != n.ID || i.OS != "ubuntu-2204" || i.OSType != "ubuntu" ||
		i.State != "locked" || !i.NetworkDisabled || i.ExpiryStatus != "" || i.BusyTask != "" ||
		i.MemoryMB != 1536 || i.DiskGB != 0 || i.BootMode != "CD" || i.MountedISO != "installer.iso" {
		t.Fatalf("incorrect VM conversion: %v %v %v", i.Name, i.State, i.OSType)
	}
	if i.ExpiresAt == nil || !i.ExpiresAt.Equal(time.Date(2026, 12, 6, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("incorrect China local time conversion: %v", i.ExpiresAt)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(i.PanelHash), []byte("short")); err != nil {
		t.Fatal("old panel password should continue to authenticate")
	}
	primary := i.Network["eth1"].(map[string]any)
	if primary["ip"] != "198.51.100.50" || primary["gateway"] != "198.51.100.1" || i.Network["is_nat"] != true {
		t.Fatalf("incorrect NAT network: %#v", i.Network)
	}
	if strings.Contains(strings.Join([]string{i.Remark, i.OS, i.PanelHash}, " "), "ignored-os-password") {
		t.Fatal("legacy operating system password was copied")
	}
	if history[0].State != "succeeded" || history[0].Action != "create" || !history[0].CreatedAt.Equal(time.Date(2024, 12, 6, 0, 30, 0, 0, time.UTC)) {
		t.Fatal("expected a completed historical creation record")
	}
}

func TestLegacyNodeOriginRejectsEmbeddedCredentials(t *testing.T) {
	for _, bad := range []string{"http://user:secret@192.0.2.4:8000", "192.0.2.4:99999", "http://192.0.2.4/private"} {
		if out, err := legacyNodeOrigin(bad); err == nil || out != "" {
			t.Fatalf("accepted invalid node origin: %q", out)
		}
	}
	if out, err := legacyNodeOrigin("https://[2001:db8::4]:443"); err != nil || out != "https://[2001:db8::4]:443" {
		t.Fatalf("unexpected IPv6 origin %q: %v", out, err)
	}
}

func TestLegacyPublicNetworkKeepsPrimaryAndUniqueOwnedAddresses(t *testing.T) {
	host := map[string]string{"id": "7", "host_name": "example", "ip": "公网IP:203.0.113.1(私网ip192.0.2.1)",
		"local_ip": "198.51.100.2", "add_ip": "192.0.2.1,192.0.2.2,192.0.2.2"}
	tables := map[string][]map[string]string{
		"servers_ipv4": {
			{"ip": "192.0.2.1", "v_name": "example", "gateway": "192.0.2.254", "netmask": "255.255.255.0"},
			{"ip": "192.0.2.2", "v_name": "example", "netmask": "255.255.255.0"},
			{"ip": "192.0.2.3", "v_name": "other", "netmask": "255.255.255.0"},
		},
		"servers_ipv4_private": {{"ip": "198.51.100.2", "v_name": "example", "netmask": "255.255.255.0"}},
	}
	network := legacyInstanceNetwork(host, master.Node{Type: "kvm"}, tables, &Report{})
	primary := network["eth1"].(map[string]any)
	additional := primary["attachip"].([]any)
	if primary["ip"] != "192.0.2.1" || primary["public_ip"] != "203.0.113.1" ||
		len(additional) != 1 || additional[0].(map[string]any)["ip"] != "192.0.2.2" {
		t.Fatalf("incorrect network address conversion: %v", primary)
	}
}
