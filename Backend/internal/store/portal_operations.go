package store

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

func (s *Store) FinishPortalOperation(ctx context.Context, task master.Task, result, message, value string, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current taskRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", task.ID).First(&current).Error; err != nil {
			return translate(err)
		}
		if current.State != "pending" {
			if current.State == result {
				return nil
			}
			return master.ErrConflict
		}
		transaction := &Store{db: tx, seal: s.seal}
		if err := transaction.Finish(ctx, task, result, task.PreviousState, message, now); err != nil {
			return err
		}
		if result == "succeeded" && (task.Action == "iso-mount" || task.Action == "boot-order") {
			return transaction.SetBootSetting(ctx, task.InstanceID, task.Action, value)
		}
		if result == "succeeded" && task.Action == "password" {
			return changed(tx.Model(&instanceRow{}).Where("id = ?", task.InstanceID).Update("system_password", value), master.ErrConflict)
		}
		return nil
	})
}

func (s *Store) SetPanelPasswordWithTask(ctx context.Context, instance master.Instance, task master.Task, principal master.Principal, hash, password string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&instanceRow{}).Where("id = ? AND state = ? AND panel_hash = ?", instance.ID, instance.State, instance.PanelHash)
		if principal.Kind == "customer" {
			query = query.Where("customer_id = ?", principal.ID)
		}
		if err := changed(query.Updates(map[string]any{"panel_hash": hash, "panel_password": password}), master.ErrConflict); err != nil {
			return err
		}
		if err := tx.Where("kind = ? AND subject = ?", "instance", instance.ID).Delete(&sessionRow{}).Error; err != nil {
			return err
		}
		return tx.Create(&taskRow{
			ID: task.ID, InstanceID: instance.ID, Action: task.Action, State: "succeeded",
			SourceNodeID: task.SourceNodeID, PreviousState: task.PreviousState,
			CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt,
		}).Error
	})
}

func (s *Store) InstanceCredentials(ctx context.Context, id string) (master.InstanceCredentials, error) {
	var row instanceRow
	if err := s.db.WithContext(ctx).Select("panel_password", "system_password").Where("id = ?", id).Take(&row).Error; err != nil {
		return master.InstanceCredentials{}, translate(err)
	}
	return master.InstanceCredentials{PanelPassword: row.PanelPassword, SystemPassword: row.SystemPassword}, nil
}

func (s *Store) DiagnosticTaskPassword(ctx context.Context, task master.Task) (string, error) {
	var row taskRow
	if err := s.db.WithContext(ctx).Select("pending_system_secret").Where("id = ?", task.ID).Take(&row).Error; err != nil {
		return "", translate(err)
	}
	if row.PendingSystemSecret == "" {
		return "", nil
	}
	return s.decrypt("task-system/"+task.ID+"/"+task.InstanceID, row.PendingSystemSecret)
}
