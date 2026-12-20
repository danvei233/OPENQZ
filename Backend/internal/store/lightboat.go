package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"openqz/internal/hostcontrol"
	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

// A disabled host channel must not turn a bound line back into a legacy line.
func (s *Store) BillingHosts(ctx context.Context) ([]hostcontrol.Host, error) {
	if !s.db.Migrator().HasTable(&managedHost{}) {
		return nil, nil
	}
	return (&HostControl{db: s.db}).Hosts(ctx)
}

func (s *Store) BillingLoads(ctx context.Context) (map[string]int64, map[int64]int64, error) {
	// Count pending creates and existing legacy guests on a dual-control node.
	var rows []struct {
		NodeID           string
		ControllerHostID int64
		Total            int64
	}
	err := s.db.WithContext(ctx).Model(&instanceRow{}).Select("node_id, controller_host_id, COUNT(*) AS total").Group("node_id, controller_host_id").Scan(&rows).Error
	legacy, managed := map[string]int64{}, map[int64]int64{}
	for _, r := range rows {
		if r.ControllerHostID > 0 {
			managed[r.ControllerHostID] += r.Total
		} else {
			legacy[r.NodeID] += r.Total
		}
	}
	return legacy, managed, err
}

// Prefer the earliest published ID when Hyper-V and PVE copies converge.
// Keep both older keys resolvable for cached reset_os requests.
func (s *Store) BillingTemplateID(ctx context.Context, key string, former []string) (string, error) {
	const kind = "lightboat-template"
	var row identityAliasRow
	db := s.db.WithContext(ctx)
	err := db.Where("kind = ? AND legacy = ?", kind, key).Take(&row).Error
	if err == nil {
		return strconv.FormatInt(row.ID, 10), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	// Pin the logical key even when adopting a previous physical filename.
	// After a rename, that filename (including its original case) may be gone.
	var id int64
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		var aliases []identityAliasRow
		if err := tx.Where("kind = ? AND legacy IN ?", kind, append(former, key)).Order("id").Find(&aliases).Error; err != nil {
			return err
		}
		for _, a := range aliases {
			if a.Legacy == key {
				id = a.ID
				return nil
			}
		}
		if len(aliases) > 0 {
			id = aliases[0].ID
		} else {
			value, err := reserveBusinessIDs(tx, 1)
			if err != nil {
				return err
			}
			id = value
		}
		return tx.Create(&identityAliasRow{Kind: kind, Legacy: key, ID: id}).Error
	})
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}

func (s *Store) BillingTemplateKey(ctx context.Context, id string) (string, error) {
	var r identityAliasRow
	err := s.db.WithContext(ctx).Where("kind = ? AND id = ?", "lightboat-template", id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return r.Legacy, err
}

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
