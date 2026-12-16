package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

func (s *Store) SiteSettings(ctx context.Context) (master.SiteSettings, error) {
	var row settingRow
	err := s.db.WithContext(ctx).First(&row, &settingRow{Key: "site"}).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return master.DefaultSiteSettings(), nil
	}
	if err != nil {
		return master.SiteSettings{}, err
	}
	var settings master.SiteSettings
	if err := json.Unmarshal([]byte(row.ValueJSON), &settings); err != nil {
		return master.SiteSettings{}, fmt.Errorf("decode site settings: %w", err)
	}
	return settings, nil
}

func (s *Store) SaveSiteSettings(ctx context.Context, settings master.SiteSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	row := settingRow{Key: "site", ValueJSON: string(data)}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_json"}),
	}).Create(&row).Error
}
