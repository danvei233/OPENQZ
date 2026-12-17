package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"gorm.io/gorm"
	"openqz/internal/legacyqz"
)

const legacyImportMarker = "legacy_import_v1"

// ImportLegacyMaster opens an existing installation without running schema
// upgrades or startup backfills. Preview only writes to a disposable database.
func ImportLegacyMaster(ctx context.Context, driver, dsn string, key []byte, batch legacyqz.Batch, report *legacyqz.Report, apply bool) error {
	if driver == "sqlite" {
		if strings.HasPrefix(dsn, "file:") || strings.Contains(dsn, "?") || dsn == ":memory:" {
			return errors.New("legacy import requires a plain SQLite file path")
		}
		path, err := filepath.Abs(dsn)
		if err != nil {
			return err
		}
		mode := "mode=ro"
		if apply {
			mode = "mode=rw"
		}
		path = filepath.ToSlash(path)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		dsn = (&url.URL{Scheme: "file", Path: path, RawQuery: mode}).String()
	}
	db, err := openConnection(driver, dsn, key)
	if err != nil {
		return fmt.Errorf("cannot connect to installed %s database; check configuration", driver)
	}
	defer db.Close()
	if apply {
		report.Mode = "apply"
		return db.importLegacy(ctx, batch, report, true)
	}
	report.Mode = "dry-run"
	if err := db.checkLegacyDestination(ctx, batch, true); err != nil {
		return err
	}
	preview, err := Open("sqlite", ":memory:", key)
	if err != nil {
		return err
	}
	defer preview.Close()
	return preview.ImportLegacy(ctx, batch, report)
}

func (s *Store) checkLegacyDestination(ctx context.Context, batch legacyqz.Batch, installed bool) error {
	db := s.db.WithContext(ctx)
	var marker int64
	if err := db.Model(&settingRow{}).Where(&settingRow{Key: legacyImportMarker}).Count(&marker).Error; err != nil {
		return err
	}
	if marker > 0 {
		return errors.New("legacy import already completed on this destination")
	}
	for _, table := range []any{
		&nodeRow{}, &instanceRow{}, &customerRow{}, &roleRow{}, &taskRow{}, &recoveryPointRow{},
		&networkRuleRow{}, &networkRuleClaimRow{}, &ipClaimRow{}, &networkRuleReapplyRow{},
		&monitorSampleRow{}, &networkPlanRow{},
	} {
		var count int64
		if err := db.Unscoped().Model(table).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("legacy import requires an empty master: %T contains %d rows", table, count)
		}
	}
	tables, err := db.Migrator().GetTables()
	if err != nil {
		return err
	}
	for _, table := range []string{"controller_hosts", "controller_tasks", "controller_enrollments", "controller_heartbeats"} {
		if slices.Contains(tables, table) {
			var count int64
			if err := db.Table(table).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return fmt.Errorf("legacy import requires an empty master: %s contains %d rows", table, count)
			}
		}
	}
	var admins []adminRow
	if err := db.Unscoped().Limit(2).Find(&admins).Error; err != nil {
		return err
	}
	if installed {
		if len(admins) != 1 || !admins[0].Super || admins[0].Disabled || admins[0].ArchivedAt.Valid ||
			len(batch.Admins)+len(batch.Roles) != 0 {
			return errors.New("expected only the active /install administrator")
		}
	} else if len(admins) != 0 {
		return errors.New("legacy import requires an empty destination database")
	}
	expiry, err := s.ExpirySettings(ctx)
	if err != nil {
		return err
	}
	if expiry.Enabled || len(expiry.Rules) != 0 {
		return errors.New("destination already has an expiry policy")
	}
	var resources []resourceRow
	if err := db.Limit(2).Find(&resources).Error; err != nil {
		return err
	}
	if len(resources) == 0 {
		return nil
	}
	r := resources[0]
	if !installed || len(resources) != 1 || r.Kind != "products" || decode(r.DataJSON)["provisioningDefault"] != true {
		return errors.New("legacy import requires an empty master: destination already has resources")
	}
	for _, item := range batch.Resources {
		if item.Kind == r.Kind && strings.EqualFold(resourceIdentity(item.Kind, item.Data), r.Identity) {
			return errors.New("legacy product conflicts with the /install provisioning template")
		}
	}
	return nil
}

func verifyLegacyImport(tx *gorm.DB, batch legacyqz.Batch, report *legacyqz.Report) error {
	for _, check := range []struct {
		model any
		where string
		want  int
	}{
		{&nodeRow{}, "", len(batch.Nodes)},
		{&customerRow{}, "", len(batch.Customers)},
		{&instanceRow{}, "busy_task = 0 AND controller_host_id = 0 AND controller_instance_id = 0 AND controller_binding_key IS NULL", len(batch.Instances)},
		{&taskRow{}, "action = 'create' AND state = 'succeeded'", len(batch.Tasks)},
		{&networkRuleRow{}, "", report.Imported["network_rules"]},
		{&recoveryPointRow{}, "", len(batch.Recovery)},
	} {
		var count int64
		if err := tx.Model(check.model).Where(check.where).Count(&count).Error; err != nil {
			return err
		}
		if int(count) != check.want {
			return fmt.Errorf("legacy verification failed for %T: got %d, expected %d", check.model, count, check.want)
		}
	}
	return nil
}
