package master

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"openqz/domain"
)

type natProvisioningRepository interface {
	networkRuleRepository
	CompleteNATPortInitialization(context.Context, string, string, []string) error
	NamedBusinessID(context.Context, string, string) (string, error)
}

type loginPort struct{ name, destination string }

func systemLoginPort(osType string) loginPort {
	if strings.EqualFold(osType, "windows") {
		return loginPort{"远程桌面", "3389"}
	}
	return loginPort{"ssh", "22"}
}

// System mappings belong to a confirmed VM. Repeated callbacks reuse the
// same rule IDs; a dispatch with an uncertain result retains its port claim.
func (s *Service) initializeNATPorts(ctx context.Context, instanceID string) {
	repo, ok := s.repo.(natProvisioningRepository)
	if !ok {
		return
	}
	if _, ok := s.node.(NetworkRuleClient); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 22*time.Second)
	defer cancel()
	instance, err := s.repo.Instance(ctx, instanceID)
	if err != nil || instance.Network["_qz_initialize_nat_ports"] != true {
		return
	}
	node, err := s.repo.Node(ctx, instance.NodeID)
	if err != nil {
		return
	}
	ports := []loginPort{systemLoginPort("linux"), systemLoginPort("windows")}
	if instance.ControllerHostID > 0 {
		node, err = s.portNode(ctx, node, instance)
		if err != nil {
			slog.Warn("NAT port range unavailable", "instance", instanceID, "error", err)
			return
		}
		ports = []loginPort{systemLoginPort(instance.OSType)}
	}
	ids := make([]string, 0, len(ports))
	principal := Principal{Kind: "admin"}
	for _, port := range ports {
		ruleID, err := repo.NamedBusinessID(ctx, "nat-system-port", instanceID+"/"+port.destination)
		if err != nil {
			return
		}
		ids = append(ids, ruleID)
		existing, err := repo.NetworkRule(ctx, instanceID, ruleID)
		if err == nil {
			if existing.State == "ready" {
				continue
			}
			return
		}
		if !errors.Is(err, ErrNotFound) {
			return
		}
		candidates, err := s.availableNetworkPorts(ctx, node, instanceID, "", 20)
		if err != nil {
			return
		}
		applied := false
		for _, candidate := range candidates {
			task, err := s.changeInstanceNetworkRule(ctx, principal, instanceID, ruleID, NetworkRule{
				Kind: "port", Name: port.name, Protocol: "ALL", SourcePort: candidate,
				DestinationPort: port.destination, LegacySystem: true,
			}, true)
			if errors.Is(err, ErrConflict) {
				if existing, err := repo.NetworkRule(ctx, instanceID, ruleID); err == nil {
					applied = existing.State == "ready"
					break
				}
				if errors.Is(err, domain.ErrPortOccupied) {
					continue
				}
				break
			}
			applied = err == nil && task.State == "succeeded"
			break
		}
		if !applied {
			slog.Warn("NAT system port setup incomplete", "instance", instanceID, "destination_port", port.destination)
			return
		}
	}
	if err := repo.CompleteNATPortInitialization(ctx, instanceID, node.ID, ids); err != nil && !errors.Is(err, ErrConflict) {
		slog.Warn("NAT system port setup could not be finalized", "instance", instanceID)
	}
}

type managedLoginPortClient interface {
	CheckLoginPort(context.Context, Node, Instance, InstanceNetworkRule, string) error
	UpdateLoginPort(context.Context, Node, Instance, string, InstanceNetworkRule, string) error
}

type LoginPortChange struct {
	Previous              InstanceNetworkRule
	Name, DestinationPort string
}

// The busy instance locks out rule edits during reinstall. Rebuild the same
// plan from its ready rules after a restart, until Finish commits both changes.
func (s *Service) reinstallLoginPort(ctx context.Context, i Instance, task Task) (*LoginPortChange, error) {
	from, to := systemLoginPort(i.OSType), systemLoginPort(task.NextOSType)
	if !task.ManagedProvision || task.Action != "reinstall" || from == to {
		return nil, nil
	}
	repo, ok := s.repo.(networkRuleRepository)
	if !ok {
		return nil, ErrConflict
	}
	rows, err := repo.NetworkRules(ctx, i.ID)
	if err != nil {
		return nil, err
	}
	var source *InstanceNetworkRule
	var sources, targets int
	for _, row := range rows {
		r := row.Rule
		if row.State != "ready" || row.NodeID != i.NodeID || !r.LegacySystem || r.Kind != "port" || strings.EqualFold(r.Protocol, "udp") {
			continue
		}
		switch r.DestinationPort {
		case to.destination:
			targets++
		case from.destination:
			sources++
			source = &row
		}
	}
	// Imported instances may already have one system rule for each OS.
	if targets == 1 {
		return nil, nil
	}
	if targets > 1 || sources > 1 {
		return nil, fmt.Errorf("%w: 存在多条系统登录端口映射，请先核对网络规则", ErrConflict)
	}
	if source == nil {
		return nil, nil
	}
	if _, ok := s.node.(managedLoginPortClient); !ok {
		return nil, fmt.Errorf("%w: 控制器无法更新系统登录端口映射", ErrConflict)
	}
	return &LoginPortChange{Previous: *source, Name: to.name, DestinationPort: to.destination}, nil
}
