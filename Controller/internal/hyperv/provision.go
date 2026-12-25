package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type StoragePool struct {
	ID           host.ID  `json:"id"`
	Name         string   `json:"name"`
	Locations    []string `json:"locations"`
	ReserveBytes uint64   `json:"reserveBytes"`
	LimitBytes   uint64   `json:"limitBytes,omitempty"`
	Kind         string   `json:"kind,omitempty"`
}

type HostNetwork struct {
	ID       host.ID          `json:"id"`
	Name     string           `json:"name"`
	Switch   string           `json:"switch"`
	Role     host.NetworkRole `json:"role"`
	NATPool  string           `json:"natPool,omitempty"`
	IPSource string           `json:"ipSource,omitempty"`
	Gateway  string           `json:"gateway,omitempty"`
}

type CreateNetwork struct {
	NetworkID    host.ID `json:"networkId"`
	AttachmentID host.ID `json:"attachmentId"`
}

type CreateParams struct {
	LineCIDR      string          `json:"lineCidr,omitempty"`
	Name          string          `json:"name"`
	CPU           uint64          `json:"cpu"`
	MemoryBytes   uint64          `json:"memoryBytes"`
	SystemBytes   uint64          `json:"systemBytes"`
	DataBytes     uint64          `json:"dataBytes"`
	Generation    int             `json:"generation"`
	GuestOS       string          `json:"guestOs"`
	StoragePoolID host.ID         `json:"storagePoolId"`
	MediaID       host.ID         `json:"mediaId,omitempty"`
	NetworkID     host.ID         `json:"networkId,omitempty"`
	SystemDiskID  host.ID         `json:"systemDiskId"`
	DataDiskID    host.ID         `json:"dataDiskId,omitempty"`
	AttachmentID  host.ID         `json:"attachmentId,omitempty"`
	Networks      []CreateNetwork `json:"networks,omitempty"`
	Start         bool            `json:"start"`
}

// A record is committed before native resources are allocated. It remains after
// deletion, preventing ID reuse and allowing partial cleanup to resume.
type instanceRecord struct {
	HostID       host.ID `gorm:"primaryKey;autoIncrement:false" json:"hostId"`
	ID           host.ID `gorm:"primaryKey;autoIncrement:false" json:"id"`
	State        string  `json:"state"`
	Name         string  `json:"name"`
	PoolID       host.ID `json:"poolId"`
	Location     string  `json:"location"`
	DataLocation string  `json:"dataLocation,omitempty"`
	DataPoolID   host.ID `json:"dataPoolId,omitempty"`
	DataVolume   string  `json:"dataVolume,omitempty"`
	// Bytes remains the total commitment. DataBytes is the portion reserved
	// separately on Hyper-V; old and co-located records have a zero split.
	DataBytes     uint64    `json:"dataBytes,omitempty"`
	Volume        string    `json:"volume"`
	Directory     string    `json:"directory"`
	Bytes         uint64    `json:"bytes"`
	CPU           uint64    `json:"cpu"`
	MemoryBytes   uint64    `json:"memoryBytes"`
	Binding       string    `json:"-"`
	ImportedDisks string    `json:"-"`
	Request       string    `json:"-"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func (instanceRecord) TableName() string { return "hyperv_instance_records" }

func (s *Service) records(ctx context.Context) ([]instanceRecord, error) {
	rows := []instanceRecord{}
	err := s.Ledger.db.WithContext(ctx).Where("host_id=?", s.Config.HostID).Order("id").Find(&rows).Error
	return rows, err
}

func (s *Service) bindings(ctx context.Context) ([]Binding, error) {
	rows, err := s.records(ctx)
	if err != nil {
		return nil, err
	}
	// An imported VM can have a persisted replacement binding or a deletion
	// tombstone. A restart must not re-enroll it from the static configuration.
	overridden := make(map[host.ID]bool)
	for _, row := range rows {
		if row.ImportedDisks != "" {
			overridden[row.ID] = true
		}
	}
	out := make([]Binding, 0, len(s.Config.Instances)+len(rows))
	for _, b := range s.Config.Instances {
		if !overridden[b.ID] {
			out = append(out, b)
		}
	}
	if err := s.applyImportedGuestOS(ctx, out); err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.State != "ready" || row.Binding == "" {
			continue
		}
		var b Binding
		if err := json.Unmarshal([]byte(row.Binding), &b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

func (s *Service) binding(ctx context.Context, id host.ID) (Binding, error) {
	rows, err := s.bindings(ctx)
	if err != nil {
		return Binding{}, err
	}
	for _, b := range rows {
		if b.ID == id {
			return b, nil
		}
	}
	return Binding{}, fmt.Errorf("instance %d has no active enrollment on host %d", id, s.Config.HostID)
}

// The caller holds resourcesMu through both the reservation and native resize.
func (s *Service) reserveDiskGrowth(ctx context.Context, b Binding, diskID host.ID, size uint64) error {
	var row instanceRecord
	db := s.Ledger.db.WithContext(ctx)
	err := db.Where("host_id=? AND id=?", s.Config.HostID, b.ID).Take(&row).Error
	imported := errors.Is(err, gorm.ErrRecordNotFound)
	if imported && s.Config.VSOCK == nil {
		return nil
	}
	if err != nil && !imported {
		return err
	}
	if size > 64<<40 {
		return domain.ErrDiskSize
	}
	vm, err := s.observe(ctx, b)
	if err != nil {
		return err
	}
	var total, growth, target uint64
	var role string
	var volume string
	for _, disk := range vm.Disks {
		if disk.ID == diskID {
			role, target = disk.Role, max(disk.Size, size)
			volume, _, _ = strings.Cut(disk.Path, ":")
			growth = subtract(size, disk.Size)
			total += max(disk.Size, size)
		} else {
			total += disk.Size
		}
	}
	if s.Config.VSOCK != nil {
		if growth == 0 || imported && len(s.Config.StoragePools) == 0 {
			return nil
		}
		locations, err := s.storageLocations(ctx)
		if err != nil {
			return err
		}
		for _, location := range locations {
			if location.Volume != volume || location.Kind == "backup" || location.Kind == "snapshot" {
				continue
			}
			if location.Error != "" || location.Available < growth {
				return domain.ErrStorageGrowth
			}
			if imported {
				return nil
			}
			return db.Model(&row).Update("bytes", total).Error
		}
		if imported {
			return nil // Imported guests can predate the configured pools.
		}
		return domain.ErrStorageLocation
	}
	poolID, path, reserved := row.PoolID, row.Location, row.Bytes
	if row.DataPoolID != 0 {
		// A previous resize may still have an outstanding reservation on
		// the other disk. Never consume or release that disk's headroom.
		switch role {
		case "data":
			poolID, path, reserved = row.DataPoolID, row.DataLocation, row.DataBytes
		case "system":
			reserved = row.Bytes - row.DataBytes
		default:
			return domain.ErrStorageLocation
		}
		total = target
	}
	if total <= reserved {
		return nil
	}
	delta := total - reserved
	locations, err := s.storageLocations(ctx)
	if err != nil {
		return err
	}
	for _, location := range locations {
		if location.PoolID == poolID && strings.EqualFold(filepath.Clean(location.Path), filepath.Clean(path)) {
			available := location.Available
			if location.Draining {
				available = location.growth
			}
			if location.Error != "" || available < delta {
				return domain.ErrStorageGrowth
			}
			updates := map[string]any{"bytes": row.Bytes + delta}
			if row.DataPoolID != 0 && role == "data" {
				updates["data_bytes"] = target
			}
			return db.Model(&row).Updates(updates).Error
		}
	}
	return domain.ErrStorageLocation
}

type StorageLocation struct {
	Draining      bool `json:"draining,omitempty"`
	growth        uint64
	SolidState    bool    `json:"solidState,omitempty"`
	Device        string  `json:"device,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	LimitBytes    uint64  `json:"limitBytes,omitempty"`
	Provisionable *bool   `json:"provisionable,omitempty"`
	Path          string  `json:"path"`
	Volume        string  `json:"volume"`
	Size          uint64  `json:"size"`
	Free          uint64  `json:"free"`
	PoolID        host.ID `json:"poolId"`
	PoolName      string  `json:"poolName"`
	Reserved      uint64  `json:"reserved"`
	Available     uint64  `json:"available"`
	Reserve       uint64  `json:"reserve"`
	Error         string  `json:"error,omitempty"`
	Used          uint64  `json:"used"`
	Allocated     uint64  `json:"allocated"`
}

func subtract(a, b uint64) uint64 {
	if b >= a {
		return 0
	}
	return a - b
}

func (s *Service) storageLocations(ctx context.Context) ([]StorageLocation, error) {
	if s.Config.VSOCK != nil {
		raw, err := s.Platform.Execute(ctx, "storage.pools", nil)
		if err != nil {
			return nil, err
		}
		var rows []StorageLocation
		if err = json.Unmarshal(raw, &rows); err != nil {
			return nil, err
		}
		// The PVE adapter accounts for native QCOW2 allocations, including
		// enrolled VMs outside the provisioning ledger, and pool-wide limits.
		return rows, nil
	}
	paths := []string{}
	for _, pool := range s.Config.StoragePools {
		paths = append(paths, pool.Locations...)
	}
	records, err := s.records(ctx)
	if err != nil {
		return nil, err
	}
	active := []instanceRecord{}
	for _, row := range records {
		if row.State != "deleted" {
			active = append(active, row)
		}
	}
	draining, err := drainingPaths(s.Config.StoragePools, active)
	if err != nil {
		return nil, err
	}
	for _, d := range draining {
		paths = append(paths, d.Path)
	}
	raw, err := s.Platform.Execute(ctx, "storage.inspect", map[string]any{"paths": paths, "records": active})
	if err != nil {
		return nil, err
	}
	var observed struct {
		Locations []StorageLocation  `json:"locations"`
		Used      map[host.ID]uint64 `json:"used"`
		DataUsed  map[host.ID]uint64 `json:"dataUsed"`
	}
	if err := json.Unmarshal(raw, &observed); err != nil {
		return nil, err
	}
	locationAllocated := map[string]uint64{}
	volumeReserved, poolAllocated := map[string]uint64{}, map[host.ID]uint64{}
	charge := func(pool host.ID, path, volume string, allocated, used uint64) {
		volumeReserved[volume] += subtract(allocated, used)
		poolAllocated[pool] += allocated
		locationAllocated[strings.ToLower(filepath.Clean(path))] += allocated
	}
	for _, row := range active {
		charge(row.PoolID, row.Location, row.Volume, row.Bytes-row.DataBytes, observed.Used[row.ID])
		if row.DataPoolID != 0 {
			charge(row.DataPoolID, row.DataLocation, row.DataVolume, row.DataBytes, observed.DataUsed[row.ID])
		}
	}
	out := []StorageLocation{}
	byID := make(map[host.ID]StoragePool, len(s.Config.StoragePools))
	pools := append([]StoragePool(nil), s.Config.StoragePools...)
	for _, pool := range pools {
		byID[pool.ID] = pool
	}
	for _, d := range draining {
		pool, ok := byID[d.PoolID]
		if !ok {
			pool = StoragePool{ID: d.PoolID, Kind: d.Kind, Name: d.PoolName}
		}
		pool.Locations = []string{d.Path}
		pools = append(pools, pool)
	}
	for idx, pool := range pools {
		for _, path := range pool.Locations {
			location := StorageLocation{Path: path, PoolID: pool.ID, PoolName: pool.Name, Error: "storage location returned no observation"}
			for _, entry := range observed.Locations {
				if strings.EqualFold(filepath.Clean(entry.Path), filepath.Clean(path)) {
					location = entry
					location.PoolID, location.PoolName = pool.ID, pool.Name
					break
				}
			}
			location.Kind, location.Device, location.LimitBytes = pool.Kind, location.Volume, pool.LimitBytes
			location.Draining = idx >= len(s.Config.StoragePools)
			provisionable := !location.Draining && (pool.Kind == "" || pool.Kind == "system")
			location.Provisionable = &provisionable
			location.Allocated = locationAllocated[strings.ToLower(filepath.Clean(path))]
			location.Reserved = volumeReserved[location.Volume]
			location.Reserve = pool.ReserveBytes
			location.Available = subtract(subtract(location.Free, location.Reserved), pool.ReserveBytes)
			if pool.LimitBytes > 0 {
				location.Available = min(location.Available, subtract(pool.LimitBytes, poolAllocated[pool.ID]))
			}
			if location.Error != "" {
				location.Available = 0
			}
			if location.Draining {
				// A retired directory can only grow its existing disks within
				// the original pool's headroom. Never offer it to the scheduler.
				if _, ok := byID[pool.ID]; ok {
					location.growth = location.Available
				}
				location.Available = 0
			}
			out = append(out, location)
		}
	}
	return out, nil
}

func (s *Service) chooseStorage(locations []StorageLocation, p CreateParams) (StorageLocation, StorageLocation, error) {
	sort.SliceStable(locations, func(i, j int) bool {
		a, b := locations[i], locations[j]
		// System images are full copies. Prefer a known SSD to a larger
		// slow volume. The fit checks below still apply to both disks.
		if a.SolidState != b.SolidState {
			return a.SolidState
		}
		// A shared volume or a pool-wide quota often caps several sources
		// at exactly the same availability. Spread commitments in that case.
		if a.Available == b.Available {
			return a.Allocated < b.Allocated
		}
		return a.Available > b.Available
	})
	separateData := false
	if p.DataBytes > 0 {
		for _, pool := range s.Config.StoragePools {
			if pool.Kind == "data" {
				separateData = true
				break
			}
		}
	}
	required := p.SystemBytes
	if !separateData {
		required += p.DataBytes
	}
	foundSystem := false
	for _, system := range locations {
		if system.Draining || system.Kind != "" && system.Kind != "system" || system.Provisionable != nil && !*system.Provisionable {
			continue
		}
		if system.Error != "" || system.Available < required || p.StoragePoolID != 0 && p.StoragePoolID != system.PoolID {
			continue
		}
		if !separateData {
			return system, StorageLocation{}, nil
		}
		foundSystem = true
		for _, data := range locations {
			if data.Draining || data.Kind != "data" || data.Error != "" || data.Available < p.DataBytes {
				continue
			}
			if system.Device != "" && system.Device == data.Device {
				// Both individual pool quotas must fit, and the filesystem
				// must accommodate both disks without consuming either reserve.
				free := min(subtract(system.Free, system.Reserved), subtract(data.Free, data.Reserved))
				if subtract(free, max(system.Reserve, data.Reserve)) < required+p.DataBytes {
					continue
				}
			}
			return system, data, nil
		}
	}
	if foundSystem {
		return StorageLocation{}, StorageLocation{}, fmt.Errorf("数据盘池没有可容纳 %d MiB 数据盘的可用目录，请检查池限额及共享卷剩余空间", (p.DataBytes+(1<<20)-1)>>20)
	}
	return StorageLocation{}, StorageLocation{}, domain.StorageShortage(uint64(p.StoragePoolID), required)
}

func (s *Service) checkCreateCapacity(ctx context.Context, p CreateParams) error {
	raw, err := s.Platform.Execute(ctx, "host", nil)
	if err != nil {
		return err
	}
	var measured struct {
		Instances, LogicalCPU, Memory, AllocatedCPU, AllocatedMemory uint64
		FreeMemory, HyperVAvailableMemory                            *uint64
		Allocations                                                  []struct {
			HostID, ID  host.ID
			Memory, CPU uint64
			Path        string
		}
	}
	if err := json.Unmarshal(raw, &measured); err != nil {
		return err
	}
	records, err := s.records(ctx)
	if err != nil {
		return err
	}
	// A failed launch can already have a native VM. Reserve only the part
	// of its original allocation not yet included in the host totals.
	for _, row := range records {
		if row.State == "provisioning" || row.State == "failed" {
			n, cpu, memory := uint64(1), row.CPU, row.MemoryBytes
			for _, native := range measured.Allocations {
				if native.ID != row.ID {
					continue
				}
				if s.Config.VSOCK == nil && (native.HostID != row.HostID || row.Directory == "" || !strings.EqualFold(filepath.Dir(native.Path), filepath.Clean(row.Directory))) {
					continue
				}
				n, cpu, memory = 0, subtract(cpu, native.CPU), subtract(memory, native.Memory)
				break
			}
			measured.Instances += n
			measured.AllocatedCPU += cpu
			measured.AllocatedMemory += memory
		}
	}
	for _, value := range []struct {
		name                     string
		usage, request, physical uint64
		admin                    *uint64
	}{
		{"instances", measured.Instances, 1, ^uint64(0), s.Config.Limits.Instances},
		{"cpu", measured.AllocatedCPU, p.CPU, measured.LogicalCPU, s.Config.Limits.CPU},
		{"memory", measured.AllocatedMemory, p.MemoryBytes, measured.Memory, s.Config.Limits.MemoryBytes},
	} {
		limit := value.physical
		if value.admin != nil {
			limit = *value.admin
		}
		if value.request > subtract(limit, value.usage) {
			return domain.InsufficientCapacity(value.name, value.usage, value.request, limit)
		}
	}
	if p.Start && s.Config.VSOCK == nil {
		available := measured.FreeMemory
		if balancer := measured.HyperVAvailableMemory; balancer != nil && (available == nil || *balancer < *available) {
			available = balancer
		}
		if available != nil && p.MemoryBytes > *available {
			return fmt.Errorf("Hyper-V 启动内存不足：宿主机可用 %d MiB，本次启动需要 %d MiB。请释放宿主机内存或选择其他节点后重试", *available>>20, p.MemoryBytes>>20)
		}
	}
	return nil
}

// Creation is a native allocation receipt. Only the provider that actually
// created a new data disk may populate CreatedDataPath. Never persist or replay
// that permission as part of an instance observation.
type Creation struct {
	Observed
	CreatedDataPath string `json:"createdDataPath,omitempty"`
}

func (s *Service) create(ctx context.Context, r Request) (any, error) {
	type initialNetwork struct {
		CIDR    string   `json:"cidr"`
		Gateway string   `json:"gateway,omitempty"`
		DNS     []string `json:"dns,omitempty"`
	}
	in, err := params[struct {
		CreateParams
		RebuildFailed bool            `json:"rebuildFailed,omitempty"`
		Password      string          `json:"password,omitempty"`
		Network       *initialNetwork `json:"initialNetwork,omitempty"`
	}](r.Params)
	if err != nil {
		return nil, err
	}
	p := in.CreateParams
	if in.RebuildFailed && (in.Password == "" || !p.Start || p.MediaID <= 0) {
		return nil, domain.ErrGuestBootstrap
	}
	if in.Password == "" && in.Network == nil {
		vm, err := s.createDiskVM(ctx, r, p, false)
		if err != nil {
			return nil, err
		}
		return vm.Observed, nil
	}
	if !p.Start || p.MediaID <= 0 || s.Guest == nil {
		return nil, domain.ErrGuestBootstrap
	}
	if strings.ContainsAny(in.Password, "\x00\r\n") {
		return nil, domain.ErrGuestPassword
	}
	if net := in.Network; net != nil {
		prefix, e := netip.ParsePrefix(net.CIDR)
		if p.AttachmentID <= 0 || e != nil || !prefix.Addr().Is4() || !prefix.Addr().IsGlobalUnicast() || prefix.Bits() == 0 {
			return nil, domain.ErrStaticNIC
		}
		if net.Gateway != "" {
			g, e := netip.ParseAddr(net.Gateway)
			if e != nil || !prefix.Contains(g) || g == prefix.Addr() {
				return nil, domain.ErrStaticGateway
			}
		}
		if len(net.DNS) > 4 {
			return nil, domain.ErrDNSCount
		}
		for _, ns := range net.DNS {
			a, e := netip.ParseAddr(ns)
			if e != nil || !a.Is4() || !a.IsGlobalUnicast() {
				return nil, domain.ErrDNSAddress
			}
		}
	}
	status, ok := s.Guest.(interface {
		Status(context.Context, Binding) (host.GuestStatus, error)
	})
	if !ok {
		return nil, domain.ErrGuestStatus
	}
	vm, err := s.createDiskVM(ctx, r, p, in.RebuildFailed)
	if err != nil {
		return nil, err
	}
	b, err := s.binding(ctx, r.InstanceID)
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	reportProvision(ctx, "guest", 0, 0)
	for {
		v, e := status.Status(wait, b)
		if e == nil && v.State == host.GuestOnline {
			break
		}
		select {
		case <-wait.Done():
			return nil, fmt.Errorf("虚拟机已创建，等待 Guest 初始化超时: %w", wait.Err())
		case <-time.After(time.Second):
		}
	}
	if p.GuestOS == "windows" && p.DataBytes > 0 {
		reportProvision(ctx, "data", 0, 0)
		if _, err = s.activateWindowsData(ctx, b, p.DataDiskID, p.DataBytes, vm.CreatedDataPath); err != nil {
			return nil, fmt.Errorf("虚拟机已创建，Windows 数据盘准备失败: %w", err)
		}
	}
	if in.Password != "" {
		reportProvision(ctx, "password", 0, 0)
		user := "root"
		if p.GuestOS == "windows" {
			user = "Administrator"
		}
		if _, err = s.guestAction(ctx, b, Request{Action: "guest.password", Params: marshal(map[string]string{"username": user, "password": in.Password})}); err != nil {
			return nil, fmt.Errorf("虚拟机已创建，密码初始化失败: %w", err)
		}
	}
	if net := in.Network; net != nil {
		reportProvision(ctx, "network", 0, 0)
		if _, err = s.guestAction(ctx, b, Request{Action: "network.apply", Params: marshal(map[string]any{"attachmentId": p.AttachmentID, "cidr": net.CIDR, "gateway": net.Gateway, "dns": net.DNS})}); err != nil {
			return nil, fmt.Errorf("虚拟机已创建，网络初始化失败: %w", err)
		}
	}
	return vm.Observed, nil
}

func (s *Service) createDiskVM(ctx context.Context, r Request, p CreateParams, rebuild bool) (*Creation, error) {
	if r.InstanceID <= 0 || strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || strings.ContainsAny(p.Name, "\x00\r\n") ||
		p.CPU < 1 || p.CPU > 2048 || p.MemoryBytes < 32<<20 || p.MemoryBytes%(1<<20) != 0 || p.SystemBytes < 1<<20 ||
		p.DataBytes > 64<<40 || p.SystemBytes > 64<<40 || (p.Generation != 1 && p.Generation != 2) ||
		(p.GuestOS != "linux" && p.GuestOS != "windows") || p.SystemDiskID <= 0 ||
		(p.DataBytes > 0 && (p.DataDiskID <= 0 || p.DataDiskID == p.SystemDiskID)) ||
		(p.NetworkID > 0 && p.AttachmentID <= 0) {
		return nil, domain.ErrVMSpec
	}
	if _, err := s.Config.binding(r.InstanceID); err == nil {
		return nil, errors.New("instance ID belongs to a configured existing VM")
	}
	image, iso, mediaRef := "", "", ""
	if p.MediaID > 0 {
		catalog, err := s.catalog(true)
		if err != nil {
			return nil, err
		}
		found := false
		for _, item := range catalog.Items {
			if item.ID == p.MediaID {
				if item.Kind == "image" && ((item.Generation != 0 && item.Generation != p.Generation) || item.VirtualSize > p.SystemBytes) {
					return nil, domain.ErrTemplateMismatch
				}
				if item.GuestOS != "" && item.GuestOS != p.GuestOS {
					return nil, domain.ErrImageOwnership
				}
				path, err := s.mediaPath(item.ID, item.Ref, item.Kind)
				if err != nil {
					return nil, err
				}
				if item.Kind == "iso" {
					iso = path
				} else {
					image = path
					mediaRef = item.Ref
				}
				found = true
				break
			}
		}
		if !found {
			return nil, domain.ErrMediaUnavailable
		}
	}
	if rebuild && image == "" {
		return nil, domain.ErrTemplate
	}
	requests := p.Networks
	if p.NetworkID != 0 || p.AttachmentID != 0 {
		if len(requests) != 0 || p.NetworkID <= 0 || p.AttachmentID <= 0 {
			return nil, errors.New("legacy network fields must specify one network and attachment without networks")
		}
		requests = []CreateNetwork{{NetworkID: p.NetworkID, AttachmentID: p.AttachmentID}}
	}
	networks := make([]HostNetwork, 0, len(requests))
	attachments := make(map[host.ID]bool, len(requests))
	for _, request := range requests {
		if request.NetworkID <= 0 || request.AttachmentID <= 0 || attachments[request.AttachmentID] {
			return nil, errors.New("network attachments require unique positive IDs and configured network IDs")
		}
		attachments[request.AttachmentID] = true
		var network *HostNetwork
		for _, candidate := range s.Config.Networks {
			if candidate.ID == request.NetworkID {
				entry := candidate
				network = &entry
				break
			}
		}
		if network == nil {
			return nil, fmt.Errorf("host network %d does not exist", request.NetworkID)
		}
		if network.IPSource == "line" {
			prefix, err := netip.ParsePrefix(p.LineCIDR)
			if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || prefix.Bits() < 1 || prefix.Bits() > 30 {
				return nil, domain.ErrLinePool
			}
			network.NATPool = p.LineCIDR
		}
		networks = append(networks, *network)
	}
	s.Ledger.resourcesMu.Lock()
	defer s.Ledger.resourcesMu.Unlock()
	db := s.Ledger.db.WithContext(ctx)
	var record instanceRecord
	err := db.Where("host_id=? AND id=?", s.Config.HostID, r.InstanceID).Take(&record).Error
	retryExisting := rebuild && err == nil
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
		if err := s.checkCreateCapacity(ctx, p); err != nil {
			return nil, err
		}
		locations, storageErr := s.storageLocations(ctx)
		if storageErr != nil {
			return nil, storageErr
		}
		chosen, data, placementErr := s.chooseStorage(locations, p)
		if placementErr != nil {
			return nil, placementErr
		}
		b := Binding{ID: r.InstanceID, GuestOS: p.GuestOS, Disks: []DiskBinding{{ID: p.SystemDiskID, Role: "system", Slot: Slot{Controller: "SCSI"}}}}
		if p.Generation == 1 && s.Config.VSOCK == nil {
			b.Disks[0].Controller = "IDE"
		}
		if p.DataBytes > 0 {
			b.Disks = append(b.Disks, DiskBinding{ID: p.DataDiskID, Role: "data", Slot: Slot{Controller: "SCSI", Location: 1}})
		}
		for i, network := range networks {
			mac := uuid.New()
			mac[0] = 0x02
			b.NICs = append(b.NICs, NICBinding{ID: requests[i].AttachmentID, MAC: strings.ToUpper(fmt.Sprintf("%X", mac[:6])), Switch: network.Switch, Role: network.Role, NATPool: network.NATPool})
		}
		record = instanceRecord{HostID: s.Config.HostID, ID: r.InstanceID, Name: p.Name, State: "provisioning",
			PoolID: chosen.PoolID, Location: chosen.Path, Volume: chosen.Volume, DataLocation: data.Path,
			Directory: filepath.Join(chosen.Path, fmt.Sprintf("openqz-%d-%d", s.Config.HostID, r.InstanceID)),
			Bytes:     p.SystemBytes + p.DataBytes, CPU: p.CPU, MemoryBytes: p.MemoryBytes, Binding: string(marshal(b)), Request: string(marshal(p))}
		if data.Path != "" && s.Config.VSOCK == nil {
			record.DataPoolID, record.DataVolume, record.DataBytes = data.PoolID, data.Volume, p.DataBytes
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			for _, disk := range b.Disks {
				if err := s.Ledger.pin(tx, "volume", 0, disk.ID, fmt.Sprintf("provisioned/%d/%s", b.ID, disk.Role)); err != nil {
					return err
				}
			}
			for _, nic := range b.NICs {
				if err := s.Ledger.pin(tx, "nic", 0, nic.ID, fmt.Sprintf("provisioned/%d/%s", b.ID, nic.MAC)); err != nil {
					return err
				}
			}
			return tx.Create(&record).Error
		})
	}
	if err != nil {
		return nil, err
	}
	if record.Request != string(marshal(p)) {
		return nil, domain.ErrRebuildIdentity
	}
	if record.State == "deleted" || record.State == "retained" || record.State == "deleting" {
		return nil, fmt.Errorf("instance record is %s", record.State)
	}
	var binding Binding
	if err := json.Unmarshal([]byte(record.Binding), &binding); err != nil {
		return nil, err
	}
	if record.State == "ready" {
		// The VM exists but password/network initialization failed. Replacing
		// only its OS keeps attached data, VM identity, NICs and enrollment scope.
		if retryExisting {
			vm, err := s.observe(ctx, binding)
			if err != nil {
				return nil, err
			}
			if vm.Generation != p.Generation {
				return nil, domain.ErrTemplateMismatch
			}
			if vm.State != "Off" {
				if _, err = s.Platform.Execute(ctx, "power", map[string]any{"vmId": binding.VMID, "action": "force_off"}); err != nil {
					return nil, err
				}
			}
			if _, err = s.reinstall(ctx, binding, r, p.MediaID, mediaRef, p.GuestOS); err != nil {
				return nil, err
			}
			if _, err = s.Platform.Execute(ctx, "power", map[string]any{"vmId": binding.VMID, "action": "start"}); err != nil {
				return nil, err
			}
		}
		vm, err := s.observe(ctx, binding)
		return &Creation{Observed: vm}, err
	}
	if retryExisting {
		if (record.State != "failed" && record.State != "provisioning") || binding.VMID != "" || binding.ID != r.InstanceID {
			return nil, domain.ErrRebuildIdentity
		}
		// Only discard an unfinished native allocation after ownership checks.
		// Keep the ledger entry and all device reservations for this same VM.
		cleanup := record.storageParams()
		cleanup["force"], cleanup["deleteStorage"], cleanup["keepReservation"] = true, true, true
		for _, action := range []string{"instance.delete.check", "instance.delete"} {
			if _, err := s.Platform.Execute(ctx, action, cleanup); err != nil {
				return nil, err
			}
		}
		if err := db.Model(&record).Updates(map[string]any{"state": "provisioning", "error": ""}).Error; err != nil {
			return nil, err
		}
	}
	payload := record.storageParams()
	payload["binding"], payload["config"], payload["image"], payload["iso"] = binding, p, image, iso
	reportProvision(ctx, "disks", 0, 0)
	if s.Config.VSOCK == nil {
		payload["reportProgress"] = true
	}
	result, nativeErr := s.Platform.Execute(ctx, "instance.create", payload)
	if nativeErr != nil {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		saveErr := s.Ledger.db.WithContext(saveCtx).Model(&record).Updates(map[string]any{"state": "failed", "error": nativeErr.Error()}).Error
		return nil, errors.Join(nativeErr, saveErr)
	}
	var created Creation
	if err := json.Unmarshal(result, &created); err != nil {
		return nil, err
	}
	vm := created.Observed
	guid, err := uuid.Parse(vm.GUID)
	if err != nil || guid == uuid.Nil {
		return nil, errors.New("created VM returned an invalid GUID")
	}
	binding.VMID = guid.String()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = s.Ledger.db.WithContext(saveCtx).Transaction(func(tx *gorm.DB) error {
		if err := s.Ledger.pin(tx, "vm", 0, binding.ID, binding.VMID); err != nil {
			return err
		}
		return tx.Model(&record).Updates(map[string]any{"binding": string(marshal(binding)), "state": "ready", "error": ""}).Error
	})
	if err == nil && p.Start && s.Config.VSOCK != nil && vm.State == "Off" {
		raw, e := s.Platform.Execute(ctx, "power", map[string]any{"vmId": binding.VMID, "action": "start"})
		if e != nil {
			return nil, e
		}
		err = json.Unmarshal(raw, &vm)
	}
	created.Observed = vm.enrich(binding)
	return &created, err
}

type DeleteParams struct {
	VMID          string `json:"vmId,omitempty"`
	DeleteStorage bool   `json:"deleteStorage"`
	DeleteBackups bool   `json:"deleteBackups"`
	Force         bool   `json:"force"`
}

func (s *Service) deleteInstance(ctx context.Context, r Request) (any, error) {
	p, err := params[DeleteParams](r.Params)
	if err != nil {
		return nil, err
	}
	if s.Config.VSOCK != nil && !p.DeleteStorage {
		return nil, domain.ErrPVEDelete
	}
	s.Ledger.resourcesMu.Lock()
	defer s.Ledger.resourcesMu.Unlock()
	db := s.Ledger.db.WithContext(ctx)
	var record instanceRecord
	err = db.Where("host_id=? AND id=?", s.Config.HostID, r.InstanceID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		for _, b := range s.Config.Instances {
			if b.ID == r.InstanceID {
				record, err = s.prepareImportDelete(ctx, b, p)
				if err != nil {
					return nil, err
				}
				err = db.Create(&record).Error
				break
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load owned VM resource record: %w", err)
	}
	if record.State == "deleted" {
		return record, nil
	}
	var binding Binding
	if err := json.Unmarshal([]byte(record.Binding), &binding); err != nil {
		return nil, err
	}
	if (p.VMID != "" || record.ImportedDisks != "" && s.Config.VSOCK == nil) && !strings.EqualFold(binding.VMID, p.VMID) {
		return nil, domain.ErrImportedDeletion
	}
	if err := db.Model(&record).Updates(map[string]any{"state": "deleting", "error": ""}).Error; err != nil {
		return nil, err
	}
	cleanupErr := s.deleteResources(ctx, record, binding, p)
	state := "deleted"
	if !p.DeleteStorage {
		state = "retained"
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	updates := map[string]any{"state": state, "error": ""}
	if cleanupErr != nil {
		updates["state"], updates["error"] = "deleting", cleanupErr.Error()
	}
	saveErr := s.Ledger.db.WithContext(saveCtx).Model(&record).Updates(updates).Error
	if err := errors.Join(cleanupErr, saveErr); err != nil {
		return nil, err
	}
	record.State, record.Error = state, ""
	return record, nil
}

func (r instanceRecord) storageParams() map[string]any {
	params := map[string]any{"hostId": r.HostID, "instanceId": r.ID, "directory": r.Directory, "location": r.Location}
	if r.ImportedDisks != "" {
		params["importedDisks"] = json.RawMessage(r.ImportedDisks)
		params["importedName"] = r.Name
	}
	if r.DataLocation != "" {
		params["dataLocation"] = r.DataLocation
	}
	return params
}

func (s *Service) deleteResources(ctx context.Context, record instanceRecord, binding Binding, p DeleteParams) error {
	// Preflight ownership and power state before releasing network resources.
	payload := record.storageParams()
	payload["vmId"], payload["force"], payload["deleteStorage"] = binding.VMID, p.Force, p.DeleteStorage
	if _, err := s.Platform.Execute(ctx, "instance.delete.check", payload); err != nil {
		return err
	}
	mappings, err := s.mappings(ctx, binding)
	if err != nil {
		return err
	}
	if len(mappings) > 0 && s.Router == nil {
		return domain.ErrMappingRelease
	}
	for _, mapping := range mappings {
		if err := s.releaseMapping(ctx, binding, mapping); err != nil {
			return err
		}
	}
	var forwards []webForward
	if err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, binding.ID).Find(&forwards).Error; err != nil {
		return err
	}
	for _, forward := range forwards {
		if err := s.stopWeb(forward); err != nil {
			return err
		}
		if err := s.Ledger.db.WithContext(ctx).Delete(&forward).Error; err != nil {
			return err
		}
	}
	if err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, binding.ID).Delete(&FailoverPolicy{}).Error; err != nil {
		return err
	}
	if p.DeleteBackups {
		backups, err := s.Ledger.resources(ctx, "backup", binding.ID)
		if err != nil {
			return err
		}
		for _, backup := range backups {
			if _, err := s.backup(ctx, binding, Request{Action: "backup.delete", Params: marshal(map[string]host.ID{"id": backup.ID})}); err != nil {
				return err
			}
		}
	}
	if _, err := s.Platform.Execute(ctx, "instance.delete", payload); err != nil {
		return err
	}
	if err := s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, binding.ID).Delete(&firewallRow{}).Error; err != nil {
		return err
	}
	return s.Ledger.db.WithContext(ctx).Where("host_id=? AND instance_id=?", s.Config.HostID, binding.ID).Delete(&natClaim{}).Error
}

func (s *Service) releaseMapping(ctx context.Context, b Binding, m mapping) error {
	live, err := s.Router.List(ctx)
	if err != nil {
		return err
	}
	expected := m.Rule
	if m.RescuePort != 0 {
		expected.IP, expected.Internal = s.Config.RescueIP, portString(m.RescuePort)
	}
	for _, actual := range live {
		if actual.ID != expected.ID && (expected.Label == "" || actual.Label != expected.Label) {
			continue
		}
		if !ruleExpected(expected, actual) {
			return fmt.Errorf("recorded mapping %d changed externally", m.ID)
		}
		if err := s.Router.Delete(ctx, actual); err != nil {
			return err
		}
	}
	if m.RescuePort != 0 {
		if s.Rescue == nil {
			return errors.New("native rescue service is required to release the recorded listener")
		}
		var port uint16
		if _, err := fmt.Sscan(m.Rule.Internal, &port); err != nil {
			return err
		}
		if err := s.stopRescue(b.ID, port, m.RescuePort); err != nil {
			return err
		}
	}
	return s.Ledger.db.WithContext(ctx).Delete(&mappingRow{HostID: s.Config.HostID, InstanceID: b.ID, ID: m.ID}).Error
}
