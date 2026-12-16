package master

import (
	"context"
	"time"
)

type AuditLog struct {
	ID        string    `json:"id"`
	Actor     string    `json:"actor"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"userAgent"`
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Service) RecordAuditLog(ctx context.Context, row AuditLog) error {
	var err error
	row.ID, err = s.nextID(ctx)
	if err != nil {
		return err
	}
	row.CreatedAt = s.Now()
	return s.repo.AddAuditLog(ctx, row)
}

func (s *Service) AuditLogs(ctx context.Context, actor string, limit, offset int) ([]AuditLog, error) {
	return s.repo.AuditLogs(ctx, actor, limit, offset)
}

func (s *Service) ClearAuditLogs(ctx context.Context) error {
	return s.repo.ClearAuditLogs(ctx)
}
