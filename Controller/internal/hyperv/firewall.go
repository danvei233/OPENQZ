package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"

	host "openqz/controller/sdk/host/v1"
)

// Keep the provider's normalized ACLs. Weight alone is not an ownership
// token: an administrator can replace a rule outside the controller.
type firewallRow struct {
	HostID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID host.ID `gorm:"primaryKey;autoIncrement:false"`
	ID         host.ID `gorm:"primaryKey;autoIncrement:false"`
	VMID       string
	Entries    string
}

type firewallInput struct {
	ID                                    host.ID
	Priority                              uint16
	Direction, Method, Protocol, Port, IP string
}

// FirewallReceipts are the committed rules for one VM of this controller.
func (l *Ledger) FirewallReceipts(ctx context.Context, vm string) ([]string, error) {
	var receipts []string
	q := l.db.WithContext(ctx).Model(&firewallRow{}).Where("host_id = ? AND vm_id = ?", l.hostID, vm).Order("id").Pluck("entries", &receipts)
	return receipts, q.Error
}

func (p firewallInput) acl() (map[string]any, error) {
	direction := map[string]string{"in": "Inbound", "out": "Outbound"}[p.Direction]
	action := map[string]string{"accept": "Allow", "drop": "Deny"}[p.Method]
	protocol := map[string]string{"TCP": "TCP", "UDP": "UDP", "ICMP": "1", "ANY": "ANY"}[p.Protocol]
	if direction == "" || action == "" || protocol == "" || p.Priority == 0 {
		return nil, errors.New("无效的防火墙方向、操作、协议或优先级")
	}
	if p.Port != "ANY" {
		port, err := strconv.ParseUint(p.Port, 10, 16)
		if err != nil || port == 0 || (protocol != "TCP" && protocol != "UDP") {
			return nil, errors.New("请填写有效的 TCP 或 UDP 端口")
		}
	}
	if p.IP != "ANY" {
		addr, err := netip.ParseAddr(p.IP)
		if err != nil {
			prefix, err := netip.ParsePrefix(p.IP)
			if err != nil {
				return nil, errors.New("无效的防火墙地址")
			}
			p.IP, addr = prefix.Masked().String(), prefix.Addr()
		}
		if addr.Zone() != "" {
			return nil, errors.New("请使用无区域标识的 IP 地址")
		}
		if protocol == "1" && addr.Is6() {
			protocol = "58"
		}
	}
	return map[string]any{"direction": direction, "action": action, "protocol": protocol, "port": p.Port, "ip": p.IP, "weight": 65536 - int(p.Priority)}, nil
}

func (s *Service) firewall(ctx context.Context, b Binding, r Request) (any, error) {
	p, err := params[firewallInput](r.Params)
	if err != nil || p.ID <= 0 {
		return nil, errors.New("缺少防火墙规则编号")
	}
	db := s.Ledger.db.WithContext(ctx)
	row := firewallRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: p.ID, VMID: b.VMID}
	remove := func(ctx context.Context) error {
		_, err := s.Platform.Execute(ctx, "firewall.delete", map[string]any{"vmId": b.VMID, "entries": json.RawMessage(row.Entries)})
		return err
	}
	if r.Action == "firewall.delete" {
		if err := db.Where(&row).Take(&row).Error; err != nil {
			return nil, err
		}
		if err := remove(ctx); err != nil {
			return nil, err
		}
		return true, db.Delete(&row).Error
	}
	acl, err := p.acl()
	if err != nil {
		return nil, err
	}
	if len(b.NICs) == 0 {
		return nil, errors.New("实例没有绑定网卡")
	}
	var count int64
	if err := db.Model(&firewallRow{}).Where(&row).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, errors.New("规则编号已存在")
	}
	acl["vmId"], acl["nics"] = b.VMID, b.NICs
	entries, err := s.Platform.Execute(ctx, "firewall.create", acl)
	if err != nil {
		return nil, err
	}
	row.Entries = string(entries)
	if err := db.Create(&row).Error; err != nil {
		return nil, errors.Join(err, remove(context.WithoutCancel(ctx)))
	}
	return true, nil
}
