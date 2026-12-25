// Package pve adapts the node-local Proxmox tools to the managed host contract.
package pve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type Machine struct {
	ID     host.ID `json:"id"`
	VMID   int     `json:"vmid"`
	UUID   string  `json:"uuid"`
	CID    uint32  `json:"cid"`
	OS     string  `json:"os"`
	System string  `json:"system"`
}
type Provisioning struct {
	First     int    `json:"first"`
	Last      int    `json:"last"`
	Store     string `json:"store"`
	Templates string `json:"templates"`
	CPUModel  string `json:"cpuModel,omitempty"`
}
type Forwarding struct {
	Bridge           string `json:"bridge"`
	NATPool          string `json:"natPool"`
	NATInterface     string `json:"natInterface"`
	RescueIP         string `json:"rescueIp"`
	ForwardAddress   string `json:"forwardAddress"`
	ForwardPortStart uint16 `json:"forwardPortStart"`
	ForwardPortEnd   uint16 `json:"forwardPortEnd"`
	VsockPortStart   uint16 `json:"vsockPortStart"`
	VsockPortEnd     uint16 `json:"vsockPortEnd"`
	VsockRemoteOnly  bool   `json:"vsockRemoteOnly"`
}
type Config struct {
	StoragePools    []hyperv.StoragePool `json:"storagePools,omitempty"`
	MediaOwners     map[string]string    `json:"mediaOwners,omitempty"`
	ExtraTemplates  []string             `json:"extraTemplates,omitempty"`
	SnapshotVMState bool                 `json:"snapshotVMState,omitempty"`
	BridgeFirewall  bool                 `json:"bridgeFirewall,omitempty"`
	Forwarding      *Forwarding          `json:"forwarding,omitempty"`
	Provision       *Provisioning        `json:"provision,omitempty"`
	Node            string               `json:"node"`
	Machines        []Machine            `json:"machines"`
	Limits          hyperv.Limits        `json:"limits"`
	ISO             map[string]string    `json:"iso"`
	Backup          string               `json:"backup"`
}

var token = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var diskKey = regexp.MustCompile(`^(scsi|virtio|ide|sata)([0-9]+)$`)
var netKey = regexp.MustCompile(`^net[0-9]+$`)
var cidRE = regexp.MustCompile(`(?:^|\s)-device\s+vhost-vsock-pci,(?:[^ ]*,)?guest-cid=([0-9]+)(?:,|\s|$)`)

func Load(path string) (Config, error) {
	f, e := os.Open(path)
	if e != nil {
		return Config{}, e
	}
	defer f.Close()
	var cfg Config
	if e = hyperv.Decode(f, &cfg); e != nil {
		return cfg, domain.ErrPVEConfig
	}
	return cfg, cfg.validate()
}
func (c Config) validate() error {
	if f := c.Forwarding; f != nil {
		pool, err := netip.ParsePrefix(f.NATPool)
		ip, e := netip.ParseAddr(f.RescueIP)
		if err != nil || e != nil || !ip.Is4() || !pool.Contains(ip) || !token.MatchString(f.Bridge) || !token.MatchString(f.NATInterface) ||
			f.ForwardPortStart == 0 || f.VsockPortStart == 0 || f.ForwardPortEnd < f.ForwardPortStart || f.VsockPortEnd < f.VsockPortStart ||
			f.ForwardPortEnd-f.ForwardPortStart != f.VsockPortEnd-f.VsockPortStart {
			return domain.ErrPVEConfig
		}
	}
	if !token.MatchString(c.Node) || c.Backup != "" && !token.MatchString(c.Backup) {
		return domain.ErrPVEConfig
	}
	if r := c.Provision; r != nil && (r.First < 100 || r.Last < r.First || r.Last > 999999999 || r.Last-r.First > 100000 || r.Store != "" && !token.MatchString(r.Store) || !filepath.IsAbs(r.Templates) || filepath.Clean(r.Templates) != r.Templates || r.Templates == "/") {
		return domain.ErrPVEConfig
	}
	check := hyperv.Config{HostID: 1, VSOCK: map[string]string{}, StoragePools: c.StoragePools}
	if err := check.Validate(); err != nil {
		return err
	}
	if c.Provision != nil {
		switch c.Provision.CPUModel {
		case "", "kvm64", "x86-64-v2", "x86-64-v2-AES", "x86-64-v3", "x86-64-v4", "host":
		default:
			return domain.ErrPVEConfig
		}
	}
	seen := map[string]bool{}
	for _, path := range c.TemplateRoots() {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || seen[path] {
			return fmt.Errorf("模板目录无效或重复：%s", path)
		}
		seen[path] = true
	}
	for _, v := range c.Machines {
		id, err := uuid.Parse(v.UUID)
		if err != nil || id == uuid.Nil || id.String() != v.UUID || v.VMID < 100 || v.VMID > 999999999 || v.ID <= 0 || v.CID < 3 || v.CID == ^uint32(0) || v.OS != "linux" && v.OS != "windows" || !diskKey.MatchString(v.System) {
			return domain.ErrPVEConfig
		}
		for _, key := range []string{v.UUID, fmt.Sprint("id", v.ID), fmt.Sprint("vm", v.VMID), fmt.Sprint("cid", v.CID)} {
			if seen[key] {
				return domain.ErrPVEIdentity
			}
			seen[key] = true
		}
	}
	for k, p := range c.ISO {
		if !token.MatchString(k) || !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Base(p) != "iso" || seen[p] {
			return domain.ErrPVEConfig
		}
		seen[p] = true
	}
	return nil
}

type Runner func(context.Context, string, ...string) ([]byte, error)

func Local(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "nft" && len(args) == 1 {
		cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "-f", "-")
		cmd.Stdin = strings.NewReader(args[0])
		return cmd.Output()
	}
	path := map[string]string{"qemu-img": "/usr/bin/qemu-img", "pvesh": "/usr/bin/pvesh", "qm": "/usr/sbin/qm", "vzdump": "/usr/bin/vzdump", "pvesm": "/usr/sbin/pvesm"}[name]
	if path == "" {
		return nil, domain.ErrPVEPlatform
	}
	p := exec.CommandContext(ctx, path, args...)
	p.Env = append(os.Environ(), "LC_ALL=C")
	out, err := p.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, err
}

type Provider struct {
	ledger   *hyperv.Ledger
	db       *gorm.DB
	mu       sync.RWMutex
	cfg      Config
	run      Runner
	machines map[string]Machine
	dirs     map[string]string
	stores   []DirectoryStore
	cacheMu  sync.Mutex
	flight   singleflight.Group
	cache    map[string]entry
	epoch    uint64
}
type entry struct {
	data  []byte
	until time.Time
}

func New(ctx context.Context, c Config, hostID host.ID, run Runner) (*Provider, hyperv.Config, error) {
	return NewWithLedger(ctx, c, hostID, run, nil)
}

func NewWithLedger(ctx context.Context, c Config, hostID host.ID, run Runner, db *gorm.DB) (*Provider, hyperv.Config, error) {
	conf := hyperv.Config{HostID: hostID, Limits: c.Limits, VSOCK: map[string]string{}}
	if e := c.validate(); e != nil {
		return nil, conf, e
	}
	p := &Provider{cfg: c, run: run, machines: map[string]Machine{}, cache: map[string]entry{}}
	var stores []struct {
		Storage, Type, Path, Content, Nodes string
		Disable                             int
	}
	if err := p.read(ctx, "/storage", &stores, false); err != nil {
		return nil, conf, err
	}
	p.dirs = map[string]string{}
	for _, s := range stores {
		if s.Type == "dir" && s.Disable == 0 && token.MatchString(s.Storage) && filepath.IsAbs(s.Path) &&
			(s.Nodes == "" || strings.Contains(","+s.Nodes+",", ","+c.Node+",")) {
			p.dirs[s.Storage] = filepath.Clean(s.Path)
			p.stores = append(p.stores, DirectoryStore{Name: s.Storage, Path: p.dirs[s.Storage], Content: s.Content})
		}
	}
	conf.SnapshotConsistency = "standard"
	var networks []struct{ Iface, Type, Gateway string }
	if err := p.read(ctx, "network", &networks, true); err != nil {
		return nil, conf, err
	}
	for _, n := range networks {
		if strings.Contains(strings.ToLower(n.Type), "bridge") && token.MatchString(n.Iface) {
			role := host.VPCNetwork
			if n.Gateway != "" {
				role = host.PublicNetwork
			}
			conf.Networks = append(conf.Networks, hyperv.HostNetwork{ID: stableID(n.Iface), Name: n.Iface, Switch: n.Iface, Role: role})
		}
	}
	if err := p.resources(c, &conf); err != nil {
		return nil, conf, err
	}
	p.cfg.StoragePools = conf.StoragePools
	for _, vm := range c.Machines {
		guestOS, removed, err := hyperv.ImportedBindingState(ctx, db, hostID, vm.ID, vm.UUID)
		if err != nil {
			return nil, conf, err
		}
		if removed {
			continue
		}
		if guestOS != "" {
			vm.OS = guestOS
		}
		p.machines[vm.UUID] = vm
		conf.VSOCK[vm.UUID] = fmt.Sprint(vm.CID)
		config, e := p.config(ctx, vm)
		if e != nil {
			return nil, conf, e
		}
		obs := observe(vm, config, stat{})
		binding := hyperv.Binding{ID: vm.ID, VMID: vm.UUID, GuestOS: vm.OS}
		system := false
		for _, d := range obs.Disks {
			binding.Disks = append(binding.Disks, hyperv.DiskBinding{ID: d.ID, Role: d.Role, Slot: d.Slot})
			system = system || d.Role == "system"
		}
		if !system {
			return nil, conf, domain.ErrPVEStorage
		}
		for _, n := range obs.NICs {
			for _, net := range conf.Networks {
				if net.Switch == n.Switch {
					n.Role = net.Role
					break
				}
			}
			binding.NICs = append(binding.NICs, hyperv.NICBinding{ID: n.ID, MAC: n.MAC, Switch: n.Switch, Role: n.Role})
		}
		conf.Instances = append(conf.Instances, binding)
	}
	conf.VerifyPeer = p.VerifyPeer
	conf.ResolveCID = p.resolveCID
	return p, conf, conf.Validate()
}
func (p *Provider) Refresh() {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.epoch++
	clear(p.cache)
}
func (p *Provider) read(ctx context.Context, path string, dest any, cache bool) error {
	if !strings.HasPrefix(path, "/") {
		path = "/nodes/" + p.cfg.Node + "/" + path
	}
	read := func() ([]byte, error) {
		v, err := p.run(ctx, "pvesh", "get", path, "--output-format", "json")
		if err != nil {
			return nil, domain.PVECommand("读取节点数据")
		}
		return v, nil
	}
	if !cache {
		b, e := read()
		if e != nil {
			return e
		}
		return json.Unmarshal(b, dest)
	}
	p.cacheMu.Lock()
	old, epoch := p.cache[path], p.epoch
	p.cacheMu.Unlock()
	if time.Now().Before(old.until) {
		return json.Unmarshal(old.data, dest)
	}
	v, e, _ := p.flight.Do(fmt.Sprint(epoch, ":", path), func() (any, error) {
		b, err := read()
		if err == nil && json.Valid(b) {
			p.cacheMu.Lock()
			if p.epoch == epoch {
				ttl := 2 * time.Second
				if strings.HasSuffix(path, "/config") {
					ttl = 15 * time.Second
				}
				p.cache[path] = entry{b, time.Now().Add(ttl)}
			}
			p.cacheMu.Unlock()
		}
		return b, err
	})
	if e != nil {
		return e
	}
	return json.Unmarshal(v.([]byte), dest)
}

type config map[string]any

func (c config) text(key string) string { v, _ := c[key].(string); return v }
func option(raw, key string) string {
	for _, piece := range strings.Split(raw, ",") {
		if v, ok := strings.CutPrefix(piece, key+"="); ok {
			return v
		}
	}
	return ""
}
func (p *Provider) config(ctx context.Context, m Machine) (config, error) {
	return p.machineConfig(ctx, m, false)
}
func (p *Provider) machineConfig(ctx context.Context, m Machine, cache bool) (config, error) {
	var c config
	if err := p.read(ctx, fmt.Sprintf("qemu/%d/config", m.VMID), &c, cache); err != nil {
		return nil, err
	}
	cid := cidRE.FindAllStringSubmatch(c.text("args"), -1)
	if !strings.EqualFold(option(c.text("smbios1"), "uuid"), m.UUID) || strings.Count(c.text("args"), "guest-cid=") != 1 || len(cid) != 1 || cid[0][1] != fmt.Sprint(m.CID) || c["template"] == float64(1) {
		return nil, domain.ErrPVEIdentity
	}
	return c, nil
}
func (p *Provider) VerifyPeer(ctx context.Context, ref, peer string) error {
	m, ok := p.machine(ref)
	if !ok || peer != fmt.Sprint(m.CID) {
		return domain.ErrPVEIdentity
	}
	_, e := p.config(ctx, m)
	return e
}
func (p *Provider) qm(ctx context.Context, m Machine, label, verb string, args ...string) error {
	if _, e := p.config(ctx, m); e != nil {
		return e
	}
	defer p.Refresh()
	if _, e := p.run(ctx, "qm", append([]string{verb, strconv.Itoa(m.VMID)}, args...)...); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return domain.PVECommand(label)
	}
	return nil
}
func encode(v any) (json.RawMessage, error) { return json.Marshal(v) }
func decode(v any, out any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return json.NewDecoder(bytes.NewReader(raw)).Decode(out)
}
