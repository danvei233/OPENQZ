package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"openqz/domain"
)

type placementPlatform struct {
	*provisionPlatform
	callsByAction map[string]map[string]any
}

func TestRemovedDirectoriesDrainUntilLastDiskIsDeleted(t *testing.T) {
	s, _ := provisionFixture(t)
	ctx := t.Context()
	pool := s.Config.StoragePools[0]
	old, next := pool.Locations[0], pool.Locations[1]
	data := t.TempDir()
	rows := []instanceRecord{
		{HostID: s.HostID(), ID: 900, State: "ready", PoolID: 8, Location: old, Bytes: 12 << 30, DataPoolID: 9, DataLocation: data, DataBytes: 4 << 30},
		{HostID: s.HostID(), ID: 901, State: "retained", PoolID: 8, Location: old, Bytes: 5 << 30},
	}
	if err := s.Ledger.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	pool.Locations = []string{next}
	pool.LimitBytes = 33 << 30
	s.Config.StoragePools = []StoragePool{pool}
	check := func(count int, available uint64) {
		t.Helper()
		locations, err := s.storageLocations(ctx)
		if err != nil || len(locations) != count || locations[0].Available != available {
			t.Fatalf("lost an active disk or its pool charge: %+v %v", locations, err)
		}
		for _, row := range locations[1:] {
			if row.Provisionable == nil || *row.Provisionable || row.Available != 0 {
				t.Fatalf("removed path offers capacity: %+v", row)
			}
		}
		system, _, err := s.chooseStorage(locations, CreateParams{SystemBytes: 10 << 30})
		if err != nil || system.Path != next {
			t.Fatalf("wrong placement: %v %v", system, err)
		}
	}
	check(3, 20<<30)
	for idx, id := range []int{900, 901} {
		if err := s.Ledger.db.Model(&instanceRecord{}).Where("id = ?", id).Update("state", "deleted").Error; err != nil {
			t.Fatal(err)
		}
		check(2-idx, []uint64{28 << 30, 33 << 30}[idx])
	}
}

func (p placementPlatform) Execute(ctx context.Context, action string, input any) (json.RawMessage, error) {
	if m, ok := input.(map[string]any); ok {
		p.callsByAction[action] = m
	}
	return p.provisionPlatform.Execute(ctx, action, input)
}

func TestHyperVSplitLifecycle(t *testing.T) {
	s, fake := provisionFixture(t)
	ctx := context.Background()
	platform := placementPlatform{fake, map[string]map[string]any{}}
	s.Platform = platform
	osDir, dataDir := s.Config.StoragePools[0].Locations[0], s.Config.StoragePools[0].Locations[1]
	s.Config.StoragePools = []StoragePool{
		{ID: 7, Kind: "backup", Locations: []string{t.TempDir()}},
		{ID: 8, Kind: "system", Locations: []string{osDir}, LimitBytes: 20 << 30},
		{ID: 9, Kind: "data", Locations: []string{dataDir}, LimitBytes: 25 << 30},
	}
	r := createRequest(200, 10)
	var spec CreateParams
	if err := json.Unmarshal(r.Params, &spec); err != nil {
		t.Fatal(err)
	}
	spec.DataDiskID, spec.DataBytes = 1201, 15<<30
	r.Params = marshal(spec)
	if _, err := s.Execute(ctx, r); err != nil {
		t.Fatal(err)
	}
	create := platform.callsByAction["instance.create"]
	if create["location"] != osDir || create["dataLocation"] != dataDir {
		t.Fatalf("wrong disk placement: %+v", create)
	}
	s = &Service{Config: s.Config, Ledger: s.Ledger, Platform: platform}
	check := func(system, data uint64) {
		t.Helper()
		rows, err := s.storageLocations(ctx)
		if err != nil || len(rows) != 3 || rows[1].Allocated != system || rows[2].Allocated != data ||
			rows[1].Available != 20<<30-system || rows[2].Available != 25<<30-data ||
			rows[1].Reserved != system+data || rows[2].Reserved != system+data {
			t.Fatalf("wrong reservations: %+v %v", rows, err)
		}
	}
	check(20<<30, 15<<30)
	b, err := s.binding(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	fake.vm.Disks = []Disk{{Slot: b.Disks[0].Slot, Size: spec.SystemBytes}, {Slot: b.Disks[1].Slot, Size: spec.DataBytes}}
	if err := s.reserveDiskGrowth(ctx, b, spec.DataDiskID, 26<<30); !errors.Is(err, domain.ErrStorageGrowth) {
		t.Fatalf("data limit: %v", err)
	}
	if err := s.reserveDiskGrowth(ctx, b, spec.DataDiskID, 22<<30); err != nil {
		t.Fatal(err)
	}
	if err := s.reserveDiskGrowth(ctx, b, spec.SystemDiskID, 21<<30); !errors.Is(err, domain.ErrStorageGrowth) {
		t.Fatalf("system limit: %v", err)
	}
	check(20<<30, 22<<30)
	if _, err = s.deleteInstance(ctx, Request{InstanceID: 200, Params: marshal(DeleteParams{})}); err != nil {
		t.Fatal(err)
	}
	check(20<<30, 22<<30)
	if _, err = s.deleteInstance(ctx, Request{InstanceID: 200, Params: marshal(DeleteParams{DeleteStorage: true})}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"instance.delete.check", "instance.delete"} {
		if platform.callsByAction[op]["dataLocation"] != dataDir {
			t.Fatalf("%s missing data storage", op)
		}
	}
	check(0, 0)
}

func TestHyperVDataPoolIsNotOptionalWhenConfigured(t *testing.T) {
	s, _ := provisionFixture(t)
	spec := CreateParams{SystemBytes: 10 << 30, DataBytes: 12 << 30}
	ctx := context.Background()
	rows, err := s.storageLocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, data, err := s.chooseStorage(rows, spec); err != nil || data.Path != "" {
		t.Fatalf("no dedicated pool: %v %v", data, err)
	}
	for _, tc := range []struct{ limit, size uint64 }{{11, 12}, {60, 39}} {
		s.Config.StoragePools = s.Config.StoragePools[:1]
		s.Config.StoragePools = append(s.Config.StoragePools, StoragePool{ID: 9, Kind: "data", Locations: []string{t.TempDir()}, LimitBytes: tc.limit << 30})
		rows, err = s.storageLocations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec.DataBytes = tc.size << 30
		if _, _, err := s.chooseStorage(rows, spec); err == nil || !strings.Contains(err.Error(), "数据盘") {
			t.Fatalf("expected data capacity error (%+v), got %v", tc, err)
		}
	}
}

func TestMultiSourcePlacementBreaksQuotaTies(t *testing.T) {
	for _, pve := range []bool{false, true} {
		s := Service{Config: Config{StoragePools: []StoragePool{{ID: 8, Kind: "system"}, {ID: 9, Kind: "data"}}}}
		if pve {
			s.Config.VSOCK = map[string]string{}
		}
		rows := []StorageLocation{}
		for i, kind := range []string{"system", "data"} {
			for j, path := range []string{"busy", "idle"} {
				rows = append(rows, StorageLocation{PoolID: s.Config.StoragePools[i].ID, Kind: kind, Path: filepath.Join(kind, path), Available: 30 << 30, Allocated: uint64(1-j) << 30})
			}
		}
		system, data, err := s.chooseStorage(rows, CreateParams{SystemBytes: 10 << 30, DataBytes: 10 << 30})
		if err != nil || filepath.Base(system.Path) != "idle" || filepath.Base(data.Path) != "idle" {
			t.Errorf("pve=%t: %+v %q %v", pve, system, data.Path, err)
		}
	}
}

func TestSystemPlacementPrefersFastEligibleSource(t *testing.T) {
	s := Service{Config: Config{StoragePools: []StoragePool{{ID: 8, Kind: "system"}, {ID: 9, Kind: "data"}}}}
	rows := []StorageLocation{
		{Kind: "system", PoolID: 8, Path: "raid", Available: 140, Free: 160, Device: "a"},
		{Kind: "system", PoolID: 8, Path: "nvme", Available: 100, Free: 120, Device: "b", SolidState: true},
		{Kind: "system", PoolID: 7, Path: "other", Available: 500, Free: 500, Device: "c", SolidState: true},
		{Kind: "data", PoolID: 9, Path: "data", Available: 100, Free: 120, Device: "b"},
	}
	for _, tc := range []struct {
		size uint64
		want string
	}{{40, "nvme"}, {90, "raid"}, {101, "raid"}} {
		os, data, err := s.chooseStorage(rows, CreateParams{StoragePoolID: 8, SystemBytes: tc.size, DataBytes: 40})
		if err != nil || os.Path != tc.want || data.Path != "data" {
			t.Fatalf("size %d: got %q, %q, %v", tc.size, os.Path, data.Path, err)
		}
	}
}
