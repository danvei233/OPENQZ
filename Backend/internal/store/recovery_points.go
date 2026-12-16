package store

import (
	"context"

	"openqz/internal/master"
)

func (r recoveryPointRow) domain() master.RecoveryPoint {
	return master.RecoveryPoint{ID: r.ID, InstanceID: r.InstanceID, Kind: r.Kind, Name: r.Name, Label: r.Label, State: r.State, SourceNodeID: publicID(r.SourceNodeID), SourceNodeName: r.SourceNodeName, SourcePath: r.SourcePath, CreatedAt: r.CreatedAt}
}

func (s *Store) RecoveryPoints(ctx context.Context, instanceID, kind string) ([]master.RecoveryPoint, error) {
	var rows []recoveryPointRow
	err := s.db.WithContext(ctx).Where("instance_id = ? AND kind = ?", instanceID, kind).Order("created_at desc, id desc").Find(&rows).Error
	points := make([]master.RecoveryPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, row.domain())
	}
	return points, translate(err)
}

func (s *Store) RecoveryPoint(ctx context.Context, instanceID, kind, id string) (master.RecoveryPoint, error) {
	instanceID, err := s.ResolveID(ctx, "instance", instanceID)
	if err != nil {
		return master.RecoveryPoint{}, err
	}
	id, err = s.ResolveID(ctx, "recovery", id)
	if err != nil {
		return master.RecoveryPoint{}, err
	}
	var row recoveryPointRow
	err = s.db.WithContext(ctx).Where("instance_id = ? AND kind = ? AND id = ?", instanceID, kind, id).First(&row).Error
	return row.domain(), translate(err)
}

func (s *Store) SetRecoveryPointLimits(ctx context.Context, id string, snapshots, backups int, reinstalls *int) error {
	values := map[string]any{"snapshot_limit": snapshots, "backup_limit": backups}
	if reinstalls != nil {
		values["reinstall_limit"] = *reinstalls
	}
	result := s.db.WithContext(ctx).Model(&instanceRow{}).Where("id = ?", id).Updates(values)
	if result.Error != nil {
		return translate(result.Error)
	}
	if result.RowsAffected == 0 {
		_, err := s.Instance(ctx, id)
		return err
	}
	return nil
}

func (s *Store) SetRecoveryLabel(ctx context.Context, p master.RecoveryPoint, label string) error {
	res := s.db.WithContext(ctx).Model(&recoveryPointRow{}).Where("instance_id = ? AND kind = ? AND id = ? AND state = ?", p.InstanceID, p.Kind, p.ID, "ready").Update("label", label)
	if res.Error != nil {
		return translate(res.Error)
	}
	if res.RowsAffected != 1 {
		return master.ErrConflict
	}
	return nil
}
