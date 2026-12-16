package master

import (
	"context"
	"openqz/domain"
	"strings"
)

// Managed templates come exclusively from the selected host. The legacy line
// catalog and its limits are intentionally not part of this contract.
type templateSource interface {
	ManagedImages(context.Context, int64, string) ([]PortalImage, error)
}

func (s *Service) ManagedTemplates(ctx context.Context, host int64, platform, currentOS string) ([]PortalImage, error) {
	provider, ok := s.node.(templateSource)
	if !ok || host <= 0 {
		return nil, ErrConflict
	}
	rows, err := provider.ManagedImages(ctx, host, platform)
	if err != nil {
		return nil, err
	}
	out := make([]PortalImage, 0, len(rows))
	for _, row := range rows {
		if !validImage.MatchString(row.FileName) || !ManagedTemplate(platform, row.FileName) {
			continue
		}
		if currentOS != "" && strings.EqualFold(currentOS, "windows") != (row.OSType == "windows") {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}
func (s *Service) validateManagedImage(ctx context.Context, n Node, i Instance) error {
	rows, err := s.ManagedTemplates(ctx, i.ControllerHostID, n.Type, "")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.FileName == i.OS && row.OSType == i.OSType {
			return nil
		}
	}
	return domain.ErrPlacementImage
}

// ManagedImageDetails also formats the console title without a catalog lookup.
func ManagedImageDetails(filename, guest string) (name, osType, family string) {
	name = filename
	for _, suffix := range []string{"-guest.vhdx", "-guest.qcow2"} {
		if strings.HasSuffix(strings.ToLower(name), suffix) {
			name = name[:len(name)-len(suffix)]
			break
		}
	}
	base := strings.ToLower(name)
	switch {
	case strings.EqualFold(guest, "windows"):
		osType, family = "windows", "Windows"
	case strings.Contains(base, "ubuntu"):
		osType, family = "ubuntu", "Ubuntu"
	case strings.Contains(base, "centos"):
		osType, family = "centos", "CentOS"
	case strings.Contains(base, "alma"):
		osType, family = "centos", "AlmaLinux"
	case strings.Contains(base, "rocky"):
		osType, family = "centos", "Rocky Linux"
	case strings.Contains(base, "debian"):
		osType, family = "debian", "Debian"
	default:
		osType, family = "debian", "Linux"
	}
	if len(name) >= len(family) && strings.EqualFold(name[:len(family)], family) {
		name = strings.TrimSpace(family + " " + strings.TrimLeft(name[len(family):], "-_."))
	}
	return
}
