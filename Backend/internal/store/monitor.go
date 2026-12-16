package store

import (
	"context"
	"strconv"
	"time"

	"openqz/internal/master"
)

type monitorSampleRow struct {
	ID                                uint64    `gorm:"primaryKey;autoIncrement"`
	InstanceID                        int64     `gorm:"not null;index:idx_monitor_instance_time,priority:1"`
	At                                time.Time `gorm:"not null;index:idx_monitor_instance_time,priority:2;index"`
	CPU, Memory, NetworkRx, NetworkTx *float64
}

func (s *Store) ManagedInstances(ctx context.Context) ([]master.Instance, error) {
	var rows []instanceRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	var nodes []nodeRow
	if err := s.db.WithContext(ctx).Find(&nodes).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]master.Node, len(nodes))
	for _, row := range nodes {
		node := row.domain()
		byID[node.ID] = node
	}
	result := make([]master.Instance, 0)
	for _, row := range rows {
		instance := row.domain()
		hostID, instanceID, err := master.ControllerIDs(byID[instance.NodeID], instance)
		if err != nil || hostID == 0 {
			continue
		}
		instance.ControllerHostID, instance.ControllerInstanceID = hostID, instanceID
		result = append(result, instance)
	}
	return result, nil
}

func (s *Store) SaveMonitorSample(ctx context.Context, sample master.MonitorSample) error {
	row := monitorSampleRow{At: sample.At, CPU: sample.CPU, Memory: sample.Memory, NetworkRx: sample.NetworkRx, NetworkTx: sample.NetworkTx}
	id, err := strconv.ParseInt(sample.InstanceID, 10, 64)
	if err != nil || id <= 0 {
		return master.ErrInvalid
	}
	row.InstanceID = id
	return s.db.WithContext(ctx).Create(&row).Error
}

func (s *Store) MonitorSamples(ctx context.Context, instanceID string, since time.Time) ([]master.MonitorSample, error) {
	var rows []monitorSampleRow
	if err := s.db.WithContext(ctx).Where("instance_id = ? AND at >= ?", instanceID, since).Order("at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]master.MonitorSample, 0, len(rows))
	for _, row := range rows {
		result = append(result, master.MonitorSample{InstanceID: instanceID, At: row.At, CPU: row.CPU, Memory: row.Memory, NetworkRx: row.NetworkRx, NetworkTx: row.NetworkTx})
	}
	return result, nil
}

func (s *Store) PruneMonitorSamples(ctx context.Context, before time.Time) error {
	return s.db.WithContext(ctx).Where("at < ?", before).Delete(&monitorSampleRow{}).Error
}
