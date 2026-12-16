package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

type networkPlanRow struct {
	ID       string `gorm:"primaryKey;type:bigint"`
	PlanJSON string `gorm:"type:text;not null"`
}

// PendingNetworkChange returns the plan that still owns an IP reservation.
// Historical plans remain readable after a later retry takes over their claims.
func (s *Store) PendingNetworkChange(ctx context.Context, instanceID string) (master.NetworkPlan, error) {
	plan, err := pendingNetworkChange(s.db.WithContext(ctx), instanceID)
	return plan, translate(err)
}

func pendingNetworkChange(tx *gorm.DB, instanceID string) (master.NetworkPlan, error) {
	var rows []networkPlanRow
	tasks := tx.Model(&taskRow{}).Select("id").Where("instance_id = ? AND action IN ?", instanceID, []string{"ip_add", "ip_remove", "ip_primary"})
	if err := tx.Where("id IN (?)", tasks).Order("id DESC").Find(&rows).Error; err != nil {
		return master.NetworkPlan{}, err
	}
	for _, row := range rows {
		var plan master.NetworkPlan
		if err := json.Unmarshal([]byte(row.PlanJSON), &plan); err != nil {
			return master.NetworkPlan{}, err
		}
		for _, change := range plan.Changes {
			var resource resourceRow
			if err := tx.Where("kind = ? AND id = ?", "public-ips", change.ID).First(&resource).Error; err != nil {
				if err == gorm.ErrRecordNotFound {
					continue
				}
				return master.NetworkPlan{}, err
			}
			if resource.domain()["pendingTask"] == plan.Task.ID {
				return plan, nil
			}
		}
	}
	return master.NetworkPlan{}, gorm.ErrRecordNotFound
}

func sameNetworkChange(left, right master.NetworkPlan) bool {
	left.Task, right.Task = master.Task{}, master.Task{}
	left.RetryOf, right.RetryOf = "", ""
	return reflect.DeepEqual(left, right)
}

func (s *Store) BeginNetworkChange(ctx context.Context, instance master.Instance, plan master.NetworkPlan) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		update := tx.Model(&instanceRow{}).Where("id = ? AND node_id = ? AND busy_task = 0 AND state = ? AND COALESCE(expiry_status, '') = ''", instance.ID, instance.NodeID, instance.State).Update("busy_task", plan.Task.ID)
		if err := changed(update, master.ErrConflict); err != nil {
			return err
		}
		var current instanceRow
		if err := tx.Where("id = ?", instance.ID).First(&current).Error; err != nil {
			return err
		}
		if !reflect.DeepEqual(decode(current.NetworkJSON), instance.Network) {
			return master.ErrConflict
		}
		if plan.Task.InstanceID != instance.ID || len(plan.Changes) != 1 {
			return master.ErrConflict
		}
		previous, err := pendingNetworkChange(tx, instance.ID)
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		if plan.RetryOf == "" && err == nil {
			return master.ErrConflict
		}
		if plan.RetryOf != "" {
			if err != nil || previous.Task.ID != plan.RetryOf || previous.Task.Action != plan.Task.Action || !sameNetworkChange(previous, plan) {
				return master.ErrConflict
			}
			var task taskRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND instance_id = ? AND action = ? AND state = ?", plan.RetryOf, instance.ID, plan.Task.Action, "failed").First(&task).Error; err != nil {
				return err
			}
		}
		if plan.Task.Action == "ip_remove" {
			address, _ := plan.Changes[0].Before["ip"].(string)
			var rules []networkRuleRow
			if err := tx.Where("instance_id = ? AND kind IN ?", instance.ID, []string{"port", "domain"}).Find(&rules).Error; err != nil {
				return err
			}
			for _, row := range rules {
				rule, err := row.domain()
				if err != nil {
					return err
				}
				if rule.Rule.DestinationIP == address {
					return fmt.Errorf("%w: 请先移除此 IP 的端口或域名转发", master.ErrConflict)
				}
			}
		}
		if plan.AddedAddress != "" {
			var instances []instanceRow
			if err := tx.Select("id", "network_json").Where("id <> ? AND state <> ?", instance.ID, "failed").Find(&instances).Error; err != nil {
				return err
			}
			if plan.RetryOf != "" {
				if err := changed(tx.Model(&ipClaimRow{}).Where("address = ? AND instance_id = ? AND task_id = ?", plan.AddedAddress, instance.ID, plan.RetryOf).Update("task_id", plan.Task.ID), master.ErrConflict); err != nil {
					return err
				}
			} else if err := tx.Create(&ipClaimRow{Address: plan.AddedAddress, InstanceID: instance.ID, TaskID: plan.Task.ID}).Error; err != nil {
				return err
			}
			for _, candidate := range instances {
				network := decode(candidate.NetworkJSON)
				for _, nic := range []string{"eth1", "eth2"} {
					item, _ := network[nic].(map[string]any)
					if item["ip"] == plan.AddedAddress {
						return master.ErrConflict
					}
					attachments, _ := item["attachip"].([]any)
					for _, entry := range attachments {
						address, _ := entry.(map[string]any)
						if address["ip"] == plan.AddedAddress {
							return master.ErrConflict
						}
					}
				}
			}
		}
		for _, change := range plan.Changes {
			var row resourceRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND id = ?", "public-ips", change.ID).First(&row).Error; err != nil {
				return err
			}
			reserved := row.domain()
			if plan.RetryOf != "" {
				if reserved["pendingTask"] != plan.RetryOf {
					return master.ErrConflict
				}
				delete(reserved, "pendingTask")
			}
			if !reflect.DeepEqual(reserved, change.Before) || (reserved["pendingTask"] != nil && reserved["pendingTask"] != "") {
				return master.ErrConflict
			}
			delete(reserved, "id")
			reserved["pendingTask"] = plan.Task.ID
			data, err := json.Marshal(reserved)
			if err != nil {
				return err
			}
			result := tx.Model(&resourceRow{}).Where("id = ? AND data_json = ?", row.ID, row.DataJSON).Update("data_json", string(data))
			if err := changed(result, master.ErrConflict); err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		if err := tx.Create(&networkPlanRow{ID: plan.Task.ID, PlanJSON: string(encoded)}).Error; err != nil {
			return err
		}
		task := plan.Task
		return tx.Create(&taskRow{ID: task.ID, CallbackKey: task.CallbackKey, InstanceID: task.InstanceID, Action: task.Action, State: task.State, PreviousState: task.PreviousState, CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt}).Error
	}))
}

func (s *Store) FinishNetworkChange(ctx context.Context, plan master.NetworkPlan, success bool, message string, now time.Time) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stored networkPlanRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", plan.Task.ID).First(&stored).Error; err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(stored.PlanJSON), &plan); err != nil {
			return err
		}
		state := "failed"
		if success {
			state = "succeeded"
		}
		if !success && plan.RetryOf != "" {
			message += "。此前网络执行结果未确认，预留已保留"
		}
		if err := changed(tx.Model(&taskRow{}).Where("id = ? AND instance_id = ? AND state IN ?", plan.Task.ID, plan.Task.InstanceID, []string{"pending", "unknown"}).Updates(map[string]any{"state": state, "message": message, "updated_at": now}), master.ErrConflict); err != nil {
			return err
		}
		// Rejection of a new request leaves the earlier unobserved request's
		// reservations in place. The same normal entry point can retry again.
		if !success && plan.RetryOf != "" {
			return changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", plan.Task.InstanceID, plan.Task.ID).Update("busy_task", 0), master.ErrConflict)
		}
		for _, change := range plan.Changes {
			var row resourceRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND id = ?", "public-ips", change.ID).First(&row).Error; err != nil {
				return err
			}
			if row.domain()["pendingTask"] != plan.Task.ID {
				return master.ErrConflict
			}
			data := change.Before
			if success {
				data = change.After
			}
			delete(data, "id")
			delete(data, "pendingTask")
			encoded, err := json.Marshal(data)
			if err != nil {
				return err
			}
			if err := changed(tx.Model(&resourceRow{}).Where("id = ? AND data_json = ?", row.ID, row.DataJSON).Update("data_json", string(encoded)), master.ErrConflict); err != nil {
				return err
			}
		}
		if plan.Task.Action == "ip_add" {
			if success {
				if err := changed(tx.Model(&ipClaimRow{}).Where("address = ? AND instance_id = ? AND task_id = ?", plan.AddedAddress, plan.Task.InstanceID, plan.Task.ID).Update("task_id", 0), master.ErrConflict); err != nil {
					return err
				}
			} else if err := tx.Where("address = ? AND instance_id = ? AND task_id = ?", plan.AddedAddress, plan.Task.InstanceID, plan.Task.ID).Delete(&ipClaimRow{}).Error; err != nil {
				return err
			}
		}
		if success && plan.Task.Action == "ip_remove" {
			address, _ := plan.Changes[0].Before["ip"].(string)
			if err := tx.Where("address = ? AND instance_id = ?", address, plan.Task.InstanceID).Delete(&ipClaimRow{}).Error; err != nil {
				return err
			}
		}
		values := map[string]any{"busy_task": 0}
		if success {
			network, err := json.Marshal(plan.Network)
			if err != nil {
				return err
			}
			values["network_json"] = string(network)
		}
		if err := changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", plan.Task.InstanceID, plan.Task.ID).Updates(values), master.ErrConflict); err != nil {
			return err
		}
		return tx.Delete(&stored).Error
	}))
}
