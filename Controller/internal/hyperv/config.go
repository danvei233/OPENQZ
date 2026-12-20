package hyperv

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	host "openqz/controller/sdk/host/v1"

	"openqz/domain"
)

type Config struct {
	ResolveCID func(string) string `json:"-"`
	// VSOCK maps enrolled machine UUIDs to host-verified numeric peers on KVM.
	VSOCK               map[string]string                           `json:"-"`
	VerifyPeer          func(context.Context, string, string) error `json:"-"`
	MediaOwners         map[string]string                           `json:"mediaOwners,omitempty"`
	HostID              host.ID                                     `json:"hostId"`
	Instances           []Binding                                   `json:"instances"`
	MediaRoots          []string                                    `json:"mediaRoots"`
	MediaIDs            map[string]host.ID                          `json:"mediaIds,omitempty"`
	BackupRoot          string                                      `json:"backupRoot"`
	SnapshotConsistency string                                      `json:"snapshotConsistency,omitempty"`
	SecretRoot          string                                      `json:"secretRoot"`
	RescueIP            string                                      `json:"rescueIp"`
	NATInterface        string                                      `json:"natInterface,omitempty"`
	ForwardPortStart    uint16                                      `json:"forwardPortStart,omitempty"`
	ForwardPortEnd      uint16                                      `json:"forwardPortEnd,omitempty"`
	VsockPortStart      uint16                                      `json:"vsockPortStart,omitempty"`
	VsockPortEnd        uint16                                      `json:"vsockPortEnd,omitempty"`
	VsockRemoteOnly     bool                                        `json:"vsockRemoteOnly,omitempty"`
	ForwardAddress      string                                      `json:"forwardAddress,omitempty"`
	Limits              Limits                                      `json:"limits"`
	StoragePools        []StoragePool                               `json:"storagePools,omitempty"`
	Networks            []HostNetwork                               `json:"networks,omitempty"`
}
type Binding struct {
	ID      host.ID       `json:"id"`
	VMID    string        `json:"vmId"`
	GuestOS string        `json:"guestOs"`
	Disks   []DiskBinding `json:"disks"`
	NICs    []NICBinding  `json:"nics"`
}
type Slot struct {
	Controller string `json:"controller"`
	Number     int    `json:"number"`
	Location   int    `json:"location"`
}
type DiskBinding struct {
	ID   host.ID `json:"id"`
	Role string  `json:"role"`
	Slot
}
type NICBinding struct {
	ID      host.ID          `json:"id"`
	MAC     string           `json:"mac"`
	Switch  string           `json:"switch"`
	Role    host.NetworkRole `json:"role"`
	NATPool string           `json:"natPool,omitempty"`
}
type Limits struct {
	Instances   *uint64 `json:"instances,omitempty"`
	CPU         *uint64 `json:"cpu,omitempty"`
	MemoryBytes *uint64 `json:"memoryBytes,omitempty"`
}

func LoadConfig(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	if prefix, _ := reader.Peek(3); bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
		_, _ = reader.Discard(3)
	}
	var c Config
	if err := Decode(reader, &c); err != nil {
		return c, err
	}
	return c, c.Validate()
}

func (c *Config) Validate() error {
	for ref, owner := range c.MediaOwners {
		if len(ref) != 64 || (owner != "windows" && owner != "linux" && owner != "other") {
			return fmt.Errorf("invalid media ownership")
		}
	}
	if c.SnapshotConsistency != "" && c.SnapshotConsistency != "application" && c.SnapshotConsistency != "standard" {
		return domain.ErrSnapshotType
	}
	if c.HostID <= 0 {
		return errors.New("hostId must be positive")
	}
	pools := map[host.ID]bool{}
	locations := map[string]bool{}
	for _, pool := range c.StoragePools {
		if pool.Kind != "" && pool.Kind != "backup" && pool.Kind != "snapshot" && pool.Kind != "system" && pool.Kind != "data" {
			return domain.ErrStorageType
		}
		if pool.ID <= 0 || pools[pool.ID] || strings.TrimSpace(pool.Name) == "" || len(pool.Locations) == 0 {
			return domain.ErrStorageConfig
		}
		pools[pool.ID] = true
		for _, path := range pool.Locations {
			key := strings.ToLower(filepath.Clean(path))
			if c.VSOCK != nil {
				// PVE keeps disk images, RAM states and backups in distinct namespaces.
				if path != filepath.Clean(path) || filepath.Dir(path) == path {
					return domain.ErrStorageDirectory
				}
				if pool.Kind == "backup" || pool.Kind == "snapshot" {
					key = pool.Kind + ":" + key
				}
			}
			if !filepath.IsAbs(path) || locations[key] {
				return domain.ErrStorageDirectory
			}
			locations[key] = true
		}
	}
	if e := validateNetworks(c.Networks); e != nil {
		return e
	}
	instances, vms := map[host.ID]bool{}, map[string]bool{}
	allDisks, allNICs := map[host.ID]bool{}, map[host.ID]bool{}
	for i := range c.Instances {
		b := &c.Instances[i]
		id, e := uuid.Parse(b.VMID)
		if e != nil || id == uuid.Nil || b.ID <= 0 || instances[b.ID] || vms[id.String()] {
			return fmt.Errorf("invalid or duplicate VM binding for instance %d", b.ID)
		}
		if b.GuestOS != "" && b.GuestOS != "windows" && b.GuestOS != "linux" {
			return fmt.Errorf("invalid guestOs for instance %d", b.ID)
		}
		b.VMID = id.String()
		instances[b.ID] = true
		vms[b.VMID] = true
		slots, macs := map[Slot]bool{}, map[string]bool{}
		system := false
		for j := range b.Disks {
			d := &b.Disks[j]
			d.Controller = strings.ToUpper(d.Controller)
			valid := d.Slot.valid()
			if c.VSOCK != nil {
				valid = d.Number == 0 && d.Location >= 0 && d.Location < map[string]int{"IDE": 4, "SCSI": 31, "VIRTIO": 16, "SATA": 6}[d.Controller]
			}
			if d.ID <= 0 || allDisks[d.ID] || slots[d.Slot] || (d.Role != "system" && d.Role != "data") || (d.Role == "system" && system) || !valid {
				return fmt.Errorf("invalid or duplicate disk binding for instance %d volume %d", b.ID, d.ID)
			}
			allDisks[d.ID], slots[d.Slot] = true, true
			system = system || d.Role == "system"
		}
		for j := range b.NICs {
			n := &b.NICs[j]
			mac, e := parseMAC(n.MAC)
			if e != nil || n.ID <= 0 || allNICs[n.ID] || macs[mac] {
				return fmt.Errorf("invalid or duplicate NIC binding for instance %d attachment %d", b.ID, n.ID)
			}
			if n.Role != host.NATNetwork && n.Role != host.PublicNetwork && n.Role != host.VPCNetwork {
				return fmt.Errorf("invalid network role for attachment %d", n.ID)
			}
			if n.Role == host.NATNetwork {
				p, err := netip.ParsePrefix(n.NATPool)
				if err != nil || !p.Addr().Is4() || p.Bits() < 1 || p.Masked() != p {
					return fmt.Errorf("attachment %d requires a configured IPv4 NAT pool", n.ID)
				}
			} else if n.NATPool != "" {
				return fmt.Errorf("NAT pool is only valid for a NAT attachment (%d)", n.ID)
			}
			n.MAC = mac
			allNICs[n.ID], macs[mac] = true, true
		}
	}
	for _, p := range append(append([]string{}, c.MediaRoots...), c.BackupRoot, c.SecretRoot) {
		if p != "" && !filepath.IsAbs(p) {
			return errors.New("media, backup and secret roots must be absolute")
		}
	}
	mediaIDs := map[host.ID]bool{}
	for path, id := range c.MediaIDs {
		contained := false
		for _, root := range c.MediaRoots {
			contained = contained || (path != root && within(root, path))
		}
		if id <= 0 || mediaIDs[id] || !filepath.IsAbs(path) || !contained || kindOf(path) == "" {
			return fmt.Errorf("invalid or duplicate registered media ID %d", id)
		}
		mediaIDs[id] = true
	}
	if c.RescueIP != "" && (net.ParseIP(c.RescueIP) == nil || net.ParseIP(c.RescueIP).To4() == nil || net.ParseIP(c.RescueIP).IsUnspecified()) {
		return domain.ErrRescueIP
	}
	if err := validateForwardRange(c.ForwardPortStart, c.ForwardPortEnd, "TCP/UDP forwarding"); err != nil {
		return err
	}
	if err := validateForwardRange(c.VsockPortStart, c.VsockPortEnd, "vsock forwarding"); err != nil {
		return err
	}
	if (c.ForwardPortStart == 0) != (c.VsockPortStart == 0) {
		return domain.ErrForwardRangePair
	}
	if c.ForwardPortStart != 0 && uint32(c.ForwardPortEnd-c.ForwardPortStart) != uint32(c.VsockPortEnd-c.VsockPortStart) {
		return domain.ErrForwardRangeCount
	}
	if c.ForwardAddress != "" {
		address := net.ParseIP(c.ForwardAddress)
		if address == nil {
			if strings.Trim(c.ForwardAddress, "0123456789.") == "" || validateProbeTarget(c.ForwardAddress) != nil {
				return domain.ErrForwardIP
			}
		} else if address.To4() == nil || address.IsUnspecified() {
			return domain.ErrForwardIP
		}
	}
	return nil
}

func validateForwardRange(start, end uint16, name string) error {
	if start == 0 && end == 0 {
		return nil
	}
	if start == 0 || end == 0 || start > end {
		return fmt.Errorf("%s port range must have valid start and end ports", name)
	}
	return nil
}
func parseMAC(s string) (string, error) {
	if len(s) == 12 {
		s = s[0:2] + ":" + s[2:4] + ":" + s[4:6] + ":" + s[6:8] + ":" + s[8:10] + ":" + s[10:12]
	}
	m, e := net.ParseMAC(s)
	if e != nil || len(m) != 6 || m[0]&1 != 0 || m.String() == "00:00:00:00:00:00" {
		return "", errors.New("expected a unicast six-byte MAC")
	}
	return strings.ToUpper(strings.ReplaceAll(m.String(), ":", "")), nil
}
func (s Slot) valid() bool {
	return (s.Controller == "IDE" && s.Number >= 0 && s.Number <= 1 && s.Location >= 0 && s.Location <= 1) || (s.Controller == "SCSI" && s.Number >= 0 && s.Number <= 3 && s.Location >= 0 && s.Location <= 63)
}
func (b Binding) Key() host.InstanceKey {
	return host.InstanceKey{ID: b.ID, ProviderRef: host.ProviderRef(b.VMID)}
}
func (c Config) binding(id host.ID) (Binding, error) {
	for _, b := range c.Instances {
		if b.ID == id {
			return b, nil
		}
	}
	return Binding{}, fmt.Errorf("instance %d has no enrollment on host %d", id, c.HostID)
}
func (c Config) CheckGuest(id host.ID, peer string, ref host.ProviderRef) error {
	b, e := c.binding(id)
	if e != nil {
		return e
	}
	if !c.matchesPeer(b, peer) || b.Key().ProviderRef != ref {
		return domain.ErrGuestBindingMismatch
	}
	return nil
}

func (c Config) matchesPeer(b Binding, peer string) bool {
	if c.VSOCK != nil {
		if c.ResolveCID != nil {
			return peer != "" && c.ResolveCID(b.VMID) == peer
		}
		return peer != "" && c.VSOCK[b.VMID] == peer
	}
	p, err := uuid.Parse(peer)
	return err == nil && p != uuid.Nil && p.String() == b.VMID
}
func (c Config) guestTransport() host.GuestTransport {
	if c.VSOCK != nil {
		return host.GuestVSock
	}
	return host.GuestHVSocket
}

func marshal(v any) json.RawMessage {
	p, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return p
}

func validateNetworks(list []HostNetwork) error {
	networks := map[host.ID]bool{}
	for _, network := range list {
		if network.ID <= 0 || networks[network.ID] || network.Switch == "" {
			return errors.New("host networks require unique positive IDs and a virtual switch")
		}
		networks[network.ID] = true
		if network.Role != host.NATNetwork && network.Role != host.PublicNetwork && network.Role != host.VPCNetwork {
			return errors.New("invalid host network role")
		}
		if network.IPSource != "" && network.IPSource != "custom" && network.IPSource != "line" {
			return domain.ErrNATPool
		}
		if network.IPSource == "line" {
			if network.Role != host.NATNetwork || network.Gateway != "" || network.NATPool != "" {
				return domain.ErrNATPool
			}
			continue
		}
		if network.Role == host.NATNetwork {
			prefix, err := netip.ParsePrefix(network.NATPool)
			if err != nil || !prefix.Addr().Is4() || prefix.Masked() != prefix || prefix.Bits() < 1 || prefix.Bits() > 30 || (prefix.Bits() < 8 || !prefix.Addr().IsPrivate() || prefix.Addr().Is4() && prefix.Addr().As4()[0] == 172 && prefix.Bits() < 12 || prefix.Addr().As4()[0] == 192 && prefix.Bits() < 16) && network.IPSource == "custom" {
				return domain.ErrNATPool
			}
			if network.Gateway != "" {
				gw, e := netip.ParseAddr(network.Gateway)
				if e != nil || !prefix.Contains(gw) || gw == prefix.Addr() || !prefix.Contains(gw.Next()) {
					return domain.ErrStaticGateway
				}
			}
		} else if network.NATPool != "" {
			return errors.New("NAT pool requires a NAT host network")
		}
	}
	return nil
}

func (s *Service) NetworkCatalog() []HostNetwork {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return append([]HostNetwork{}, s.Config.Networks...)
}

// PVE discovers bridges on startup. Persist only NAT address policies and never
// accept a bridge, network role, or provider ID override from the panel.
func (s *Service) SetNetworkPolicies(input []HostNetwork, persist func([]HostNetwork) error) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	next := append([]HostNetwork{}, s.Config.Networks...)
	if persist != nil && len(next) != len(input) {
		return domain.ErrNATPool
	}
	for i, n := range next {
		found := false
		for _, v := range input {
			if v.ID != n.ID || v.Switch != n.Switch || v.Role != n.Role {
				continue
			}
			found = true
			if n.Role == host.NATNetwork {
				next[i].IPSource, next[i].NATPool, next[i].Gateway = v.IPSource, v.NATPool, v.Gateway
			}
			break
		}
		if persist != nil && !found {
			return domain.ErrNATPool
		}
	}
	if err := validateNetworks(next); err != nil {
		return err
	}
	if persist != nil {
		if err := persist(next); err != nil {
			return err
		}
	}
	s.Config.Networks = next
	s.queries.invalidate()
	return nil
}
