package managednode

import (
	"context"
	"strconv"
	"strings"

	"openqz/internal/master"
)

func (c *Client) ForwardRange(ctx context.Context, id int64) (int, int, []int, error) {
	var ports struct {
		Start, End int
		Occupied   []int
	}
	err := c.call(ctx, id, 0, "nat.ports", "", nil, &ports)
	return ports.Start, ports.End, ports.Occupied, err
}
func (c *Client) ApplyNetworkRule(ctx context.Context, node master.Node, instance master.Instance, rule master.NetworkRule, add bool) error {
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return err
	}
	if hostID == 0 {
		return c.Client.ApplyNetworkRule(ctx, node, instance, rule, add)
	}
	id, err := strconv.ParseInt(rule.ControllerRuleID, 10, 64)
	if err != nil || id <= 0 {
		return master.ErrInvalid
	}
	if rule.Kind == "domain" {
		action := "web.delete"
		params := map[string]any{"id": id}
		if add {
			action = "web.create"
			params["name"], params["domain"] = rule.Domain, rule.Domain
			params["hostPort"], params["guestPort"], params["httpsHostPort"] = 80, 80, 443
		}
		return c.call(ctx, hostID, instanceID, action, rule.ControllerRuleID+"/"+action+"/"+rule.ControllerTaskID, params, nil)
	}
	if rule.Kind == "firewall" {
		action := "firewall.delete"
		p := map[string]any{"id": id}
		if add {
			action = "firewall.create"
			priority, err := strconv.ParseUint(rule.Priority, 10, 16)
			if err != nil || priority == 0 {
				return master.ErrInvalid
			}
			p["priority"], p["direction"], p["method"] = priority, rule.Direction, rule.Method
			p["protocol"], p["port"], p["ip"] = rule.Protocol, rule.Port, rule.IP
		}
		key := rule.ControllerRuleID + "/" + action
		if rule.ControllerTaskID != "" {
			key += "/" + rule.ControllerTaskID
		}
		return c.call(ctx, hostID, instanceID, action, key, p, nil)
	}
	if rule.Kind != "port" {
		return failure("宿主机尚未提供此网络规则能力: " + rule.Kind)
	}
	action := "nat.delete"
	params := map[string]any{"id": id}
	if add {
		source, err := strconv.ParseUint(rule.SourcePort, 10, 16)
		if err != nil || source == 0 {
			return master.ErrInvalid
		}
		target, err := strconv.ParseUint(rule.DestinationPort, 10, 16)
		if err != nil || target == 0 {
			return master.ErrInvalid
		}
		primary, _ := instance.Network["eth1"].(map[string]any)
		mac, _ := primary["mac"].(string)
		// For managed attachments nat.create verifies the binding, role and IP.
		attachmentID := managedNIC(instance)
		if mac != "" {
			attachmentID = 0
			var observed observation
			if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
				return err
			}
			for _, nic := range observed.NICs {
				if normalizedMAC(mac) != "" && normalizedMAC(mac) == normalizedMAC(nic.MAC) {
					attachmentID = nic.ID
				}
			}
		}
		if attachmentID <= 0 {
			return failure("端口映射目标网卡与宿主机绑定不匹配")
		}
		protocol := strings.ToLower(rule.Protocol)
		if protocol == "" || protocol == "any" || protocol == "all" {
			protocol = "tcp+udp"
		}
		action = "nat.create"
		params["attachmentId"], params["ip"], params["protocol"] = attachmentID, rule.DestinationIP, protocol
		params["externalPort"], params["internalPort"] = source, target
		if wan, ok := node.Options["ikuai_wan"].(string); ok {
			params["interface"] = wan
		}
	}
	key := rule.ControllerRuleID + "/" + action
	if rule.ControllerTaskID != "" {
		key += "/" + rule.ControllerTaskID + "/" + rule.SourcePort
	}
	return c.call(ctx, hostID, instanceID, action, key, params, nil)
}

func (c *Client) Migrate(ctx context.Context, source, target master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	hostID, _, err := master.ControllerIDs(source, instance)
	if err != nil {
		return master.NodeResult{}, err
	}
	targetHost, _, err := master.ControllerIDs(target, master.Instance{ID: instance.ID})
	if err != nil {
		return master.NodeResult{}, err
	}
	if hostID > 0 || targetHost > 0 {
		return master.NodeResult{}, failure("新控制器的跨宿主机迁移能力尚未提供")
	}
	return c.Client.Migrate(ctx, source, target, instance, op)
}

func (c *Client) CancelMigration(ctx context.Context, source, target master.Node, instance master.Instance, taskID string) error {
	hostID, _, err := master.ControllerIDs(source, instance)
	if err != nil {
		return err
	}
	targetHost, _, err := master.ControllerIDs(target, master.Instance{ID: instance.ID})
	if err != nil {
		return err
	}
	if hostID > 0 || targetHost > 0 {
		return failure("新控制器的跨宿主机迁移能力尚未提供")
	}
	return c.Client.CancelMigration(ctx, source, target, instance, taskID)
}
