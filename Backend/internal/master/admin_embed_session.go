package master

import (
	"context"
	"errors"
	"time"
)

const AdminEmbedPrincipal = "admin_embed"
const adminEmbedSessionDuration = 5 * time.Minute

type AdminEmbedSession struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (s *Service) IssueAdminEmbedSession(ctx context.Context, parentToken, id string) (AdminEmbedSession, error) {
	if len(parentToken) != 64 {
		return AdminEmbedSession{}, ErrUnauthorized
	}
	parentHash := digest(parentToken)
	parent, err := s.repo.Session(ctx, parentHash)
	if errors.Is(err, ErrNotFound) {
		return AdminEmbedSession{}, ErrUnauthorized
	}
	if err != nil {
		return AdminEmbedSession{}, err
	}
	now := s.Now().UTC()
	if !now.Before(parent.ExpiresAt) {
		return AdminEmbedSession{}, ErrUnauthorized
	}
	if parent.Principal.Kind != "admin" {
		return AdminEmbedSession{}, ErrForbidden
	}
	if _, err := requireRBACPermission(ctx, s.repo, parent.Principal.ID, "instances.read"); err != nil {
		return AdminEmbedSession{}, err
	}
	instance, err := s.Get(ctx, parent.Principal, id)
	if err != nil {
		return AdminEmbedSession{}, err
	}

	token := randomID() + randomID()
	expires := now.Add(adminEmbedSessionDuration)
	if parent.ExpiresAt.Before(expires) {
		expires = parent.ExpiresAt
	}
	err = s.repo.AddAdminEmbedSession(ctx, SessionRecord{
		Hash: digest(token), ParentHash: parentHash, ExpiresAt: expires,
		Principal: Principal{Kind: AdminEmbedPrincipal, ID: parent.Principal.ID, InstanceID: instance.ID},
	}, now)
	if err != nil {
		return AdminEmbedSession{}, err
	}
	return AdminEmbedSession{Token: token, ExpiresAt: expires}, nil
}

func (s *Service) validateAdminEmbedSession(ctx context.Context, session SessionRecord) error {
	if session.ParentHash == "" || session.Principal.InstanceID == "" {
		return ErrUnauthorized
	}
	parent, err := s.repo.Session(ctx, session.ParentHash)
	if err != nil || !s.Now().Before(parent.ExpiresAt) ||
		parent.Principal.Kind != "admin" || parent.Principal.ID != session.Principal.ID {
		return ErrUnauthorized
	}
	return nil
}
