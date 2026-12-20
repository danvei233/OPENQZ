package hypervpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/pve"
	"openqz/controller/internal/storage"
	host "openqz/controller/sdk/host/v1"
)

type quotaHost struct{}

func TestPVESettingsUpdateLiveCatalogAndStorage(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(dir, "pve.json")
	if err := os.WriteFile(path, []byte(`{"node":"test","limits":{"cpu":64}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var stores []map[string]string
	for _, name := range []string{"os", "archive", "images"} {
		root := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(root, "template", "iso"), 0700); err != nil {
			t.Fatal(err)
		}
		stores = append(stores, map[string]string{"storage": name, "type": "dir", "path": root, "content": "iso,images,backup"})
	}
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		switch args[1] {
		case "/storage":
			return json.Marshal(stores)
		case "/nodes/test/network":
			return []byte(`[{"iface":"vmbr0","type":"bridge"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected %s %v", name, args)
		}
	}
	cfg, err := pve.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	driver, conf, err := pve.New(ctx, cfg, 2, run)
	if err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ledger, err := hyperv.OpenLedger(db.DB(), conf)
	if err != nil {
		t.Fatal(err)
	}
	s := &hyperv.Service{Config: conf, Platform: driver, Ledger: ledger, NetworkPolicyPath: filepath.Join(dir, "network-settings.json")}
	m, store, err := bootstrap.Open(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer m.Close()
	if err := RegisterPVE(m, s, path, dir); err != nil {
		t.Fatal(err)
	}
	v, err := m.Get("com.openqz.pve")
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string, input any) json.RawMessage {
		t.Helper()
		data, err := m.CallWeb(ctx, v.Package, v.WebRevision, "settings", name, marshalJSON(input))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	save := func(section string, values any) {
		t.Helper()
		call("savePageSection", map[string]any{"section": section, "values": values})
	}
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for _, root := range []string{first, second} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(second, "linux-guest.qcow2"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	save("media", map[string]any{"templateRoots": []string{first}, "iso": map[string]string{}})
	pools := []map[string]any{
		{"id": "9007199254740995", "name": "系统盘", "locations": []string{filepath.Join(dir, "os")}, "kind": "system", "limitBytes": 500 << 30, "reserveBytes": 2 << 30},
		{"id": "52", "name": "冷备份", "locations": []string{filepath.Join(dir, "archive")}, "kind": "backup"},
	}
	storageEdit := map[string]any{"first": 19100, "last": 19105, "storagePools": pools, "cpuModel": "host"}
	save("storage", storageEdit)
	if len(s.Config.StoragePools) != 2 || s.Config.StoragePools[0].ID != 9007199254740995 || s.Config.StoragePools[0].ReserveBytes != 2<<30 {
		t.Fatal("storage not applied")
	}
	if s.Config.BackupRoot != filepath.Join(dir, "archive", "openqz-pve") {
		t.Fatal("backup not applied")
	}
	if err := os.WriteFile(filepath.Join(s.Config.BackupRoot, "in-use"), []byte("backup"), 0600); err != nil {
		t.Fatal(err)
	}
	storageEdit["storagePools"] = pools[:1]
	if _, err := m.CallWeb(ctx, v.Package, v.WebRevision, "settings", "savePageSection", marshalJSON(map[string]any{"section": "storage", "values": storageEdit})); err == nil {
		t.Fatal("disabled a non-empty backup store")
	}
	save("snapshot", map[string]bool{"snapshotVMState": true})
	media := map[string]any{"templateRoots": []string{first, second}, "iso": map[string]string{"images": filepath.Join(dir, "images", "template", "iso")}}
	save("media", media)
	catalog := func() hyperv.Media {
		t.Helper()
		var data struct{ Items []hyperv.Media }
		raw, err := convertPageJSON(call("listMedia", nil), false)
		if err != nil || json.Unmarshal(raw, &data) != nil || len(data.Items) != 1 {
			t.Fatalf("catalog: %s %v", raw, err)
		}
		return data.Items[0]
	}
	var files []hyperv.MediaCandidate
	if err := json.Unmarshal(call("listMediaMeta", nil), &files); err != nil || len(files) != 1 || files[0].Status != "missing" {
		t.Fatalf("files: %+v (%v)", files, err)
	}
	var visible struct{ Items []hyperv.Media }
	if err := json.Unmarshal(call("listMedia", nil), &visible); err != nil || len(visible.Items) != 0 {
		t.Fatal("unlabeled template visible")
	}
	edit := hyperv.MediaMetaEdit{Ref: files[0].Ref, Version: files[0].Version, DisplayName: "Windows 11", SystemID: "WIN11-ac1bf6", GuestOS: "windows", Generation: 1, VirtualSize: 32 << 30}
	call("saveMediaMeta", edit)
	if after := catalog(); after.GuestOS != "windows" || after.DisplayName != "Windows 11" || after.SystemID != "WIN11-ac1bf6" {
		t.Fatalf("wrong media: %+v", after)
	}
	ports := map[string]any{"router": map[string]string{"url": "https://router.test", "username": "test"}, "routerPassword": "fixture-password", "bridge": "vmbr0", "natPool": "192.168.9.0/24", "natInterface": "wan1", "rescueIp": "192.168.9.10", "forwardAddress": "router.test", "forwardPortStart": 40001, "forwardPortEnd": 40010, "vsockPortStart": 51001, "vsockPortEnd": 51010}
	save("port-mapping", ports)
	if s.Router == nil || s.Config.ForwardPortStart != 40001 || len(s.NetworkCatalog()) != 2 {
		t.Fatalf("forwarding not applied")
	}
	if strings.Contains(string(call("readPageSettings", nil)), "fixture-password") {
		t.Fatal("returned router password")
	}
	ports["routerPassword"] = ""
	ports["router"] = map[string]string{"url": "https://other.test", "username": "test"}
	if _, err := m.CallWeb(ctx, v.Package, v.WebRevision, "settings", "savePageSection", marshalJSON(map[string]any{"section": "port-mapping", "values": ports})); err == nil {
		t.Fatal("reused saved password on a different router")
	}
	media["templateRoots"] = []string{filepath.Join(dir, "missing")}
	if _, err := m.CallWeb(ctx, v.Package, v.WebRevision, "settings", "savePageSection", marshalJSON(map[string]any{"section": "media", "values": media})); err == nil {
		t.Fatal("accepted an invalid template directory")
	}
	reloaded, err := pve.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	_, fresh, err := pve.New(ctx, reloaded, 2, run)
	if err != nil || len(fresh.MediaRoots) != 3 || len(fresh.StoragePools) != 2 || fresh.StoragePools[0].LimitBytes != 500<<30 || fresh.Limits.CPU == nil || *fresh.Limits.CPU != 64 || fresh.ForwardPortStart != 40001 || fresh.BackupRoot != s.Config.BackupRoot {
		t.Fatalf("after restart: %+v %v", fresh, err)
	}
}

func (quotaHost) Execute(_ context.Context, op string, _ any) (json.RawMessage, error) {
	if op != "host" {
		return nil, fmt.Errorf("unexpected host action: %s", op)
	}
	return json.RawMessage(`{"instances":7,"logicalCPU":16,"allocatedCPU":28,"memory":68719476736,"allocatedMemory":34359738368}`), nil
}

func TestPVEHostSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pve.json")
	if err := os.WriteFile(path, []byte(`{"node":"pve","backup":"store","bridgeFirewall":true,"limits":{"cpu":256}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := pve.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &hyperv.Service{Config: hyperv.Config{
		VSOCK: map[string]string{}, Limits: cfg.Limits,
		Networks: []hyperv.HostNetwork{{ID: 3, Name: "NAT", Switch: "vmbr0", Role: host.NATNetwork, NATPool: "192.168.9.0/24"}},
	}, Platform: quotaHost{}, NetworkPolicyPath: filepath.Join(dir, "network-settings.json")}
	m, store, err := bootstrap.Open(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer m.Close()
	if err := RegisterPVE(m, s, path, dir); err != nil {
		t.Fatal(err)
	}
	v, err := m.Get("com.openqz.pve")
	if err != nil {
		t.Fatal(err)
	}
	var settingsPage string
	for _, link := range v.Sidebar {
		if link.Label == "宿主机设置" {
			settingsPage = link.Page
		}
	}
	if settingsPage == "" {
		t.Fatal("PVE sidebar has no host settings")
	}
	call := func(page, name, body string) (json.RawMessage, error) {
		return m.CallWeb(context.Background(), v.Package, v.WebRevision, page, name, json.RawMessage(body))
	}
	capacity := func() host.Capacity {
		t.Helper()
		body, err := call("overview", "capacity", "{}")
		if err != nil {
			t.Fatal(err)
		}
		var result host.Capacity
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if c := capacity(); c.CPU.EffectiveLimit == nil || *c.CPU.EffectiveLimit != 256 {
		t.Fatalf("initial capacity: %+v", c)
	}
	type quotaFields struct{ Instances, CPU, MemoryBytes string }
	read := func() quotaFields {
		t.Helper()
		body, err := call(settingsPage, "readPageSettings", "{}")
		if err != nil {
			t.Fatal(err)
		}
		var result quotaFields
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if got := read(); got.CPU != "256" || got.Instances != "" || got.MemoryBytes != "" {
		t.Fatalf("initial settings: %+v", got)
	}
	save := `{"section":"host","values":{"instances":"0","cpu":"","memoryBytes":"69256347648"}}`
	if _, err := call("overview", "savePageSection", save); err == nil {
		t.Fatal("overview can change quota")
	}
	if _, err := call(settingsPage, "savePageSection", save); err != nil {
		t.Fatal(err)
	}
	c := capacity()
	if c.CPU.AdminLimit != nil || c.CPU.EffectiveLimit == nil || *c.CPU.EffectiveLimit != 16 || c.Instances.AdminLimit == nil || *c.Instances.AdminLimit != 0 || c.MemoryBytes.AdminLimit == nil || *c.MemoryBytes.AdminLimit != 69256347648 {
		t.Fatalf("stale capacity: %+v", c)
	}
	if _, err := call(settingsPage, "savePageSection", `{"section":"network","values":{"networks":[{"id":"3","name":"NAT","switch":"vmbr0","role":"nat","ipSource":"custom","natPool":"192.168.77.0/24"}]}}`); err != nil {
		t.Fatal(err)
	}
	if s.NetworkCatalog()[0].NATPool != "192.168.77.0/24" {
		t.Fatal("network policy was not applied")
	}
	for _, bad := range []string{
		`{"section":"host","values":{"cpu":"-1","instances":"","memoryBytes":""}}`,
		`{"section":"host","values":{"cpu":"30","instances":"","memoryBytes":"","backup":"other"}}`,
		`{"section":"host","values":{"cpu":"30"}}`,
		`{"section":"storage","values":{"storagePools":[]}}`,
	} {
		if _, err := call(settingsPage, "savePageSection", bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.CallWeb(ctx, v.Package, v.WebRevision, settingsPage, "savePageSection", json.RawMessage(`{"section":"host","values":{"cpu":"16","instances":"","memoryBytes":""}}`)); err == nil {
		t.Fatal("applied a cancelled quota update")
	}
	saved, err := pve.Load(path)
	if err != nil || saved.Node != "pve" || saved.Backup != "store" || !saved.BridgeFirewall || saved.Limits.CPU != nil || saved.Limits.Instances == nil || *saved.Limits.Instances != 0 || saved.Limits.MemoryBytes == nil || *saved.Limits.MemoryBytes != 69256347648 {
		t.Fatalf("persisted config: %+v, %v", saved, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := call(settingsPage, "savePageSection", `{"section":"host","values":{"cpu":"40","instances":"","memoryBytes":""}}`); err == nil {
		t.Fatal("saved without a valid config")
	}
	if s.Config.Limits.CPU != nil || s.Config.Limits.Instances == nil || *s.Config.Limits.Instances != 0 {
		t.Fatal("failed save changed running limits")
	}
}
