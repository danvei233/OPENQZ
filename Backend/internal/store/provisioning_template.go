package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"gorm.io/gorm"
)

const provisioningTemplateSeed = "default_provisioning_template_v1"

// EnsureProvisioningTemplate seeds the editable template once per database.
func (s *Store) EnsureProvisioningTemplate(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	var marker settingRow
	err := db.Take(&marker, &settingRow{Key: provisioningTemplateSeed}).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		err := tx.Take(&marker, &settingRow{Key: provisioningTemplateSeed}).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		data := map[string]any{
			"name": "默认开通模板", "cpu": 4, "memoryGB": 4, "dataDiskGB": 30, "bandwidth": 10,
			"cpuLimit": 80, "isNat": true, "provisioningDefault": true, "price": 0,
		}
		for suffix := 2; ; suffix++ {
			var count int64
			if err := tx.Model(&resourceRow{}).Where("kind = ? AND identity = ?", "products", resourceIdentity("products", data)).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				break
			}
			data["name"] = "默认开通模板 " + strconv.Itoa(suffix)
		}
		payload, err := json.Marshal(data)
		if err != nil {
			return err
		}
		id, err := reserveBusinessIDs(tx, 1)
		if err != nil {
			return err
		}
		if err := tx.Create(&resourceRow{
			ID: strconv.FormatInt(id, 10), Kind: "products", Identity: resourceIdentity("products", data), DataJSON: string(payload),
		}).Error; err != nil {
			return err
		}
		return tx.Create(&settingRow{Key: provisioningTemplateSeed, ValueJSON: "true"}).Error
	})
}
