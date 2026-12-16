package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

type LegacyPortRepair struct {
	RuleID  string `json:"ruleId"`
	Outcome string `json:"outcome"`
}

// ReconcileLegacyPorts compares archived legacy port records with an existing
// SQLite database. It opens the file without migrating its schema or reading
// node secrets. Apply updates eligible rows and reservations in one transaction.
func ReconcileLegacyPorts(ctx context.Context, path string, tables map[string][]map[string]string, apply bool) ([]LegacyPortRepair, error) {
	sources, err := legacyqz.ArchivedPortSources(tables)
	if err != nil {
		return nil, err
	}
	db, closeDB, err := openOfflineSQLite(path, apply)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	rows := make([]LegacyPortRepair, 0, len(sources))
	archiveClaims := map[string]int{}
	for _, source := range sources {
		for _, key := range locationNetworkRuleClaims(source.Current.Location, source.Current.InstanceID, source.Current.Rule) {
			archiveClaims[key]++
		}
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, source := range sources {
			outcome, err := repairLegacyPort(tx, source, apply, archiveClaims)
			if err != nil {
				return fmt.Errorf("port rule %s: %w", source.Previous.ID, err)
			}
			rows = append(rows, LegacyPortRepair{RuleID: source.Previous.ID, Outcome: outcome})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func openOfflineSQLite(path string, apply bool) (*gorm.DB, func() error, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("target must be an existing SQLite database file")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	sqlitePath := filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" && !strings.HasPrefix(sqlitePath, "/") {
		sqlitePath = "/" + sqlitePath
	}
	target := url.URL{Scheme: "file", Path: sqlitePath, RawQuery: "mode=ro"}
	if apply {
		target.RawQuery = "mode=rw&_txlock=immediate"
	}
	db, err := gorm.Open(sqlite.Open(target.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	return db, sqlDB.Close, nil
}

func legacyImportPrimaryClaim(rule master.InstanceNetworkRule) string {
	location := rule.Location
	if location.LegacyPort {
		location.ForwardURL = location.LegacyPortPreviousURL
	}
	return networkRuleClaim(location.Apply(master.Node{}), rule.InstanceID, rule.Rule)
}

func repairLegacyPort(tx *gorm.DB, source legacyqz.PortSource, apply bool, archiveClaims map[string]int) (string, error) {
	previous, current := source.Previous, source.Current
	if current.State != "ready" {
		return "unverified_source", nil
	}
	keys := locationNetworkRuleClaims(current.Location, current.InstanceID, current.Rule)
	if slices.ContainsFunc(keys, func(claim string) bool { return archiveClaims[claim] > 1 }) {
		return "claim_conflict", nil
	}
	for kind, ids := range map[string][]*string{
		"rule":     {&previous.ID, &current.ID},
		"instance": {&previous.InstanceID, &current.InstanceID},
		"node":     {&source.Node.ID, &previous.NodeID, &current.NodeID, &previous.Location.NodeID, &current.Location.NodeID},
	} {
		for _, id := range ids {
			resolved, err := resolveOrOriginal(tx, kind, *id)
			if err != nil {
				return "", err
			}
			*id = resolved
		}
	}
	var row networkRuleRow
	if err := tx.First(&row, "id = ?", previous.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "not_found", nil
		}
		return "", err
	}
	stored, err := row.domain()
	if err != nil {
		return "", err
	}
	if stored == current {
		return "already_current", nil
	}
	oldKey := networkRuleClaim(previous.Location.Apply(source.Node), previous.InstanceID, previous.Rule)
	if row.Kind != "port" || row.PreviousState != "" || row.ClaimKey != oldKey || stored != previous {
		return "rule_changed", nil
	}
	var instance instanceRow
	if err := tx.Select("id", "name", "node_id", "busy_task", "expiry_status", "network_json").First(&instance, "id = ?", previous.InstanceID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "instance_changed", nil
		}
		return "", err
	}
	addresses, err := networkAddresses(decode(instance.NetworkJSON))
	if err != nil || instance.Name != source.InstanceName || instance.NodeID != source.Node.ID ||
		publicID(instance.BusyTask) != "" || instance.ExpiryStatus != "" || !slices.Contains(addresses, current.Rule.DestinationIP) {
		return "instance_changed", nil
	}
	var node nodeRow
	if err := tx.Select("id", "type", "url", "options_json").First(&node, "id = ?", source.Node.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "node_changed", nil
		}
		return "", err
	}
	actualNode := master.Node{ID: node.ID, Type: node.Type, URL: node.URL, Options: decode(node.OptionsJSON)}
	if master.NetworkRuleLocation(actualNode) != master.NetworkRuleLocation(source.Node) {
		return "node_changed", nil
	}
	var occupied []networkRuleClaimRow
	if err := tx.Where("claim_key IN ?", keys).Find(&occupied).Error; err != nil {
		return "", err
	}
	if !slices.ContainsFunc(occupied, func(claim networkRuleClaimRow) bool { return claim.ClaimKey == oldKey && claim.RuleID == row.ID }) {
		return "claim_changed", nil
	}
	for _, claim := range occupied {
		if claim.RuleID != row.ID {
			return "claim_conflict", nil
		}
	}
	for _, key := range keys {
		if apply && !slices.ContainsFunc(occupied, func(claim networkRuleClaimRow) bool { return claim.ClaimKey == key }) {
			if err := tx.Create(&networkRuleClaimRow{ClaimKey: key, RuleID: row.ID}).Error; err != nil {
				return "", err
			}
		}
	}
	if !apply {
		return "would_repair", nil
	}
	rule, err := json.Marshal(current.Rule)
	if err != nil {
		return "", err
	}
	location, err := json.Marshal(current.Location)
	if err != nil {
		return "", err
	}
	err = changed(tx.Model(&networkRuleRow{}).Where("id = ?", row.ID).Updates(map[string]any{
		"claim_key": keys[0], "rule_json": string(rule), "location_json": string(location), "state": current.State, "message": current.Message,
	}), master.ErrConflict)
	return "repaired", err
}
