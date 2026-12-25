package hyperv

import (
	"slices"
	"testing"
)

func TestImportedDeletePinnedStorage(t *testing.T) {
	s, p := provisionFixture(t)
	b := &s.Config.Instances[0]
	b.Disks = []DiskBinding{{ID: 1, Role: "system", Slot: Slot{Controller: "IDE"}}, {ID: 2, Role: "data", Slot: Slot{Controller: "SCSI"}}}
	p.vm = Observed{GUID: b.VMID, Name: "old", State: "Off", Disks: []Disk{{Slot: b.Disks[0].Slot, Path: "E:/system_vhd/old/old_os.vhdx"}, {Slot: b.Disks[1].Slot, Path: "E:/data_vhd/old/old_data1.vhdx"}}}
	del := func(guid string) error {
		_, err := s.deleteInstance(t.Context(), Request{InstanceID: b.ID, Params: marshal(map[string]any{"vmId": guid, "deleteStorage": true, "force": true})})
		return err
	}
	if del("wrong") == nil {
		t.Fatal("deleted a different VM")
	}
	p.vm.Disks[1].Location = 1
	if del(b.VMID) == nil || slices.Contains(p.calls, "instance.delete") {
		t.Fatal("accepted an unrelated disk")
	}
	p.vm.Disks[1].Location = 0
	p.failDelete = true
	if err := del(b.VMID); err == nil || !slices.Contains(p.calls, "instance.delete") {
		t.Fatalf("missing native deletion: %v calls=%v", err, p.calls)
	}
	p.failDelete = false
	if err := del(b.VMID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.binding(t.Context(), b.ID); err == nil {
		t.Fatal("deleted static enrollment resurrected")
	}
	if _, removed, err := ImportedBindingState(t.Context(), s.Ledger.db, s.Config.HostID, b.ID, b.VMID); err != nil || !removed {
		t.Fatalf("deleted configuration would be read again on startup: removed=%v err=%v", removed, err)
	}
	n := len(p.calls)
	if err := del(b.VMID); err != nil || len(p.calls) != n {
		t.Fatalf("retry touched native resources: %v", err)
	}
}
