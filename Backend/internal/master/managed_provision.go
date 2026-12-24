package master

import (
	"context"
	"errors"
	"time"
)

type managedProvisionExecutor interface {
	ExecuteManagedProvision(context.Context, Node, Instance, Operation) (NodeResult, error)
}

type managedProvisionRepository interface {
	PendingManagedProvisionTasks(context.Context, time.Time, int) ([]Task, error)
	DiagnosticTaskPassword(context.Context, Task) (string, error)
	UpdateManagedProvisionProgress(context.Context, string, string, time.Time) error
	MarkManagedTaskStarted(context.Context, string, time.Time) error
}

// ReconcileManagedProvisions resumes host tasks using their original idempotency keys.
func (s *Service) ReconcileManagedProvisions(ctx context.Context) error {
	return errors.Join(s.reconcileManagedDeletes(ctx), s.reconcileManagedProvisions(ctx))
}

func (s *Service) reconcileManagedProvisions(ctx context.Context) error {
	executor, ok := s.node.(managedProvisionExecutor)
	if !ok {
		return nil
	}
	repo, ok := s.repo.(managedProvisionRepository)
	if !ok {
		return nil
	}
	tasks, err := repo.PendingManagedProvisionTasks(ctx, s.Now().UTC().Add(-5*time.Second), 20)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		instance, err := s.repo.Instance(ctx, task.InstanceID)
		if err != nil {
			return err
		}
		node, err := s.repo.Node(ctx, instance.NodeID)
		if err != nil {
			return err
		}
		hostID, _, err := ControllerIDs(node, instance)
		if err != nil {
			return err
		}
		if hostID == 0 || instance.BusyTask != task.ID {
			continue
		}
		password, err := repo.DiagnosticTaskPassword(ctx, task)
		if err != nil {
			return err
		}
		op := Operation{Action: task.Action, TaskID: task.CallbackKey, OS: task.NextOS, OSType: task.NextOSType, Password: password, RecoveryPointID: task.RecoveryPointID, RecoveryPointName: task.RecoveryPointName}
		if task.Action == "update" {
			op.CPU, op.MemoryMB, op.DiskGB, op.UpdatePlan = task.NextCPU, task.NextMemoryMB, task.NextDiskGB, task.UpdatePlan
		}
		if task.Action == "recreate" {
			// Use the persisted pre-task state on every retry. The current state
			// is already "recreating", even if no native VM was ever created.
			instance.State = task.PreviousState
			op.OS, op.OSType = instance.OS, instance.OSType
		}
		login, err := s.reinstallLoginPort(ctx, instance, task)
		if err != nil {
			if err := repo.UpdateManagedProvisionProgress(ctx, task.ID, "等待核对系统登录端口映射", s.Now().UTC()); err != nil {
				return err
			}
			continue
		}
		if err := repo.MarkManagedTaskStarted(ctx, task.ID, s.Now().UTC()); err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, 35*time.Second)
		result, opErr := executor.ExecuteManagedProvision(attempt, node, instance, op)
		task.Observed = result.Observed
		if login != nil && opErr == nil && !result.Pending {
			opErr = s.node.(managedLoginPortClient).UpdateLoginPort(attempt, node, instance, op.TaskID, login.Previous, login.DestinationPort)
			if opErr == nil {
				task.ReinstallLoginRule = login
			}
		}
		cancel()
		if opErr == nil && !result.Pending {
			state := result.State
			if state == "" {
				state = "running"
			}
			if err := s.repo.Finish(ctx, task, "succeeded", state, "", s.Now().UTC()); err != nil && !errors.Is(err, ErrConflict) {
				return err
			}
			if task.Action == "create" || task.Action == "recreate" {
				s.initializeNATPorts(ctx, task.InstanceID)
			}
			continue
		}
		if opErr != nil {
			var rejected interface{ Rejected() bool }
			if errors.As(opErr, &rejected) && rejected.Rejected() {
				state := task.PreviousState
				if task.Action == "create" {
					state = "failed"
				}
				if task.Action == "recreate" && task.PreviousState != "failed" {
					var started interface{ MutationStarted() bool }
					if errors.As(opErr, &started) && started.MutationStarted() {
						state = "reinstall_failed"
					}
				}
				if task.Action == "reinstall" {
					var started interface{ MutationStarted() bool }
					task.ReleaseReinstallQuota = !errors.As(opErr, &started) || !started.MutationStarted()
					if !task.ReleaseReinstallQuota {
						state = "reinstall_failed"
					}
				}
				if err := s.repo.Finish(ctx, task, "failed", state, nodeTaskDiagnostic("节点操作未完成", opErr), s.Now().UTC()); err != nil && !errors.Is(err, ErrConflict) {
					return err
				}
				continue
			}
			if err := repo.UpdateManagedProvisionProgress(ctx, task.ID, nodeTaskDiagnostic("节点操作进行中", opErr), s.Now().UTC()); err != nil {
				return err
			}
		} else {
			if err := repo.UpdateManagedProvisionProgress(ctx, task.ID, "正在等待宿主机操作完成", s.Now().UTC()); err != nil {
				return err
			}
		}
	}
	return nil
}
