package store

import (
	"context"

	"openqz/internal/master"
)

func (s *Store) SetBootSetting(ctx context.Context, id, action, value string) error {
	column := "mounted_iso"
	if action == "boot-order" {
		column = "boot_mode"
	}
	result := s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ?", id).Update(column, value)
	if result.Error != nil {
		return translate(result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return translate(err)
		}
		if count == 0 {
			return master.ErrNotFound
		}
	}
	return nil
}
