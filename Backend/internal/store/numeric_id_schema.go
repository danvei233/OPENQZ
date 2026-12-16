package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func identityColumns() map[string]map[string]string {
	tables := map[string]map[string]string{}
	for table, refs := range numericReferences {
		tables[table] = map[string]string{}
		for col := range refs {
			tables[table][col] = "DEFAULT 0"
		}
	}
	for _, entity := range numericEntities {
		if tables[entity.table] == nil {
			tables[entity.table] = map[string]string{}
		}
		tables[entity.table]["id"] = ""
	}
	tables["openqz_sessions"]["subject_id"] = "DEFAULT 0"
	for _, col := range []struct{ table, name string }{
		{"openqz_instances", "node_id"}, {"openqz_tasks", "instance_id"},
		{"openqz_recovery_points", "instance_id"}, {"openqz_ip_claims", "instance_id"},
		{"openqz_network_rules", "instance_id"}, {"openqz_network_rule_claims", "rule_id"},
		{"network_plan_rows", "id"}, {"openqz_network_rule_reapply", "id"},
	} {
		tables[col.table][col.name] = ""
	}
	return tables
}

func ensureIdentityMarkerTable(db *gorm.DB) error { return db.AutoMigrate(&settingRow{}) }

func identityVersionApplied(tx *gorm.DB) (bool, error) {
	var marker settingRow
	err := tx.Where(&settingRow{Key: numericIdentityVersion}).Take(&marker).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func writeIdentityVersion(tx *gorm.DB) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&settingRow{Key: numericIdentityVersion, ValueJSON: "true"}).Error
}

func ensureIdentityColumns(tx *gorm.DB) error {
	for _, col := range []struct{ table, name, definition string }{
		{"openqz_admins", "id", "BIGINT"},
		{"openqz_tasks", "callback_key", "VARCHAR(32)"},
		{"openqz_sessions", "subject_id", "BIGINT DEFAULT 0"},
	} {
		if tx.Migrator().HasTable(col.table) && !hasIdentityColumn(tx, col.table, col.name) {
			if err := tx.Exec("ALTER TABLE " + col.table + " ADD COLUMN " + col.name + " " + col.definition).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) upgradeSQLiteNumericIDs() error {
	return s.db.Connection(func(db *gorm.DB) (result error) {
		db = db.Session(&gorm.Session{NewDB: true})
		var fkEnabled int
		if err := db.Raw("PRAGMA foreign_keys").Scan(&fkEnabled).Error; err != nil {
			return err
		}
		if fkEnabled != 0 {
			// SQLite only changes this setting outside an active transaction.
			// The same connection is pinned for the whole rebuild.
			if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
				return err
			}
			defer func() {
				result = errors.Join(result, db.Exec("PRAGMA foreign_keys = ON").Error)
			}()
		}
		if err := ensureIdentityMarkerTable(db); err != nil {
			return err
		}
		var legacyAlter int
		if err := db.Raw("PRAGMA legacy_alter_table").Scan(&legacyAlter).Error; err != nil {
			return err
		}
		if legacyAlter == 0 {
			// Preserve references in views and foreign keys across the temporary
			// gap between dropping the original table and renaming its copy.
			if err := db.Exec("PRAGMA legacy_alter_table = ON").Error; err != nil {
				return err
			}
			defer func() {
				result = errors.Join(result, db.Exec("PRAGMA legacy_alter_table = OFF").Error)
			}()
		}
		return db.Transaction(func(tx *gorm.DB) error {
			if err := lockBusinessCounter(tx); err != nil {
				return err
			}
			done, err := identityVersionApplied(tx)
			if err != nil || done {
				return err
			}
			if err := ensureIdentityColumns(tx); err != nil {
				return err
			}
			triggers, err := suspendSQLiteIdentityTriggers(tx)
			if err != nil {
				return fmt.Errorf("suspend identity triggers: %w", err)
			}
			if err := s.convertIdentityRows(tx); err != nil {
				return fmt.Errorf("convert business identifiers: %w", err)
			}
			for table, columns := range identityColumns() {
				if err := rebuildSQLiteIDTable(tx, table, columns); err != nil {
					return fmt.Errorf("convert schema %s: %w", table, err)
				}
			}
			for _, trigger := range triggers {
				if err := tx.Exec(trigger).Error; err != nil {
					return err
				}
			}
			if fkEnabled != 0 {
				var violations []struct{ Table string }
				if err := tx.Raw("PRAGMA foreign_key_check").Scan(&violations).Error; err != nil {
					return err
				}
				if len(violations) != 0 {
					return fmt.Errorf("foreign-key check found %d violations after identity migration", len(violations))
				}
			}
			return writeIdentityVersion(tx)
		})
	})
}

type databaseColumn struct {
	Name   string
	Type   string
	Hidden int
	PK     int
}

func suspendSQLiteIdentityTriggers(tx *gorm.DB) ([]string, error) {
	var triggers []struct{ Name, TableName, SQL string }
	if err := tx.Raw(`SELECT name, tbl_name AS table_name, sql FROM sqlite_master WHERE type = 'trigger' ORDER BY name`).Scan(&triggers).Error; err != nil {
		return nil, err
	}
	tables := identityColumns()
	var restore []string
	for _, trigger := range triggers {
		if tables[trigger.TableName] == nil && trigger.TableName != "openqz_settings" {
			continue
		}
		if err := tx.Exec("DROP TRIGGER " + sqliteIdent(trigger.Name)).Error; err != nil {
			return nil, err
		}
		restore = append(restore, trigger.SQL)
	}
	return restore, nil
}

func sqliteIdent(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

var sqliteColumnType = regexp.MustCompile(`(?i)^\s*((?:"(?:[^"]|"")*"|` + "`(?:[^`]|``)*`" + `|\[[^\]]*\]|[A-Za-z_][A-Za-z0-9_]*))\s+([a-z][a-z0-9_]*(?:\s*\([^)]*\))?)`)
var sqliteEmptyDefault = regexp.MustCompile(`(?i)\s+DEFAULT\s+(?:\(\s*''\s*\)|''|"")`)
var sqliteNullDefault = regexp.MustCompile(`(?i)\s+DEFAULT\s+(?:\(\s*NULL\s*\)|NULL)\b`)
var sqliteAdminTablePrimary = regexp.MustCompile(`(?i)^\s*(?:CONSTRAINT\s+(?:"[^"]*"|` + "`[^`]*`" + `|\[[^\]]*\]|\w+)\s+)?PRIMARY\s+KEY\s*\(\s*(?:"username"|` + "`username`" + `|\[username\]|username)\s*(?:ASC|DESC)?\s*\)\s*(?:ON\s+CONFLICT\s+\w+)?\s*$`)
var sqliteInlinePrimary = regexp.MustCompile(`(?i)\s+PRIMARY\s+KEY(?:\s+(?:ASC|DESC)\b)?(?:\s+ON\s+CONFLICT\s+\w+)?`)
var sqliteNotNull = regexp.MustCompile(`(?i)\bNOT\s+NULL\b`)

// Split a SQLite CREATE TABLE definition at top-level column separators.
// Quotes, comments and nested expressions can contain commas.
func sqliteDefinitions(body string) ([]string, error) {
	var out []string
	start, depth := 0, 0
	var quote byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			if c == quote {
				if quote != ']' && i+1 < len(body) && body[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '[':
			quote = ']'
		case '-':
			if i+1 < len(body) && body[i+1] == '-' {
				for i+1 < len(body) && body[i+1] != '\n' {
					i++
				}
			}
		case '/':
			if i+1 < len(body) && body[i+1] == '*' {
				end := strings.Index(body[i+2:], "*/")
				if end < 0 {
					return nil, fmt.Errorf("unterminated schema comment")
				}
				i += end + 3
			}
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, body[start:i])
				start = i + 1
			}
		}
	}
	if quote != 0 || depth != 0 {
		return nil, fmt.Errorf("unbalanced schema definition")
	}
	return append(out, body[start:]), nil
}

func rebuildSQLiteIDTable(tx *gorm.DB, table string, idColumns map[string]string) error {
	var ddl string
	if err := tx.Raw(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&ddl).Error; err != nil || ddl == "" {
		return err
	}
	var cols []databaseColumn
	if err := tx.Raw("SELECT name, type, hidden, pk FROM pragma_table_xinfo(?)", table).Scan(&cols).Error; err != nil {
		return err
	}
	target := map[string]string{}
	replaceAdminPK := false
	for _, col := range cols {
		if def, ok := idColumns[col.Name]; ok && !strings.Contains(strings.ToUpper(col.Type), "INT") {
			target[col.Name] = def
		}
		if table == "openqz_admins" && col.Name == "id" && col.PK == 0 {
			target[col.Name] = ""
			replaceAdminPK = true
		}
	}
	if len(target) == 0 {
		return nil
	}
	begin, end := strings.Index(ddl, "("), strings.LastIndex(ddl, ")")
	if begin < 0 || end <= begin {
		return fmt.Errorf("unrecognized table definition")
	}
	definitions, err := sqliteDefinitions(ddl[begin+1 : end])
	if err != nil {
		return err
	}
	converted := map[string]bool{}
	revised := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		if replaceAdminPK && sqliteAdminTablePrimary.MatchString(definition) {
			continue
		}
		match := sqliteColumnType.FindStringSubmatchIndex(definition)
		if match == nil {
			revised = append(revised, definition)
			continue
		}
		name := strings.Trim(definition[match[2]:match[3]], "\"`[]")
		if replaceAdminPK && name == "username" {
			rest := sqliteInlinePrimary.ReplaceAllString(definition[match[5]:], "")
			if !sqliteNotNull.MatchString(rest) {
				rest += " NOT NULL"
			}
			definition = definition[:match[5]] + rest
		}
		if def, ok := target[name]; ok {
			rest := definition[match[5]:]
			rest = sqliteEmptyDefault.ReplaceAllString(rest, "")
			rest = sqliteNullDefault.ReplaceAllString(rest, "")
			if def != "" && !strings.Contains(strings.ToUpper(rest), "DEFAULT") {
				rest += " " + def
			}
			if replaceAdminPK && name == "id" {
				rest += " PRIMARY KEY"
				if !sqliteNotNull.MatchString(rest) {
					rest += " NOT NULL"
				}
			}
			definition = definition[:match[4]] + "BIGINT" + rest
			converted[name] = true
		}
		revised = append(revised, definition)
	}
	if len(converted) != len(target) {
		return fmt.Errorf("some business identifier columns could not be parsed")
	}
	temporary := table + "_numeric_v1"
	if err := tx.Exec("CREATE TABLE " + sqliteIdent(temporary) + " (" + strings.Join(revised, ",") + ddl[end:]).Error; err != nil {
		return err
	}
	var auxiliary []string
	if err := tx.Raw(`SELECT sql FROM sqlite_master WHERE tbl_name = ? AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY type, name`, table).Scan(&auxiliary).Error; err != nil {
		return err
	}
	var names, expressions []string
	for _, col := range cols {
		if col.Hidden != 0 {
			continue
		}
		name := sqliteIdent(col.Name)
		expr := name
		if def, ok := target[col.Name]; ok {
			expr = "CAST(NULLIF(" + name + ", '') AS BIGINT)"
			if def != "" {
				expr = "COALESCE(" + expr + ", 0)"
			}
		}
		names = append(names, name)
		expressions = append(expressions, expr)
	}
	if err := tx.Exec("INSERT INTO " + sqliteIdent(temporary) + " (" + strings.Join(names, ",") + ") SELECT " +
		strings.Join(expressions, ",") + " FROM " + sqliteIdent(table)).Error; err != nil {
		return err
	}
	if err := tx.Exec("DROP TABLE " + sqliteIdent(table)).Error; err != nil {
		return err
	}
	if err := tx.Exec("ALTER TABLE " + sqliteIdent(temporary) + " RENAME TO " + sqliteIdent(table)).Error; err != nil {
		return err
	}
	if replaceAdminPK {
		if err := tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_openqz_admins_username ON openqz_admins (username)").Error; err != nil {
			return err
		}
	}
	for _, ddl := range auxiliary {
		if err := tx.Exec(ddl).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) upgradeServerNumericIDs(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	if err := ensureIdentityMarkerTable(db); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		done, err := identityVersionApplied(tx)
		if err != nil || done {
			return err
		}
		tables := identityColumns()
		existing := map[string][]string{}
		for table, targets := range tables {
			if !tx.Migrator().HasTable(table) {
				continue
			}
			columns, err := tx.Migrator().ColumnTypes(table)
			if err != nil {
				return err
			}
			for _, column := range columns {
				typ := strings.Map(unicode.ToUpper, column.DatabaseTypeName())
				if _, ok := targets[column.Name()]; ok && typ != "BIGINT" && typ != "INT8" {
					existing[table] = append(existing[table], column.Name())
				}
			}
		}
		if db.Dialector.Name() == "mysql" && len(existing) > 0 {
			return fmt.Errorf("existing MySQL string identifiers require an offline database conversion; database data was left intact")
		}
		if err := ensureIdentityColumns(tx); err != nil {
			return err
		}
		if err := s.convertIdentityRows(tx); err != nil {
			return err
		}
		for table, columns := range existing {
			for _, col := range columns {
				prefix := "ALTER TABLE " + table + " ALTER COLUMN " + col
				if err := tx.Exec(prefix + " DROP DEFAULT").Error; err != nil {
					return err
				}
				expression := "NULLIF(" + col + "::text, '')::bigint"
				if tables[table][col] != "" {
					expression = "COALESCE(" + expression + ", 0)"
				}
				if err := tx.Exec(prefix + " TYPE BIGINT USING " + expression).Error; err != nil {
					return err
				}
				if value := tables[table][col]; value != "" {
					if err := tx.Exec(prefix + " SET " + value).Error; err != nil {
						return err
					}
				}
			}
		}
		if db.Dialector.Name() == "postgres" {
			if err := migratePostgresAdminPrimaryKey(tx); err != nil {
				return err
			}
		}
		return writeIdentityVersion(tx)
	})
}

func migratePostgresAdminPrimaryKey(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&adminRow{}) {
		return nil
	}
	var keys []struct{ Name, ColumnName string }
	if err := tx.Raw(`SELECT c.conname AS name, a.attname AS column_name
		FROM pg_constraint c JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY(c.conkey)
		WHERE c.contype = 'p' AND c.conrelid = 'openqz_admins'::regclass`).Scan(&keys).Error; err != nil {
		return err
	}
	if len(keys) == 1 && keys[0].ColumnName == "id" {
		return nil
	}
	if len(keys) != 1 || keys[0].ColumnName != "username" {
		return fmt.Errorf("unexpected primary key on openqz_admins")
	}
	for _, ddl := range []string{
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_openqz_admins_username ON openqz_admins (username)",
		"ALTER TABLE openqz_admins DROP CONSTRAINT " + sqliteIdent(keys[0].Name),
		"ALTER TABLE openqz_admins ADD PRIMARY KEY (id)",
	} {
		if err := tx.Exec(ddl).Error; err != nil {
			return err
		}
	}
	return nil
}
