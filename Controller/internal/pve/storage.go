package pve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

func (s DirectoryStore) supports(content string) bool {
	return s.Content == "" || slices.Contains(strings.Split(s.Content, ","), content)
}

func (p *Provider) CanProvision() bool {
	return p.cfg.Provision != nil && slices.ContainsFunc(p.cfg.StoragePools, func(pool hyperv.StoragePool) bool {
		return pool.Kind == "" || pool.Kind == "system"
	})
}

func (p *Provider) directory(path, kind string) (string, error) {
	content := "images"
	if kind == "backup" {
		content = "backup"
	}
	var name string
	for _, s := range p.stores {
		if s.Path == path && (s.supports(content) || kind == "snapshot" && s.supports("vm-state")) {
			if name != "" {
				return "", fmt.Errorf("目录 %q 对应多个 PVE 存储，请先消除重复映射", path)
			}
			name = s.Name
		}
	}
	if name == "" {
		return "", fmt.Errorf("找不到支持 %s 的 PVE 目录存储：%s", content, path)
	}
	return name, nil
}

// NormalizeStorage updates the compatibility fields when the panel saves
// explicit pools. An empty edit must also clear the old single-store defaults.
func (p *Provider) NormalizeStorage(c *Config) error {
	var system, backup string
	for _, pool := range c.StoragePools {
		for _, path := range pool.Locations {
			store, err := p.directory(path, pool.Kind)
			if err != nil {
				return err
			}
			switch pool.Kind {
			case "", "system":
				if system == "" {
					system = store
				}
			case "backup":
				if backup == "" {
					backup = store
				}
			}
		}
	}
	if c.Provision != nil {
		spec := *c.Provision
		spec.Store = system
		c.Provision = &spec
	}
	c.Backup = backup
	return nil
}

func (p *Provider) storageConfig(c Config, conf *hyperv.Config) error {
	if len(c.StoragePools) == 0 {
		// Preserve historical pool IDs: existing instance records use these IDs
		// and the corresponding "store:" location for retries and disk growth.
		if r := c.Provision; r != nil && r.Store != "" {
			if p.dirs[r.Store] == "" {
				return domain.ErrPVEStorage
			}
			c.StoragePools = append(c.StoragePools, hyperv.StoragePool{ID: stableID(r.Store), Name: "系统盘", Locations: []string{p.dirs[r.Store]}, Kind: "system"})
		}
		if c.Backup != "" {
			if p.dirs[c.Backup] == "" {
				return domain.ErrBackupPath
			}
			c.StoragePools = append(c.StoragePools, hyperv.StoragePool{ID: stableID("backup/" + c.Backup), Name: "备份", Locations: []string{p.dirs[c.Backup]}, Kind: "backup"})
		}
	}
	if err := p.NormalizeStorage(&c); err != nil {
		return err
	}
	conf.StoragePools, conf.BackupRoot = c.StoragePools, ""
	for _, root := range hyperv.PVEBackupRoots(c.StoragePools) {
		if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if info, err := os.Lstat(root); err != nil || !info.IsDir() {
			return domain.ErrBackupPath
		}
		if conf.BackupRoot == "" {
			conf.BackupRoot = root
		}
	}
	return nil
}

func diskPool(pools []hyperv.StoragePool, path string) host.ID {
	for _, pool := range pools {
		if pool.Kind != "backup" && pool.Kind != "snapshot" && slices.Contains(pool.Locations, path) {
			return pool.ID
		}
	}
	return 0
}

func (p *Provider) diskStores(q allocation) (system, data string, err error) {
	for _, pool := range p.cfg.StoragePools {
		for _, path := range pool.Locations {
			switch pool.Kind {
			case "", "system":
				if q.Config.StoragePoolID != 0 && q.Config.StoragePoolID != pool.ID {
					continue
				}
				store, e := p.directory(path, pool.Kind)
				if e != nil {
					return "", "", e
				}
				if q.Location == path || q.Location == store+":" {
					system = store
				}
			case "data":
				if q.DataLocation == path {
					data, err = p.directory(path, pool.Kind)
					if err != nil {
						return "", "", err
					}
				}
			}
		}
	}
	if system == "" || q.DataLocation != "" && (data == "" || q.Config.DataBytes == 0) {
		return "", "", domain.ErrPVEStorage
	}
	if q.Config.DataBytes > 0 && q.DataLocation == "" {
		data = system
	}
	return system, data, nil
}

func (p *Provider) checkStorageChange(ctx context.Context, pools []hyperv.StoragePool) error {
	for _, pool := range pools {
		for _, path := range pool.Locations {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				return fmt.Errorf("找不到 PVE 存储目录：%s", path)
			}
		}
	}
	roots := hyperv.PVEBackupRoots(pools)
	for _, root := range hyperv.PVEBackupRoots(p.cfg.StoragePools) {
		if slices.Contains(roots, root) {
			continue
		}
		files, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if len(files) > 0 {
			return errors.New("当前备份存储中仍有文件，请先迁移备份")
		}
	}
	if p.db != nil {
		var rows []reservation
		if err := p.db.WithContext(ctx).Where("deleted = ?", false).Find(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			for _, store := range []string{r.Store, r.DataStore} {
				if store == "" {
					continue
				}
				path := p.dirs[store]
				if id := diskPool(pools, path); id == 0 || id != diskPool(p.cfg.StoragePools, path) {
					return fmt.Errorf("存储目录 %q 仍被实例 %d 占用，请先迁移", path, r.ID)
				}
			}
		}
	}
	return nil
}

type diskUsage struct{ allocated, used, reserved uint64 }

func remaining(total, used uint64) uint64 {
	return total - min(total, used)
}

func (p *Provider) diskUsage(ctx context.Context) (map[string]diskUsage, error) {
	usage := map[string]diskUsage{}
	add := func(store string, size, used uint64) {
		u := usage[store]
		u.allocated += size
		u.used += used
		u.reserved += remaining(size, used)
		usage[store] = u
	}
	machines := p.allMachines()
	if len(machines) == 0 {
		return usage, nil
	}
	var stats []stat
	if err := p.read(ctx, "qemu", &stats, true); err != nil {
		return nil, err
	}
	present := map[int]bool{}
	for _, s := range stats {
		present[s.VMID] = true
	}
	pending := map[host.ID]reservation{}
	if p.db != nil {
		var rows []reservation
		if err := p.db.WithContext(ctx).Where("deleted = ?", false).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			pending[r.ID] = r
		}
	}
	for _, m := range machines {
		r := pending[m.ID]
		if present[m.VMID] {
			c, err := p.machineConfig(ctx, m, true)
			if err != nil {
				return nil, err
			}
			for _, d := range p.measured(m, c, stat{}).Disks {
				store, _, _ := strings.Cut(d.Path, ":")
				add(store, d.Size, d.FileSize)
				// An interrupted import may not have reached its target size.
				if d.Role == "system" && store == r.Store {
					r.SystemBytes = remaining(r.SystemBytes, d.Size)
				} else if d.Role == "data" && store == r.DataStore {
					r.DataBytes = remaining(r.DataBytes, d.Size)
				}
			}
		}
		add(r.Store, r.SystemBytes, 0)
		add(r.DataStore, r.DataBytes, 0)
	}
	return usage, nil
}

func backupUsage(ctx context.Context, root string) (uint64, error) {
	var size uint64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size += uint64(info.Size())
		}
		return nil
	})
	return size, err
}

func (p *Provider) snapshotUsage(ctx context.Context, root string) (diskUsage, error) {
	var usage diskUsage
	for _, m := range p.allMachines() {
		if err := ctx.Err(); err != nil {
			return usage, err
		}
		id := strconv.Itoa(m.VMID)
		files, err := os.ReadDir(filepath.Join(root, "images", id))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return usage, err
		}
		for _, file := range files {
			if !file.Type().IsRegular() || !strings.HasPrefix(file.Name(), "vm-"+id+"-state-") {
				continue
			}
			info, err := file.Info()
			if err != nil {
				return usage, err
			}
			usage.allocated += uint64(info.Size())
			usage.used += blocks(root, filepath.Join(id, file.Name()))
		}
	}
	return usage, nil
}

func (p *Provider) storage(ctx context.Context) ([]hyperv.StorageLocation, error) {
	rows := []hyperv.StorageLocation{}
	if len(p.cfg.StoragePools) == 0 {
		return rows, nil
	}
	var stats []pool
	if err := p.read(ctx, "storage", &stats, true); err != nil {
		return nil, err
	}
	byStore := map[string]pool{}
	for _, v := range stats {
		byStore[v.Storage] = v
	}
	disks, err := p.diskUsage(ctx)
	if err != nil {
		return nil, err
	}
	// Multiple PVE storage IDs can be directories on the same filesystem.
	// Charge sparse disk commitments there once, regardless of the store ID.
	byDevice := map[string]uint64{}
	for name, usage := range disks {
		if usage.reserved > 0 {
			byDevice[storageDevice(p.dirs[name])] += usage.reserved
		}
	}
	for _, group := range p.cfg.StoragePools {
		var allocated uint64
		start := len(rows)
		provisionable := p.cfg.Provision != nil && (group.Kind == "" || group.Kind == "system")
		for _, path := range group.Locations {
			name, err := p.directory(path, group.Kind)
			if err != nil {
				return nil, err
			}
			v, usage := byStore[name], disks[name]
			device := storageDevice(path)
			if device != "" {
				usage.reserved = byDevice[device]
			}
			switch group.Kind {
			case "backup":
				usage.used, err = backupUsage(ctx, filepath.Join(path, "openqz-pve"))
				usage.allocated = usage.used
			case "snapshot":
				state, e := p.snapshotUsage(ctx, path)
				usage.used, usage.allocated, err = state.used, state.allocated, e
			}
			allocated += usage.allocated
			row := hyperv.StorageLocation{PoolID: group.ID, PoolName: group.Name, Kind: group.Kind, Path: path, Volume: name, Device: device,
				Size: v.Total, Free: v.Avail, Used: usage.used, Allocated: usage.allocated,
				Reserved: usage.reserved, Reserve: group.ReserveBytes, LimitBytes: group.LimitBytes,
				Available:     remaining(remaining(v.Avail, usage.reserved), group.ReserveBytes),
				Provisionable: &provisionable}
			if v.Active == 0 || err != nil {
				row.Error, row.Available = "PVE 存储当前不可用", 0
			}
			rows = append(rows, row)
		}
		if group.LimitBytes > 0 {
			for i := start; i < len(rows); i++ {
				rows[i].Available = min(rows[i].Available, remaining(group.LimitBytes, allocated))
			}
		}
	}
	return rows, nil
}
