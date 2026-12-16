package hyperv

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestInterruptedTaskRecoveryReleasesVMAndPreventsReplay(t *testing.T) {
	_, ledger := fixture(t)
	ctx := context.Background()
	request := Request{Action: "power", InstanceID: 100, TaskID: 23, Params: marshal(map[string]string{"action": "start"})}
	// Model a process exit after the write-ahead task and VM lock were committed.
	first := request
	if _, err := ledger.mutate(ctx, first, func() (any, error) { return map[string]bool{"ok": true}, nil }); err != nil {
		t.Fatal(err)
	}
	if err := ledger.db.Model(&task{}).Where("host_id = ? AND id = ?", ledger.hostID, first.TaskID).
		Updates(map[string]any{"result": "", "finished_at": nil}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ledger.db.Create(&operationLock{ledger.hostID, first.InstanceID, first.TaskID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := ledger.status(ctx, first.TaskID)
	if err != nil || state.State != "failed" || state.FinishedAt == nil {
		t.Fatalf("interrupted status: %+v, %v", state, err)
	}
	executions := 0
	apply := func() (any, error) {
		executions++
		return map[string]any{"at": time.Now()}, nil
	}
	if _, err := ledger.mutate(ctx, first, apply); err == nil || !strings.Contains(err.Error(), "process stopped") || executions != 0 {
		t.Fatalf("interrupted task repeated: %v, executions %d", err, executions)
	}
	request.TaskID++
	if _, err := ledger.mutate(ctx, request, apply); err != nil || executions != 1 {
		t.Fatalf("new task remained locked: %v, executions %d", err, executions)
	}
}
