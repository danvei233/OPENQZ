package hyperv

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"openqz/controller/internal/media"
	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

type Media struct {
	SystemID    string    `json:"systemId,omitempty"`
	DisplayName string    `json:"displayName,omitempty"`
	Generation  int       `json:"generation,omitempty"`
	VirtualSize uint64    `json:"virtualSize,omitempty"`
	GuestOS     string    `json:"guestOs,omitempty"`
	OSType      string    `json:"osType,omitempty"`
	OSFrom      string    `json:"osFrom,omitempty"`
	ID          host.ID   `json:"id,omitempty"`
	Ref         string    `json:"ref"`
	Kind        string    `json:"kind"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ModifiedAt  time.Time `json:"modifiedAt"`
	path        string
}
type Catalog struct {
	Revision   string    `json:"revision"`
	ObservedAt time.Time `json:"observedAt"`
	Unchanged  bool      `json:"unchanged"`
	Items      []Media   `json:"items,omitempty"`
}

func within(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && filepath.IsLocal(rel)
}
func secureFile(root, path string) (string, error) {
	anchor, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil {
		return "", e
	}
	if !within(anchor, resolved) {
		return "", errors.New("resolved file leaves its configured directory")
	}
	v, e := os.Stat(resolved)
	if e != nil {
		return "", e
	}
	if !v.Mode().IsRegular() {
		return "", errors.New("expected a regular file")
	}
	return resolved, nil
}
func kindOf(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".iso":
		return "iso"
	case ".vhd", ".vhdx":
		return "image"
	}
	return ""
}

// MediaCandidate is restricted to host settings. Unregistered files have no
// usable media ID, but their opaque ref can be used to add a sidecar.
type MediaCandidate struct {
	Media
	Root         string   `json:"root"`
	RelativePath string   `json:"relativePath"`
	Tags         []string `json:"tags"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason,omitempty"`
	Version      string   `json:"version"`
	source       fs.FileInfo
	sideVersion  string
}

type MediaMetaEdit struct {
	Ref         string   `json:"ref"`
	Version     string   `json:"version"`
	SystemID    string   `json:"systemId"`
	DisplayName string   `json:"displayName"`
	GuestOS     string   `json:"guestOs"`
	OSType      string   `json:"osType"`
	Generation  int      `json:"generation"`
	VirtualSize uint64   `json:"virtualSize"`
	Tags        []string `json:"tags"`
}

func mediaKey(root, rel string) string {
	h := sha256.Sum256([]byte(strings.ToLower(root) + "\x00" + strings.ToLower(filepath.ToSlash(rel))))
	return hex.EncodeToString(h[:])
}
func mediaID(ref string) host.ID {
	digest, _ := hex.DecodeString(ref)
	id := host.ID(binary.BigEndian.Uint64(digest[:8]) & 0x7fffffffffffffff)
	if id == 0 {
		return 1
	}
	return id
}
func (s *Service) scanCandidates(ctx context.Context, directories map[string]time.Time) ([]MediaCandidate, error) {
	rows := []MediaCandidate{}
	refs := map[string]int{}
	systems := map[string]int{}
	for _, root := range s.Config.MediaRoots {
		anchor, e := filepath.EvalSymlinks(root)
		if e != nil {
			return nil, e
		}
		dir, e := os.OpenRoot(anchor)
		if e != nil {
			return nil, e
		}
		e = fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rel := filepath.FromSlash(name)
			path := filepath.Join(anchor, rel)
			kind := kindOf(path)
			if s.Config.VSOCK != nil {
				if kind == "image" {
					kind = ""
				}
				if strings.HasSuffix(strings.ToLower(path), "-guest.qcow2") {
					kind = "image"
				}
			}
			if d.IsDir() {
				v, err := d.Info()
				if err == nil {
					directories[path] = v.ModTime()
				}
				return err
			}
			if !d.Type().IsRegular() || kind == "" {
				return nil
			}
			v, e := d.Info()
			if e != nil {
				return e
			}
			ref := mediaKey(root, rel)
			refs[ref]++
			meta := media.ReadSidecar(dir, rel, kind == "image")
			if !meta.Modified.IsZero() {
				directories[path+media.Suffix] = meta.Modified
			}
			if meta.Status == "ready" {
				systems[strings.ToLower(meta.SystemID)]++
			}
			candidate := MediaCandidate{
				Media: Media{
					SystemID: meta.SystemID, DisplayName: meta.DisplayName, GuestOS: meta.GuestOS, OSType: meta.OSType,
					Generation: meta.Generation, VirtualSize: meta.VirtualSize,
					Ref: ref, Kind: kind, Name: d.Name(), Size: v.Size(), ModifiedAt: v.ModTime().UTC(), path: path,
				},
				Root: root, RelativePath: rel, Tags: meta.Tags, Status: meta.Status, Reason: meta.Reason,
				source: v, sideVersion: meta.Version,
			}
			if meta.Version != "" {
				// Detect replacement of the image itself, including files with no sidecar yet.
				version := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d", ref, meta.Version, v.Size(), v.ModTime().UnixNano())))
				candidate.Version = hex.EncodeToString(version[:])
			}
			rows = append(rows, candidate)
			return nil
		})
		dir.Close()
		if e != nil {
			return nil, e
		}
	}
	for i := range rows {
		m := &rows[i]
		switch {
		case refs[m.Ref] > 1:
			m.Status, m.Reason, m.Version = "invalid", "介质路径重复，请检查目录和文件名", ""
		case m.Status != "ready":
			continue
		case systems[strings.ToLower(m.SystemID)] > 1:
			m.Status, m.Reason = "duplicate", "该系统指纹在本节点重复"
		default:
			m.OSFrom = "meta"
		}
	}
	slices.SortFunc(rows, func(a, b MediaCandidate) int { return strings.Compare(a.Ref, b.Ref) })
	return rows, nil
}

func (s *Service) MediaCandidates(ctx context.Context) ([]MediaCandidate, error) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.scanCandidates(ctx, make(map[string]time.Time))
}

func (s *Service) UpdateMediaMeta(ctx context.Context, edit MediaMetaEdit) error {
	// Serialize the scan, uniqueness check and replacement with both other
	// edits and provider configuration changes. Never accept a path as input.
	s.configMu.Lock()
	defer s.configMu.Unlock()
	candidates, err := s.scanCandidates(ctx, make(map[string]time.Time))
	if err != nil {
		return err
	}
	var target *MediaCandidate
	for i := range candidates {
		m := &candidates[i]
		if m.Ref == edit.Ref {
			target = m
		} else if (m.Status == "ready" || m.Status == "duplicate") && strings.EqualFold(m.SystemID, edit.SystemID) {
			return errors.New("该系统指纹在本节点已使用")
		}
	}
	if target == nil {
		return domain.ErrMediaUnavailable
	}
	if target.Version == "" || edit.Version != target.Version {
		return errors.New("元数据已变动或不可编辑，请刷新后重试")
	}
	root, err := os.OpenRoot(target.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = ctx.Err(); err != nil {
		return err
	}
	err = media.UpdateSidecar(root, target.RelativePath, target.source, target.sideVersion, target.Kind == "image", media.Metadata{
		SystemID: edit.SystemID, DisplayName: strings.TrimSpace(edit.DisplayName),
		GuestOS: strings.ToLower(strings.TrimSpace(edit.GuestOS)), OSType: strings.ToLower(strings.TrimSpace(edit.OSType)), Tags: edit.Tags,
		Generation: edit.Generation, VirtualSize: edit.VirtualSize,
	})
	if err != nil {
		return err
	}
	s.cache.mu.Lock()
	s.cache.value = Catalog{}
	s.cache.mu.Unlock()
	return nil
}

func (s *Service) scanMedia(directories map[string]time.Time) (Catalog, error) {
	candidates, err := s.scanCandidates(context.Background(), directories)
	if err != nil {
		return Catalog{}, err
	}
	var rows []Media
	for _, m := range candidates {
		if m.Status != "ready" {
			continue
		}
		// Preserve provider-local file handles. The master maps systemId to
		// a public template ID independently of this node's filesystem.
		configured := filepath.Join(m.Root, m.RelativePath)
		for candidate, assigned := range s.Config.MediaIDs {
			if strings.EqualFold(filepath.Clean(candidate), configured) {
				m.ID = assigned
				break
			}
		}
		if m.ID == 0 {
			m.ID = mediaID(m.Ref)
			if err := s.Ledger.pin(s.Ledger.db, "media", 0, m.ID, strings.ToLower(configured)); err != nil {
				return Catalog{}, fmt.Errorf("register media %s: %w", m.Name, err)
			}
		}
		rows = append(rows, m.Media)
	}
	h := sha256.Sum256(marshal(rows))
	return Catalog{Revision: hex.EncodeToString(h[:]), ObservedAt: time.Now().UTC(), Items: rows}, nil
}

type catalogCache struct {
	mu          sync.Mutex
	value       Catalog
	directories map[string]time.Time
}

func (c *catalogCache) directoriesUnchanged() bool {
	for path, stamp := range c.directories {
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Equal(stamp) {
			return false
		}
	}
	return true
}

func (s *Service) catalog(refresh bool) (Catalog, error) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if !refresh && !s.cache.value.ObservedAt.IsZero() && time.Since(s.cache.value.ObservedAt) < 30*time.Second && s.cache.directoriesUnchanged() {
		return s.cache.value, nil
	}
	directories := make(map[string]time.Time)
	v, e := s.scanMedia(directories)
	if e == nil {
		s.cache.value = v
		s.cache.directories = directories
	}
	return v, e
}
func (s *Service) media(raw json.RawMessage) (any, error) {
	p, e := params[struct {
		Kind, IfRevision string
		Refresh          bool
	}](raw)
	if e != nil {
		return nil, e
	}
	if p.Kind != "" && p.Kind != "iso" && p.Kind != "image" {
		return nil, domain.ErrMediaType
	}
	v, e := s.catalog(p.Refresh)
	if e != nil {
		return nil, e
	}
	if p.IfRevision == v.Revision {
		v.Unchanged = true
		v.Items = nil
		return v, nil
	}
	if p.Kind != "" {
		rows := []Media{}
		for _, m := range v.Items {
			if m.Kind == p.Kind {
				rows = append(rows, m)
			}
		}
		v.Items = rows
	}
	return v, nil
}
func (s *Service) mediaPath(id host.ID, ref, kind string) (string, error) {
	item, err := s.resolveMedia(id, ref, kind)
	return item.path, err
}
func (s *Service) resolveMedia(id host.ID, ref, kind string) (Media, error) {
	if id <= 0 {
		return Media{}, domain.ErrMediaSelection
	}
	if ref != "" {
		if v, e := hex.DecodeString(ref); e != nil || len(v) != 32 {
			return Media{}, errors.New("invalid provider media reference")
		}
	}
	c, e := s.catalog(true)
	if e != nil {
		return Media{}, e
	}
	for _, m := range c.Items {
		if m.ID == id && (ref == "" || m.Ref == ref) && m.Kind == kind {
			for _, r := range s.Config.MediaRoots {
				a, e := filepath.EvalSymlinks(r)
				if e == nil && within(a, m.path) {
					m.path, e = secureFile(a, m.path)
					return m, e
				}
			}
		}
	}
	return Media{}, domain.ErrMediaUnavailable
}
func copyFile(ctx context.Context, src, dst string) error {
	a, e := os.Open(src)
	if e != nil {
		return e
	}
	defer a.Close()
	b, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(b, contextReader{ctx, a})
	if e == nil {
		e = b.Sync()
	}
	if e = errors.Join(e, b.Close()); e != nil {
		return errors.Join(e, os.Remove(dst))
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.Reader.Read(b)
}

type diskReinstaller interface {
	ReinstallDisk(context.Context, ReinstallPlan) (any, error)
}

// ReinstallPlan lets PVE keep the VM locked until the disk, native reservation
// and Guest binding agree. Commit runs only after native readback succeeds.
type ReinstallPlan struct {
	Binding    Binding
	Disk       Disk
	Path       string
	Generation int
	GuestOS    string
	Commit     func(update func(*gorm.DB) error) error
}

func (s *Service) reinstall(ctx context.Context, b Binding, r Request, id host.ID, ref, expectedOS string) (any, error) {
	item, e := s.resolveMedia(id, ref, "image")
	if e != nil {
		return nil, e
	}
	if (item.GuestOS != "linux" && item.GuestOS != "windows") || (expectedOS != "" && item.GuestOS != expectedOS) {
		return nil, domain.ErrTemplateMismatch
	}
	var d DiskBinding
	for _, m := range b.Disks {
		if m.Role == "system" {
			if d.ID != 0 {
				return nil, domain.ErrSystemDisk
			}
			d = m
		}
	}
	if d.ID == 0 {
		return nil, domain.ErrSystemDisk
	}
	native, ok := s.Guest.(NativeGuest)
	if !ok || native.issuer == nil {
		return nil, domain.ErrGuestBinding
	}
	suffix, peer := "-guest.vhdx", strings.ToLower(b.VMID)
	if s.Config.VSOCK != nil {
		suffix = "-guest.qcow2"
		peer = s.Config.VSOCK[b.VMID]
		if s.Config.ResolveCID != nil {
			peer = s.Config.ResolveCID(b.VMID)
		}
	}
	if !strings.HasSuffix(strings.ToLower(item.path), suffix) {
		return nil, domain.ErrTemplate
	}
	if !s.Config.matchesPeer(b, peer) {
		return nil, domain.ErrGuestBindingMismatch
	}
	vm, prev, err := s.replacementDisk(ctx, b, d)
	if err != nil {
		return nil, err
	}
	if item.Generation != vm.Generation || item.VirtualSize > prev.Size {
		return nil, domain.ErrTemplateMismatch
	}
	changed := b.GuestOS != item.GuestOS
	var record *instanceRecord
	db := s.Ledger.db.WithContext(ctx)
	if changed {
		if b.GuestOS != "linux" && b.GuestOS != "windows" {
			return nil, domain.ErrGuestBinding
		}
		if _, err := s.Config.binding(b.ID); err == nil {
			if expectedOS == "" {
				return nil, domain.ErrGuestBinding
			}
			if err := s.checkImportReinstall(db, b, vm); err != nil {
				return nil, err
			}
		} else {
			record = &instanceRecord{}
			if err := db.Where("host_id=? AND id=? AND state=?", s.Config.HostID, b.ID, "ready").Take(record).Error; err != nil {
				return nil, err
			}
			var active Binding
			if json.Unmarshal([]byte(record.Binding), &active) != nil || !reflect.DeepEqual(active, b) {
				return nil, domain.ErrGuestBindingMismatch
			}
		}
	}
	var existing guestEnrollment
	err = db.Where("host_id=? AND instance_id=?", s.Config.HostID, b.ID).Take(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil && (existing.Peer != peer || existing.ProviderRef != b.VMID || existing.Transport != string(s.Config.guestTransport())) {
		return nil, domain.ErrGuestBindingMismatch
	}
	commit := func(update func(*gorm.DB) error) error {
		return s.commitReinstall(ctx, record, b, item.GuestOS, peer, update)
	}
	if s.Config.VSOCK != nil {
		provider, ok := s.Platform.(diskReinstaller)
		if !ok {
			return nil, domain.ErrPVEPlatform
		}
		return provider.ReinstallDisk(ctx, ReinstallPlan{Binding: b, Disk: prev, Path: item.path, Generation: item.Generation, GuestOS: item.GuestOS, Commit: commit})
	}
	payload := map[string]any{"generation": item.Generation, "size": prev.Size}
	if changed {
		payload["guestOs"] = item.GuestOS
		if record != nil {
			payload["owner"] = record.storageParams()
		}
	}
	result, err := s.replaceVHD(ctx, b, r, prev, item.path, payload)
	if err != nil {
		return nil, err
	}
	if err := commit(nil); err != nil {
		var before struct{ PreviousSecureBoot string }
		_ = json.Unmarshal(result, &before)
		life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, rollback := s.Platform.Execute(life, "disk.replace", map[string]any{"vmId": b.VMID, "slot": d.Slot, "previousPath": payload["path"], "path": prev.Path, "secureBoot": before.PreviousSecureBoot})
		return nil, errors.Join(err, rollback)
	}
	return result, nil
}

func (s *Service) commitReinstall(ctx context.Context, record *instanceRecord, b Binding, guestOS, peer string, update func(*gorm.DB) error) error {
	s.Ledger.enrollMu.Lock()
	defer s.Ledger.enrollMu.Unlock()
	life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.Ledger.db.WithContext(life).Transaction(func(tx *gorm.DB) error {
		if b.GuestOS != guestOS && record == nil {
			row := importedGuestOS{HostID: s.Config.HostID, InstanceID: b.ID, VMID: b.VMID, GuestOS: guestOS}
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		} else if b.GuestOS != guestOS {
			b.GuestOS = guestOS
			res := tx.Model(record).Where("state=? AND binding=?", "ready", record.Binding).Update("binding", string(marshal(b)))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return domain.ErrGuestBindingMismatch
			}
		}
		if update != nil {
			if err := update(tx); err != nil {
				return err
			}
		}
		// Allow one fresh CSR, retaining the previous pin until it arrives.
		return tx.Model(&guestEnrollment{}).Where("host_id=? AND instance_id=? AND peer=?", s.Config.HostID, b.ID, peer).Update("reinstall_pending", true).Error
	})
}

func (s *Service) replacementDisk(ctx context.Context, b Binding, d DiskBinding) (Observed, Disk, error) {
	v, e := s.observe(ctx, b)
	if e != nil {
		return v, Disk{}, e
	}
	if v.State != "Off" {
		return v, Disk{}, domain.ErrDiskOffline
	}
	var prev Disk
	for _, disk := range v.Disks {
		if disk.ID == d.ID && disk.Slot == d.Slot {
			prev = disk
		}
	}
	if prev.Path == "" || prev.Parent != "" {
		return v, Disk{}, domain.ErrDiskFile
	}
	return v, prev, nil
}

func (s *Service) replaceDisk(ctx context.Context, b Binding, r Request, d DiskBinding, src string) (any, error) {
	_, prev, e := s.replacementDisk(ctx, b, d)
	if e != nil {
		return nil, e
	}
	if s.Config.VSOCK != nil {
		return s.Platform.Execute(ctx, "disk.replace", map[string]any{"vmId": b.VMID, "slot": d.Slot, "path": src, "previousPath": prev.Path})
	}
	return s.replaceVHD(ctx, b, r, prev, src, map[string]any{})
}

func (s *Service) replaceVHD(ctx context.Context, b Binding, r Request, prev Disk, src string, payload map[string]any) (json.RawMessage, error) {
	dir := filepath.Dir(prev.Path)
	dst := filepath.Join(dir, "openqz-"+strconv.FormatInt(int64(b.ID), 10)+"-"+strconv.FormatInt(int64(prev.ID), 10)+"-"+strconv.FormatInt(int64(r.TaskID), 10)+filepath.Ext(src))
	if e := copyFile(ctx, src, dst); e != nil {
		return nil, e
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, os.Remove(dst))
	}
	// Once the native exchange starts, allow readback or rollback even if
	// the client disconnects. The potentially long copy remains cancellable.
	life, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	payload["vmId"], payload["slot"], payload["path"], payload["previousPath"] = b.VMID, prev.Slot, dst, prev.Path
	result, e := s.Platform.Execute(life, "disk.replace", payload)
	if e != nil {
		return nil, fmt.Errorf("replacement disk staged at %s; previous disk retained: %w", dst, e)
	}
	return result, nil
}
