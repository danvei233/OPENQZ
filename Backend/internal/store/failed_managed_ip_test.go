package store

import (
	"context"
	"openqz/internal/master"
	"testing"
)

func TestHistoricalFailedManagedAddressIsReservedUnlessReassigned(t *testing.T) {
	s, err := Open("sqlite", t.TempDir()+"/vm.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	vms := []instanceRow{
		{ID: "10", NodeID: "1", Name: "a", State: "failed", ControllerHostID: 1, NetworkJSON: `{"eth1":{"ip":"192.0.2.1"}}`},
		{ID: "11", NodeID: "1", Name: "b", State: "failed", ControllerHostID: 1, NetworkJSON: `{"eth1":{"ip":"192.0.2.2"}}`},
		{ID: "12", NodeID: "1", Name: "c", State: "running", NetworkJSON: `{"eth1":{"ip":"192.0.2.2"}}`},
		{ID: "13", NodeID: "1", Name: "d", State: "failed", NetworkJSON: `{"eth1":{"ip":"192.0.2.3"}}`},
	}
	if err := s.db.Create(&vms).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := backfillFailedManagedIPs(s.db); err != nil {
			t.Fatal(err)
		}
	}
	var claims []ipClaimRow
	if err := s.db.Find(&claims).Error; err != nil || len(claims) != 1 || claims[0].InstanceID != "10" || claims[0].TaskID != "0" {
		t.Fatalf("claims %v: %v", claims, err)
	}
	vm, err := s.Instance(context.Background(), "10")
	if err != nil {
		t.Fatal(err)
	}
	if err := reserveInstanceIPs(s.db, vm, master.Task{ID: "25"}, nil); err != nil {
		t.Fatalf("original instance failed to reclaim: %v", err)
	}
}
