package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

// ReconcileLegacyIPOrder copies the old inventory order to the corresponding
// imported rows. Only the archived ID alias and unchanged IP identity qualify.
func ReconcileLegacyIPOrder(ctx context.Context, path string, tables map[string][]map[string]string, apply bool) (int, error) {
	db, closeDB, err := openOfflineSQLite(path, apply)
	if err != nil {
		return 0, err
	}
	defer closeDB()
	count := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, pair := range []struct{ table, kind string }{
			{"servers_ipv4", "public-ips"}, {"servers_ipv4_private", "private-ips"}, {"servers_ipv4_nat", "nat-ips"},
		} {
			source, ok := tables[pair.table]
			if !ok {
				return fmt.Errorf("snapshot missing table %s", pair.table)
			}
			for _, old := range source {
				sequence, err := strconv.ParseUint(old["id"], 10, 53)
				if err != nil || sequence == 0 {
					continue
				}
				id, err := resolveIdentityAlias(tx, pair.kind, legacyqz.ID(pair.kind, old["id"]))
				if errors.Is(err, master.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				var row resourceRow
				err = tx.Where("kind = ? AND id = ? AND identity = ?", pair.kind, id, strings.TrimSpace(old["ip"])).Take(&row).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				payload := map[string]json.RawMessage{}
				if err := json.Unmarshal([]byte(row.DataJSON), &payload); err != nil {
					return err
				}
				encoded := json.RawMessage(strconv.FormatUint(sequence, 10))
				if string(payload["_legacy_ip_order"]) == string(encoded) {
					continue
				}
				if apply {
					payload["_legacy_ip_order"] = encoded
					value, err := json.Marshal(payload)
					if err != nil {
						return err
					}
					if err := tx.Model(&resourceRow{}).Where("id = ?", row.ID).UpdateColumn("data_json", string(value)).Error; err != nil {
						return err
					}
				}
				count++
			}
		}
		return nil
	})
	return count, err
}

// ReconcileLegacyReinstallQuota restores omitted settings for imported VMs.
// Instances that have since used OpenQZ keep their newer usage counters.
func ReconcileLegacyReinstallQuota(ctx context.Context, path string, tables map[string][]map[string]string, apply bool) (int, error) {
	source, ok := tables["host_vps"]
	if !ok {
		return 0, errors.New("snapshot missing table host_vps")
	}
	db, closeDB, err := openOfflineSQLite(path, apply)
	if err != nil {
		return 0, err
	}
	defer closeDB()
	count := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, old := range source {
			limit, used, day := legacyqz.ReinstallQuota(old)
			if limit == nil {
				continue
			}
			id, err := resolveIdentityAlias(tx, "instance", legacyqz.ID("instance", old["id"]))
			if errors.Is(err, master.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			var row instanceRow
			err = tx.Select("id", "reinstall_limit", "reinstall_used", "reinstall_day").
				Where("id = ? AND name = ?", id, strings.TrimSpace(old["host_name"])).Take(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && row.ReinstallLimit != nil {
				continue
			}
			if err != nil {
				return err
			}
			if apply {
				if row.ReinstallDay > day {
					day, used = row.ReinstallDay, row.ReinstallUsed
				} else if row.ReinstallDay == day {
					used = max(used, row.ReinstallUsed)
				}
				if err := tx.Model(&instanceRow{}).Where("id = ?", row.ID).UpdateColumns(
					map[string]any{"reinstall_limit": *limit, "reinstall_used": used, "reinstall_day": day}).Error; err != nil {
					return err
				}
			}
			count++
		}
		return nil
	})
	return count, err
}
