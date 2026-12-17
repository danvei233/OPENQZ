package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

type identityEntity struct {
	table, kind string
}

var numericEntities = []identityEntity{
	{"openqz_admins", "admin"}, {"openqz_roles", "role"},
	{"openqz_resources", "resource"}, {"openqz_nodes", "node"},
	{"openqz_customers", "customer"}, {"openqz_instances", "instance"},
	{"openqz_tasks", "task"}, {"openqz_audit_logs", "audit"},
	{"openqz_recovery_points", "recovery"}, {"openqz_network_rules", "rule"},
}

var numericReferences = map[string]map[string]string{
	"openqz_instances":            {"node_id": "node", "customer_id": "customer", "busy_task": "task"},
	"openqz_tasks":                {"instance_id": "instance", "source_node_id": "node", "target_node_id": "node", "recovery_point_id": "recovery"},
	"openqz_sessions":             {"instance_id": "instance"},
	"openqz_recovery_points":      {"instance_id": "instance", "source_node_id": "node"},
	"openqz_ip_claims":            {"instance_id": "instance", "task_id": "task"},
	"openqz_network_rules":        {"instance_id": "instance", "node_id": "node", "task_id": "task"},
	"openqz_network_rule_claims":  {"rule_id": "rule"},
	"network_plan_rows":           {"id": "task"},
	"openqz_network_rule_reapply": {"id": "task"},
}

type migrationIDs struct {
	tx    *gorm.DB
	cache map[string]map[string]string
	next  int64
}

func newMigrationIDs(tx *gorm.DB) (*migrationIDs, error) {
	var counter identityCounterRow
	if err := tx.Where("name = ?", "business").Take(&counter).Error; err != nil {
		return nil, err
	}
	return &migrationIDs{tx: tx, cache: map[string]map[string]string{}, next: counter.Next}, nil
}

func (m *migrationIDs) keep(id string) {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil && master.ValidBusinessID(id) && n >= m.next {
		m.next = n + 1
	}
}

func (m *migrationIDs) put(kind, key, id string) error {
	if m.cache[kind] == nil {
		m.cache[kind] = map[string]string{}
	}
	m.cache[kind][key] = id
	value, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return err
	}
	return m.tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identityAliasRow{Kind: kind, Legacy: key, ID: value}).Error
}

func (m *migrationIDs) id(kind, id string) (string, error) {
	if id == "" || (id == "0" && kind != "admin") {
		return "", nil
	}
	if result := m.cache[kind][id]; result != "" {
		return result, nil
	}
	if master.ValidBusinessID(id) && kind != "admin" {
		return id, nil
	}
	result, err := resolveIdentityAlias(m.tx, kind, id)
	if err == nil {
		if m.cache[kind] == nil {
			m.cache[kind] = map[string]string{}
		}
		m.cache[kind][id] = result
		return result, nil
	}
	if !errors.Is(err, master.ErrNotFound) {
		return "", err
	}
	if m.next > master.MaxBusinessID {
		return "", fmt.Errorf("business identifier sequence exhausted")
	}
	result = strconv.FormatInt(m.next, 10)
	m.next++
	return result, m.put(kind, id, result)
}

func (m *migrationIDs) flush() error {
	return m.tx.Model(&identityCounterRow{}).Where("name = ?", "business").UpdateColumn("next_id", m.next).Error
}

func (m *migrationIDs) field(data map[string]any, key, kind string) error {
	original, ok := data[key].(string)
	if !ok || original == "" || original == "0" {
		return nil
	}
	value, err := m.id(kind, original)
	if err == nil {
		data[key] = value
	}
	return err
}

func (m *migrationIDs) options(data map[string]any) error {
	for key, kind := range map[string]string{"line_id": "lines", "area_id": "areas", "ip_pool_id": "ip-pools"} {
		if err := m.field(data, key, kind); err != nil {
			return err
		}
	}
	return nil
}

func (m *migrationIDs) network(data map[string]any) error {
	options, _ := data["_qz_creation_options"].(map[string]any)
	return m.options(options)
}

func (m *migrationIDs) resource(data map[string]any) error {
	for key, kind := range map[string]string{"areaId": "areas", "poolId": "ip-pools", "lineId": "lines", "instanceId": "instance", "pendingTask": "task"} {
		if err := m.field(data, key, kind); err != nil {
			return err
		}
	}
	switch values := data["imageIds"].(type) {
	case []any:
		for i, item := range values {
			if id, ok := item.(string); ok {
				value, err := m.id("images", id)
				if err != nil {
					return err
				}
				values[i] = value
			}
		}
	case []string:
		if err := m.list("images", values); err != nil {
			return err
		}
	}
	return nil
}

func (m *migrationIDs) list(kind string, values []string) error {
	for i := range values {
		id, err := m.id(kind, values[i])
		if err != nil {
			return err
		}
		values[i] = id
	}
	return nil
}

func (m *migrationIDs) task(task *master.Task) error {
	for kind, values := range map[string][]*string{
		"task": {&task.ID}, "instance": {&task.InstanceID},
		"node": {&task.SourceNodeID, &task.TargetNodeID}, "recovery": {&task.RecoveryPointID},
	} {
		for _, value := range values {
			id, err := m.id(kind, *value)
			if err != nil {
				return err
			}
			*value = id
		}
	}
	return nil
}

func (m *migrationIDs) location(location *master.RuleLocation) error {
	var err error
	location.NodeID, err = m.id("node", location.NodeID)
	return err
}

func (m *migrationIDs) rule(rule *master.InstanceNetworkRule) error {
	var err error
	if rule.ID, err = m.id("rule", rule.ID); err != nil {
		return err
	}
	if rule.InstanceID, err = m.id("instance", rule.InstanceID); err != nil {
		return err
	}
	if rule.TaskID, err = m.id("task", rule.TaskID); err != nil {
		return err
	}
	if rule.NodeID, err = m.id("node", rule.NodeID); err != nil {
		return err
	}
	return m.location(&rule.Location)
}

func migrateJSON[T any](raw string, transform func(*T) error) (string, error) {
	if raw == "" {
		return raw, nil
	}
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return "", err
	}
	if err := transform(&value); err != nil {
		return "", err
	}
	data, err := json.Marshal(value)
	return string(data), err
}

// The SQL primary keys use integers; JSON snapshots retain decimal strings
// internally because they are decoded by existing operational code.
func migrationMap(raw string, transform func(map[string]any) error) (string, error) {
	return migrateJSON(raw, func(data *map[string]any) error { return transform(*data) })
}

func (m *migrationIDs) rewritePayloads(s *Store) error {
	tx := m.tx
	if tx.Migrator().HasTable(&nodeRow{}) {
		var rows []nodeRow
		if err := tx.Unscoped().Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			id, err := m.id("node", row.ID)
			if err != nil {
				return err
			}
			var values = map[string]any{}
			if row.Secret != "" && id != row.ID {
				password, err := s.decrypt(row.ID, row.Secret)
				if err != nil {
					return fmt.Errorf("decrypt node %q during identifier conversion: %w", row.ID, err)
				}
				values["secret"], err = s.encrypt(id, password)
				if err != nil {
					return err
				}
			}
			if row.OptionsJSON != "" {
				values["options_json"], err = migrationMap(row.OptionsJSON, m.options)
				if err != nil {
					return err
				}
			}
			if len(values) > 0 {
				if err := tx.Model(&nodeRow{}).Where("id = ?", row.ID).UpdateColumns(values).Error; err != nil {
					return err
				}
			}
		}
	}
	if tx.Migrator().HasTable(&taskRow{}) {
		var rows []taskRow
		if err := tx.Unscoped().Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			id, err := m.id("task", row.ID)
			if err != nil {
				return err
			}
			instance, err := m.id("instance", row.InstanceID)
			if err != nil {
				return err
			}
			values := map[string]any{}
			// An existing request may have dispatched its original ID as the
			// callback key, even when that ID already happens to be a number.
			if row.CallbackKey == "" && row.ID != "" && row.ID != "0" && (row.ID != id || row.State == "pending" || row.State == "unknown") {
				values["callback_key"] = row.ID
			}
			if row.PendingSystemSecret != "" && (id != row.ID || instance != row.InstanceID) {
				password, err := s.decrypt("task-system/"+row.ID+"/"+row.InstanceID, row.PendingSystemSecret)
				if err != nil {
					return fmt.Errorf("decrypt pending system credential for task %q: %w", row.ID, err)
				}
				values["pending_system_secret"], err = s.encrypt("task-system/"+id+"/"+instance, password)
				if err != nil {
					return err
				}
			}
			if row.TargetOptionsJSON != "" {
				values["target_options_json"], err = migrationMap(row.TargetOptionsJSON, m.options)
				if err != nil {
					return err
				}
			}
			if row.NextNetworkJSON != "" {
				values["next_network_json"], err = migrationMap(row.NextNetworkJSON, m.network)
				if err != nil {
					return err
				}
			}
			if len(values) > 0 {
				if err := tx.Model(&taskRow{}).Where("id = ?", row.ID).UpdateColumns(values).Error; err != nil {
					return err
				}
			}
		}
	}
	if err := m.rewriteResources(); err != nil {
		return err
	}
	if err := m.rewriteRules(); err != nil {
		return err
	}
	return m.rewriteSavedState()
}

func (m *migrationIDs) rewriteResources() error {
	if !m.tx.Migrator().HasTable(&resourceRow{}) {
		return nil
	}
	var rows []resourceRow
	if err := m.tx.Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		value, err := migrationMap(row.DataJSON, m.resource)
		if err != nil {
			return err
		}
		if value != row.DataJSON {
			if err := m.tx.Model(&resourceRow{}).Where("id = ?", row.ID).UpdateColumn("data_json", value).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *migrationIDs) rewriteRules() error {
	if !m.tx.Migrator().HasTable(&networkRuleRow{}) {
		return nil
	}
	var rows []networkRuleRow
	if err := m.tx.Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		rule, err := row.domain()
		if err != nil {
			return err
		}
		old := rule
		if err := m.rule(&rule); err != nil {
			return err
		}
		if rule.Rule.LegacySystem && rule.Rule.Kind == "port" && rule.InstanceID != old.InstanceID {
			sum := sha256.Sum256([]byte("nat-system-port/" + old.InstanceID + "/" + rule.Rule.DestinationPort))
			if old.ID == hex.EncodeToString(sum[:16]) {
				if err := m.put("nat-system-port", rule.InstanceID+"/"+rule.Rule.DestinationPort, rule.ID); err != nil {
					return err
				}
			}
		}
		values := map[string]any{}
		if row.LocationJSON != "" && rule.Location != old.Location {
			data, err := json.Marshal(rule.Location)
			if err != nil {
				return err
			}
			values["location_json"] = string(data)
		}
		if rule.Rule.Kind == "firewall" && rule.InstanceID != old.InstanceID {
			key := networkRuleClaim(rule.Location.Apply(master.Node{}), rule.InstanceID, rule.Rule)
			values["claim_key"] = key
			if m.tx.Migrator().HasTable(&networkRuleClaimRow{}) {
				if err := m.tx.Model(&networkRuleClaimRow{}).Where("claim_key = ? AND rule_id = ?", row.ClaimKey, row.ID).UpdateColumn("claim_key", key).Error; err != nil {
					return err
				}
			}
		}
		if len(values) != 0 {
			if err := m.tx.Model(&networkRuleRow{}).Where("id = ?", row.ID).UpdateColumns(values).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func rewriteJSONColumn(tx *gorm.DB, name, key, column string, transform func(string) (string, error)) error {
	if !tx.Migrator().HasTable(name) || !hasIdentityColumn(tx, name, column) {
		return nil
	}
	var rows []struct{ RowKey, Payload string }
	if err := tx.Table(name).Select(key + " AS row_key, " + column + " AS payload").Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		next, err := transform(row.Payload)
		if err != nil {
			return fmt.Errorf("convert %s.%s: %w", name, column, err)
		}
		if next != row.Payload {
			if err := tx.Table(name).Where(key+" = ?", row.RowKey).UpdateColumn(column, next).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *migrationIDs) rewriteSavedState() error {
	tx := m.tx
	if err := rewriteJSONColumn(tx, "openqz_admins", "username", "role_ids_json", func(raw string) (string, error) {
		return migrateJSON(raw, func(ids *[]string) error { return m.list("role", *ids) })
	}); err != nil {
		return err
	}
	if err := rewriteJSONColumn(tx, "openqz_instances", "id", "network_json", func(raw string) (string, error) {
		return migrationMap(raw, m.network)
	}); err != nil {
		return err
	}
	if tx.Migrator().HasTable(&settingRow{}) {
		var row settingRow
		if err := tx.Where(&settingRow{Key: "expiry"}).Take(&row).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if row.ValueJSON != "" {
			value, err := migrateJSON(row.ValueJSON, func(settings *master.ExpirySettings) error {
				for i := range settings.Rules {
					id, err := m.id("node", settings.Rules[i].NodeID)
					if err != nil {
						return err
					}
					settings.Rules[i].NodeID = id
				}
				return nil
			})
			if err != nil {
				return err
			}
			if err := tx.Model(&row).UpdateColumn("value_json", value).Error; err != nil {
				return err
			}
		}
	}
	if err := rewriteJSONColumn(tx, "network_plan_rows", "id", "plan_json", func(raw string) (string, error) {
		return migrateJSON(raw, func(plan *master.NetworkPlan) error {
			if err := m.task(&plan.Task); err != nil {
				return err
			}
			if err := m.network(plan.Network); err != nil {
				return err
			}
			for i := range plan.Changes {
				change := &plan.Changes[i]
				id, err := m.id("public-ips", change.ID)
				if err != nil {
					return err
				}
				change.ID = id
				for _, data := range []map[string]any{change.Before, change.After} {
					if err := m.field(data, "id", "public-ips"); err != nil {
						return err
					}
					if err := m.resource(data); err != nil {
						return err
					}
				}
			}
			return nil
		})
	}); err != nil {
		return err
	}
	return rewriteJSONColumn(tx, "openqz_network_rule_reapply", "id", "plan_json", func(raw string) (string, error) {
		return migrateJSON(raw, func(plan *master.NetworkRuleReapplyPlan) error {
			if err := m.task(&plan.Task); err != nil {
				return err
			}
			if err := m.rule(&plan.Source); err != nil {
				return err
			}
			if err := m.location(&plan.SourceLocation); err != nil {
				return err
			}
			return m.location(&plan.Target)
		})
	})
}

func (s *Store) convertIdentityRows(tx *gorm.DB) error {
	m, err := newMigrationIDs(tx)
	if err != nil {
		return err
	}
	type entityID struct{ ID, Kind, Username string }
	byTable := map[string][]entityID{}
	for _, entity := range numericEntities {
		if !tx.Migrator().HasTable(entity.table) {
			continue
		}
		selectColumns := "id"
		if entity.kind == "resource" {
			selectColumns += ", kind"
		} else if entity.kind == "admin" {
			selectColumns += ", username"
		}
		var rows []entityID
		if err := tx.Table(entity.table).Select(selectColumns).Order(selectColumns).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			m.keep(row.ID)
		}
		byTable[entity.table] = rows
	}
	for table, columns := range numericReferences {
		for column := range columns {
			if !tx.Migrator().HasTable(table) || !hasIdentityColumn(tx, table, column) {
				continue
			}
			var values []string
			if err := tx.Table(table).Where(column+" IS NOT NULL").Distinct(column).Pluck(column, &values).Error; err != nil {
				return err
			}
			for _, value := range values {
				m.keep(value)
			}
		}
	}
	for _, entity := range numericEntities {
		for _, row := range byTable[entity.table] {
			key, kind := row.ID, entity.kind
			if kind == "admin" {
				if master.ValidBusinessID(row.ID) {
					if err := m.put("admin", row.Username, row.ID); err != nil {
						return err
					}
					continue
				}
				key = row.Username
			} else if kind == "resource" {
				kind = row.Kind
			}
			if _, err := m.id(kind, key); err != nil {
				return err
			}
		}
	}
	if err := m.rewritePayloads(s); err != nil {
		return err
	}
	if tx.Migrator().HasTable(&sessionRow{}) {
		var rows []sessionRow
		if err := tx.Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			kind := row.Kind
			if kind == master.AdminEmbedPrincipal {
				kind = "admin"
			}
			id, err := m.id(kind, row.Subject)
			if err != nil {
				return err
			}
			values := map[string]any{"subject_id": dbID(id)}
			if kind == "instance" || kind == "customer" {
				values["subject"] = id
			}
			if err := tx.Model(&sessionRow{}).Where("hash = ?", row.Hash).UpdateColumns(values).Error; err != nil {
				return err
			}
		}
	}
	for table, columns := range numericReferences {
		if !tx.Migrator().HasTable(table) {
			continue
		}
		for column, kind := range columns {
			if !hasIdentityColumn(tx, table, column) {
				continue
			}
			var values []string
			if err := tx.Table(table).Where(column+" IS NOT NULL").Distinct(column).Pluck(column, &values).Error; err != nil {
				return err
			}
			for _, old := range values {
				id, err := m.id(kind, old)
				if err != nil {
					return err
				}
				id = dbID(id)
				if id != old {
					if err := tx.Table(table).Where(column+" = ?", old).UpdateColumn(column, id).Error; err != nil {
						return err
					}
				}
			}
		}
	}
	for _, entity := range numericEntities {
		for _, row := range byTable[entity.table] {
			filter, key := "id", row.ID
			kind := entity.kind
			if kind == "admin" {
				filter, key = "username", row.Username
			} else if kind == "resource" {
				kind = row.Kind
			}
			value, err := m.id(kind, key)
			if err != nil {
				return err
			}
			if row.ID != value {
				if err := tx.Table(entity.table).Where(filter+" = ?", key).UpdateColumn("id", value).Error; err != nil {
					return err
				}
			}
		}
	}
	return m.flush()
}

func hasIdentityColumn(db *gorm.DB, table, column string) bool {
	if db.Dialector.Name() != "sqlite" {
		return db.Migrator().HasColumn(table, column)
	}
	var found int64
	db.Raw("SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?", table, column).Scan(&found)
	return found != 0
}

func (s *Store) upgradeNumericIDs() error {
	if err := initIdentityStorage(s.db); err != nil {
		return err
	}
	if s.db.Dialector.Name() == "sqlite" {
		return s.upgradeSQLiteNumericIDs()
	}
	return s.upgradeServerNumericIDs(context.Background())
}
