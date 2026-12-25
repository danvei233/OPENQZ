package pve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/storage"
	"openqz/domain"
)

func TestManagedReinstallKeepsSizeAndCommitsGuestOSUnderLock(t *testing.T) {
	testReinstall(t, false)
}

func TestImportedReinstallKeepsSizeAndCommitsGuestOSUnderLock(t *testing.T) {
	testReinstall(t, true)
}

func testReinstall(t *testing.T, imported bool) {
	ctx := t.Context()
	node := testStorageNode(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Node: "test", Provision: &Provisioning{First: 201, Last: 205, Store: "large", Templates: root}}
	p, _, err := New(ctx, cfg, 1, node.run)
	if err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = p.Attach(ctx, db.DB()); err != nil {
		t.Fatal(err)
	}
	r, err := p.reserve(ctx, allocation{InstanceID: 12, Config: hyperv.CreateParams{GuestOS: "linux", SystemBytes: 40 << 30}}, "large", "")
	if err != nil {
		t.Fatal(err)
	}
	m := r.Machine
	if imported {
		if err = p.db.Delete(&r).Error; err != nil {
			t.Fatal(err)
		}
		p.cfg.Machines = []Machine{m}
	}
	node.config = config{"description": "openqz-" + m.UUID, "smbios1": "uuid=" + m.UUID, "args": "-device vhost-vsock-pci,guest-cid=" + p.resolveCID(m.UUID), "digest": "digest",
		"scsi0": "large:201/vm-201-disk-0.qcow2,size=40G"}
	dst := filepath.Join(node.dirs["large"], "images", "201", "vm-201-disk-0.qcow2")
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("linux"), 0600); err != nil {
		t.Fatal(err)
	}
	vm, err := p.current(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	plan := hyperv.ReinstallPlan{Binding: hyperv.Binding{ID: m.ID, VMID: m.UUID, GuestOS: m.OS}, Disk: vm.Disks[0], Generation: 1, GuestOS: "windows"}
	fail := true
	plan.Commit = func(update func(*gorm.DB) error) error {
		if node.config.text("lock") != "backup" {
			t.Fatal("released lock before committing Guest binding")
		}
		return p.db.Transaction(func(tx *gorm.DB) error {
			if imported {
				if update != nil {
					t.Fatal("static binding must not update dynamic reservations")
				}
			} else {
				if err := update(tx); err != nil {
					return err
				}
			}
			if fail {
				return domain.ErrGuestBinding
			}
			return nil
		})
	}
	resized := false
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "qm" && args[0] == "set" && args[2] == "--delete" && args[3] == "localtime" {
			delete(node.config, "localtime")
			return nil, nil
		}
		if name == "qm" && args[0] == "set" && args[2] == "--localtime" {
			node.config["localtime"] = args[3]
			return nil, nil
		}
		if name == "qemu-img" {
			switch args[0] {
			case "info":
				return []byte(`{"virtual-size":32212254720}`), nil
			case "convert":
				return nil, os.WriteFile(args[len(args)-1], []byte(plan.GuestOS), 0600)
			case "resize":
				resized = args[len(args)-1] == "42949672960"
				return nil, nil
			case "check":
				return nil, nil
			}
		}
		return node.run(ctx, name, args...)
	}
	for _, target := range []string{"windows", "windows", "linux"} {
		plan.Path = filepath.Join(root, target+"-guest.qcow2")
		if err := os.WriteFile(plan.Path, []byte(target), 0600); err != nil {
			t.Fatal(err)
		}
		plan.GuestOS = target
		resized = false
		_, err := p.ReinstallDisk(ctx, plan)
		want := target
		if fail {
			if !errors.Is(err, domain.ErrGuestBinding) {
				t.Fatalf("unexpected error: %v", err)
			}
			want = "linux"
		} else if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(dst)
		current, _ := p.machine(m.UUID)
		var saved reservation
		if err != nil || string(got) != want || !resized || !imported && (p.db.Take(&saved).Error != nil || saved.OS != want) || current.OS != want ||
			node.config.text("lock") != "" || (node.config.text("localtime") == "1") != (want == "windows") {
			t.Fatalf("disk=%s resized=%v DB=%s runtime=%s config=%v err=%v", got, resized, saved.OS, current.OS, node.config, err)
		}
		plan.Binding.GuestOS = want
		fail = false
	}
}
