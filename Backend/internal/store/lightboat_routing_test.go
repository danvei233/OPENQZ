package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
	"openqz/internal/lightboat"
	"openqz/internal/managednode"
	"openqz/internal/master"
)

type routingHub struct {
	billingHub
	media   string
	offline bool
	second  string
	noPool  int64
	free    map[int64]int
	startup map[int64]int
	live    map[int64]int
}

func (h *routingHub) Sample(_ context.Context, id int64, _ bool) (*hostwire.Sample, error) {
	if h.free == nil {
		return nil, nil
	}
	data := map[string]int64{"memory": 64 << 30, "freeMemory": int64(h.free[id]) << 30, "logicalCPU": 64, "cpuUse": 10}
	if mib, ok := h.startup[id]; ok {
		data["hypervAvailableMemory"] = int64(mib) << 20
	}
	raw, err := json.Marshal(data)
	return &hostwire.Sample{At: time.Now(), Host: raw}, err
}

func TestLightboatManagedStartupMemory(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia, free: map[int64]int{1: 48, 2: 32}, startup: map[int64]int{1: 22540, 2: 24576}}
	db, svc := routingFixture(t, h)
	f := orderForm("Debian 12.5")
	f.Set("memory", "24")
	if _, err := svc.Execute(ctx, "create_host", f); !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), "24576 MiB") {
		t.Fatalf("insufficient managed host must not use legacy: %v", err)
	}
	var count int64
	if err := db.db.Model(&instanceRow{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("unexpected instances: %d %v", count, err)
	}
	if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"resources", "count"} {
		if err := db.SaveResource(ctx, "lines", "41", map[string]any{"name": "test", "schedulePolicy": policy}, false); err != nil {
			t.Fatal(err)
		}
		f.Set("host_name", policy)
		res, err := svc.Execute(ctx, "create_host", f)
		if err != nil {
			t.Fatal(err)
		}
		vm, err := svc.Instance(ctx, url.Values{"host_id": {fmt.Sprint(res.(map[string]any)["host_id"])}})
		if err != nil || vm.ControllerHostID != 2 || vm.MemoryMB != 24576 {
			t.Fatalf("%s: host %d, memory %d: %v", policy, vm.ControllerHostID, vm.MemoryMB, err)
		}
	}
}

func TestManagedCreateChecksStartupMemoryBeforeAllocation(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia, free: map[int64]int{1: 48}, live: map[int64]int{1: 22540}}
	db, _ := routingFixture(t, h)
	svc := master.New(db, &managednode.Client{Hub: h})
	vm := master.Instance{Name: "manual", NodeID: "31", ControllerHostID: 1, StoragePoolID: 6, NetworkID: 11,
		CPU: 4, MemoryMB: 24576, OS: "debian12.5-guest.vhdx", OSType: "debian"}
	task, err := svc.CreateWithNetworkAllocation(ctx, vm, "system-password", "panel-password", master.NetworkAllocation{Mode: "nat"})
	if !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), "22540 MiB") || !strings.Contains(err.Error(), "24576 MiB") || task.ID != "" {
		t.Fatalf("want startup shortage before dispatch, got task %q, err=%v", task.ID, err)
	}
	var count int64
	if err := db.db.Model(&instanceRow{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("unexpected instances: %d %v", count, err)
	}
}

func TestLightboatRechecksStartupMemoryOnOlderController(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia, free: map[int64]int{1: 48, 2: 32}, live: map[int64]int{1: 0, 2: 24576}}
	db, svc := routingFixture(t, h)
	if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	f := orderForm("Debian 12.5")
	f.Set("memory", "24")
	if _, err := svc.Execute(ctx, "create_host", f); err != nil {
		t.Fatal(err)
	}
	var rows []instanceRow
	if err := db.db.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].ControllerHostID != 2 {
		t.Fatalf("expected one allocation on host 2, got %d instances: %v", len(rows), err)
	}
}

func TestLightboatManagedResourcePreference(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia, free: map[int64]int{1: 4, 2: 32}}
	db, svc := routingFixture(t, h)
	if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.db.Create(&instanceRow{ID: "55", Name: "sold", NodeID: "32", State: "running", ControllerHostID: 2, ControllerInstanceID: 99}).Error; err != nil {
		t.Fatal(err)
	}
	old, err := db.NamedBusinessID(ctx, "lightboat-template", fmt.Sprintf("%x", sha256.Sum256([]byte("debian:debian12.5-guest.vhdx"))))
	if err != nil {
		t.Fatal(err)
	}
	images, err := svc.Execute(ctx, "mirror_image", orderForm(""))
	if err != nil || fmt.Sprint(images.([]map[string]any)[0]["id"]) != old {
		t.Fatalf("changed published image ID %s: %v %v", old, images, err)
	}
	for _, tc := range []struct {
		policy string
		want   int64
	}{{"resources", 2}, {"count", 1}} {
		if err := db.SaveResource(ctx, "lines", "41", map[string]any{"name": "test", "schedulePolicy": tc.policy}, false); err != nil {
			t.Fatal(err)
		}
		f := orderForm(old)
		f.Set("host_name", tc.policy)
		v, err := svc.Execute(ctx, "create_host", f)
		if err != nil {
			t.Fatal(err)
		}
		vm, err := svc.Instance(ctx, url.Values{"host_id": {fmt.Sprint(v.(map[string]any)["host_id"])}})
		if err != nil || vm.ControllerHostID != tc.want {
			t.Fatalf("%s: got %d want %d: %v", tc.policy, vm.ControllerHostID, tc.want, err)
		}
	}
}

func (h *routingHub) Query(ctx context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if mib, ok := h.live[host]; ok && op.Action == "host" {
		var params struct{ Refresh bool }
		if json.Unmarshal(op.Params, &params) == nil && params.Refresh {
			data := fmt.Sprintf(`{"memory":68719476736,"freeMemory":%d,"hypervAvailableMemory":%d}`, int64(h.free[host])<<30, int64(mib)<<20)
			return hostwire.Outcome{State: "succeeded", Result: []byte(data)}, nil
		}
	}
	if op.Action == "media.list" {
		if h.offline {
			return hostwire.Outcome{}, errors.New("offline")
		}
		if host == 2 && h.second != "" {
			return hostwire.Outcome{State: "succeeded", Result: []byte(h.second)}, nil
		}
		return hostwire.Outcome{State: "succeeded", Result: []byte(h.media)}, nil
	}
	if host == h.noPool && op.Action == "storage.pools" {
		return hostwire.Outcome{State: "succeeded", Result: []byte("[]")}, nil
	}
	return h.billingHub.Query(ctx, 1, op)
}

const debianMedia = `{"items":[{"id":5,"kind":"image","generation":1,"name":"debian12.5-guest.vhdx","virtualSize":32212254720,"guestOs":"linux","systemId":"debian12.5","displayName":"Debian 12.5","osType":"debian"}]}`

func TestLightboatPinPublishedIDAfterRename(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: strings.Replace(debianMedia, "debian12.5", "Debian12.5", 1)}
	db, svc := routingFixture(t, h)
	old, err := db.NamedBusinessID(ctx, "lightboat-template", fmt.Sprintf("%x", sha256.Sum256([]byte("debian:Debian12.5-guest.vhdx"))))
	if err != nil {
		t.Fatal(err)
	}
	for _, media := range []string{h.media, strings.Replace(debianMedia, `"name":"debian12.5`, `"name":"custom`, 1)} {
		h.media = media
		data, err := svc.Execute(ctx, "mirror_image", orderForm(""))
		if err != nil || fmt.Sprint(data.([]map[string]any)[0]["id"]) != old {
			t.Fatalf("lost original ID %s: %v %v", old, data, err)
		}
	}
}

func TestLightboatAdoptsLogicalIDAndIgnoresFilenameAndGroupChanges(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia}
	db, svc := routingFixture(t, h)
	old, err := db.NamedBusinessID(ctx, "lightboat-template", fmt.Sprintf("%x", sha256.Sum256([]byte("debian:template/debian12.5"))))
	if err != nil {
		t.Fatal(err)
	}
	list := func(wantName string) string {
		t.Helper()
		data, err := svc.Execute(ctx, "mirror_image", orderForm(""))
		if err != nil {
			t.Fatal(err)
		}
		rows := data.([]map[string]any)
		if len(rows) != 1 || rows[0]["name"] != wantName {
			t.Fatalf("unexpected display name: %v", rows)
		}
		return fmt.Sprint(rows[0]["id"])
	}
	if got := list("Debian 12.5"); got != old {
		t.Fatalf("old logical ID %s changed to %s", old, got)
	}
	h.media = strings.NewReplacer("debian12.5-guest.vhdx", "other-guest.vhdx", "Debian 12.5", "Custom label", `"osType":"debian"`, `"osType":"ubuntu"`, `"systemId":"debian12.5"`, `"systemId":"DEBIAN12.5"`).Replace(debianMedia)
	if got := list("Custom label"); got != old {
		t.Fatalf("presentation changed ID %s to %s", old, got)
	}
	h.media = strings.Replace(h.media, "DEBIAN12.5", "new-fingerprint", 1)
	if got := list("Custom label"); got == old {
		t.Fatalf("new fingerprint recycled ID %s", old)
	}
}

func TestLightboatManagedBalance(t *testing.T) {
	for _, tc := range []struct {
		name, os     string
		noPool, want int64
	}{
		{"lightest", "debian12.5-guest.vhdx", 0, 1},
		{"no storage", "Debian 12.5", 1, 2},
		{"single host template", "Windows Server 2022 (DC)", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			hub := &routingHub{media: debianMedia, second: strings.Replace(debianMedia, "]}", `,{"id":6,"kind":"image","generation":1,"name":"windows2022-guest.vhdx","virtualSize":32212254720,"guestOs":"windows","displayName":"Windows Server 2022","systemId":"windows2022"}]}`, 1), noPool: tc.noPool}
			db, svc := routingFixture(t, hub)
			if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.db.Create(&instanceRow{ID: "55", Name: "sold", NodeID: "32", State: "running", CPU: 2, MemoryMB: 4096, ControllerHostID: 2, ControllerInstanceID: 88}).Error; err != nil {
				t.Fatal(err)
			}
			data, err := svc.Execute(ctx, "create_host", orderForm(tc.os))
			if err != nil {
				t.Fatal(err)
			}
			vm, err := svc.Instance(ctx, url.Values{"host_id": {fmt.Sprint(data.(map[string]any)["host_id"])}})
			if err != nil || vm.ControllerHostID != tc.want {
				t.Fatalf("wrong host: %d, want %d: %v", vm.ControllerHostID, tc.want, err)
			}
			data, err = svc.Execute(ctx, "mirror_image", url.Values{"line_id": {"41"}})
			if err != nil || len(data.([]map[string]any)) != 2 {
				t.Fatalf("expected union: %v %v", data, err)
			}
		})
	}
}

func routingFixture(t *testing.T, hub *routingHub) (*Store, *lightboat.Service) {
	t.Helper()
	ctx := t.Context()
	db, err := Open("sqlite", filepath.Join(t.TempDir(), "billing.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hosts, err := db.HostControl()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.db.Create(&managedHost{ID: 1, NodeID: 31, LineID: 41, Platform: "hyperv", Name: "bound"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"31", "32"} {
		if err = db.AddNode(ctx, master.Node{ID: id, Type: "hyperv", Name: "node" + id, URL: "https://node" + id + ".legacy.example", Options: map[string]any{"line_id": "41"}}); err != nil {
			t.Fatal(err)
		}
	}
	for id, item := range map[string]map[string]any{
		"1039": {"name": "Debian 12.5", "fileName": "debian12.5", "osType": "debian"},
		"397":  {"name": "Windows Server 2022 (DC)", "fileName": "windows2022", "osType": "windows"},
	} {
		if err = db.SaveResource(ctx, "images", id, item, true); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.SaveResource(ctx, "lines", "41", map[string]any{"name": "mixed", "imageIds": []any{"1039", "397"}}, true); err != nil {
		t.Fatal(err)
	}
	client := &managednode.Client{Hub: hub}
	svc, err := lightboat.New(ctx, master.New(db, client), db, hosts, client)
	if err != nil {
		t.Fatal(err)
	}
	return db, svc
}

func orderForm(os string) url.Values {
	return url.Values{"line_id": {"41"}, "os": {os}, "host_name": {"test-billing"}, "cpu": {"2"}, "memory": {"2"}, "port_num": {"4"}, "expire_time": {time.Now().AddDate(0, 1, 0).Format(time.DateTime)}}
}

func TestLightboatReinstallOnlyLocalMedia(t *testing.T) {
	ctx := t.Context()
	second := strings.ReplaceAll(debianMedia, ".vhdx", ".qcow2")
	second = strings.Replace(second, "]}", `,{"id":6,"kind":"image","generation":1,"name":"debian12.5-gpu-guest.qcow2","virtualSize":32212254720,"guestOs":"linux","displayName":"Debian 12.5-gpu","systemId":"debian12.5-gpu"}]}`, 1)
	hub := &routingHub{media: debianMedia, second: second}
	db, svc := routingFixture(t, hub)
	if err := db.db.Model(&nodeRow{}).Where("id=32").Update("type", "kvm").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "kvm", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		if err := db.db.Create(&instanceRow{ID: fmt.Sprint(50 + id), Name: fmt.Sprint("vm", id), NodeID: fmt.Sprint(30 + id), State: "running", CPU: 2, MemoryMB: 4096, OSType: "debian", ControllerHostID: id, ControllerInstanceID: 88}).Error; err != nil {
			t.Fatal(err)
		}
	}
	get := func(f url.Values) map[string]string {
		t.Helper()
		data, err := svc.Execute(ctx, "mirror_image", f)
		if err != nil {
			t.Fatal(err)
		}
		ret := map[string]string{}
		for _, img := range data.([]map[string]any) {
			ret[fmt.Sprint(img["name"])] = fmt.Sprint(img["id"])
		}
		if len(ret) != len(data.([]map[string]any)) {
			t.Fatal("duplicate names")
		}
		return ret
	}
	all := get(url.Values{"line_id": {"41"}})
	a, b := get(url.Values{"host_id": {"51"}}), get(url.Values{"host_id": {"52"}})
	if len(all) != 2 || len(a) != 1 || len(b) != 2 || a["Debian 12.5"] == "" || a["Debian 12.5"] != b["Debian 12.5"] || all["Debian 12.5-gpu"] == "" {
		t.Fatalf("line=%v a=%v b=%v", all, a, b)
	}
	reset := func(host, id string) error {
		_, err := svc.Execute(ctx, "reset_os", url.Values{"host_id": {host}, "template_id": {id}, "password": {"OnlyForTest012!"}})
		return err
	}
	if err := reset("51", all["Debian 12.5-gpu"]); err == nil {
		t.Fatal("another host's image accepted")
	}
	for host, id := range map[string]string{"51": "1039", "52": all["Debian 12.5"]} {
		if err := reset(host, id); err != nil {
			t.Fatal(err)
		}
		var task taskRow
		if err := db.db.Where("instance_id = ?", host).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		if !task.ManagedProvision || task.NextOS != map[string]string{"51": "debian12.5-guest.vhdx", "52": "debian12.5-guest.qcow2"}[host] {
			t.Fatalf("wrong target %s: %s", host, task.NextOS)
		}
	}
}

func TestLightboatMixedLineCatalog(t *testing.T) {
	db, svc := routingFixture(t, &routingHub{media: debianMedia})
	ctx := t.Context()
	for _, form := range []url.Values{{}, {"line_id": {"41"}}} {
		data, err := svc.Execute(ctx, "mirror_image", form)
		if err != nil {
			t.Fatal(err)
		}
		images := data.([]map[string]any)
		if len(images) != 1 || images[0]["name"] != "Debian 12.5" || images[0]["id"] == int64(1039) {
			t.Fatalf("unexpected new order catalog: %v", images)
		}
	}
	if err := db.db.Create(&instanceRow{ID: "55", Name: "sold", NodeID: "31", State: "running", CPU: 2, MemoryMB: 2048, OS: "debian12.5", OSType: "debian"}).Error; err != nil {
		t.Fatal(err)
	}
	data, err := svc.Execute(ctx, "mirror_image", url.Values{"host_id": {"55"}})
	if err != nil {
		t.Fatal(err)
	}
	imgs := data.([]map[string]any)
	if len(imgs) != 2 || imgs[0]["id"] != int64(397) || imgs[1]["id"] != int64(1039) {
		t.Fatalf("legacy reinstall catalog: %v", imgs)
	}
}

func TestLightboatRetiredID(t *testing.T) {
	ctx := t.Context()
	db, svc := routingFixture(t, &routingHub{media: debianMedia})
	if err := db.db.Create(&instanceRow{ID: "55", Name: "sold", NodeID: "31", State: "running"}).Error; err != nil {
		t.Fatal(err)
	}
	i, err := db.Instance(ctx, "55")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	task := master.Task{ID: "90", InstanceID: "55", SourceNodeID: "31", Action: "delete", State: "pending", CreatedAt: now, UpdatedAt: now}
	if err = db.Begin(ctx, i, task, false, master.Principal{Kind: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Finish(ctx, task, "succeeded", "deleted", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Instance(ctx, url.Values{"host_id": {"55"}}); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("stale ID: %v", err)
	}
	task.ID, task.Action = "91", "create"
	i.Name = "replacement"
	if err = db.Begin(ctx, i, task, true, master.Principal{Kind: "admin"}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("retired ID reuse: %v", err)
	}
}

func TestLightboatManagedDuplicateNode(t *testing.T) {
	ctx := t.Context()
	db, svc := routingFixture(t, &routingHub{media: debianMedia})
	if err := db.db.Create(&managedHost{ID: 2, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	hosts := &HostControl{db: db.db, store: db}
	if err := hosts.SavePlacement(ctx, 2, 1, 41, 31); err == nil {
		t.Fatal("duplicate controller on physical node")
	}
	if err := db.db.Model(&managedHost{}).Where("id=2").Updates(map[string]any{"line_id": 41, "node_id": 31}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Execute(ctx, "mirror_image", orderForm("")); err == nil {
		t.Fatal("ambiguous placement accepted")
	}
}

func TestLegacyControllerEndpointIdentity(t *testing.T) {
	ctx := t.Context()
	db, _ := routingFixture(t, &routingHub{media: debianMedia})
	first := master.Node{ID: "81", Type: "hyperv", Name: "old", URL: "https://EXAMPLE.com.:443/"}
	other := master.Node{ID: "82", Type: "hyperv", Name: "another", URL: "https://example.com"}
	if err := db.AddNode(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := db.AddNode(ctx, other); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("duplicate endpoint on create: %v", err)
	}
	other.URL = "https://example.com:8443"
	if err := db.AddNode(ctx, other); err != nil {
		t.Fatal(err)
	}
	other.URL = "https://example.com"
	if err := db.UpdateNode(ctx, other); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("duplicate endpoint on update: %v", err)
	}
	first.Name = "renamed"
	if err := db.UpdateNode(ctx, first); err != nil {
		t.Fatal(err)
	}
}

func TestLightboatManagedPolicy(t *testing.T) {
	ctx := t.Context()
	h := &routingHub{media: debianMedia, second: strings.Replace(debianMedia, `"systemId":"debian12.5"`, `"systemId":"custom"`, 1)}
	db, svc := routingFixture(t, h)
	if err := db.db.Create(&managedHost{ID: 2, NodeID: 32, LineID: 41, Platform: "hyperv", Name: "another", PublicKey: "second"}).Error; err != nil {
		t.Fatal(err)
	}
	policy := func(c, m string) {
		if err := db.SaveResource(ctx, "lines", "41", map[string]any{"name": "test", "controllerPolicy": c, "imagePolicy": m, "imageIds": []any{"1039"}}, false); err != nil {
			t.Fatal(err)
		}
	}
	policy("managed", "intersection")
	if _, err := svc.Execute(ctx, "mirror_image", orderForm("")); err == nil {
		t.Fatal("expected no common template")
	}
	h.media = debianMedia
	h.second = strings.Replace(h.media, "debian12.5-guest", "custom-guest", 1)
	data, err := svc.Execute(ctx, "mirror_image", orderForm(""))
	if err != nil || len(data.([]map[string]any)) != 1 {
		t.Fatalf("missing metadata match: %v %v", data, err)
	}
	stable := data.([]map[string]any)[0]["id"]
	h.media, h.second = h.second, h.media
	data, err = svc.Execute(ctx, "mirror_image", orderForm(""))
	if err != nil || data.([]map[string]any)[0]["id"] != stable {
		t.Fatalf("ID changed: %v %v", data, err)
	}
	policy("legacy", "union")
	data, err = svc.Execute(ctx, "mirror_image", orderForm(""))
	if err != nil || data.([]map[string]any)[0]["id"] != int64(1039) {
		t.Fatalf("legacy override: %v %v", data, err)
	}
}

func TestLightboatManagedDefaultLineOnly(t *testing.T) {
	db, svc := routingFixture(t, &routingHub{media: debianMedia})
	if err := db.db.Model(&managedHost{}).Where("id=1").Update("node_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := svc.Execute(t.Context(), "mirror_image", url.Values{"line_id": {"41"}})
	if err != nil || len(rows.([]map[string]any)) != 2 {
		t.Fatalf("unplaced host claimed a legacy line: %v %v", rows, err)
	}
}

func TestLightboatDiskReinstallAndNetworkContract(t *testing.T) {
	_, svc := routingFixture(t, &routingHub{media: debianMedia})
	f := orderForm("1039")
	f.Set("os_size", "50")
	f.Set("max_reinstall_num", "7")
	f.Set("ipnum", "0")
	data, err := svc.Execute(t.Context(), "create_host", f)
	if err != nil {
		t.Fatal(err)
	}
	vm, err := svc.Instance(t.Context(), url.Values{"host_id": {fmt.Sprint(data.(map[string]any)["host_id"])}})
	if err != nil || fmt.Sprint(master.InstanceConfiguration(vm.Network)["os_size"]) != "50" || vm.ReinstallLimit == nil || *vm.ReinstallLimit != 7 {
		t.Fatalf("lost disk size or daily reinstall quota: %v %v %v", master.InstanceConfiguration(vm.Network)["os_size"], vm.ReinstallLimit, err)
	}
	f.Set("host_name", "public-request")
	f.Set("ipnum", "1")
	if _, err = svc.Execute(t.Context(), "create_host", f); err == nil || !strings.Contains(err.Error(), "公网") {
		t.Fatalf("public order silently switched to NAT: %v", err)
	}
}

func TestLightboatCachedOrderUsesManagedTemplate(t *testing.T) {
	for _, os := range []string{"Debian 12.5", "debian12.5", "1039", "Debian 12.5 · hyperv 新控制器", "debian12.5-guest.vhdx"} {
		t.Run(os, func(t *testing.T) {
			_, svc := routingFixture(t, &routingHub{media: debianMedia})
			ctx := t.Context()
			data, err := svc.Execute(ctx, "create_host", orderForm(os))
			if err != nil {
				t.Fatal(err)
			}
			vm, err := svc.Instance(ctx, url.Values{"host_id": {fmt.Sprint(data.(map[string]any)["host_id"])}})
			if err != nil || vm.ControllerHostID != 1 || vm.NodeID != "31" || vm.OS != "debian12.5-guest.vhdx" {
				t.Fatalf("wrong controller: %v %v %v", vm.ControllerHostID, vm.OS, err)
			}
		})
	}
}

func TestLightboatDisabledControllerAndStaleBinding(t *testing.T) {
	ctx := t.Context()
	db, svc := routingFixture(t, &routingHub{media: debianMedia})
	disabled, err := lightboat.New(ctx, master.New(db, nil), db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = disabled.Execute(ctx, "mirror_image", orderForm("")); err == nil {
		t.Fatal("disabled controller exposed legacy catalog")
	}
	if err = db.db.Model(&managedHost{}).Where("id=1").Update("line_id", 42).Error; err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Execute(ctx, "mirror_image", orderForm("")); err == nil {
		t.Fatal("stale binding exposed legacy catalog")
	}
}

func TestLightboatNoLegacyFallback(t *testing.T) {
	for _, tc := range []struct {
		name         string
		hub          routingHub
		os           string
		catalogFails bool
	}{
		{"offline", routingHub{offline: true}, "Debian 12.5", true},
		{"empty", routingHub{media: `{"items":[]}`}, "1039", true},
		{"image missing", routingHub{media: debianMedia}, "Windows Server 2022 (DC)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, svc := routingFixture(t, &tc.hub)
			ctx := t.Context()
			if _, err := svc.Execute(ctx, "mirror_image", url.Values{"line_id": {"41"}}); tc.catalogFails != (err != nil) {
				t.Fatalf("unexpected sync result: %v", err)
			}
			if _, err := svc.Execute(ctx, "create_host", orderForm(tc.os)); err == nil || !strings.Contains(err.Error(), "新控制器") {
				t.Fatalf("want controller-specific rejection, got %v", err)
			}
			var count int64
			if err := db.db.Model(&instanceRow{}).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("unexpected instances: %d %v", count, err)
			}
		})
	}
}
