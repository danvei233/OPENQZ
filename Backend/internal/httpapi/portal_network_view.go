package httpapi

import (
	"net"

	"openqz/internal/master"
)

func portalNetwork(network map[string]any) map[string]any {
	fields := func(nic map[string]any) map[string]any {
		out := make(map[string]any)
		for _, key := range []string{"ip", "public_ip", "gateway", "netmask", "dns1", "dns2"} {
			value, _ := nic[key].(string)
			if key == "netmask" && value == "" {
				value, _ = nic["mask"].(string)
			}
			if key == "public_ip" {
				if address := master.ConsoleAddress(value); address != "" {
					out[key] = address
				}
			} else if net.ParseIP(value) != nil {
				out[key] = value
			}
		}
		return out
	}
	visible := make(map[string]any)
	for _, key := range []string{"eth1", "eth2", "ipv4", "ipv6"} {
		nic, _ := network[key].(map[string]any)
		out := fields(nic)
		var attach []map[string]any
		if values, ok := nic["attachip"].([]any); ok {
			for _, value := range values {
				row, _ := value.(map[string]any)
				safe := fields(row)
				if safe["ip"] != nil || safe["public_ip"] != nil {
					attach = append(attach, safe)
				}
			}
		}
		if len(attach) > 0 {
			out["attachip"] = attach
		}
		if len(out) > 0 {
			visible[key] = out
		}
	}
	return visible
}
