package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
	"openqz/internal/lightboat"
	"openqz/internal/managednode"
	"openqz/internal/master"
)

// Keep the real durable host queue, replacing only the live VM observation.
type resizeHub struct {
	*hostcontrol.Hub
	view string
}

func (h *resizeHub) Query(_ context.Context, host int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if host != 1 || op.InstanceID != 2057 || op.Action != "get" {
		return hostwire.Outcome{}, errors.New("unexpected probe")
	}
	return hostwire.Outcome{State: "succeeded", Result: json.RawMessage(h.view)}, nil
}

func TestManagedBillingDelayedReceipts(t *testing.T) {
	ctx := t.Context()
	repo, err := Open("sqlite", t.TempDir()+"/billing.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	hosts, err := repo.HostControl()
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := hostcontrol.New(hosts, make([]byte, 32), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	hub := &resizeHub{Hub: hostcontrol.NewHub(enrollment, hosts)}
	now := time.Now().UTC()
	restart := func() *master.Service {
		s := master.New(repo, &managednode.Client{Hub: hub})
		s.Now = func() time.Time { return now }
		return s
	}
	svc := restart()
	node, err := svc.AddNode(ctx, master.Node{Name: "node", Type: "hyperv", URL: "http://127.0.0.1:1234", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	vm := instanceRow{ID: "2057", Name: "async", CPU: 2, MemoryMB: 2048, DiskGB: 20, NodeID: node.ID,
		State: "stopped", ControllerHostID: 1, ControllerInstanceID: 2057, NetworkJSON: `{"bandwidth":8}`}
	if err := repo.db.Create(&managedHost{ID: 1, Epoch: 1, Name: "host"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Create(&vm).Error; err != nil {
		t.Fatal(err)
	}
	billing, err := lightboat.New(ctx, svc, repo, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	instance := func() master.Instance {
		t.Helper()
		i, err := repo.Instance(ctx, vm.ID)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	submit := func(action string, fields url.Values) string {
		t.Helper()
		fields.Set("host_id", vm.ID)
		response, err := billing.Execute(ctx, action, fields)
		if err != nil {
			t.Fatal(err)
		}
		id := instance().BusyTask
		if id == "" {
			t.Fatalf("%s completed without a receipt: %v", action, response)
		}
		body, _ := json.Marshal(response)
		if !strings.Contains(string(body), `"task_id":`+id) || !strings.Contains(string(body), `"state":"pending"`) {
			t.Fatalf("missing acceptance receipt: %s", body)
		}
		return id
	}
	tick := func() {
		t.Helper()
		now = now.Add(time.Minute)
		if err := restart().ReconcileManagedProvisions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	queued := func(action string) hostcontrol.QueuedTask {
		t.Helper()
		tasks, err := hosts.ReadyTasks(ctx, []int64{1}, 10)
		if err != nil || len(tasks) != 1 || tasks[0].Action != action {
			t.Fatalf("expected %s, got %+v: %v", action, tasks, err)
		}
		return tasks[0]
	}
	finish := func(id int64, reason string) {
		t.Helper()
		out := hostwire.Outcome{State: "succeeded", Result: json.RawMessage("true")}
		if reason != "" {
			out = hostwire.Outcome{State: "failed", Error: reason}
		}
		if err := hosts.FinishTask(ctx, id, out, now); err != nil {
			t.Fatal(err)
		}
		tick()
	}
	check := func(id, want string) master.Task {
		t.Helper()
		job, err := repo.Task(ctx, id)
		if err != nil || job.State != want {
			t.Fatalf("task %s: got %q, %q: %v", id, job.State, job.Message, err)
		}
		return job
	}
	hub.view = `{"state":"Running"}`
	for _, p := range []recoveryPointRow{
		{ID: "1100", InstanceID: vm.ID, Name: "ready", Kind: "snapshot", State: "ready", SourceNodeID: node.ID},
		{ID: "1101", InstanceID: vm.ID, Name: "invalid", Kind: "backup", State: "failed", SourceNodeID: node.ID},
	} {
		if err := repo.db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, e := billing.Execute(ctx, "snapshot_restore", url.Values{"host_id": {vm.ID}, "id": {"1100"}}); e == nil || !strings.Contains(e.Error(), "关机") || instance().BusyTask != "" {
		t.Errorf("restore accepted while running: %v", e)
		return
	}
	if _, e := billing.Execute(ctx, "backups_restore", url.Values{"host_id": {vm.ID}, "id": {"1101"}}); e == nil {
		t.Fatal("restored failed backup")
	}
	if _, e := billing.Execute(ctx, "backups_del", url.Values{"host_id": {vm.ID}, "id": {"1101"}}); e != nil {
		t.Fatal(e)
	}
	if _, e := repo.RecoveryPoint(ctx, vm.ID, "backup", "1101"); !errors.Is(e, master.ErrNotFound) || instance().BusyTask != "" {
		t.Fatalf("failed backup remains: %v", e)
	}
	if _, err := billing.Execute(ctx, "elastic_update", url.Values{"host_id": {vm.ID}, "cpu": {"4"}}); err == nil || !strings.Contains(err.Error(), "关机") || instance().BusyTask != "" {
		t.Fatalf("live CPU change was not rejected before admission: %v", err)
	}
	hub.view = `{"state":"Off","disks":[{"id":17,"role":"data","size":21474836480}],"nics":[{"id":9,"role":"public","egress":8000000}]}`
	restore := submit("snapshot_restore", url.Values{"id": {"1100"}})
	tick()
	snapshot := queued("snapshot.restore")
	finish(snapshot.ID, "宿主机拒绝恢复")
	check(restore, "failed")
	if point, e := repo.RecoveryPoint(ctx, vm.ID, "snapshot", "1100"); e != nil || point.State != "ready" {
		t.Fatal("failed restore lost snapshot")
	}
	id := submit("elastic_update", url.Values{"request_id": {"resize-1"}, "cpu": {"4"}, "memory": {"8"}, "hard_disks": {"30"}, "bandwidth": {"0"}})
	query := func(id string) map[string]any {
		t.Helper()
		v, e := billing.Execute(ctx, "task_info", url.Values{"task_id": {id}, "host_id": {vm.ID}})
		if e != nil {
			t.Fatal(e)
		}
		return v.(map[string]any)
	}
	if q := query(id); q["state"] != "pending" || q["finished_at"] != nil {
		t.Fatal(q)
	}
	if _, err := billing.Execute(ctx, "task_info", url.Values{"task_id": {id}, "host_id": {"9999"}}); err == nil {
		t.Fatal("mismatched host")
	}
	if _, err := billing.Execute(ctx, "elastic_update", url.Values{"host_id": {vm.ID}, "cpu": {"4"}}); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	tick()
	disk := queued("disk.edit")
	if q := query(id); q["state"] != "running" || q["started_at"] == nil {
		t.Fatal(q)
	}
	tick()
	if queued("disk.edit").ID != disk.ID {
		t.Fatal("disk mutation replayed")
	}
	finish(disk.ID, "")
	cpu := queued("update")
	var params map[string]int64
	if err := json.Unmarshal(cpu.Operation.Params, &params); err != nil || params["cpu"] != 4 || params["memoryBytes"] != 8<<30 {
		t.Fatalf("lost resize: %v %v", params, err)
	}
	finish(cpu.ID, "")
	bw := queued("network.enabled")
	if !strings.Contains(string(bw.Operation.Params), `"egressBitsSec":0`) {
		t.Fatal("lost explicit bandwidth reset")
	}
	if i := instance(); i.CPU != 2 || i.DiskGB != 20 || i.BusyTask != id {
		t.Fatalf("committed before all receipts: %+v", i)
	}
	hub.view = `{"state":"Off","cpu":4,"memory":8589934592,"disks":[{"role":"data","id":17,"size":32212254720}],"nics":[{"id":9,"role":"public","egress":0}]}`
	finish(bw.ID, "")
	check(id, "succeeded")
	if i := instance(); i.CPU != 4 || i.MemoryMB != 8192 || i.DiskGB != 30 || i.Network["bandwidth"] != float64(0) || i.BusyTask != "" || i.State != "stopped" {
		t.Fatalf("not applied: %+v", i)
	}
	successID := id
	id = submit("elastic_update", url.Values{"cpu": {"2"}})
	tick()
	finish(queued("update").ID, "资源不足")
	if !strings.Contains(check(id, "failed").Message, "资源不足") || instance().CPU != 4 || instance().BusyTask != "" {
		t.Fatal("rejected resize was committed or left busy")
	}
	if q := query(id); q["state"] != "failed" || !strings.Contains(q["failure_reason"].(string), "资源不足") {
		t.Fatal(q)
	}
	id = submit("elastic_update", url.Values{"cpu": {"3"}, "bandwidth": {"9"}})
	tick()
	finish(queued("update").ID, "")
	hub.view = `{"state":"Off","cpu":3,"memory":8589934592,"nics":[{"id":9,"role":"public","egress":0}]}`
	finish(queued("network.enabled").ID, "带宽调配被拒绝")
	partial := query(id)
	cfg := partial["actual_config"].(map[string]any)
	if partial["state"] != "failed" || cfg["source"] != "controller" || cfg["cpu"] != float64(3) || cfg["bandwidth"] != float64(0) {
		t.Fatalf("partial update was misreported: %v", partial)
	}
	id = submit("delete", url.Values{"request_id": {"delete-denied"}})
	finish(queued("instance.delete").ID, "拒绝销毁")
	if q := query(id); q["state"] != "failed" || q["result"].(map[string]any)["deleted"] != false || instance().BusyTask != "" {
		t.Fatalf("failed deletion: %v", q)
	}
	id = submit("delete", url.Values{"request_id": {"delete-2057"}})
	deletion := queued("instance.delete")
	tick()
	check(id, "pending")
	finish(deletion.ID, "")
	check(id, "succeeded")
	if _, err := repo.Instance(ctx, vm.ID); !errors.Is(err, master.ErrNotFound) {
		t.Fatalf("delete receipt not applied: %v", err)
	}
	q := query(id)
	if q["state"] != "succeeded" || q["actual_config"] != nil || q["result"].(map[string]any)["deleted"] != true {
		t.Fatalf("missing tombstone: %v", q)
	}
	replay, e := billing.Execute(ctx, "delete", url.Values{"host_id": {vm.ID}, "request_id": {"delete-2057"}})
	if e != nil || replay.(map[string]any)["task_id"] != q["task_id"] {
		t.Fatalf("delete retry: %v %v", replay, e)
	}
	q = query(successID)
	b, _ := json.Marshal(q)
	if q["state"] != "succeeded" || q["started_at"] == nil || q["finished_at"] == nil || !strings.Contains(string(b), `"cpu":4`) || !strings.Contains(string(b), `"memory_mb":8192`) {
		t.Fatalf("historical resize changed: %s", b)
	}
	var n int64
	if err := repo.db.Model(&hostTask{}).Count(&n).Error; err != nil || n != 9 {
		t.Fatalf("unexpected host task count %d: %v", n, err)
	}
}
