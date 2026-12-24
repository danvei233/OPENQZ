package pve

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

type input struct {
	reinstall                      *hyperv.ReinstallPlan
	PreviousPath                   string
	VMID                           string
	VMIDs                          []string
	Action, Label, GUID, Path, MAC string
	Devices                        []string
	Name                           *string
	CPU                            *int
	Memory, Size, Egress           *uint64
	IOPS                           *uint32
	Enabled                        *bool
	Slot                           hyperv.Slot
}

func (p *Provider) Execute(ctx context.Context, op string, payload any) (json.RawMessage, error) {
	if op == "firewall.create" || op == "firewall.delete" {
		return p.firewall(ctx, op, payload)
	}
	if strings.HasPrefix(op, "instance.") {
		return p.provision(ctx, op, payload)
	}
	var q input
	if e := decode(payload, &q); e != nil {
		return nil, e
	}
	v, e := p.execute(ctx, op, q)
	if e != nil {
		return nil, e
	}
	return encode(v)
}
func (p *Provider) execute(ctx context.Context, op string, q input) (any, error) {
	switch op {
	case "host":
		return p.host(ctx)
	case "list", "states":
		return p.list(ctx, q.VMIDs, op == "states")
	case "storage.pools", "storage.discover":
		return p.storage(ctx)
	case "network.switches", "network.host":
		var src []struct {
			Iface, Type, Address, Address6, Gateway string
			Ports                                   string `json:"bridge_ports"`
		}
		if err := p.read(ctx, "network", &src, true); err != nil {
			return nil, err
		}
		rows := []any{}
		for _, n := range src {
			if op == "network.switches" && !strings.Contains(strings.ToLower(n.Type), "bridge") {
				continue
			}
			rows = append(rows, map[string]any{"name": n.Iface, "ipv4": n.Address, "ipv6": n.Address6, "gateway": n.Gateway, "type": n.Type, "netAdapterName": n.Ports})
		}
		return rows, nil
	}
	m, ok := p.machine(q.VMID)
	if !ok {
		return nil, domain.ErrPVEIdentity
	}
	if op == "backup.export" || op == "disk.replace" {
		return p.cold(ctx, m, op, q)
	}
	if op == "get" {
		return p.sample(ctx, m, true)
	}
	c, e := p.config(ctx, m)
	if e != nil {
		return nil, e
	}
	args := []string{}
	if digest := c.text("digest"); digest != "" {
		args = append(args, "--digest", digest)
	}
	switch op {
	case "power":
		verb := map[string]string{"start": "start", "shutdown": "shutdown", "reboot": "reboot", "pause": "suspend", "resume": "resume", "force_off": "stop", "force_reset": "reset"}[q.Action]
		if verb == "" {
			return nil, domain.ErrPowerAction
		}
		if e = p.qm(ctx, m, "电源操作", verb); e != nil {
			return nil, e
		}
		want := "Running"
		if verb == "stop" || verb == "shutdown" {
			want = "Off"
		} else if verb == "suspend" {
			want = "Paused"
		}
		for range 10 {
			v, err := p.current(ctx, m)
			if err != nil {
				return nil, err
			}
			if v.State == want {
				return v, nil
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(400 * time.Millisecond):
			}
		}
		return nil, domain.ErrPVEState
	case "snapshot.list", "snapshot.create", "snapshot.restore", "snapshot.delete":
		return p.snapshot(ctx, m, op, q)
	case "update":
		if q.Name != nil {
			if !token.MatchString(*q.Name) {
				return nil, domain.ErrVMName
			}
			args = append(args, "--name", *q.Name)
		}
		if q.CPU != nil || q.Memory != nil {
			v, err := p.current(ctx, m)
			if err != nil {
				return nil, err
			}
			if v.State != "Off" {
				return nil, domain.ErrPVEReconfig
			}
		}
		if q.CPU != nil {
			args = append(args, "--cores", fmt.Sprint(*q.CPU), "--sockets", "1")
		}
		if q.Memory != nil {
			args = append(args, "--memory", fmt.Sprint(*q.Memory>>20))
		}
	case "boot", "dvd":
		slots := map[string]string{"disk": m.System}
		for _, k := range keys(c) {
			if diskKey.MatchString(k) && option(c.text(k), "media") == "cdrom" && slots["dvd"] == "" {
				slots["dvd"] = k
			}
			if netKey.MatchString(k) && slots["network"] == "" {
				slots["network"] = k
			}
		}
		if op == "boot" {
			order := []string{}
			for _, d := range q.Devices {
				if slots[d] == "" {
					return nil, domain.ErrPVESlot
				}
				order = append(order, slots[d])
			}
			args = append(args, "--boot", "order="+strings.Join(order, ";"))
		} else {
			if slots["dvd"] == "" {
				return nil, domain.ErrPVESlot
			}
			vol := "none"
			if q.Path != "" {
				for store, path := range p.cfg.ISO {
					if filepath.Dir(q.Path) == path && !strings.ContainsAny(filepath.Base(q.Path), ",:\n") {
						vol = store + ":iso/" + filepath.Base(q.Path)
					}
				}
				if vol == "none" {
					return nil, domain.ErrPVEMedia
				}
			}
			args = append(args, "--"+slots["dvd"], vol+",media=cdrom")
		}
	case "nic":
		var key string
		for _, k := range keys(c) {
			_, mac, hasMAC := strings.Cut(strings.Split(c.text(k), ",")[0], "=")
			if netKey.MatchString(k) && hasMAC && strings.EqualFold(strings.ReplaceAll(mac, ":", ""), q.MAC) {
				key = k
				break
			}
		}
		if key == "" {
			return nil, domain.ErrPVESlot
		}
		value := c.text(key)
		if q.Enabled != nil {
			value = setOption(value, "link_down", map[bool]string{true: "0", false: "1"}[*q.Enabled])
		}
		if q.Egress != nil {
			value = setOption(value, "rate", strconv.FormatFloat(float64(*q.Egress)/8e6, 'f', -1, 64))
		}
		args = append(args, "--"+key, value)
	case "disk.edit":
		key := strings.ToLower(q.Slot.Controller) + strconv.Itoa(q.Slot.Location)
		raw := c.text(key)
		if !diskKey.MatchString(key) || raw == "" || option(raw, "media") == "cdrom" {
			return nil, domain.ErrPVEStorage
		}
		current := size(option(raw, "size"))
		if q.Size != nil {
			target := *q.Size
			if target > 64<<40 || target%(1<<20) != 0 || current == 0 {
				return nil, domain.ErrDiskSize
			}
			if target < current {
				role := "data"
				if key == m.System {
					role = "system"
				}
				return nil, domain.DiskShrink(role, current, target)
			}
			if target > current {
				if e = p.qm(ctx, m, "扩展磁盘", "resize", key, fmt.Sprintf("%dM", target>>20), "--digest", c.text("digest")); e != nil {
					return nil, e
				}
				c, e = p.config(ctx, m)
				if e != nil {
					return nil, e
				}
				raw = c.text(key)
				if size(option(raw, "size")) != target {
					return nil, domain.ErrPVEState
				}
				args = []string{"--digest", c.text("digest")}
			}
		}
		if q.IOPS == nil {
			return p.current(ctx, m)
		}
		raw = setOption(setOption(raw, "iops_rd", ""), "iops_wr", "")
		limit := ""
		if *q.IOPS != 0 {
			limit = fmt.Sprint(*q.IOPS)
		}
		args = append(args, "--"+key, setOption(raw, "iops", limit))
	default:
		return nil, domain.UnsupportedOperation(op)
	}
	if e = p.qm(ctx, m, "修改配置", "set", args...); e != nil {
		return nil, e
	}
	return p.current(ctx, m)
}
func setOption(line, key, value string) string {
	parts := strings.Split(line, ",")
	parts = slices.DeleteFunc(parts, func(s string) bool { return strings.HasPrefix(s, key+"=") })
	if value != "" {
		parts = append(parts, key+"="+value)
	}
	return strings.Join(parts, ",")
}
func (p *Provider) snapshot(ctx context.Context, m Machine, op string, q input) (any, error) {
	list := func() ([]hyperv.Snapshot, error) {
		var items []struct {
			Name, Description string
			SnapTime          int64
		}
		if e := p.read(ctx, fmt.Sprintf("qemu/%d/snapshot", m.VMID), &items, false); e != nil {
			return nil, e
		}
		out := []hyperv.Snapshot{}
		for _, item := range items {
			if item.Name == "current" {
				continue
			}
			label := item.Description
			if label == "" {
				label = item.Name
			}
			out = append(out, hyperv.Snapshot{GUID: item.Name, Name: label, Created: time.Unix(item.SnapTime, 0).UTC()})
		}
		return out, nil
	}
	if op == "snapshot.list" {
		return list()
	}
	if op == "snapshot.create" {
		prefix, _, _ := strings.Cut(q.Label, " ")
		name := strings.ToLower(prefix)
		if !token.MatchString(name) || !strings.HasPrefix(name, "openqz-") {
			return nil, domain.ErrSnapshotName
		}
		args := []string{name, "--description", q.Label}
		if p.cfg.SnapshotVMState {
			var status struct {
				Status string
				MaxMem uint64
			}
			if e := p.read(ctx, fmt.Sprintf("qemu/%d/status/current", m.VMID), &status, false); e != nil {
				return nil, e
			}
			if status.Status == "running" {
				if err := p.placeVMState(ctx, m, status.MaxMem); err != nil {
					return nil, err
				}
				args = append(args, "--vmstate", "1")
			}
		}
		if e := p.qm(ctx, m, "创建快照", "snapshot", args...); e != nil {
			return nil, e
		}
		items, e := list()
		if e != nil {
			return nil, e
		}
		for _, x := range items {
			if x.GUID == name {
				return x, nil
			}
		}
		return nil, domain.ErrPVESnapshot
	}
	if !token.MatchString(q.GUID) || !strings.HasPrefix(q.GUID, "openqz-") {
		return nil, domain.ErrPVESnapshot
	}
	if op == "snapshot.restore" {
		return true, p.qm(ctx, m, "还原快照", "rollback", q.GUID)
	}
	return true, p.qm(ctx, m, "删除快照", "delsnapshot", q.GUID)
}

// Native QCOW2 snapshots remain on the source disks. PVE places only
// the optional RAM state file on the VM's configured vmstatestorage.
func (p *Provider) placeVMState(ctx context.Context, m Machine, memory uint64) error {
	if !slices.ContainsFunc(p.cfg.StoragePools, func(pool hyperv.StoragePool) bool { return pool.Kind == "snapshot" }) {
		return nil
	}
	locations, err := p.storage(ctx)
	if err != nil {
		return err
	}
	required := memory + memory/2 + 500<<20
	var best hyperv.StorageLocation
	for _, row := range locations {
		if row.Kind == "snapshot" && row.Error == "" && row.Available >= required && row.Available > best.Available {
			best = row
		}
	}
	if best.Volume == "" {
		return domain.StorageShortage(0, required)
	}
	c, err := p.config(ctx, m)
	if err != nil || c.text("vmstatestorage") == best.Volume {
		return err
	}
	if c.text("digest") == "" {
		return domain.ErrPVELocked
	}
	return p.qm(ctx, m, "选择快照内存存储", "set", "--vmstatestorage", best.Volume, "--digest", c.text("digest"))
}
