package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

func (p *Provider) localDisk(m Machine, volume string) (string, error) {
	store, file, _ := strings.Cut(volume, ":")
	parts := diskFile.FindStringSubmatch(file)
	if p.dirs[store] == "" || parts == nil || parts[1] != strconv.Itoa(m.VMID) || parts[1] != parts[2] || parts[3] != "qcow2" {
		return "", domain.ErrPVEStorage
	}
	path := filepath.Join(p.dirs[store], "images", file)
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return "", domain.ErrPVEStorage
	}
	return path, nil
}

func (p *Provider) configuredMachine(m Machine) bool {
	return slices.ContainsFunc(p.cfg.Machines, func(original Machine) bool {
		// The installed OS may already have changed since enrollment.
		original.OS = m.OS
		return original == m
	})
}

func (p *Provider) ReinstallDisk(ctx context.Context, plan hyperv.ReinstallPlan) (any, error) {
	m, ok := p.machine(plan.Binding.VMID)
	if !ok || m.ID != plan.Binding.ID || m.OS != plan.Binding.GuestOS || plan.Commit == nil {
		return nil, domain.ErrPVEIdentity
	}
	if plan.GuestOS != "windows" && plan.GuestOS != "linux" || !p.cfg.allowsTemplate(plan.Path) || !strings.HasSuffix(plan.Path, "-guest.qcow2") {
		return nil, domain.ErrPVEMedia
	}
	// For configured imports cold() validates UUID/CID, locked system slot,
	// volume ownership and geometry. Only dynamic VMs also own a reservation.
	if plan.GuestOS != m.OS && !p.configuredMachine(m) {
		var r reservation
		if p.db == nil || p.db.WithContext(ctx).Where("id=? AND deleted=?", m.ID, false).Take(&r).Error != nil || r.Machine != m {
			return nil, domain.ErrPVEIdentity
		}
		if err := p.checkOwned(ctx, r); err != nil {
			return nil, err
		}
	}
	return p.cold(ctx, m, "disk.replace", input{Path: plan.Path, Slot: plan.Disk.Slot, PreviousPath: plan.Disk.Path, reinstall: &plan})
}

// Keep the PVE configuration locked while reading or exchanging cold disks.
func (p *Provider) cold(ctx context.Context, m Machine, op string, q input) (result any, err error) {
	c, e := p.config(ctx, m)
	if e != nil {
		return nil, e
	}
	if c.text("lock") != "" || c.text("digest") == "" {
		return nil, domain.ErrPVELocked
	}
	if e = p.qm(ctx, m, "锁定虚拟机", "set", "--lock", "backup", "--digest", c.text("digest")); e != nil {
		return nil, e
	}
	defer func() {
		life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		v, e := p.config(life, m)
		if e == nil && v.text("lock") == "backup" {
			e = p.qm(life, m, "解除备份锁", "unlock")
		}
		err = errors.Join(err, e)
	}()
	vm, e := p.current(ctx, m)
	if e != nil {
		return nil, e
	}
	if vm.State != "Off" {
		return nil, domain.ErrDiskOffline
	}
	snaps, e := p.snapshot(ctx, m, "snapshot.list", input{})
	if e != nil {
		return nil, e
	}
	if len(snaps.([]hyperv.Snapshot)) > 0 {
		return nil, domain.ErrBackupChain
	}
	if op == "backup.export" {
		if !slices.Contains(hyperv.PVEBackupRoots(p.cfg.StoragePools), filepath.Dir(q.Path)) {
			return nil, domain.ErrBackupPath
		}
		for _, d := range vm.Disks {
			src, e := p.localDisk(m, d.Path)
			if e != nil {
				return nil, e
			}
			dst := filepath.Join(q.Path, fmt.Sprintf("%s%d.qcow2", strings.ToLower(d.Controller), d.Location))
			if _, e = p.run(ctx, "qemu-img", "convert", "-f", "qcow2", "-O", "qcow2", src, dst); e != nil {
				return nil, domain.PVECommand("备份磁盘")
			}
		}
		return true, nil
	}
	for _, d := range vm.Disks {
		if d.Slot != q.Slot || q.PreviousPath != d.Path {
			continue
		}
		if q.reinstall != nil && (vm.Generation != q.reinstall.Generation || d.Role != "system" || d.Size != q.reinstall.Disk.Size) {
			return nil, domain.ErrTemplateMismatch
		}
		dst, e := p.localDisk(m, d.Path)
		if e != nil {
			return nil, e
		}
		if !strings.HasSuffix(q.Path, ".qcow2") {
			return nil, domain.ErrPVEMedia
		}
		raw, e := p.run(ctx, "qemu-img", "info", "-f", "qcow2", "--output=json", q.Path)
		var info struct {
			Size    uint64 `json:"virtual-size"`
			Backing string `json:"backing-filename"`
			Data    string `json:"data-file"`
			Format  struct {
				Data struct {
					File string `json:"data-file"`
				} `json:"data"`
			} `json:"format-specific"`
		}
		if e != nil || json.Unmarshal(raw, &info) != nil || info.Size == 0 || info.Size > d.Size || info.Backing != "" || info.Data != "" || info.Format.Data.File != "" {
			return nil, domain.ErrTemplateMismatch
		}
		file, e := os.CreateTemp(filepath.Dir(dst), ".openqz-*.qcow2")
		if e != nil {
			return nil, e
		}
		tmp := file.Name()
		defer os.Remove(tmp)
		if e = file.Close(); e != nil {
			return nil, e
		}
		if _, e = p.run(ctx, "qemu-img", "convert", "-f", "qcow2", "-O", "qcow2", q.Path, tmp); e != nil {
			return nil, domain.PVECommand("准备还原磁盘")
		}
		if info.Size < d.Size {
			if _, e = p.run(ctx, "qemu-img", "resize", "-f", "qcow2", tmp, fmt.Sprint(d.Size)); e != nil {
				return nil, domain.PVECommand("调整还原磁盘容量")
			}
		}
		if _, e = p.run(ctx, "qemu-img", "check", "-f", "qcow2", tmp); e != nil {
			return nil, domain.PVECommand("校验还原磁盘")
		}
		check, e := p.config(ctx, m)
		if e != nil {
			return nil, e
		}
		key := strings.ToLower(d.Controller) + strconv.Itoa(d.Location)
		if check.text("lock") != "backup" || c.text(key) != check.text(key) {
			return nil, domain.ErrPVEState
		}
		if q.reinstall != nil {
			return p.installImage(ctx, m, *q.reinstall, check, tmp, dst)
		}
		if e = os.Rename(tmp, dst); e != nil {
			return nil, e
		}
		return p.current(ctx, m)
	}
	return nil, domain.ErrPVEStorage
}

func (p *Provider) installImage(ctx context.Context, m Machine, plan hyperv.ReinstallPlan, locked config, tmp, dst string) (result any, err error) {
	// Keep the old inode until both readback and the binding transaction succeed.
	previous := tmp + ".previous"
	if err = os.Link(dst, previous); err != nil {
		return nil, err
	}
	replaced := false
	defer func() {
		if err != nil && replaced {
			if restore := os.Rename(previous, dst); restore != nil {
				err = errors.Join(err, fmt.Errorf("restore original disk at %s: %w", previous, restore))
			}
			return
		}
		os.Remove(previous)
	}()
	var update func(*gorm.DB) error
	changed := m.OS != plan.GuestOS
	if changed {
		// Match provisioning: Windows reads local RTC time, Linux reads UTC.
		// Only change the configuration under our own lock and digest.
		local := "0"
		if plan.GuestOS == "windows" {
			local = "1"
		}
		life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err = p.setLockedRTC(life, m, locked, local); err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
				defer cancel()
				c, readErr := p.config(life, m)
				if readErr == nil {
					previous := ""
					if rtc, ok := locked["localtime"]; ok {
						previous = fmt.Sprint(rtc)
					}
					readErr = p.setLockedRTC(life, m, c, previous)
				}
				err = errors.Join(err, readErr)
			}
		}()
		after, e := p.config(ctx, m)
		if e != nil {
			return nil, e
		}
		if after.text("lock") != "backup" || after.text(m.System) != locked.text(m.System) || fmt.Sprint(after["localtime"]) != local {
			return nil, domain.ErrPVEState
		}
		if !p.configuredMachine(m) {
			update = func(tx *gorm.DB) error {
				res := tx.Model(&reservation{}).Where("id=? AND uuid=? AND os=? AND deleted=?", m.ID, m.UUID, m.OS, false).Update("os", plan.GuestOS)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return domain.ErrPVEIdentity
				}
				return nil
			}
		}
	}
	if err = os.Rename(tmp, dst); err != nil {
		return nil, err
	}
	replaced = true
	vm, err := p.current(ctx, m)
	if err != nil {
		return nil, err
	}
	if vm.State != "Off" || vm.Generation != plan.Generation || !slices.ContainsFunc(vm.Disks, func(d hyperv.Disk) bool {
		return d.Role == "system" && d.Slot == plan.Disk.Slot && d.Path == plan.Disk.Path && d.Size == plan.Disk.Size
	}) {
		return nil, domain.ErrPVEState
	}
	if err = plan.Commit(update); err != nil {
		return nil, err
	}
	if changed {
		m.OS = plan.GuestOS
		p.mu.Lock()
		p.machines[m.UUID] = m
		p.mu.Unlock()
	}
	return vm, nil
}

func (p *Provider) setLockedRTC(ctx context.Context, m Machine, c config, local string) error {
	if c.text("lock") != "backup" || c.text("digest") == "" {
		return domain.ErrPVELocked
	}
	key := "--localtime"
	if local == "" {
		key, local = "--delete", "localtime"
	}
	return p.qm(ctx, m, "更新系统时钟", "set", key, local, "--skiplock", "1", "--digest", c.text("digest"))
}
