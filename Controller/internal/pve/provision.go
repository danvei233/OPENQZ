package pve

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"openqz/controller/internal/hyperv"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

// Dynamic machines are authorized by reservations. Static imports must match
// both the node configuration and the disk inventory pinned by the ledger.
type reservation struct {
	Machine                `gorm:"embedded"`
	Store                  string
	DataStore              string
	SystemBytes, DataBytes uint64
	Deleted                bool
}

func (reservation) TableName() string { return "pve_reservations" }
func (p *Provider) Attach(ctx context.Context, db *gorm.DB) error {
	if err := db.AutoMigrate(&reservation{}); err != nil {
		return err
	}
	var rows []reservation
	if err := db.WithContext(ctx).Where("deleted = ?", false).Find(&rows).Error; err != nil {
		return err
	}
	cfg := p.cfg
	cfg.Machines = append([]Machine{}, cfg.Machines...)
	for _, r := range rows {
		cfg.Machines = append(cfg.Machines, r.Machine)
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	for _, r := range rows {
		p.machines[r.UUID] = r.Machine
	}
	p.db = db
	return nil
}
func (p *Provider) machine(ref string) (Machine, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	m, ok := p.machines[ref]
	return m, ok
}
func (p *Provider) allMachines() []Machine {
	p.mu.RLock()
	defer p.mu.RUnlock()
	rows := make([]Machine, 0, len(p.machines))
	for _, m := range p.machines {
		rows = append(rows, m)
	}
	return rows
}
func (p *Provider) resolveCID(ref string) string {
	m, ok := p.machine(ref)
	if !ok {
		return ""
	}
	return fmt.Sprint(m.CID)
}

type allocation struct {
	InstanceID                 host.ID
	VMID, Location, Image, ISO string
	DataLocation               string
	Config                     hyperv.CreateParams
	Binding                    hyperv.Binding
	Force, DeleteStorage       bool
	KeepReservation            bool
	ImportedDisks              []hyperv.Disk
	ImportedName               string
}

func (p *Provider) provision(ctx context.Context, op string, payload any) (json.RawMessage, error) {
	var q allocation
	if err := decode(payload, &q); err != nil || q.InstanceID <= 0 {
		return nil, domain.ErrPVEProvision
	}
	if len(q.ImportedDisks) > 0 && (op == "instance.delete.check" || op == "instance.delete") && q.DeleteStorage && !q.KeepReservation {
		for _, m := range p.cfg.Machines {
			if m.ID == q.InstanceID && m.UUID == q.VMID {
				return p.removeMachine(ctx, op, q, reservation{Machine: m}, func() error { return p.checkImported(ctx, m, q) })
			}
		}
		return nil, domain.ErrPVEIdentity
	}
	if p.db == nil || p.cfg.Provision == nil {
		return nil, domain.ErrPVEProvision
	}
	db := p.db.WithContext(ctx)
	var r reservation
	err := db.Where("id = ?", q.InstanceID).Take(&r).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if op == "instance.create" {
		if q.Binding.ID != q.InstanceID || r.Deleted {
			return nil, domain.ErrPVEIdentity
		}
		vm, e := p.create(ctx, q, r)
		if e != nil {
			return nil, e
		}
		return encode(vm)
	}
	if op != "instance.delete.check" && op != "instance.delete" || !q.DeleteStorage {
		return nil, domain.ErrPVEDelete
	}
	if err != nil && q.VMID == "" {
		return encode(true)
	}
	if err != nil || q.VMID != "" && r.UUID != q.VMID {
		return nil, domain.ErrPVEDelete
	}
	if r.Deleted {
		return encode(true)
	}
	return p.removeMachine(ctx, op, q, r, func() error { return p.checkOwned(ctx, r) })
}

func (p *Provider) checkImported(ctx context.Context, m Machine, q allocation) error {
	c, err := p.config(ctx, m)
	if err != nil {
		return err
	}
	id := strconv.Itoa(m.VMID)
	seen := 0
	system := false
	for k := range c {
		if strings.HasPrefix(k, "unused") || strings.HasPrefix(k, "efidisk") || strings.HasPrefix(k, "tpmstate") {
			return domain.ErrPVEDelete
		}
		if !diskKey.MatchString(k) || option(c.text(k), "media") == "cdrom" {
			continue
		}
		vol, _, _ := strings.Cut(c.text(k), ",")
		store, file, ok := strings.Cut(vol, ":")
		if !ok || store == "" {
			return domain.ErrPVEDelete
		}
		parts := diskFile.FindStringSubmatch(file)
		if parts == nil || parts[1] != id || parts[2] != id {
			index, match := strings.CutPrefix(file, "vm-"+id+"-disk-")
			if _, err := strconv.ParseUint(index, 10, 32); !match || err != nil {
				return domain.ErrPVEDelete
			}
		}
		for _, disk := range q.ImportedDisks {
			if disk.Slot == slot(k) && disk.Path == vol {
				seen++
				system = system || k == m.System
				vol = ""
				break
			}
		}
		if vol != "" {
			return domain.ErrPVEDelete
		}
	}
	if !system || seen != len(q.ImportedDisks) {
		return domain.ErrPVEDelete
	}
	return nil
}

func (p *Provider) removeMachine(ctx context.Context, op string, q allocation, r reservation, verify func() error) (json.RawMessage, error) {
	exists, e := p.exists(ctx, r.VMID)
	if e != nil {
		return nil, e
	}
	if exists {
		if e = verify(); e != nil {
			return nil, e
		}
		vm, e := p.current(ctx, r.Machine)
		if e != nil {
			return nil, e
		}
		if vm.State != "Off" && !q.Force {
			return nil, domain.ErrPVEReconfig
		}
		if len(q.ImportedDisks) > 0 && vm.Name != q.ImportedName {
			return nil, domain.ErrPVEIdentity
		}
		if op == "instance.delete" {
			if vm.State != "Off" {
				if e = p.qm(ctx, r.Machine, "关机", "stop"); e != nil {
					return nil, e
				}
			}
			if e = verify(); e != nil {
				return nil, e
			}
			if p.cfg.BridgeFirewall && !q.KeepReservation {
				fw := vmFirewall{p: p, m: r.Machine}
				if e = fw.applyBridge(ctx, nil); e != nil {
					return nil, e
				}
			}
			if e = p.qm(ctx, r.Machine, "删除虚拟机", "destroy"); e != nil {
				return nil, e
			}
			if present, err := p.exists(ctx, r.VMID); err != nil {
				return nil, err
			} else if present {
				return nil, domain.ErrPVEDelete
			}
		}
	}
	if op == "instance.delete" && !q.KeepReservation {
		if len(q.ImportedDisks) == 0 {
			if e = p.db.WithContext(ctx).Model(&reservation{}).Where("id=? AND uuid=?", r.ID, r.UUID).Update("deleted", true).Error; e != nil {
				return nil, e
			}
		}
		p.mu.Lock()
		delete(p.machines, r.UUID)
		p.mu.Unlock()
		p.Refresh()
	}
	return encode(true)
}
func (p *Provider) checkOwned(ctx context.Context, r reservation) error {
	c, e := p.config(ctx, r.Machine)
	if e != nil {
		return e
	}
	if c.text("description") != "openqz-"+r.UUID {
		return domain.ErrPVEDelete
	}
	for k := range c {
		if strings.HasPrefix(k, "unused") || strings.HasPrefix(k, "efidisk") || strings.HasPrefix(k, "tpmstate") {
			return domain.ErrPVEDelete
		}
		if !diskKey.MatchString(k) || option(c.text(k), "media") == "cdrom" {
			continue
		}
		vol, _, _ := strings.Cut(c.text(k), ",")
		store, file, _ := strings.Cut(vol, ":")
		parts := diskFile.FindStringSubmatch(file)
		expected := r.Store
		if k == "scsi1" && r.DataStore != "" {
			expected = r.DataStore
		}
		if (k != "scsi0" && k != "scsi1") || store != expected || parts == nil || parts[1] != strconv.Itoa(r.VMID) || parts[1] != parts[2] || parts[3] != "qcow2" {
			return domain.ErrPVEDelete
		}
	}
	return nil
}
func (p *Provider) occupied(ctx context.Context) (map[int]bool, error) {
	var v []struct{ VMID int }
	if err := p.read(ctx, "/cluster/resources", &v, false); err != nil {
		return nil, err
	}
	occupied := map[int]bool{}
	for _, i := range v {
		occupied[i.VMID] = true
	}
	return occupied, nil
}
func (p *Provider) exists(ctx context.Context, id int) (bool, error) {
	var rows []stat
	if err := p.read(ctx, "qemu", &rows, false); err != nil {
		return false, err
	}
	for _, s := range rows {
		if s.VMID == id {
			return true, nil
		}
	}
	return false, nil
}
func (p *Provider) reserve(ctx context.Context, q allocation, system, data string) (reservation, error) {
	spec := p.cfg.Provision
	used, e := p.occupied(ctx)
	if e != nil {
		return reservation{}, e
	}
	peers := map[uint32]bool{}
	for _, m := range p.allMachines() {
		used[m.VMID] = true
		peers[m.CID] = true
	}
	vmid := spec.First
	for vmid <= spec.Last && used[vmid] {
		vmid++
	}
	if vmid > spec.Last {
		return reservation{}, domain.ErrPVEFull
	}
	key := uuid.New()
	cid := binary.BigEndian.Uint32(key[:4]) & 0x7fffffff
	if cid < 3 || peers[cid] {
		return reservation{}, domain.ErrPVEIdentity
	}
	r := reservation{Machine: Machine{ID: q.InstanceID, UUID: key.String(), VMID: vmid, CID: cid, System: "scsi0", OS: q.Config.GuestOS},
		Store: system, DataStore: data, SystemBytes: q.Config.SystemBytes, DataBytes: q.Config.DataBytes}
	if err := p.db.WithContext(ctx).Create(&r).Error; err != nil {
		return reservation{}, err
	}
	p.mu.Lock()
	p.machines[r.UUID] = r.Machine
	p.mu.Unlock()
	return r, nil
}
func (p *Provider) create(ctx context.Context, q allocation, r reservation) (hyperv.Creation, error) {
	var zero hyperv.Creation
	spec := p.cfg.Provision
	v := q.Config
	if !token.MatchString(v.Name) || v.SystemBytes%(1<<30) != 0 || v.DataBytes%(1<<30) != 0 || len(q.Binding.NICs) > 32 {
		return zero, domain.ErrPVEProvision
	}
	system, data, err := p.diskStores(q)
	if err != nil {
		return zero, err
	}
	disk := fmt.Sprintf("%s:%d,format=qcow2", system, v.SystemBytes>>30)
	if q.Image != "" {
		if !p.cfg.allowsTemplate(q.Image) || !token.MatchString(filepath.Base(q.Image)) || !strings.HasSuffix(q.Image, "-guest.qcow2") || strings.ContainsAny(q.Image, ",\n:") {
			return zero, domain.ErrPVEMedia
		}
		raw, err := p.run(ctx, "qemu-img", "info", "--output=json", "-f", "qcow2", q.Image)
		var info struct {
			Size    uint64 `json:"virtual-size"`
			Backing string `json:"backing-filename"`
			Data    string `json:"data-file"`
		}
		if err != nil || json.Unmarshal(raw, &info) != nil || info.Size == 0 || info.Size > v.SystemBytes || info.Backing != "" || info.Data != "" {
			return zero, domain.ErrTemplateMismatch
		}
		disk = system + ":0,format=qcow2,import-from=" + q.Image
	}
	iso, order := "none", "scsi0;ide0"
	if q.ISO != "" {
		for name, dir := range p.cfg.ISO {
			if filepath.Dir(q.ISO) == dir && token.MatchString(filepath.Base(q.ISO)) {
				iso = name + ":iso/" + filepath.Base(q.ISO)
			}
		}
		if iso == "none" {
			return zero, domain.ErrPVEMedia
		}
		order = "ide0;scsi0"
	}
	existing := r.ID > 0
	if !existing {
		var err error
		r, err = p.reserve(ctx, q, system, data)
		if err != nil {
			return zero, err
		}
	}
	if r.Store != system || r.DataStore != data && !(r.DataStore == "" && data == system) {
		return zero, domain.ErrPVEStorage
	}
	present := false
	if existing {
		var err error
		present, err = p.exists(ctx, r.VMID)
		if err != nil {
			return zero, err
		}
	}
	if !present {
		args := []string{"create", strconv.Itoa(r.VMID), "--name", v.Name, "--description", "openqz-" + r.UUID, "--cores", fmt.Sprint(v.CPU), "--memory", fmt.Sprint(v.MemoryBytes >> 20), "--smbios1", "uuid=" + r.UUID, "--machine", "q35", "--bios", map[int]string{1: "seabios", 2: "ovmf"}[v.Generation], "--scsihw", "virtio-scsi-pci", "--scsi0", disk, "--ide0", iso + ",media=cdrom", "--boot", "order=" + order, "--args", fmt.Sprintf("-device vhost-vsock-pci,guest-cid=%d", r.CID)}
		// Keep the CPU baseline stable across OS reinstalls on this node.
		if spec.CPUModel != "" {
			args = append(args, "--cpu", spec.CPUModel)
		}
		// Windows interprets the RTC as local time on first boot. Giving it
		// UTC can put the newly issued Guest certificate hours in the future.
		if v.GuestOS == "windows" {
			args = append(args, "--localtime", "1")
		}
		if v.DataBytes > 0 {
			args = append(args, "--scsi1", fmt.Sprintf("%s:%d,format=qcow2", data, v.DataBytes>>30))
		}
		for i, n := range q.Binding.NICs {
			if len(n.MAC) != 12 || !token.MatchString(n.Switch) {
				return zero, domain.ErrPVESlot
			}
			mac := n.MAC[:2]
			for j := 2; j < 12; j += 2 {
				mac += ":" + n.MAC[j:j+2]
			}
			args = append(args, "--net"+strconv.Itoa(i), "virtio="+mac+",bridge="+n.Switch)
		}
		defer p.Refresh()
		if _, e := p.run(ctx, "qm", args...); e != nil {
			return zero, domain.PVECommand("创建虚拟机")
		}
	}
	if e := p.checkOwned(ctx, r); e != nil {
		return zero, e
	}
	vm, e := p.current(ctx, r.Machine)
	if e != nil {
		return zero, e
	}
	for _, d := range vm.Disks {
		if d.Role == "system" && d.Size < v.SystemBytes {
			if e = p.qm(ctx, r.Machine, "扩展模板磁盘", "resize", "scsi0", fmt.Sprintf("%dG", v.SystemBytes>>30)); e != nil {
				return zero, e
			}
			vm, e = p.current(ctx, r.Machine)
			if e != nil {
				return zero, e
			}
			break
		}
	}
	created := hyperv.Creation{Observed: vm}
	freshData := !present && v.GuestOS == "windows" && v.DataBytes > 0
	var systemOK bool
	for _, d := range vm.Disks {
		if d.Role == "system" {
			systemOK = d.Size == v.SystemBytes
		}
		if freshData && d.Slot == (hyperv.Slot{Controller: "SCSI", Location: 1}) && d.Size == v.DataBytes {
			created.CreatedDataPath = d.Path
		}
	}
	if !systemOK || (freshData && created.CreatedDataPath == "") {
		return zero, domain.ErrPVEStorage
	}
	return created, nil
}
