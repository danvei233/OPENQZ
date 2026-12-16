package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"openqz/controller/internal/bundle"
	"openqz/controller/internal/guestservice"
	"openqz/controller/internal/media"
	"openqz/controller/internal/pluginprocess"
	"openqz/controller/internal/runtime"
	"openqz/controller/internal/storage"
)

// Open wires the runtime to the plugin sandbox and the shared core database.
// After shutdown, close the manager before closing the database.
func Open(root string) (*runtime.Manager, *storage.Store, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	for _, dir := range []string{"data/db/core", "plugin", "data/cache", "data/log"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			return nil, nil, err
		}
	}
	contracts, err := bundle.LoadContracts(filepath.Join(root, "Interface"))
	if err != nil {
		return nil, nil, err
	}
	store, err := storage.Open(filepath.Join(root, "data/db/core/main.sqlite"))
	if err != nil {
		return nil, nil, err
	}
	journal, err := runtime.OpenLog(filepath.Join(root, "data/log"))
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	manager := runtime.New(root, contracts, store, pluginprocess.Launcher{}, journal, media.Logos(filepath.Join(root, "data/cache/logos")))
	if err := manager.Scan(); err != nil {
		manager.Close()
		store.Close()
		return nil, nil, err
	}
	return manager, store, nil
}

// StartGuestService adds the native guest listener to a live runtime. The
// service owner cancels ctx and waits on done before closing the runtime.
func StartGuestService(ctx context.Context, manager *runtime.Manager, path string) (<-chan error, error) {
	if manager == nil || path == "" {
		return nil, errors.New("runtime and guest service configuration are required")
	}
	cfg, err := guestservice.LoadConfig(path)
	if err != nil {
		return nil, err
	}
	guests, err := guestservice.New(cfg)
	if err != nil {
		return nil, err
	}
	listener, err := guests.Listen(cfg.ControlPort)
	if err != nil {
		return nil, err
	}
	detach, err := manager.AttachGuestService(guests)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		err := guests.Serve(ctx, listener)
		detach()
		done <- err
	}()
	return done, nil
}
