package hyperv

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

//go:embed guest-data.ps1
var windowsData string

func (s *Service) activateWindowsData(ctx context.Context, b Binding, id host.ID, size uint64, createdPath string) (json.RawMessage, error) {
	if b.GuestOS != "windows" || id <= 0 || size == 0 {
		return nil, domain.ErrGuestBinding
	}
	vm, err := s.observe(ctx, b)
	if err != nil {
		return nil, err
	}
	fresh := createdPath != ""
	if !matchesDataDisk(b, vm, id, size, createdPath) {
		if fresh {
			return nil, errors.New("created data disk does not match the attached disk")
		}
		return json.RawMessage(`{"skipped":true}`), nil
	}
	input := marshal(map[string]any{"sizeBytes": size, "initialize": fresh})
	raw, err := s.Guest.Run(ctx, b, windowsData, bytes.NewReader(input))
	if err != nil {
		return nil, err
	}
	var result struct {
		DriveLetter string
		Skipped     bool
	}
	if json.Unmarshal(raw, &result) != nil || (result.Skipped && fresh) ||
		(!result.Skipped && (len(result.DriveLetter) != 1 || result.DriveLetter[0] < 'A' || result.DriveLetter[0] > 'Z')) {
		return nil, domain.ErrGuestReadback
	}
	return raw, nil
}

// Require one boot disk and exactly one bound data disk. The same two-disk
// constraint is verified independently inside Windows before changing anything.
func matchesDataDisk(b Binding, vm Observed, id host.ID, size uint64, createdPath string) bool {
	if vm.State != "Running" || len(b.Disks) != 2 || len(vm.Disks) != 2 {
		return false
	}
	var system, data bool
	for _, binding := range b.Disks {
		for _, d := range vm.Disks {
			if d.Slot != binding.Slot || d.ID != binding.ID || d.Role != binding.Role || d.Path == "" {
				continue
			}
			switch d.Role {
			case "system":
				system = d.ID > 0 && d.ID != id && d.Size > 0
			case "data":
				data = d.ID == id && d.Size == size && d.Parent == "" && (createdPath == "" || createdPath == d.Path)
			}
		}
	}
	return system && data
}
