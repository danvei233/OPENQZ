package master

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
)

const NATNetworkCIDR = "192.168.9.0/24"

// Only returned before any create task or address reservation exists.
var ErrStartupMemoryShortage = fmt.Errorf("%w: Hyper-V 启动内存不足", ErrConflict)

var natNetwork = netip.MustParsePrefix(NATNetworkCIDR)

// ValidNATAddress identifies addresses eligible for the shared router subnet.
func ValidNATAddress(address string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	return err == nil && natNetwork.Contains(ip)
}

func validateManualNATNetwork(network map[string]any) error {
	primary, _ := network["eth1"].(map[string]any)
	address, _ := primary["ip"].(string)
	if !ValidNATAddress(address) {
		return fmt.Errorf("%w: NAT 地址须在 %s 网段", ErrInvalid, NATNetworkCIDR)
	}
	// QZ NAT provisioning uses a single router address and a separate VPC NIC.
	for _, additional := range []any{primary["attachip"], network["otherip"]} {
		var empty bool
		switch list := additional.(type) {
		case nil:
			empty = true
		case []any:
			empty = len(list) == 0
		case []string:
			empty = len(list) == 0
		case []map[string]any:
			empty = len(list) == 0
		}
		if !empty {
			return fmt.Errorf("%w: NAT 模式仅分配一个主地址，VPC 地址使用第二张网卡", ErrInvalid)
		}
	}
	return nil
}

type NetworkAllocation struct {
	Mode              string `json:"mode"`
	PrimaryResourceID string `json:"primaryResourceId,omitempty"`
	PublicIPCount     *int   `json:"publicIPCount,omitempty"`
}

type ProvisioningIPCandidate struct {
	ID       string `json:"id"`
	IP       string `json:"ip"`
	PublicIP string `json:"publicIp,omitempty"`
}

type ProvisioningNetworkCandidates struct {
	CIDR             string                    `json:"cidr,omitempty"`
	Public           []ProvisioningIPCandidate `json:"public"`
	PublicAvailable  int                       `json:"publicAvailable"`
	PrivateAvailable int                       `json:"privateAvailable"`
	NATAvailable     int                       `json:"natAvailable"`
}

type provisioningNetworkRepository interface {
	ProvisioningNetworkCandidates(context.Context, Node) (ProvisioningNetworkCandidates, error)
	BeginWithNetworkAllocation(context.Context, Instance, Task, Node, NetworkAllocation) (Instance, error)
}

func (s *Service) ProvisioningNetworkCandidates(ctx context.Context, nodeID string) (ProvisioningNetworkCandidates, error) {
	if strings.TrimSpace(nodeID) == "" || len(nodeID) > 32 {
		return ProvisioningNetworkCandidates{}, ErrInvalid
	}
	node, err := s.repo.Node(ctx, nodeID)
	if err != nil {
		return ProvisioningNetworkCandidates{}, err
	}
	if disabledNode(node.Options) {
		return ProvisioningNetworkCandidates{}, fmt.Errorf("%w: 节点已停用", ErrConflict)
	}
	repo, ok := s.repo.(provisioningNetworkRepository)
	if !ok {
		return ProvisioningNetworkCandidates{}, fmt.Errorf("provisioning IP transaction unavailable")
	}
	return repo.ProvisioningNetworkCandidates(ctx, node)
}

func (s *Service) CreateWithNetworkAllocation(ctx context.Context, i Instance, osPassword, panelPassword string, requested NetworkAllocation) (Task, error) {
	if len(i.Network) > 0 {
		return Task{}, fmt.Errorf("%w: 请只选择地址池分配方式", ErrInvalid)
	}
	if len(requested.PrimaryResourceID) > 32 ||
		requested.Mode != "public" && requested.Mode != "nat" ||
		requested.Mode == "nat" && (requested.PrimaryResourceID != "" || requested.PublicIPCount != nil) {
		return Task{}, ErrInvalid
	}
	if count := requested.PublicIPCount; count != nil && (*count < 1 || *count > 4096) {
		return Task{}, ErrInvalid
	}
	if mode, exists := i.Configuration["is_nat"]; exists && mode != (requested.Mode == "nat") {
		return Task{}, fmt.Errorf("%w: 网络模式与地址池选择不一致", ErrInvalid)
	}
	return s.create(ctx, i, osPassword, panelPassword, &requested)
}
