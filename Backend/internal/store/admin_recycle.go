package store

import (
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"
	"openqz/internal/master"
)

const rbacTransactionKey = "_rbac_transaction"

// Serialize changes to roles, assignments and admin sessions across server
// processes. The write lock also works on SQLite, where FOR UPDATE is ignored.
func (s *Store) WithRBACTransaction(ctx context.Context, change func(master.RBACRepository) error) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&settingRow{}).Where(&settingRow{Key: rbacTransactionKey}).
			UpdateColumn("value_json", gorm.Expr("value_json")).Error; err != nil {
			return err
		}
		return change(&Store{db: tx, seal: s.seal})
	}))
}

func archived(db *gorm.DB) *gorm.DB {
	return db.Unscoped().Where("archived_at IS NOT NULL")
}

func (s *Store) ArchivedAdmin(ctx context.Context, username string) (master.Admin, error) {
	var row adminRow
	err := archived(s.db.WithContext(ctx)).Where("username = ?", username).First(&row).Error
	return row.domain(), translate(err)
}

func (s *Store) ArchivedAdmins(ctx context.Context) ([]master.Admin, error) {
	var rows []adminRow
	err := archived(s.db.WithContext(ctx)).Order("archived_at DESC, username").Find(&rows).Error
	result := make([]master.Admin, 0, len(rows))
	for _, row := range rows {
		result = append(result, row.domain())
	}
	return result, translate(err)
}

func (s *Store) RestoreAdmin(ctx context.Context, username string) error {
	result := archived(s.db.WithContext(ctx)).Model(&adminRow{}).Where("username = ?", username).Update("archived_at", nil)
	return changed(result, master.ErrNotFound)
}

func (s *Store) PurgeAdmin(ctx context.Context, username string) error {
	db := s.db.WithContext(ctx)
	if err := changed(archived(db).Where("username = ?", username).Delete(&adminRow{}), master.ErrNotFound); err != nil {
		return err
	}
	return db.Where("kind = ? AND subject = ?", "admin", username).Delete(&sessionRow{}).Error
}

func (s *Store) ArchivedRole(ctx context.Context, id string) (master.Role, error) {
	id, err := s.ResolveID(ctx, "role", id)
	if err != nil {
		return master.Role{}, err
	}
	var row roleRow
	err = archived(s.db.WithContext(ctx)).Where("id = ?", id).First(&row).Error
	return row.domain(), translate(err)
}

func (s *Store) ArchivedRoles(ctx context.Context) ([]master.Role, error) {
	var rows []roleRow
	err := archived(s.db.WithContext(ctx)).Order("archived_at DESC, name").Find(&rows).Error
	result := make([]master.Role, 0, len(rows))
	for _, row := range rows {
		result = append(result, row.domain())
	}
	return result, translate(err)
}

func (s *Store) RestoreRole(ctx context.Context, id string) error {
	result := archived(s.db.WithContext(ctx)).Model(&roleRow{}).Where("id = ?", id).Update("archived_at", nil)
	return changed(result, master.ErrNotFound)
}

func (s *Store) PurgeRole(ctx context.Context, id string) error {
	db := s.db.WithContext(ctx)
	if err := checkRoleReferences(db.Unscoped(), id); err != nil {
		return err
	}
	return changed(archived(db).Where("id = ?", id).Delete(&roleRow{}), master.ErrNotFound)
}

func checkRoleReferences(db *gorm.DB, id string) error {
	var assignments []string
	if err := db.Model(&adminRow{}).Pluck("role_ids_json", &assignments).Error; err != nil {
		return err
	}
	for _, assignment := range assignments {
		if slices.Contains(stringList(assignment), id) {
			return fmt.Errorf("%w：该权限组仍被管理员引用，请先解除分配或彻底删除相关回收站账号", master.ErrConflict)
		}
	}
	return nil
}
