package hyperv

import (
	"context"
	"encoding/json"
	"strings"

	"gorm.io/gorm"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

// A configured VM owns no managed storage reservation. Only the installed OS
// can change here; disk slots, NICs and VM identity still come from the config.
type importedGuestOS struct {
	HostID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID host.ID `gorm:"primaryKey;autoIncrement:false"`
	VMID       string  `gorm:"primaryKey"`
	GuestOS    string
}

func (importedGuestOS) TableName() string { return "hyperv_imported_guest_os" }

// ImportedBindingState is needed before PVE probes static machines, before
// OpenLedger has migrated a new or older database. Never probe a retired VM.
func ImportedBindingState(ctx context.Context, db *gorm.DB, hostID, id host.ID, ref string) (guestOS string, removed bool, err error) {
	if db == nil {
		return "", false, nil
	}
	db = db.WithContext(ctx)
	if db.Migrator().HasColumn(&instanceRecord{}, "ImportedDisks") {
		var row instanceRecord
		if err := db.Where("host_id=? AND id=? AND imported_disks<>''", hostID, id).Limit(1).Find(&row).Error; err != nil {
			return "", false, err
		}
		if row.ImportedDisks != "" {
			var b Binding
			if json.Unmarshal([]byte(row.Binding), &b) != nil || b.VMID != ref {
				return "", false, domain.ErrGuestBindingMismatch
			}
			return "", true, nil
		}
	}
	if !db.Migrator().HasTable(&importedGuestOS{}) {
		return "", false, nil
	}
	var row importedGuestOS
	if err := db.Where("host_id=? AND instance_id=? AND vm_id=?", hostID, id, ref).Limit(1).Find(&row).Error; err != nil {
		return "", false, err
	}
	if row.InstanceID != 0 && row.GuestOS != "linux" && row.GuestOS != "windows" {
		return "", false, domain.ErrGuestBindingMismatch
	}
	return row.GuestOS, false, nil
}

func (s *Service) applyImportedGuestOS(ctx context.Context, configured []Binding) error {
	if len(configured) == 0 {
		return nil
	}
	var rows []importedGuestOS
	if err := s.Ledger.db.WithContext(ctx).Where("host_id=?", s.Config.HostID).Find(&rows).Error; err != nil {
		return err
	}
	byID := make(map[host.ID]*Binding, len(configured))
	for i := range configured {
		byID[configured[i].ID] = &configured[i]
	}
	for _, row := range rows {
		if b := byID[row.InstanceID]; b != nil && b.VMID == row.VMID {
			if row.GuestOS != "linux" && row.GuestOS != "windows" {
				return domain.ErrGuestBindingMismatch
			}
			b.GuestOS = row.GuestOS
		}
	}
	return nil
}

func (s *Service) checkImportReinstall(db *gorm.DB, b Binding, vm Observed) error {
	var count int64
	if err := db.Model(&instanceRecord{}).Where("host_id=? AND id=?", s.Config.HostID, b.ID).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 || len(vm.Disks) != len(b.Disks) || len(vm.NICs) != len(b.NICs) {
		return domain.ErrGuestBindingMismatch
	}
	// observe assigns IDs only to a matching slot or MAC. Reject missing,
	// ambiguous or moved attachments before staging a replacement VHD.
	disks := map[host.ID]bool{}
	for _, d := range vm.Disks {
		if d.ID <= 0 || disks[d.ID] || d.Path == "" || d.Size == 0 || d.Parent != "" {
			return domain.ErrGuestBindingMismatch
		}
		disks[d.ID] = true
	}
	switches := make(map[host.ID]string, len(b.NICs))
	for _, nic := range b.NICs {
		switches[nic.ID] = nic.Switch
	}
	for _, nic := range vm.NICs {
		want, ok := switches[nic.ID]
		if !ok || (want != "" && !strings.EqualFold(want, nic.Switch)) {
			return domain.ErrGuestBindingMismatch
		}
		delete(switches, nic.ID)
	}
	return nil
}
