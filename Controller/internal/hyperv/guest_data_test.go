package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	host "openqz/controller/sdk/host/v1"
)

type dataGuest struct {
	requests []struct {
		SizeBytes  uint64
		Initialize bool
	}
	result json.RawMessage
}

func (*dataGuest) Status(context.Context, Binding) (host.GuestStatus, error) {
	return host.GuestStatus{State: host.GuestOnline}, nil
}

func (g *dataGuest) Run(_ context.Context, b Binding, script string, in io.Reader) (json.RawMessage, error) {
	if script == windowsPassword {
		return json.RawMessage(`{"changed":true}`), nil
	}
	if b.GuestOS != "windows" || in == nil || script == "" {
		return nil, errors.New("unexpected Guest command")
	}
	var req struct {
		SizeBytes  uint64
		Initialize bool
	}
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return nil, err
	}
	g.requests = append(g.requests, req)
	return g.result, nil
}

type dataPlatform struct {
	*provisionPlatform
	createdPath string
}

func (p dataPlatform) Execute(ctx context.Context, action string, in any) (json.RawMessage, error) {
	switch action {
	case "storage.inspect":
		path := in.(map[string]any)["paths"].([]string)[0]
		return marshal(map[string]any{"locations": []StorageLocation{{Path: path, Volume: "disk", Size: 200 << 30, Free: 180 << 30}}}), nil
	case "instance.create":
		return marshal(struct {
			Observed
			CreatedDataPath string
		}{p.vm, p.createdPath}), nil
	default:
		return p.provisionPlatform.Execute(ctx, action, in)
	}
}

func dataFixture(t *testing.T, path string) (*Service, *provisionPlatform, *dataGuest, Request) {
	t.Helper()
	s, p := provisionFixture(t)
	g := &dataGuest{result: json.RawMessage(`{"driveLetter":"E"}`)}
	p.vm = Observed{GUID: "d98dbd9c-b066-4f32-8358-6bebd9915aa8", Name: "new-vm", Generation: 2, State: "Running", Disks: []Disk{
		{Slot: Slot{Controller: "SCSI"}, Path: "system.vhdx", Size: 20 << 30},
		{Slot: Slot{Controller: "SCSI", Location: 1}, Path: "data.vhdx", Size: 50 << 30},
	}}
	s.Platform, s.Guest = dataPlatform{p, path}, g
	dir := t.TempDir()
	s.Config.MediaRoots = []string{dir}
	src := filepath.Join(dir, "windows-guest.vhdx")
	if err := os.WriteFile(src, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src+".meta.json", []byte(`{"systemId":"win","displayName":"Windows","guestOs":"windows","generation":2,"virtualSize":10737418240}`), 0600); err != nil {
		t.Fatal(err)
	}
	cat, err := s.catalog(true)
	if err != nil || len(cat.Items) != 1 {
		t.Fatalf("catalog: %v", err)
	}
	r := Request{Action: "instance.create", InstanceID: 200, TaskID: 101, Params: marshal(map[string]any{
		"name": "new-vm", "cpu": 2, "memoryBytes": 1 << 30, "systemBytes": 20 << 30, "dataBytes": 50 << 30,
		"generation": 2, "guestOs": "windows", "mediaId": cat.Items[0].ID, "storagePoolId": 8,
		"systemDiskId": 1200, "dataDiskId": 1201, "start": true, "password": "test-password",
	})}
	return s, p, g, r
}

func TestWindowsDataOnlyFreshNativeAllocationMayInitialize(t *testing.T) {
	for _, tc := range []struct {
		name, createdPath string
		fresh             bool
	}{
		{"new disk", "data.vhdx", true},
		{"reused disk", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, g, r := dataFixture(t, tc.createdPath)
			for range 2 {
				if _, err := s.Execute(t.Context(), r); err != nil {
					t.Fatal(err)
				}
			}
			if len(g.requests) != 1 || g.requests[0].Initialize != tc.fresh || g.requests[0].SizeBytes != 50<<30 {
				t.Fatalf("wrong Guest requests after create and replay: %+v", g.requests)
			}
			r.TaskID++
			if _, err := s.Execute(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			if len(g.requests) != 2 || g.requests[1].Initialize {
				t.Fatalf("ready VM authorized initialization: %+v", g.requests)
			}
		})
	}
}

func TestWindowsDataRejectsDriftAndMissingDriveReadback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    func(*provisionPlatform, *dataGuest)
		wantCalls int
	}{
		{"different path", func(p *provisionPlatform, _ *dataGuest) { p.vm.Disks[1].Path = "other.vhdx" }, 0},
		{"different size", func(p *provisionPlatform, _ *dataGuest) { p.vm.Disks[1].Size = 20 << 30 }, 0},
		{"extra disk", func(p *provisionPlatform, _ *dataGuest) { p.vm.Disks = append(p.vm.Disks, Disk{Size: 50 << 30}) }, 0},
		{"no drive", func(_ *provisionPlatform, g *dataGuest) { g.result = json.RawMessage(`{"skipped":true}`) }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, g, r := dataFixture(t, "data.vhdx")
			tc.change(p, g)
			if _, err := s.Execute(t.Context(), r); err == nil || len(g.requests) != tc.wantCalls {
				t.Fatalf("unexpected result: err=%v requests=%+v", err, g.requests)
			}
		})
	}
}

func TestWindowsDataReinstallMayOnlyActivate(t *testing.T) {
	s, p, g, r := dataFixture(t, "")
	if _, err := s.Execute(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	g.requests = nil
	g.result = json.RawMessage(`{"skipped":true}`)
	r.Action = "guest.activate-data"
	r.TaskID++
	r.Params = json.RawMessage(`{"volumeId":1201,"sizeBytes":53687091200,"initialize":true}`)
	if _, err := s.Execute(t.Context(), r); err == nil || len(g.requests) != 0 {
		t.Fatalf("external initialization accepted: %v %+v", err, g.requests)
	}
	r.TaskID++
	r.Params = json.RawMessage(`{"volumeId":1201,"sizeBytes":53687091200}`)
	if _, err := s.Execute(t.Context(), r); err != nil || len(g.requests) != 1 || g.requests[0].Initialize {
		t.Fatalf("non-Windows filesystem skip: %v %+v", err, g.requests)
	}
	p.vm.Disks = append(p.vm.Disks, Disk{Size: 50 << 30})
	r.TaskID++
	if _, err := s.Execute(t.Context(), r); err != nil || len(g.requests) != 1 {
		t.Fatalf("ambiguous disk touched: %v %+v", err, g.requests)
	}
}
