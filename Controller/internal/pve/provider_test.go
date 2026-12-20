package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openqz/domain"
)

func TestSnapshotMemoryOnlyForRunningGuest(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		status  string
		memory  bool
	}{
		{false, "running", false}, {true, "stopped", false}, {true, "running", true},
	} {
		p, m, c, _ := fixture(t)
		p.cfg.SnapshotVMState = tc.enabled
		created := false
		p.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "qm" {
				created = true
				if strings.Contains(strings.Join(args, " "), "--vmstate 1") != tc.memory {
					t.Fatalf("snapshot %+v: %v", tc, args)
				}
				return nil, nil
			}
			if strings.HasSuffix(args[1], "/status/current") {
				return json.Marshal(map[string]string{"status": tc.status})
			}
			if strings.HasSuffix(args[1], "/config") {
				return json.Marshal(c)
			}
			if strings.HasSuffix(args[1], "/snapshot") {
				return []byte(`[{"name":"openqz-123"}]`), nil
			}
			return nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		if _, e := p.snapshot(context.Background(), m, "snapshot.create", input{Label: "openqz-123 test"}); e != nil || !created {
			t.Fatalf("%+v: %v", tc, e)
		}
	}
}

func TestTemplateRootsMatchRecursiveCatalog(t *testing.T) {
	root := t.TempDir()
	for _, sub := range []string{"main", "extra/linux", "extra-old"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Provision: &Provisioning{Templates: filepath.Join(root, "main")}, ExtraTemplates: []string{filepath.Join(root, "extra")}}
	if !c.allowsTemplate(filepath.Join(root, "extra", "linux", "debian-guest.qcow2")) || c.allowsTemplate(filepath.Join(root, "extra-old", "debian-guest.qcow2")) {
		t.Fatal("unexpected template scope")
	}
}

func fixture(t *testing.T) (*Provider, Machine, *config, *int) {
	t.Helper()
	m := Machine{ID: 44, VMID: 200, UUID: "27618eca-fb35-4cea-b712-9c5e1eaacfef", CID: 200, OS: "linux", System: "scsi0"}
	c := config{"smbios1": "uuid=" + m.UUID, "args": "-device vhost-vsock-pci,guest-cid=200", "scsi0": "os:200/vm-200-disk-0.qcow2,size=32G,iops_rd=3400", "net0": "virtio=02:00:00:00:01:02,bridge=vmbr0,rate=2.5", "net1": "bad-mac", "ide0": "none,media=cdrom", "boot": "order=scsi0;ide0"}
	reads := 0
	p, conf, e := New(context.Background(), Config{Node: "test", Machines: []Machine{m}}, 2, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "pvesh" {
			t.Fatalf("unexpected mutation %s %v", name, args)
		}
		if strings.HasSuffix(args[1], "/config") {
			reads++
			return json.Marshal(c)
		}
		if strings.HasSuffix(args[1], "/network") {
			return []byte(`[{"iface":"vmbr0","type":"bridge","gateway":"192.0.2.1"}]`), nil
		}
		return []byte(`[]`), nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if len(conf.Instances) != 1 || len(conf.Instances[0].NICs) != 1 || conf.ResolveCID(m.UUID) != "200" {
		t.Fatal("lost identity")
	}
	return p, m, &c, &reads
}
func TestReusedVMIDRejectedDespiteCache(t *testing.T) {
	p, m, c, reads := fixture(t)
	ctx := context.Background()
	for range 2 {
		if _, e := p.machineConfig(ctx, m, true); e != nil {
			t.Fatal(e)
		}
	}
	if *reads != 2 {
		t.Fatalf("reads=%d", *reads)
	}
	for _, bad := range []string{"", "-device vhost-vsock-pci,guest-cid=201", fmt.Sprintf("%s -device vhost-vsock-pci,guest-cid=201", c.text("args"))} {
		(*c)["args"] = bad
		if err := p.VerifyPeer(ctx, m.UUID, "200"); !errors.Is(err, domain.ErrPVEIdentity) {
			t.Fatalf("accepted args %q: %v", bad, err)
		}
	}
	(*c)["args"] = "-device vhost-vsock-pci,guest-cid=200"
	(*c)["smbios1"] = "uuid=11111111-1111-1111-1111-111111111111"
	if e := p.qm(ctx, m, "关机", "stop"); !errors.Is(e, domain.ErrPVEIdentity) {
		t.Fatal(e)
	}
	p.Refresh()
	if _, e := p.machineConfig(ctx, m, true); !errors.Is(e, domain.ErrPVEIdentity) {
		t.Fatal(e)
	}
}

func TestForwardingKeepsPublicBridgeAndValidatesPairs(t *testing.T) {
	f := &Forwarding{Bridge: "vmbr0", NATInterface: "wan1", NATPool: "192.0.2.0/24", RescueIP: "192.0.2.20", ForwardAddress: "nat.example.org", ForwardPortStart: 40001, ForwardPortEnd: 41001, VsockPortStart: 51001, VsockPortEnd: 52001}
	cfg := Config{Node: "test", Forwarding: f}
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if strings.HasSuffix(args[1], "/network") {
			return []byte(`[{"iface":"vmbr0","type":"bridge","gateway":"192.0.2.1"}]`), nil
		}
		return []byte(`[]`), nil
	}
	_, c, err := New(context.Background(), cfg, 2, run)
	if err != nil || len(c.Networks) != 2 || c.Networks[0].ID != stableID("vmbr0") || c.Networks[0].Role != "public" || c.Networks[1].Role != "nat" || c.Networks[1].NATPool != f.NATPool {
		t.Fatalf("network catalog %+v: %v", c.Networks, err)
	}
	f.VsockPortEnd--
	if err := cfg.validate(); err == nil {
		t.Fatal("accepted unequal port pools")
	}
}
func TestObservationAndDiskLimits(t *testing.T) {
	p, m, c, _ := fixture(t)
	v := observe(m, *c, stat{Status: "running"})
	if len(v.Disks) != 1 || len(v.DVDs) != 1 || v.Disks[0].Size != 32<<30 || v.Disks[0].MaximumIOPS != 3400 || v.NICs[0].Egress != 20000000 || v.State != "Running" {
		t.Fatalf("%+v", v)
	}
	target := uint64(16 << 30)
	if _, err := p.execute(context.Background(), "disk.edit", input{VMID: m.UUID, Slot: v.Disks[0].Slot, Size: &target}); err == nil {
		t.Fatal("shrink accepted")
	}
	if _, err := p.localDisk(m, "os:201/vm-201-disk-0.qcow2"); err == nil {
		t.Fatal("foreign disk accepted")
	}
	if _, err := p.localDisk(m, "os:200/../../unsafe.qcow2"); err == nil {
		t.Fatal("unsafe path accepted")
	}
}
func TestRejectDuplicateCIDAndExternalDisk(t *testing.T) {
	p, m, c, _ := fixture(t)
	another := m
	another.ID++
	another.VMID++
	another.UUID = "938af991-5963-4c99-a0dd-cf25be7d8c99"
	cfg := p.cfg
	cfg.Machines = append(cfg.Machines, another)
	if err := cfg.validate(); !errors.Is(err, domain.ErrPVEIdentity) {
		t.Fatal(err)
	}
	(*c)["description"] = "openqz-" + m.UUID
	(*c)["scsi1"] = "os:201/vm-201-disk-0.qcow2,size=10G"
	if e := p.checkOwned(context.Background(), reservation{Machine: m, Store: "os"}); !errors.Is(e, domain.ErrPVEDelete) {
		t.Fatal(e)
	}
}
