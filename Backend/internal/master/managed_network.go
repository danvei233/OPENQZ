package master

import (
	"context"
	"net/netip"
	"openqz/domain"
)

// Only the enrolled controller may supply the network policy; never trust the browser's pool.
type ManagedNetwork struct {
	ID                               int64
	Role, IPSource, NATPool, Gateway string
}
type placementReader interface {
	ProvisionNetwork(context.Context, int64, int64, string, string) (ManagedNetwork, error)
}

func ValidSubnet(cidr, gateway string) bool {
	p, e := netip.ParsePrefix(cidr)
	if e != nil || !p.Addr().Is4() || p != p.Masked() || p.Bits() < 8 || p.Bits() > 30 || !p.Addr().IsPrivate() {
		return false
	}
	if first := p.Addr().As4()[0]; first == 172 && p.Bits() < 12 || first == 192 && p.Bits() < 16 {
		return false
	}
	if gateway == "" {
		return true
	}
	a, e := netip.ParseAddr(gateway)
	return e == nil && p.Contains(a) && a != p.Addr() && p.Contains(a.Next())
}
func (s *Service) managedNetwork(ctx context.Context, n Node, host, network int64) (ManagedNetwork, error) {
	reader, ok := s.node.(placementReader)
	if !ok || host < 1 || network < 1 {
		return ManagedNetwork{}, domain.ErrPlacement
	}
	lineID, _ := n.Options["line_id"].(string)
	line, e := s.repo.Resource(ctx, "lines", lineID)
	if e != nil || line["disabled"] == true {
		return ManagedNetwork{}, domain.ErrPlacement
	}
	policy, e := reader.ProvisionNetwork(ctx, host, network, n.ID, n.Type)
	if e != nil {
		return ManagedNetwork{}, e
	}
	if policy.Role == "public" {
		return policy, nil
	}
	if policy.Role != "nat" {
		return ManagedNetwork{}, domain.ErrPlacement
	}
	if policy.IPSource == "line" {
		policy.NATPool, _ = line["natCidr"].(string)
		policy.Gateway, _ = line["natGateway"].(string)
		if policy.NATPool == "" {
			policy.NATPool = NATNetworkCIDR
		}
	}
	if !ValidSubnet(policy.NATPool, policy.Gateway) {
		return ManagedNetwork{}, domain.ErrSubnet
	}
	return policy, nil
}
func (s *Service) ManagedCandidates(ctx context.Context, nodeID string, host, network int64) (ProvisioningNetworkCandidates, error) {
	n, e := s.repo.Node(ctx, nodeID)
	if e != nil {
		return ProvisioningNetworkCandidates{}, e
	}
	if disabledNode(n.Options) {
		return ProvisioningNetworkCandidates{}, ErrConflict
	}
	policy, e := s.managedNetwork(ctx, n, host, network)
	if e != nil {
		return ProvisioningNetworkCandidates{}, e
	}
	n.AllocationNetwork = policy
	repo, ok := s.repo.(provisioningNetworkRepository)
	if !ok {
		return ProvisioningNetworkCandidates{}, ErrConflict
	}
	return repo.ProvisioningNetworkCandidates(ctx, n)
}
