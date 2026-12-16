package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"openqz/internal/master"
)

func TestNumericIDMigrationPreservesPendingAddressPlan(t *testing.T) {
	ctx := context.Background()
	dbPath := t.TempDir() + "/legacy-addresses.db"
	key := make([]byte, 32)
	before, err := Open("sqlite", dbPath, key)
	if err != nil {
		t.Fatal(err)
	}
	// Older stores can contain a decimal string just beyond JS's safe range.
	// Keep its original spelling as an alias and assign a fresh safe integer.
	const taskID, instanceID, nodeID, ipID, poolID = "task-old", "9007199254740993", "node-old", "ip-old", "pool-old"
	const address = "192.0.2.10"
	now := time.Now().UTC()
	plan := master.NetworkPlan{
		Task:         master.Task{ID: taskID, InstanceID: instanceID, State: "pending", Action: "ip_add"},
		AddedAddress: address,
		Network:      map[string]any{"eth1": map[string]any{"ip": address}},
		Changes: []master.NetworkResourceChange{{
			ID: ipID, Before: map[string]any{"id": ipID, "ip": address, "poolId": poolID},
			After: map[string]any{"id": ipID, "ip": address, "poolId": poolID, "instanceId": instanceID},
		}},
	}
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&nodeRow{ID: nodeID, Name: "Qinzhou"},
		&instanceRow{ID: instanceID, NodeID: nodeID, BusyTask: taskID, Name: "vm-legacy", State: "running"},
		&taskRow{ID: taskID, InstanceID: instanceID, Action: plan.Task.Action, State: plan.Task.State, CreatedAt: now},
		&resourceRow{ID: ipID, Kind: "public-ips", Identity: address, DataJSON: `{"ip":"` + address + `","poolId":"` + poolID + `","pendingTask":"` + taskID + `"}`},
		&resourceRow{ID: poolID, Kind: "ip-pools", Identity: "legacy", DataJSON: `{"name":"legacy"}`},
		&ipClaimRow{Address: address, InstanceID: instanceID, TaskID: taskID},
		&networkPlanRow{ID: taskID, PlanJSON: string(body)},
	} {
		if err := before.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := before.db.Delete(&settingRow{Key: numericIdentityVersion}).Error; err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := Open("sqlite", dbPath, key)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	task, err := current.Task(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	var stored networkPlanRow
	if err := current.db.Where("id = ?", task.ID).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	var migrated master.NetworkPlan
	if err := json.Unmarshal([]byte(stored.PlanJSON), &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.Task.ID != task.ID || migrated.Task.InstanceID != task.InstanceID || !master.ValidBusinessID(task.InstanceID) || !master.ValidBusinessID(migrated.Changes[0].ID) {
		t.Fatalf("pending network plan references were not converted: %+v", migrated)
	}
	resolved, err := master.New(current, nil).ResolveID(ctx, "instance", instanceID)
	if err != nil || resolved != task.InstanceID {
		t.Fatalf("the exact legacy identifier was not retained: %q %v", resolved, err)
	}
	if err := current.FinishNetworkChange(ctx, migrated, true, "", now); err != nil {
		t.Fatal(err)
	}
	ip, err := current.Resource(ctx, "public-ips", ipID)
	if err != nil || ip["instanceId"] != task.InstanceID || ip["pendingTask"] != nil {
		t.Fatalf("pending IP change did not complete after migration: %+v %v", ip, err)
	}
	var claim ipClaimRow
	if err := current.db.Where("address = ?", address).Take(&claim).Error; err != nil || claim.InstanceID != task.InstanceID || publicID(claim.TaskID) != "" {
		t.Fatalf("pending IP reservation did not bind to instance: %+v %v", claim, err)
	}
}

func TestNumericIDMigrationPreservesCredentialsSessionsAndCallbacks(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/legacy.db?_pragma=foreign_keys(1)"
	key := make([]byte, 32)
	current, err := Open("sqlite", path, key)
	if err != nil {
		t.Fatal(err)
	}
	oldNode, oldInstance, oldCustomer, oldTask := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	credential, err := current.encrypt(oldNode, "unchanged-node-credential")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := current.encrypt("task-system/"+oldTask+"/"+oldInstance, "unchanged-system-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"DROP TABLE openqz_nodes", "DROP TABLE openqz_instances", "DROP TABLE openqz_customers", "DROP TABLE openqz_tasks", "DROP TABLE openqz_admins",
		"CREATE TABLE openqz_nodes (id TEXT PRIMARY KEY, name TEXT, type TEXT, secret TEXT, url TEXT)",
		"CREATE TABLE openqz_customers (id TEXT PRIMARY KEY, username TEXT)",
		"CREATE TABLE openqz_instances (id TEXT PRIMARY KEY, name TEXT, node_id TEXT NOT NULL REFERENCES openqz_nodes(id), customer_id TEXT REFERENCES openqz_customers(id), state TEXT, busy_task TEXT NOT NULL)",
		"CREATE TABLE openqz_tasks (id TEXT PRIMARY KEY, instance_id TEXT NOT NULL REFERENCES openqz_instances(id), action TEXT, state TEXT, previous_state TEXT, created_at DATETIME, updated_at DATETIME, pending_system_secret TEXT)",
		"CREATE TABLE openqz_admins (username TEXT, password_hash TEXT, PRIMARY KEY (username))",
		"CREATE INDEX test_numeric_name_index ON openqz_instances (name)",
		"CREATE VIEW test_numeric_instance_view AS SELECT name FROM openqz_instances",
		"CREATE TABLE migration_trigger_log (event TEXT)",
		"CREATE TRIGGER test_numeric_instance_trigger AFTER UPDATE OF busy_task ON openqz_instances BEGIN INSERT INTO migration_trigger_log VALUES ('updated'); END",
		"DELETE FROM openqz_settings WHERE key NOT IN ('_rbac_lock', '_provisioning_ip_lock')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO openqz_nodes VALUES (?, ?, ?, ?, ?)", []any{oldNode, "Qinzhou", "kvm", credential, "http://127.0.0.1:8000"}},
		{"INSERT INTO openqz_customers VALUES (?, ?)", []any{oldCustomer, "alice"}},
		{"INSERT INTO openqz_instances VALUES (?, ?, ?, ?, ?, ?)", []any{oldInstance, "existing-vm", oldNode, oldCustomer, "creating", oldTask}},
		{"INSERT INTO openqz_tasks VALUES (?, ?, ?, ?, ?, ?, ?, ?)", []any{oldTask, oldInstance, "create", "pending", "creating", now, now, pending}},
		{"INSERT INTO openqz_admins VALUES (?, ?)", []any{"root", "existing-admin-hash"}},
		{"INSERT INTO openqz_sessions (hash, kind, subject, expires_at) VALUES (?, ?, ?, ?)", []any{"existing-session", "customer", oldCustomer, now.Add(time.Hour)}},
	} {
		if err := db.Exec(stmt.query, stmt.args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	sqldb, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqldb.Close(); err != nil {
		t.Fatal(err)
	}
	wrongKey := make([]byte, len(key))
	wrongKey[0] = 1
	if unexpected, err := Open("sqlite", path, wrongKey); err == nil {
		_ = unexpected.Close()
		t.Fatal("migration with the wrong encryption key succeeded")
	}
	check, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var original struct{ ID, Class string }
	if err := check.Raw(`SELECT id, typeof(id) AS class FROM openqz_instances`).Scan(&original).Error; err != nil || original.ID != oldInstance || original.Class != "text" {
		t.Fatalf("failed migration changed legacy IDs: %+v %v", original, err)
	}
	if hasIdentityColumn(check, "openqz_admins", "id") {
		t.Fatal("failed migration did not roll back changes to the old schema")
	}
	checkSQL, err := check.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkSQL.Close(); err != nil {
		t.Fatal(err)
	}
	current, err = Open("sqlite", path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	admin, err := current.Admin(ctx, "root")
	if err != nil || !master.ValidBusinessID(admin.ID) || admin.PasswordHash != "existing-admin-hash" {
		t.Fatalf("administrator login record not preserved: id=%q err=%v", admin.ID, err)
	}
	var primaryKey struct{ Name, Type string }
	if err := current.db.Raw(`SELECT name, type FROM pragma_table_info('openqz_admins') WHERE pk = 1`).Scan(&primaryKey).Error; err != nil {
		t.Fatal(err)
	}
	if primaryKey.Name != "id" || !strings.Contains(strings.ToUpper(primaryKey.Type), "INT") {
		t.Fatalf("expected integer administrator primary key, got %+v", primaryKey)
	}
	var schemaArtifacts int
	if err := current.db.Raw(`SELECT count(*) FROM sqlite_master WHERE name IN ('test_numeric_name_index','test_numeric_instance_view','test_numeric_instance_trigger')`).Scan(&schemaArtifacts).Error; err != nil || schemaArtifacts != 3 {
		t.Fatalf("index, trigger or view lost after migration: count=%d err=%v", schemaArtifacts, err)
	}
	var events int
	if err := current.db.Raw(`SELECT count(*) FROM migration_trigger_log`).Scan(&events).Error; err != nil || events != 0 {
		t.Fatalf("migration unexpectedly ran application triggers: count=%d err=%v", events, err)
	}
	instance, err := current.Instance(ctx, oldInstance)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{instance.ID, instance.NodeID, instance.CustomerID, instance.BusyTask} {
		if value, err := strconv.ParseUint(id, 10, 53); err != nil || value == 0 {
			t.Fatalf("expected positive JS-safe identifier, got %q", id)
		}
	}
	var types struct{ ID, NodeID, CustomerID, BusyTask string }
	if err := current.db.Raw("SELECT typeof(id) AS id, typeof(node_id) AS node_id, typeof(customer_id) AS customer_id, typeof(busy_task) AS busy_task FROM openqz_instances").Scan(&types).Error; err != nil {
		t.Fatal(err)
	}
	if types.ID != "integer" || types.NodeID != "integer" || types.CustomerID != "integer" || types.BusyTask != "integer" {
		t.Fatalf("expected integer SQLite values, got %+v", types)
	}
	var foreignKeys int
	if err := current.db.Raw(`SELECT count(*) FROM pragma_foreign_key_list('openqz_instances')`).Scan(&foreignKeys).Error; err != nil || foreignKeys != 2 {
		t.Fatalf("foreign keys were lost after migration: count=%d err=%v", foreignKeys, err)
	}
	node, err := current.Node(ctx, oldNode)
	if err != nil || node.ID != instance.NodeID || node.APIKey != "unchanged-node-credential" {
		t.Fatalf("legacy alias or encrypted credential lost: id=%q err=%v", node.ID, err)
	}
	session, err := current.Session(ctx, "existing-session")
	if err != nil || session.Principal.ID != instance.CustomerID {
		t.Fatalf("customer session no longer resolves: %+v %v", session.Principal, err)
	}
	var task taskRow
	if err := current.db.Where("id = ?", instance.BusyTask).Take(&task).Error; err != nil {
		t.Fatal(err)
	}
	password, err := current.decrypt("task-system/"+task.ID+"/"+task.InstanceID, task.PendingSystemSecret)
	if err != nil || password != "unchanged-system-password" {
		t.Fatalf("pending system credential lost: %v", err)
	}
	service := master.New(current, nil)
	if err := service.WireCallbackMessage(ctx, oldTask, "create", true, ""); err != nil {
		t.Fatal(err)
	}
	instance, err = current.Instance(ctx, instance.ID)
	if err != nil || instance.State != "running" || instance.BusyTask != "" {
		t.Fatalf("original callback no longer completes the task: %+v %v", instance, err)
	}
	if err := current.db.Raw(`SELECT count(*) FROM migration_trigger_log`).Scan(&events).Error; err != nil || events != 1 {
		t.Fatalf("callback did not run preserved trigger: count=%d err=%v", events, err)
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	current, err = Open("sqlite", path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	reopened, err := current.Instance(ctx, oldInstance)
	if err != nil || reopened.ID != instance.ID || reopened.State != "running" {
		t.Fatalf("identifier or instance changed on second boot: %+v %v", reopened, err)
	}
}
