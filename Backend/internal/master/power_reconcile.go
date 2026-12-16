package master

import (
	"context"
	"errors"
	"time"
)

type pendingPowerRepository interface {
	PendingShutdowns(context.Context, int) ([]Instance, error)
}

type unknownOperationRepository interface {
	ExpireUnknownOperations(context.Context, time.Time, int) error
}

// ReconcileShutdowns runs in the background and closes expired synchronous
// requests as well as observing power transitions. It never resends a command.
func (s *Service) ReconcileShutdowns(ctx context.Context) error {
	var failures []error
	if repository, ok := s.repo.(unknownOperationRepository); ok {
		if err := repository.ExpireUnknownOperations(ctx, s.Now().UTC(), 20); err != nil {
			failures = append(failures, err)
		}
	}
	repo, ok := s.repo.(pendingPowerRepository)
	if !ok {
		return errors.Join(failures...)
	}
	instances, err := repo.PendingShutdowns(ctx, 20)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, instance := range instances {
		if ctx.Err() != nil {
			break
		}
		if _, err := s.refreshNodePower(ctx, instance); err != nil && !errors.Is(err, ErrConflict) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func isPowerAction(action string) bool {
	switch action {
	case "start", "stop", "poweroff", "restart", "lock", "unlock":
		return true
	}
	return false
}

// Observe pending power operations without resending them.
func (s *Service) refreshNodePower(ctx context.Context, i Instance) (Instance, error) {
	task, err := s.repo.Task(ctx, i.BusyTask)
	if err != nil || task.InstanceID != i.ID || task.SourceNodeID != i.NodeID || !isPowerAction(task.Action) {
		return i, nil
	}
	node, err := s.repo.Node(ctx, i.NodeID)
	if err != nil {
		return i, nil
	}
	if task.State != "pending" && task.State != "unknown" {
		return i, nil
	}
	expired := s.Now().Sub(task.CreatedAt) >= 90*time.Second
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, probeErr := s.node.Execute(probe, node, i, Operation{Action: "state"})
	status, message := "failed", "电源请求超时，已释放操作锁"
	state := task.PreviousState
	if probeErr != nil || result.Pending || (result.State != "running" && result.State != "stopped") {
		if !expired {
			return i, nil
		}
		message = nodeTaskDiagnostic("读取电源状态超时，已释放操作锁", probeErr)
	} else {
		state = result.State
		expected := ""
		switch task.Action {
		case "start", "unlock":
			expected = "running"
		case "stop", "poweroff", "lock":
			expected = "stopped"
		}
		if state == expected {
			status, message = "succeeded", "已通过节点状态确认"
			if task.Action == "lock" {
				state = "locked"
			}
		} else if !expired {
			return i, nil
		} else if task.Action == "stop" && task.State == "pending" {
			message = "正常关机超时，节点显示云主机仍在运行"
		}
	}
	if err = s.repo.Finish(ctx, task, status, state, message, s.Now().UTC()); err != nil {
		return i, err
	}
	return s.repo.Instance(ctx, i.ID)
}
