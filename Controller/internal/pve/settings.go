package pve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
)

type DirectoryStore struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (p *Provider) DirectoryStores() []DirectoryStore { return slices.Clone(p.stores) }

func (c Config) TemplateRoots() []string {
	var roots []string
	if c.Provision != nil {
		roots = append(roots, c.Provision.Templates)
	}
	return append(roots, c.ExtraTemplates...)
}

func (c Config) allowsTemplate(image string) bool {
	for _, dir := range c.TemplateRoots() {
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(root, image); err == nil && rel != "." && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// Build the same host view at startup and on a panel save. Keep the
// discovered bridges, including any custom or upstream NAT address policy.
func (p *Provider) resources(c Config, conf *hyperv.Config) error {
	conf.Limits, conf.MediaOwners = c.Limits, c.MediaOwners
	conf.MediaRoots = c.TemplateRoots()
	for _, path := range c.ISO {
		conf.MediaRoots = append(conf.MediaRoots, path)
	}
	if err := p.storageConfig(c, conf); err != nil {
		return err
	}
	if f := c.Forwarding; f != nil {
		found := false
		networks := make([]hyperv.HostNetwork, 0, len(conf.Networks)+1)
		for _, n := range conf.Networks {
			if n.Role == host.NATNetwork {
				continue
			}
			networks = append(networks, n)
			if n.Switch != f.Bridge {
				continue
			}
			found = true
			nat := hyperv.HostNetwork{ID: stableID("nat/" + f.Bridge), Name: f.Bridge + " NAT", Switch: f.Bridge, Role: host.NATNetwork, NATPool: f.NATPool}
			for _, old := range conf.Networks {
				if old.ID == nat.ID && old.IPSource != "" {
					nat = old
				}
			}
			networks = append(networks, nat)
		}
		if !found {
			return fmt.Errorf("找不到 PVE 网桥 %s", f.Bridge)
		}
		conf.Networks = networks
		conf.NATInterface, conf.RescueIP, conf.ForwardAddress = f.NATInterface, f.RescueIP, f.ForwardAddress
		conf.ForwardPortStart, conf.ForwardPortEnd = f.ForwardPortStart, f.ForwardPortEnd
		conf.VsockPortStart, conf.VsockPortEnd, conf.VsockRemoteOnly = f.VsockPortStart, f.VsockPortEnd, f.VsockRemoteOnly
	}
	return nil
}

func (p *Provider) checkStore(name, content string) error {
	for _, s := range p.stores {
		if s.Name == name && s.supports(content) {
			if info, e := os.Stat(s.Path); e == nil && info.IsDir() {
				return nil
			}
		}
	}
	return fmt.Errorf("PVE 目录存储 %q 不可用或不支持 %s", name, content)
}

// ApplySettings runs under the service's configuration write lock. Never
// replace node identity, enrolled machines, live reservations or guest peers.
func (p *Provider) ApplySettings(ctx context.Context, c Config, conf *hyperv.Config, persist func() error) error {
	if err := c.validate(); err != nil {
		return err
	}
	if c.Node != p.cfg.Node || !slices.Equal(c.Machines, p.cfg.Machines) || c.BridgeFirewall != p.cfg.BridgeFirewall {
		return errors.New("节点身份或接管配置已变更，请先重新加载被控")
	}
	for store, path := range c.ISO {
		if p.cfg.ISO[store] == path {
			continue
		}
		if err := p.checkStore(store, "iso"); err != nil {
			return err
		}
		if path != filepath.Join(p.dirs[store], "template", "iso") {
			return fmt.Errorf("ISO 目录与 PVE 存储 %s 不匹配", store)
		}
	}
	oldRoots := conf.MediaRoots
	if err := p.resources(c, conf); err != nil {
		return err
	}
	if !reflect.DeepEqual(conf.StoragePools, p.cfg.StoragePools) {
		if err := p.checkStorageChange(ctx, conf.StoragePools); err != nil {
			return err
		}
	}
	for _, dir := range conf.MediaRoots {
		if slices.Contains(oldRoots, dir) {
			continue
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return fmt.Errorf("找不到镜像目录：%s", dir)
		}
	}
	check := *conf
	check.Instances = nil // Validate normalizes bindings; they are immutable here.
	if err := check.Validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := persist(); err != nil {
		return err
	}
	p.cfg.Provision, p.cfg.ISO, p.cfg.Backup = c.Provision, c.ISO, c.Backup
	p.cfg.StoragePools = conf.StoragePools
	p.cfg.ExtraTemplates, p.cfg.MediaOwners = c.ExtraTemplates, c.MediaOwners
	p.cfg.SnapshotVMState, p.cfg.Forwarding = c.SnapshotVMState, c.Forwarding
	p.Refresh()
	return nil
}
