package master

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"

	"openqz/domain"
)

type portalNodeClient interface {
	PortalOperation(context.Context, Node, Instance, string, map[string]any) (map[string]any, error)
}

type portalOperationRepository interface {
	FinishPortalOperation(context.Context, Task, string, string, string, time.Time) error
	SetPanelPasswordWithTask(context.Context, Instance, Task, Principal, string, string) error
	InstanceCredentials(context.Context, string) (InstanceCredentials, error)
}

type InstanceCredentials struct {
	PanelPassword  string `json:"panelPassword"`
	SystemPassword string `json:"systemPassword"`
}

func (s *Service) InstanceCredentials(ctx context.Context, principal Principal, id string) (InstanceCredentials, error) {
	if _, err := s.Get(ctx, principal, id); err != nil {
		return InstanceCredentials{}, err
	}
	repo, ok := s.repo.(portalOperationRepository)
	if !ok {
		return InstanceCredentials{}, ErrInvalid
	}
	return repo.InstanceCredentials(ctx, id)
}

func (s *Service) PortalNodeType(ctx context.Context, principal Principal, id string) (string, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return "", err
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return "", err
	}
	return node.Type, nil
}

func (s *Service) PortalOperation(ctx context.Context, principal Principal, id, action string, input map[string]any) (map[string]any, error) {
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	if action == "guest-terminal" {
		node, e := s.repo.Node(ctx, instance.NodeID)
		if e != nil {
			return nil, e
		}
		hid, _, e := ControllerIDs(node, instance)
		if e != nil {
			return nil, conflict("CONTROLLER_BINDING_INVALID", "终端连接受限：控制器绑定编号无效，请联系管理员核对绑定。")
		}
		if hid == 0 {
			return nil, conflict("CONTROLLER_NOT_BOUND", "终端连接受限：实例尚未绑定新控制器，请联系管理员完成绑定。")
		}
		if principal.Kind != "admin" && principal.Kind != AdminEmbedPrincipal && instance.ExpiresAt != nil && instance.ExpiresAt.Before(s.Now()) {
			return nil, expiredOperation("终端连接", *instance.ExpiresAt)
		}
		if instance.State != "running" {
			return nil, notRunning("终端连接", instance.State)
		}
		client, ok := s.node.(portalNodeClient)
		if !ok {
			return nil, fmt.Errorf("%w: 当前节点未启用来宾终端，请联系管理员检查控制器配置", ErrInvalid)
		}
		input["owner"] = principal.Kind + ":" + principal.ID
		return client.PortalOperation(ctx, node, instance, action, input)
	}
	readOnly := action == "monitor" || action == "iso-list" || action == "thumbnail" || action == "history-cpu" || action == "history-memory" || action == "history-network" || action == "guest-failover-get"
	switch action {
	case "guest-grow-root":
		if instance.ControllerHostID <= 0 {
			return nil, conflict("CONTROLLER_NOT_BOUND", "扩展系统分区需要先绑定新控制器，请联系管理员完成绑定。")
		}
		if instance.ExpiresAt != nil && instance.ExpiresAt.Before(s.Now()) {
			return nil, expiredOperation("扩展系统分区", *instance.ExpiresAt)
		}
		if instance.State != "running" {
			return nil, notRunning("扩展系统分区", instance.State)
		}
	case "monitor", "password", "sync-time", "vnc", "iso-list", "iso-mount", "boot-order", "thumbnail", "history-cpu", "history-memory", "history-network", "guest-failover-get", "guest-failover-set":
	default:
		return nil, ErrInvalid
	}
	blocked := false
	switch action {
	case "password", "sync-time", "guest-failover-set":
		blocked = instance.State != "running" && instance.State != "stopped"
	case "monitor", "thumbnail", "iso-list", "iso-mount":
		switch instance.State {
		case "creating", "provisioning", "reinstalling", "reinstall_failed", "failed", "locked":
			blocked = true
		}
	case "boot-order":
		switch instance.State {
		case "creating", "provisioning", "reinstalling", "reinstall_failed", "failed", "locked", "deleting":
			blocked = true
		}
		if instance.ExpiresAt != nil {
			now := s.Now()
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			if instance.ExpiresAt.Before(today) {
				return nil, expiredOperation("修改启动顺序", *instance.ExpiresAt)
			}
		}
	case "vnc":
		switch instance.State {
		case "creating", "provisioning", "reinstalling", "reinstall_failed", "failed", "deleting":
			blocked = true
		}
	}
	if blocked {
		return nil, fmt.Errorf("%w: 实例当前状态为%s，请处理当前状态后重试", ErrConflict, instanceStateName(instance.State))
	}
	if !readOnly && action != "vnc" {
		if err := s.instanceOperationConflict(ctx, instance); err != nil {
			return nil, err
		}
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return nil, err
	}
	if (principal.Kind == "admin" || principal.Kind == AdminEmbedPrincipal) && node.Type != "hyperv" {
		switch action {
		case "history-cpu", "history-memory", "history-network":
			return map[string]any{"items": []any{}, "supported": false}, nil
		case "sync-time":
			return nil, fmt.Errorf("%w: 当前节点未提供时间同步设置", ErrInvalid)
		}
	}
	client, ok := s.node.(portalNodeClient)
	if !ok {
		return nil, ErrInvalid
	}
	if readOnly || action == "vnc" {
		return client.PortalOperation(ctx, node, instance, action, input)
	}
	repository, ok := s.repo.(portalOperationRepository)
	if !ok {
		return nil, ErrInvalid
	}
	now := s.Now().UTC()
	taskID, err := s.nextID(ctx)
	if err != nil {
		return nil, err
	}
	task := Task{ID: taskID, InstanceID: instance.ID, Action: action, State: "pending", PreviousState: instance.State, SourceNodeID: node.ID, CreatedAt: now, UpdatedAt: now}
	if err := s.repo.Begin(ctx, instance, task, false, principal); err != nil {
		return nil, err
	}
	timeout := 35 * time.Second
	if action == "guest-grow-root" {
		timeout = 75 * time.Second
	}
	if action == "guest-failover-set" {
		timeout = 5 * time.Minute
	}
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	command := make(map[string]any, len(input)+1)
	for key, value := range input {
		command[key] = value
	}
	command["_taskId"] = task.ID
	result, nodeErr := client.PortalOperation(dispatchCtx, node, instance, action, command)
	persistCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	state, message := "succeeded", ""
	if nodeErr != nil {
		var rejected interface{ Rejected() bool }
		if errors.Is(nodeErr, ErrInvalid) || (errors.As(nodeErr, &rejected) && rejected.Rejected()) {
			state, message = "failed", nodeTaskDiagnostic("节点操作未完成", nodeErr)
		} else {
			message := nodeTaskDiagnostic("节点未返回可确认的设置结果", nodeErr)
			if err := s.repo.Unknown(persistCtx, task.ID, message, s.Now().UTC()); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %s", ErrConflict, message)
		}
	}
	value, _ := input["iso"].(string)
	if action == "boot-order" {
		value, _ = input["boot"].(string)
	}
	if action == "password" {
		value, _ = input["password"].(string)
		result = map[string]any{"ok": true}
	}
	if err := repository.FinishPortalOperation(persistCtx, task, state, message, value, s.Now().UTC()); err != nil {
		return nil, err
	}
	if nodeErr != nil {
		if errors.Is(nodeErr, ErrInvalid) {
			return nil, nodeErr
		}
		return nil, fmt.Errorf("%w: %s", ErrConflict, message)
	}
	return result, nil
}

func (s *Service) SetPanelPassword(ctx context.Context, principal Principal, id, password string) error {
	admin := principal.Kind == "admin" || principal.Kind == AdminEmbedPrincipal
	if !admin && principal.Kind != "customer" && principal.Kind != "instance" {
		return ErrForbidden
	}
	instance, err := s.Get(ctx, principal, id)
	if err != nil {
		return err
	}
	if !admin && instance.State == "locked" {
		return conflict("INSTANCE_LOCKED", "修改面板密码受限：实例已锁定，请联系管理员解锁。")
	}
	if len(password) < 6 || len(password) > 72 {
		return domain.ErrPanelPasswordLength
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	store, ok := s.repo.(portalOperationRepository)
	if !ok {
		return ErrInvalid
	}
	now := s.Now().UTC()
	taskID, err := s.nextID(ctx)
	if err != nil {
		return err
	}
	task := Task{ID: taskID, InstanceID: instance.ID, Action: "panel-password", State: "succeeded", PreviousState: instance.State, SourceNodeID: instance.NodeID, CreatedAt: now, UpdatedAt: now}
	return store.SetPanelPasswordWithTask(ctx, instance, task, principal, string(hash), password)
}
