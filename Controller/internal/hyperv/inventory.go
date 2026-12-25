package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	host "openqz/controller/sdk/host/v1"
)

type Disk struct {
	Slot
	ID          host.ID `json:"id,omitempty"`
	Role        string  `json:"role,omitempty"`
	Path        string  `json:"path,omitempty"`
	Parent      string  `json:"parent,omitempty"`
	Size        uint64  `json:"size"`
	FileSize    uint64  `json:"fileSize"`
	MaximumIOPS uint32  `json:"maximumIops"`
}
type NIC struct {
	ID        host.ID          `json:"id,omitempty"`
	Role      host.NetworkRole `json:"role,omitempty"`
	MAC       string           `json:"mac"`
	Switch    string           `json:"switch,omitempty"`
	Egress    uint64           `json:"egress"`
	Static    bool             `json:"static"`
	Addresses []string         `json:"addresses"`
}
type Observed struct {
	ID            host.ID   `json:"id"`
	GUID          string    `json:"guid"`
	Name          string    `json:"name"`
	Generation    int       `json:"generation"`
	State         string    `json:"state"`
	CPU           int       `json:"cpu"`
	CPUUsage      uint32    `json:"cpuUsage"`
	Memory        uint64    `json:"memory"`
	Assigned      uint64    `json:"assigned"`
	DynamicMemory bool      `json:"dynamicMemory"`
	Uptime        float64   `json:"uptime"`
	Disks         []Disk    `json:"disks"`
	NICs          []NIC     `json:"nics"`
	DVDs          []Disk    `json:"dvds"`
	Boot          []string  `json:"boot"`
	ObservedAt    time.Time `json:"observedAt"`
}

func (s *Service) observe(ctx context.Context, b Binding) (Observed, error) {
	var v Observed
	p, e := s.Platform.Execute(ctx, "get", map[string]any{"vmId": b.VMID})
	if e != nil {
		return v, e
	}
	if e = json.Unmarshal(p, &v); e != nil {
		return v, e
	}
	if !strings.EqualFold(v.GUID, b.VMID) {
		return v, errors.New("Hyper-V observation identity mismatch")
	}
	return v.enrich(b), nil
}
func (v Observed) enrich(b Binding) Observed {
	v.ID = b.ID
	v.ObservedAt = time.Now().UTC()
	for i := range v.Disks {
		for _, d := range b.Disks {
			if d.Slot == v.Disks[i].Slot {
				v.Disks[i].ID = d.ID
				v.Disks[i].Role = d.Role
			}
		}
	}
	for i := range v.NICs {
		for _, n := range b.NICs {
			if strings.EqualFold(v.NICs[i].MAC, n.MAC) {
				v.NICs[i].ID = n.ID
				v.NICs[i].Role = n.Role
			}
		}
	}
	return v
}
func (v Observed) probe() host.ProbeSample {
	u := uint64(max(v.Uptime, 0))
	cpu := v.CPUUsage * 1000
	p := host.ProbeSample{ObservedAt: v.ObservedAt, UptimeSeconds: &u, CPUMilliPercent: &cpu, Unavailable: []string{"memory.used", "disk.io", "network.throughput"}}
	for _, d := range v.Disks {
		p.Disks = append(p.Disks, host.DiskProbe{Name: d.Role, TotalBytes: &d.Size})
	}
	return p
}

type InventoryEvent struct {
	At        time.Time  `json:"at"`
	Instances []Observed `json:"instances,omitempty"`
	Error     string     `json:"error,omitempty"`
}

func (s *Service) HostProbe(ctx context.Context) (json.RawMessage, string) {
	var p struct {
		Name, OS, Version     string
		LogicalCPU            int
		Memory, FreeMemory    uint64
		HyperVAvailableMemory *uint64 `json:",omitempty"`
		Uptime                float64
		CPUUse                *float64
		Running, Instances    int
		Volumes               []struct {
			DeviceID        string
			Size, FreeSpace *uint64
		}
	}
	raw, err := s.Execute(ctx, Request{Action: "host"})
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	if err != nil {
		return nil, diagnostic(err)
	}
	return marshal(p), ""
}

func (s *Service) InstanceStates(ctx context.Context) (json.RawMessage, string) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	enrolled, err := s.bindings(ctx)
	if err != nil {
		return nil, diagnostic(err)
	}
	ids := make([]string, 0, len(enrolled))
	bindings := make(map[string]host.ID, len(enrolled))
	for _, b := range enrolled {
		ids = append(ids, b.VMID)
		bindings[b.VMID] = b.ID
	}
	raw, err := s.Platform.Execute(ctx, "states", map[string]any{"vmIds": ids})
	var rows []Observed
	if err == nil {
		err = json.Unmarshal(raw, &rows)
	}
	if err != nil {
		return nil, diagnostic(err)
	}
	type state struct {
		ID         host.ID   `json:"id"`
		Name       string    `json:"name"`
		State      string    `json:"state"`
		CPU        int       `json:"cpu"`
		CPUUsage   uint32    `json:"cpuUsage"`
		Memory     uint64    `json:"memoryBytes"`
		Assigned   uint64    `json:"assignedMemoryBytes"`
		Uptime     float64   `json:"uptimeSeconds"`
		ObservedAt time.Time `json:"observedAt"`
	}
	result := make([]state, 0, len(rows))
	for _, r := range rows {
		if id, ok := bindings[strings.ToLower(r.GUID)]; ok {
			result = append(result, state{id, r.Name, r.State, r.CPU, r.CPUUsage, r.Memory, r.Assigned, r.Uptime, time.Now().UTC()})
		}
	}
	return marshal(result), ""
}

func diagnostic(err error) string {
	return strings.ToValidUTF8(err.Error()[:min(len(err.Error()), 8192)], "")
}

func (s *Service) Watch(ctx context.Context, interval time.Duration, emit func(InventoryEvent) error) error {
	if interval < 2*time.Second {
		return errors.New("poll interval must be at least two seconds")
	}
	clock := time.NewTicker(interval)
	defer clock.Stop()
	var previous string
	for {
		p, e := s.Execute(ctx, Request{Action: "list"})
		var rows []Observed
		if e == nil {
			e = json.Unmarshal(p, &rows)
		}
		ev := InventoryEvent{At: time.Now().UTC(), Instances: rows}
		var sig string
		if e != nil {
			ev.Error = e.Error()
			sig = "error:" + ev.Error
		} else {
			stable := append([]Observed{}, rows...)
			for i := range stable {
				stable[i].ObservedAt = time.Time{}
				stable[i].Uptime = 0
				stable[i].CPUUsage = 0
				stable[i].Assigned = 0
			}
			sig = string(marshal(stable))
		}
		if sig != previous {
			if e = emit(ev); e != nil {
				return e
			}
			previous = sig
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-clock.C:
		}
	}
}
