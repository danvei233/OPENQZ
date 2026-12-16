package hostcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostwire "openqz/host-protocol"
)

func TestMutationSurvivesDisconnectAndJoinsRetry(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	d := NewDispatcher(context.Background(), func(ctx context.Context, op hostwire.Operation) (json.RawMessage, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return json.RawMessage(`{"state":"Running"}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	defer d.Close()
	op := hostwire.Operation{Action: "power", InstanceID: 4, TaskID: 7, Params: json.RawMessage(`{"action":"start"}`)}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan hostwire.Outcome, 1)
	go func() { first <- d.Do(ctx, op) }()
	<-started
	cancel()
	if value := <-first; value.Error != context.Canceled.Error() {
		t.Fatalf("disconnected caller got %+v", value)
	}
	changed := op
	changed.Params = json.RawMessage(`{"action":"force_off"}`)
	if value := d.Do(context.Background(), changed); value.State != "failed" {
		t.Fatalf("conflicting task accepted: %+v", value)
	}
	retry := make(chan hostwire.Outcome, 1)
	joined := &observedContext{Context: context.Background(), waiting: make(chan struct{})}
	go func() { retry <- d.Do(joined, op) }()
	<-joined.waiting
	close(release)
	select {
	case value := <-retry:
		if !value.Valid() || value.State != "succeeded" || calls.Load() != 1 {
			t.Fatalf("retry: %+v, executions %d", value, calls.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("retry did not finish")
	}
}

type observedContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *observedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestDispatcherShutdownCancelsWorkAndPreservesRawErrors(t *testing.T) {
	started := make(chan struct{})
	d := NewDispatcher(context.Background(), func(ctx context.Context, op hostwire.Operation) (json.RawMessage, error) {
		if op.Action == "get" {
			return nil, errors.New("Hyper-V: VM 41 could not be found (0x80370102)")
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	query := d.Do(context.Background(), hostwire.Operation{Action: "get", InstanceID: 41})
	if query.Error != "Hyper-V: VM 41 could not be found (0x80370102)" {
		t.Fatalf("raw error changed: %+v", query)
	}
	done := make(chan hostwire.Outcome, 1)
	go func() {
		done <- d.Do(context.Background(), hostwire.Operation{Action: "power", InstanceID: 41, TaskID: 8})
	}()
	<-started
	d.Close()
	if value := <-done; value.Error != context.Canceled.Error() {
		t.Fatalf("shutdown: %+v", value)
	}
	if value := d.Do(context.Background(), hostwire.Operation{Action: "get", InstanceID: 41}); value.State != "failed" {
		t.Fatalf("closed dispatcher accepted query: %+v", value)
	}
}
