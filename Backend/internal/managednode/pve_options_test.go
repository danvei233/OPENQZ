package managednode

import (
	"encoding/json"
	"openqz/internal/master"
	"testing"
)

func TestManagedNetworkAfterJSONRoundTrip(t *testing.T) {
	var i master.Instance
	err := json.Unmarshal([]byte(`{"_qz_creation_options":{"managed_network_id":1332323138,"managed_pool_id":1789936914,"managed_nic_id":"7304"}}`), &i.Network)
	if err != nil {
		t.Fatal(err)
	}
	if managedNIC(i) != 7304 || managedOption(i, "managed_network_id") != 1332323138 || managedOption(i, "managed_pool_id") != 1789936914 {
		t.Fatal("选择的宿主机网络或存储池丢失")
	}
}
