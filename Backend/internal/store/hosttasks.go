package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
)

type hostTask struct {
	ID         int64  `gorm:"primaryKey"`
	HostID     int64  `gorm:"uniqueIndex:controller_request,priority:1;index:controller_queue,priority:1"`
	Key        string `gorm:"column:request_key;size:43;uniqueIndex:controller_request,priority:2"`
	InstanceID int64  `gorm:"index:controller_queue,priority:2"`
	Epoch      int64
	Action     string `gorm:"size:48"`
	Digest     string `gorm:"size:64"`
	Command    string `gorm:"type:text"`
	State      string `gorm:"size:16"`
	Result     string `gorm:"type:text"`
	Failure    string `gorm:"type:text"`
	ActorID    string `gorm:"size:64"`
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time `gorm:"index:controller_queue,priority:3"`
}

func (*hostTask) TableName() string { return "controller_tasks" }

func (r hostTask) public() hostcontrol.Task {
	return hostcontrol.Task{
		ID: r.ID, HostID: r.HostID, InstanceID: r.InstanceID, Action: r.Action,
		State: r.State, Result: json.RawMessage(r.Result), Error: r.Failure, ActorID: r.ActorID,
		CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
	}
}

func (r hostTask) credentialID() string {
	return "controller-task/" + strconv.FormatInt(r.HostID, 10) + "/" + r.Key
}

func (s *HostControl) Enqueue(ctx context.Context, q hostcontrol.QueuedTask) (hostcontrol.Task, error) {
	r := hostTask{
		HostID: q.HostID, Key: q.Key, InstanceID: q.InstanceID, Epoch: q.Epoch,
		Action: q.Action, Digest: q.Digest, State: "queued", ActorID: q.ActorID, CreatedAt: q.CreatedAt,
	}
	raw, err := json.Marshal(q.Operation)
	if err != nil {
		return hostcontrol.Task{}, err
	}
	r.Command, err = s.store.encrypt(r.credentialID(), string(raw))
	if err != nil {
		return hostcontrol.Task{}, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize admission with revocation, including SQLite's writer lock.
		if err := tx.Model(&managedHost{}).
			Where("id = ? AND epoch = ? AND revoked_at IS NULL", q.HostID, q.Epoch).
			UpdateColumn("epoch", gorm.Expr("epoch")).Error; err != nil {
			return err
		}
		var active managedHost
		if err := tx.Select("id").Where("id = ? AND epoch = ? AND revoked_at IS NULL", q.HostID, q.Epoch).
			Take(&active).Error; err != nil {
			return hostControlError(err)
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected == 0 {
			r = hostTask{}
			if err := tx.Where("host_id = ? AND request_key = ?", q.HostID, q.Key).Take(&r).Error; err != nil {
				return err
			}
			if r.Digest != q.Digest {
				return hostcontrol.ErrConflict
			}
		}
		return nil
	})
	return r.public(), err
}

func (s *HostControl) Tasks(ctx context.Context, hostID, before int64, limit int) ([]hostcontrol.Task, error) {
	query := s.db.WithContext(ctx).Where("host_id = ?", hostID)
	if before > 0 {
		query = query.Where("id < ?", before)
	}
	var rows []hostTask
	if err := query.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]hostcontrol.Task, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.public())
	}
	return out, nil
}

func (s *HostControl) Task(ctx context.Context, hostID, id int64) (hostcontrol.Task, error) {
	var r hostTask
	err := s.db.WithContext(ctx).Where("host_id = ? AND id = ?", hostID, id).Take(&r).Error
	return r.public(), hostControlError(err)
}

func (s *HostControl) TaskByKey(ctx context.Context, hostID int64, key string) (hostcontrol.Task, error) {
	var r hostTask
	err := s.db.WithContext(ctx).Where("host_id = ? AND request_key = ?", hostID, key).Take(&r).Error
	return r.public(), hostControlError(err)
}

func (s *HostControl) ReadyTasks(ctx context.Context, hosts []int64, limit int) ([]hostcontrol.QueuedTask, error) {
	var rows []hostTask
	err := s.db.WithContext(ctx).
		Where("host_id IN ? AND finished_at IS NULL", hosts).
		Where(`NOT EXISTS (SELECT 1 FROM controller_tasks earlier
			WHERE earlier.host_id = controller_tasks.host_id
			AND earlier.instance_id = controller_tasks.instance_id
			AND earlier.finished_at IS NULL AND earlier.id < controller_tasks.id)`).
		Order("id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]hostcontrol.QueuedTask, 0, len(rows))
	for _, r := range rows {
		raw, err := s.store.decrypt(r.credentialID(), r.Command)
		if err != nil {
			if saveErr := s.FinishTask(ctx, r.ID, hostwire.Outcome{State: "failed", Error: err.Error()}, time.Now().UTC()); saveErr != nil {
				return nil, saveErr
			}
			continue
		}
		q := hostcontrol.QueuedTask{Task: r.public(), Epoch: r.Epoch, Key: r.Key, Digest: r.Digest}
		if err := json.Unmarshal([]byte(raw), &q.Operation); err != nil {
			if saveErr := s.FinishTask(ctx, r.ID, hostwire.Outcome{State: "failed", Error: err.Error()}, time.Now().UTC()); saveErr != nil {
				return nil, saveErr
			}
			continue
		}
		out = append(out, q)
	}
	return out, nil
}

func (s *HostControl) StartTask(ctx context.Context, id int64, at time.Time) error {
	db := s.db.WithContext(ctx)
	if err := db.Model(&hostTask{}).Where("id = ? AND finished_at IS NULL AND started_at IS NULL", id).
		Updates(map[string]any{"state": "running", "started_at": at}).Error; err != nil {
		return err
	}
	var r hostTask
	return hostControlError(db.Select("id").Where("id = ? AND finished_at IS NULL", id).Take(&r).Error)
}

func (s *HostControl) FinishTask(ctx context.Context, id int64, outcome hostwire.Outcome, at time.Time) error {
	if !outcome.Valid() || outcome.State == "busy" {
		return errors.New("invalid final host task outcome")
	}
	return s.db.WithContext(ctx).Model(&hostTask{}).Where("id = ? AND finished_at IS NULL", id).
		Updates(map[string]any{
			"state": outcome.State, "result": string(outcome.Result), "failure": outcome.Error,
			"finished_at": at, "command": "",
		}).Error
}

var _ hostcontrol.TaskRepository = (*HostControl)(nil)
