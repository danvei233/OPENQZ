package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"openqz/internal/legacyqz"
)

type LegacyCredentialCounts struct {
	Panel  int `json:"panel"`
	System int `json:"system"`
}

// RestoreLegacyCredentials fills missing credentials on an offline OpenQZ copy.
// The stable instance ID, original name, and existing panel hash must all match.
func (s *Store) RestoreLegacyCredentials(ctx context.Context, hosts []map[string]string) (LegacyCredentialCounts, error) {
	var counts LegacyCredentialCounts
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seen := make(map[string]bool, len(hosts))
		for _, host := range hosts {
			if host["id"] == "" || seen[host["id"]] {
				return fmt.Errorf("invalid or duplicate instance identifier in credential snapshot")
			}
			seen[host["id"]] = true
			id := legacyqz.ID("instance", host["id"])
			id, err := resolveOrOriginal(tx, "instance", id)
			if err != nil {
				return err
			}
			var current instanceRow
			if err := tx.Where("id = ?", id).Take(&current).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return err
			}
			if current.Name != host["host_name"] || publicID(current.BusyTask) != "" {
				continue
			}
			panel := host["panel_password"]
			panelMatches := panel != "" && len(panel) <= 72 && bcrypt.CompareHashAndPassword([]byte(current.PanelHash), []byte(panel)) == nil
			if !panelMatches {
				continue
			}
			values := make(map[string]any)
			if current.PanelPassword == "" {
				values["panel_password"] = panel
				counts.Panel++
			}
			if current.SystemPassword == "" {
				var changed int64
				if err := tx.Model(&taskRow{}).Where("instance_id = ? AND action IN ? AND state IN ?", id,
					[]string{"password", "reinstall", "recreate", "restore_snapshot", "restore_backup"},
					[]string{"pending", "unknown", "succeeded"}).Count(&changed).Error; err != nil {
					return err
				}
				system := host["os_password"]
				if changed == 0 && system != "" && len(system) <= 512 {
					values["system_password"] = system
					counts.System++
				}
			}
			traffic := strings.TrimSpace(host["traffic"])
			if traffic != "" {
				network := decode(current.NetworkJSON)
				if network != nil && network["traffic"] == nil {
					network["traffic"] = traffic
					encoded, err := mapJSON(network)
					if err != nil {
						return err
					}
					values["network_json"] = encoded
				}
			}
			if len(values) != 0 {
				result := tx.Model(&instanceRow{}).Where("id = ? AND panel_hash = ? AND busy_task = 0", id, current.PanelHash).Updates(values)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return fmt.Errorf("instance %s changed during credential restore", id)
				}
			}
		}
		return nil
	})
	if err != nil {
		return LegacyCredentialCounts{}, err
	}
	return counts, nil
}
