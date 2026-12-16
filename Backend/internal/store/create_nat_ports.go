package store

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

func (s *Store) CompleteNATPortInitialization(ctx context.Context, instanceID, nodeID string, ruleIDs []string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var instance instanceRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND node_id = ?", instanceID, nodeID).First(&instance).Error; err != nil {
			return err
		}
		network := decode(instance.NetworkJSON)
		if network["_qz_initialize_nat_ports"] != true {
			return nil
		}
		var count int64
		if err := tx.Model(&networkRuleRow{}).Where("instance_id = ? AND node_id = ? AND id IN ? AND state = ?", instanceID, nodeID, ruleIDs, "ready").Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(ruleIDs)) {
			return master.ErrConflict
		}
		delete(network, "_qz_initialize_nat_ports")
		encoded, err := mapJSON(network)
		if err != nil {
			return err
		}
		return changed(tx.Model(&instanceRow{}).Where("id = ? AND network_json = ?", instanceID, instance.NetworkJSON).Update("network_json", encoded), master.ErrConflict)
	}))
}
