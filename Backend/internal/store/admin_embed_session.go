package store

import (
	"context"
	"time"

	"gorm.io/gorm"
	"openqz/internal/master"
)

func (s *Store) AddAdminEmbedSession(ctx context.Context, session master.SessionRecord, now time.Time) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kind = ? AND expires_at <= ?", master.AdminEmbedPrincipal, now).Delete(&sessionRow{}).Error; err != nil {
			return err
		}
		// Insert only while the parent still matches; every use also checks it.
		return changed(tx.Exec(`
			INSERT INTO openqz_sessions (hash, kind, subject, subject_id, instance_id, parent_hash, expires_at)
			SELECT ?, ?, subject, subject_id, ?, hash, ?
			FROM openqz_sessions
			WHERE hash = ? AND kind = ? AND subject = ? AND expires_at > ?`,
			session.Hash, master.AdminEmbedPrincipal, session.Principal.InstanceID, session.ExpiresAt,
			session.ParentHash, "admin", session.Principal.ID, now,
		), master.ErrUnauthorized)
	}))
}
