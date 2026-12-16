package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

const numericIdentityVersion = "numeric_identity_v1"

type identityCounterRow struct {
	Key  string `gorm:"primaryKey;size:40;column:name"`
	Next int64  `gorm:"not null;column:next_id"`
}

func (identityCounterRow) TableName() string { return "openqz_identity_counters" }

// A legacy alias is scoped to its entity type. It never allocates a second
// business record. Named allocations make system NAT retries idempotent.
type identityAliasRow struct {
	Kind   string `gorm:"primaryKey;size:40"`
	Legacy string `gorm:"primaryKey;size:191"`
	ID     int64  `gorm:"not null;index"`
}

func (identityAliasRow) TableName() string { return "openqz_identity_aliases" }

func publicID(id string) string {
	if id == "0" {
		return ""
	}
	return id
}

func dbID(id string) string {
	if id == "" {
		return "0"
	}
	return id
}

func (s *Store) AllocateID(ctx context.Context) (string, error) {
	ids, err := s.AllocateIDs(ctx, 1)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func reserveBusinessIDs(tx *gorm.DB, count int) (int64, error) {
	if count <= 0 || count > 4096 {
		return 0, master.ErrInvalid
	}
	result := tx.Model(&identityCounterRow{}).Where("name = ? AND next_id <= ?", "business", master.MaxBusinessID-int64(count)+1).
		UpdateColumn("next_id", gorm.Expr("next_id + ?", count))
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, fmt.Errorf("business identifier sequence exhausted")
	}
	var row identityCounterRow
	if err := tx.Where("name = ?", "business").Take(&row).Error; err != nil {
		return 0, err
	}
	return row.Next - int64(count), nil
}

func (s *Store) AllocateIDs(ctx context.Context, count int) ([]string, error) {
	var start int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		start, err = reserveBusinessIDs(tx, count)
		return err
	})
	if err != nil {
		return nil, err
	}
	ids := make([]string, count)
	for i := range ids {
		ids[i] = strconv.FormatInt(start+int64(i), 10)
	}
	return ids, nil
}

func (s *Store) NamedBusinessID(ctx context.Context, kind, key string) (string, error) {
	var id string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Taking the write lock before the lookup also serializes concurrent
		// requests on SQLite without relying on SELECT FOR UPDATE.
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		var row identityAliasRow
		err := tx.Where("kind = ? AND legacy = ?", kind, key).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			value, err := reserveBusinessIDs(tx, 1)
			if err != nil {
				return err
			}
			row = identityAliasRow{Kind: kind, Legacy: key, ID: value}
			err = tx.Create(&row).Error
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		id = strconv.FormatInt(row.ID, 10)
		return nil
	})
	return id, err
}

func lockBusinessCounter(tx *gorm.DB) error {
	return tx.Model(&identityCounterRow{}).Where("name = ?", "business").
		UpdateColumn("next_id", gorm.Expr("next_id")).Error
}

func (s *Store) ResolveID(ctx context.Context, kind, id string) (string, error) {
	if id == "" || master.ValidBusinessID(id) {
		return id, nil
	}
	return resolveOrOriginal(s.db.WithContext(ctx), kind, id)
}

// Offline utilities also read archived copies whose schema predates the alias
// table. Looking up the original value there preserves the read-only path.
func resolveOrOriginal(db *gorm.DB, kind, id string) (string, error) {
	if id == "" || master.ValidBusinessID(id) {
		return id, nil
	}
	value, err := resolveIdentityAlias(db, kind, id)
	if errors.Is(err, master.ErrNotFound) || err != nil && !db.Migrator().HasTable(&identityAliasRow{}) {
		return id, nil
	}
	return value, err
}

func resolveIdentityAlias(db *gorm.DB, kind, legacy string) (string, error) {
	if len(legacy) > 191 {
		return "", master.ErrNotFound
	}
	var row identityAliasRow
	err := db.Where("kind = ? AND legacy = ?", kind, legacy).Take(&row).Error
	if err != nil {
		return "", translate(err)
	}
	return strconv.FormatInt(row.ID, 10), nil
}

func (s *Store) AdminUsername(ctx context.Context, id string, onlyArchived bool) (string, error) {
	query := s.db.WithContext(ctx)
	if onlyArchived {
		query = archived(query)
	}
	if strings.TrimSpace(id) == "" {
		return "", master.ErrNotFound
	}
	var row adminRow
	if master.ValidBusinessID(id) {
		err := query.Session(&gorm.Session{}).Select("username").Where("id = ?", id).Take(&row).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return row.Username, translate(err)
		}
	}
	err := query.Select("username").Where("username = ?", id).Take(&row).Error
	return row.Username, translate(err)
}

func initIdentityStorage(db *gorm.DB) error {
	if err := db.AutoMigrate(&identityCounterRow{}, &identityAliasRow{}); err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&identityCounterRow{Key: "business", Next: 1}).Error
}
