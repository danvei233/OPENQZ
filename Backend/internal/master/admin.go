package master

import (
	"context"
	"fmt"
	"strings"

	"openqz/domain"
)

var ErrPasswordMismatch = domain.ErrPasswordMismatch

// ConfirmAdminPassword verifies step-up authentication without issuing a session.
func (s *Service) ConfirmAdminPassword(ctx context.Context, username, password string) bool {
	admin, err := s.repo.Admin(ctx, username)
	return err == nil && !admin.Disabled && adminPasswordMatches(password, admin.PasswordHash)
}

func (s *Service) ChangeAdminPassword(ctx context.Context, username, oldPassword, newPassword string) error {
	admin, err := s.repo.Admin(ctx, username)
	if err != nil {
		return err
	}
	if !adminPasswordMatches(oldPassword, admin.PasswordHash) {
		return ErrPasswordMismatch
	}
	hash, err := passwordHash(newPassword)
	if err != nil {
		return err
	}
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		return repo.ChangeAdminPassword(ctx, username, admin.PasswordHash, hash)
	})
}

type Permission struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

var Permissions = []Permission{
	{"nodes.read", "查看节点"}, {"nodes.write", "管理节点"},
	{"customers.read", "查看客户"}, {"customers.write", "管理客户"},
	{"instances.read", "查看云主机"}, {"instances.write", "管理云主机"},
	{"tasks.read", "查看任务"}, {"settings.read", "查看设置"}, {"settings.write", "管理设置"},
	{"admins.read", "查看管理员"}, {"admins.write", "管理管理员"},
	{"roles.read", "查看权限组"}, {"roles.write", "管理权限组"},
	{"resources.read", "查看资源目录"}, {"resources.write", "管理资源目录"},
	{"audit-logs.read", "查看操作日志"}, {"audit-logs.write", "清空操作日志"},
}

func validPermissions(permissions []string) bool {
	allowed := map[string]bool{}
	for _, permission := range Permissions {
		allowed[permission.Key] = true
	}
	seen := map[string]bool{}
	for _, p := range permissions {
		if !allowed[p] || seen[p] {
			return false
		}
		seen[p] = true
	}
	return true
}
func (s *Service) Admin(ctx context.Context, username string) (Admin, error) {
	return s.repo.Admin(ctx, username)
}
func (s *Service) Admins(ctx context.Context) ([]Admin, error) { return s.repo.Admins(ctx) }
func (s *Service) Roles(ctx context.Context) ([]Role, error)   { return s.repo.Roles(ctx) }
func (s *Service) EffectivePermissions(ctx context.Context, username string) (map[string]bool, error) {
	return effectivePermissions(ctx, s.repo, username)
}
func effectivePermissions(ctx context.Context, repo RBACRepository, username string) (map[string]bool, error) {
	admin, err := repo.Admin(ctx, username)
	if err != nil {
		return nil, err
	}
	if admin.Disabled {
		return nil, ErrUnauthorized
	}
	result := map[string]bool{}
	if admin.Super {
		for _, p := range Permissions {
			result[p.Key] = true
		}
		return result, nil
	}
	for _, p := range admin.Permissions {
		result[p] = true
	}
	for _, id := range admin.RoleIDs {
		role, err := repo.Role(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, p := range role.Permissions {
			result[p] = true
		}
	}
	return result, nil
}
func (s *Service) Allowed(ctx context.Context, username, permission string) (bool, error) {
	values, err := s.EffectivePermissions(ctx, username)
	return values[permission], err
}
func requireRBACPermission(ctx context.Context, repo RBACRepository, actor, permission string) (map[string]bool, error) {
	effective, err := effectivePermissions(ctx, repo, actor)
	if err != nil {
		return nil, err
	}
	if !effective[permission] {
		return nil, ErrForbidden
	}
	return effective, nil
}
func grantable(effective map[string]bool, values []string) error {
	for _, value := range values {
		if !effective[value] {
			return ErrForbidden
		}
	}
	return nil
}
func (s *Service) SaveAdmin(ctx context.Context, actor string, admin Admin, password string, create bool) (Admin, error) {
	admin.Username = strings.ToLower(strings.TrimSpace(admin.Username))
	admin.DisplayName = strings.TrimSpace(admin.DisplayName)
	if !validName.MatchString(admin.Username) || admin.DisplayName == "" || len(admin.DisplayName) > 160 || !validPermissions(admin.Permissions) {
		return Admin{}, ErrInvalid
	}
	if create || password != "" {
		hash, err := passwordHash(password)
		if err != nil {
			return Admin{}, err
		}
		admin.PasswordHash = hash
	}
	var saved Admin
	err := s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		if err := saveAdmin(ctx, repo, actor, admin, create); err != nil {
			return err
		}
		var err error
		saved, err = repo.Admin(ctx, admin.Username)
		return err
	})
	return saved, err
}
func saveAdmin(ctx context.Context, repo RBACRepository, actor string, admin Admin, create bool) error {
	current, err := repo.Admin(ctx, actor)
	if err != nil {
		return err
	}
	effective, err := requireRBACPermission(ctx, repo, actor, "admins.write")
	if err != nil {
		return err
	}
	if !current.Super {
		if admin.Super {
			return ErrForbidden
		}
		if !create {
			old, err := repo.Admin(ctx, admin.Username)
			if err != nil {
				return err
			}
			if old.Super {
				return ErrForbidden
			}
		}
	}
	if err := grantable(effective, admin.Permissions); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range admin.RoleIDs {
		if seen[id] {
			return ErrInvalid
		}
		seen[id] = true
		role, err := repo.Role(ctx, id)
		if err != nil {
			return err
		}
		if err := grantable(effective, role.Permissions); err != nil {
			return err
		}
	}
	return repo.SaveAdmin(ctx, admin, create)
}
func (s *Service) DeleteAdmin(ctx context.Context, actor, username string) error {
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		if _, err := requireRBACPermission(ctx, repo, actor, "admins.write"); err != nil {
			return err
		}
		me, err := repo.Admin(ctx, actor)
		if err != nil {
			return err
		}
		target, err := repo.Admin(ctx, username)
		if err != nil {
			return err
		}
		if target.Username == me.Username {
			return ErrConflict
		}
		if target.Super && !me.Super {
			return ErrForbidden
		}
		return repo.DeleteAdmin(ctx, target.Username)
	})
}
func (s *Service) SaveRole(ctx context.Context, actor string, role Role, create bool) (Role, error) {
	role.Name = strings.TrimSpace(role.Name)
	role.Description = strings.TrimSpace(role.Description)
	if role.Name == "" || len(role.Name) > 100 || len(role.Description) > 512 || !validPermissions(role.Permissions) {
		return Role{}, ErrInvalid
	}
	if create {
		var err error
		role.ID, err = s.nextID(ctx)
		if err != nil {
			return Role{}, err
		}
	}
	err := s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		effective, err := requireRBACPermission(ctx, repo, actor, "roles.write")
		if err != nil {
			return err
		}
		if err := grantable(effective, role.Permissions); err != nil {
			return err
		}
		if !create {
			old, err := repo.Role(ctx, role.ID)
			if err != nil {
				return err
			}
			if err := grantable(effective, old.Permissions); err != nil {
				return err
			}
			role.ID = old.ID
		}
		return repo.SaveRole(ctx, role, create)
	})
	if err != nil {
		return Role{}, err
	}
	role.Permissions = append([]string{}, role.Permissions...)
	return role, nil
}
func (s *Service) DeleteRole(ctx context.Context, actor, id string) error {
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		effective, err := requireRBACPermission(ctx, repo, actor, "roles.write")
		if err != nil {
			return err
		}
		old, err := repo.Role(ctx, id)
		if err != nil {
			return err
		}
		if err := grantable(effective, old.Permissions); err != nil {
			return err
		}
		return repo.DeleteRole(ctx, old.ID)
	})
}
func (s *Service) NodeAPIKey(ctx context.Context, id string) (string, error) {
	node, err := s.repo.Node(ctx, id)
	if err != nil {
		return "", err
	}
	return node.APIKey, nil
}

func (s *Service) UpdateNode(ctx context.Context, n Node) (Node, error) {
	old, err := s.repo.Node(ctx, n.ID)
	if err != nil {
		return Node{}, err
	}
	n.ID = old.ID
	credential := n.APIKey
	if credential == "" {
		credential = old.APIKey
	}
	if _, err := s.AddNodeValidation(n, credential); err != nil {
		return Node{}, err
	}
	n.Name = strings.TrimSpace(n.Name)
	n.URL = strings.TrimRight(n.URL, "/")
	if err := s.repo.UpdateNode(ctx, n); err != nil {
		return Node{}, err
	}
	n.APIKey = ""
	return n, nil
}
func (s *Service) DeleteNode(ctx context.Context, id string) error { return s.repo.DeleteNode(ctx, id) }
func (s *Service) UpdateCustomer(ctx context.Context, customer Customer, password string) (Customer, error) {
	old, err := s.repo.Customer(ctx, customer.ID)
	if err != nil {
		return Customer{}, err
	}
	customer.ID = old.ID
	if customer.Username == "" {
		customer.Username = old.Username
	} else {
		customer.Username = strings.ToLower(strings.TrimSpace(customer.Username))
		if !validName.MatchString(customer.Username) {
			return Customer{}, ErrInvalid
		}
	}
	customer.DisplayName = strings.TrimSpace(customer.DisplayName)
	if customer.DisplayName == "" || len(customer.DisplayName) > 160 {
		return Customer{}, ErrInvalid
	}
	if password != "" {
		customer.PasswordHash, err = passwordHash(password)
		if err != nil {
			return Customer{}, err
		}
	}
	if err := s.repo.UpdateCustomer(ctx, customer); err != nil {
		return Customer{}, err
	}
	return s.repo.Customer(ctx, customer.ID)
}
func (s *Service) DeleteCustomer(ctx context.Context, id string) error {
	return s.repo.DeleteCustomer(ctx, id)
}
func disabledNode(options map[string]any) bool {
	value, ok := options["state"]
	if !ok || value == nil {
		return false
	}
	text := fmt.Sprint(value)
	return text == "0" || text == "2"
}
