package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	hostv1 "openqz/controller/sdk/host/v1"
)

func TestVersionDoesNotRequireRuntime(t *testing.T) {
	var out, stderr bytes.Buffer
	original := version
	defer func() { version = original }()
	version = "v1.2.3-beta.4"
	if err := run([]string{"--version"}, &out, &stderr); err != nil || out.String() != "v1.2.3-beta.4\n" {
		t.Fatalf("version: stdout=%q stderr=%q err=%v", &out, &stderr, err)
	}
}

func TestStatusDiscoversBuiltInContractsFromCleanHome(t *testing.T) {
	home := t.TempDir()
	var stdout, stderr bytes.Buffer
	readStatus := func() map[hostv1.Capability]bool {
		t.Helper()
		stdout.Reset()
		if err := run([]string{"-home", home, "status"}, &stdout, &stderr); err != nil {
			t.Fatalf("status failed: %v (%s)", err, stderr.String())
		}
		var result struct {
			Stage     string `json:"stage"`
			Contracts []struct {
				Name        hostv1.Capability `json:"name"`
				BuiltIn     bool              `json:"built_in"`
				RoutePrefix string            `json:"route_prefix"`
				Providers   []struct {
					Enabled bool `json:"enabled"`
				} `json:"providers"`
			} `json:"contracts"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Stage != "foundation" {
			t.Fatalf("unexpected stage: %q", result.Stage)
		}
		got := make(map[hostv1.Capability]bool)
		for _, c := range result.Contracts {
			got[c.Name] = c.BuiltIn
			if c.Name == hostv1.CapGuest && c.RoutePrefix != "" {
				t.Fatalf("GuestService published a route prefix: %q", c.RoutePrefix)
			}
			if c.Name != "plugin" && len(c.Providers) != 0 {
				t.Fatalf("no business providers installed: %+v", c)
			}
		}
		return got
	}
	required := []hostv1.Capability{
		hostv1.CapLifecycle, hostv1.CapProvisioning, hostv1.CapNetwork, hostv1.CapStorage, hostv1.CapMedia,
		hostv1.CapSnapshot, hostv1.CapBackup, hostv1.CapPortMapping, hostv1.CapWebSite, hostv1.CapVNC, hostv1.CapGuest,
	}
	original := readStatus()
	if len(original) != len(required)+1 || !original["plugin"] {
		t.Fatalf("expected built-in plugin plus all host contracts, got %v", original)
	}
	for _, cap := range required {
		if !original[cap] {
			t.Errorf("missing built-in contract %q", cap)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "data", "db", "core", "main.sqlite")); err != nil {
		t.Fatalf("runtime DB missing: %v", err)
	}
	custom := filepath.Join(home, "Interface")
	if err := os.Mkdir(custom, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "lifecycle.v1.json"), []byte("invalid local override"), 0600); err != nil {
		t.Fatal(err)
	}
	if !readStatus()[hostv1.CapLifecycle] {
		t.Fatal("local file replaced a built-in contract")
	}
}
