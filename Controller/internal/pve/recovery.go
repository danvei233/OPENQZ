package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
		if p.cfg.Backup == "" || filepath.Dir(q.Path) != p.backupRoot() {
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
		}
		if e != nil || json.Unmarshal(raw, &info) != nil || info.Size == 0 || info.Size > d.Size || info.Backing != "" {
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
		if e = os.Rename(tmp, dst); e != nil {
			return nil, e
		}
		return p.current(ctx, m)
	}
	return nil, domain.ErrPVEStorage
}
func (p *Provider) backupRoot() string { return filepath.Join(p.dirs[p.cfg.Backup], "openqz-pve") }
