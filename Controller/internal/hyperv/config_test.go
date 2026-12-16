package hyperv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigWithWindowsUTF8BOM(t *testing.T) {
	for _, prefix := range []string{"", "\xef\xbb\xbf"} {
		path := filepath.Join(t.TempDir(), "hyperv.json")
		if err := os.WriteFile(path, []byte(prefix+`{"hostId":1,"instances":[]}`), 0600); err != nil {
			t.Fatal(err)
		}
		config, err := LoadConfig(path)
		if err != nil || config.HostID != 1 {
			t.Fatalf("load with prefix %q: %+v, %v", prefix, config, err)
		}
	}
}

func TestConfigValidateForwardRanges(t *testing.T) {
	tests := []struct {
		name   string
		config Config
		valid  bool
	}{
		{name: "both omitted", config: Config{HostID: 1}, valid: true},
		{name: "matching ranges", config: Config{HostID: 1, ForwardPortStart: 20000, ForwardPortEnd: 20100, VsockPortStart: 30000, VsockPortEnd: 30100}, valid: true},
		{name: "one range omitted", config: Config{HostID: 1, ForwardPortStart: 20000, ForwardPortEnd: 20100}, valid: false},
		{name: "different capacities", config: Config{HostID: 1, ForwardPortStart: 20000, ForwardPortEnd: 20100, VsockPortStart: 30000, VsockPortEnd: 30099}, valid: false},
		{name: "reversed range", config: Config{HostID: 1, ForwardPortStart: 20100, ForwardPortEnd: 20000, VsockPortStart: 30000, VsockPortEnd: 30100}, valid: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.config.Validate()
			if (err == nil) != test.valid {
				t.Fatalf("Validate() error = %v, valid want %t", err, test.valid)
			}
		})
	}
}

func TestNetworkPoliciesOnlyChangeNATSource(t *testing.T) {
	s := &Service{Config: Config{Networks: []HostNetwork{{ID: 1, Role: "nat", Switch: "br0", NATPool: "192.168.9.0/24"}}}}
	n := s.NetworkCatalog()
	n[0].IPSource = "line"
	n[0].NATPool = ""
	if err := s.SetNetworkPolicies(n, func([]HostNetwork) error { return nil }); err != nil {
		t.Fatal(err)
	}
	n[0].Switch = "br1"
	if s.SetNetworkPolicies(n, func([]HostNetwork) error { return nil }) == nil || s.NetworkCatalog()[0].Switch != "br0" {
		t.Fatal("bridge override")
	}
	n[0].Switch = "br0"
	n[0].IPSource = "custom"
	n[0].NATPool = "192.168.0.0/24"
	n[0].Gateway = "192.168.0.255"
	if s.SetNetworkPolicies(n, nil) == nil || s.NetworkCatalog()[0].IPSource != "line" {
		t.Fatal("broadcast gateway accepted")
	}
}
