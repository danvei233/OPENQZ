package hostcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"openqz/domain"
	hostwire "openqz/host-protocol"
)

var ErrConflict = domain.ErrRequestConflict

type Task struct {
	ID         int64           `json:"id"`
	HostID     int64           `json:"hostId"`
	InstanceID int64           `json:"instanceId"`
	Action     string          `json:"action"`
	State      string          `json:"state"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	ActorID    string          `json:"actorId"`
	CreatedAt  time.Time       `json:"createdAt"`
	StartedAt  *time.Time      `json:"startedAt,omitempty"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
}

// QueuedTask keeps command parameters private because they may carry guest
// credentials. HTTP responses expose Task only.
type QueuedTask struct {
	Task
	Epoch     int64
	Key       string
	Digest    string
	Operation hostwire.Operation
}

type TaskRepository interface {
	Enqueue(context.Context, QueuedTask) (Task, error)
	Tasks(context.Context, int64, int64, int) ([]Task, error)
	Task(context.Context, int64, int64) (Task, error)
	TaskByKey(context.Context, int64, string) (Task, error)
	ReadyTasks(context.Context, []int64, int) ([]QueuedTask, error)
	StartTask(context.Context, int64, time.Time) error
	FinishTask(context.Context, int64, hostwire.Outcome, time.Time) error
}

func (h *Hub) Submit(ctx context.Context, id int64, actor, key string, op hostwire.Operation) (Task, error) {
	action, err := op.Validate()
	if err != nil {
		return Task{}, errors.Join(ErrInvalid, err)
	}
	if !action.Mutation || op.TaskID != 0 {
		return Task{}, errors.Join(ErrInvalid, errors.New("task submission requires a mutation without taskId"))
	}
	if _, err := hostwire.Decode(key, 32); err != nil {
		return Task{}, errors.Join(ErrInvalid, err)
	}
	host, err := h.service.repo.ActiveHost(ctx, id)
	if err != nil {
		return Task{}, err
	}
	raw, err := json.Marshal(op)
	if err != nil {
		return Task{}, err
	}
	digest := sha256.Sum256(raw)
	return h.tasks.Enqueue(ctx, QueuedTask{
		Task:  Task{HostID: id, InstanceID: op.InstanceID, Action: op.Action, State: "queued", ActorID: actor, CreatedAt: h.service.now()},
		Epoch: host.Epoch, Key: key, Digest: hex.EncodeToString(digest[:]), Operation: op,
	})
}

func (h *Hub) Tasks(ctx context.Context, hostID, before int64, limit int) ([]Task, error) {
	if _, err := h.service.repo.ActiveHost(ctx, hostID); err != nil {
		return nil, err
	}
	return h.tasks.Tasks(ctx, hostID, before, limit)
}

func (h *Hub) Task(ctx context.Context, hostID, id int64) (Task, error) {
	if _, err := h.service.repo.ActiveHost(ctx, hostID); err != nil {
		return Task{}, err
	}
	return h.tasks.Task(ctx, hostID, id)
}

// TaskByKey only reads an existing receipt. Never enqueue a mutation on a miss.
func (h *Hub) TaskByKey(ctx context.Context, hostID int64, key string) (Task, error) {
	if _, err := h.service.repo.ActiveHost(ctx, hostID); err != nil {
		return Task{}, err
	}
	return h.tasks.TaskByKey(ctx, hostID, key)
}

// Run restores unfinished tasks after a master restart. The same durable task ID
// is sent after reconnects so the host can replay its ledger or join execution.
func (h *Hub) Run(ctx context.Context, report func(error)) {
	var workers sync.WaitGroup
	defer workers.Wait()
	running := map[int64]bool{}
	finished := make(chan int64, 16)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	poll := func() {
		if len(running) >= 16 || ctx.Err() != nil {
			return
		}
		h.mu.Lock()
		online := make([]int64, 0, len(h.slots))
		for id, ss := range h.slots {
			if h.service.now().Sub(ss.at) < hostwire.OnlineWindow {
				online = append(online, id)
			}
		}
		h.mu.Unlock()
		if len(online) == 0 {
			return
		}
		ready, err := h.tasks.ReadyTasks(ctx, online, 64)
		if err != nil {
			if ctx.Err() == nil && report != nil {
				report(err)
			}
			return
		}
		for _, task := range ready {
			if running[task.ID] || len(running) >= 16 {
				continue
			}
			running[task.ID] = true
			workers.Add(1)
			go func() {
				defer workers.Done()
				if err := h.executeTask(ctx, task); err != nil && ctx.Err() == nil && report != nil {
					report(err)
				}
				finished <- task.ID
			}()
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-finished:
			delete(running, id)
		case <-ticker.C:
			poll()
		}
	}
}

func (h *Hub) executeTask(ctx context.Context, task QueuedTask) error {
	host, err := h.service.repo.ActiveHost(ctx, task.HostID)
	if err != nil || host.Epoch != task.Epoch {
		if err == nil {
			err = ErrAuth
		}
		return h.tasks.FinishTask(ctx, task.ID, hostwire.Outcome{State: "failed", Error: err.Error()}, h.service.now())
	}
	action, err := task.Operation.Validate()
	if err != nil {
		return h.tasks.FinishTask(ctx, task.ID, hostwire.Outcome{State: "failed", Error: err.Error()}, h.service.now())
	}
	if err := h.tasks.StartTask(ctx, task.ID, h.service.now()); err != nil {
		return err
	}
	task.Operation.TaskID = task.ID
	operationCtx, cancel := context.WithTimeout(ctx, action.Timeout+15*time.Second)
	defer cancel()
	value, err := h.call(operationCtx, task.HostID, task.Operation)
	if err != nil {
		// A broken connection can leave the host still executing. Polling retries
		// this ID without turning a transport failure into a provider outcome.
		return err
	}
	if value.State == "busy" {
		return nil
	}
	return h.tasks.FinishTask(ctx, task.ID, value, h.service.now())
}
