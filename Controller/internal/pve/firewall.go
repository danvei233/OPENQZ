package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

// The shared service validates addresses, protocols, ports and priority, then
// stores the provider's exact entries against the instance and rule ID.
type firewallRequest struct {
	VMID, Direction, Action, Protocol, Port, IP string
	Weight                                      uint16
	NICs                                        []hyperv.NICBinding
	Entries                                     []firewallRule
}

type firewallRule map[string]string

func (p *Provider) firewall(ctx context.Context, op string, payload any) (json.RawMessage, error) {
	var q firewallRequest
	if err := decode(payload, &q); err != nil {
		return nil, err
	}
	m, ok := p.machine(q.VMID)
	if !ok {
		return nil, domain.ErrPVEIdentity
	}
	c, err := p.config(ctx, m)
	if err != nil {
		return nil, err
	}
	fw := vmFirewall{p: p, m: m, path: fmt.Sprintf("/nodes/%s/qemu/%d/firewall/", p.cfg.Node, m.VMID)}
	if p.cfg.BridgeFirewall {
		return fw.bridgeChange(ctx, c, q, op)
	}
	if op == "firewall.delete" {
		if len(q.Entries) == 0 {
			return nil, errors.New("缺少 PVE 防火墙规则回执")
		}
		return json.RawMessage("true"), fw.remove(ctx, q.Entries, false)
	}
	entries, err := fw.entries(ctx, c, q)
	if err != nil {
		return nil, err
	}
	fw.nics = make(map[string]string, len(entries))
	for _, rule := range entries {
		fw.nics[rule["iface"]] = c.text(rule["iface"])
	}
	for i, rule := range entries {
		if err := fw.add(ctx, rule, q.Weight); err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			return nil, errors.Join(err, fw.remove(cleanup, entries[:i+1], true))
		}
	}
	return encode(entries)
}

type vmFirewall struct {
	p    *Provider
	m    Machine
	path string
	nics map[string]string
}

func (fw vmFirewall) entries(ctx context.Context, c config, q firewallRequest) ([]firewallRule, error) {
	for _, level := range []struct{ path, name string }{{"/cluster/firewall/options", "数据中心（集群）"}, {fw.path + "options", "目标虚拟机"}} {
		var opts config
		if err := fw.p.read(ctx, level.path, &opts, false); err != nil {
			return nil, fmt.Errorf("读取 PVE %s防火墙选项: %w", level.name, err)
		}
		if opts["enable"] != true && opts["enable"] != float64(1) && opts["enable"] != "1" {
			return nil, fmt.Errorf("PVE %s防火墙未开启，请管理员核对已有规则和默认策略后，在「%s → 防火墙 → 选项」启用防火墙，再检查目标虚拟机和网卡开关", level.name, level.name)
		}
	}
	return fw.bindRules(c, q)
}

func (fw vmFirewall) bindRules(c config, q firewallRequest) ([]firewallRule, error) {
	direction := map[string]string{"Inbound": "in", "Outbound": "out"}[q.Direction]
	action := map[string]string{"Allow": "ACCEPT", "Deny": "DROP"}[q.Action]
	proto, ok := map[string]string{"TCP": "tcp", "UDP": "udp", "1": "icmp", "58": "ipv6-icmp", "ANY": ""}[q.Protocol]
	if !ok || action == "" || direction == "" || q.Weight == 0 || len(q.NICs) == 0 {
		return nil, errors.New("无效的 PVE 防火墙参数")
	}
	var entries []firewallRule
	for _, nic := range q.NICs {
		iface := ""
		for k := range c {
			if !netKey.MatchString(k) {
				continue
			}
			_, mac, ok := strings.Cut(strings.Split(c.text(k), ",")[0], "=")
			if !ok || !strings.EqualFold(strings.ReplaceAll(mac, ":", ""), nic.MAC) {
				continue
			}
			if iface != "" || option(c.text(k), "bridge") != nic.Switch {
				return nil, domain.ErrPVESlot
			}
			iface = k
		}
		if iface == "" {
			return nil, domain.ErrPVESlot
		}
		if !fw.p.cfg.BridgeFirewall && option(c.text(iface), "firewall") != "1" {
			return nil, fmt.Errorf("PVE 网卡 %s 防火墙未开启，请管理员核对策略后，在「虚拟机 → 硬件 → %s」启用防火墙", iface, iface)
		}
		rule := firewallRule{"type": direction, "action": action, "enable": "1", "iface": iface,
			"comment": fmt.Sprintf("openqz:%s:%d:%s", fw.m.UUID, q.Weight, uuid.NewString())}
		if fw.p.cfg.BridgeFirewall {
			rule["bridgeMAC"], rule["bridgeSwitch"] = nic.MAC, nic.Switch
		}
		if proto != "" {
			rule["proto"] = proto
		}
		if q.Port != "ANY" {
			rule["dport"] = q.Port
		}
		if q.IP != "ANY" {
			if direction == "in" {
				rule["source"] = q.IP
			} else {
				rule["dest"] = q.IP
			}
		}
		entries = append(entries, rule)
	}
	return entries, nil
}

type firewallList struct {
	rules  []firewallRule
	digest string
}

var errFirewallChanged = errors.New("PVE 防火墙规则被修改或无法确认归属，请核对虚拟机防火墙")

func (fw vmFirewall) list(ctx context.Context) (firewallList, error) {
	var list firewallList
	var raw []config
	if err := fw.p.read(ctx, fw.path+"rules", &raw, false); err != nil {
		return list, fmt.Errorf("读取 PVE 防火墙规则: %w", err)
	}
	if raw == nil {
		return list, errFirewallChanged
	}
	for i, row := range raw {
		if i == 0 {
			list.digest = row.text("digest")
		}
		if list.digest == "" || row.text("digest") != list.digest || row["pos"] != float64(i) {
			return list, errFirewallChanged
		}
		// Position and digest change on every edit. PVE derives ipversion from
		// the address. Keep all other fields so external edits prevent deletion.
		rule := firewallRule{}
		for k, v := range row {
			if k != "pos" && k != "digest" && k != "ipversion" {
				rule[k] = fmt.Sprint(v)
			}
		}
		list.rules = append(list.rules, rule)
	}
	return list, nil
}

func (list firewallList) find(want firewallRule, rollback bool) (int, error) {
	found := -1
	for i, r := range list.rules {
		if r["comment"] != want["comment"] {
			continue
		}
		if rollback && r["enable"] == "0" {
			r = maps.Clone(r)
			r["enable"] = "1"
		}
		if found != -1 || !maps.Equal(r, want) {
			return -1, errFirewallChanged
		}
		found = i
	}
	return found, nil
}

func (fw vmFirewall) change(ctx context.Context, verb, path string, args ...string) (firewallList, error) {
	c, err := fw.p.config(ctx, fw.m)
	if err != nil {
		return firewallList{}, err
	}
	if verb != "delete" {
		for k, v := range fw.nics {
			if c.text(k) != v {
				return firewallList{}, errors.New("PVE 网卡配置已变化，请核对绑定后重试防火墙操作")
			}
		}
	}
	if _, err := fw.p.run(ctx, "pvesh", append([]string{verb, fw.path + "rules" + path}, args...)...); err != nil {
		return firewallList{}, domain.PVECommand("修改虚拟机防火墙规则")
	}
	return fw.list(ctx)
}

// PVE always prepends new rules. Stage disabled, move behind existing
// administrator rules and higher weights, then enable using the new digest.
func (fw vmFirewall) add(ctx context.Context, rule firewallRule, weight uint16) error {
	staged := maps.Clone(rule)
	staged["enable"] = "0"
	var args []string
	for _, k := range slices.Sorted(maps.Keys(staged)) {
		args = append(args, "--"+k, staged[k])
	}
	list, err := fw.change(ctx, "create", "", args...)
	if err != nil {
		return err
	}
	if pos, err := list.find(staged, false); err != nil || pos != 0 {
		return errFirewallChanged
	}
	target := 0
	for i, r := range list.rules[1:] {
		tag, owned := strings.CutPrefix(r["comment"], "openqz:"+fw.m.UUID+":")
		value, nonce, ok := strings.Cut(tag, ":")
		w, e := strconv.ParseUint(value, 10, 16)
		if !owned || !ok || uuid.Validate(nonce) != nil || e != nil || w == 0 || w >= uint64(weight) {
			target = i + 1
		}
	}
	if target > 0 {
		// moveto inserts before the given index in the original list.
		list, err = fw.change(ctx, "set", "/0", "--digest", list.digest, "--moveto", strconv.Itoa(target+1))
		if err != nil {
			return err
		}
		if pos, err := list.find(staged, false); err != nil || pos != target {
			return errFirewallChanged
		}
	}
	list, err = fw.change(ctx, "set", "/"+strconv.Itoa(target), "--digest", list.digest, "--enable", "1")
	if err != nil {
		return err
	}
	if pos, err := list.find(rule, false); err != nil || pos != target {
		return errFirewallChanged
	}
	return nil
}

func (fw vmFirewall) remove(ctx context.Context, entries []firewallRule, rollback bool) error {
	list, err := fw.list(ctx)
	if err != nil {
		return err
	}
	// Check all NICs before changing any. Re-resolve positions after each
	// deletion; digest guards against a concurrent edit between GET and DELETE.
	for _, rule := range entries {
		if !strings.HasPrefix(rule["comment"], "openqz:"+fw.m.UUID+":") {
			return errFirewallChanged
		}
		if _, err := list.find(rule, rollback); err != nil {
			return err
		}
	}
	for _, rule := range entries {
		pos, err := list.find(rule, rollback)
		if err != nil {
			return err
		}
		if pos < 0 {
			continue
		}
		list, err = fw.change(ctx, "delete", "/"+strconv.Itoa(pos), "--digest", list.digest)
		if err != nil {
			return err
		}
		if pos, err := list.find(rule, rollback); err != nil || pos >= 0 {
			return errFirewallChanged
		}
	}
	return nil
}
