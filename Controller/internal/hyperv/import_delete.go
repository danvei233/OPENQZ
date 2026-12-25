package hyperv

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

var legacyDataSuffix = regexp.MustCompile(`^_data[0-9]+$`)

// Only trust the provider's readback, never paths supplied by an API client.
// Legacy roots remain valid when a volume has been retired for new allocations.
func legacyDiskPath(id host.ID, name string, d Disk) bool {
	file := strings.ToLower(strings.ReplaceAll(d.Path, "\\", "/"))
	name = strings.ToLower(name)
	if len(file) < 4 || file[0] < 'a' || file[0] > 'z' || file[1:3] != ":/" || strings.ContainsAny(file[3:], ":*?[]") || path.Clean(file) != file || name == "" || name == "." || name == ".." || path.Base(path.Dir(file)) != name {
		return false
	}
	ext := path.Ext(file)
	if ext != ".vhdx" && ext != ".vhd" {
		return false
	}
	stem := strings.TrimSuffix(path.Base(file), ext)
	root := path.Base(path.Dir(path.Dir(file)))
	if d.Role == "system" && root == "system_vhd" {
		if task, ok := strings.CutPrefix(stem, fmt.Sprintf("openqz-%d-%d-", id, d.ID)); ok {
			n, err := strconv.ParseUint(task, 10, 64)
			return err == nil && n > 0
		}
	}
	base, ok := strings.CutPrefix(stem, name)
	if !ok {
		return false
	}
	return d.Role == "system" && root == "system_vhd" && base == "_os" || d.Role == "data" && root == "data_vhd" && legacyDataSuffix.MatchString(base)
}

func (s *Service) prepareImportDelete(ctx context.Context, b Binding, p DeleteParams) (instanceRecord, error) {
	var row instanceRecord
	pve := s.Config.VSOCK != nil
	if b.VMID == "" || (!pve || p.VMID != "") && !strings.EqualFold(b.VMID, p.VMID) {
		return row, domain.ErrImportedDeletion
	}
	vm, err := s.observe(ctx, b)
	if err != nil {
		return row, err
	}
	if len(vm.Disks) == 0 || !pve && len(vm.Disks) != len(b.Disks) {
		return row, fmt.Errorf("%w：实际 %d 块，登记 %d 块", domain.ErrImportedDeletion, len(vm.Disks), len(b.Disks))
	}
	seen := map[Slot]bool{}
	for _, d := range vm.Disks {
		if seen[d.Slot] || d.Path == "" || !pve && (d.ID == 0 || d.Parent != "" || !legacyDiskPath(b.ID, vm.Name, d)) {
			return row, fmt.Errorf("%w：请检查 %s %d:%d 的路径、快照和绑定", domain.ErrImportedDeletion, d.Controller, d.Number, d.Location)
		}
		seen[d.Slot] = true
	}
	row = instanceRecord{ID: b.ID, HostID: s.Config.HostID, Name: vm.Name, State: "deleting", Binding: string(marshal(b)), ImportedDisks: string(marshal(vm.Disks))}
	payload := row.storageParams()
	payload["vmId"], payload["force"], payload["deleteStorage"] = b.VMID, p.Force, p.DeleteStorage
	_, err = s.Platform.Execute(ctx, "instance.delete.check", payload)
	return row, err
}
