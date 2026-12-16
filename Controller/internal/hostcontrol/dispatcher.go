package hostcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"

	hostwire "openqz/host-protocol"
)

type Execute func(context.Context, hostwire.Operation) (json.RawMessage, error)

// Dispatcher keeps mutations alive across channel reconnects. Completed requests
// are replayed by the provider's durable task ledger.
type Dispatcher struct {
	life    context.Context
	cancel  context.CancelFunc
	execute Execute
	mu      sync.Mutex
	closed  bool
	running map[int64]*execution
	queries chan struct{}
	wg      sync.WaitGroup
}

type execution struct {
	digest [32]byte
	done   chan struct{}
	value  hostwire.Outcome
}

func NewDispatcher(ctx context.Context, execute Execute) *Dispatcher {
	life, cancel := context.WithCancel(ctx)
	return &Dispatcher{life: life, cancel: cancel, execute: execute, running: map[int64]*execution{}, queries: make(chan struct{}, 16)}
}

func (d *Dispatcher) Close() {
	d.mu.Lock()
	d.closed = true
	d.cancel()
	d.mu.Unlock()
	d.wg.Wait()
}

func failure(err error) hostwire.Outcome {
	return hostwire.Outcome{State: "failed", Error: err.Error()}
}

func (d *Dispatcher) Do(ctx context.Context, op hostwire.Operation) hostwire.Outcome {
	action, err := op.Validate()
	if err != nil {
		return failure(err)
	}
	if !action.Mutation {
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return failure(context.Canceled)
		}
		d.wg.Add(1)
		d.mu.Unlock()
		defer d.wg.Done()
		select {
		case d.queries <- struct{}{}:
			defer func() { <-d.queries }()
		default:
			return hostwire.Outcome{State: "busy", Error: "host query concurrency limit reached"}
		}
		query, cancel := context.WithTimeout(ctx, action.Timeout)
		defer cancel()
		stop := context.AfterFunc(d.life, cancel)
		defer stop()
		return d.run(query, op)
	}
	if op.TaskID <= 0 {
		return failure(errors.New("mutation requires a positive taskId"))
	}
	raw, _ := json.Marshal(op)
	digest := sha256.Sum256(raw)
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return failure(context.Canceled)
	}
	entry := d.running[op.TaskID]
	if entry != nil && entry.digest != digest {
		d.mu.Unlock()
		return failure(errors.New("task ID already has a different request"))
	}
	if entry == nil {
		if len(d.running) >= 16 {
			d.mu.Unlock()
			return hostwire.Outcome{State: "busy", Error: "host mutation concurrency limit reached"}
		}
		entry = &execution{digest: digest, done: make(chan struct{})}
		d.running[op.TaskID] = entry
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			run, cancel := context.WithTimeout(d.life, action.Timeout)
			defer cancel()
			entry.value = d.run(run, op)
			d.mu.Lock()
			delete(d.running, op.TaskID)
			close(entry.done)
			d.mu.Unlock()
		}()
	}
	d.mu.Unlock()
	select {
	case <-ctx.Done():
		return failure(ctx.Err())
	case <-entry.done:
		return entry.value
	}
}

func (d *Dispatcher) run(ctx context.Context, op hostwire.Operation) hostwire.Outcome {
	raw, err := d.execute(ctx, op)
	if err != nil {
		return failure(err)
	}
	if len(raw) > hostwire.MaxMessage-(16<<10) {
		return failure(errors.New("host operation result exceeds channel size limit"))
	}
	if !json.Valid(raw) {
		return failure(errors.New("host provider returned an invalid JSON result"))
	}
	value := hostwire.Outcome{State: "succeeded", Result: raw}
	encoded, err := json.Marshal(value)
	if err != nil {
		return failure(err)
	}
	if len(encoded) > hostwire.MaxMessage-(16<<10) {
		return failure(errors.New("host operation result exceeds channel size limit"))
	}
	return value
}
