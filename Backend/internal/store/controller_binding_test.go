package store

import (
	"context"
	"errors"
	"testing"

	"openqz/internal/master"
)

func TestControllerBindingPreservesLegacyIdentityAndRejectsStaleWrites(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/controller-binding.db"
	key := make([]byte, 32)
	store, err := Open("sqlite", path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, row := range []instanceRow{
		{ID: "101", Name: "first", NodeID: "9", State: "running"},
		{ID: "102", Name: "second", NodeID: "9", State: "running"},
	} {
		if err := store.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	first, err := store.Instance(ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BindInstanceController(ctx, first, 1, 11, "native-guid"); err != nil {
		t.Fatal(err)
	}
	if err := store.BindInstanceController(ctx, first, 2, 22, "replacement-guid"); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("stale binding returned %v", err)
	}
	second, err := store.Instance(ctx, "102")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BindInstanceController(ctx, second, 1, 11, "native-guid"); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("duplicate native identity returned %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open("sqlite", path, key)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Instance(ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if saved.NodeID != "9" || saved.Name != "first" || saved.State != "running" ||
		saved.ControllerHostID != 1 || saved.ControllerInstanceID != 11 || saved.ControllerVMID != "native-guid" {
		t.Fatalf("binding changed after reopening: %+v", saved)
	}
	if err := store.db.Model(&instanceRow{}).Where("id = ?", saved.ID).Update("busy_task", "99").Error; err != nil {
		t.Fatal(err)
	}
	if err := store.BindInstanceController(ctx, saved, 2, 22, "native-guid"); !errors.Is(err, master.ErrConflict) {
		t.Fatalf("binding raced with an active task: %v", err)
	}
}
