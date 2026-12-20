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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

type Media struct {
	SystemID    string    `json:"systemId,omitempty"`
	Generation  int       `json:"generation,omitempty"`
	VirtualSize uint64    `json:"virtualSize,omitempty"`
	GuestOS     string    `json:"guestOs,omitempty"`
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

// Media metadata lives beside its source file; a saved assignment wins over discovery.
func mediaFamily(text string) string {
	text = strings.ToLower(text)
	for _, k := range []string{"windows", "win11", "win10", "win7", "win2", "wepe"} {
		if strings.Contains(text, k) {
			return "windows"
		}
	}
	for _, k := range []string{"linux", "debian", "ubuntu", "centos", "fedora", "alpine", "rocky", "alma", "suse", "rhel"} {
		if strings.Contains(text, k) {
			return "linux"
		}
	}
	if strings.Contains(text, "freebsd") || text == "other" {
		return "other"
	}
	return ""
}
func classifyMedia(path, root, owner string, stamps map[string]time.Time) (family, source string, generation int, virtualSize uint64, systemID string) {
	side := path + ".meta.json"
	if file, e := secureFile(root, side); e == nil {
		if st, e := os.Stat(file); e == nil && st.Size() <= 64<<10 {
			stamps[side] = st.ModTime()
			var m struct {
				GuestOS, OSType, SystemID string
				Tags                      []string
				Generation                int
				VirtualSize               uint64
			}
			if b, e := os.ReadFile(file); e == nil && json.Unmarshal(b, &m) == nil {
				if m.Generation == 1 || m.Generation == 2 {
					generation = m.Generation
				}
				virtualSize = m.VirtualSize
				systemID = strings.TrimSpace(m.SystemID)
				for _, tag := range append([]string{m.GuestOS, m.OSType}, m.Tags...) {
					if family = mediaFamily(tag); family != "" {
						source = "meta"
						break
					}
				}
			}
		}
	}
	if owner != "" {
		family, source = owner, "manual"
	} else if family == "" {
		family = mediaFamily(filepath.Base(path))
		if family != "" {
			source = "name"
		}
	}
	return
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
func (s *Service) scanMedia(directories map[string]time.Time) (Catalog, error) {
	var rows []Media
	seen := map[string]bool{}
	for _, root := range s.Config.MediaRoots {
		anchor, e := filepath.EvalSymlinks(root)
		if e != nil {
			return Catalog{}, e
		}
		e = filepath.WalkDir(anchor, func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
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
			rel, e := filepath.Rel(anchor, path)
			if e != nil {
				return e
			}
			ref := mediaKey(root, rel)
			if seen[ref] {
				return domain.ErrMediaDuplicate
			}
			seen[ref] = true
			var id host.ID
			configured := filepath.Join(root, rel)
			for candidate, assigned := range s.Config.MediaIDs {
				if strings.EqualFold(filepath.Clean(candidate), configured) {
					id = assigned
					break
				}
			}
			if id == 0 {
				id = mediaID(ref)
				if err := s.Ledger.pin(s.Ledger.db, "media", 0, id, strings.ToLower(filepath.Clean(configured))); err != nil {
					return fmt.Errorf("register media %s: %w", filepath.Base(path), err)
				}
			}
			family, source, generation, virtualSize, systemID := classifyMedia(path, anchor, s.Config.MediaOwners[ref], directories)
			rows = append(rows, Media{SystemID: systemID, Generation: generation, VirtualSize: virtualSize, GuestOS: family, OSFrom: source, ID: id, Ref: ref, Kind: kind, Name: filepath.Base(path), Size: v.Size(), ModifiedAt: v.ModTime().UTC(), path: path})
			return nil
		})
		if e != nil {
			return Catalog{}, e
		}
	}
	slices.SortFunc(rows, func(a, b Media) int { return strings.Compare(a.Ref, b.Ref) })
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
	if id <= 0 {
		return "", domain.ErrMediaSelection
	}
	if ref != "" {
		if v, e := hex.DecodeString(ref); e != nil || len(v) != 32 {
			return "", errors.New("invalid provider media reference")
		}
	}
	c, e := s.catalog(true)
	if e != nil {
		return "", e
	}
	for _, m := range c.Items {
		if m.ID == id && (ref == "" || m.Ref == ref) && m.Kind == kind {
			for _, r := range s.Config.MediaRoots {
				a, e := filepath.EvalSymlinks(r)
				if e == nil && within(a, m.path) {
					return secureFile(a, m.path)
				}
			}
		}
	}
	return "", domain.ErrMediaUnavailable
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
	return errors.Join(e, b.Close())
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
func (s *Service) reinstall(ctx context.Context, b Binding, r Request, id host.ID, ref string) (any, error) {
	src, e := s.mediaPath(id, ref, "image")
	if e != nil {
		return nil, e
	}
	var d DiskBinding
	for _, m := range b.Disks {
		if m.Role == "system" {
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
		peer = s.Config.ResolveCID(b.VMID)
		family, _, generation, _, _ := classifyMedia(src, filepath.Dir(src), "", map[string]time.Time{})
		vm, err := s.observe(ctx, b)
		if err != nil {
			return nil, err
		}
		if family != b.GuestOS || generation != vm.Generation {
			return nil, domain.ErrTemplateMismatch
		}
	}
	if !strings.HasSuffix(strings.ToLower(src), suffix) {
		return nil, domain.ErrTemplate
	}
	result, err := s.replaceDisk(ctx, b, r, d, src)
	if err != nil {
		return nil, err
	}
	s.Ledger.enrollMu.Lock()
	defer s.Ledger.enrollMu.Unlock()
	// The replacement was read back while powered off. Allow exactly one
	// fresh CSR from this VM, retaining the previous pin until it arrives.
	db := s.Ledger.db.WithContext(context.WithoutCancel(ctx))
	err = db.Model(&guestEnrollment{}).Where("host_id=? AND instance_id=? AND peer=?", s.Config.HostID, b.ID, peer).Update("reinstall_pending", true).Error
	return result, err
}
func (s *Service) replaceDisk(ctx context.Context, b Binding, r Request, d DiskBinding, src string) (any, error) {
	v, e := s.observe(ctx, b)
	if e != nil {
		return nil, e
	}
	if v.State != "Off" {
		return nil, domain.ErrDiskOffline
	}
	var prev Disk
	for _, disk := range v.Disks {
		if disk.ID == d.ID {
			prev = disk
		}
	}
	if prev.Path == "" || prev.Parent != "" {
		return nil, domain.ErrDiskFile
	}
	if s.Config.VSOCK != nil {
		return s.Platform.Execute(ctx, "disk.replace", map[string]any{"vmId": b.VMID, "slot": d.Slot, "path": src, "previousPath": prev.Path})
	}
	dir := filepath.Dir(prev.Path)
	dst := filepath.Join(dir, "openqz-"+strconv.FormatInt(int64(b.ID), 10)+"-"+strconv.FormatInt(int64(d.ID), 10)+"-"+strconv.FormatInt(int64(r.TaskID), 10)+filepath.Ext(src))
	if e = copyFile(ctx, src, dst); e != nil {
		return nil, e
	}
	result, e := s.Platform.Execute(ctx, "disk.replace", map[string]any{"vmId": b.VMID, "slot": d.Slot, "path": dst, "previousPath": prev.Path})
	if e != nil {
		return nil, fmt.Errorf("replacement disk staged at %s; previous disk retained: %w", dst, e)
	}
	return result, nil
}
