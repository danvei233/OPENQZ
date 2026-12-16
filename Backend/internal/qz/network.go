package qz

import (
	"context"
	"strings"

	"openqz/internal/master"
)

func (c *Client) resetNetwork(ctx context.Context, node master.Node, instance master.Instance) (master.NodeResult, error) {
	primary := object(instance.Network["eth1"])
	if strings.TrimSpace(toString(value(primary, "ip", ""))) == "" {
		return master.NodeResult{}, nodeError{message: "实例缺少主 IP 配置", diagnostic: "请求未下发：实例缺少主 IP 配置", rejected: true}
	}

	network := make([]map[string]any, 0, 2)
	for _, name := range []string{"eth1", "eth2"} {
		nic := object(instance.Network[name])
		item := map[string]any{
			"ip": value(nic, "ip", ""), "netmask": value(nic, "netmask", ""),
			"gateway": "", "mac": value(nic, "mac", ""),
			"otherip": "",
		}
		if name == "eth1" {
			item["gateway"] = value(nic, "gateway", "")
			item["dns1"] = value(nic, "dns1", value(node.Options, "dns1", ""))
			item["dns2"] = value(nic, "dns2", value(node.Options, "dns2", ""))
			item["attachip"] = value(nic, "attachip", []any{})
			var ips []string
			if attachments, ok := nic["attachip"].([]any); ok {
				for _, entry := range attachments {
					if ip := toString(object(entry)["ip"]); ip != "" {
						ips = append(ips, ip)
					}
				}
			}
			item["otherip"] = strings.Join(ips, ",")
		}
		network = append(network, item)
	}
	path := "/api/v1/vhost/resetIPVirtual"
	if node.Type == "hyperv" {
		path = "/api/qzcloud/ResetNetwork"
	}
	_, err := c.post(ctx, node, path, map[string]any{"vm_name": instance.Name, "network": network}, "")
	if err != nil {
		return master.NodeResult{}, err
	}
	return master.NodeResult{State: instance.State}, nil
}

func toString(value any) string {
	text, _ := value.(string)
	return text
}

func (c *Client) setInstanceIPs(ctx context.Context, node master.Node, instance master.Instance) (master.NodeResult, error) {
	primary := object(instance.Network["eth1"])
	ip := toString(primary["ip"])
	if strings.TrimSpace(ip) == "" {
		return master.NodeResult{}, nodeError{message: "实例缺少主 IP 配置", diagnostic: "请求未下发：实例缺少主 IP 配置", rejected: true}
	}
	addresses := []string{ip}
	if attachments, ok := primary["attachip"].([]any); ok {
		for _, entry := range attachments {
			if address := toString(object(entry)["ip"]); address != "" {
				addresses = append(addresses, address)
			}
		}
	}
	path := "/api/v1/vhost/updateIpsetVirtual"
	body := map[string]any{"host_name": instance.Name, "ip": strings.Join(addresses, ",")}
	if node.Type == "hyperv" {
		path = "/api/qzcloud/UpdateOrAddIpHyperVBat"
		body = map[string]any{"vm_name": instance.Name, "ip": addresses}
	}
	if _, err := c.post(ctx, node, path, body, ""); err != nil {
		return master.NodeResult{}, err
	}
	return master.NodeResult{State: instance.State}, nil
}
