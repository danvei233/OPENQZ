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
	owner bool
}

func (p *reinstallPlatform) Execute(ctx context.Context, op string, raw any) (json.RawMessage, error) {
	if op != "disk.replace" {
		return p.provisionPlatform.Execute(ctx, op, raw)
	}
	args := raw.(map[string]any)
	_, p.owner = args["owner"]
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

func configuredReinstallFixture(t *testing.T) (*Service, *reinstallPlatform, Request, Binding) {
	t.Helper()
	s, p, req, b := reinstallFixture(t)
	imported := &s.Config.Instances[0]
	imported.Disks = b.Disks
	imported.GuestOS = "linux"
	p.vm.GUID = imported.VMID
	p.vm.NICs = []NIC{{MAC: imported.NICs[0].MAC}}
	req.InstanceID = imported.ID
	return s, p, req, *imported
}

func TestConfiguredImportReinstallPersistsOnlyGuestOS(t *testing.T) {
	s, p, req, before := configuredReinstallFixture(t)
	caps, err := s.Execute(t.Context(), Request{Action: "capabilities"})
	if err != nil || !strings.Contains(string(caps), `"configuredCrossOSReinstall":true`) {
		t.Fatalf("capabilities %s %v", caps, err)
	}
	for range 2 {
		if _, err := s.Execute(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if s.Config.Instances[0].GuestOS != "linux" || p.swaps != 1 || p.owner {
		t.Fatalf("modified static config or repeated disk exchange: %+v swaps=%d", s.Config.Instances, p.swaps)
	}
	after := &Service{Config: s.Config, Ledger: s.Ledger}
	if os, retired, err := ImportedBindingState(t.Context(), s.Ledger.db, s.Config.HostID, before.ID, before.VMID); err != nil || retired || os != "windows" {
		t.Fatalf("import boot state: os=%q retired=%v err=%v", os, retired, err)
	}
	got, err := after.binding(t.Context(), before.ID)
	if err != nil || got.GuestOS != "windows" || got.VMID != before.VMID || got.NICs[0] != before.NICs[0] || got.Disks[0] != before.Disks[0] {
		t.Fatalf("binding after restart: %+v %v", got, err)
	}
	records, err := after.records(t.Context())
	if err != nil || len(records) != 1 || records[0].ID == before.ID {
		t.Fatalf("import acquired managed storage: %+v %v", records, err)
	}
	after.Config.Instances = []Binding{before}
	after.Config.Instances[0].VMID = "16d5f1f0-18da-428e-88e4-e74758af00c8"
	got, err = after.binding(t.Context(), before.ID)
	if err != nil || got.GuestOS != "linux" {
		t.Fatalf("override crossed VM identity: %+v %v", got, err)
	}
}

func TestConfiguredImportRejectsDriftBeforeSwap(t *testing.T) {
	s, p, req, b := configuredReinstallFixture(t)
	reject := func() {
		t.Helper()
		if _, err := s.Execute(t.Context(), req); !errors.Is(err, domain.ErrGuestBindingMismatch) || p.swaps != 0 {
			t.Fatalf("expected binding rejection: swaps=%d err=%v", p.swaps, err)
		}
		req.TaskID++
	}
	p.vm.NICs[0].MAC = "0050565820D3"
	reject()
	p.vm.NICs[0].MAC = b.NICs[0].MAC
	p.vm.Disks = append(p.vm.Disks, p.vm.Disks[0])
	reject()
	p.vm.Disks = p.vm.Disks[:1]
	if err := s.Ledger.db.Create(&instanceRecord{HostID: s.Config.HostID, ID: b.ID, State: "failed"}).Error; err != nil {
		t.Fatal(err)
	}
	reject()
}

func TestConfiguredImportCanReinstallBackToOriginalOS(t *testing.T) {
	s, p, req, b := configuredReinstallFixture(t)
	if _, err := s.Execute(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "linux-guest.vhdx")
	if err := os.WriteFile(src, []byte("linux"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src+".meta.json", []byte(`{"systemId":"debian","displayName":"Debian","guestOs":"linux","generation":2,"virtualSize":10737418240}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.Config.MediaRoots = []string{dir}
	catalog, err := s.catalog(true)
	if err != nil || len(catalog.Items) != 1 {
		t.Fatalf("catalog: %+v %v", catalog, err)
	}
	item := catalog.Items[0]
	req.TaskID++
	req.Params = marshal(map[string]any{"mediaId": item.ID, "mediaRef": item.Ref, "guestOs": "linux"})
	if _, err := s.Execute(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if got, err := s.binding(t.Context(), b.ID); err != nil || got.GuestOS != "linux" || p.swaps != 2 {
		t.Fatalf("second reinstall: %+v %v swaps=%d", got, err, p.swaps)
	}
}

func TestConfiguredImportCrossOSRequiresProvider(t *testing.T) {
	s, _, _, _ := configuredReinstallFixture(t)
	s.Config.VSOCK = map[string]string{}
	caps, err := s.Execute(t.Context(), Request{Action: "capabilities"})
	if err != nil || strings.Contains(string(caps), `"configuredCrossOSReinstall":true`) || !strings.Contains(string(caps), `"crossOSReinstall":true`) {
		t.Fatalf("capabilities %s %v", caps, err)
	}
}

func TestConfiguredImportReinstallPreservesDiskOnBindingFailure(t *testing.T) {
	s, p, req, before := configuredReinstallFixture(t)
	original := p.vm.Disks[0].Path
	row := guestEnrollment{HostID: s.Config.HostID, InstanceID: before.ID, Peer: before.VMID, ProviderRef: before.VMID, Transport: string(s.Config.guestTransport()), CertSHA256: "prior"}
	if err := s.Ledger.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.Ledger.db.Exec("CREATE TRIGGER reject_reenrollment BEFORE UPDATE ON guest_enrollments BEGIN SELECT RAISE(FAIL, 'test failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Execute(t.Context(), req); err == nil || p.swaps != 2 || p.vm.Disks[0].Path != original {
		t.Fatalf("expected rollback: swaps=%d disk=%s err=%v", p.swaps, p.vm.Disks[0].Path, err)
	}
	if got, err := s.binding(t.Context(), before.ID); err != nil || got.GuestOS != "linux" {
		t.Fatalf("failed reinstall changed guest OS: %+v %v", got, err)
	}
}

func TestConfiguredImportRequiresExplicitOSChange(t *testing.T) {
	s, p, req, _ := configuredReinstallFixture(t)
	imported := &s.Config.Instances[0]
	var params map[string]json.RawMessage
	if err := json.Unmarshal(req.Params, &params); err != nil {
		t.Fatal(err)
	}
	delete(params, "guestOs")
	req.Params = marshal(params)
	if _, err := s.Execute(t.Context(), req); !errors.Is(err, domain.ErrGuestBinding) || p.swaps != 0 {
		t.Fatalf("changed imported OS: %v swaps=%d", err, p.swaps)
	}
	imported.GuestOS = "windows"
	req.TaskID++
	if _, err := s.Execute(t.Context(), req); err != nil || p.swaps != 1 {
		t.Fatalf("legacy reinstall: %v swaps=%d", err, p.swaps)
	}
}
