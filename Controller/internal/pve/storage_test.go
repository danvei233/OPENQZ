package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/storage"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type storageNode struct {
	dirs    map[string]string
	config  config
	created []string
}

func testStorageNode(t *testing.T) *storageNode {
	t.Helper()
	node := &storageNode{dirs: map[string]string{}}
	for _, name := range []string{"small", "large", "data", "archive", "Ventoy", "cloudInit"} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		node.dirs[name] = dir
	}
	return node
}

func (n *storageNode) run(_ context.Context, name string, args ...string) ([]byte, error) {
	if name == "qm" && args[0] == "create" {
		n.created = args
		arg := func(key string) string { return args[slices.Index(args, key)+1] }
		n.config = config{"description": arg("--description"), "smbios1": arg("--smbios1"), "args": arg("--args"), "digest": "digest",
			"scsi0": "large:201/vm-201-disk-0.qcow2,size=20G", "scsi1": "data:201/vm-201-disk-0.qcow2,size=40G"}
		return nil, nil
	}
	if name == "qm" && args[0] == "set" && args[2] == "--vmstatestorage" {
		n.config["vmstatestorage"] = args[3]
		return nil, nil
	}
	if name == "qm" && args[0] == "set" && args[2] == "--lock" {
		n.config["lock"] = args[3]
		return nil, nil
	}
	if name == "qm" && args[0] == "unlock" {
		delete(n.config, "lock")
		return nil, nil
	}
	if name == "qemu-img" && args[0] == "convert" {
		return nil, os.WriteFile(args[len(args)-1], []byte("cold backup"), 0600)
	}
	if name == "pvesh" {
		switch args[1] {
		case "/storage":
			var stores []map[string]string
			for store, dir := range n.dirs {
				content := "images,backup"
				if store == "Ventoy" {
					content = "iso"
				}
				stores = append(stores, map[string]string{"storage": store, "type": "dir", "path": dir, "content": content})
			}
			return json.Marshal(stores)
		case "/nodes/test/storage":
			var stats []pool
			for store := range n.dirs {
				v := pool{Storage: store, Total: 200 << 30, Avail: 180 << 30, Active: 1}
				if store == "small" {
					v.Avail = 10 << 30
				}
				stats = append(stats, v)
			}
			return json.Marshal(stats)
		case "/nodes/test/qemu":
			if n.config != nil {
				return []byte(`[{"vmid":201,"status":"stopped"}]`), nil
			}
			return []byte("[]"), nil
		case "/nodes/test/network", "/cluster/resources", "/nodes/test/qemu/201/snapshot":
			return []byte("[]"), nil
		case "/nodes/test/status":
			return []byte(`{"cpuinfo":{"cpus":16},"memory":{"total":17179869184}}`), nil
		case "/nodes/test/qemu/201/config":
			return json.Marshal(n.config)
		case "/nodes/test/qemu/201/status/current":
			return []byte(`{"vmid":201,"status":"stopped"}`), nil
		}
	}
	return nil, fmt.Errorf("unexpected command: %s %v", name, args)
}

func TestLegacyPoolsAndInventoryScope(t *testing.T) {
	ctx := context.Background()
	node := testStorageNode(t)
	cfg := Config{Node: "test", Provision: &Provisioning{First: 201, Last: 205, Store: "large", Templates: t.TempDir()}, Backup: "large"}
	p, conf, err := New(ctx, cfg, 1, node.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(conf.StoragePools) != 2 || conf.StoragePools[0].ID != stableID("large") || conf.StoragePools[0].Name == "large" || conf.StoragePools[1].Kind != "backup" || conf.BackupRoot != filepath.Join(node.dirs["large"], "openqz-pve") {
		t.Fatalf("legacy storage %+v", conf.StoragePools)
	}
	if system, _, err := p.diskStores(allocation{Location: "large:"}); err != nil || system != "large" {
		t.Fatalf("legacy placement: %q %v", system, err)
	}
	for _, op := range []string{"host", "storage.pools", "storage.discover"} {
		raw, err := p.Execute(ctx, op, nil)
		if err != nil || strings.Contains(string(raw), "Ventoy") || strings.Contains(string(raw), "cloudInit") {
			t.Fatalf("%s exposed an unrelated store: %s %v", op, raw, err)
		}
	}
	cfg.StoragePools = []hyperv.StoragePool{{ID: 9, Name: "invalid", Kind: "system", Locations: []string{node.dirs["Ventoy"]}}}
	if err := p.NormalizeStorage(&cfg); err == nil {
		t.Fatal("accepted an ISO-only disk target")
	}
	cfg.StoragePools = nil
	if err := p.NormalizeStorage(&cfg); err != nil || cfg.Provision.Store != "" || cfg.Backup != "" {
		t.Fatal("empty edit retained legacy defaults")
	}
}

func TestPVEPlacementReservesBothDiskPools(t *testing.T) {
	ctx := context.Background()
	node := testStorageNode(t)
	dirs := node.dirs
	cfg := Config{Node: "test", Provision: &Provisioning{First: 201, Last: 205, Templates: t.TempDir()}, StoragePools: []hyperv.StoragePool{
		{ID: 4, Name: "OS", Kind: "system", Locations: []string{dirs["small"], dirs["large"]}, ReserveBytes: 2 << 30, LimitBytes: 30 << 30},
		{ID: 5, Name: "Data", Kind: "data", Locations: []string{dirs["data"]}, LimitBytes: 41 << 30},
		{ID: 6, Name: "Snapshots", Kind: "snapshot", Locations: []string{dirs["small"], dirs["archive"]}},
		{ID: 7, Name: "Backup", Kind: "backup", Locations: []string{dirs["small"], dirs["archive"]}},
	}}
	p, conf, err := New(ctx, cfg, 1, node.run)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.NormalizeStorage(&cfg); err != nil || cfg.Provision.Store != "small" {
		t.Fatalf("compatibility: %+v %v", cfg.Provision, err)
	}
	db, err := storage.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ledger, err := hyperv.OpenLedger(db.DB(), conf)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Attach(ctx, db.DB()); err != nil {
		t.Fatal(err)
	}
	s := &hyperv.Service{Config: conf, Platform: p, Ledger: ledger}
	initial, err := p.storage(ctx)
	if err != nil || len(initial) != 7 || initial[0].Available != 8<<30 {
		t.Fatalf("reserve ignored: %+v %v", initial, err)
	}
	call := func(op string, id host.ID, v any) error {
		params, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Execute(ctx, hyperv.Request{Action: op, InstanceID: 12, TaskID: id, Params: params})
		return err
	}
	spec := hyperv.CreateParams{Name: "test-vm", CPU: 2, Generation: 2, MemoryBytes: 1 << 30, GuestOS: "linux", StoragePoolID: 4, SystemDiskID: 101, DataDiskID: 102, SystemBytes: 20 << 30, DataBytes: 40 << 30}
	if err := call("instance.create", 1, spec); err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(node.created, " ")
	if !strings.Contains(cmd, "--scsi0 large:20,format=qcow2") || !strings.Contains(cmd, "--scsi1 data:40,format=qcow2") {
		t.Fatal(cmd)
	}
	rows, err := p.storage(ctx)
	if err != nil || len(rows) != 7 || rows[0].Available > 8<<30 || rows[1].Available != 10<<30 || rows[2].Available != 1<<30 {
		t.Fatalf("physical reserve, pool-wide limit or deduplication failed: %+v %v", rows, err)
	}
	if err := call("disk.edit", 2, map[string]uint64{"volumeId": 102, "sizeBytes": 42 << 30}); !errors.Is(err, domain.ErrStorageGrowth) {
		t.Fatalf("data disk grew against the wrong pool: %v", err)
	}
	m := p.allMachines()[0]
	if err := p.placeVMState(ctx, m, 8<<30); err != nil || node.config.text("vmstatestorage") != "archive" {
		t.Fatalf("memory state target: %+v %v", node.config, err)
	}
	for _, store := range []string{"large", "data"} {
		path := filepath.Join(dirs[store], "images", "201", "vm-201-disk-0.qcow2")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("disk"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := call("backup.create", 3, map[string]int{"id": 12}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dirs["archive"], "openqz-pve"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("backup destination: %v %v", entries, err)
	}
	if err := call("backup.verify", 4, map[string]int{"id": 12}); err != nil {
		t.Fatal(err)
	}
	cfg.StoragePools = slices.Delete(slices.Clone(cfg.StoragePools), 1, 2)
	if err := p.ApplySettings(ctx, cfg, &conf, func() error { t.Fatal("persisted occupied data pool removal"); return nil }); err == nil {
		t.Fatal("removed occupied data pool")
	}
}
