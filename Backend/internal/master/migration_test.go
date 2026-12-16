package master_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"openqz/internal/master"
	"openqz/internal/store"
)

type migrationNode struct {
	fail      bool
	cancelled bool
	cancelErr error
}

func (m *migrationNode) Execute(_ context.Context, _ master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	return master.NodeResult{Pending: true}, nil
}
func (m *migrationNode) Migrate(_ context.Context, _, _ master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	if m.fail {
		return master.NodeResult{}, errors.New("connection lost")
	}
	return master.NodeResult{Pending: true}, nil
}
func (m *migrationNode) CancelMigration(_ context.Context, _, _ master.Node, _ master.Instance, _ string) error {
	m.cancelled = true
	return m.cancelErr
}

func TestMigrationRetainsSourceUntilSuccessfulCallback(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/migration.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &migrationNode{}
	svc := master.New(db, client)
	source, err := svc.AddNode(ctx, master.Node{Name: "source", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "source"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := svc.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://127.0.0.1:1235", APIKey: "target", Options: map[string]any{"switch1": "target-switch"}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := svc.Create(ctx, master.Instance{Name: "vm-one", NodeID: source.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	client.fail = true
	task, err := svc.Migrate(ctx, admin, job.InstanceID, target.ID, "")
	if err != nil || task.State != "unknown" || !strings.Contains(task.Message, "节点未返回可确认的迁移结果") || strings.Contains(task.Message, "connection lost") {
		t.Fatalf("unknown migration: %+v %v", task, err)
	}
	instance, err := svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.NodeID != source.ID || instance.State != "migrating" {
		t.Fatalf("source retained: %+v %v", instance, err)
	}
	if err := svc.DeleteNode(ctx, target.ID); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("target deletion: %v", err)
	}
	if err := svc.MigrationProgress(ctx, task.ID, "下载中"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CallbackMessage(ctx, task.ID, "migrate", false, "目标失败"); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.NodeID != source.ID || instance.State != "migration_failed" {
		t.Fatalf("failed migration: %+v %v", instance, err)
	}
	failed, err := db.Task(ctx, task.ID)
	if err != nil || failed.Message != "目标失败" || failed.SourceNodeID != source.ID || failed.TargetNodeID != target.ID {
		t.Fatalf("evidence: %+v %v", failed, err)
	}
	client.fail = false
	task, err = svc.Migrate(ctx, admin, job.InstanceID, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	svc.Now = func() time.Time { return task.CreatedAt.Add(72 * time.Hour) }
	if err := svc.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, job.InstanceID)
	if err != nil || instance.NodeID != target.ID || instance.State != "running" {
		t.Fatalf("success: %+v %v", instance, err)
	}
	options, ok := instance.Network["_qz_creation_options"].(map[string]any)
	if !ok || options["switch1"] != "target-switch" {
		t.Fatalf("target options: %+v", instance.Network)
	}
}

func TestConfirmedMigrationCancellationReleasesInstanceAndIgnoresLateCallbacks(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/migration-cancel.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &migrationNode{}
	svc := master.New(db, client)
	source, err := svc.AddNode(ctx, master.Node{Name: "source", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "source"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := svc.AddNode(ctx, master.Node{Name: "target", Type: "hyperv", URL: "http://127.0.0.1:1235", APIKey: "target"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(ctx, master.Instance{Name: "cancel-vm", NodeID: source.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, created.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	task, err := svc.Migrate(ctx, admin, created.InstanceID, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	client.cancelErr = errors.New("target cancellation timed out")
	pending, err := svc.CancelMigration(ctx, admin, created.InstanceID)
	if err != nil || pending.State != "pending" {
		t.Fatalf("partial cancellation: %+v %v", pending, err)
	}
	instance, err := svc.Get(ctx, admin, created.InstanceID)
	if err != nil || instance.BusyTask != task.ID || instance.NodeID != source.ID {
		t.Fatalf("unconfirmed cancellation retained: %+v %v", instance, err)
	}
	client.cancelErr = nil
	cancelled, err := svc.CancelMigration(ctx, admin, created.InstanceID)
	if err != nil || !client.cancelled || cancelled.State != "cancelled" {
		t.Fatalf("confirmed cancellation: %+v %v", cancelled, err)
	}
	if err := svc.Callback(ctx, task.ID, "migrate", true); err != nil {
		t.Fatalf("late success: %v", err)
	}
	if err := svc.Callback(ctx, task.ID, "migrate", false); err != nil {
		t.Fatalf("late failure: %v", err)
	}
	if err := svc.MigrationProgress(ctx, task.ID, "迟到进度"); err != nil {
		t.Fatal(err)
	}
	instance, err = svc.Get(ctx, admin, created.InstanceID)
	if err != nil || instance.BusyTask != "" || instance.State != "running" || instance.NodeID != source.ID {
		t.Fatalf("cancelled source instance: %+v %v", instance, err)
	}
}
