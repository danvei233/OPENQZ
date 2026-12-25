package pve

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/storage"
)

func TestDataCreationReceiptRequiresFreshWindowsAllocation(t *testing.T) {
	for _, os := range []string{"windows", "linux"} {
		t.Run(os, func(t *testing.T) {
			node := testStorageNode(t)
			cfg := Config{Node: "test", Provision: &Provisioning{First: 201, Last: 205, Templates: t.TempDir()}, StoragePools: []hyperv.StoragePool{
				{ID: 4, Name: "OS", Kind: "system", Locations: []string{node.dirs["large"]}},
				{ID: 5, Name: "Data", Kind: "data", Locations: []string{node.dirs["data"]}},
			}}
			run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "qm" && args[0] == "resize" {
					node.config["scsi0"] = "large:201/vm-201-disk-0.qcow2,size=30G"
					return nil, nil
				}
				return node.run(ctx, name, args...)
			}
			p, _, err := New(t.Context(), cfg, 1, run)
			if err != nil {
				t.Fatal(err)
			}
			db, err := storage.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err = p.Attach(t.Context(), db.DB()); err != nil {
				t.Fatal(err)
			}
			q := allocation{InstanceID: 12, Location: node.dirs["large"], DataLocation: node.dirs["data"], Binding: hyperv.Binding{ID: 12},
				Config: hyperv.CreateParams{Name: "test-vm", CPU: 2, Generation: 2, MemoryBytes: 1 << 30, GuestOS: os, StoragePoolID: 4, SystemDiskID: 101, DataDiskID: 102, SystemBytes: 30 << 30, DataBytes: 40 << 30}}
			for attempt := range 2 {
				raw, err := p.Execute(t.Context(), "instance.create", q)
				if err != nil {
					t.Fatal(err)
				}
				var got struct{ CreatedDataPath string }
				if err = json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				want := ""
				if os == "windows" && attempt == 0 {
					want = "data:201/vm-201-disk-0.qcow2"
				}
				if got.CreatedDataPath != want {
					t.Fatalf("attempt %d: got allocation %q, want %q", attempt, got.CreatedDataPath, want)
				}
			}
		})
	}
}
