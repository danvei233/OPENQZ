package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

func stringList(raw string) []string {
	var result []string
	if json.Unmarshal([]byte(raw), &result) != nil || result == nil {
		return []string{}
	}
	return result
}
func listJSON(values []string) string {
	if values == nil {
		values = []string{}
	}
	data, _ := json.Marshal(values)
	return string(data)
}
func (r adminRow) domain() master.Admin {
	admin := master.Admin{ID: r.ID, Username: r.Username, DisplayName: r.DisplayName, PasswordHash: r.PasswordHash, Disabled: r.Disabled, Super: r.Super, RoleIDs: stringList(r.RoleIDsJSON), Permissions: stringList(r.PermissionsJSON), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if r.ArchivedAt.Valid {
		admin.ArchivedAt = &r.ArchivedAt.Time
	}
	return admin
}
func (r roleRow) domain() master.Role {
	role := master.Role{ID: r.ID, Name: r.Name, Description: r.Description, Permissions: stringList(r.PermissionsJSON), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if r.ArchivedAt.Valid {
		role.ArchivedAt = &r.ArchivedAt.Time
	}
	return role
}
func (s *Store) Admin(ctx context.Context, username string) (master.Admin, error) {
	var row adminRow
	err := s.db.WithContext(ctx).Where("username = ?", username).First(&row).Error
	return row.domain(), translate(err)
}
func (s *Store) Admins(ctx context.Context) ([]master.Admin, error) {
	var rows []adminRow
	err := s.db.WithContext(ctx).Order("username").Find(&rows).Error
	out := make([]master.Admin, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.domain())
	}
	return out, translate(err)
}
func (s *Store) ChangeAdminPassword(ctx context.Context, username, oldHash, newHash string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&adminRow{}).Where("username = ? AND password_hash = ? AND disabled = ?", username, oldHash, false).Update("password_hash", newHash)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return master.ErrConflict
		}
		return tx.Where("kind = ? AND subject = ?", "admin", username).Delete(&sessionRow{}).Error
	}))
}
func (s *Store) SaveAdmin(ctx context.Context, admin master.Admin, create bool) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if create {
			id, err := reserveBusinessIDs(tx, 1)
			if err != nil {
				return err
			}
			row := adminRow{ID: strconv.FormatInt(id, 10), Username: admin.Username, DisplayName: admin.DisplayName, PasswordHash: admin.PasswordHash, Disabled: admin.Disabled, Super: admin.Super, RoleIDsJSON: listJSON(admin.RoleIDs), PermissionsJSON: listJSON(admin.Permissions)}
			return tx.Create(&row).Error
		}
		var old adminRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("username = ?", admin.Username).First(&old).Error; err != nil {
			return err
		}
		if old.Super && !old.Disabled && (!admin.Super || admin.Disabled) {
			var count int64
			if err := tx.Model(&adminRow{}).Where("super = ? AND disabled = ?", true, false).Count(&count).Error; err != nil {
				return err
			}
			if count <= 1 {
				return master.ErrConflict
			}
		}
		values := map[string]any{"display_name": admin.DisplayName, "disabled": admin.Disabled, "super": admin.Super, "role_ids_json": listJSON(admin.RoleIDs), "permissions_json": listJSON(admin.Permissions)}
		if admin.PasswordHash != "" {
			values["password_hash"] = admin.PasswordHash
		}
		if err := tx.Model(&adminRow{}).Where("username = ?", admin.Username).Updates(values).Error; err != nil {
			return err
		}
		if admin.Disabled || admin.PasswordHash != "" {
			return tx.Where("kind = ? AND subject = ?", "admin", admin.Username).Delete(&sessionRow{}).Error
		}
		return nil
	}))
}
func (s *Store) DeleteAdmin(ctx context.Context, username string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row adminRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("username = ?", username).First(&row).Error; err != nil {
			return err
		}
		if row.Super && !row.Disabled {
			var count int64
			if err := tx.Model(&adminRow{}).Where("super = ? AND disabled = ?", true, false).Count(&count).Error; err != nil {
				return err
			}
			if count <= 1 {
				return master.ErrConflict
			}
		}
		if err := tx.Where("kind = ? AND subject = ?", "admin", username).Delete(&sessionRow{}).Error; err != nil {
			return err
		}
		return tx.Delete(&row).Error
	}))
}
func (s *Store) Role(ctx context.Context, id string) (master.Role, error) {
	id, err := s.ResolveID(ctx, "role", id)
	if err != nil {
		return master.Role{}, err
	}
	var row roleRow
	err = s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	return row.domain(), translate(err)
}
func (s *Store) Roles(ctx context.Context) ([]master.Role, error) {
	var rows []roleRow
	err := s.db.WithContext(ctx).Order("name").Find(&rows).Error
	out := make([]master.Role, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.domain())
	}
	return out, translate(err)
}
func (s *Store) SaveRole(ctx context.Context, role master.Role, create bool) error {
	row := roleRow{ID: role.ID, Name: role.Name, Description: role.Description, PermissionsJSON: listJSON(role.Permissions)}
	if create {
		return translate(s.db.WithContext(ctx).Create(&row).Error)
	}
	r := s.db.WithContext(ctx).Model(&roleRow{}).Where("id = ?", role.ID).Updates(map[string]any{"name": role.Name, "description": role.Description, "permissions_json": listJSON(role.Permissions)})
	return changed(r, master.ErrNotFound)
}
func (s *Store) DeleteRole(ctx context.Context, id string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role roleRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&role).Error; err != nil {
			return err
		}
		if err := checkRoleReferences(tx, id); err != nil {
			return err
		}
		return tx.Delete(&role).Error
	}))
}

// Different controllers can share a public IP, but not a management endpoint.
// Don't resolve hostnames here: DNS changes must not move resource identities.
func legacyEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	} else if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	return net.JoinHostPort(host, port)
}

func reserveNodeEndpoint(tx *gorm.DB, node master.Node) error {
	endpoint := legacyEndpoint(node.URL)
	if endpoint == "" {
		return nil
	}
	if err := lockBusinessCounter(tx); err != nil {
		return err
	}
	var others []nodeRow
	if err := tx.Select("id", "url").Where("id <> ?", node.ID).Find(&others).Error; err != nil {
		return err
	}
	for _, other := range others {
		if legacyEndpoint(other.URL) == endpoint {
			return fmt.Errorf("%w: 此轻舟管理地址已由资源节点 #%s 使用，请勿重复添加", master.ErrConflict, other.ID)
		}
	}
	return nil
}

func (s *Store) UpdateNode(ctx context.Context, node master.Node) error {
	options, err := mapJSON(node.Options)
	if err != nil {
		return err
	}
	values := map[string]any{"name": node.Name, "type": node.Type, "url": node.URL, "options_json": options}
	if node.APIKey != "" {
		secret, err := s.encrypt(node.ID, node.APIKey)
		if err != nil {
			return err
		}
		values["secret"] = secret
	}
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := reserveNodeEndpoint(tx, node); err != nil {
			return err
		}
		var previous nodeRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "options_json").First(&previous, "id = ?", node.ID).Error; err != nil {
			return err
		}
		before, _ := decode(previous.OptionsJSON)["port_pool"].(string)
		after, _ := node.Options["port_pool"].(string)
		if before != after {
			if err := movePortPool(tx, node.ID, after); err != nil {
				return err
			}
		}
		return changed(tx.Model(&nodeRow{}).Where("id = ?", node.ID).Updates(values), master.ErrNotFound)
	}))
}
func (s *Store) DeleteNode(ctx context.Context, id string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&instanceRow{}).Where("node_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return master.ErrConflict
		}
		if err := tx.Model(&networkRuleRow{}).Where("node_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return master.ErrConflict
		}
		if err := tx.Model(&recoveryPointRow{}).Where("source_node_id = ? AND kind = ? AND state <> ?", id, "backup", "failed").Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("%w: 此节点仍保存实例备份，请先清理备份", master.ErrConflict)
		}
		if err := tx.Model(&taskRow{}).Where("target_node_id = ? AND action = ? AND state IN ?", id, "migrate", []string{"pending", "unknown"}).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return master.ErrConflict
		}
		return changed(tx.Where("id = ?", id).Delete(&nodeRow{}), master.ErrNotFound)
	}))
}
func (s *Store) UpdateCustomer(ctx context.Context, customer master.Customer) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		values := map[string]any{"username": customer.Username, "display_name": customer.DisplayName, "disabled": customer.Disabled, "disable_instance_login": customer.DisableInstanceLogin}
		if customer.PasswordHash != "" {
			values["password_hash"] = customer.PasswordHash
		}
		if err := changed(tx.Model(&customerRow{}).Where("id = ?", customer.ID).Updates(values), master.ErrNotFound); err != nil {
			return err
		}
		if customer.Disabled || customer.PasswordHash != "" {
			return tx.Where("kind = ? AND subject = ?", "customer", customer.ID).Delete(&sessionRow{}).Error
		}
		return nil
	}))
}
func (s *Store) DeleteCustomer(ctx context.Context, id string) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&instanceRow{}).Where("customer_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return master.ErrConflict
		}
		if err := changed(tx.Where("id = ?", id).Delete(&customerRow{}), master.ErrNotFound); err != nil {
			return err
		}
		return tx.Where("kind = ? AND subject = ?", "customer", id).Delete(&sessionRow{}).Error
	}))
}
