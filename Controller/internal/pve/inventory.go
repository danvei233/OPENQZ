package pve

import (
	"context"
	"fmt"
	"hash/crc32"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type stat struct {
	VMID                    int
	Name, Status, QMPStatus string
	CPUs                    int
	MaxMem, Mem, Uptime     uint64
	CPU                     float64
}
type pool struct {
	Storage, Content   string
	Total, Used, Avail uint64
	Active             int
}

func size(s string) uint64 {
	if s == "" {
		return 0
	}
	power := strings.IndexByte("KMGTPE", s[len(s)-1]) + 1
	if power > 0 {
		s = s[:len(s)-1]
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || v < 0 || v >= math.Exp2(float64(64-power*10)) {
		return 0
	}
	return uint64(math.Ldexp(v, power*10))
}
func keys(c config) []string {
	a := make([]string, 0, len(c))
	for k := range c {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}
func slot(key string) hyperv.Slot {
	parts := diskKey.FindStringSubmatch(key)
	n, _ := strconv.Atoi(parts[2])
	return hyperv.Slot{Controller: strings.ToUpper(parts[1]), Location: n}
}
func observe(m Machine, c config, s stat) hyperv.Observed {
	state := map[string]string{"running": "Running", "stopped": "Off", "paused": "Paused", "suspended": "Saved"}[s.Status]
	if s.QMPStatus == "paused" || s.QMPStatus == "suspended" {
		state = "Paused"
	}
	v := hyperv.Observed{ID: m.ID, GUID: m.UUID, Name: s.Name, CPU: s.CPUs, CPUUsage: uint32(math.Round(s.CPU * 100)), Memory: s.MaxMem, Assigned: s.Mem, State: state, Uptime: float64(s.Uptime), Generation: 2, ObservedAt: time.Now().UTC(), Disks: []hyperv.Disk{}, NICs: []hyperv.NIC{}, DVDs: []hyperv.Disk{}, Boot: []string{}}
	if c.text("bios") != "ovmf" {
		v.Generation = 1
	}
	for _, k := range keys(c) {
		raw := c.text(k)
		first, _, _ := strings.Cut(raw, ",")
		if diskKey.MatchString(k) {
			pos := slot(k)
			base := map[string]int{"SCSI": 0, "VIRTIO": 100, "IDE": 200, "SATA": 300}[pos.Controller]
			d := hyperv.Disk{Slot: pos, ID: host.ID(m.VMID)*1000 + host.ID(base+pos.Location+1), Path: first, Role: "data", Size: size(option(raw, "size"))}
			if k == m.System {
				d.Role = "system"
			}
			if option(raw, "media") == "cdrom" {
				if d.Path == "none" {
					d.Path = ""
				}
				d.Role = ""
				v.DVDs = append(v.DVDs, d)
				continue
			}
			cap, _ := strconv.ParseUint(option(raw, "iops"), 10, 32)
			if cap == 0 {
				cap, _ = strconv.ParseUint(option(raw, "iops_rd"), 10, 32)
			}
			d.MaximumIOPS = uint32(cap)
			v.Disks = append(v.Disks, d)
		} else if netKey.MatchString(k) {
			_, mac, _ := strings.Cut(first, "=")
			addr, e := net.ParseMAC(mac)
			if e != nil {
				continue
			}
			n, _ := strconv.Atoi(k[3:])
			rate, _ := strconv.ParseFloat(option(raw, "rate"), 64)
			v.NICs = append(v.NICs, hyperv.NIC{ID: host.ID(m.VMID)*1000 + host.ID(501+n), MAC: strings.ToUpper(strings.ReplaceAll(addr.String(), ":", "")), Static: true, Role: host.PublicNetwork, Switch: option(raw, "bridge"), Egress: uint64(rate * 8e6), Addresses: []string{}})
		}
	}
	for _, k := range strings.Split(option(c.text("boot"), "order"), ";") {
		switch {
		case netKey.MatchString(k):
			v.Boot = append(v.Boot, "Network")
		case option(c.text(k), "media") == "cdrom":
			v.Boot = append(v.Boot, "DVD")
		case diskKey.MatchString(k):
			v.Boot = append(v.Boot, "Drive")
		}
	}
	return v
}
func (p *Provider) list(ctx context.Context, refs []string, states bool) ([]hyperv.Observed, error) {
	var stats []stat
	if err := p.read(ctx, "qemu", &stats, true); err != nil {
		return nil, err
	}
	byID := map[int]stat{}
	for _, s := range stats {
		byID[s.VMID] = s
	}
	rows := make([]hyperv.Observed, len(refs))
	g, life := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for i, ref := range refs {
		m, ok := p.machine(ref)
		s, exists := byID[m.VMID]
		if !ok || !exists {
			_ = g.Wait()
			return nil, domain.ErrPVEIdentity
		}
		g.Go(func() error {
			c, err := p.machineConfig(life, m, true)
			if err != nil {
				return err
			}
			if states {
				c = nil
			}
			rows[i] = p.measured(m, c, s)
			return nil
		})
	}
	return rows, g.Wait()
}
func (p *Provider) host(ctx context.Context) (any, error) {
	var info struct {
		CPUInfo struct{ CPUs int }
		CPU     float64
		Memory  struct{ Total, Free, Used uint64 }
		Uptime  uint64
		Version string `json:"pveversion"`
	}
	var stats []stat
	var pools []pool
	g, life := errgroup.WithContext(ctx)
	g.Go(func() error { return p.read(life, "status", &info, true) })
	g.Go(func() error { return p.read(life, "qemu", &stats, true) })
	g.Go(func() error { return p.read(life, "storage", &pools, true) })
	if e := g.Wait(); e != nil {
		return nil, e
	}
	var cpu, running int
	var memory, assigned, off uint64
	ids := map[int]host.ID{}
	for _, m := range p.allMachines() {
		ids[m.VMID] = m.ID
	}
	allocations := []map[string]any{}
	for _, v := range stats {
		cpu += v.CPUs
		memory += v.MaxMem
		assigned += v.Mem
		if v.Status == "stopped" {
			off += v.MaxMem
		}
		if id := ids[v.VMID]; id > 0 {
			allocations = append(allocations, map[string]any{"id": id, "memory": v.MaxMem, "cpu": v.CPUs})
		}
		if v.Status == "running" {
			running++
		}
	}
	volumes := []any{}
	for _, v := range pools {
		if v.Active != 0 {
			volumes = append(volumes, map[string]any{"deviceID": v.Storage, "size": v.Total, "freeSpace": v.Avail})
		}
	}
	return map[string]any{"name": p.cfg.Node, "os": "Proxmox VE", "version": info.Version, "logicalCPU": info.CPUInfo.CPUs, "cpuUse": math.Round(info.CPU*1000) / 10, "memory": info.Memory.Total, "freeMemory": info.Memory.Free, "uptime": info.Uptime, "allocatedCPU": cpu, "allocatedMemory": memory, "running": running, "instances": len(stats), "volumes": volumes, "allocations": allocations, "assignedMemory": assigned, "offMemory": off}, nil
}
func (p *Provider) storage(ctx context.Context) (any, error) {
	var pools []pool
	if e := p.read(ctx, "storage", &pools, true); e != nil {
		return nil, e
	}
	rows := []any{}
	allocated := map[string]uint64{}
	used := map[string]uint64{}
	var stats []stat
	if err := p.read(ctx, "qemu", &stats, true); err != nil {
		return nil, err
	}
	present := map[int]bool{}
	for _, s := range stats {
		present[s.VMID] = true
	}
	for _, m := range p.allMachines() {
		if !present[m.VMID] {
			continue
		}
		c, e := p.machineConfig(ctx, m, true)
		if e != nil {
			return nil, e
		}
		for _, d := range p.measured(m, c, stat{}).Disks {
			name, _, _ := strings.Cut(d.Path, ":")
			allocated[name] += d.Size
			used[name] += d.FileSize
		}
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].Storage < pools[j].Storage })
	for _, v := range pools {
		if v.Active != 0 {
			rows = append(rows, map[string]any{"provisionable": p.cfg.Provision != nil && v.Storage == p.cfg.Provision.Store, "poolId": stableID(v.Storage), "poolName": v.Storage, "path": v.Storage + ":", "volume": v.Storage, "size": v.Total, "used": used[v.Storage], "free": v.Avail, "available": v.Avail, "allocated": allocated[v.Storage], "content": v.Content})
		}
	}
	return rows, nil
}
func (p *Provider) current(ctx context.Context, m Machine) (hyperv.Observed, error) {
	return p.sample(ctx, m, false)
}
func (p *Provider) sample(ctx context.Context, m Machine, cache bool) (hyperv.Observed, error) {
	var c config
	var s stat
	g, life := errgroup.WithContext(ctx)
	g.Go(func() error { var err error; c, err = p.machineConfig(life, m, cache); return err })
	g.Go(func() error { return p.read(life, fmt.Sprintf("qemu/%d/status/current", m.VMID), &s, cache) })
	if err := g.Wait(); err != nil {
		return hyperv.Observed{}, err
	}
	if s.VMID != m.VMID {
		return hyperv.Observed{}, domain.ErrPVEIdentity
	}
	return p.measured(m, c, s), nil
}
func stableID(name string) host.ID { return host.ID(crc32.ChecksumIEEE([]byte(name))) + 1 }

var diskFile = regexp.MustCompile(`^([0-9]+)/vm-([0-9]+)-disk-[0-9]+[.](qcow2|raw)$`)

func (p *Provider) measured(m Machine, c config, s stat) hyperv.Observed {
	v := observe(m, c, s)
	for i, d := range v.Disks {
		store, file, _ := strings.Cut(d.Path, ":")
		parts := diskFile.FindStringSubmatch(file)
		if parts != nil && parts[1] == parts[2] && parts[1] == strconv.Itoa(m.VMID) && p.dirs[store] != "" {
			v.Disks[i].FileSize = blocks(p.dirs[store], file)
		}
	}
	return v
}
