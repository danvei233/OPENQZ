package master

import (
	"errors"
	"reflect"
	"testing"
)

func TestInstanceConfigurationNormalizesStoredValuesAndKeepsInheritedVLAN(t *testing.T) {
	options := map[string]any{
		"cpu_limit": "80", "memory_dynamic": float64(1), "ram_start": "256",
		"mdevid": float64(0), "vlanid1": 100, "template_path": "/secret/template",
	}
	network := ConfigurationNetwork(map[string]any{"bandwidth": float64(20)}, options, nil)
	if _, exists := network["vlanid1"]; exists {
		t.Fatal("inherited VLAN became an explicit instance override")
	}
	config := InstanceConfiguration(network)
	if config["cpu_limit"] != float64(80) || config["memory_dynamic"] != true || config["ram_start"] != float64(256) || config["mdevid"] != "0" || config["bandwidth"] != float64(20) {
		t.Fatalf("configuration: %+v", config)
	}
	if _, exists := config["template_path"]; exists {
		t.Fatal("node storage path exposed in editable configuration")
	}
	if _, err := configuredOptions(options, config, 512); err != nil {
		t.Fatalf("stored configuration could not be submitted: %v", err)
	}
	network = ConfigurationNetwork(network, options, map[string]any{"vlanid1": 200})
	if network["vlanid1"] != 200 {
		t.Fatalf("explicit VLAN missing: %+v", network)
	}
	for _, changes := range []map[string]any{
		{"ram_start": 1024}, {"cpu_limit": 0}, {"cpu_limit": 40.5},
		{"memory_dynamic": 1}, {"mdevid": "bad;command"}, {"data_path": "/override"},
	} {
		if _, err := configuredOptions(options, changes, 512); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid configuration accepted: %+v, %v", changes, err)
		}
	}
}

func TestInstanceIPAddressesIncludesAttachedAddressesWithoutDuplicates(t *testing.T) {
	network := map[string]any{
		"eth1": map[string]any{"ip": "192.0.2.10", "attachip": []any{
			map[string]any{"ip": "192.0.2.11"}, map[string]any{"ip": "invalid"},
		}},
		"eth2":    map[string]any{"ip": "10.0.0.10"},
		"otherip": []any{"192.0.2.10", "192.0.2.12", map[string]any{"ip": "192.0.2.13"}},
	}
	want := []string{"192.0.2.10", "192.0.2.11", "10.0.0.10", "192.0.2.12", "192.0.2.13"}
	if got := InstanceIPAddresses(network); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
