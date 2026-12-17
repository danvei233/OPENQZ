package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

func (s *Store) SearchBillingInstances(ctx context.Context, tag string, limit, offset int) ([]master.Instance, error) {
	db := s.db.WithContext(ctx)
	if tag != "" {
		// Manual adoption in the billing client falls back to the first row.
		// Only return actual name matches, never a similar machine.
		db = db.Where("LOWER(name) = ?", strings.ToLower(tag))
	}
	var rows []instanceRow
	if err := db.Order("id").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]master.Instance, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.domain())
	}
	return out, nil
}

const lightboatIDsKey = "lightboat_external_ids_v1"
const billingPrefix = "lightboat:"

// Only aliases produced by the importer can claim an old number. Preserve
// missing records as tombstones so a deleted order never targets a new VM.
func lightboatIDs(tx *gorm.DB, source map[string][]string) (map[string]map[string]string, error) {
	out := make(map[string]map[string]string)
	for _, kind := range []string{"instance", "lines", "areas", "images", "products"} {
		var aliases []identityAliasRow
		if err := tx.Where("kind = ?", kind).Find(&aliases).Error; err != nil {
			return nil, err
		}
		byKey := make(map[string]string)
		for _, a := range aliases {
			byKey[a.Legacy] = strconv.FormatInt(a.ID, 10)
		}
		out[kind] = make(map[string]string)
		for _, old := range source[kind] {
			key := legacyqz.ID(kind, old)
			out[kind][old] = byKey[key]
			delete(byKey, key)
		}
		if kind == "instance" && len(byKey) != 0 {
			return nil, fmt.Errorf("原始快照缺少 %d 条已导入的实例编号，请使用首次导入时的快照", len(byKey))
		}
	}
	return out, nil
}

func saveLightboatIDs(tx *gorm.DB, source map[string][]string) error {
	if source == nil {
		return nil
	}
	rows, err := lightboatIDs(tx, source)
	if err != nil {
		return err
	}
	// A single settings TEXT field can overflow on a large MySQL installation.
	var aliases []identityAliasRow
	for kind, mapping := range rows {
		for external, internal := range mapping {
			id, _ := strconv.ParseInt(internal, 10, 64) // zero reserves an archived number
			aliases = append(aliases, identityAliasRow{Kind: billingPrefix + kind, Legacy: external, ID: id})
		}
	}
	if len(aliases) > 0 {
		if err := tx.CreateInBatches(aliases, 200).Error; err != nil {
			return err
		}
	}
	return tx.Create(&settingRow{Key: lightboatIDsKey, ValueJSON: strconv.Itoa(len(aliases))}).Error
}

func (s *Store) LightboatIDs(ctx context.Context) (map[string]map[string]string, error) {
	var row settingRow
	db := s.db.WithContext(ctx)
	err := db.Where(&settingRow{Key: lightboatIDsKey}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var n int64
		if err := db.Model(&settingRow{}).Where(&settingRow{Key: legacyImportMarker}).Count(&n).Error; err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errors.New("请用原始轻舟快照执行 openqz-import -lightboat-ids，补齐旧编号")
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var aliases []identityAliasRow
	if err := db.Where("kind LIKE ?", billingPrefix+"%").Find(&aliases).Error; err != nil {
		return nil, err
	}
	if strconv.Itoa(len(aliases)) != row.ValueJSON {
		return nil, errors.New("旧编号记录数量校验失败，请核对主控数据")
	}
	rows := make(map[string]map[string]string)
	for _, a := range aliases {
		kind := strings.TrimPrefix(a.Kind, billingPrefix)
		if rows[kind] == nil {
			rows[kind] = make(map[string]string)
		}
		rows[kind][a.Legacy] = publicID(strconv.FormatInt(a.ID, 10))
	}
	return rows, nil
}

func RestoreLightboatIDs(ctx context.Context, driver, dsn string, key []byte, source map[string][]string, apply bool) error {
	if len(source) == 0 {
		return errors.New("原始快照缺少轻舟编号")
	}
	db, err := openConnection(driver, dsn, key)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var marker settingRow
		if err := tx.Where(&settingRow{Key: legacyImportMarker}).Take(&marker).Error; err != nil {
			return errors.New("请指定已完成轻舟导入的主控数据库")
		}
		var existing int64
		if err := tx.Model(&settingRow{}).Where(&settingRow{Key: lightboatIDsKey}).Count(&existing).Error; err != nil {
			return err
		}
		if existing != 0 {
			return errors.New("该主控已保存轻舟编号，无需重复补录")
		}
		if !apply {
			_, err := lightboatIDs(tx, source)
			return err
		}
		return saveLightboatIDs(tx, source)
	})
}
