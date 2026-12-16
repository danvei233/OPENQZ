package master

import (
	"context"
	"errors"
	"log/slog"
	"openqz/domain"
	"time"
)

type natProvisioningRepository interface {
	networkRuleRepository
	CompleteNATPortInitialization(context.Context, string, string, []string) error
	NamedBusinessID(context.Context, string, string) (string, error)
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
	ports := []struct{ name, destination string }{{"ssh", "22"}, {"远程桌面", "3389"}}
	if instance.ControllerHostID > 0 {
		node, err = s.portNode(ctx, node, instance)
		if err != nil {
			slog.Warn("NAT port range unavailable", "instance", instanceID, "error", err)
			return
		}
		if instance.OSType == "windows" {
			ports = ports[1:]
		} else {
			ports = ports[:1]
		}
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
