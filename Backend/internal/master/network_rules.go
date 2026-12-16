package master

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"openqz/domain"
)

type networkRuleRepository interface {
	NetworkRules(context.Context, string) ([]InstanceNetworkRule, error)
	NetworkRule(context.Context, string, string) (InstanceNetworkRule, error)
	BeginNetworkRule(context.Context, Instance, Node, InstanceNetworkRule, Task, bool) error
	FinishNetworkRule(context.Context, Task, bool, string, time.Time) error
}

var domainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validateNetworkRule(node Node, instance Instance, rule *NetworkRule) error {
	switch rule.Kind {
	case "firewall":
		if !instance.FirewallEnabled {
			return fmt.Errorf("%w: 实例尚未启用防火墙管理", ErrForbidden)
		}
		if rule.Direction != "in" && rule.Direction != "out" {
			return fmt.Errorf("%w: 防火墙方向 direction 可选 in（入站）、out（出站）", ErrInvalid)
		}
		if rule.Method != "accept" && rule.Method != "drop" {
			return fmt.Errorf("%w: 防火墙动作 method 可选 accept（放行）、drop（丢弃）", ErrInvalid)
		}
		rule.Protocol = strings.ToUpper(strings.TrimSpace(rule.Protocol))
		if rule.Protocol != "ANY" && rule.Protocol != "TCP" && rule.Protocol != "UDP" && rule.Protocol != "ICMP" {
			return fmt.Errorf("%w: 协议 protocol 可选 ANY、TCP、UDP、ICMP", ErrInvalid)
		}
		rule.Port = strings.TrimSpace(rule.Port)
		if rule.Port == "-1" || strings.EqualFold(rule.Port, "ANY") {
			rule.Port = "ANY"
		}
		if rule.Port != "ANY" {
			if err := validatePort(rule.Port); err != nil {
				return err
			}
		}
		if (rule.Protocol == "ICMP" || rule.Protocol == "ANY") && rule.Port != "ANY" {
			return fmt.Errorf("%w: 此协议请使用全部端口", ErrInvalid)
		}
		rule.IP = strings.TrimSpace(rule.IP)
		if rule.IP == "0.0.0.0" || rule.IP == "0.0.0.0/0" || strings.EqualFold(rule.IP, "ANY") {
			rule.IP = "ANY"
		}
		if rule.IP != "ANY" {
			if net.ParseIP(rule.IP) == nil {
				if _, _, err := net.ParseCIDR(rule.IP); err != nil {
					return fmt.Errorf("%w: 远端 IP 或 CIDR 无效", ErrInvalid)
				}
			}
		}
		priority, err := strconv.Atoi(rule.Priority)
		if err != nil || priority < 1 || priority > 65535 {
			return fmt.Errorf("%w: 优先级范围为 1 至 65535", ErrInvalid)
		}
	case "port", "domain":
		primary, _ := instance.Network["eth1"].(map[string]any)
		ip, _ := primary["ip"].(string)
		if net.ParseIP(ip) == nil {
			return fmt.Errorf("%w: 实例缺少目标 IP", ErrConflict)
		}
		rule.DestinationIP = ip
		if rule.Kind == "port" {
			if err := validatePort(rule.SourcePort); err != nil {
				return fmt.Errorf("%w: 公网端口 sourcePort 须为 1 到 65535 之间的整数", ErrInvalid)
			}
			if err := validatePort(rule.DestinationPort); err != nil {
				return fmt.Errorf("%w: 目标端口 destinationPort 须为 1 到 65535 之间的整数", ErrInvalid)
			}
			port, _ := strconv.Atoi(rule.SourcePort)
			if node.occupiedPorts[port] {
				return domain.ErrPortOccupied
			}
			if min := numberOption(node.Options, "min_port"); min > 0 && port < min {
				return fmt.Errorf("%w: 公网端口低于节点允许范围", ErrInvalid)
			}
			if max := numberOption(node.Options, "max_port"); max > 0 && port > max {
				return fmt.Errorf("%w: 公网端口超过节点允许范围", ErrInvalid)
			}
			denied, _ := node.Options["no_port"].(string)
			for _, item := range strings.Split(denied, ",") {
				if strings.TrimSpace(item) == rule.SourcePort {
					return fmt.Errorf("%w: 节点禁止此端口", ErrInvalid)
				}
			}
		} else {
			address, _ := node.Options["forward_url"].(string)
			hostID, _, err := ControllerIDs(node, instance)
			if err != nil {
				return err
			}
			if hostID == 0 && node.Type == "hyperv" && strings.TrimSpace(address) == "" {
				return fmt.Errorf("%w: 请先配置节点转发 API 地址", ErrInvalid)
			}
			rule.Domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rule.Domain)), ".")
			if len(rule.Domain) > 253 || !strings.Contains(rule.Domain, ".") || net.ParseIP(rule.Domain) != nil {
				return fmt.Errorf("%w: 域名格式无效", ErrInvalid)
			}
			for _, label := range strings.Split(rule.Domain, ".") {
				if !domainLabel.MatchString(label) {
					return fmt.Errorf("%w: 域名格式无效", ErrInvalid)
				}
			}
		}
	default:
		return fmt.Errorf("%w: 规则类型 kind 可选 firewall、port、domain", ErrInvalid)
	}
	return nil
}
func validatePort(value string) error {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != value {
		return fmt.Errorf("%w: 端口范围为 1 至 65535", ErrInvalid)
	}
	return nil
}
func numberOption(options map[string]any, key string) int {
	value, _ := strconv.Atoi(fmt.Sprint(options[key]))
	return value
}

func (s *Service) InstanceNetworkRules(ctx context.Context, p Principal, id string) (map[string]any, error) {
	instance, err := s.Get(ctx, p, id)
	if err != nil {
		return nil, err
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return nil, err
	}
	repository, ok := s.repo.(networkRuleRepository)
	if !ok {
		return nil, ErrConflict
	}
	rules, err := repository.NetworkRules(ctx, id)
	if err != nil {
		return nil, err
	}
	forwarding, _ := node.Options["forward_url"].(string)
	domainSupported := node.Type == "kvm" || (node.Type == "hyperv" && strings.TrimSpace(forwarding) != "")
	if hostID, _, _ := ControllerIDs(node, instance); hostID > 0 {
		domainSupported = true
	}
	reason := ""
	if !domainSupported {
		reason = "节点转发 API 地址待配置"
	}
	return map[string]any{"rules": rules, "busy": instance.BusyTask != "", "firewallEnabled": instance.FirewallEnabled, "portLimit": instance.PortLimit, "domainLimit": instance.DomainLimit, "domainSupported": domainSupported, "domainUnavailableReason": reason}, nil
}
func (s *Service) AddInstanceNetworkRule(ctx context.Context, p Principal, id string, definition NetworkRule) (Task, error) {
	definition.LegacySystem, definition.LegacyPublicAddress = false, ""
	if definition.Kind == "port" && strings.TrimSpace(definition.SourcePort) == "" {
		candidates, err := s.AvailableInstancePorts(ctx, p, id, "", 20)
		if err != nil {
			return Task{}, err
		}
		for _, port := range candidates {
			definition.SourcePort = port
			task, err := s.changeInstanceNetworkRule(ctx, p, id, "", definition, true)
			if !errors.Is(err, domain.ErrPortOccupied) {
				return task, err
			}
		}
		return Task{}, fmt.Errorf("%w: 当前端口范围已无可分配端口，请刷新后重试", ErrConflict)
	}
	return s.changeInstanceNetworkRule(ctx, p, id, "", definition, true)
}
func (s *Service) RemoveInstanceNetworkRule(ctx context.Context, p Principal, id, ruleID string) (Task, error) {
	return s.changeInstanceNetworkRule(ctx, p, id, ruleID, NetworkRule{}, false)
}
func (s *Service) changeInstanceNetworkRule(ctx context.Context, p Principal, id, ruleID string, definition NetworkRule, add bool) (Task, error) {
	instance, err := s.Get(ctx, p, id)
	if err != nil {
		return Task{}, err
	}
	conflictInstance := instance
	allowExpiredRemoval := !add && p.Kind == "admin" && instance.ExpiryStatus == "applied"
	if allowExpiredRemoval {
		conflictInstance.ExpiryStatus = ""
	}
	if err := s.instanceOperationConflict(ctx, conflictInstance); err != nil {
		return Task{}, err
	}
	if instance.State != "running" && instance.State != "stopped" && (add || (instance.State != "failed" && !allowExpiredRemoval)) {
		return Task{}, fmt.Errorf("%w: 实例当前状态为%s，无法%s网络规则", ErrConflict, instanceStateName(instance.State), map[bool]string{true: "添加", false: "删除"}[add])
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return Task{}, err
	}
	repository, ok := s.repo.(networkRuleRepository)
	if !ok {
		return Task{}, ErrConflict
	}
	client, ok := s.node.(NetworkRuleClient)
	if !ok {
		return Task{}, ErrConflict
	}
	id = instance.ID
	rule := InstanceNetworkRule{InstanceID: id, State: "pending", NodeID: node.ID, Location: networkRuleDispatchLocation(node, definition.Kind), Rule: definition}
	if add {
		if ruleID == "" || !definition.LegacySystem {
			rule.ID, err = s.nextID(ctx)
			if err != nil {
				return Task{}, err
			}
		}
		if ruleID != "" && definition.LegacySystem {
			rule.ID = ruleID
			rule.Rule.LegacyPublicAddress = rule.Location.ForwardURL
			if node.Type == "kvm" {
				rule.Rule.LegacyPublicAddress = rule.Location.LegacyPortAllocatorURL
			}
		}
		if rule.Rule.Kind == "port" {
			node, err = s.portNode(ctx, node, instance)
			if err != nil {
				return Task{}, err
			}
		}
		if err := validateNetworkRule(node, instance, &rule.Rule); err != nil {
			return Task{}, err
		}
		if rule.Rule.Kind == "firewall" {
			rule.Rule.Name = randomID()
		} else {
			rule.Rule.Name = strings.TrimSpace(rule.Rule.Name)
			if len([]rune(rule.Rule.Name)) > 80 {
				return Task{}, fmt.Errorf("%w: 规则名称 name 最多 80 个字符", ErrInvalid)
			}
		}
	} else {
		rule, err = repository.NetworkRule(ctx, id, ruleID)
		if err != nil {
			return Task{}, err
		}
		if rule.Rule.LegacySystem && p.Kind != "admin" {
			return Task{}, ErrForbidden
		}
		if rule.State != "ready" && rule.State != "needs_reapply" && rule.State != "reapply_failed" && rule.State != "inactive" {
			return Task{}, conflict("RULE_BUSY", "网络规则 %s 正在处理，请查看任务记录后再删除。", rule.ID)
		}
		if rule.NodeID != "" {
			applied, err := s.repo.Node(ctx, rule.NodeID)
			if err != nil {
				return Task{}, err
			}
			node = rule.Location.Apply(applied)
		}
	}
	now := s.Now().UTC()
	action := "rule_add"
	if !add {
		action = "rule_remove"
	}
	taskID, err := s.nextID(ctx)
	if err != nil {
		return Task{}, err
	}
	task := Task{ID: taskID, InstanceID: id, Action: action, State: "pending", PreviousState: instance.State, CreatedAt: now, UpdatedAt: now}
	if err := repository.BeginNetworkRule(ctx, instance, node, rule, task, add); err != nil {
		return Task{}, err
	}
	if rule.Rule.Kind == "port" {
		defer s.invalidatePorts(node, instance)
	}
	dispatchTimeout := 35 * time.Second
	if rule.Rule.Kind == "domain" && add {
		dispatchTimeout = 95 * time.Second
	}
	if add && definition.LegacySystem {
		dispatchTimeout = 9 * time.Second
	}
	dispatchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dispatchTimeout)
	defer cancel()
	var nodeErr error
	rule.Rule.ControllerRuleID = rule.ID
	rule.Rule.ControllerTaskID = task.ID
	if add || rule.State != "inactive" {
		if add && rule.Location.LegacyPort {
			node = rule.Location.Apply(node)
		}
		nodeErr = client.ApplyNetworkRule(dispatchCtx, node, instance, rule.Rule, add)
	}
	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer persistCancel()
	if nodeErr != nil {
		var rejected interface{ Rejected() bool }
		if errors.Is(nodeErr, ErrInvalid) || (errors.As(nodeErr, &rejected) && rejected.Rejected()) {
			message := nodeTaskDiagnostic("节点拒绝了网络规则请求", nodeErr)
			if err := repository.FinishNetworkRule(persistCtx, task, false, message, s.Now().UTC()); err != nil {
				return Task{}, err
			}
			if add && errors.Is(nodeErr, domain.ErrPortOccupied) {
				return Task{}, domain.ErrPortOccupied
			}
		} else {
			message := nodeTaskDiagnostic("节点未返回可确认的网络规则结果", nodeErr)
			if err := s.repo.Unknown(persistCtx, task.ID, message, s.Now().UTC()); err != nil {
				return Task{}, err
			}
		}
	} else if err := repository.FinishNetworkRule(persistCtx, task, true, "", s.Now().UTC()); err != nil {
		return Task{}, err
	}
	return s.repo.Task(persistCtx, task.ID)
}
