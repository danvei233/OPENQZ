package httpapi

import "testing"

func TestPortalNetworkViewKeepsAttachedAddressAliases(t *testing.T) {
	network := map[string]any{
		"eth1": map[string]any{
			"ip": "10.0.0.2", "public_ip": "192.0.2.2", "secret": "private",
			"attachip": []any{
				map[string]any{"ip": "10.0.0.3", "public_ip": "198.51.100.3", "mask": "255.255.255.0", "password": "private"},
				map[string]any{"ip": "not-an-ip", "public_ip": "javascript:alert(1)"},
			},
		},
		"_qz_creation_options": map[string]any{"secret": "private"},
	}
	got := portalNetwork(network)
	nic, _ := got["eth1"].(map[string]any)
	attached, _ := nic["attachip"].([]map[string]any)
	if len(attached) != 1 || attached[0]["ip"] != "10.0.0.3" ||
		attached[0]["public_ip"] != "198.51.100.3" || attached[0]["netmask"] != "255.255.255.0" {
		t.Fatalf("visible attached addresses = %v", attached)
	}
	if nic["secret"] != nil || attached[0]["password"] != nil || got["_qz_creation_options"] != nil {
		t.Fatal("private configuration escaped its API allowlist")
	}
}
