package master_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"openqz/internal/master"
	"openqz/internal/store"
)

func TestQueuedPowerActionsWaitForObservedState(t *testing.T) {
	for _, kind := range []string{"kvm", "hyperv"} {
		for _, tc := range []struct{ action, before, observed, final string }{
			{"start", "stopped", "running", "running"},
			{"stop", "running", "stopped", "stopped"},
			{"poweroff", "running", "stopped", "stopped"},
			{"lock", "running", "stopped", "locked"},
			{"unlock", "stopped", "running", "running"},
		} {
			t.Run(kind+"/"+tc.action, func(t *testing.T) {
				ctx := context.Background()
				db, service, client, instance := powerFixture(t, kind)
				admin := master.Principal{Kind: "admin"}
				if tc.action == "unlock" {
					now := time.Now().UTC()
					seed := master.Task{ID: "9000", InstanceID: instance.ID, Action: "lock", State: "pending", PreviousState: "running", SourceNodeID: instance.NodeID, CreatedAt: now, UpdatedAt: now}
					if err := db.Begin(ctx, instance, seed, false, admin); err != nil {
						t.Fatal(err)
					}
					if err := db.Finish(ctx, seed, "succeeded", "locked", "", now); err != nil {
						t.Fatal(err)
					}
				}
				client.queued, client.state = true, tc.before
				task, err := service.Act(ctx, admin, instance.ID, master.Operation{Action: tc.action})
				if err != nil || task.State != "pending" {
					t.Fatalf("power request = %+v, %v", task, err)
				}
				if err := service.ReconcileShutdowns(ctx); err != nil {
					t.Fatal(err)
				}
				current, err := service.Refresh(ctx, admin, instance.ID)
				if err != nil || current.BusyTask != task.ID || client.reads != 2 {
					t.Fatalf("unobserved transition = %+v, %v, reads = %d", current, err, client.reads)
				}
				if _, err := service.Act(ctx, admin, instance.ID, master.Operation{Action: "start"}); !errors.Is(err, master.ErrConflict) || client.writes != 1 {
					t.Fatalf("overlapping power request = %v, writes = %d", err, client.writes)
				}
				client.state = tc.observed
				if err := service.ReconcileShutdowns(ctx); err != nil {
					t.Fatal(err)
				}
				current, err = db.Instance(ctx, instance.ID)
				finished, taskErr := db.Task(ctx, task.ID)
				if err != nil || taskErr != nil || current.BusyTask != "" || current.State != tc.final || finished.State != "succeeded" || client.writes != 1 {
					t.Fatalf("observed transition = %+v, task = %+v, errors = %v/%v, writes = %d", current, finished, err, taskErr, client.writes)
				}
			})
		}
	}
}

func TestPendingPowerTimeoutReleasesLockWithoutClaimingSuccess(t *testing.T) {
	for _, kind := range []string{"kvm", "hyperv"} {
		for _, action := range []string{"start", "stop", "poweroff", "lock", "unlock"} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				ctx := context.Background()
				db, service, client, instance := powerFixture(t, kind)
				now := time.Now().UTC().Add(-2 * time.Minute)
				task := master.Task{ID: "9001", InstanceID: instance.ID, Action: action, State: "pending", PreviousState: "running", SourceNodeID: instance.NodeID, CreatedAt: now, UpdatedAt: now}
				if err := db.Begin(ctx, instance, task, false, master.Principal{Kind: "admin"}); err != nil {
					t.Fatal(err)
				}
				client.state = "unsupported"
				if err := service.ReconcileShutdowns(ctx); err != nil {
					t.Fatal(err)
				}
				current, err := db.Instance(ctx, instance.ID)
				finished, taskErr := db.Task(ctx, task.ID)
				if err != nil || taskErr != nil || current.BusyTask != "" || current.State != "running" || finished.State != "failed" || client.writes != 0 {
					t.Fatalf("expired transition = %+v, task = %+v, errors = %v/%v, writes = %d", current, finished, err, taskErr, client.writes)
				}
			})
		}
	}
}

func TestExpiryObservesQueuedShutdownBeforeCompleting(t *testing.T) {
	for _, kind := range []string{"kvm", "hyperv"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			_, service, client, instance := powerFixture(t, kind)
			admin := master.Principal{Kind: "admin"}
			expiresAt := time.Now().UTC().Add(time.Hour)
			if err := service.SetInstanceExpiry(ctx, admin, instance.ID, &expiresAt); err != nil {
				t.Fatal(err)
			}
			service.Now = func() time.Time { return expiresAt.Add(time.Minute) }
			if err := service.SaveExpirySettings(ctx, master.ExpirySettings{Enabled: true, Action: "shutdown", GracePeriodHours: 72}); err != nil {
				t.Fatal(err)
			}
			client.queued = true
			if err := service.ProcessExpiry(ctx); err != nil {
				t.Fatal(err)
			}
			current, err := service.Get(ctx, admin, instance.ID)
			if err != nil || current.ExpiryStatus != "applying" || client.writes != 1 {
				t.Fatalf("queued expiry = %+v, %v, writes = %d", current, err, client.writes)
			}
			client.state = "stopped"
			if err := service.ProcessExpiry(ctx); err != nil {
				t.Fatal(err)
			}
			current, err = service.Get(ctx, admin, instance.ID)
			if err != nil || current.ExpiryStatus != "applied" || current.State != "suspended" || client.writes != 1 {
				t.Fatalf("observed expiry = %+v, %v, writes = %d", current, err, client.writes)
			}
		})
	}
}

type uncertainPowerNode struct {
	state  string
	reads  int
	writes int
	queued bool
}

func (n *uncertainPowerNode) Execute(_ context.Context, _ master.Node, _ master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "create":
		return master.NodeResult{Pending: true}, nil
	case "state":
		n.reads++
		return master.NodeResult{State: n.state}, nil
	default:
		n.writes++
		if n.queued {
			return master.NodeResult{Pending: true}, nil
		}
		return master.NodeResult{}, context.DeadlineExceeded
	}
}

func powerFixture(t *testing.T, kind string) (*store.Store, *master.Service, *uncertainPowerNode, master.Instance) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/power.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	client := &uncertainPowerNode{state: "running"}
	service := master.New(db, client)
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: kind, URL: "http://127.0.0.1:1234", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Create(ctx, master.Instance{Name: "vm-one", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	instance, err := db.Instance(ctx, job.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	return db, service, client, instance
}

func TestPowerTransportFailureReleasesInstance(t *testing.T) {
	for _, kind := range []string{"kvm", "hyperv"} {
		for _, action := range []string{"start", "stop", "poweroff", "restart", "lock", "unlock"} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				ctx := context.Background()
				db, service, client, instance := powerFixture(t, kind)
				admin := master.Principal{Kind: "admin"}
				if action == "unlock" {
					now := time.Now().UTC()
					seed := master.Task{ID: "9000", InstanceID: instance.ID, Action: "lock", State: "pending", PreviousState: "running", SourceNodeID: instance.NodeID, CreatedAt: now, UpdatedAt: now}
					if err := db.Begin(ctx, instance, seed, false, admin); err != nil {
						t.Fatal(err)
					}
					if err := db.Finish(ctx, seed, "succeeded", "locked", "", now); err != nil {
						t.Fatal(err)
					}
				}
				job, err := service.Act(ctx, admin, instance.ID, master.Operation{Action: action})
				if err != nil || job.State != "failed" {
					t.Fatalf("power task = %+v, %v", job, err)
				}
				current, err := db.Instance(ctx, instance.ID)
				if err != nil || current.BusyTask != "" || client.writes != 1 {
					t.Fatalf("instance = %+v, error = %v, writes = %d", current, err, client.writes)
				}
				if _, err = service.Refresh(ctx, master.Principal{Kind: "instance", ID: "other-host"}, instance.ID); err == nil || client.reads != 0 {
					t.Fatalf("unrelated access = %v, reads = %d", err, client.reads)
				}
			})
		}
	}
}

func TestHistoricalUnknownPowerAutomaticallyReleasesLock(t *testing.T) {
	for _, kind := range []string{"kvm", "hyperv"} {
		for _, action := range []string{"start", "stop", "poweroff", "restart", "lock", "unlock"} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				ctx := context.Background()
				db, service, client, instance := powerFixture(t, kind)
				now := time.Now().UTC().Add(-2 * time.Minute)
				task := master.Task{ID: "9001", InstanceID: instance.ID, Action: action, State: "pending", PreviousState: "running", SourceNodeID: instance.NodeID, CreatedAt: now, UpdatedAt: now}
				admin := master.Principal{Kind: "admin"}
				if err := db.Begin(ctx, instance, task, false, admin); err != nil {
					t.Fatal(err)
				}
				if err := db.Unknown(ctx, task.ID, "old timeout", now); err != nil {
					t.Fatal(err)
				}
				if err := service.ReconcileShutdowns(ctx); err != nil {
					t.Fatal(err)
				}
				current, err := db.Instance(ctx, instance.ID)
				job, taskErr := db.Task(ctx, task.ID)
				expected := "failed"
				if action == "start" || action == "unlock" {
					expected = "succeeded"
				}
				if err != nil || taskErr != nil || current.BusyTask != "" || current.State != "running" || job.State != expected || client.writes != 0 {
					t.Fatalf("instance = %+v, task = %+v, errors = %v/%v, writes = %d", current, job, err, taskErr, client.writes)
				}
				next, err := service.Act(ctx, admin, instance.ID, master.Operation{Action: "restart"})
				if err != nil || next.State != "failed" || client.writes != 1 {
					t.Fatalf("next operation = %+v, %v, writes = %d", next, err, client.writes)
				}
			})
		}
	}
}

func TestKVMQueuedShutdownWaitsForNodeToActuallyStop(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open("sqlite", t.TempDir()+"/power.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &uncertainPowerNode{state: "running", queued: true}
	service := master.New(db, client)
	node, err := service.AddNode(ctx, master.Node{Name: "node", Type: "kvm", URL: "http://127.0.0.1:1234", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Create(ctx, master.Instance{Name: "vm-one", NodeID: node.ID, OS: "ubuntu", OSType: "ubuntu", CPU: 2, MemoryMB: 1024, DiskGB: 20}, "sample-password", "panel-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Callback(ctx, job.ID, "create", true); err != nil {
		t.Fatal(err)
	}
	admin := master.Principal{Kind: "admin"}
	shutdown, err := service.Act(ctx, admin, job.InstanceID, master.Operation{Action: "stop"})
	if err != nil || shutdown.State != "pending" {
		t.Fatalf("expected pending shutdown: %+v, %v", shutdown, err)
	}
	if _, err := service.Refresh(ctx, admin, job.InstanceID); err != nil || client.reads != 1 {
		t.Fatalf("expected one real observation: reads = %d, error = %v", client.reads, err)
	}
	client.state = "stopped"
	if err := service.ReconcileShutdowns(ctx); err != nil {
		t.Fatal(err)
	}
	instance, err := db.Instance(ctx, job.InstanceID)
	current, err2 := db.Task(ctx, shutdown.ID)
	if err != nil || err2 != nil || current.State != "succeeded" || instance.State != "stopped" || client.writes != 1 {
		t.Fatalf("instance = %+v, task = %+v; errors = %v/%v, writes = %d", instance, current, err, err2, client.writes)
	}
}
