package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

func TestLegacyImportMaster(t *testing.T) {
	for _, driver := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "master.db")
			if driver != "sqlite" {
				dsn = os.Getenv("OPENQZ_TEST_LEGACY_" + strings.ToUpper(driver) + "_DSN")
				if dsn == "" {
					t.Skip("requires a dedicated empty test database")
				}
			}
			key, ctx := make([]byte, 32), context.Background()
			db, err := Open(driver, dsn, key)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.HostControl(); err != nil {
				t.Fatal(err)
			}
			if err = db.AddAdmin(ctx, "admin", "original"); err != nil {
				t.Fatal(err)
			}
			if err = db.EnsureProvisioningTemplate(ctx); err != nil {
				t.Fatal(err)
			}
			tables := archivedPortFixture()
			tables["admin_admin"][0]["password"] = "unsupported"
			tables["user"] = []map[string]string{{"id": "9", "username": "Owner", "password": "legacy-secret"}}
			tables["host_vps"][0]["user_id"] = "9"
			tables["host_vps"][0]["buy_time"] = "2025-06-15 12:00:00"
			tables["servers_node"][0]["controllerHostId"] = "123"
			migrate := func(apply bool) error {
				report := new(legacyqz.Report)
				batch, err := legacyqz.PrepareForMaster(tables, report)
				if err != nil {
					t.Fatal(err)
				}
				return ImportLegacyMaster(ctx, driver, dsn, key, batch, report, apply)
			}
			if err := migrate(false); err != nil {
				t.Fatal(err)
			}
			if nodes, err := db.Nodes(ctx); err != nil || len(nodes) != 0 {
				t.Fatalf("dry-run changed master: %v", err)
			}
			tables["host_vps"] = append(tables["host_vps"], map[string]string{
				"id": "11", "node_id": "6", "host_name": "other", "virtual_type": "kvm",
				"from_type": "1", "state": "2", "ip": "192.0.2.10",
			})
			if err := migrate(true); err == nil {
				t.Fatal("expected duplicate IP claim to roll back import")
			}
			tables["host_vps"] = tables["host_vps"][:1]
			if err := migrate(true); err != nil {
				t.Fatal(err)
			}
			if err := migrate(true); err == nil {
				t.Fatal("repeat import accepted")
			}
			admin, err := db.Admin(ctx, "admin")
			if err != nil || admin.PasswordHash != "original" {
				t.Fatalf("initial admin changed: %v", err)
			}
			i, err := db.InstanceByName(ctx, "guest")
			if err != nil || i.BusyTask != "" || i.CustomerID == "" {
				t.Fatalf("invalid imported instance: %v", err)
			}
			nodes, err := db.Nodes(ctx)
			if err != nil || len(nodes) != 1 || nodes[0].ID != i.NodeID {
				t.Fatalf("invalid legacy node mapping: %v", err)
			}
			if host, inst, err := master.ControllerIDs(nodes[0], i); err != nil || host != 0 || inst != 0 {
				t.Fatalf("expected legacy route: %d %d %v", host, inst, err)
			}
			c, err := db.Customer(ctx, i.CustomerID)
			if err != nil || !c.Disabled || c.Username != "owner" || c.PasswordHash != "" {
				t.Fatalf("invalid customer mapping: %v", err)
			}
		})
	}
}

func TestLegacyImportRefusesOccupiedMaster(t *testing.T) {
	ctx, key := context.Background(), make([]byte, 32)
	dsn := filepath.Join(t.TempDir(), "occupied.db")
	db, err := Open("sqlite", dsn, key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.AddAdmin(ctx, "admin", "original"); err != nil {
		t.Fatal(err)
	}
	if err = db.AddNode(ctx, master.Node{ID: "101", Name: "existing", APIKey: "local"}); err != nil {
		t.Fatal(err)
	}
	report := new(legacyqz.Report)
	batch, err := legacyqz.PrepareForMaster(archivedPortFixture(), report)
	if err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		err := ImportLegacyMaster(ctx, "sqlite", dsn, key, batch, report, apply)
		if err == nil || !strings.Contains(err.Error(), "empty master") {
			t.Fatalf("expected refusal for non-empty master: %v", err)
		}
	}
	if nodes, err := db.Nodes(ctx); err != nil || len(nodes) != 1 || nodes[0].Name != "existing" {
		t.Fatalf("occupied master changed: %v", err)
	}
}
