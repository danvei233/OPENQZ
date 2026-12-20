package master

import (
	"context"
	"regexp"
	"strings"

	"openqz/domain"
)

var systemIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func ValidSystemID(id string) bool {
	return systemIDPattern.MatchString(id)
}

// Imported Hyper-V records can contain the old logical code instead of a
// provider filename. Match it against explicit metadata only.
func (i Instance) MatchesManagedTemplate(platform, filename, systemID string) bool {
	return i.OS == filename || (platform == "hyperv" && i.ControllerVMID != "" &&
		i.Network["_qz_hyperv_origin"] == i.ControllerVMID && !ManagedTemplate(platform, i.OS) &&
		strings.EqualFold(i.OS, systemID))
}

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
		if !ValidSystemID(row.SystemID) || strings.TrimSpace(row.Name) == "" || !ManagedTemplate(platform, row.FileName) {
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

// The legacy API has four OS groups. Generic Linux keeps its historical
// Debian-compatible group without inferring a distro from a name or code.
func ManagedImageType(guest, distro string) (osType, family string) {
	if guest == "windows" && (distro == "" || distro == "windows") {
		return "windows", "Windows"
	}
	if guest == "linux" {
		switch distro {
		case "", "linux":
			return "debian", "Linux"
		case "debian":
			return "debian", "Debian"
		case "ubuntu":
			return "ubuntu", "Ubuntu"
		case "centos":
			return "centos", "CentOS"
		case "almalinux":
			return "centos", "AlmaLinux"
		case "rocky":
			return "centos", "Rocky Linux"
		}
	}
	return "", ""
}
