package master_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"openqz/internal/master"
	"openqz/internal/store"
)

type recoveryNode struct{}

func (recoveryNode) Execute(_ context.Context, _ master.Node, _ master.Instance, _ master.Operation) (master.NodeResult, error) {
	return master.NodeResult{Pending: true}, nil
}

type locatedRecoveryNode struct {
	migrationNode
	nodeID, path, action string
}

type changingRecoveryStore struct {
	*store.Store
	beforeBackup func(context.Context) error
	stripSource  bool
}

func (s *changingRecoveryStore) Begin(ctx context.Context, instance master.Instance, task master.Task, create bool, principal master.Principal) error {
	if task.Action == "create_backup" && s.beforeBackup != nil {
		if err := s.beforeBackup(ctx); err != nil {
			return err
		}
	}
	return s.Store.Begin(ctx, instance, task, create, principal)
}

func (s *changingRecoveryStore) RecoveryPoint(ctx context.Context, instanceID, kind, id string) (master.RecoveryPoint, error) {
	point, err := s.Store.RecoveryPoint(ctx, instanceID, kind, id)
	if s.stripSource {
		point.SourceNodeID, point.SourceNodeName, point.SourcePath = "", "", ""
	}
	return point, err
}

func (n *locatedRecoveryNode) Execute(_ context.Context, node master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	n.nodeID, n.action = node.ID, op.Action
	n.path, _ = node.Options["backup_path"].(string)
	return master.NodeResult{Pending: true}, nil
}

func TestRecoveryPointSourceSurvivesPathChangesAndMigration(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/recovery-location.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &locatedRecoveryNode{}
	repository := &changingRecoveryStore{Store: db}
	svc := master.New(repository, client)
	source, err := svc.AddNode(ctx, master.Node{Name: "original-node", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "source", Options: map[string]any{"backup_path": `D:\original-backups`}})
	if err != nil {
		t.Fatal(err)
	}
	target, err := svc.AddNode(ctx, master.Node{Name: "new-node", Type: "hyperv", URL: "http://127.0.0.1:1235", APIKey: "target", Options: map[string]any{"backup_path": `E:\target-backups`}})
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(ctx, master.Instance{Name: "located-vm", NodeID: source.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20, BackupLimit: 1, SnapshotLimit: 1}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, created.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	principal := master.Principal{Kind: "instance", ID: created.InstanceID}
	repository.beforeBackup = func(ctx context.Context) error {
		concurrent := source
		concurrent.Options = map[string]any{"backup_path": `D:\concurrent-change`}
		return db.UpdateNode(ctx, concurrent)
	}
	backup, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "backup", "create", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, backup.ID, "create_backup", true); err != nil {
		t.Fatal(err)
	}
	points, err := svc.RecoveryPoints(ctx, principal, created.InstanceID, "backup")
	if err != nil || len(points) != 1 {
		t.Fatalf("backup list: %+v %v", points, err)
	}
	encoded, err := json.Marshal(points[0])
	if err != nil {
		t.Fatal(err)
	}
	var location map[string]any
	if err := json.Unmarshal(encoded, &location); err != nil {
		t.Fatal(err)
	}
	if location["sourceNodeId"] != source.ID || location["sourceNodeName"] != "original-node" || location["sourcePath"] != `D:\original-backups` {
		t.Fatalf("stored source: %s", encoded)
	}
	repository.stripSource = true
	if _, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "backup", "restore", points[0].ID); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("unverified legacy source: %v", err)
	}
	repository.stripSource = false
	source.Options["backup_path"] = `D:\changed-backups`
	if _, err := svc.UpdateNode(ctx, source); err != nil {
		t.Fatal(err)
	}
	restored, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "backup", "restore", points[0].ID)
	if err != nil || client.path != `D:\original-backups` {
		t.Fatalf("pinned backup directory: %s %v", client.path, err)
	}
	if err := svc.Callback(ctx, restored.ID, "restore_backup", true); err != nil {
		t.Fatal(err)
	}
	snapshot, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "snapshot", "create", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, snapshot.ID, "create_snapshot", true); err != nil {
		t.Fatal(err)
	}
	migrated, err := svc.Migrate(ctx, master.Principal{Kind: "admin"}, created.InstanceID, target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Callback(ctx, migrated.ID, "migrate", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "backup", "restore", points[0].ID); !errors.Is(err, master.ErrConflict) || !strings.Contains(err.Error(), "original-node") {
		t.Fatalf("cross-node restore explanation: %v", err)
	}
	snapshots, err := svc.RecoveryPoints(ctx, principal, created.InstanceID, "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "snapshot", "restore", snapshots[0].ID); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("cross-node checkpoint restore: %v", err)
	}
	if err := svc.DeleteNode(ctx, source.ID); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("backup source deletion: %v", err)
	}
	deleted, err := svc.ManageRecoveryPoint(ctx, principal, created.InstanceID, "backup", "remove", points[0].ID)
	if err != nil || client.nodeID != source.ID || client.path != `D:\original-backups` || client.action != "remove_backup" {
		t.Fatalf("original-node deletion: %s %s %s %v", client.nodeID, client.path, client.action, err)
	}
	if err := svc.Callback(ctx, deleted.ID, "remove_backup", true); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryPointLifecycleAndAuthorization(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/recovery.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, recoveryNode{})
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	create, err := service.Create(ctx, master.Instance{Name: "vm-recovery", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20, SnapshotLimit: 1, BackupLimit: 1}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, create.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	principal := master.Principal{Kind: "instance", ID: create.InstanceID}
	other := master.Principal{Kind: "instance", ID: "another-instance"}
	if _, err := service.RecoveryPoints(ctx, other, create.InstanceID, "snapshot"); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("unauthorized listing: %v", err)
	}
	if _, err := service.ManageRecoveryPoint(ctx, other, create.InstanceID, "snapshot", "create", ""); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("unauthorized creation: %v", err)
	}
	for _, kind := range []string{"snapshot", "backup"} {
		task, err := service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "create", "")
		if err != nil {
			t.Fatal(err)
		}
		points, err := service.RecoveryPoints(ctx, principal, create.InstanceID, kind)
		if err != nil || len(points) != 1 || points[0].State != "creating" {
			t.Fatalf("%s creation: %+v %v", kind, points, err)
		}
		if _, err := service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "create", ""); !errors.Is(err, master.ErrConflict) {
			t.Fatalf("concurrent task: %v", err)
		}
		if err := service.Callback(ctx, task.ID, "create_"+kind, true); err != nil {
			t.Fatal(err)
		}
		if _, err := service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "create", ""); !errors.Is(err, master.ErrConflict) {
			t.Fatalf("quota enforcement: %v", err)
		}
		pointID := points[0].ID
		if _, err := service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "restore", "wrong-id"); !errors.Is(err, master.ErrNotFound) {
			t.Fatalf("unknown point: %v", err)
		}
		task, err = service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "restore", pointID)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "restore_"+kind, false); err != nil {
			t.Fatal(err)
		}
		points, err = service.RecoveryPoints(ctx, principal, create.InstanceID, kind)
		if err != nil || points[0].State != "ready" {
			t.Fatalf("failed restore: %+v %v", points, err)
		}
		task, err = service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "remove", pointID)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "remove_"+kind, false); err != nil {
			t.Fatal(err)
		}
		points, err = service.RecoveryPoints(ctx, principal, create.InstanceID, kind)
		if err != nil || len(points) != 1 || points[0].State != "ready" {
			t.Fatalf("failed delete: %+v %v", points, err)
		}
		task, err = service.ManageRecoveryPoint(ctx, principal, create.InstanceID, kind, "remove", pointID)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "remove_"+kind, true); err != nil {
			t.Fatal(err)
		}
		if err := service.Callback(ctx, task.ID, "remove_"+kind, true); err != nil {
			t.Fatalf("duplicate callback: %v", err)
		}
		points, err = service.RecoveryPoints(ctx, principal, create.InstanceID, kind)
		if err != nil || len(points) != 0 {
			t.Fatalf("completed delete: %+v %v", points, err)
		}
	}
	if err := service.SetRecoveryPointLimits(ctx, create.InstanceID, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManageRecoveryPoint(ctx, principal, create.InstanceID, "snapshot", "create", ""); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("disabled quota: %v", err)
	}
}
