package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"openqz/controller/internal/hostcontrol"
	"openqz/controller/internal/hostpipe"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/panel"
	"openqz/controller/internal/storage"
	hostwire "openqz/host-protocol"
	"openqz/update/updater"
)

var errRestart = errors.New("controller update restart")

func superviseController(ctx context.Context, service bool, log func(error)) (bool, error) {
	if service {
		closePipe, err := hostpipe.ForwardWorker(updater.WorkerPID, log)
		if err != nil {
			return true, err
		}
		defer closePipe()
	}
	return updater.SuperviseController(ctx, version)
}

// Always unwind the platform runner (VM ledger, guest listeners and panel)
// before telling the supervisor that it can replace this process.
func runUpdateWorker(ctx context.Context, parent, restart <-chan struct{}, run func(context.Context) error) error {
	life, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() {
		select {
		case <-parent:
			stop(nil)
		case <-restart:
			stop(errRestart)
		case <-life.Done():
		}
	}()
	err := run(life)
	if err != nil && !(life.Err() != nil && errors.Is(err, context.Canceled)) {
		return err
	}
	if ctx.Err() == nil && errors.Is(context.Cause(life), errRestart) {
		return errRestart
	}
	return nil
}

func startControllerUpdates(ctx context.Context, id hostcontrol.Identity, store *storage.Store, restart chan<- struct{}, log func(error)) *updater.Manager {
	repo, err := id.UpdateSettings(store.DB())
	if err != nil {
		log(err)
		return nil
	}
	m, err := updater.NewController(version, repo)
	if err != nil {
		log(err)
		return nil
	}
	if updater.IsWorker() {
		m.Start(ctx)
		go func() {
			select {
			case <-ctx.Done():
			case <-m.Restart():
				close(restart)
			}
		}()
	}
	return m
}

// The first sample is requested only after the master accepts the binding.
// Probe the actual panel bridge then, so a disconnected candidate rolls back.
func managedCollector(s *hyperv.Service, m *updater.Manager, handler http.Handler, log func(error)) hostcontrol.Collect {
	var ready sync.Once
	return func(ctx context.Context) hostwire.Sample {
		ready.Do(func() {
			if m != nil && m.AwaitingHealth() {
				if err := checkPanelHealth(ctx, handler); err != nil {
					log(err)
					return
				}
				m.Ready()
			}
		})
		return collectHyperV(ctx, s)
	}
}

func checkPanelHealth(ctx context.Context, handler http.Handler) error {
	for _, path := range []string{"/", "/api/v1/status"} {
		req, err := json.Marshal(panel.Request{Method: http.MethodGet, Path: path})
		if err != nil {
			return err
		}
		raw, err := panel.Serve(ctx, handler, req)
		if err != nil {
			return err
		}
		var res panel.Response
		if json.Unmarshal(raw, &res) != nil || res.Status != http.StatusOK || len(res.Body) == 0 ||
			path == "/api/v1/status" && !json.Valid(res.Body) {
			return fmt.Errorf("控制器面板健康检查失败：%s", path)
		}
	}
	return ctx.Err()
}
