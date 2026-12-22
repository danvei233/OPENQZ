package store

import (
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const updateSettingsKey = "system-update-v1"

// Encrypt the complete settings document: it contains per-admin TOTP seeds.
func (s *Store) LoadUpdateSettings() ([]byte, error) {
	var row settingRow
	e := s.db.First(&row, &settingRow{Key: updateSettingsKey}).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	raw, e := s.decrypt(updateSettingsKey, row.ValueJSON)
	return []byte(raw), e
}

func (s *Store) SaveUpdateSettings(b []byte) error {
	value, e := s.encrypt(updateSettingsKey, string(b))
	if e != nil {
		return e
	}
	row := settingRow{Key: updateSettingsKey, ValueJSON: value}
	return s.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value_json"})}).Create(&row).Error
}
