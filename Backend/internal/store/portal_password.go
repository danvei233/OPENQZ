package store

import (
	"context"

	"gorm.io/gorm"
	"openqz/internal/master"
)

func (s *Store) SetPanelPassword(ctx context.Context, id, hash string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := changed(tx.Model(&instanceRow{}).Where("id = ?", id).Update("panel_hash", hash), master.ErrNotFound); err != nil {
			return err
		}
		return tx.Where("kind = ? AND subject = ?", "instance", id).Delete(&sessionRow{}).Error
	})
}
