package store

import (
	"context"
	"fmt"

	"openqz/internal/master"
)

func (s *Store) BindInstanceController(ctx context.Context, instance master.Instance, hostID, instanceID int64, vmID string) error {
	// The comparison includes the previous binding and native identity, so a
	// concurrent operation or operator cannot replace a newly established link.
	key := fmt.Sprintf("%d/%d", hostID, instanceID)
	return changed(s.db.WithContext(ctx).Model(&instanceRow{}).
		Where("id = ? AND name = ? AND busy_task = 0 AND controller_host_id = ? AND controller_instance_id = ?",
			instance.ID, instance.Name, instance.ControllerHostID, instance.ControllerInstanceID).
		Where("COALESCE(controller_vm_id, '') = ?", instance.ControllerVMID).
		Updates(map[string]any{"controller_host_id": hostID, "controller_instance_id": instanceID, "controller_vm_id": vmID, "controller_binding_key": key}), master.ErrConflict)
}
