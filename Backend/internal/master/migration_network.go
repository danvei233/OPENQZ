package master

import (
	"context"
	"fmt"
	"strings"
)

func networkOption(options map[string]any, key string) string {
	value, ok := options[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func networkVLAN(options map[string]any, index int) string {
	value := networkOption(options, fmt.Sprintf("vlanid%d", index))
	if value == "" {
		value = networkOption(options, fmt.Sprintf("vlan_id%d", index))
	}
	if value == "" {
		return "0"
	}
	return value
}

func (s *Service) validateMigrationNetwork(ctx context.Context, instance Instance, source, target Node) error {
	options := source.Options
	if original, ok := instance.Network["_qz_creation_options"].(map[string]any); ok {
		options = original
	}
	sourcePool, targetPool := networkOption(options, "ip_pool_id"), networkOption(target.Options, "ip_pool_id")
	if sourcePool != "" && targetPool != "" && sourcePool != targetPool {
		return fmt.Errorf("%w: 目标节点 IP 池与实例当前地址所属 IP 池不同", ErrConflict)
	}
	for index, name := range []string{"eth1", "eth2"} {
		nic, _ := instance.Network[name].(map[string]any)
		if networkOption(nic, "ip") == "" {
			continue
		}
		key := fmt.Sprintf("switch%d", index+1)
		if index == 0 && (instance.Network["is_nat"] == true || instance.Network["is_nat"] == float64(1)) {
			key = "switch3"
		}
		sourceSwitch, targetSwitch := networkOption(options, key), networkOption(target.Options, key)
		if sourceSwitch != targetSwitch {
			return fmt.Errorf("%w: %s 的虚拟交换机配置不同（%s / %s），请先核实目标网络", ErrConflict, name, sourceSwitch, targetSwitch)
		}
		sourceVLAN := networkVLAN(options, index+1)
		if _, exists := instance.Network[fmt.Sprintf("vlanid%d", index+1)]; exists {
			sourceVLAN = networkVLAN(instance.Network, index+1)
		}
		targetVLAN := networkVLAN(target.Options, index+1)
		// Explicit instance VLANs are included in the target migration payload.
		if _, exists := instance.Network[fmt.Sprintf("vlanid%d", index+1)]; exists {
			targetVLAN = sourceVLAN
		}
		if sourceVLAN != targetVLAN {
			return fmt.Errorf("%w: %s 的 VLAN 配置不同（%s / %s）", ErrConflict, name, sourceVLAN, targetVLAN)
		}
	}
	if targetPool == "" {
		return nil
	}
	rows, err := s.repo.Resources(ctx, "public-ips")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row["instanceId"] != instance.ID {
			continue
		}
		if pool := networkOption(row, "poolId"); pool != "" && pool != targetPool {
			return fmt.Errorf("%w: 实例已分配 IP %s 所属地址池与目标节点不同", ErrConflict, networkOption(row, "ip"))
		}
	}
	return nil
}
