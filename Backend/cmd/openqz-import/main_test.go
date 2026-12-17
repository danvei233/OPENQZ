package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"openqz/internal/store"
)

// Exercise the release entry point with an offline snapshot on machines with Python.
func TestLegacyMigrationCommand(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("Python 3 required")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "openqz-import.exe")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	key := make([]byte, 32)
	dsn := filepath.Join(dir, "master.db")
	db, err := store.Open("sqlite", dsn, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = db.AddAdmin(ctx, "admin", "original"); err != nil {
		t.Fatal(err)
	}
	if err = db.EnsureProvisioningTemplate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	write := func(name string, value any) string {
		path := filepath.Join(dir, name)
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	config := write("openqz.json", map[string]string{
		"dbDriver": "sqlite", "dbDSN": dsn, "storageKey": base64.StdEncoding.EncodeToString(key),
	})
	source := write("rows.json", map[string][]map[string]string{
		"admin_admin": {}, "admin_role": {}, "config": {},
		"user":         {{"id": "2", "username": "owner", "status": "normal"}},
		"servers_node": {{"id": "4", "node_name": "Example", "virtual_type": "hyper-v", "node_ip": "192.0.2.4", "apikey": "node-secret"}},
		"host_vps": {
			{"id": "50", "user_id": "2", "host_name": "vm", "node_id": "4", "from_type": "1", "state": "2", "virtual_type": "hyper-v", "panel_password": "panel-secret", "ip": "192.0.2.50"},
			{"id": "51", "is_delete": "1"},
		},
		"servers_ipv4": {{"id": "9", "ip": "192.0.2.50"}},
	})
	if fixture := os.Getenv("OPENQZ_TEST_LEGACY_SOURCE"); fixture != "" {
		source = fixture
	}
	migrate := func(mode string) []byte {
		out, err := exec.Command(python, "../../../Deploy/legacy/migrate-qz.py",
			"--importer", binary, "--source", source, "--config", config,
			"--archive", filepath.Join(dir, mode), mode).CombinedOutput()
		if bytes.Contains(out, []byte("-secret")) {
			t.Fatal("migration output exposed credentials")
		}
		if err != nil {
			t.Fatalf("migration: %v: %s", err, out)
		}
		return out
	}
	before, err := os.ReadFile(dsn)
	if err != nil {
		t.Fatal(err)
	}
	migrate("--dry-run")
	if after, err := os.ReadFile(dsn); err != nil || !bytes.Equal(before, after) {
		t.Fatal("preview changed the master database")
	}
	if out := migrate("--apply"); !bytes.Contains(out, []byte(`"integrity": "ok"`)) {
		t.Fatalf("missing independent SQLite verification: %s", out)
	}
}
