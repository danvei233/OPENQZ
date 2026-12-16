package store

import (
	"context"
	"openqz/internal/hostcontrol"
	"openqz/internal/master"
	"path/filepath"
	"testing"
)

func TestManagedPoolClaimAndHeartbeat(t *testing.T) {
	s, e := Open("sqlite", filepath.Join(t.TempDir(), "ip.db"), make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	h, e := s.HostControl()
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if err := s.db.Create(&managedHost{ID: 1, NodeID: 31, Platform: "kvm", LineID: 41, Name: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if err := h.RecordHours(ctx, []hostcontrol.Hour{{HostID: 1, Stamp: 3600, Checks: i}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := h.Hours(ctx, 1, 1); err != nil || len(rows) != 1 || rows[0].Checks != 2 {
		t.Fatal(rows, err)
	}
	n := master.Node{ID: "31", Type: "kvm", Name: "test", URL: "https://example.test", Options: map[string]any{"line_id": "41"}, AllocationNetwork: master.ManagedNetwork{ID: 5, Role: "nat", NATPool: "10.33.4.0/29", Gateway: "10.33.4.5"}}
	if err := s.AddNode(ctx, n); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&ipClaimRow{Address: "10.33.4.1", InstanceID: "9"}).Error; err != nil {
		t.Fatal(err)
	}
	vm := master.Instance{ID: "8", ControllerHostID: 1, Network: map[string]any{}}
	stock, err := s.ProvisioningNetworkCandidates(ctx, n)
	if err != nil || stock.NATAvailable != 4 {
		t.Fatal(stock, err)
	}
	selection, err := allocateProvisioningIPs(s.db, &vm, n, master.NetworkAllocation{Mode: "nat"})
	if err != nil {
		t.Fatal(err)
	}
	nic := vm.Network["eth1"].(map[string]any)
	if nic["ip"] != "10.33.4.2" || nic["gateway"] != "10.33.4.5" || nic["netmask"] != "255.255.255.248" {
		t.Fatal(nic)
	}
	if err := reserveInstanceIPs(s.db, vm, master.Task{ID: "11"}, selection); err != nil {
		t.Fatal(err)
	}
	stock, err = s.ProvisioningNetworkCandidates(ctx, n)
	if err != nil || stock.NATAvailable != 3 {
		t.Fatal(stock, err)
	}
	vm.ControllerHostID = 2
	if _, err = allocateProvisioningIPs(s.db, &vm, n, master.NetworkAllocation{Mode: "nat"}); err == nil {
		t.Fatal("accepted another host")
	}
}
