package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	"openqz/controller/internal/panel"
)

func TestManagedWorkerStopsBeforeReturningRestart(t *testing.T) {
	for _, action := range []string{"restart", "parent gone", "service stop"} {
		t.Run(action, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
			defer stop()
			parent, restart := make(chan struct{}), make(chan struct{})
			closed := false
			err := runUpdateWorker(ctx, parent, restart, func(life context.Context) error {
				switch action {
				case "parent gone":
					close(parent)
				case "service stop":
					stop()
				case "restart":
					close(restart)
				}
				<-life.Done()
				closed = true
				return life.Err()
			})
			if !closed || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("worker was not gracefully stopped")
			}
			if action == "restart" && !errors.Is(err, errRestart) || action != "restart" && err != nil {
				t.Fatalf("unexpected worker result: %v", err)
			}
		})
	}
}

func TestManagedWorkerNeverRestartsAfterServiceCancellation(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	restart := make(chan struct{})
	err := runUpdateWorker(ctx, nil, restart, func(life context.Context) error {
		stop()
		close(restart)
		return life.Err()
	})
	if err != nil {
		t.Fatalf("cancelled service requested a restart: %v", err)
	}
}

func TestManagedWorkerPropagatesSetupFailure(t *testing.T) {
	failed := errors.New("failed to open controller database")
	err := runUpdateWorker(t.Context(), nil, nil, func(context.Context) error { return failed })
	if !errors.Is(err, failed) {
		t.Fatalf("worker swallowed setup failure: %v", err)
	}
}

func TestUpdateHealthRequiresPanelAndAssets(t *testing.T) {
	assets := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html><body>OpenQZ</body>")}}
	healthy := (&panel.Server{}).TrustedEngine(assets)
	if err := checkPanelHealth(t.Context(), healthy); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []http.Handler{
		(&panel.Server{}).TrustedEngine(fstest.MapFS{}),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/status" {
				http.Error(w, "service down", 503)
				return
			}
			healthy.ServeHTTP(w, r)
		}),
	} {
		if err := checkPanelHealth(t.Context(), broken); err == nil {
			t.Error("accepted a broken controller panel")
		}
	}
}
