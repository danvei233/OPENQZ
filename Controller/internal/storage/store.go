package storage

import (
	"context"
	"path/filepath"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	rt "openqz/controller/internal/runtime"
)

// record persists plugin approvals and settings in the controller's runtime database.
type record struct {
	ID              uint
	Package         string `gorm:"uniqueIndex"`
	Enabled         bool
	Config          string
	Switches        string
	ApprovedArchive string
	Pinned          bool
	LogoDigest      string
}

func (record) TableName() string { return "records" }

type Store struct{ db *gorm.DB }

func Open(path string) (*Store, error) {
	db, err := gorm.Open(sqlite.Open(filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, err
	}
	conn, err := db.DB()
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&record{}); err != nil {
		conn.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) DB() *gorm.DB { return s.db }

func (s *Store) Close() error {
	db, err := s.db.DB()
	if err != nil {
		return err
	}
	return db.Close()
}

func (s *Store) LoadOrCreate(ctx context.Context, defaults rt.Record) (rt.Record, error) {
	var r record
	err := s.db.WithContext(ctx).Where("package = ?", defaults.Package).Attrs(record(defaults)).FirstOrCreate(&r).Error
	return rt.Record(r), err
}

func (s *Store) SetConfig(ctx context.Context, id uint, config string) error {
	return s.db.WithContext(ctx).Model(&record{}).Where("id = ?", id).Update("config", config).Error
}

func (s *Store) SetSwitches(ctx context.Context, id uint, switches string) error {
	return s.db.WithContext(ctx).Model(&record{}).Where("id = ?", id).Update("switches", switches).Error
}

func (s *Store) Transaction(ctx context.Context, fn func(rt.StateTx) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return fn(stateTx{tx}) })
}

type stateTx struct{ db *gorm.DB }

func (tx stateTx) Enable(id uint, approvedArchive string) error {
	return tx.db.Model(&record{}).Where("id = ?", id).Updates(map[string]any{"enabled": true, "approved_archive": approvedArchive}).Error
}

func (tx stateTx) Disable(id uint) error {
	return tx.db.Model(&record{}).Where("id = ?", id).Update("enabled", false).Error
}

func (s *Store) SetPinned(ctx context.Context, id uint, pinned bool) error {
	return s.db.WithContext(ctx).Model(&record{}).Where("id = ?", id).Update("pinned", pinned).Error
}
func (s *Store) SetLogo(ctx context.Context, id uint, digest string) error {
	return s.db.WithContext(ctx).Model(&record{}).Where("id = ?", id).Update("logo_digest", digest).Error
}
