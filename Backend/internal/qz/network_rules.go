package qz

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"openqz/internal/master"
)

// ApplyNetworkRule sends the rule to the QZ node or its forwarding service.
func (c *Client) ApplyNetworkRule(ctx context.Context, node master.Node, instance master.Instance, rule master.NetworkRule, add bool) error {
	if node.APIKey == "" || (node.Type != "kvm" && node.Type != "hyperv") {
		return master.ErrInvalid
	}
	var path string
	body := map[string]any{}
	switch rule.Kind {
	case "firewall":
		if node.Type == "kvm" {
			path = "/api/v1/vhost/removeNWVirtual"
			body = map[string]any{"host_name": instance.Name, "name": rule.Name}
			if add {
				path = "/api/v1/vhost/addNWVirtual"
				body["action"], body["type"], body["enable"] = rule.Method, rule.Direction, 1
				protocol := rule.Protocol
				if protocol == "ANY" {
					protocol = ""
				}
				body["proto"] = protocol
				if rule.Direction == "in" {
					body["source"], body["dport"] = rule.IP, rule.Port
				} else {
					body["dest"], body["sport"] = rule.IP, rule.Port
				}
			}
		} else {
			path = "/api/qzcloud/RemoveAclExtendedHyperV"
			body = map[string]any{"vm_name": instance.Name, "name": rule.Name}
			if add {
				path = "/api/qzcloud/AddAclExtendedHyperV"
				action, direction := "2", "2"
				if rule.Method == "accept" {
					action = "1"
				}
				if rule.Direction == "in" {
					direction = "1"
				}
				body["action"], body["direction"] = action, direction
				body["remoteIPAddress"], body["localPort"], body["protocol"], body["weight"] = rule.IP, rule.Port, rule.Protocol, rule.Priority
			}
		}
	case "port":
		body = map[string]any{"sport": rule.SourcePort, "dip": rule.DestinationIP}
		if node.Type == "kvm" {
			path = "/api/v1/vhost/delPort"
			if add {
				path = "/api/v1/vhost/addPort"
				body["dport"] = rule.DestinationPort
			}
			var err error
			node, err = forwardingNode(node, false)
			if err != nil {
				return err
			}
		} else {
			path = "/api/qzcloud/delPort"
			if add {
				path = "/api/qzcloud/addPort"
			}
			body["vm_name"], body["dport"] = instance.Name, rule.DestinationPort
		}
	case "domain":
		body = map[string]any{"domain": rule.Domain, "dip": rule.DestinationIP}
		if node.Type == "kvm" {
			path = "/api/v1/vhost/delDomain"
			if add {
				path = "/api/v1/vhost/addDomain"
			}
		} else {
			path = "/api/Forward/DelDomain"
			if add {
				path = "/api/Forward/AddDomain"
			}
			body["vm_name"] = instance.Name
			var err error
			node, err = forwardingNode(node, true)
			if err != nil {
				return err
			}
		}
	default:
		return master.ErrInvalid
	}
	_, err := c.post(ctx, node, path, body, "")
	return err
}

func forwardingNode(node master.Node, required bool) (master.Node, error) {
	address, _ := node.Options["forward_url"].(string)
	address = strings.TrimSpace(address)
	if address == "" {
		if required {
			return node, fmt.Errorf("%w: 请配置转发节点 API 地址", master.ErrInvalid)
		}
		return node, nil
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	target, err := url.Parse(address)
	if err != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") || target.User != nil {
		return node, fmt.Errorf("%w: 转发节点地址无效", master.ErrInvalid)
	}
	if target.Port() == "" {
		port := "8000"
		if !required {
			if original, err := url.Parse(node.URL); err == nil && original.Port() != "" {
				port = original.Port()
			}
		}
		target.Host = net.JoinHostPort(target.Hostname(), port)
	}
	node.URL = target.String()
	return node, nil
}
