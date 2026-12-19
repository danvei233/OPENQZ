package lightboat

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"openqz/internal/master"
)

func (s *Service) recovery(ctx context.Context, i master.Instance, action string, f url.Values) (any, error) {
	kind, op, _ := strings.Cut(action, "_")
	if kind == "backups" {
		kind = "backup"
	}
	if op == "list" {
		points, err := s.core.RecoveryPoints(ctx, admin, i.ID, kind)
		if err != nil {
			return nil, err
		}
		out := make([]row, 0, len(points))
		for _, p := range points {
			// The billing console uses a lifecycle enum, not a ready boolean.
			state := recoveryState[p.State]
			out = append(out, row{"id": number(p.ID), "virtuals_id": s.ids["instance"].public(i.ID), "name": cmp.Or(p.Label, p.Name), "state": state, "created_at": p.CreatedAt.In(zone).Format(time.DateTime), "created_at_unix": p.CreatedAt.Unix()})
		}
		return out, nil
	}
	id := f.Get("id")
	if op != "add" && !master.ValidBusinessID(id) {
		return nil, invalid("请指定快照或备份编号 id")
	}
	return task(s.core.ManageRecoveryPoint(ctx, admin, i.ID, kind, map[string]string{"add": "create", "del": "remove", "restore": "restore"}[op], id))
}

var recoveryState = map[string]int{
	"creating": 1, "ready": 2, "failed": 3, "restoring": 4, "deleting": 5,
}

func (s *Service) network(ctx context.Context, i master.Instance, action string, f url.Values) (any, error) {
	switch action {
	case "findport":
		ports, e := s.core.AvailableInstancePorts(ctx, admin, i.ID, f.Get("keywords"), 20)
		if e != nil {
			return nil, e
		}
		out := make([]int, 0, len(ports))
		for _, p := range ports {
			out = append(out, number(p))
		}
		return out, nil
	case "add_port_host":
		return task(s.core.AddInstanceNetworkRule(ctx, admin, i.ID, master.NetworkRule{Kind: "port", Name: f.Get("name"), SourcePort: f.Get("sport"), DestinationPort: f.Get("dport")}))
	case "security_acl_add":
		dir := strings.ToLower(strings.TrimSpace(f.Get("direction")))
		switch dir {
		case "1", "ingress", "inbound":
			dir = "in"
		case "2", "egress", "outbound":
			dir = "out"
		}
		method := strings.ToLower(strings.TrimSpace(f.Get("method")))
		switch method {
		case "allow", "allowed":
			method = "accept"
		case "deny", "denied", "reject":
			method = "drop"
		}
		protocol := strings.ToUpper(strings.TrimSpace(f.Get("protocol")))
		if protocol == "ALL" || protocol == "" {
			protocol = "ANY"
		}
		return task(s.core.AddInstanceNetworkRule(ctx, admin, i.ID, master.NetworkRule{Kind: "firewall", Direction: dir, Method: method, Protocol: protocol, Port: cmp.Or(f.Get("port"), "ANY"), IP: cmp.Or(f.Get("ip"), "ANY"), Priority: cmp.Or(f.Get("priority"), "100")}))
	case "security_acl_list", "nat_acl_list", "security_acl_del", "remove_port_host":
	default:
		return nil, master.ErrNotFound
	}
	kind := "port"
	if strings.HasPrefix(action, "security_") {
		kind = "firewall"
	}
	data, e := s.core.InstanceNetworkRules(ctx, admin, i.ID)
	if e != nil {
		return nil, e
	}
	rules := data["rules"].([]master.InstanceNetworkRule)
	out := []row{}
	remove := !strings.HasSuffix(action, "_list")
	for _, r := range rules {
		v := r.Rule
		if v.Kind != kind {
			continue
		}
		if remove {
			if r.ID != f.Get("id") {
				continue
			}
			if v.LegacySystem {
				return nil, master.ErrForbidden
			}
			return task(s.core.RemoveInstanceNetworkRule(ctx, admin, i.ID, r.ID))
		}
		item := row{"id": number(r.ID), "host_id": s.ids["instance"].public(i.ID), "state": r.State, "name": v.Name}
		if kind == "port" {
			item["sport"], item["dport"], item["ip"], item["sys"] = v.SourcePort, number(v.DestinationPort), v.DestinationIP, v.LegacySystem
		} else {
			item["direction"] = cmp.Or(map[string]string{"in": "In", "out": "Out"}[v.Direction], v.Direction)
			item["method"] = cmp.Or(map[string]string{"accept": "allowed", "drop": "denied"}[v.Method], v.Method)
			item["protocol"], item["port"], item["ip"], item["priority"] = v.Protocol, v.Port, v.IP, number(v.Priority)
		}
		out = append(out, item)
	}
	if remove {
		return nil, master.ErrNotFound
	}
	return out, nil
}
func (s *Service) monitor(ctx context.Context, i master.Instance) (any, error) {
	m, e := s.core.PortalOperation(ctx, admin, i.ID, "monitor", nil)
	if e != nil {
		return nil, e
	}
	out := row{}
	for key, alt := range map[string]string{"CpuStats": "cpu", "MemoryStats": "memory", "StorageStats": "storage"} {
		v, _ := strconv.ParseFloat(cmp.Or(text(m[key]), text(m[alt])), 64)
		out[key] = v
	}
	if net, ok := m["NetworkStats"].(row); ok {
		out["NetworkStats"] = row{"BytesReceivedPersec": number(net["BytesReceivedPersec"]), "BytesSentPersec": number(net["BytesSentPersec"])}
	} else {
		out["NetworkStats"] = m["NetworkStats"]
	}
	return out, nil
}
