package managednode

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"openqz/domain"
	"openqz/internal/master"
)

func (c *Client) ProvisionNetwork(ctx context.Context, host, network int64, node, platform string) (master.ManagedNetwork, error) {
	hub, ok := c.Hub.(interface {
		CheckPlacement(context.Context, int64, string, string) error
	})
	if !ok {
		return master.ManagedNetwork{}, domain.ErrPlacement
	}
	if err := hub.CheckPlacement(ctx, host, node, platform); err != nil {
		return master.ManagedNetwork{}, err
	}
	var catalog []master.ManagedNetwork
	if err := c.call(ctx, host, 0, "network.catalog", "", nil, &catalog); err != nil {
		return master.ManagedNetwork{}, fmt.Errorf("%w：读取虚拟网络失败，请检查控制器连接", master.ErrConflict)
	}
	for _, v := range catalog {
		if v.ID == network {
			return v, nil
		}
	}
	return master.ManagedNetwork{}, domain.ErrPlacement
}

func normalizedMAC(value string) string {
	return strings.ToLower(strings.NewReplacer(":", "", "-", "").Replace(value))
}

func (c *Client) applyNetwork(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return master.NodeResult{}, err
	}
	var observed observation
	if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
		return master.NodeResult{}, err
	}
	changes, err := networkChanges(node, instance, observed)
	if err != nil {
		return master.NodeResult{}, err
	}
	for _, change := range changes {
		key := op.TaskID + "/" + strconv.FormatInt(change["attachmentId"].(int64), 10)
		if err := c.call(ctx, hostID, instanceID, "network.apply", key, change, nil); err != nil {
			return master.NodeResult{}, err
		}
	}
	return master.NodeResult{State: instance.State}, nil
}

func networkChanges(node master.Node, instance master.Instance, observed observation) ([]map[string]any, error) {
	var changes []map[string]any
	for _, key := range []string{"eth1", "eth2"} {
		nic, _ := instance.Network[key].(map[string]any)
		ip, _ := nic["ip"].(string)
		if ip == "" {
			continue
		}
		address, err := netip.ParseAddr(ip)
		maskText, _ := nic["netmask"].(string)
		mask := net.ParseIP(maskText).To4()
		if err != nil || !address.Is4() || mask == nil {
			return nil, failure("实例网络地址或掩码无效: " + key)
		}
		ones, bits := net.IPMask(mask).Size()
		if bits != 32 || ones == 0 {
			return nil, failure("实例网络掩码无效: " + key)
		}
		mac, _ := nic["mac"].(string)
		var attachmentID int64
		for _, enrolled := range observed.NICs {
			if (normalizedMAC(mac) != "" && normalizedMAC(mac) == normalizedMAC(enrolled.MAC)) || (mac == "" && managedNIC(instance) == enrolled.ID && enrolled.ID > 0) {
				if enrolled.Role != "" && ((key == "eth2" && enrolled.Role != "vpc") || (key == "eth1" && enrolled.Role == "vpc")) {
					return nil, failure("实例网卡角色与分配地址不匹配: " + key + " / " + enrolled.Role)
				}
				if attachmentID != 0 {
					return nil, failure("实例网卡 MAC 存在重复绑定: " + key)
				}
				attachmentID = enrolled.ID
			}
		}
		if attachmentID <= 0 {
			return nil, failure("实例网卡 MAC 与宿主机绑定不匹配: " + key)
		}
		change := map[string]any{"attachmentId": attachmentID, "cidr": fmt.Sprintf("%s/%d", address, ones)}
		if key == "eth1" {
			change["gateway"], _ = nic["gateway"].(string)
			var dns []string
			for _, name := range []string{"dns1", "dns2"} {
				server, _ := nic[name].(string)
				if server == "" {
					server, _ = node.Options[name].(string)
				}
				if server != "" {
					dns = append(dns, server)
				}
			}
			change["dns"] = dns
		}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		return nil, failure("实例缺少已配置的静态网络地址")
	}
	return changes, nil
}
