package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"openqz/domain"
	"openqz/internal/hostcontrol"
	"openqz/internal/managednode"
	"openqz/internal/master"
)

func TestManagedDeleteRecoversOriginalReceiptWithoutReplay(t *testing.T) {
	ctx := context.Background()
	repo, err := Open("sqlite", t.TempDir()+"/receipts.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	hostRepo, err := repo.HostControl()
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := hostcontrol.New(hostRepo, make([]byte, 32), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	client := &managednode.Client{Hub: hostcontrol.NewHub(enrollment, hostRepo)}
	svc := master.New(repo, client)
	now := time.Now().UTC().Add(-time.Hour)
	svc.Now = func() time.Time { return now }
	vm := instanceRow{ID: "2057", Name: "imported", NodeID: "1396", State: "running", ControllerHostID: 1, ControllerInstanceID: 2057, ControllerVMID: "vm-ref", NetworkJSON: `{"_qz_hyperv_origin":"vm-ref"}`}
	for _, row := range []any{
		&managedHost{ID: 1, Epoch: 1, Name: "host"},
		&vm,
		&networkRuleRow{ID: "100", InstanceID: vm.ID, NodeID: vm.NodeID, State: "ready", Kind: "port", ClaimKey: "held", RuleJSON: `{"kind":"port","sourcePort":"20000"}`},
		&networkRuleClaimRow{ClaimKey: "held", RuleID: "100"},
	} {
		if err := repo.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkCount := func(row any, want int64) {
		t.Helper()
		var n int64
		if err := repo.db.Model(row).Count(&n).Error; err != nil || n != want {
			t.Fatalf("%T count=%d, want=%d: %v", row, n, want, err)
		}
	}
	reconcile := func() {
		t.Helper()
		now = now.Add(time.Minute)
		if err := svc.ReconcileManagedProvisions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"11889", "11890"} {
		i, err := repo.Instance(ctx, vm.ID)
		if err != nil || i.State != "running" || i.BusyTask != "" {
			t.Fatalf("expected available instance: %v %v", i.State, err)
		}
		task := master.Task{ID: id, CallbackKey: "key-" + id, Action: "delete", InstanceID: vm.ID, SourceNodeID: vm.NodeID, State: "pending", PreviousState: i.State, CreatedAt: now, UpdatedAt: now}
		if err := repo.Begin(ctx, i, task, false, master.Principal{Kind: "admin"}); err != nil {
			t.Fatal(err)
		}
		if err := repo.Unknown(ctx, id, "timeout", now); err != nil {
			t.Fatal(err)
		}
		if id == "11889" {
			reconcile()
			checkCount(&hostTask{}, 0)
		}
		key := sha256.Sum256([]byte("mmui/1/2057/instance.delete/" + task.CallbackKey))
		receipt := hostTask{HostID: 1, Epoch: 1, InstanceID: 2057, Key: base64.RawURLEncoding.EncodeToString(key[:]), State: "running", Action: "instance.delete"}
		if err := repo.db.Create(&receipt).Error; err != nil {
			t.Fatal(err)
		}
		reconcile()
		pre, err := repo.Task(ctx, id)
		if err != nil || !strings.Contains(pre.Message, "处理中") {
			t.Fatalf("missing pending status: %v %v", pre.Message, err)
		}
		checkCount(&networkRuleRow{}, 1)
		checkCount(&networkRuleClaimRow{}, 1)
		want := "succeeded"
		if id == "11889" {
			want = "failed"
		}
		if err := repo.db.Model(&receipt).Updates(map[string]any{"state": want, "failure": domain.ErrNotFound.Error(), "finished_at": now}).Error; err != nil {
			t.Fatal(err)
		}
		reconcile()
		reconcile()
		actual, err := repo.Task(ctx, id)
		if err != nil || actual.State != want {
			t.Fatalf("receipt %s: %s %v", id, actual.State, err)
		}
		if want == "failed" {
			if !strings.Contains(actual.Message, "磁盘归属") {
				t.Fatal(actual.Message)
			}
			checkCount(&networkRuleRow{}, 1)
			checkCount(&networkRuleClaimRow{}, 1)
		}
	}
	checkCount(&hostTask{}, 2)
	checkCount(&networkRuleRow{}, 0)
	checkCount(&networkRuleClaimRow{}, 0)
	if _, err = repo.Instance(ctx, vm.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatal(err)
	}
}
