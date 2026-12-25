package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

func TestImportedDeletionPreservesStorageAndNetwork(t *testing.T) {
	s, p := provisionFixture(t)
	_, err := s.deleteInstance(context.Background(), Request{InstanceID: 100, Params: marshal(DeleteParams{DeleteStorage: true, Force: true})})
	if !errors.Is(err, domain.ErrImportedDeletion) || len(p.calls) > 0 {
		t.Fatalf("unexpected imported VM deletion result %v, calls %v", err, p.calls)
	}
}

type measuredProvisionPlatform struct{ *provisionPlatform }

func (p measuredProvisionPlatform) Execute(ctx context.Context, action string, input any) (json.RawMessage, error) {
	if action == "host" {
		return marshal(map[string]any{"memory": uint64(4 << 30), "logicalCPU": 8, "allocatedMemory": uint64(2 << 30), "allocatedCPU": 2,
			"allocations": []map[string]any{{"hostId": 3, "id": 201, "path": filepath.Join("managed", "OpenQZ-3-201"), "cpu": 2, "memory": uint64(2 << 30)}}}), nil
	}
	return p.provisionPlatform.Execute(ctx, action, input)
}

func TestFailedLaunchChargesOnlyUnallocatedRemainder(t *testing.T) {
	s, p := provisionFixture(t)
	s.Platform = measuredProvisionPlatform{p}
	record := instanceRecord{HostID: s.Config.HostID, ID: 201, State: "failed", Directory: "managed", MemoryBytes: 3 << 30, CPU: 2}
	if err := s.Ledger.db.Create(&record).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.checkCreateCapacity(context.Background(), CreateParams{CPU: 1, MemoryBytes: 1 << 30}); err != nil {
		t.Fatalf("native allocation was charged twice: %v", err)
	}
	if err := s.checkCreateCapacity(context.Background(), CreateParams{CPU: 1, MemoryBytes: 2 << 30}); err == nil {
		t.Fatal("missing 1 GiB reservation")
	}
}

func TestHostProbePreservesHyperVStartupMemory(t *testing.T) {
	for _, mib := range []int{22540, 0, -1} {
		s, platform := provisionFixture(t)
		platform.host = map[string]uint64{"memory": 64 << 30, "freeMemory": 32 << 30}
		if mib >= 0 {
			platform.host["hypervAvailableMemory"] = uint64(mib) << 20
		}
		raw, diagnostic := s.HostProbe(t.Context())
		var result struct {
			FreeMemory            uint64
			HyperVAvailableMemory *uint64
		}
		if diagnostic != "" || json.Unmarshal(raw, &result) != nil || result.FreeMemory != 32<<30 {
			t.Fatalf("unexpected probe: %s %s", raw, diagnostic)
		}
		got := result.HyperVAvailableMemory
		if mib < 0 && got != nil || mib >= 0 && (got == nil || *got != uint64(mib)<<20) {
			t.Errorf("startup memory %d MiB lost in probe: %s", mib, raw)
		}
	}
}

func TestCreateStartupMemoryBeforeReservation(t *testing.T) {
	for _, tc := range []struct {
		name               string
		freeMiB, hypervMiB int
		start              bool
		wantShortage       string
	}{
		{"balancer below OS", 13128, 5690, true, "5690 MiB"},
		{"zero is measured", 13128, 0, true, "0 MiB"},
		{"missing counter", 4096, -1, true, "4096 MiB"},
		{"physical free below balancer", 4096, 13128, true, "4096 MiB"},
		{"off does not need startup memory", 4096, 0, false, ""},
		{"exact fit", 13128, 8192, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, platform := provisionFixture(t)
			platform.host = map[string]uint64{"logicalCPU": 64, "memory": 128 << 30, "freeMemory": uint64(tc.freeMiB) << 20}
			if tc.hypervMiB >= 0 {
				platform.host["hypervAvailableMemory"] = uint64(tc.hypervMiB) << 20
			}
			ctx := context.Background()
			r := createRequest(240, 60)
			var spec CreateParams
			if err := json.Unmarshal(r.Params, &spec); err != nil {
				t.Fatal(err)
			}
			spec.Start, spec.MemoryBytes = tc.start, 8192<<20
			_, err := s.createDiskVM(ctx, r, spec, false)
			if tc.wantShortage == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantShortage) || !strings.Contains(err.Error(), "8192 MiB") {
				t.Fatalf("startup shortage not reported: %v", err)
			}
			rows, err := s.records(ctx)
			if err != nil || len(rows) != 0 || !slices.Equal(platform.calls, []string{"host"}) {
				t.Fatalf("allocated before memory preflight: records=%v calls=%v err=%v", rows, platform.calls, err)
			}
		})
	}
}

type provisionPlatform struct {
	calls      []string
	host       map[string]uint64
	vm         Observed
	failDelete bool
}

type copyingPlatform struct {
	*provisionPlatform
	service *Service
	t       *testing.T
}

func (p copyingPlatform) Execute(ctx context.Context, op string, in any) (json.RawMessage, error) {
	if op == "instance.create" {
		stream := &provisionStderr{ctx: ctx}
		_, _ = stream.Write([]byte("OQZ:copy 53687"))
		_, _ = stream.Write([]byte("0912 1073741824\r\nordinary error\n"))
		raw, err := p.service.Execute(ctx, Request{Action: "task.get", LookupTask: 752})
		var task struct {
			State    string
			Progress struct {
				Stage       string
				Done, Total uint64
			}
		}
		if err != nil || json.Unmarshal(raw, &task) != nil || task.State != "running" || task.Progress.Stage != "copy" || task.Progress.Done != 536870912 || task.Progress.Total != 1073741824 || stream.String() != "ordinary error\n" {
			p.t.Errorf("missing in-flight progress: %s, %v", raw, err)
		}
	}
	return p.provisionPlatform.Execute(ctx, op, in)
}

func TestTaskGetReportsCopyUntilCompletion(t *testing.T) {
	s, p := provisionFixture(t)
	s.Platform = copyingPlatform{p, s, t}
	if _, err := s.Execute(t.Context(), createRequest(201, 752)); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Execute(t.Context(), Request{Action: "task.get", LookupTask: 752})
	if err != nil || strings.Contains(string(raw), "progress") || !strings.Contains(string(raw), `"state":"succeeded"`) {
		t.Fatalf("stale copy: %s %v", raw, err)
	}
}

func (p *provisionPlatform) Execute(_ context.Context, action string, input any) (json.RawMessage, error) {
	p.calls = append(p.calls, action)
	switch action {
	case "host":
		if p.host != nil {
			return marshal(p.host), nil
		}
		return marshal(map[string]uint64{"instances": 1, "logicalCPU": 64, "memory": 128 << 30, "allocatedCPU": 2, "allocatedMemory": 2 << 30}), nil
	case "storage.inspect":
		request := input.(map[string]any)
		locations := []StorageLocation{}
		for _, path := range request["paths"].([]string) {
			locations = append(locations, StorageLocation{Path: path, Volume: "same-volume", Size: 100 << 30, Free: 50 << 30})
		}
		return marshal(map[string]any{"locations": locations, "used": map[string]uint64{}}), nil
	case "instance.create":
		p.vm = Observed{GUID: "d98dbd9c-b066-4f32-8358-6bebd9915aa8", Name: "new-vm", State: "Off", CPU: 2, Memory: 1 << 30}
		return marshal(p.vm), nil
	case "instance.delete":
		if p.failDelete {
			return nil, errors.New("Remove-VM: access denied")
		}
		p.vm = Observed{}
		return marshal(map[string]bool{"removed": true}), nil
	case "get":
		return marshal(p.vm), nil
	}
	return marshal(map[string]any{}), nil
}

func provisionFixture(t *testing.T) (*Service, *provisionPlatform) {
	t.Helper()
	config, ledger := fixture(t)
	root := t.TempDir()
	config.StoragePools = []StoragePool{{ID: 8, Name: "pool", Locations: []string{filepath.Join(root, "first"), filepath.Join(root, "second")}, ReserveBytes: 2 << 30}}
	platform := &provisionPlatform{}
	return &Service{Config: config, Ledger: ledger, Platform: platform}, platform
}

func createRequest(id, task host.ID) Request {
	return Request{Action: "instance.create", InstanceID: id, TaskID: task, Params: marshal(CreateParams{
		Name: "new-vm", CPU: 2, MemoryBytes: 1 << 30, SystemBytes: 20 << 30, Generation: 2, GuestOS: "linux", SystemDiskID: id + 1000,
	})}
}

func TestFailedAllocationRebuildChecksOwnershipAndStopsOnCleanupFailure(t *testing.T) {
	s, p := provisionFixture(t)
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "linux-guest.vhdx"), []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "linux-guest.vhdx.meta.json"), []byte(`{"systemId":"debian12","displayName":"Debian 12","guestOs":"linux","generation":2,"virtualSize":21474836480}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.Config.MediaRoots = []string{root}
	catalog, err := s.catalog(true)
	if err != nil {
		t.Fatal(err)
	}
	r := createRequest(202, 28)
	var spec CreateParams
	if err := json.Unmarshal(r.Params, &spec); err != nil {
		t.Fatal(err)
	}
	spec.MediaID = catalog.Items[0].ID
	b := Binding{ID: r.InstanceID, GuestOS: "linux", Disks: []DiskBinding{{ID: spec.SystemDiskID, Role: "system"}}}
	row := instanceRecord{HostID: s.Config.HostID, ID: r.InstanceID, State: "failed", Request: string(marshal(spec)), Binding: string(marshal(b))}
	if err := s.Ledger.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	changed := spec
	changed.SystemDiskID++
	if _, err := s.createDiskVM(ctx, r, changed, true); err == nil || len(p.calls) != 0 {
		t.Fatal("mismatched allocation touched native VM")
	}
	p.failDelete = true
	if _, err := s.createDiskVM(ctx, r, spec, true); err == nil || !slices.Equal(p.calls, []string{"instance.delete.check", "instance.delete"}) {
		t.Fatalf("cleanup failure: %v %v", err, p.calls)
	}
	p.calls = nil
	p.failDelete = false
	if _, err := s.createDiskVM(ctx, r, spec, true); err != nil || !slices.Equal(p.calls, []string{"instance.delete.check", "instance.delete", "instance.create"}) {
		t.Fatalf("retry: %v %v", err, p.calls)
	}
	got, err := s.binding(ctx, r.InstanceID)
	if err != nil || got.VMID != p.vm.GUID || got.Disks[0].ID != spec.SystemDiskID {
		t.Fatalf("binding: %v %v", got, err)
	}
}

func TestProvisioningReservesSharedVolumeAndPersistsBinding(t *testing.T) {
	s, platform := provisionFixture(t)
	ctx := context.Background()
	r := createRequest(200, 10)
	first, err := s.Execute(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	count := len(platform.calls)
	replayed, err := s.Execute(ctx, r)
	if err != nil || string(first) != string(replayed) || len(platform.calls) != count {
		t.Fatalf("creation replay performed native work: %s %v", replayed, err)
	}
	locations, err := s.storageLocations(ctx)
	if err != nil || len(locations) != 2 {
		t.Fatalf("storage locations: %+v %v", locations, err)
	}
	for _, location := range locations {
		if location.Available != 28<<30 {
			t.Fatalf("shared-volume reservation was lost: %+v", location)
		}
	}
	restarted := &Service{Config: s.Config, Ledger: s.Ledger, Platform: platform}
	binding, err := restarted.binding(ctx, 200)
	if err != nil || binding.VMID != platform.vm.GUID {
		t.Fatalf("created binding did not survive restart: %+v %v", binding, err)
	}
	tooLarge := createRequest(201, 11)
	tooLarge.Params = marshal(CreateParams{Name: "large", CPU: 2, MemoryBytes: 1 << 30, SystemBytes: 29 << 30, Generation: 2, GuestOS: "linux", SystemDiskID: 1201})
	if _, err := s.Execute(ctx, tooLarge); err == nil {
		t.Fatal("creation exceeded the shared volume's remaining capacity")
	}
}

func TestDeleteFailureResumesAndRetainedDisksKeepTheirReservation(t *testing.T) {
	s, platform := provisionFixture(t)
	ctx := context.Background()
	if _, err := s.Execute(ctx, createRequest(200, 10)); err != nil {
		t.Fatal(err)
	}
	request := Request{Action: "instance.delete", InstanceID: 200, TaskID: 12, Params: marshal(DeleteParams{})}
	platform.failDelete = true
	if _, err := s.Execute(ctx, request); err == nil {
		t.Fatal("native deletion failure was hidden")
	}
	records, _ := s.records(ctx)
	if len(records) != 1 || records[0].State != "deleting" || records[0].Error != "Remove-VM: access denied" {
		t.Fatalf("cleanup progress/error was lost: %+v", records)
	}
	platform.failDelete = false
	request.TaskID++
	if _, err := s.Execute(ctx, request); err != nil {
		t.Fatal(err)
	}
	locations, _ := s.storageLocations(ctx)
	if locations[0].Available != 28<<30 {
		t.Fatal("retained disks released their reservation")
	}
	request.TaskID++
	request.Params = marshal(DeleteParams{DeleteStorage: true})
	if _, err := s.Execute(ctx, request); err != nil {
		t.Fatal(err)
	}
	locations, _ = s.storageLocations(ctx)
	if locations[0].Available != 48<<30 {
		t.Fatal("deleted disks kept their reservation")
	}
	if _, err := s.binding(ctx, 200); err == nil {
		t.Fatal("deleted VM retained an active binding")
	}
	if _, err := s.Execute(ctx, createRequest(200, 20)); err == nil {
		t.Fatal("deleted instance ID was reused")
	}
}

func TestDeleteRequiresOwnedRecord(t *testing.T) {
	s, platform := provisionFixture(t)
	_, err := s.Execute(context.Background(), Request{Action: "instance.delete", InstanceID: 100, TaskID: 30, Params: marshal(DeleteParams{DeleteStorage: true})})
	if err == nil || len(platform.calls) != 0 {
		t.Fatalf("configured existing VM reached native deletion: %v %+v", err, platform.calls)
	}
}

func TestPVEPlacementDoesNotSpendFreeSpaceTwice(t *testing.T) {
	s := Service{Config: Config{VSOCK: map[string]string{}, StoragePools: []StoragePool{{ID: 1, Kind: "system"}, {ID: 2, Kind: "data"}}}}
	spec := CreateParams{StoragePoolID: 1, SystemBytes: 30 << 30, DataBytes: 35 << 30}
	rows := []StorageLocation{
		{Kind: "system", PoolID: 1, Device: "shared", Path: "os", Free: 70 << 30, Reserve: 10 << 30, Available: 60 << 30},
		{Kind: "data", PoolID: 2, Device: "shared", Path: "data1", Free: 70 << 30, Available: 70 << 30},
	}
	if _, _, err := s.chooseStorage(rows, spec); err == nil {
		t.Fatal("two directories exceeded shared physical capacity")
	}
	rows = append(rows, StorageLocation{Kind: "data", PoolID: 2, Device: "other", Path: "data2", Free: 40 << 30, Available: 40 << 30})
	system, data, err := s.chooseStorage(rows, spec)
	if err != nil || system.Path != "os" || data.Path != "data2" {
		t.Fatalf("alternate device: %+v %q %v", system, data.Path, err)
	}
}
func TestProvisioningPersistsDistinctNATAndVPCNetworks(t *testing.T) {
	s, _ := provisionFixture(t)
	s.Config.Networks = []HostNetwork{
		{ID: 10, Name: "nat", Switch: "nat-switch", Role: host.NATNetwork, NATPool: "192.168.9.0/24"},
		{ID: 11, Name: "vpc", Switch: "vpc-switch", Role: host.VPCNetwork},
	}
	request := createRequest(220, 21)
	var p CreateParams
	if err := json.Unmarshal(request.Params, &p); err != nil {
		t.Fatal(err)
	}
	p.Networks = []CreateNetwork{{NetworkID: 10, AttachmentID: 110}, {NetworkID: 11, AttachmentID: 111}}
	request.Params = marshal(p)
	if _, err := s.Execute(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	b, err := s.binding(context.Background(), 220)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.NICs) != 2 || b.NICs[0].Role != host.NATNetwork || b.NICs[0].NATPool != "192.168.9.0/24" || b.NICs[1].Role != host.VPCNetwork || b.NICs[1].NATPool != "" || b.NICs[0].MAC == b.NICs[1].MAC {
		t.Fatalf("incorrect NIC bindings: %+v", b.NICs)
	}
}
