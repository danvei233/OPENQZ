package store

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

type networkRuleReapplyRow struct {
	ID       string `gorm:"primaryKey;type:bigint"`
	PlanJSON string `gorm:"type:text;not null"`
}

func (networkRuleReapplyRow) TableName() string { return "openqz_network_rule_reapply" }

func (s *Store) NetworkRuleReapplyPlan(ctx context.Context, id string) (master.NetworkRuleReapplyPlan, error) {
	var row networkRuleReapplyRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		return master.NetworkRuleReapplyPlan{}, translate(err)
	}
	var plan master.NetworkRuleReapplyPlan
	err := json.Unmarshal([]byte(row.PlanJSON), &plan)
	return plan, err
}

func (s *Store) BeginNetworkRuleReapply(ctx context.Context, instance master.Instance, plan master.NetworkRuleReapplyPlan) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := changed(tx.Model(&instanceRow{}).Where("id = ? AND node_id = ? AND busy_task = 0 AND state = ? AND COALESCE(expiry_status,'') = ''", instance.ID, plan.Target.NodeID, instance.State).Update("busy_task", plan.Task.ID), master.ErrConflict); err != nil {
			return err
		}
		var current instanceRow
		if err := tx.Where("id = ?", instance.ID).First(&current).Error; err != nil {
			return err
		}
		if !reflect.DeepEqual(decode(current.NetworkJSON), instance.Network) {
			return master.ErrConflict
		}
		if plan.TargetRule.Kind == "port" {
			if err := checkPortPool(tx, plan.Target); err != nil {
				return err
			}
		}
		for _, key := range locationNetworkRuleClaims(plan.Target, instance.ID, plan.TargetRule) {
			var existing networkRuleClaimRow
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("claim_key = ?", key).First(&existing).Error
			if err == nil && existing.RuleID != plan.Source.ID {
				return master.ErrConflict
			}
			if err != nil && err != gorm.ErrRecordNotFound {
				return err
			}
			if err == gorm.ErrRecordNotFound {
				if err := tx.Create(&networkRuleClaimRow{ClaimKey: key, RuleID: plan.Source.ID}).Error; err != nil {
					return err
				}
			}
		}
		previousTaskID := "0"
		if plan.Source.TaskID != "" {
			var previous taskRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND instance_id = ? AND state = ? AND action IN ?", plan.Source.TaskID, instance.ID, "failed", []string{"rule_add", "rule_remove", "rule_reapply"}).First(&previous).Error; err != nil {
				return translate(err)
			}
			previousTaskID = previous.ID
		}
		if err := changed(tx.Model(&networkRuleRow{}).Where("id = ? AND instance_id = ? AND state = ? AND task_id = ?", plan.Source.ID, instance.ID, plan.Source.State, previousTaskID).Updates(map[string]any{"state": "reapplying", "task_id": plan.Task.ID, "previous_state": plan.Source.State, "message": ""}), master.ErrConflict); err != nil {
			return err
		}
		data, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		if err := tx.Create(&networkRuleReapplyRow{ID: plan.Task.ID, PlanJSON: string(data)}).Error; err != nil {
			return err
		}
		task := plan.Task
		return tx.Create(&taskRow{ID: task.ID, InstanceID: task.InstanceID, Action: task.Action, State: task.State, PreviousState: task.PreviousState, CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt}).Error
	}))
}

func (s *Store) AdvanceNetworkRuleReapply(ctx context.Context, taskID string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row networkRuleReapplyRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", taskID).First(&row).Error; err != nil {
			return err
		}
		var plan master.NetworkRuleReapplyPlan
		if err := json.Unmarshal([]byte(row.PlanJSON), &plan); err != nil {
			return err
		}
		if plan.Phase != "remove" {
			return master.ErrConflict
		}
		plan.Phase = "add"
		data, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		if err := tx.Model(&row).Update("plan_json", string(data)).Error; err != nil {
			return err
		}
		if err := changed(tx.Model(&taskRow{}).Where("id = ? AND state IN ?", taskID, []string{"pending", "unknown"}).Updates(map[string]any{"state": "pending", "message": "原规则已移除，正在下发目标规则"}), master.ErrConflict); err != nil {
			return err
		}
		// A confirmed source removal releases its endpoint while retaining the
		// destination reservation acquired before any node operation.
		keys := locationNetworkRuleClaims(plan.Target, plan.Task.InstanceID, plan.TargetRule)
		if err := tx.Where("rule_id = ? AND claim_key NOT IN ?", plan.Source.ID, keys).Delete(&networkRuleClaimRow{}).Error; err != nil {
			return err
		}
		return changed(tx.Model(&networkRuleRow{}).Where("id = ? AND task_id = ?", plan.Source.ID, taskID).Update("claim_key", keys[0]), master.ErrConflict)
	}))
}

func (s *Store) FinishNetworkRuleReapply(ctx context.Context, task master.Task, success bool, message string, now time.Time) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stored networkRuleReapplyRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", task.ID).First(&stored).Error; err != nil {
			return err
		}
		var plan master.NetworkRuleReapplyPlan
		if err := json.Unmarshal([]byte(stored.PlanJSON), &plan); err != nil {
			return err
		}
		taskState := "failed"
		if success {
			taskState = "succeeded"
		}
		if err := changed(tx.Model(&taskRow{}).Where("id = ? AND state IN ?", task.ID, []string{"pending", "unknown"}).Updates(map[string]any{"state": taskState, "message": message, "updated_at": now}), master.ErrConflict); err != nil {
			return err
		}
		values := map[string]any{"state": "reapply_failed", "task_id": 0, "previous_state": "", "message": message}
		if success || plan.Phase == "add" {
			state := "inactive"
			if success {
				state = "ready"
			}
			data, err := json.Marshal(plan.TargetRule)
			if err != nil {
				return err
			}
			location, err := json.Marshal(plan.Target)
			if err != nil {
				return err
			}
			keys := locationNetworkRuleClaims(plan.Target, task.InstanceID, plan.TargetRule)
			values["state"], values["rule_json"], values["node_id"], values["location_json"], values["claim_key"] = state, string(data), plan.Target.NodeID, string(location), keys[0]
			if err := tx.Where("rule_id = ? AND claim_key NOT IN ?", plan.Source.ID, keys).Delete(&networkRuleClaimRow{}).Error; err != nil {
				return err
			}
		} else {
			keys := locationNetworkRuleClaims(plan.SourceLocation, task.InstanceID, plan.Source.Rule)
			if err := tx.Where("rule_id = ? AND claim_key NOT IN ?", plan.Source.ID, keys).Delete(&networkRuleClaimRow{}).Error; err != nil {
				return err
			}
		}
		if err := changed(tx.Model(&networkRuleRow{}).Where("id = ? AND task_id = ?", plan.Source.ID, task.ID).Updates(values), master.ErrConflict); err != nil {
			return err
		}
		return changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", task.InstanceID, task.ID).Update("busy_task", 0), master.ErrConflict)
	}))
}

func (s *Store) RecordNetworkRuleReapplyError(ctx context.Context, instanceID, ruleID, message string) error {
	return changed(s.db.WithContext(ctx).Model(&networkRuleRow{}).Where("id = ? AND instance_id = ? AND task_id = 0", ruleID, instanceID).Update("message", message), master.ErrConflict)
}

func migrateNetworkRuleLocations(tx *gorm.DB, task master.Task, instance instanceRow) error {
	var source, target nodeRow
	if err := tx.Where("id = ?", task.SourceNodeID).First(&source).Error; err != nil {
		return err
	}
	if err := tx.Where("id = ?", task.TargetNodeID).First(&target).Error; err != nil {
		return err
	}
	var rows []networkRuleRow
	if err := tx.Where("instance_id = ?", instance.ID).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		// Legacy rules awaiting verification must retain their observed
		// location and remain ineligible for automatic node operations.
		if row.State == "unverified" {
			continue
		}
		node := master.Node{ID: source.ID, Type: source.Type, URL: source.URL, Options: decode(source.OptionsJSON)}
		if row.Kind == "firewall" {
			node = master.Node{ID: target.ID, Type: target.Type, URL: target.URL, Options: decode(target.OptionsJSON)}
		}
		location := row.LocationJSON
		nodeID := row.NodeID
		if location == "" || row.Kind == "firewall" {
			data, err := json.Marshal(master.NetworkRuleLocation(node))
			if err != nil {
				return err
			}
			location, nodeID = string(data), node.ID
		}
		state := "needs_reapply"
		if row.State == "inactive" {
			state = "inactive"
		}
		if err := tx.Model(&row).Updates(map[string]any{"state": state, "node_id": nodeID, "location_json": location, "message": "实例迁移完成，网络规则等待重新下发"}).Error; err != nil {
			return err
		}
	}
	return nil
}
