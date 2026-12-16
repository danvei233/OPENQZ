package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"openqz/domain"
)

type NetworkResourceChange struct {
	ID     string         `json:"id"`
	Before map[string]any `json:"before"`
	After  map[string]any `json:"after"`
}

type NetworkPlan struct {
	Task         Task                    `json:"task"`
	Network      map[string]any          `json:"network"`
	Changes      []NetworkResourceChange `json:"changes"`
	AddedAddress string                  `json:"addedAddress"`
	RetryOf      string                  `json:"retryOf,omitempty"`
}

type networkRepository interface {
	PendingNetworkChange(context.Context, string) (NetworkPlan, error)
	BeginNetworkChange(context.Context, Instance, NetworkPlan) error
	FinishNetworkChange(context.Context, NetworkPlan, bool, string, time.Time) error
}

func copyMap(value map[string]any) map[string]any {
	encoded, _ := json.Marshal(value)
	var result map[string]any
	_ = json.Unmarshal(encoded, &result)
	return result
}

func (s *Service) ChangeInstanceIP(ctx context.Context, id, action, resourceID string) (Task, error) {
	if action != "add" && action != "remove" && action != "primary" {
		return Task{}, ErrInvalid
	}
	instance, err := s.repo.Instance(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if err := s.instanceOperationConflict(ctx, instance); err != nil {
		return Task{}, err
	}
	if instance.State == "failed" || instance.State == "creating" || instance.State == "provisioning" {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，请先完成开通后修改 IP", ErrConflict, instanceStateName(instance.State))
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	network := copyMap(instance.Network)
	primary, _ := network["eth1"].(map[string]any)
	current, _ := primary["ip"].(string)
	if current == "" {
		return Task{}, fmt.Errorf("%w: 实例缺少主 IP 配置", ErrConflict)
	}
	if network["is_nat"] == true || network["is_nat"] == float64(1) {
		return Task{}, fmt.Errorf("%w: NAT 实例暂不支持此操作", ErrConflict)
	}
	resource, err := s.repo.Resource(ctx, "public-ips", resourceID)
	if err != nil {
		return Task{}, err
	}
	resourceID, _ = resource["id"].(string)
	repository, ok := s.repo.(networkRepository)
	if !ok {
		return Task{}, errors.New("network transactions unavailable")
	}
	retryOf := ""
	previous, pendingErr := repository.PendingNetworkChange(ctx, instance.ID)
	if pendingErr != nil && !errors.Is(pendingErr, ErrNotFound) {
		return Task{}, pendingErr
	}
	if pendingErr == nil {
		oldTask, err := s.repo.Task(ctx, previous.Task.ID)
		if err != nil {
			return Task{}, err
		}
		if oldTask.InstanceID != instance.ID || oldTask.State != "failed" || oldTask.Action != "ip_"+action || len(previous.Changes) != 1 || previous.Changes[0].ID != resourceID || resource["pendingTask"] != previous.Task.ID {
			return Task{}, fmt.Errorf("%w: IP 变更任务 %s 尚待处理，状态为%s，请先查看该任务", ErrConflict, oldTask.ID, domain.TaskState(oldTask.State))
		}
		retryOf = previous.Task.ID
		resource = copyMap(resource)
		delete(resource, "pendingTask")
	}
	address, _ := resource["ip"].(string)
	if address == "" {
		return Task{}, ErrInvalid
	}
	owner, _ := resource["instanceId"].(string)
	used, _ := resource["used"].(bool)
	pool, _ := resource["poolId"].(string)
	nodePool, _ := node.Options["ip_pool_id"].(string)
	attachments, _ := primary["attachip"].([]any)
	var found bool
	for _, entry := range attachments {
		row, _ := entry.(map[string]any)
		if row["ip"] == address {
			found = true
		}
	}
	plan := NetworkPlan{Network: network, RetryOf: retryOf}
	operation := "set_ips"
	switch action {
	case "add":
		if nodePool == "" || pool != nodePool {
			return Task{}, fmt.Errorf("%w: IP %s 不属于节点 IP 池", ErrConflict, address)
		}
		if owner != "" || used || found || address == current {
			return Task{}, fmt.Errorf("%w: IP %s 已分配或已绑定实例，请选择空闲地址", ErrConflict, address)
		}
		mask, _ := resource["netmask"].(string)
		if mask == "" {
			return Task{}, fmt.Errorf("%w: IP 缺少子网掩码", ErrInvalid)
		}
		primary["attachip"] = append(attachments, map[string]any{"ip": address, "mask": mask})
		after := copyMap(resource)
		after["instanceId"], after["instanceName"], after["used"] = instance.ID, instance.Name, true
		plan.Changes = []NetworkResourceChange{{ID: resourceID, Before: resource, After: after}}
		plan.AddedAddress = address
	case "remove":
		if owner != instance.ID || !found || address == current {
			return Task{}, fmt.Errorf("%w: IP %s 需要是当前实例已绑定的附加地址", ErrConflict, address)
		}
		remaining := make([]any, 0, len(attachments))
		for _, entry := range attachments {
			row, _ := entry.(map[string]any)
			if row["ip"] != address {
				remaining = append(remaining, entry)
			}
		}
		primary["attachip"] = remaining
		after := copyMap(resource)
		after["instanceId"], after["instanceName"], after["used"] = "", "", false
		plan.Changes = []NetworkResourceChange{{ID: resourceID, Before: resource, After: after}}
	case "primary":
		if owner != instance.ID || !found || address == current {
			return Task{}, fmt.Errorf("%w: IP %s 需要是当前实例已绑定的附加地址", ErrConflict, address)
		}
		mask, _ := resource["netmask"].(string)
		gateway, _ := resource["gateway"].(string)
		if mask == "" || gateway == "" {
			return Task{}, fmt.Errorf("%w: 新主 IP 缺少掩码或网关", ErrInvalid)
		}
		remaining := make([]any, 0, len(attachments))
		for _, entry := range attachments {
			row, _ := entry.(map[string]any)
			if row["ip"] != address {
				remaining = append(remaining, entry)
			}
		}
		remaining = append(remaining, map[string]any{"ip": current, "mask": primary["netmask"]})
		primary["ip"], primary["netmask"], primary["gateway"], primary["attachip"] = address, mask, gateway, remaining
		plan.Changes = []NetworkResourceChange{{ID: resourceID, Before: resource, After: copyMap(resource)}}
		operation = "reset_network"
	}
	now := s.Now().UTC()
	taskID, err := s.nextID(ctx)
	if err != nil {
		return Task{}, err
	}
	plan.Task = Task{ID: taskID, CallbackKey: randomID(), InstanceID: instance.ID, Action: "ip_" + action, State: "pending", PreviousState: instance.State, CreatedAt: now, UpdatedAt: now}
	if err := repository.BeginNetworkChange(ctx, instance, plan); err != nil {
		return Task{}, err
	}
	instance.Network = network
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	_, nodeErr := s.node.Execute(dispatchCtx, node, instance, Operation{Action: operation, TaskID: plan.Task.CallbackKey})
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	if nodeErr != nil {
		var rejected interface{ Rejected() bool }
		if errors.As(nodeErr, &rejected) && rejected.Rejected() {
			if err := repository.FinishNetworkChange(persist, plan, false, nodeTaskDiagnostic("节点操作未完成", nodeErr), s.Now().UTC()); err != nil {
				return Task{}, err
			}
		} else {
			if err := s.repo.Unknown(persist, plan.Task.ID, nodeTaskDiagnostic("节点未返回可确认的网络结果", nodeErr), s.Now().UTC()); err != nil {
				return Task{}, err
			}
		}
	} else if err := repository.FinishNetworkChange(persist, plan, true, "", s.Now().UTC()); err != nil {
		return Task{}, err
	}
	return s.repo.Task(persist, plan.Task.ID)
}
