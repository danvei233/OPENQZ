package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ExpireUnknownOperations ends synchronous requests whose result could not be
// observed. Plans and resource claims remain available for recorded recovery.
func (s *Store) ExpireUnknownOperations(ctx context.Context, now time.Time, limit int) error {
	actions := []string{"password", "sync-time", "guest-grow-root", "iso-mount", "boot-order", "ip_add", "ip_remove", "ip_primary", "rule_add", "rule_remove", "rule_reapply"}
	cutoff := now.Add(-90 * time.Second)
	var tasks []taskRow
	if err := s.db.WithContext(ctx).Where("state = ? AND created_at <= ? AND action IN ?", "unknown", cutoff, actions).Order("created_at, id").Limit(limit).Find(&tasks).Error; err != nil {
		return translate(err)
	}
	var failures []error
	for _, task := range tasks {
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current taskRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", task.ID).First(&current).Error; err != nil {
				return err
			}
			if current.State != "unknown" || current.CreatedAt.After(cutoff) {
				return nil
			}
			message := current.Message
			if message != "" {
				message += "。"
			}
			message += "节点结果未确认，等待超时，操作锁已释放"
			update := tx.Model(&taskRow{}).Where("id = ? AND state = ?", current.ID, "unknown").Updates(map[string]any{"state": "failed", "message": message, "updated_at": now})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected == 0 {
				return nil
			}
			if err := tx.Model(&networkRuleRow{}).Where("instance_id = ? AND task_id = ?", current.InstanceID, current.ID).Updates(map[string]any{"state": "reapply_failed", "message": message}).Error; err != nil {
				return err
			}
			return tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", current.InstanceID, current.ID).Update("busy_task", 0).Error
		})
		if err != nil {
			failures = append(failures, translate(err))
		}
	}
	return errors.Join(failures...)
}
