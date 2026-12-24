package managednode

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"openqz/internal/master"
)

type reinstallCatalogRepo struct {
	master.Repository
	currentOS string
}

func (r reinstallCatalogRepo) Instance(context.Context, string) (master.Instance, error) {
	return master.Instance{ID: "2", NodeID: "3", ControllerHostID: 1, ControllerInstanceID: 2, OSType: r.currentOS}, nil
}

func (reinstallCatalogRepo) Node(context.Context, string) (master.Node, error) {
	return master.Node{ID: "3", Type: "hyperv"}, nil
}

func TestManagedReinstallCatalogIncludesBothGuestTypes(t *testing.T) {
	for _, current := range []string{"windows", "ubuntu"} {
		service := master.New(reinstallCatalogRepo{currentOS: current}, &Client{Hub: &crossOSHub{}})
		for _, principal := range []master.Principal{{Kind: "admin"}, {Kind: "instance", ID: "2"}} {
			images, err := service.PortalImages(t.Context(), principal, "2")
			if err != nil || len(images) != 2 || images[0].OSType != "ubuntu" || images[1].OSType != "windows" {
				t.Fatalf("%s/%s: images=%+v err=%v", current, principal.Kind, images, err)
			}
		}
	}
}

func TestHostTemplatesPlatformAndAmbiguity(t *testing.T) {
	image := func(id int64, name string) mediaItem {
		return mediaItem{ID: id, Name: name, DisplayName: "Release 24", SystemID: "code-" + strconv.FormatInt(id, 10), GuestOS: "linux", Kind: "image", Generation: 2, VirtualSize: 10 << 30}
	}
	items := []mediaItem{image(1, "debian12-guest.qcow2"), image(2, "ubuntu22-guest.vhdx"), image(3, "other.vhdx"), image(4, "dup-guest.vhdx"), image(5, "DUP-guest.vhdx"), image(0, "unfinished-guest.vhdx")}
	for platform, id := range map[string]string{"hyperv": "media-2", "kvm": "media-1"} {
		rows := hostTemplates(items, platform)
		if len(rows) != 1 || rows[0].ID != id {
			t.Fatal(rows)
		}
	}
}

func TestHostTemplatesRequireExplicitMetadataOnEveryPath(t *testing.T) {
	base := mediaItem{ID: 1, Kind: "image", Name: "ubuntu-guest.vhdx", DisplayName: "自定义版本 11", SystemID: "WIN11-" + strings.Repeat("a", 150), Generation: 1, VirtualSize: 32 << 30, GuestOS: "linux", OSFrom: "meta"}
	rows := hostTemplates([]mediaItem{base}, "hyperv")
	if len(rows) != 1 || rows[0].Name != base.DisplayName || rows[0].SystemID != base.SystemID || rows[0].Family != "Linux" {
		t.Fatalf("derived identity from filename or fingerprint: %+v", rows)
	}
	base.OSType = "rocky"
	op := master.Operation{OS: base.Name, OSType: "centos"}
	rows = hostTemplates([]mediaItem{base}, "hyperv")
	if len(rows) != 1 || rows[0].Family != "Rocky Linux" || rows[0].OSType != "centos" {
		t.Fatalf("missing explicit group: %+v", rows)
	}
	for name, change := range map[string]func(*mediaItem){
		"missing fingerprint": func(m *mediaItem) { m.SystemID = "" },
		"bad fingerprint":     func(m *mediaItem) { m.SystemID = "bad/id" },
		"missing name":        func(m *mediaItem) { m.DisplayName = " " },
		"missing guest":       func(m *mediaItem) { m.GuestOS = "" },
		"inconsistent type":   func(m *mediaItem) { m.OSType = "windows" },
		"guessed OS":          func(m *mediaItem) { m.OSFrom = "name" },
		"manual override":     func(m *mediaItem) { m.OSFrom = "manual" },
		"generation":          func(m *mediaItem) { m.Generation = 3 },
		"capacity":            func(m *mediaItem) { m.VirtualSize = 0 },
	} {
		m := base
		change(&m)
		items := []mediaItem{m}
		if _, ok := selectedTemplate(items, "hyperv", master.Instance{}, op); ok || len(hostTemplates(items, "hyperv")) != 0 {
			t.Fatalf("accepted %s", name)
		}
	}
	duplicate := base
	duplicate.ID, duplicate.Name, duplicate.SystemID = 2, "renamed-guest.vhdx", strings.ToLower(base.SystemID)
	duplicate.GuestOS, duplicate.OSType = "windows", ""
	items := []mediaItem{base, duplicate}
	if _, ok := selectedTemplate(items, "hyperv", master.Instance{}, op); ok || len(hostTemplates(items, "hyperv")) != 0 {
		t.Fatal("duplicate fingerprint accepted")
	}
}

func TestImportedRebuildUsesExplicitFingerprintOnly(t *testing.T) {
	i := master.Instance{OS: "ubuntu", ControllerVMID: "vm", Network: map[string]any{"_qz_hyperv_origin": "vm"}}
	op := master.Operation{OS: i.OS, OSType: "ubuntu"}
	items := []mediaItem{{ID: 7, Kind: "image", Name: "ubuntu-guest.vhdx", DisplayName: "Ubuntu", SystemID: "different", GuestOS: "linux", Generation: 1, VirtualSize: 16 << 30}}
	if _, ok := selectedTemplate(items, "hyperv", i, op); ok {
		t.Fatal("guessed file for imported record")
	}
	items[0].Name, items[0].SystemID = "custom-guest.vhdx", "Ubuntu"
	if m, ok := selectedTemplate(items, "hyperv", i, op); !ok || m.ID != 7 {
		t.Fatal("lost imported template's explicit code")
	}
	if _, ok := selectedTemplate(items, "hyperv", master.Instance{OS: "ubuntu"}, op); ok {
		t.Fatal("accepted a bare code for a non-imported record")
	}
}
