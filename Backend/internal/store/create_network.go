package store

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

const provisioningIPTransactionKey = "_provisioning_ip_transaction"

var ipResourceKinds = []string{"public-ips", "private-ips", "nat-ips"}

type provisioningAddress struct {
	row                resourceRow
	nic                map[string]any
	legacyOrder        uint64
	generatedAvailable int
}

func unusedAddress(data map[string]any) bool {
	return (data["used"] == nil || data["used"] == false) &&
		(data["instanceId"] == nil || data["instanceId"] == "") &&
		(data["pendingTask"] == nil || data["pendingTask"] == "")
}

func addressField(data map[string]any, key string) string {
	value, _ := data[key].(string)
	return strings.TrimSpace(value)
}

func validIPv4(address string) bool {
	ip, err := netip.ParseAddr(address)
	return err == nil && ip.Is4()
}

func validIPv4Mask(address string) bool {
	ip := net.ParseIP(address).To4()
	if ip == nil {
		return false
	}
	_, bits := net.IPMask(ip).Size()
	return bits == 32
}

func provisioningStock(tx *gorm.DB, node master.Node) (map[string][]provisioningAddress, error) {
	poolID := addressField(node.Options, "ip_pool_id")
	var resources []resourceRow
	if err := tx.Where("kind IN ?", ipResourceKinds).Order("id").Find(&resources).Error; err != nil {
		return nil, err
	}
	blocked := make(map[string]bool)
	for _, r := range resources {
		if !unusedAddress(r.domain()) {
			blocked[r.Identity] = true
		}
	}
	var claims []string
	if err := tx.Model(&ipClaimRow{}).Pluck("address", &claims).Error; err != nil {
		return nil, err
	}
	for _, ip := range claims {
		blocked[ip] = true
	}
	// Older instances may predate the claims table.
	var instances []instanceRow
	if err := tx.Select("network_json").Where("state <> ?", "failed").Find(&instances).Error; err != nil {
		return nil, err
	}
	for _, i := range instances {
		ips, err := networkAddresses(decode(i.NetworkJSON))
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			blocked[ip] = true
		}
	}
	stock := make(map[string][]provisioningAddress)
	policy := node.AllocationNetwork
	if policy.NATPool != "" && (policy.NATPool != master.NATNetworkCIDR || policy.Gateway != "") {
		prefix, err := netip.ParsePrefix(policy.NATPool)
		if err != nil || !master.ValidSubnet(policy.NATPool, policy.Gateway) {
			return nil, master.ErrInvalid
		}
		gateway := policy.Gateway
		if gateway == "" {
			gateway = prefix.Addr().Next().String()
		}
		mask := net.IP(net.CIDRMask(prefix.Bits(), 32)).String()
		// Explicit inventory always owns its addresses. Never take a reserved public/private address.
		for _, r := range resources {
			if r.Kind != "nat-ips" {
				blocked[r.Identity] = true
			}
		}
		available := (1 << (32 - prefix.Bits())) - 3 // network, broadcast and gateway
		for address := range blocked {
			ip, e := netip.ParseAddr(address)
			if e == nil && prefix.Contains(ip) && ip != prefix.Addr() && prefix.Contains(ip.Next()) && address != gateway {
				available--
			}
		}
		for ip := prefix.Addr().Next(); prefix.Contains(ip.Next()); ip = ip.Next() {
			address := ip.String()
			if address == gateway || blocked[address] {
				continue
			}
			stock["nat-ips"] = append(stock["nat-ips"], provisioningAddress{generatedAvailable: available, row: resourceRow{Identity: address}, nic: map[string]any{"ip": address, "gateway": gateway, "netmask": mask, "poolCidr": policy.NATPool}})
			break
		}
	}
	for _, r := range resources {
		data := r.domain()
		if r.Kind == "nat-ips" && policy.NATPool != "" && (policy.NATPool != master.NATNetworkCIDR || policy.Gateway != "") {
			continue
		}
		if blocked[r.Identity] || !validIPv4(r.Identity) ||
			r.Kind == "nat-ips" && !master.ValidNATAddress(r.Identity) ||
			r.Kind != "nat-ips" && (poolID == "" || data["poolId"] != poolID) {
			continue
		}
		mask, gateway := addressField(data, "netmask"), addressField(data, "gateway")
		if !validIPv4Mask(mask) || (r.Kind != "private-ips" && !validIPv4(gateway)) {
			continue
		}
		nic := map[string]any{"ip": r.Identity, "netmask": mask, "gateway": gateway, "mac": addressField(data, "mac")}
		if alias := addressField(data, "bindIp"); validIPv4(alias) && alias != r.Identity {
			nic["public_ip"] = alias
		}
		order, _ := data["_legacy_ip_order"].(float64)
		stock[r.Kind] = append(stock[r.Kind], provisioningAddress{row: r, nic: nic, legacyOrder: uint64(order)})
	}
	for _, items := range stock {
		// Production IDs were reassigned separately from the source stock order.
		sort.SliceStable(items, func(i, j int) bool {
			a, b := items[i].legacyOrder, items[j].legacyOrder
			return a != 0 && (b == 0 || a < b)
		})
	}
	return stock, nil
}

func (s *Store) ProvisioningNetworkCandidates(ctx context.Context, node master.Node) (master.ProvisioningNetworkCandidates, error) {
	var result master.ProvisioningNetworkCandidates
	stock, err := provisioningStock(s.db.WithContext(ctx), node)
	if err != nil {
		return result, translate(err)
	}
	result.CIDR = node.AllocationNetwork.NATPool
	result.Public = make([]master.ProvisioningIPCandidate, 0, len(stock["public-ips"]))
	for _, address := range stock["public-ips"] {
		result.Public = append(result.Public, master.ProvisioningIPCandidate{
			ID: address.row.ID, IP: address.row.Identity, PublicIP: addressField(address.nic, "public_ip"),
		})
	}
	result.PublicAvailable, result.PrivateAvailable, result.NATAvailable = len(result.Public), len(stock["private-ips"]), len(stock["nat-ips"])
	if nat := stock["nat-ips"]; len(nat) > 0 && nat[0].generatedAvailable > 0 {
		result.NATAvailable = nat[0].generatedAvailable
	}
	return result, nil
}

func (s *Store) BeginWithNetworkAllocation(ctx context.Context, instance master.Instance, task master.Task, node master.Node, requested master.NetworkAllocation) (master.Instance, error) {
	err := s.begin(ctx, &instance, task, true, master.Principal{Kind: "admin"}, func(tx *gorm.DB) (map[string]resourceRow, error) {
		return allocateProvisioningIPs(tx, &instance, node, requested)
	})
	return instance, err
}

func allocateProvisioningIPs(tx *gorm.DB, instance *master.Instance, node master.Node, requested master.NetworkAllocation) (map[string]resourceRow, error) {
	// NAT stock is shared between nodes. Acquire the allocation lock before
	// taking an inventory snapshot. Use a write so SQLite serializes writers too.
	if err := tx.Model(&settingRow{}).Where(&settingRow{Key: provisioningIPTransactionKey}).
		UpdateColumn("value_json", gorm.Expr("value_json")).Error; err != nil {
		return nil, err
	}
	var current nodeRow
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", node.ID).First(&current).Error; err != nil {
		return nil, err
	}
	if current.Type != node.Type || current.URL != node.URL ||
		node.UpdatedAt != nil && (current.UpdatedAt == nil || !node.UpdatedAt.Equal(*current.UpdatedAt)) {
		return nil, fmt.Errorf("%w: 节点配置已变更，请重新加载", master.ErrConflict)
	}
	if node.AllocationNetwork.ID > 0 {
		var binding managedHost
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND node_id = ? AND line_id = ? AND platform = ? AND revoked_at IS NULL", instance.ControllerHostID, node.ID, addressField(decode(current.OptionsJSON), "line_id"), node.Type).Take(&binding).Error; err != nil {
			return nil, master.ErrConflict
		}
	}
	if addressField(decode(current.OptionsJSON), "ip_pool_id") == "" && node.AllocationNetwork.NATPool == "" {
		return nil, fmt.Errorf("%w: 节点未配置 IP 池", master.ErrConflict)
	}
	stock, err := provisioningStock(tx, node)
	if err != nil {
		return nil, err
	}
	managed := instance.ControllerHostID > 0
	if !managed && len(stock["private-ips"]) == 0 {
		return nil, fmt.Errorf("%w: 节点 IP 池没有可用管理 IPv4", master.ErrConflict)
	}
	primaryKind := "public-ips"
	if requested.Mode == "nat" {
		primaryKind = "nat-ips"
	}
	managementChoices := stock["private-ips"]
	onlyManagementIP := ""
	if !managed && len(managementChoices) == 1 {
		onlyManagementIP = managementChoices[0].row.Identity
	}
	var primary provisioningAddress
	for _, address := range stock[primaryKind] {
		if address.row.Identity != onlyManagementIP && (requested.PrimaryResourceID == "" || requested.PrimaryResourceID == address.row.ID) {
			primary = address
			break
		}
	}
	if primary.row.Identity == "" {
		var cause string
		switch {
		case requested.PrimaryResourceID != "":
			cause = "所选 IPv4 已被占用或已移出节点 IP 池"
		case requested.Mode == "nat":
			cause = "NAT 池没有可用共享 IPv4"
		default:
			cause = "节点 IP 池没有可用独立 IPv4"
		}
		return nil, fmt.Errorf("%w: %s", master.ErrConflict, cause)
	}
	selected := map[string]resourceRow{primary.row.Identity: primary.row}
	var attachments, other []any
	if requested.PublicIPCount != nil {
		// Preserve at least one management address when public/private inventory
		// overlaps, without giving up a usable requested primary address.
		for _, item := range managementChoices {
			if item.row.Identity != primary.row.Identity {
				onlyManagementIP = item.row.Identity
				break
			}
		}
		for _, address := range stock["public-ips"] {
			if len(selected) >= *requested.PublicIPCount {
				break
			}
			if address.row.Identity == primary.row.Identity || address.row.Identity == onlyManagementIP {
				continue
			}
			selected[address.row.Identity] = address.row
			attachments = append(attachments, map[string]any{"ip": address.row.Identity, "mask": address.nic["netmask"]})
			other = append(other, address.row.Identity)
		}
		if len(selected) < *requested.PublicIPCount {
			return nil, fmt.Errorf("%w: 节点 IP 池的独立 IPv4 数量不足", master.ErrConflict)
		}
	}
	var management provisioningAddress
	for _, address := range stock["private-ips"] {
		if _, used := selected[address.row.Identity]; !used {
			management = address
			break
		}
	}
	if !managed && management.row.ID == "" {
		return nil, fmt.Errorf("%w: 节点 IP 池没有可用且互异的管理 IPv4", master.ErrConflict)
	}
	for _, key := range []string{"dns1", "dns2"} {
		if value := addressField(node.Options, key); value != "" {
			primary.nic[key] = value
		}
	}
	if len(attachments) != 0 {
		primary.nic["attachip"] = attachments
	}
	if node.AllocationNetwork.NATPool != "" {
		primary.nic["poolCidr"] = node.AllocationNetwork.NATPool
	}
	instance.Network["eth1"] = primary.nic
	if managed {
		// The new controller generates its own MAC. Management travels over
		// the Guest channel, so a second address must not be reserved.
		delete(primary.nic, "mac")
	} else {
		selected[management.row.Identity] = management.row
		instance.Network["eth2"] = management.nic
	}
	if requested.Mode == "nat" {
		instance.Network["_qz_initialize_nat_ports"] = true
	}
	if len(other) != 0 {
		instance.Network["otherip"] = other
	}
	if managed && primary.row.ID == "" {
		return nil, nil
	} // reserveInstanceIPs locks any matching inventory and claims the generated IP.
	return selected, nil
}

func selectedProvisioningAddress(tx *gorm.DB, previous resourceRow) ([]resourceRow, error) {
	var current resourceRow
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND data_json = ?", previous.ID, previous.DataJSON).First(&current).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, master.ErrConflict
		}
		return nil, err
	}
	return []resourceRow{current}, nil
}
