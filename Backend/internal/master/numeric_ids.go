package master

import (
	"context"
	"strconv"
)

// MaxBusinessID fits exactly in a JavaScript number as well as a SQL BIGINT.
const MaxBusinessID int64 = 1<<53 - 1

func ValidBusinessID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && n <= MaxBusinessID && strconv.FormatInt(n, 10) == id
}

type businessIDRepository interface {
	AllocateID(context.Context) (string, error)
	ResolveID(context.Context, string, string) (string, error)
	TaskByCallbackKey(context.Context, string) (Task, error)
}

func (s *Service) nextID(ctx context.Context) (string, error) {
	if repo, ok := s.repo.(businessIDRepository); ok {
		return repo.AllocateID(ctx)
	}
	return "", ErrInvalid
}

func (s *Service) ResolveID(ctx context.Context, kind, id string) (string, error) {
	if id == "" || ValidBusinessID(id) {
		return id, nil
	}
	if repo, ok := s.repo.(businessIDRepository); ok {
		resolved, err := repo.ResolveID(ctx, kind, id)
		if err != nil {
			return "", err
		}
		if ValidBusinessID(resolved) {
			return resolved, nil
		}
	}
	return "", ErrNotFound
}

func (s *Service) AdminUsername(ctx context.Context, id string, archived bool) (string, error) {
	if repo, ok := s.repo.(interface {
		AdminUsername(context.Context, string, bool) (string, error)
	}); ok {
		return repo.AdminUsername(ctx, id, archived)
	}
	return "", ErrNotFound
}

// WireCallbackMessage accepts only the independent correlation key given to QZ.
func (s *Service) WireCallbackMessage(ctx context.Context, key, action string, success bool, message string) error {
	repo, ok := s.repo.(businessIDRepository)
	if !ok || key == "" {
		return ErrNotFound
	}
	task, err := repo.TaskByCallbackKey(ctx, key)
	if err != nil {
		return err
	}
	return s.finishCallback(ctx, task, action, success, message)
}

func (s *Service) WireMigrationProgress(ctx context.Context, key, message string) error {
	repo, ok := s.repo.(businessIDRepository)
	if !ok || key == "" {
		return ErrNotFound
	}
	task, err := repo.TaskByCallbackKey(ctx, key)
	if err != nil {
		return err
	}
	return s.updateMigrationProgress(ctx, task, message)
}
