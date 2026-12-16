package master

import (
	"context"
	"errors"
	"fmt"
)

func (s *Service) ArchivedAdmins(ctx context.Context) ([]Admin, error) {
	return s.repo.ArchivedAdmins(ctx)
}

func (s *Service) ArchivedRoles(ctx context.Context) ([]Role, error) {
	return s.repo.ArchivedRoles(ctx)
}

func (s *Service) RestoreAdmin(ctx context.Context, actor, username string) error {
	return s.changeArchivedAdmin(ctx, actor, username, false)
}

func (s *Service) PurgeAdmin(ctx context.Context, actor, username string) error {
	return s.changeArchivedAdmin(ctx, actor, username, true)
}

func (s *Service) changeArchivedAdmin(ctx context.Context, actor, username string, purge bool) error {
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		effective, err := requireRBACPermission(ctx, repo, actor, "admins.write")
		if err != nil {
			return err
		}
		me, err := repo.Admin(ctx, actor)
		if err != nil {
			return err
		}
		target, err := repo.ArchivedAdmin(ctx, username)
		if err != nil {
			return err
		}
		if target.Super && !me.Super {
			return ErrForbidden
		}
		if err := grantable(effective, target.Permissions); err != nil {
			return err
		}
		for _, id := range target.RoleIDs {
			role, err := repo.Role(ctx, id)
			if purge && errors.Is(err, ErrNotFound) {
				role, err = repo.ArchivedRole(ctx, id)
			}
			if errors.Is(err, ErrNotFound) {
				if purge && me.Super {
					continue
				}
				return fmt.Errorf("%w：请先恢复该管理员引用的权限组", ErrConflict)
			}
			if err != nil {
				return err
			}
			if err := grantable(effective, role.Permissions); err != nil {
				return err
			}
		}
		if purge {
			return repo.PurgeAdmin(ctx, target.Username)
		}
		return repo.RestoreAdmin(ctx, target.Username)
	})
}

func (s *Service) RestoreRole(ctx context.Context, actor, id string) error {
	return s.changeArchivedRole(ctx, actor, id, false)
}

func (s *Service) PurgeRole(ctx context.Context, actor, id string) error {
	return s.changeArchivedRole(ctx, actor, id, true)
}

func (s *Service) changeArchivedRole(ctx context.Context, actor, id string, purge bool) error {
	return s.repo.WithRBACTransaction(ctx, func(repo RBACRepository) error {
		effective, err := requireRBACPermission(ctx, repo, actor, "roles.write")
		if err != nil {
			return err
		}
		target, err := repo.ArchivedRole(ctx, id)
		if err != nil {
			return err
		}
		if err := grantable(effective, target.Permissions); err != nil {
			return err
		}
		if purge {
			return repo.PurgeRole(ctx, target.ID)
		}
		return repo.RestoreRole(ctx, target.ID)
	})
}
