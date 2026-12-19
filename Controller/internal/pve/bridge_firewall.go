package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

// Bridge mode is opt-in. It never changes cluster switches, host policy or
// PVE-owned chains. Each atomic nft batch is scoped to a single VM UUID.
func (p *Provider) RestoreBridgeFirewall(ctx context.Context, ledger *hyperv.Ledger) error {
	p.ledger = ledger
	if !p.cfg.BridgeFirewall {
		return nil
	}
	for _, m := range p.allMachines() {
		fw := vmFirewall{p: p, m: m}
		rules, err := fw.committed(ctx)
		if err != nil {
			return err
		}
		if len(rules) > 0 {
			if err = fw.applyBridge(ctx, rules); err != nil {
				return fmt.Errorf("恢复虚拟机 %d 的网桥防火墙：%w", m.VMID, err)
			}
		}
	}
	return nil
}

func (fw vmFirewall) committed(ctx context.Context) ([]firewallRule, error) {
	rows, err := fw.p.ledger.FirewallReceipts(ctx, fw.m.UUID)
	if err != nil {
		return nil, err
	}
	var out []firewallRule
	for _, row := range rows {
		var rules []firewallRule
		if err = json.Unmarshal([]byte(row), &rules); err != nil {
			return nil, err
		}
		for _, rule := range rules {
			if rule["bridgeMAC"] == "" {
				return nil, errors.New("请先在原防火墙模式下移除已有规则")
			}
		}
		out = append(out, rules...)
	}
	return out, nil
}

// The service serializes mutations per instance and writes the receipt only
// after kernel acceptance. Rebuild from that same ledger on every change.
func (fw vmFirewall) bridgeChange(ctx context.Context, c config, q firewallRequest, op string) (json.RawMessage, error) {
	rules, err := fw.committed(ctx)
	if err != nil {
		return nil, err
	}
	if op == "firewall.delete" {
		if len(q.Entries) == 0 {
			return nil, errFirewallChanged
		}
		for _, want := range q.Entries {
			rules = slices.DeleteFunc(rules, func(r firewallRule) bool { return maps.Equal(r, want) })
		}
		return json.RawMessage("true"), fw.applyBridge(ctx, rules)
	}
	added, err := fw.bindRules(c, q)
	if err != nil {
		return nil, err
	}
	if err = fw.applyBridge(ctx, append(rules, added...)); err != nil {
		return nil, err
	}
	return encode(added)
}

func (fw vmFirewall) applyBridge(ctx context.Context, rules []firewallRule) error {
	c, err := fw.p.config(ctx, fw.m)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(fw.m.UUID)
	if err != nil {
		return domain.ErrPVEIdentity
	}
	table := "oqz_" + strings.ReplaceAll(id.String(), "-", "")
	var batch strings.Builder
	fmt.Fprintf(&batch, "add table bridge %s\ndelete table bridge %s\n", table, table)
	if len(rules) > 0 {
		fmt.Fprintf(&batch, "table bridge %s {\n", table)
		type ordered struct {
			weight int
			line   string
		}
		chains := map[string][]ordered{}
		for _, r := range rules {
			tag, owned := strings.CutPrefix(r["comment"], "openqz:"+fw.m.UUID+":")
			priority, nonce, _ := strings.Cut(tag, ":")
			weight, e := strconv.ParseUint(priority, 10, 16)
			if !owned || uuid.Validate(nonce) != nil || e != nil || weight == 0 {
				return errFirewallChanged
			}
			line, e := fw.bridgeLine(c, r)
			if e != nil {
				return e
			}
			chains[r["type"]] = append(chains[r["type"]], ordered{int(weight), line})
		}
		for _, dir := range []string{"in", "out"} {
			lines := chains[dir]
			if len(lines) == 0 {
				continue
			}
			hook := map[string]string{"in": "postrouting", "out": "prerouting"}[dir]
			fmt.Fprintf(&batch, " chain vm_%s {\n  type filter hook %s priority -150; policy accept;\n", dir, hook)
			slices.SortStableFunc(lines, func(a, b ordered) int { return b.weight - a.weight })
			for _, item := range lines {
				fmt.Fprintf(&batch, "  %s\n", item.line)
			}
			batch.WriteString(" }\n")
		}
		batch.WriteString("}\n")
	}
	if _, err = fw.p.run(ctx, "nft", batch.String()); err != nil {
		return errors.New("网桥防火墙规则未生效，请检查宿主机 nftables 和 bridge 支持")
	}
	return nil
}

func (fw vmFirewall) bridgeLine(c config, r firewallRule) (string, error) {
	key := r["iface"]
	raw := c.text(key)
	_, mac, ok := strings.Cut(strings.Split(raw, ",")[0], "=")
	if !ok || !netKey.MatchString(key) || !strings.EqualFold(strings.ReplaceAll(mac, ":", ""), r["bridgeMAC"]) || option(raw, "bridge") != r["bridgeSwitch"] {
		return "", domain.ErrPVESlot
	}
	iface, field, remote := "oifname", "saddr", r["source"]
	if r["type"] == "out" {
		iface, field, remote = "iifname", "daddr", r["dest"]
	} else if r["type"] != "in" {
		return "", errFirewallChanged
	}
	line := fmt.Sprintf("%s \"tap%di%s\"", iface, fw.m.VMID, key[3:])
	if remote != "" {
		prefix, e := netip.ParsePrefix(remote)
		if e != nil {
			addr, e := netip.ParseAddr(remote)
			if e != nil || addr.Zone() != "" {
				return "", errFirewallChanged
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		family := "ip"
		if prefix.Addr().Is6() {
			family = "ip6"
		}
		line += " " + family + " " + field + " " + prefix.Masked().String()
	} else {
		line += " ether type { ip, ip6 }"
	}
	proto := r["proto"]
	switch proto {
	case "", "icmp", "ipv6-icmp", "tcp", "udp":
	default:
		return "", errFirewallChanged
	}
	if port := r["dport"]; port != "" {
		p, e := strconv.ParseUint(port, 10, 16)
		if e != nil || p == 0 || (proto != "tcp" && proto != "udp") {
			return "", errFirewallChanged
		}
		line += fmt.Sprintf(" %s dport %d", proto, p)
	} else if proto != "" {
		line += " meta l4proto " + proto
	}
	verdict := map[string]string{"DROP": "drop", "ACCEPT": "accept"}[r["action"]]
	if verdict == "" {
		return "", errFirewallChanged
	}
	return line + " counter " + verdict, nil
}
