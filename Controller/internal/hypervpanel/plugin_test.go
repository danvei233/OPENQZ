package hypervpanel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/hyperv"
)

func TestPanelRegistrationAndSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hyperv.json")
	oldMedia := filepath.Join(dir, "legacy", "old.vhdx")
	initial, err := json.Marshal(map[string]any{"hostId": 1, "mediaRoots": []string{filepath.Dir(oldMedia)}, "mediaIds": map[string]int{oldMedia: 4001}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	manager, store, err := bootstrap.Open(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer manager.Close()
	activeService := &hyperv.Service{}
	if err := Register(manager, activeService, path); err != nil {
		t.Fatal(err)
	}
	expectedProviders := map[string]string{
		"lifecycle.v1":    "com.openqz.hyperv.lifecycle",
		"provisioning.v1": "com.openqz.hyperv.provisioning",
		"network.v1":      "com.openqz.hyperv.network",
		"storage.v1":      "com.openqz.hyperv.storage",
		"snapshot.v1":     "com.openqz.hyperv.snapshot",
		"backup.v1":       "com.openqz.hyperv.backup",
		"port-mapping.v1": "com.openqz.hyperv.port-mapping",
		"media.v1":        "com.openqz.hyperv.media",
	}
	for _, contract := range manager.Contracts() {
		if expected := expectedProviders[contract.Name]; expected != "" {
			found := false
			for _, provider := range contract.Providers {
				if provider.Package == expected && provider.Status == "running" {
					found = true
				}
			}
			if !found {
				t.Errorf("contract %s missing provider %s: %+v", contract.Name, expected, contract.Providers)
			}
			delete(expectedProviders, contract.Name)
		}
	}
	if len(expectedProviders) > 0 {
		t.Fatalf("contracts not exposed: %+v", expectedProviders)
	}
	for _, packageName := range []string{
		"com.openqz.hyperv.lifecycle", "com.openqz.hyperv.provisioning",
		"com.openqz.hyperv.network", "com.openqz.hyperv.storage",
		"com.openqz.hyperv.snapshot", "com.openqz.hyperv.backup",
		"com.openqz.hyperv.port-mapping", "com.openqz.hyperv.media",
		"com.openqz.hyperv.web-site",
	} {
		view, err := manager.Get(packageName)
		if err != nil || len(view.Sidebar) != 1 || view.WebRevision == "" {
			t.Errorf("module %s is not independently registered: %+v %v", packageName, view, err)
		}
	}
	view, err := manager.Get("com.openqz.hyperv")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Sidebar) != 4 || view.WebRevision == "" {
		t.Fatalf("missing pages: %+v", view)
	}
	if _, err := manager.WebFile(view.Package, view.WebRevision, "page.mjs"); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"backupRoot":"","rescueIp":"","natInterface":"","mediaRoots":[],"instances":"3","cpu":"8","memoryBytes":"4294967296"}`)
	if _, err := manager.CallWeb(context.Background(), view.Package, view.WebRevision, "settings", "save", input); err != nil {
		t.Fatal(err)
	}
	cfg, err := hyperv.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MediaIDs) != 0 {
		t.Fatal("detached root still exposes media IDs")
	}
	if cfg.HostID != 1 || cfg.Limits.CPU == nil || *cfg.Limits.CPU != 8 || cfg.Limits.Instances == nil || *cfg.Limits.Instances != 3 {
		t.Fatalf("bad persisted config: %+v", cfg)
	}
	if activeService.Config.Limits.CPU == nil || *activeService.Config.Limits.CPU != 8 {
		t.Fatalf("saved settings were not applied to the running service: %+v", activeService.Config)
	}
	if _, err := manager.CallWeb(context.Background(), view.Package, view.WebRevision, "overview", "save", input); err == nil {
		t.Fatal("overview unexpectedly permits save")
	}
}

func TestSettingsPreserveManagedHostIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hyperv.json")
	if err := os.WriteFile(path, []byte(`{"hostId":101,"instances":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	service := &hyperv.Service{Config: hyperv.Config{HostID: 7}}
	p := &plugin{service: service, path: path}
	_, err := p.Call(context.Background(), "saveHost", json.RawMessage(`{"instances":"3","cpu":"8","memoryBytes":"4294967296"}`))
	if err != nil {
		t.Fatal(err)
	}
	config, err := hyperv.LoadConfig(path)
	if err != nil || config.HostID != 7 || service.HostID() != 7 {
		t.Fatalf("managed identity changed config=%+v runtime=%d error=%v", config, service.HostID(), err)
	}
}

func TestPageSettingsPreserveLargeIDs(t *testing.T) {
	input := json.RawMessage(`{"storagePools":[{"id":9007199254740993,"name":"system"}],"networkId":9007199254740995,"limitBytes":1073741824}`)
	outgoing, err := pageJSON(input)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal(outgoing, &values); err != nil {
		t.Fatal(err)
	}
	pool := values["storagePools"].([]any)[0].(map[string]any)
	if pool["id"] != "9007199254740993" || values["networkId"] != "9007199254740995" {
		t.Fatalf("page lost ID precision: %s", outgoing)
	}
	incoming, err := convertPageJSON(outgoing, false)
	if err != nil || string(incoming) != `{"limitBytes":1073741824,"networkId":9007199254740995,"storagePools":[{"id":9007199254740993,"name":"system"}]}` {
		t.Fatalf("settings lost ID precision: %s, %v", incoming, err)
	}
}
