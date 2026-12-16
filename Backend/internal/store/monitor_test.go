package store

import (
	"context"
	"testing"
	"time"

	"openqz/internal/master"
)

func TestMonitorSamplesPersistAndPrune(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/monitor.db"
	repo, err := Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	value := 32.5
	for _, sample := range []master.MonitorSample{
		{InstanceID: "101", At: now.Add(-8 * 24 * time.Hour), CPU: &value},
		{InstanceID: "101", At: now, Memory: &value},
		{InstanceID: "102", At: now, CPU: &value},
	} {
		if err := repo.SaveMonitorSample(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = Open("sqlite", path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if err := repo.PruneMonitorSamples(ctx, now.Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := repo.MonitorSamples(ctx, "101", now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Memory == nil || *got[0].Memory != value || got[0].CPU != nil {
		t.Fatalf("unexpected samples: %+v", got)
	}
	other, err := repo.MonitorSamples(ctx, "102", now.Add(-7*24*time.Hour))
	if err != nil || len(other) != 1 {
		t.Fatalf("other instance samples: %+v, %v", other, err)
	}
}

func TestManagedInstancesResolveNodeAndExplicitBindings(t *testing.T) {
	repo, err := Open("sqlite", t.TempDir()+"/bindings.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	nodes := []nodeRow{{ID: "9", Name: "managed", OptionsJSON: `{"controllerHostId":77}`}, {ID: "10", Name: "legacy"}}
	for _, node := range nodes {
		if err := repo.db.Create(&node).Error; err != nil {
			t.Fatal(err)
		}
	}
	instances := []instanceRow{{ID: "101", Name: "node-binding", NodeID: "9"}, {ID: "102", Name: "explicit", NodeID: "10", ControllerHostID: 88, ControllerInstanceID: 5}, {ID: "103", Name: "legacy", NodeID: "10"}}
	for _, instance := range instances {
		if err := repo.db.Create(&instance).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ManagedInstances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ControllerHostID != 77 || got[0].ControllerInstanceID != 101 || got[1].ControllerHostID != 88 || got[1].ControllerInstanceID != 5 {
		t.Fatalf("unexpected managed instances: %+v", got)
	}
}
