package hyperv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	host "openqz/controller/sdk/host/v1"
	"openqz/domain"
)

// Binding rows are never reassigned. Re-enrollment is an explicit migration.
type identity struct {
	HostID host.ID `gorm:"primaryKey;autoIncrement:false;uniqueIndex:idx_hv_ref,priority:1"`
	Kind   string  `gorm:"primaryKey;uniqueIndex:idx_hv_ref,priority:2"`
	Scope  host.ID `gorm:"primaryKey;autoIncrement:false;uniqueIndex:idx_hv_ref,priority:3"`
	ID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	Ref    string  `gorm:"uniqueIndex:idx_hv_ref,priority:4"`
}
type task struct {
	HostID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	ID         host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID host.ID
	Digest     string
	Result     string
	Failure    string
	StartedAt  time.Time
	FinishedAt *time.Time
}
type operationLock struct {
	HostID     host.ID `gorm:"primaryKey;autoIncrement:false"`
	InstanceID host.ID `gorm:"primaryKey;autoIncrement:false"`
	TaskID     host.ID
}
type Ledger struct {
	db          *gorm.DB
	hostID      host.ID
	resourcesMu sync.Mutex
	webEdits    map[host.ID]webForward // proposed routes protected by resourcesMu; originals stay reserved in SQLite
	enrollMu    sync.Mutex
	natMu       sync.Mutex
	background  sync.Map // instance ID -> completion of an in-flight reconciliation
	progress    sync.Map // task ID -> latest provisionProgress, only while running
}

func OpenLedger(db *gorm.DB, c Config) (*Ledger, error) {
	if err := db.AutoMigrate(&identity{}, &task{}, &operationLock{}, &mappingRow{}, &natClaim{}, &instanceRecord{}, &importedGuestOS{}, &guestEnrollment{}, &FailoverPolicy{}, &webForward{}, &firewallRow{}); err != nil {
		return nil, err
	}
	// Named sites share listeners. Raw TCP reservations are checked alongside
	// both HTTP and HTTPS ports under resourcesMu.
	if db.Migrator().HasIndex(&webForward{}, "idx_web_host_port") {
		if err := db.Migrator().DropIndex(&webForward{}, "idx_web_host_port"); err != nil {
			return nil, err
		}
	}
	l := &Ledger{db: db, hostID: c.HostID}
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, b := range c.Instances {
			if err := l.pin(tx, "vm", 0, b.ID, b.VMID); err != nil {
				return err
			}
			for _, d := range b.Disks {
				if err := l.pin(tx, "volume", 0, d.ID, fmt.Sprintf("%s/%s/%d/%d", b.VMID, d.Controller, d.Number, d.Location)); err != nil {
					return err
				}
			}
			for _, n := range b.NICs {
				if err := l.pin(tx, "nic", 0, n.ID, b.VMID+"/"+n.MAC); err != nil {
					return err
				}
			}
		}
		for path, id := range c.MediaIDs {
			if err := l.pin(tx, "media", 0, id, strings.ToLower(filepath.Clean(path))); err != nil {
				return err
			}
		}
		return nil
	})
	return l, err
}
func (l *Ledger) pin(db *gorm.DB, kind string, scope, id host.ID, ref string) error {
	if id <= 0 || ref == "" {
		return errors.New("invalid identity")
	}
	row := identity{l.hostID, kind, scope, id, ref}
	if e := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; e != nil {
		return e
	}
	var existing identity
	e := db.Where("host_id=? AND kind=? AND scope=? AND id=?", l.hostID, kind, scope, id).Take(&existing).Error
	if errors.Is(e, gorm.ErrRecordNotFound) || (e == nil && existing.Ref != ref) {
		return fmt.Errorf("%s ID %d conflicts with an existing binding", kind, id)
	}
	return e
}
func (l *Ledger) ref(ctx context.Context, kind string, scope, id host.ID) (string, error) {
	var row identity
	e := l.db.WithContext(ctx).Where("host_id=? AND kind=? AND scope=? AND id=?", l.hostID, kind, scope, id).Take(&row).Error
	return row.Ref, e
}
func (l *Ledger) resources(ctx context.Context, kind string, scope host.ID) ([]identity, error) {
	var rows []identity
	e := l.db.WithContext(ctx).Where("host_id=? AND kind=? AND scope=?", l.hostID, kind, scope).Order("id").Find(&rows).Error
	return rows, e
}

type taskStatus struct {
	Progress   *provisionProgress `json:"progress,omitempty"`
	ID         host.ID            `json:"id"`
	InstanceID host.ID            `json:"instanceId"`
	State      string             `json:"state"`
	Result     json.RawMessage    `json:"result,omitempty"`
	Error      string             `json:"error,omitempty"`
	StartedAt  time.Time          `json:"startedAt"`
	FinishedAt *time.Time         `json:"finishedAt,omitempty"`
}

func (l *Ledger) status(ctx context.Context, id host.ID) (taskStatus, error) {
	var row task
	err := l.db.WithContext(ctx).Where("host_id=? AND id=?", l.hostID, id).Take(&row).Error
	s := taskStatus{ID: row.ID, InstanceID: row.InstanceID, State: "running", Error: row.Failure, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt}
	if v, ok := l.progress.Load(id); ok && row.FinishedAt == nil {
		p := v.(provisionProgress)
		s.Progress = &p
	}
	if row.FinishedAt != nil {
		s.State = "succeeded"
		if row.Failure != "" {
			s.State = "failed"
		} else {
			s.Result = json.RawMessage(row.Result)
		}
	}
	return s, err
}

// reconcile shares instance exclusion with user mutations without accumulating
// a durable task for each periodic sample. Policy intent is persisted separately.
func (l *Ledger) reconcile(ctx context.Context, id host.ID, apply func() (any, error)) (any, error) {
	done := make(chan struct{})
	if _, loaded := l.background.LoadOrStore(id, done); loaded {
		return nil, domain.ErrBusy
	}
	defer func() {
		l.background.Delete(id)
		close(done)
	}()
	lock := operationLock{l.hostID, id, host.ID(time.Now().UnixNano())}
	result := l.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&lock)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, domain.ErrBusy
	}
	value, runErr := apply()
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := l.db.WithContext(finish).Where("host_id=? AND instance_id=? AND task_id=?", lock.HostID, lock.InstanceID, lock.TaskID).Delete(&operationLock{}).Error
	return value, errors.Join(runErr, err)
}
func (l *Ledger) mutate(ctx context.Context, r Request, apply func() (any, error)) (json.RawMessage, error) {
	// A background router update can still be finishing when its new policy
	// becomes visible. Wait for that update, but never queue behind another user.
	if pending, ok := l.background.Load(r.InstanceID); ok {
		select {
		case <-pending.(chan struct{}):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	raw := marshal(r)
	h := sha256.Sum256(raw)
	d := hex.EncodeToString(h[:])
	var prior *task
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old task
		e := tx.Where("host_id=? AND id=?", l.hostID, r.TaskID).Take(&old).Error
		if e == nil {
			if old.Digest != d {
				return domain.ErrTaskConflict
			}
			prior = &old
			return nil
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		x := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&operationLock{l.hostID, r.InstanceID, r.TaskID})
		if x.Error != nil {
			return x.Error
		}
		if x.RowsAffected != 1 {
			return domain.ErrBusy
		}
		return tx.Create(&task{HostID: l.hostID, ID: r.TaskID, InstanceID: r.InstanceID, Digest: d, StartedAt: time.Now().UTC()}).Error
	})
	if err != nil {
		return nil, err
	}
	if prior != nil {
		if prior.FinishedAt == nil {
			return nil, domain.ErrTaskRunning
		}
		if prior.Failure != "" {
			return nil, errors.New(prior.Failure)
		}
		return json.RawMessage(prior.Result), nil
	}
	value, runErr := apply()
	out := marshal(value)
	failure := ""
	if runErr != nil {
		failure = runErr.Error()
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	err = l.db.WithContext(finish).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		if e := tx.Model(&task{}).Where("host_id=? AND id=? AND finished_at IS NULL", l.hostID, r.TaskID).Updates(map[string]any{"result": string(out), "failure": failure, "finished_at": now}).Error; e != nil {
			return e
		}
		return tx.Where("host_id=? AND instance_id=? AND task_id=?", l.hostID, r.InstanceID, r.TaskID).Delete(&operationLock{}).Error
	})
	if err != nil {
		return nil, errors.Join(runErr, fmt.Errorf("record task outcome: %w", err))
	}
	return out, runErr
}

// RecoverInterrupted runs after obtaining the exclusive provider lock. A process
// restart ends unfinished executions and releases their VM locks. Replaying a
// recorded task returns that terminal error, preserving at-most-once execution.
func (l *Ledger) RecoverInterrupted(ctx context.Context) error {
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		if err := tx.Model(&task{}).Where("host_id = ? AND finished_at IS NULL", l.hostID).
			Updates(map[string]any{
				"failure":     "controller process stopped before the task outcome was recorded",
				"finished_at": now,
			}).Error; err != nil {
			return err
		}
		return tx.Where("host_id = ?", l.hostID).Delete(&operationLock{}).Error
	})
}
