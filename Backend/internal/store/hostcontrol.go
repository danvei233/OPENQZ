package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"openqz/internal/master"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/hostcontrol"
)

type hostEnrollment struct {
	ID                     int64     `gorm:"primaryKey"`
	Code                   *string   `gorm:"size:64;uniqueIndex"`
	Token                  string    `gorm:"size:64;uniqueIndex;not null"`
	PublicKey              string    `gorm:"size:43;index;not null"`
	Name                   string    `gorm:"size:100;not null"`
	Platform               string    `gorm:"size:16;not null"`
	ExpiresAt              time.Time `gorm:"index;not null"`
	ClaimedAt              *time.Time
	HostID                 int64
	AreaID, LineID, NodeID int64
}

type managedHost struct {
	ID          int64  `gorm:"primaryKey"`
	Name        string `gorm:"size:100;not null"`
	DisplayName string `gorm:"size:64;not null;default:''"`
	Platform    string `gorm:"size:16;not null"`
	PublicKey   string `gorm:"size:43;uniqueIndex;not null"`
	Epoch       int64
	AreaID      int64
	LineID      int64
	NodeID      int64 `gorm:"not null;default:0"`
	BoundAt     time.Time
	RevokedAt   *time.Time
}

type HostControl struct {
	db    *gorm.DB
	store *Store
}

func (s *HostControl) ResourceIDs(ctx context.Context, count int) ([]int64, error) {
	values, err := s.store.AllocateIDs(ctx, count)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(values))
	for i, value := range values {
		ids[i], err = strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func (s *Store) HostControl() (*HostControl, error) {
	if err := s.db.AutoMigrate(&hostEnrollment{}, &managedHost{}, &hostTask{}, &hostcontrol.Hour{}); err != nil {
		return nil, err
	}
	return &HostControl{db: s.db, store: s}, nil
}

func (*hostEnrollment) TableName() string { return "controller_enrollments" }
func (*managedHost) TableName() string    { return "controller_hosts" }

func hostControlError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return hostcontrol.ErrMissing
	}
	return err
}

func (s *HostControl) CreateEnrollment(ctx context.Context, data hostcontrol.Enrollment, now time.Time) (hostcontrol.Enrollment, error) {
	r := hostEnrollment(data)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", now).Delete(&hostEnrollment{}).Error; err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return hostcontrol.ErrCollision
		}
		return nil
	})
	return hostcontrol.Enrollment(r), err
}

func (s *HostControl) ClaimEnrollment(ctx context.Context, code string, now time.Time, area, line, node int64) (hostcontrol.Enrollment, error) {
	var r hostEnrollment
	db := s.db.WithContext(ctx)
	if err := db.Select("id", "platform").Where("code = ? AND expires_at > ?", code, now).Take(&r).Error; err != nil {
		return hostcontrol.Enrollment{}, hostControlError(err)
	}
	if node > 0 {
		if err := availablePlacement(db, 0, node, line, r.Platform); err != nil {
			return hostcontrol.Enrollment{}, err
		}
	}
	res := db.Model(&hostEnrollment{}).Where("id = ? AND code = ? AND expires_at > ? AND claimed_at IS NULL", r.ID, code, now).
		Updates(map[string]any{"code": nil, "claimed_at": now, "area_id": area, "line_id": line, "node_id": node})
	if res.Error != nil {
		return hostcontrol.Enrollment{}, res.Error
	}
	if res.RowsAffected != 1 {
		return hostcontrol.Enrollment{}, hostcontrol.ErrMissing
	}
	return hostcontrol.Enrollment(r), nil
}

func (s *HostControl) Enrollment(ctx context.Context, token string, now time.Time) (hostcontrol.Enrollment, error) {
	var r hostEnrollment
	err := s.db.WithContext(ctx).Where("token = ? AND expires_at > ?", token, now).Take(&r).Error
	return hostcontrol.Enrollment(r), hostControlError(err)
}

func (s *HostControl) EnrollmentStatus(ctx context.Context, id int64, now time.Time) (hostcontrol.Enrollment, error) {
	var r hostEnrollment
	err := s.db.WithContext(ctx).Where("id = ? AND expires_at > ? AND claimed_at IS NOT NULL", id, now).Take(&r).Error
	return hostcontrol.Enrollment(r), hostControlError(err)
}

func (r managedHost) domain() hostcontrol.Host {
	return hostcontrol.Host{ID: r.ID, NodeID: r.NodeID, Name: cmp.Or(r.DisplayName, r.Name), ReportedName: r.Name, Platform: r.Platform, PublicKey: r.PublicKey, Epoch: r.Epoch, AreaID: r.AreaID, LineID: r.LineID, BoundAt: r.BoundAt, RevokedAt: r.RevokedAt}
}

func (s *HostControl) Activate(ctx context.Context, e hostcontrol.Enrollment, h hostcontrol.Host, now time.Time) (hostcontrol.Host, error) {
	var r managedHost
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Write first so SQLite obtains its writer lock before the lookup. This
		// also serializes proofs for the same unexpired pairing on other engines.
		res := tx.Model(&hostEnrollment{}).Where("id = ? AND expires_at > ? AND claimed_at IS NOT NULL", e.ID, now).
			UpdateColumn("code", nil)
		if res.Error != nil {
			return res.Error
		}
		var pairing hostEnrollment
		if err := tx.Where("id = ? AND expires_at > ? AND claimed_at IS NOT NULL", e.ID, now).Take(&pairing).Error; err != nil {
			return err
		}
		if pairing.HostID == 0 {
			if h.NodeID > 0 {
				if err := lockBusinessCounter(tx); err != nil {
					return err
				}
				if err := availablePlacement(tx, 0, h.NodeID, h.LineID, h.Platform); err != nil {
					return err
				}
			}
			r = managedHost{NodeID: h.NodeID, Name: h.Name, Platform: h.Platform, PublicKey: h.PublicKey, Epoch: h.Epoch, AreaID: h.AreaID, LineID: h.LineID, BoundAt: h.BoundAt}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				r = managedHost{}
				if err := tx.Where("public_key = ? AND revoked_at IS NULL", h.PublicKey).Take(&r).Error; err != nil {
					return err
				}
			}
			return tx.Model(&hostEnrollment{}).Where("id = ?", e.ID).Update("host_id", r.ID).Error
		}
		return tx.Where("id = ? AND revoked_at IS NULL", pairing.HostID).Take(&r).Error
	})
	return r.domain(), hostControlError(err)
}

func (s *HostControl) ActiveHost(ctx context.Context, id int64) (hostcontrol.Host, error) {
	var r managedHost
	err := s.db.WithContext(ctx).Where("id = ? AND revoked_at IS NULL", id).Take(&r).Error
	return r.domain(), hostControlError(err)
}

func (s *HostControl) Hosts(ctx context.Context) ([]hostcontrol.Host, error) {
	var rows []managedHost
	err := s.db.WithContext(ctx).Where("revoked_at IS NULL").Order("id").Find(&rows).Error
	out := make([]hostcontrol.Host, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.domain())
	}
	return out, err
}

func (s *HostControl) Revoke(ctx context.Context, id int64, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&managedHost{}).Where("id = ? AND revoked_at IS NULL", id).Update("revoked_at", now)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			return hostcontrol.ErrMissing
		}
		return tx.Model(&hostTask{}).Where("host_id = ? AND finished_at IS NULL", id).
			Updates(map[string]any{
				"state": "failed", "failure": "host binding was revoked",
				"finished_at": now, "command": "",
			}).Error
	})
}

func (s *HostControl) PlacementNode(ctx context.Context, id int64) (string, int64, error) {
	n, err := s.store.Node(ctx, strconv.FormatInt(id, 10))
	if err != nil {
		return "", 0, hostcontrol.ErrMissing
	}
	line, _ := strconv.ParseInt(addressField(n.Options, "line_id"), 10, 64)
	return n.Type, line, nil
}
func (s *HostControl) SavePlacement(ctx context.Context, id, area, line, node int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		repo := &HostControl{db: tx, store: s.store}
		host, err := repo.ActiveHost(ctx, id)
		if err != nil {
			return err
		}
		if node > 0 {
			if err := availablePlacement(tx, id, node, line, host.Platform); err != nil {
				return err
			}
		}
		return repo.updateHost(ctx, id, map[string]any{"area_id": area, "line_id": line, "node_id": node})
	})
}

// Call under the allocation lock at activation and on every placement change.
func availablePlacement(tx *gorm.DB, id, node, line int64, platform string) error {
	var n nodeRow
	if err := tx.Where("id = ?", node).Take(&n).Error; err != nil {
		return hostControlError(err)
	}
	if n.Type != platform || addressField(decode(n.OptionsJSON), "line_id") != strconv.FormatInt(line, 10) {
		return fmt.Errorf("%w: 请选择同一线路且虚拟化平台匹配的资源节点", master.ErrConflict)
	}
	var used int64
	if err := tx.Model(&managedHost{}).Where("node_id = ? AND id <> ? AND revoked_at IS NULL", node, id).Count(&used).Error; err != nil {
		return err
	}
	if used > 0 {
		return fmt.Errorf("%w: 此资源节点已绑定新控制器，请先解除原绑定", master.ErrConflict)
	}
	return nil
}

func (s *HostControl) SaveDisplayName(ctx context.Context, id int64, name string) error {
	return s.updateHost(ctx, id, map[string]any{"display_name": name})
}

func (s *HostControl) updateHost(ctx context.Context, id int64, fields map[string]any) error {
	r := s.db.WithContext(ctx).Model(&managedHost{}).Where("id = ? AND revoked_at IS NULL", id).Updates(fields)
	if r.Error == nil && r.RowsAffected == 0 {
		_, err := s.ActiveHost(ctx, id)
		return err
	}
	return r.Error
}

func (s *HostControl) Catalog(ctx context.Context, kind string) ([]map[string]any, error) {
	return (&Store{db: s.db}).Resources(ctx, kind)
}

func (s *HostControl) RecordHours(ctx context.Context, rows []hostcontrol.Hour, before int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(rows) > 0 {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).CreateInBatches(&rows, 80).Error; err != nil {
				return err
			}
		}
		return tx.Where("stamp < ?", before).Delete(&hostcontrol.Hour{}).Error
	})
}
func (s *HostControl) Hours(ctx context.Context, id, before int64) ([]hostcontrol.Hour, error) {
	var rows []hostcontrol.Hour
	err := s.db.WithContext(ctx).Where("host_id = ? AND stamp >= ?", id, before).Order("stamp").Find(&rows).Error
	return rows, err
}
