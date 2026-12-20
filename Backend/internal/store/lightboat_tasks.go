package store

import (
	"context"
	"time"

	"gorm.io/gorm"
	"openqz/internal/lightboat"
	"openqz/internal/master"
)

// Set these columns on the original insert, inside the same transaction as
// admission, so a duplicate rolls back the entire reservation.
func (r *taskRow) attachBilling(ctx context.Context, name string) {
	sub, ok := lightboat.SubmissionFor(ctx, r.Action)
	if !ok {
		return
	}
	r.BillingAction, r.BillingName, r.BillingDigest = sub.Action, name, sub.Digest
	if sub.Key != "" {
		r.BillingKey = &sub.Key
	}
	if !r.ManagedProvision {
		r.StartedAt = &r.CreatedAt
	}
}

func (s *Store) LightboatTask(ctx context.Context, id, key string) (lightboat.TaskRecord, error) {
	if id == "" && key == "" {
		return lightboat.TaskRecord{}, master.ErrInvalid
	}
	q := s.db.WithContext(ctx).Where("billing_action <> ''")
	if id != "" {
		q = q.Where("id = ?", id)
	}
	if key != "" {
		q = q.Where("billing_key = ?", key)
	}
	var r taskRow
	if err := q.Take(&r).Error; err != nil {
		return lightboat.TaskRecord{}, translate(err)
	}
	return lightboat.TaskRecord{Task: r.domain(), Name: r.BillingName, Action: r.BillingAction, Digest: r.BillingDigest, Config: decode(r.ResultJSON), StartedAt: r.StartedAt}, nil
}

func (s *Store) MarkManagedTaskStarted(ctx context.Context, id string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ? AND started_at IS NULL AND state IN ?", id, []string{"pending", "unknown"}).UpdateColumn("started_at", now).Error
}

// Snapshot only billable fields. Never serialize the VM, network, passwords or callback keys.
func recordBillingResult(tx *gorm.DB, t master.Task) error {
	var task taskRow
	if err := tx.Select("billing_action").Where("id = ?", t.ID).Take(&task).Error; err != nil {
		return err
	}
	if task.BillingAction == "" {
		return nil
	}
	var vm instanceRow
	if err := tx.Select("cpu", "memory_mb", "disk_gb", "network_json", "port_limit", "os", "state").Where("id = ?", t.InstanceID).Take(&vm).Error; err != nil {
		return err
	}
	cfg := master.InstanceConfiguration(decode(vm.NetworkJSON))
	data := map[string]any{"cpu": vm.CPU, "memory_mb": vm.MemoryMB, "hard_disks": vm.DiskGB, "bandwidth": cfg["bandwidth"], "port_num": vm.PortLimit, "os": vm.OS, "power_state": vm.State, "source": "master"}
	if o := t.Observed; o != nil {
		data["source"] = "controller"
		data["cpu"], data["memory_mb"], data["power_state"] = o.CPU, o.MemoryMB, o.State
		data["hard_disks"], data["bandwidth"] = o.DataGB, o.Bandwidth
	}
	raw, e := mapJSON(data)
	if e != nil {
		return e
	}
	return tx.Model(&taskRow{}).Where("id = ?", t.ID).UpdateColumn("result_json", raw).Error
}
