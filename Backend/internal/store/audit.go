package store

import (
	"context"
	"time"

	"openqz/internal/master"
)

type auditLogRow struct {
	ID        string `gorm:"primaryKey;type:bigint"`
	Actor     string `gorm:"size:63;index"`
	Method    string `gorm:"size:10"`
	Path      string `gorm:"size:1024"`
	IP        string `gorm:"size:64"`
	UserAgent string `gorm:"size:512"`
	Status    int
	CreatedAt time.Time `gorm:"index"`
}

func (auditLogRow) TableName() string { return "openqz_audit_logs" }

func (s *Store) AddAuditLog(ctx context.Context, log master.AuditLog) error {
	return s.db.WithContext(ctx).Create(&auditLogRow{
		ID: log.ID, Actor: log.Actor, Method: log.Method, Path: log.Path, IP: log.IP, UserAgent: log.UserAgent,
		Status: log.Status, CreatedAt: log.CreatedAt,
	}).Error
}

func (s *Store) AuditLogs(ctx context.Context, actor string, limit, offset int) ([]master.AuditLog, error) {
	var rows []auditLogRow
	query := s.db.WithContext(ctx)
	if actor != "" {
		query = query.Where("actor = ?", actor)
	}
	if err := query.Order("created_at DESC").Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	logs := make([]master.AuditLog, 0, len(rows))
	for _, row := range rows {
		logs = append(logs, master.AuditLog{
			ID: row.ID, Actor: row.Actor, Method: row.Method, Path: row.Path, IP: row.IP, UserAgent: row.UserAgent,
			Status: row.Status, CreatedAt: row.CreatedAt,
		})
	}
	return logs, nil
}

func (s *Store) ClearAuditLogs(ctx context.Context) error {
	return s.db.WithContext(ctx).Where("1 = 1").Delete(&auditLogRow{}).Error
}
