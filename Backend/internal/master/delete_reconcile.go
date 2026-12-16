package master

import (
	"context"
	"errors"
	"time"
)

// Recover a delayed delete by reading its original task key, never by
// dispatching again. Keep the address and port reservations until success.
func (s *Service) reconcileManagedDeletes(ctx context.Context) error {
	client, ok := s.node.(interface {
		DeleteReceipt(context.Context, Instance, Task) (string, error)
	})
	if !ok {
		return nil
	}
	repo, ok := s.repo.(interface {
		PendingManagedDeletes(context.Context, time.Time, int) ([]Task, error)
		UpdateDeleteProgress(context.Context, string, string, time.Time) error
	})
	if !ok {
		return nil
	}
	now := s.Now().UTC()
	tasks, err := repo.PendingManagedDeletes(ctx, now.Add(-12*time.Second), 100)
	if err != nil {
		return err
	}
	var failures []error
	for _, task := range tasks {
		i, err := s.repo.Instance(ctx, task.InstanceID)
		if err != nil || i.NodeID != task.SourceNodeID || i.BusyTask != task.ID || i.State != "deleting" {
			continue
		}
		progress, err := client.DeleteReceipt(ctx, i, task)
		var rejected interface{ Rejected() bool }
		switch {
		case err == nil && progress == "":
			err = s.repo.Finish(ctx, task, "succeeded", task.PreviousState, "", now)
		case errors.As(err, &rejected) && rejected.Rejected():
			err = s.repo.Finish(ctx, task, "failed", task.PreviousState, nodeTaskDiagnostic("节点操作未完成", err), now)
		case err == nil:
			err = repo.UpdateDeleteProgress(ctx, task.ID, progress, now)
		default:
			err = repo.UpdateDeleteProgress(ctx, task.ID, "尚未取得原删除任务回执，正在核对，实例资源已保留", now)
		}
		if err != nil && !errors.Is(err, ErrConflict) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Failed cleanup can follow a successful deletion on the node. Only the
// authenticated state endpoint's explicit missing-VM evidence closes the task.
func (s *Service) confirmInstanceDeleted(ctx context.Context, task Task) bool {
	if task.Action != "delete" || (task.State != "pending" && task.State != "unknown") {
		return false
	}
	probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	instance, err := s.repo.Instance(probe, task.InstanceID)
	if err != nil || instance.BusyTask != task.ID || instance.NodeID != task.SourceNodeID {
		return false
	}
	node, err := s.repo.Node(probe, task.SourceNodeID)
	if err != nil {
		return false
	}
	_, err = s.node.Execute(probe, node, instance, Operation{Action: "state"})
	var evidence interface{ InstanceMissing() bool }
	return errors.As(err, &evidence) && evidence.InstanceMissing()
}
