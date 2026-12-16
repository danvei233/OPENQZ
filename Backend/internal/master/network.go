package master

import (
	"context"
	"fmt"
)

// InstanceNetwork exposes the network configuration needed by the administrator.
func (s *Service) InstanceNetwork(ctx context.Context, id string) (map[string]any, error) {
	instance, err := s.repo.Instance(ctx, id)
	if err != nil {
		return nil, err
	}
	addresses := make([]map[string]any, 0)
	available := make([]map[string]any, 0)
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return nil, err
	}
	poolID, _ := node.Options["ip_pool_id"].(string)
	for _, kind := range []string{"public-ips", "private-ips", "nat-ips"} {
		rows, err := s.repo.Resources(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row["instanceId"] == instance.ID {
				row["kind"] = kind
				addresses = append(addresses, row)
			} else if kind == "public-ips" && poolID != "" && row["poolId"] == poolID &&
				(row["instanceId"] == nil || row["instanceId"] == "") &&
				(row["used"] == nil || row["used"] == false) &&
				(row["pendingTask"] == nil || row["pendingTask"] == "") {
				available = append(available, row)
			}
		}
	}
	return map[string]any{"interfaces": map[string]any{
		"eth1": instance.Network["eth1"], "eth2": instance.Network["eth2"],
	}, "addresses": addresses, "available": available, "busy": instance.BusyTask != ""}, nil
}

func (s *Service) ResetInstanceNetwork(ctx context.Context, id string) (Task, error) {
	instance, err := s.repo.Instance(ctx, id)
	if err != nil {
		return Task{}, err
	}
	primary, _ := instance.Network["eth1"].(map[string]any)
	ip, _ := primary["ip"].(string)
	if ip == "" {
		return Task{}, fmt.Errorf("%w: 实例缺少主 IP 配置", ErrConflict)
	}
	if err := s.instanceOperationConflict(ctx, instance); err != nil {
		return Task{}, err
	}
	if instance.State == "failed" || instance.State == "creating" || instance.State == "provisioning" {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，请先完成开通后重置网络", ErrConflict, instanceStateName(instance.State))
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	return s.dispatch(ctx, Principal{Kind: "admin"}, node, instance, Operation{Action: "reset_network"}, false)
}
