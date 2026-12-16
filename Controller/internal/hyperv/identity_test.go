package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (Config, *Ledger) {
	t.Helper()
	c := Config{HostID: 3, Instances: []Binding{{ID: 100, VMID: "8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4", GuestOS: "windows", NICs: []NICBinding{{ID: 30, MAC: "0050565820D2", Role: host.NATNetwork, NATPool: "192.168.9.0/24"}}}}}
	if e := c.Validate(); e != nil {
		t.Fatal(e)
	}
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "vms.sqlite")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		t.Fatal(e)
	}
	conn, _ := db.DB()
	t.Cleanup(func() { conn.Close() })
	l, e := OpenLedger(db, c)
	if e != nil {
		t.Fatal(e)
	}
	return c, l
}
func TestBindingCannotMoveToDifferentVM(t *testing.T) {
	c, l := fixture(t)
	c.Instances[0].VMID = "16d5f1f0-18da-428e-88e4-e74758af00c8"
	if _, e := OpenLedger(l.db, c); e == nil {
		t.Fatal("numeric instance id was reassigned")
	}
}

type fakePlatform struct{ count int }

func (f *fakePlatform) Execute(_ context.Context, _ string, _ any) (json.RawMessage, error) {
	f.count++
	return json.RawMessage(`{"guid":"8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4","state":"Running"}`), nil
}
func TestReplayAndMismatchedGuidNeverReachHyperV(t *testing.T) {
	c, l := fixture(t)
	p := &fakePlatform{}
	s := Service{Config: c, Ledger: l, Platform: p}
	r := Request{Action: "power", InstanceID: 100, VMID: "16d5f1f0-18da-428e-88e4-e74758af00c8", TaskID: 1, Params: marshal(map[string]string{"action": "start"})}
	ctx := context.Background()
	if _, e := s.Execute(ctx, r); e == nil || p.count != 0 {
		t.Fatal("unrelated VM reached Hyper-V")
	}
	r.VMID = c.Instances[0].VMID
	for range 2 {
		if _, e := s.Execute(ctx, r); e != nil {
			t.Fatal(e)
		}
	}
	r.Params = marshal(map[string]string{"action": "force_off"})
	if _, e := s.Execute(ctx, r); e == nil || p.count != 1 {
		t.Fatal("execution was repeated")
	}
}
func TestNATTargetStaysInAssignedPool(t *testing.T) {
	c, l := fixture(t)
	p := &fakePlatform{}
	s := Service{Config: c, Ledger: l, Platform: p, Guest: NativeGuest{}}
	r := Request{Action: "network.apply", InstanceID: 100, TaskID: 1, Params: marshal(map[string]any{"attachmentId": 30, "cidr": "172.26.0.10/16"})}
	if _, e := s.Execute(context.Background(), r); !errors.Is(e, domain.ErrNATPool) || p.count != 0 {
		t.Fatalf("NAT accepted foreign prefix: %v", e)
	}
}
