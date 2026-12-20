package hyperv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type Snapshot struct {
	ID      host.ID   `json:"id"`
	GUID    string    `json:"guid"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

func (s *Service) snapshot(ctx context.Context, b Binding, r Request) (any, error) {
	h := map[string]any{"vmId": b.VMID}
	switch r.Action {
	case "snapshot.list":
		raw, e := s.Platform.Execute(ctx, r.Action, h)
		if e != nil {
			return nil, e
		}
		var rows []Snapshot
		if e = json.Unmarshal(raw, &rows); e != nil {
			return nil, e
		}
		ids, e := s.Ledger.resources(ctx, "snapshot", b.ID)
		if e != nil {
			return nil, e
		}
		for i := range rows {
			for _, p := range ids {
				if strings.EqualFold(rows[i].GUID, p.Ref) {
					rows[i].ID = p.ID
					break
				}
			}
		}
		return rows, nil
	case "snapshot.create":
		p, e := params[struct {
			ID                host.ID
			Name, Consistency string
		}](r.Params)
		if e != nil {
			return nil, e
		}
		if p.ID <= 0 || len(p.Name) > 96 || strings.TrimSpace(p.Name) == "" || strings.ContainsAny(p.Name, "\r\n\x00") {
			return nil, domain.ErrSnapshotName
		}
		existing, e := s.Ledger.resources(ctx, "snapshot", b.ID)
		if e != nil {
			return nil, e
		}
		for _, a := range existing {
			if p.ID == a.ID {
				return nil, domain.ErrSnapshotConflict
			}
		}
		if p.Consistency == "" {
			p.Consistency = s.Config.SnapshotConsistency
			if p.Consistency == "" {
				p.Consistency = "application"
			}
		}
		cpType := map[string]string{"application": "ProductionOnly", "standard": "Standard"}[p.Consistency]
		if cpType == "" {
			return nil, domain.ErrSnapshotType
		}
		h["label"], h["checkpointType"] = fmt.Sprintf("OpenQZ-%d %s", p.ID, p.Name), cpType
		raw, e := s.Platform.Execute(ctx, r.Action, h)
		if e != nil {
			return nil, e
		}
		var x Snapshot
		if e = json.Unmarshal(raw, &x); e != nil {
			return nil, e
		}
		x.ID = p.ID
		e = s.Ledger.pin(s.Ledger.db.WithContext(ctx), "snapshot", b.ID, x.ID, strings.ToLower(x.GUID))
		return x, e
	default:
		p, e := params[struct{ ID host.ID }](r.Params)
		if e != nil {
			return nil, e
		}
		g, e := s.Ledger.ref(ctx, "snapshot", b.ID, p.ID)
		if e != nil {
			return nil, fmt.Errorf("snapshot %d: %w", p.ID, e)
		}
		h["guid"] = g
		return s.Platform.Execute(ctx, r.Action, h)
	}
}

type Backup struct {
	ID         host.ID            `json:"id"`
	VMID       string             `json:"vmId"`
	At         time.Time          `json:"at"`
	Files      map[string]string  `json:"files"`
	Volumes    map[host.ID]string `json:"volumes"`
	VerifiedAt *time.Time         `json:"verifiedAt,omitempty"`
}

const backupManifest = "openqz-backup.json"

func PVEBackupRoots(pools []StoragePool) []string {
	var roots []string
	for _, pool := range pools {
		if pool.Kind == "backup" {
			for _, dir := range pool.Locations {
				roots = append(roots, filepath.Join(dir, "openqz-pve"))
			}
		}
	}
	return roots
}

func (s *Service) backupDir(b Binding, id host.ID) (string, error) {
	if s.Config.BackupRoot == "" || id <= 0 {
		return "", errors.New("configured backup root and positive backup ID required")
	}
	name := fmt.Sprintf("host-%d-vm-%s-backup-%d", s.Config.HostID, b.VMID, id)
	if s.Config.VSOCK != nil {
		// The ledger stores the directory basename. Search every configured
		// root so changing placement order cannot orphan previous exports.
		var found string
		for _, root := range PVEBackupRoots(s.Config.StoragePools) {
			candidate := filepath.Join(root, name)
			if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return "", err
			}
			if found != "" {
				return "", domain.ErrBackupConflict
			}
			found = candidate
		}
		if found != "" {
			return found, nil
		}
	}
	root, e := filepath.EvalSymlinks(s.Config.BackupRoot)
	if e != nil {
		return "", e
	}
	return filepath.Join(root, name), nil
}
func walkFiles(ctx context.Context, dir string) (map[string]string, error) {
	out := map[string]string{}
	e := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("backup contains a nonregular file")
		}
		rel, e := filepath.Rel(dir, p)
		if e != nil {
			return e
		}
		if rel == backupManifest || rel == backupManifest+".tmp" {
			return nil
		}
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		defer f.Close()
		h := sha256.New()
		if _, e = io.Copy(h, contextReader{ctx, f}); e != nil {
			return e
		}
		out[filepath.ToSlash(rel)] = hex.EncodeToString(h.Sum(nil))
		return nil
	})
	return out, e
}
func loadBackup(dir string, b Binding, id host.ID) (Backup, error) {
	var m Backup
	v, e := os.Lstat(dir)
	if e != nil {
		return m, e
	}
	if !v.IsDir() || v.Mode()&os.ModeSymlink != 0 {
		return m, domain.ErrBackupPath
	}
	resolved, e := filepath.EvalSymlinks(dir)
	if e != nil || !strings.EqualFold(resolved, dir) {
		return m, domain.ErrBackupPathMismatch
	}
	path, e := secureFile(dir, filepath.Join(dir, backupManifest))
	if e != nil {
		return m, e
	}
	f, e := os.Open(path)
	if e != nil {
		return m, e
	}
	defer f.Close()
	if e = Decode(f, &m); e != nil {
		return m, e
	}
	if m.ID != id || m.VMID != b.VMID || len(m.Files) == 0 {
		return m, domain.ErrBackupManifest
	}
	return m, nil
}
func saveBackup(dir string, m Backup) error {
	p := filepath.Join(dir, backupManifest+".tmp")
	f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(marshal(m))
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	return os.Rename(p, filepath.Join(dir, backupManifest))
}
func verifyBackup(ctx context.Context, dir string, m Backup) error {
	rows, e := walkFiles(ctx, dir)
	if e != nil {
		return e
	}
	if len(rows) != len(m.Files) {
		return domain.ErrBackupFiles
	}
	for k, v := range rows {
		if m.Files[k] != v {
			return fmt.Errorf("backup checksum mismatch: %s", k)
		}
	}
	return nil
}
func (s *Service) backup(ctx context.Context, b Binding, r Request) (any, error) {
	if r.Action == "backup.list" {
		ids, e := s.Ledger.resources(ctx, "backup", b.ID)
		if e != nil {
			return nil, e
		}
		rows := []Backup{}
		for _, x := range ids {
			dir, e := s.backupDir(b, x.ID)
			if e != nil {
				return nil, e
			}
			m, e := loadBackup(dir, b, x.ID)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			rows = append(rows, m)
		}
		return rows, nil
	}
	p, e := params[struct {
		ID       host.ID
		VolumeID host.ID
	}](r.Params)
	if e != nil {
		return nil, e
	}
	dir, e := s.backupDir(b, p.ID)
	if e != nil {
		return nil, e
	}
	if r.Action == "backup.create" {
		ids, e := s.Ledger.resources(ctx, "backup", b.ID)
		if e != nil {
			return nil, e
		}
		for _, x := range ids {
			if x.ID == p.ID {
				return nil, domain.ErrBackupConflict
			}
		}
		v, e := s.observe(ctx, b)
		if e != nil {
			return nil, e
		}
		if v.State != "Off" {
			return nil, domain.ErrColdBackup
		}
		var required uint64
		for _, d := range v.Disks {
			if d.Parent != "" {
				return nil, domain.ErrBackupChain
			}
			required += d.Size
		}
		if s.Config.VSOCK != nil {
			locations, err := s.storageLocations(ctx)
			if err != nil {
				return nil, err
			}
			var best StorageLocation
			for _, location := range locations {
				if location.Kind == "backup" && location.Error == "" && location.Available >= required && location.Available > best.Available {
					best = location
				}
			}
			if best.Path == "" {
				return nil, domain.StorageShortage(0, required)
			}
			dir = filepath.Join(best.Path, "openqz-pve", filepath.Base(dir))
		}
		if e = os.Mkdir(dir, 0700); e != nil {
			return nil, e
		}
		if _, e = s.Platform.Execute(ctx, "backup.export", map[string]any{"vmId": b.VMID, "path": dir}); e != nil {
			return nil, e
		}
		files, e := walkFiles(ctx, dir)
		if e != nil {
			return nil, e
		}
		if len(files) == 0 {
			return nil, domain.ErrBackupEmpty
		}
		m := Backup{ID: p.ID, VMID: b.VMID, At: time.Now().UTC(), Files: files, Volumes: map[host.ID]string{}}
		for _, d := range v.Disks {
			if d.ID <= 0 || d.Path == "" {
				continue
			}
			if s.Config.VSOCK != nil {
				name := fmt.Sprintf("%s%d.qcow2", strings.ToLower(d.Controller), d.Location)
				if files[name] == "" {
					return nil, domain.ErrBackupDisk
				}
				m.Volumes[d.ID] = name
				continue
			}
			for path := range files {
				if strings.EqualFold(filepath.Base(path), filepath.Base(d.Path)) && kindOf(path) == "image" {
					if m.Volumes[d.ID] != "" {
						return nil, errors.New("multiple exported disks match a volume")
					}
					m.Volumes[d.ID] = path
				}
			}
			if m.Volumes[d.ID] == "" {
				return nil, fmt.Errorf("exported volume %d is missing", d.ID)
			}
		}
		if e = saveBackup(dir, m); e != nil {
			return nil, e
		}
		return m, s.Ledger.pin(s.Ledger.db.WithContext(ctx), "backup", b.ID, p.ID, filepath.Base(dir))
	}
	ref, e := s.Ledger.ref(ctx, "backup", b.ID, p.ID)
	if e != nil {
		return nil, e
	}
	if ref != filepath.Base(dir) {
		return nil, domain.ErrBackupPathMismatch
	}
	if r.Action == "backup.delete" {
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
	}
	m, e := loadBackup(dir, b, p.ID)
	if e != nil {
		return nil, e
	}
	switch r.Action {
	case "backup.verify":
		if e = verifyBackup(ctx, dir, m); e != nil {
			return nil, e
		}
		now := time.Now().UTC()
		m.VerifiedAt = &now
		return m, saveBackup(dir, m)
	case "backup.restore":
		d, e := b.disk(p.VolumeID)
		if e != nil {
			return nil, e
		}
		if e = verifyBackup(ctx, dir, m); e != nil {
			return nil, e
		}
		path := m.Volumes[d.ID]
		if path == "" || !filepath.IsLocal(filepath.FromSlash(path)) {
			return nil, domain.ErrBackupDisk
		}
		src, e := secureFile(dir, filepath.Join(dir, filepath.FromSlash(path)))
		if e != nil {
			return nil, e
		}
		return s.replaceDisk(ctx, b, r, d, src)
	case "backup.delete":
		return true, os.RemoveAll(dir)
	}
	return nil, errors.New("unknown backup operation")
}
