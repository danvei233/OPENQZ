package hostcontrol

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type updateRow struct {
	ID   uint   `gorm:"primaryKey"`
	Data []byte `gorm:"not null"`
}

func (updateRow) TableName() string { return "controller_update_settings" }

type UpdateSettings struct {
	db   *gorm.DB
	seal cipher.AEAD
}

// The runtime DB belongs to one binding. Keep the authenticator seed and
// replay counter encrypted together, using a separate key for this purpose.
func (id Identity) UpdateSettings(db *gorm.DB) (*UpdateSettings, error) {
	key, err := hkdf.Key(sha256.New, id.key.Seed(), nil, "openqz/controller/update-settings/v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, err
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&updateRow{}); err != nil {
		return nil, err
	}
	return &UpdateSettings{db: db, seal: seal}, nil
}

func (s *UpdateSettings) LoadUpdateSettings() ([]byte, error) {
	var row updateRow
	err := s.db.First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.seal.Open(nil, nil, row.Data, nil)
}

func (s *UpdateSettings) SaveUpdateSettings(data []byte) error {
	row := updateRow{ID: 1, Data: s.seal.Seal(nil, nil, data, nil)}
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}
