package hyperv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

type Request struct {
	Action     string          `json:"action"`
	InstanceID host.ID         `json:"instanceId,omitempty"`
	VMID       string          `json:"vmId,omitempty"`
	TaskID     host.ID         `json:"taskId,omitempty"`
	LookupTask host.ID         `json:"lookupTaskId,omitempty"`
	Params     json.RawMessage `json:"params,omitempty"`
}
type Service struct {
	NetworkPolicyPath string
	Config            Config
	Ledger            *Ledger
	Platform          Platform
	Guest             GuestRunner
	Router            Router
	Rescue            Rescue
	cache             catalogCache
	queries           queryCache
	configMu          sync.RWMutex
}

func (s *Service) HostID() host.ID {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.Config.HostID
}

// HostConfig returns a read-only snapshot. Published slices and maps are immutable.
func (s *Service) HostConfig() Config {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.Config
}

// ApplyHostSettings serializes the provider update with Execute and network
// policy edits. Only publish the new configuration after persistence succeeds.
func (s *Service) ApplyHostSettings(ctx context.Context, update func(*Config, *Router) error) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	next, router := s.Config, s.Router
	if err := update(&next, &router); err != nil {
		return err
	}
	s.Config.Limits = next.Limits
	s.Config.Networks, s.Config.StoragePools = next.Networks, next.StoragePools
	s.Config.MediaRoots, s.Config.MediaOwners = next.MediaRoots, next.MediaOwners
	s.Config.BackupRoot, s.Config.RescueIP = next.BackupRoot, next.RescueIP
	s.Config.NATInterface, s.Config.ForwardAddress = next.NATInterface, next.ForwardAddress
	s.Config.ForwardPortStart, s.Config.ForwardPortEnd = next.ForwardPortStart, next.ForwardPortEnd
	s.Config.VsockPortStart, s.Config.VsockPortEnd = next.VsockPortStart, next.VsockPortEnd
	s.Config.VsockRemoteOnly, s.Router = next.VsockRemoteOnly, router
	s.cache.mu.Lock()
	s.cache.value = Catalog{}
	s.cache.mu.Unlock()
	s.queries.invalidate()
	return nil
}

// UpdateRuntimeConfig atomically replaces the active host configuration and router.
func (s *Service) UpdateRuntimeConfig(config Config, router Router) {
	s.configMu.Lock()
	s.Config = config
	s.Router = router
	s.cache.mu.Lock()
	s.cache.value = Catalog{}
	s.cache.mu.Unlock()
	s.queries.invalidate()
	s.configMu.Unlock()
}

type GuestRunner interface {
	Run(context.Context, Binding, string, io.Reader) (json.RawMessage, error)
}
type Router interface {
	List(context.Context) ([]Rule, error)
	Create(context.Context, Rule) (Rule, error)
	Replace(context.Context, Rule, Rule) (Rule, error)
	Delete(context.Context, Rule) error
}
type Rescue interface {
	Start(context.Context, Binding, uint16, uint16) (uint16, error)
	Stop(host.ID, uint16) error
}

func Decode(r io.Reader, v any) error {
	const limit = 1 << 20
	data, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil {
		return e
	}
	if len(data) > limit {
		return errors.New("input exceeds 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if e = d.Decode(v); e != nil {
		return e
	}
	if e = d.Decode(new(any)); e != io.EOF {
		return errors.New("expected exactly one JSON value")
	}
	return nil
}
func params[T any](raw json.RawMessage) (T, error) {
	var p T
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	e := Decode(bytes.NewReader(raw), &p)
	return p, e
}
func paramsInto(raw json.RawMessage, target any) error {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	return Decode(bytes.NewReader(raw), target)
}
func actionMutation(a string) bool {
	switch a {
	case "firewall.create", "firewall.delete", "sync-time", "guest.grow-root", "guest.activate-data", "guest.failover.set", "guest.failover.check", "web.create", "web.update", "web.delete", "web.reconcile":
		return true
	case "instance.create", "instance.delete", "power", "update", "dvd", "boot", "disk.edit", "disk.reinstall", "snapshot.create", "snapshot.restore", "snapshot.delete", "backup.create", "backup.verify", "backup.restore", "backup.delete", "network.apply", "network.enabled", "guest.password", "nat.create", "nat.update", "nat.delete", "nat.rescue", "nat.normal":
		return true
	}
	return false
}
func (s *Service) Execute(ctx context.Context, r Request) (json.RawMessage, error) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	var b Binding
	switch r.Action {
	case "host", "capacity", "list", "media.list", "capabilities", "task.get", "storage.pools", "storage.inventory", "storage.discover", "storage.validate", "instance.records", "network.catalog", "network.switches", "network.host", "network.ping", "network.tcp-ping", "nat.inventory", "nat.ports":
		if r.InstanceID != 0 || r.VMID != "" || r.TaskID != 0 {
			return nil, errors.New("host query accepts no instance or task identity")
		}
	case "instance.create", "instance.delete":
		if r.InstanceID <= 0 || r.VMID != "" {
			return nil, errors.New("provisioning requires a positive instanceId and resolves native identity from its resource record")
		}
	default:
		found, e := s.binding(ctx, r.InstanceID)
		if e != nil {
			return nil, e
		}
		b = found
		if r.VMID != "" && !strings.EqualFold(r.VMID, b.VMID) {
			return nil, errors.New("providerRef does not match the enrolled VM ID")
		}
		r.VMID = b.VMID
	}
	if r.Action == "network.ping" || r.Action == "network.tcp-ping" {
		return s.connectivityCheck(ctx, r.Action, r.Params)
	}
	if r.Action == "task.get" {
		if r.LookupTask <= 0 {
			return nil, errors.New("task.get requires lookupTaskId")
		}
		task, err := s.Ledger.status(ctx, r.LookupTask)
		if err != nil {
			return nil, err
		}
		return marshal(task), nil
	}
	if r.LookupTask != 0 {
		return nil, errors.New("lookupTaskId is only supported by task.get")
	}
	if r.Action == "guest.failover.check" {
		value, err := s.failover(ctx, b, r)
		return marshal(value), err
	}
	if r.Action == "web.reconcile" {
		value, err := s.Ledger.reconcile(ctx, b.ID, func() (any, error) { return s.run(ctx, b, r) })
		return marshal(value), err
	}
	if actionMutation(r.Action) {
		s.queries.invalidate()
		defer s.queries.invalidate()
		if r.TaskID <= 0 {
			return nil, errors.New("mutation requires a positive taskId")
		}
		p := any(nil)
		if len(r.Params) > 0 {
			d := json.NewDecoder(bytes.NewReader(r.Params))
			d.UseNumber()
			if e := d.Decode(&p); e != nil {
				return nil, e
			}
		}
		r.Params = marshal(p)
		return s.Ledger.mutate(ctx, r, func() (any, error) { return s.run(ctx, b, r) })
	}
	if r.TaskID != 0 {
		return nil, errors.New("taskId is only accepted for mutations")
	}
	if r.Action == "guest.terminal" {
		n, ok := s.Guest.(interface {
			Terminal(context.Context, Binding, TerminalInput) (any, error)
		})
		if !ok {
			return nil, domain.ErrGuestTerminal
		}
		p, e := params[TerminalInput](r.Params)
		if e != nil {
			return nil, e
		}
		v, e := n.Terminal(ctx, b, p)
		return marshal(v), e
	}
	return s.query(ctx, b, r)
}
func (s *Service) run(ctx context.Context, b Binding, r Request) (any, error) {
	switch r.Action {
	case "firewall.create", "firewall.delete":
		return s.firewall(ctx, b, r)
	case "web.list", "web.create", "web.update", "web.delete":
		return s.web(ctx, b, r)
	case "web.reconcile":
		return true, s.reconcileWeb(ctx, b)
	case "nat.inventory":
		return s.mappingInventory(ctx)
	case "nat.ports":
		return s.forwardPorts(ctx)
	case "network.host":
		return s.Platform.Execute(ctx, "network.host", nil)
	case "instance.create":
		defer s.Ledger.progress.Delete(r.TaskID)
		ctx = context.WithValue(ctx, provisionKey{}, func(p provisionProgress) { s.Ledger.progress.Store(r.TaskID, p) })
		reportProvision(ctx, "prepare", 0, 0)
		return s.create(ctx, r)
	case "instance.delete":
		return s.deleteInstance(ctx, r)
	case "instance.records":
		return s.records(ctx)
	case "storage.pools":
		if s.Config.VSOCK != nil {
			return s.Platform.Execute(ctx, r.Action, nil)
		}
		s.Ledger.resourcesMu.Lock()
		defer s.Ledger.resourcesMu.Unlock()
		return s.storageLocations(ctx)
	case "storage.discover":
		return s.Platform.Execute(ctx, "storage.discover", nil)
	case "storage.validate":
		var input struct {
			Paths []string `json:"paths"`
		}
		if err := paramsInto(r.Params, &input); err != nil {
			return nil, err
		}
		return s.Platform.Execute(ctx, "storage.inspect", map[string]any{"paths": input.Paths, "records": []instanceRecord{}})
	case "network.catalog":
		return append([]HostNetwork{}, s.Config.Networks...), nil
	case "network.switches":
		return s.Platform.Execute(ctx, "network.switches", nil)
	}
	switch r.Action {
	case "update", "disk.edit", "disk.reinstall", "backup.restore":
		s.Ledger.resourcesMu.Lock()
		defer s.Ledger.resourcesMu.Unlock()
	case "backup.create", "snapshot.create":
		if s.Config.VSOCK != nil {
			s.Ledger.resourcesMu.Lock()
			defer s.Ledger.resourcesMu.Unlock()
		}
	}
	if r.Action == "host" {
		return s.Platform.Execute(ctx, "host", nil)
	}
	if r.Action == "capabilities" {
		native, ok := s.Guest.(NativeGuest)
		_, canReplace := s.Platform.(diskReinstaller)
		caps := map[string]any{
			"guest-bootstrap.v1": map[string]bool{
				"identityInjection":          ok && native.issuer != nil,
				"crossOSReinstall":           ok && native.issuer != nil,
				"configuredCrossOSReinstall": ok && native.issuer != nil && (s.Config.VSOCK == nil || canReplace),
				"windowsDataActivation":      s.Guest != nil,
			},
			"portRange":    map[string]uint16{"start": uint16(s.Config.ForwardPortStart), "end": uint16(s.Config.ForwardPortEnd)},
			"lifecycle.v1": []string{"inventory", "power", "update"},
			"storage.v1":   []string{"inventory", "expand", "maximum_iops", "replace_system_image"},
			"media.v1":     []string{"catalog", "mount", "eject", "boot_order"},
			"snapshot.v1":  []string{"list", "create", "restore", "delete"},
			"backup.v1":    s.Config.BackupRoot != "", "guest-service.v1": s.Guest != nil,
			"network.v1":      []string{"inventory", "connect", "disconnect", "egress"},
			"guestStaticIPv4": s.Guest != nil, "port-mapping.v1": s.Router != nil,
			"nativeRescue":    s.Router != nil && s.Rescue != nil && s.Config.RescueIP != "",
			"provisioning.v1": len(s.Config.StoragePools) > 0,
		}
		if s.Config.VSOCK != nil {
			caps["platform"] = "pve"
			if provider, ok := s.Platform.(interface{ CanProvision() bool }); ok {
				caps["provisioning.v1"] = provider.CanProvision()
			}
		}
		return caps, nil
	}
	if r.Action == "capacity" {
		raw, e := s.Platform.Execute(ctx, "host", nil)
		if e != nil {
			return nil, e
		}
		var measured struct {
			Instances       uint64
			LogicalCPU      uint64
			Memory          uint64
			AllocatedCPU    uint64
			AllocatedMemory uint64
		}
		if e = json.Unmarshal(raw, &measured); e != nil {
			return nil, e
		}
		quotas := s.Config.Limits
		measure := func(physical, usage *uint64, limit *uint64) host.CapacityMeasure {
			m := host.CapacityMeasure{Physical: physical, Allocated: usage, AdminLimit: limit, EffectiveLimit: limit, Source: "hyperv"}
			if s.Config.VSOCK != nil {
				m.Source = "pve"
			}
			if physical != nil && limit == nil {
				m.EffectiveLimit = physical
			}
			return m
		}
		return host.Capacity{ObservedAt: time.Now().UTC(), Instances: measure(nil, &measured.Instances, quotas.Instances), CPU: measure(&measured.LogicalCPU, &measured.AllocatedCPU, quotas.CPU), MemoryBytes: measure(&measured.Memory, &measured.AllocatedMemory, quotas.MemoryBytes)}, nil
	}
	if r.Action == "list" || r.Action == "storage.inventory" {
		bindings, e := s.bindings(ctx)
		if e != nil {
			return nil, e
		}
		var ids []string
		for _, entry := range bindings {
			ids = append(ids, entry.VMID)
		}
		raw, e := s.Platform.Execute(ctx, r.Action, map[string]any{"vmIds": ids})
		if e != nil {
			return nil, e
		}
		var rows []Observed
		if e = json.Unmarshal(raw, &rows); e != nil {
			return nil, e
		}
		out := []Observed{}
		for _, v := range rows {
			for _, entry := range bindings {
				if strings.EqualFold(v.GUID, entry.VMID) {
					out = append(out, v.enrich(entry))
					break
				}
			}
		}
		s.guestAddresses(ctx, out, bindings)
		return out, nil
	}
	if r.Action == "media.list" {
		return s.media(r.Params)
	}
	if r.Action == "get" || r.Action == "network.get" || r.Action == "storage.list" || r.Action == "probe" {
		v, e := s.observe(ctx, b)
		if e != nil {
			return nil, e
		}
		if r.Action == "network.get" || r.Action == "get" {
			s.guestAddresses(ctx, []Observed{v}, []Binding{b})
		}
		switch r.Action {
		case "network.get":
			return v.NICs, nil
		case "storage.list":
			return v.Disks, nil
		case "probe":
			return s.probe(ctx, b, v), nil
		}
		return v, nil
	}
	h := map[string]any{"vmId": b.VMID}
	var result any
	switch r.Action {
	case "thumbnail":
		return s.Platform.Execute(ctx, "thumbnail", h)
	case "sync-time":
		p, e := params[struct{ Enabled *bool }](r.Params)
		if e != nil {
			return nil, e
		}
		if p.Enabled == nil {
			return nil, errors.New("enabled is required")
		}
		h["enabled"] = *p.Enabled
		return s.Platform.Execute(ctx, "sync-time", h)
	case "guest.status":
		n, ok := s.Guest.(interface {
			Status(context.Context, Binding) (host.GuestStatus, error)
		})
		if !ok {
			return nil, domain.ErrGuestStatus
		}
		return n.Status(ctx, b)
	case "guest.failover.get", "guest.failover.set", "guest.failover.check":
		return s.failover(ctx, b, r)
	case "network.apply", "network.enabled", "guest.password", "guest.grow-root", "guest.activate-data":
		return s.guestAction(ctx, b, r)
	case "nat.list", "nat.create", "nat.update", "nat.delete", "nat.rescue", "nat.normal":
		return s.nat(ctx, b, r)
	case "snapshot.list", "snapshot.create", "snapshot.restore", "snapshot.delete":
		return s.snapshot(ctx, b, r)
	case "backup.list", "backup.create", "backup.verify", "backup.restore", "backup.delete":
		return s.backup(ctx, b, r)
	case "power":
		p, e := params[struct{ Action string }](r.Params)
		if e != nil {
			return nil, e
		}
		switch p.Action {
		case "start", "shutdown", "reboot", "force_off", "force_reset", "pause", "resume":
		default:
			return nil, domain.ErrPowerAction
		}
		if (p.Action == "shutdown" || p.Action == "reboot") && s.Guest != nil && b.GuestOS != "" {
			return s.gracefulGuestPower(ctx, b, p.Action)
		}
		h["action"] = p.Action
	case "update":
		p, e := params[struct {
			Name        *string
			CPU         *int
			MemoryBytes *uint64
		}](r.Params)
		if e != nil {
			return nil, e
		}
		if p.CPU == nil && p.Name == nil && p.MemoryBytes == nil {
			return nil, domain.ErrVMFields
		}
		if p.Name != nil && (len(*p.Name) > 128 || strings.TrimSpace(*p.Name) == "" || strings.ContainsAny(*p.Name, "\r\n\x00")) {
			return nil, domain.ErrVMName
		}
		if p.CPU != nil && (*p.CPU < 1 || *p.CPU > 2048) {
			return nil, domain.ErrVCPU
		}
		if p.MemoryBytes != nil && (*p.MemoryBytes < 32<<20 || *p.MemoryBytes%(1<<20) != 0) {
			return nil, domain.ErrStartupMemory
		}
		if e = s.capacityCheck(ctx, b, p.CPU, p.MemoryBytes); e != nil {
			return nil, e
		}
		h["name"], h["cpu"], h["memory"] = p.Name, p.CPU, p.MemoryBytes
	case "disk.edit":
		p, e := params[struct {
			VolumeID    host.ID
			SizeBytes   *uint64
			MaximumIOPS *uint32
		}](r.Params)
		if e != nil {
			return nil, e
		}
		d, e := b.disk(p.VolumeID)
		if e != nil {
			return nil, e
		}
		if p.SizeBytes == nil && p.MaximumIOPS == nil {
			return nil, domain.ErrDiskEdit
		}
		if p.SizeBytes != nil {
			if e := s.reserveDiskGrowth(ctx, b, d.ID, *p.SizeBytes); e != nil {
				return nil, e
			}
		}
		h["slot"], h["size"], h["iops"] = d.Slot, p.SizeBytes, p.MaximumIOPS
	case "disk.reinstall":
		p, e := params[struct {
			MediaID  host.ID
			MediaRef string
			GuestOS  string
		}](r.Params)
		if e != nil {
			return nil, e
		}
		return s.reinstall(ctx, b, r, p.MediaID, p.MediaRef, p.GuestOS)
	case "dvd":
		p, e := params[struct {
			MediaID  *host.ID
			MediaRef string
		}](r.Params)
		if e != nil {
			return nil, e
		}
		if p.MediaID != nil {
			path, e := s.mediaPath(*p.MediaID, p.MediaRef, "iso")
			if e != nil {
				return nil, e
			}
			h["path"] = path
		} else if p.MediaRef != "" {
			return nil, domain.ErrMediaSelection
		}
	case "boot":
		p, e := params[struct{ Devices []string }](r.Params)
		if e != nil {
			return nil, e
		}
		v, e := s.observe(ctx, b)
		if e != nil {
			return nil, e
		}
		order, e := bootOrder(v.Generation, p.Devices)
		if e != nil {
			return nil, e
		}
		h["devices"] = order
	default:
		return nil, fmt.Errorf("unknown Hyper-V action %q", r.Action)
	}
	raw, e := s.Platform.Execute(ctx, r.Action, h)
	if e != nil {
		return nil, e
	}
	var v Observed
	if e = json.Unmarshal(raw, &v); e != nil {
		return nil, e
	}
	if !strings.EqualFold(v.GUID, b.VMID) {
		return nil, errors.New("Hyper-V result identity mismatch")
	}
	result = v.enrich(b)
	return result, nil
}

func (s *Service) capacityCheck(ctx context.Context, b Binding, cpu *int, mem *uint64) error {
	if (cpu == nil || s.Config.Limits.CPU == nil) && (mem == nil || s.Config.Limits.MemoryBytes == nil) {
		return nil
	}
	raw, e := s.Platform.Execute(ctx, "host", nil)
	if e != nil {
		return e
	}
	var h struct{ AllocatedCPU, AllocatedMemory uint64 }
	if e = json.Unmarshal(raw, &h); e != nil {
		return e
	}
	v, e := s.observe(ctx, b)
	if e != nil {
		return e
	}
	if cpu != nil && s.Config.Limits.CPU != nil && *cpu > v.CPU && h.AllocatedCPU+uint64(*cpu-v.CPU) > *s.Config.Limits.CPU {
		return domain.InsufficientCapacity("cpu", h.AllocatedCPU, uint64(*cpu-v.CPU), *s.Config.Limits.CPU)
	}
	if mem != nil && s.Config.Limits.MemoryBytes != nil && *mem > v.Memory && h.AllocatedMemory+(*mem-v.Memory) > *s.Config.Limits.MemoryBytes {
		return domain.InsufficientCapacity("memory", h.AllocatedMemory, *mem-v.Memory, *s.Config.Limits.MemoryBytes)
	}
	return nil
}
func bootOrder(generation int, devices []string) ([]string, error) {
	if len(devices) == 0 {
		return nil, domain.ErrBootDevice
	}
	used := map[string]bool{}
	order := []string{}
	valid := map[string]string{"disk": "IDE", "dvd": "CD", "network": "LegacyNetworkAdapter", "floppy": "Floppy"}
	for _, key := range devices {
		val, ok := valid[key]
		if !ok || used[key] || (generation == 2 && key == "floppy") {
			return nil, fmt.Errorf("invalid or repeated boot device %q", key)
		}
		used[key] = true
		if generation == 2 {
			val = key
		}
		order = append(order, val)
	}
	if generation == 1 {
		for _, key := range []string{"disk", "dvd", "network", "floppy"} {
			if !used[key] {
				order = append(order, valid[key])
			}
		}
	}
	return order, nil
}
func (b Binding) disk(id host.ID) (DiskBinding, error) {
	for _, d := range b.Disks {
		if d.ID == id {
			return d, nil
		}
	}
	return DiskBinding{}, fmt.Errorf("volume %d is not bound to VM %d", id, b.ID)
}
func (b Binding) nic(id host.ID) (NICBinding, error) {
	for _, n := range b.NICs {
		if n.ID == id {
			return n, nil
		}
	}
	return NICBinding{}, fmt.Errorf("attachment %d is not bound to VM %d", id, b.ID)
}
func WriteJSON(w io.Writer, value any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(value)
}
func readSecret(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	v, e := io.ReadAll(io.LimitReader(f, 4097))
	if len(v) > 4096 {
		return nil, errors.New("secret exceeds 4096 bytes")
	}
	return v, e
}

// RouterUI serves the router configured for the current host.
func (s *Service) RouterUI(w http.ResponseWriter, r *http.Request) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	handler, ok := s.Router.(http.Handler)
	if !ok {
		http.Error(w, "请先保存 iKuai 连接设置", http.StatusServiceUnavailable)
		return
	}
	handler.ServeHTTP(w, r)
}
