package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openqz/controller/internal/guestservice"
	"openqz/domain"
)

type reinstallPlatform struct {
	*provisionPlatform
	swaps int
	fail  bool
}

func (p *reinstallPlatform) Execute(ctx context.Context, op string, raw any) (json.RawMessage, error) {
	if op != "disk.replace" {
		return p.provisionPlatform.Execute(ctx, op, raw)
	}
	args := raw.(map[string]any)
	disk := &p.vm.Disks[0]
	if p.fail || args["slot"] != disk.Slot || args["previousPath"] != disk.Path {
		return nil, domain.ErrDiskFile
	}
	if args["generation"] != nil && (args["size"] != disk.Size || args["generation"] != p.vm.Generation) {
		return nil, domain.ErrTemplateMismatch
	}
	disk.Path = args["path"].(string)
	p.swaps++
	return marshal(map[string]string{"previousSecureBoot": "Off"}), nil
}

func reinstallFixture(t *testing.T) (*Service, *reinstallPlatform, Request, Binding) {
	t.Helper()
	s, platform := provisionFixture(t)
	p := &reinstallPlatform{provisionPlatform: platform}
	s.Platform = p
	s.Guest = NativeGuest{issuer: &guestservice.CertificateIssuer{}}
	if _, err := s.Execute(t.Context(), createRequest(201, 10)); err != nil {
		t.Fatal(err)
	}
	b, err := s.binding(t.Context(), 201)
	if err != nil {
		t.Fatal(err)
	}
	p.vm.Generation = 2
	p.vm.Disks = []Disk{{Slot: b.Disks[0].Slot, Size: 20 << 30, Path: filepath.Join(t.TempDir(), "system.vhdx")}}
	enrollment := guestEnrollment{HostID: s.Config.HostID, InstanceID: b.ID, Peer: b.VMID, ProviderRef: b.VMID, Transport: string(s.Config.guestTransport()), CertSHA256: "old"}
	if err := s.Ledger.db.Create(&enrollment).Error; err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s.Config.MediaRoots = []string{dir}
	src := filepath.Join(dir, "windows-guest.vhdx")
	if err := os.WriteFile(src, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src+".meta.json", []byte(`{"systemId":"win","displayName":"Windows","guestOs":"windows","generation":2,"virtualSize":10737418240}`), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := s.catalog(true)
	if err != nil || len(catalog.Items) != 1 {
		t.Fatalf("catalog: %+v %v", catalog, err)
	}
	item := catalog.Items[0]
	req := Request{Action: "disk.reinstall", InstanceID: b.ID, TaskID: 11, Params: marshal(map[string]any{"mediaId": item.ID, "mediaRef": item.Ref, "guestOs": "windows"})}
	return s, p, req, b
}

func TestReinstallPersistsGuestOSAndRenewsOnlyAfterSuccess(t *testing.T) {
	s, p, req, b := reinstallFixture(t)
	caps, err := s.Execute(t.Context(), Request{Action: "capabilities"})
	if err != nil || !strings.Contains(string(caps), `"crossOSReinstall":true`) {
		t.Fatalf("capabilities %s %v", caps, err)
	}
	for range 2 {
		if _, err := s.Execute(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	after := &Service{Config: s.Config, Ledger: s.Ledger}
	got, err := after.binding(t.Context(), b.ID)
	if err != nil || p.swaps != 1 || got.GuestOS != "windows" || got.VMID != b.VMID || got.Disks[0] != b.Disks[0] {
		t.Fatalf("after restart: %+v %v swaps=%d", got, err, p.swaps)
	}
	var row guestEnrollment
	if err := s.Ledger.db.Take(&row).Error; err != nil || !row.ReinstallPending || row.CertSHA256 != "old" {
		t.Fatalf("enrollment: %+v %v", row, err)
	}
}

func TestReinstallRejectsDriftAndRollsBackFailedBinding(t *testing.T) {
	s, p, req, b := reinstallFixture(t)
	original := p.vm.Disks[0].Path
	reject := func(want error) {
		t.Helper()
		_, err := s.Execute(t.Context(), req)
		if err == nil || (want != nil && !errors.Is(err, want)) {
			t.Fatalf("unexpected reinstall result: %v", err)
		}
		req.TaskID++
	}
	p.vm.Generation = 1
	reject(domain.ErrTemplateMismatch)
	p.vm.Generation = 2
	p.vm.Disks[0].Size = 8 << 30
	reject(domain.ErrTemplateMismatch)
	p.vm.Disks[0].Size = 20 << 30
	orig := req.Params
	req.Params = []byte(strings.Replace(string(orig), "windows", "linux", 1))
	reject(domain.ErrTemplateMismatch)
	req.Params = orig
	p.vm.State = "Running"
	reject(domain.ErrDiskOffline)
	p.vm.State = "Off"
	p.fail = true
	reject(domain.ErrDiskFile)
	p.fail = false
	if p.swaps != 0 {
		t.Fatal("rejected request reached disk exchange")
	}
	if err := s.Ledger.db.Exec("CREATE TRIGGER reject_pending BEFORE UPDATE ON guest_enrollments BEGIN SELECT RAISE(FAIL, 'test failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	reject(nil)
	got, err := s.binding(t.Context(), b.ID)
	if err != nil || got.GuestOS != "linux" || p.swaps != 2 || p.vm.Disks[0].Path != original {
		t.Fatalf("rollback: %+v %v swaps=%d disk=%s", got, err, p.swaps, p.vm.Disks[0].Path)
	}
	var row guestEnrollment
	if err := s.Ledger.db.Take(&row).Error; err != nil || row.ReinstallPending || row.CertSHA256 != "old" {
		t.Fatalf("enrollment after failure: %+v %v", row, err)
	}
}

func TestConfiguredImportAllowsLegacySameOSReinstallOnly(t *testing.T) {
	s, p, req, b := reinstallFixture(t)
	imported := &s.Config.Instances[0]
	imported.Disks = b.Disks
	p.vm.GUID = imported.VMID
	req.InstanceID = imported.ID
	var params map[string]json.RawMessage
	if err := json.Unmarshal(req.Params, &params); err != nil {
		t.Fatal(err)
	}
	delete(params, "guestOs")
	req.Params = marshal(params)
	imported.GuestOS = "linux"
	if _, err := s.Execute(t.Context(), req); !errors.Is(err, domain.ErrGuestBinding) || p.swaps != 0 {
		t.Fatalf("changed imported OS: %v swaps=%d", err, p.swaps)
	}
	imported.GuestOS = "windows"
	req.TaskID++
	if _, err := s.Execute(t.Context(), req); err != nil || p.swaps != 1 {
		t.Fatalf("legacy reinstall: %v swaps=%d", err, p.swaps)
	}
}
