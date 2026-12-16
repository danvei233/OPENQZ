package master

import (
	"context"
	"errors"
	"fmt"
	"time"

	"openqz/domain"
)

func (s *Service) Migrate(ctx context.Context, principal Principal, id, targetID, password string) (Task, error) {
	if principal.Kind != "admin" {
		return Task{}, ErrForbidden
	}
	if len(password) > 128 || targetID == "" {
		return Task{}, ErrInvalid
	}
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return Task{}, err
	}
	if err := s.instanceOperationConflict(ctx, instance); err != nil {
		return Task{}, err
	}
	if instance.State != "running" && instance.State != "stopped" && instance.State != "locked" && instance.State != "migration_failed" {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，请在运行、关机、锁定或迁移失败状态下发起迁移", ErrConflict, instanceStateName(instance.State))
	}
	if instance.NodeID == targetID {
		return Task{}, fmt.Errorf("%w: 目标节点与当前节点相同，请选择其他节点", ErrConflict)
	}
	source, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	target, err := s.repo.Node(ctx, targetID)
	if err != nil {
		return Task{}, err
	}
	if disabledNode(target.Options) {
		return Task{}, fmt.Errorf("%w: 目标节点已停用", ErrConflict)
	}
	if target.Options == nil {
		target.Options = map[string]any{}
	}
	if source.Type != "hyperv" || target.Type != "hyperv" {
		return Task{}, fmt.Errorf("%w: 跨节点迁移仅适用于 Hyper-V 节点", ErrInvalid)
	}
	if err := s.validateMigrationNetwork(ctx, instance, source, target); err != nil {
		return Task{}, err
	}
	client, ok := s.node.(MigrationNodeClient)
	if !ok {
		return Task{}, fmt.Errorf("%w: 当前节点客户端未提供迁移功能", ErrInvalid)
	}
	now := s.Now().UTC()
	taskID, err := s.nextID(ctx)
	if err != nil {
		return Task{}, err
	}
	task := Task{ID: taskID, CallbackKey: randomID(), InstanceID: instance.ID, Action: "migrate", State: "pending", PreviousState: instance.State, SourceNodeID: source.ID, TargetNodeID: target.ID, TargetOptions: target.Options, CreatedAt: now, UpdatedAt: now}
	if err := s.repo.Begin(ctx, instance, task, false, principal); err != nil {
		return Task{}, err
	}
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	_, dispatchErr := client.Migrate(dispatchCtx, source, target, instance, Operation{Action: "migrate", TaskID: task.CallbackKey, Password: password, OS: instance.OS, OSType: instance.OSType})
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if dispatchErr != nil {
		var rejected interface{ Rejected() bool }
		if errors.As(dispatchErr, &rejected) && rejected.Rejected() {
			err = s.repo.Finish(persist, task, "failed", "migration_failed", nodeTaskDiagnostic("迁移请求未完成", dispatchErr), s.Now().UTC())
		} else {
			err = s.repo.Unknown(persist, task.ID, nodeTaskDiagnostic("节点未返回可确认的迁移结果", dispatchErr), s.Now().UTC())
		}
		if err != nil && !errors.Is(err, ErrConflict) {
			return Task{}, err
		}
	}
	return s.repo.Task(persist, task.ID)
}

func (s *Service) CancelMigration(ctx context.Context, principal Principal, id string) (Task, error) {
	if principal.Kind != "admin" {
		return Task{}, ErrForbidden
	}
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return Task{}, err
	}
	if instance.BusyTask == "" {
		return Task{}, fmt.Errorf("%w: 实例当前没有进行中的迁移任务", ErrConflict)
	}
	task, err := s.repo.Task(ctx, instance.BusyTask)
	if err != nil {
		return Task{}, err
	}
	if task.Action != "migrate" || (task.State != "pending" && task.State != "unknown") {
		return Task{}, fmt.Errorf("%w: 当前任务 %s 为%s，状态为 %s，请查看任务记录", ErrConflict, task.ID, domain.OperationName(task.Action), domain.TaskState(task.State))
	}
	source, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	target, err := s.repo.Node(ctx, task.TargetNodeID)
	if err != nil {
		return Task{}, err
	}
	client, ok := s.node.(MigrationNodeClient)
	if !ok {
		return Task{}, ErrInvalid
	}
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	cancelErr := client.CancelMigration(dispatchCtx, source, target, instance, task.CallbackKey)
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if cancelErr == nil {
		err = s.repo.Finish(persist, task, "cancelled", task.PreviousState, "源节点和目标节点均已确认取消迁移", s.Now().UTC())
	} else {
		err = s.repo.MigrationProgress(persist, task.ID, nodeTaskDiagnostic("节点未返回可确认的取消结果", cancelErr), s.Now().UTC())
	}
	if err != nil && !errors.Is(err, ErrConflict) {
		return Task{}, err
	}
	return s.repo.Task(persist, task.ID)
}

func (s *Service) MigrationProgress(ctx context.Context, taskID, message string) error {
	task, err := s.repo.Task(ctx, taskID)
	if err != nil {
		return err
	}
	return s.updateMigrationProgress(ctx, task, message)
}

func (s *Service) updateMigrationProgress(ctx context.Context, task Task, message string) error {
	if task.Action != "migrate" {
		return ErrConflict
	}
	if task.State != "pending" && task.State != "unknown" {
		return nil
	}
	message = s.callbackDiagnostic(ctx, task, message)
	return s.repo.MigrationProgress(ctx, task.ID, message, s.Now().UTC())
}
