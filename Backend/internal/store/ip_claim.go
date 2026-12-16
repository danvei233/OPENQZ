package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

type ipClaimRow struct {
	Address    string `gorm:"primaryKey;size:45"`
	InstanceID string `gorm:"type:bigint;index;not null"`
	TaskID     string `gorm:"type:bigint;index;default:0"`
}

func (ipClaimRow) TableName() string { return "openqz_ip_claims" }

// Previous versions freed IPs on provisioning failure. Restore only addresses
// still available; an existing claim or a live instance always takes priority.
func backfillFailedManagedIPs(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var failed []instanceRow
		if err := tx.Where("state = ? AND controller_host_id > 0 AND busy_task = 0", "failed").Order("id").Find(&failed).Error; err != nil {
			return err
		}
		for _, row := range failed {
			vm := master.Instance{ID: row.ID, Network: decode(row.NetworkJSON)}
			// The task ID is used only as an in-transaction marker.
			task := master.Task{ID: row.ID, InstanceID: row.ID}
			err := tx.Transaction(func(unit *gorm.DB) error {
				if err := reserveInstanceIPs(unit, vm, task, nil); err != nil {
					return err
				}
				return finishInstanceIPs(unit, task, true)
			})
			if err != nil && !errors.Is(translate(err), master.ErrConflict) {
				return err
			}
		}
		return nil
	})
}

func networkAddresses(network map[string]any) ([]string, error) {
	addresses := make([]string, 0)
	seen := map[string]bool{}
	for _, key := range []string{"eth1", "eth2"} {
		nic, _ := network[key].(map[string]any)
		add := func(value any) error {
			ip, _ := value.(string)
			ip = strings.TrimSpace(ip)
			if ip == "" {
				return nil
			}
			if seen[ip] {
				return fmt.Errorf("%w: IP 地址重复", master.ErrConflict)
			}
			seen[ip] = true
			addresses = append(addresses, ip)
			return nil
		}
		if err := add(nic["ip"]); err != nil {
			return nil, err
		}
		attachments, _ := nic["attachip"].([]any)
		if typed, ok := nic["attachip"].([]map[string]any); ok {
			for _, entry := range typed {
				if err := add(entry["ip"]); err != nil {
					return nil, err
				}
			}
		}
		for _, item := range attachments {
			entry, _ := item.(map[string]any)
			if err := add(entry["ip"]); err != nil {
				return nil, err
			}
		}
	}
	return addresses, nil
}

func reserveInstanceIPs(tx *gorm.DB, instance master.Instance, task master.Task, selected map[string]resourceRow) error {
	addresses, err := networkAddresses(instance.Network)
	if err != nil {
		return err
	}
	if len(addresses) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(addresses))
	for _, ip := range addresses {
		wanted[ip] = true
	}
	var instances []instanceRow
	if err := tx.Select("id", "network_json").Where("id <> ? AND state <> ?", instance.ID, "failed").Find(&instances).Error; err != nil {
		return err
	}
	for _, row := range instances {
		existing, err := networkAddresses(decode(row.NetworkJSON))
		if err != nil {
			return err
		}
		for _, ip := range existing {
			if wanted[ip] {
				return master.ErrConflict
			}
		}
	}
	for _, ip := range addresses {
		var existing ipClaimRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("address = ?", ip).First(&existing).Error
		if err == nil {
			if existing.InstanceID == instance.ID && publicID(existing.TaskID) == "" {
				continue
			}
			return master.ErrConflict
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Create(&ipClaimRow{Address: ip, InstanceID: instance.ID, TaskID: task.ID}).Error; err != nil {
			return err
		}
		var resources []resourceRow
		if selected == nil {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind IN ? AND identity = ?", ipResourceKinds, ip).Find(&resources).Error; err != nil {
				return err
			}
		} else {
			row, ok := selected[ip]
			if !ok {
				return master.ErrConflict
			}
			resources, err = selectedProvisioningAddress(tx, row)
			if err != nil {
				return err
			}
		}
		for _, row := range resources {
			data := row.domain()
			if data["pendingTask"] != nil && data["pendingTask"] != "" {
				return master.ErrConflict
			}
			if data["used"] == true || (data["instanceId"] != nil && data["instanceId"] != "") {
				return master.ErrConflict
			}
			delete(data, "id")
			data["pendingTask"] = task.ID
			encoded, err := json.Marshal(data)
			if err != nil {
				return err
			}
			if err := changed(tx.Model(&resourceRow{}).Where("id = ? AND data_json = ?", row.ID, row.DataJSON).Update("data_json", string(encoded)), master.ErrConflict); err != nil {
				return err
			}
		}
	}
	return nil
}

func finishInstanceIPs(tx *gorm.DB, task master.Task, success bool) error {
	var claims []ipClaimRow
	if err := tx.Where("task_id = ? AND instance_id = ?", task.ID, task.InstanceID).Find(&claims).Error; err != nil {
		return err
	}
	var instance instanceRow
	if err := tx.Where("id = ?", task.InstanceID).First(&instance).Error; err != nil {
		return err
	}
	for _, claim := range claims {
		var rows []resourceRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind IN ? AND identity = ?", ipResourceKinds, claim.Address).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			data := row.domain()
			if data["pendingTask"] != task.ID {
				continue
			}
			delete(data, "id")
			delete(data, "pendingTask")
			if success {
				data["instanceId"], data["instanceName"], data["used"] = instance.ID, instance.Name, true
			}
			encoded, err := json.Marshal(data)
			if err != nil {
				return err
			}
			if err := changed(tx.Model(&resourceRow{}).Where("id = ? AND data_json = ?", row.ID, row.DataJSON).Update("data_json", string(encoded)), master.ErrConflict); err != nil {
				return err
			}
		}
		if success {
			if err := tx.Model(&claim).Update("task_id", 0).Error; err != nil {
				return err
			}
		} else if err := tx.Delete(&claim).Error; err != nil {
			return err
		}
	}
	return nil
}
