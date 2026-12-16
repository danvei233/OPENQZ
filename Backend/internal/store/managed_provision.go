package store

import (
	"context"
	"openqz/internal/master"
	"time"
)

func (s *Store) PendingManagedDeletes(ctx context.Context, before time.Time, limit int) ([]master.Task, error) {
	var rows []taskRow
	err := s.db.WithContext(ctx).Where(`action = ? AND state IN ? AND updated_at < ?
		AND EXISTS (SELECT 1 FROM openqz_instances i WHERE i.id = openqz_tasks.instance_id
		AND i.controller_host_id > 0 AND i.busy_task = openqz_tasks.id AND i.state = ?)`,
		"delete", []string{"pending", "unknown"}, before, "deleting").Order("updated_at").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	tasks := make([]master.Task, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, row.domain())
	}
	return tasks, nil
}

func (s *Store) UpdateDeleteProgress(ctx context.Context, id, message string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ? AND action = ? AND state IN ?", id, "delete", []string{"pending", "unknown"}).
		Updates(map[string]any{"message": message, "updated_at": now}).Error
}

func (s *Store) PendingManagedProvisionTasks(ctx context.Context, before time.Time, limit int) ([]master.Task, error) {
	var rows []taskRow
	err := s.db.WithContext(ctx).Where("((managed_provision = ? AND state IN ?) OR (action = ? AND state = ? AND instance_id IN (SELECT id FROM openqz_instances WHERE controller_host_id > 0 AND busy_task = openqz_tasks.id))) AND updated_at < ?", true, []string{"pending", "unknown"}, "reset_network", "unknown", before).Order("updated_at").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	tasks := make([]master.Task, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, row.domain())
	}
	return tasks, nil
}

func (s *Store) UpdateManagedProvisionProgress(ctx context.Context, id, message string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ? AND state IN ?", id, []string{"pending", "unknown"}).Updates(map[string]any{"state": "pending", "managed_provision": true, "message": message, "updated_at": now}).Error
}
