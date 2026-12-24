package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/domain"
	"openqz/internal/master"
)

type networkRuleRow struct {
	ID            string `gorm:"primaryKey;type:bigint"`
	InstanceID    string `gorm:"type:bigint;index;not null"`
	Kind          string `gorm:"size:16;index;not null"`
	ClaimKey      string `gorm:"size:64;uniqueIndex;not null"`
	RuleJSON      string `gorm:"type:text;not null"`
	State         string `gorm:"size:16;not null"`
	TaskID        string `gorm:"type:bigint;index;default:0"`
	NodeID        string `gorm:"type:bigint;index;default:0"`
	LocationJSON  string `gorm:"type:text"`
	Message       string `gorm:"size:1024"`
	PreviousState string `gorm:"size:24"`
}

type networkRuleClaimRow struct {
	ClaimKey string `gorm:"primaryKey;size:64"`
	RuleID   string `gorm:"type:bigint;index;not null"`
}

func (networkRuleClaimRow) TableName() string { return "openqz_network_rule_claims" }

func backfillNetworkRuleClaims(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []networkRuleRow
		if err := tx.Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			claim := networkRuleClaimRow{ClaimKey: row.ClaimKey, RuleID: row.ID}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim).Error; err != nil {
				return err
			}
			if row.Kind == "port" && row.LocationJSON != "" {
				rule, err := row.domain()
				if err != nil {
					return err
				}
				for _, key := range outletClaims(rule.Location, rule.Rule.SourcePort) {
					c := networkRuleClaimRow{ClaimKey: key, RuleID: row.ID}
					if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&c).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

func (networkRuleRow) TableName() string { return "openqz_network_rules" }
func (row networkRuleRow) domain() (master.InstanceNetworkRule, error) {
	result := master.InstanceNetworkRule{ID: row.ID, InstanceID: row.InstanceID, State: row.State, TaskID: publicID(row.TaskID), NodeID: publicID(row.NodeID), Message: row.Message}
	if row.LocationJSON != "" {
		if err := json.Unmarshal([]byte(row.LocationJSON), &result.Location); err != nil {
			return result, err
		}
	}
	err := json.Unmarshal([]byte(row.RuleJSON), &result.Rule)
	return result, err
}
func (s *Store) NetworkRules(ctx context.Context, instanceID string) ([]master.InstanceNetworkRule, error) {
	instanceID, err := s.ResolveID(ctx, "instance", instanceID)
	if err != nil {
		return nil, err
	}
	var rows []networkRuleRow
	if err := s.db.WithContext(ctx).Where("instance_id = ?", instanceID).Order("kind, id").Find(&rows).Error; err != nil {
		return nil, translate(err)
	}
	rules := make([]master.InstanceNetworkRule, 0, len(rows))
	for _, row := range rows {
		rule, err := row.domain()
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
func (s *Store) NetworkRule(ctx context.Context, instanceID, id string) (master.InstanceNetworkRule, error) {
	instanceID, err := s.ResolveID(ctx, "instance", instanceID)
	if err != nil {
		return master.InstanceNetworkRule{}, err
	}
	id, err = s.ResolveID(ctx, "rule", id)
	if err != nil {
		return master.InstanceNetworkRule{}, err
	}
	var row networkRuleRow
	if err := s.db.WithContext(ctx).Where("instance_id = ? AND id = ?", instanceID, id).First(&row).Error; err != nil {
		return master.InstanceNetworkRule{}, translate(err)
	}
	return row.domain()
}

// Only the internal destination changes. All listener claims, rule IDs and
// location aliases stay attached to the original row.
func finishReinstallLoginPort(tx *gorm.DB, t master.Task) error {
	change := t.ReinstallLoginRule
	var row networkRuleRow
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND instance_id = ? AND node_id = ? AND kind = ? AND state = ? AND task_id = 0",
			change.Previous.ID, t.InstanceID, change.Previous.NodeID, "port", "ready").Take(&row).Error
	if err != nil {
		return err
	}
	current, err := row.domain()
	if err != nil {
		return err
	}
	if !current.Rule.LegacySystem || current.Rule != change.Previous.Rule {
		return master.ErrConflict
	}
	current.Rule.Name, current.Rule.DestinationPort = change.Name, change.DestinationPort
	raw, err := json.Marshal(current.Rule)
	if err != nil {
		return err
	}
	return changed(tx.Model(&row).Update("rule_json", string(raw)), master.ErrConflict)
}

func networkRuleClaim(node master.Node, instanceID string, rule master.NetworkRule) string {
	endpoint := node.URL
	if (rule.Kind == "domain" && node.Type == "hyperv") || (rule.Kind == "port" && node.Type == "kvm") {
		if forwarding, _ := node.Options["forward_url"].(string); strings.TrimSpace(forwarding) != "" {
			endpoint = strings.TrimSpace(forwarding)
			if !strings.Contains(endpoint, "://") {
				endpoint = "http://" + endpoint
			}
			if parsed, err := url.Parse(endpoint); err == nil && parsed.Port() == "" {
				port := "8000"
				if rule.Kind == "port" {
					if source, err := url.Parse(node.URL); err == nil && source.Port() != "" {
						port = source.Port()
					}
				}
				parsed.Host = net.JoinHostPort(parsed.Hostname(), port)
				endpoint = parsed.String()
			}
		}
	}
	identity := "firewall/" + instanceID + "/" + rule.Name
	if rule.Kind == "port" {
		identity = "port/" + strings.ToLower(strings.TrimRight(endpoint, "/")) + "/" + rule.SourcePort
	}
	if rule.Kind == "domain" {
		identity = "domain/" + strings.ToLower(strings.TrimRight(endpoint, "/")) + "/" + rule.Domain
	}
	hash := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(hash[:])
}

// The public listener and its fixed rescue pair are exclusive regardless of
// the controller's API address, management port or transport protocol.
func outletClaims(location master.RuleLocation, port string) []string {
	endpoint := strings.TrimSpace(location.ForwardURL)
	if location.LegacyPortAllocatorURL != "" {
		endpoint = strings.TrimSpace(location.LegacyPortAllocatorURL)
	}
	if endpoint == "" {
		endpoint = strings.TrimSpace(location.URL)
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "http://" + endpoint
	}
	var keys []string
	add := func(name string) {
		sum := sha256.Sum256([]byte("outlet/" + strings.ToLower(name) + "/" + port))
		keys = append(keys, hex.EncodeToString(sum[:]))
	}
	if u, err := url.Parse(endpoint); err == nil && u.Hostname() != "" {
		host := strings.TrimSuffix(u.Hostname(), ".")
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
		add("host/" + host)
	}
	if pool := strings.TrimSpace(location.PortPool); pool != "" {
		add("pool/" + pool)
	}
	return keys
}

func checkPortPool(tx *gorm.DB, location master.RuleLocation) error {
	var current nodeRow
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id", "options_json").First(&current, "id = ?", location.NodeID).Error; err != nil {
		return err
	}
	pool, _ := decode(current.OptionsJSON)["port_pool"].(string)
	if pool != location.PortPool {
		return master.ErrConflict
	}
	return nil
}

// Pool changes reserve the new alias for all existing rules atomically.
// Retain historical dispatch endpoints for later deletion and reapply.
func movePortPool(tx *gorm.DB, nodeID, pool string) error {
	var rows []networkRuleRow
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("node_id = ? AND kind = ?", nodeID, "port").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if publicID(row.TaskID) != "" || row.LocationJSON == "" {
			return master.ErrConflict
		}
		rule, err := row.domain()
		if err != nil {
			return err
		}
		old := outletClaims(rule.Location, rule.Rule.SourcePort)
		rule.Location.PortPool = pool
		next := outletClaims(rule.Location, rule.Rule.SourcePort)
		for _, key := range next {
			if slices.Contains(old, key) {
				continue
			}
			if err := tx.Create(&networkRuleClaimRow{ClaimKey: key, RuleID: row.ID}).Error; err != nil {
				if errors.Is(translate(err), master.ErrConflict) {
					return domain.ErrPortOccupied
				}
				return err
			}
		}
		for _, key := range old {
			if !slices.Contains(next, key) {
				if err := tx.Where("claim_key = ? AND rule_id = ?", key, row.ID).Delete(&networkRuleClaimRow{}).Error; err != nil {
					return err
				}
			}
		}
		raw, err := json.Marshal(rule.Location)
		if err != nil {
			return err
		}
		if err := tx.Model(&row).Update("location_json", string(raw)).Error; err != nil {
			return err
		}
	}
	return nil
}

func locationNetworkRuleClaims(location master.RuleLocation, instanceID string, rule master.NetworkRule) []string {
	claim := func(address string) string {
		node := location.Apply(master.Node{})
		node.Options["forward_url"] = address
		return networkRuleClaim(node, instanceID, rule)
	}
	keys := []string{claim(location.ForwardURL)}
	if location.LegacyPort && location.Type == "kvm" && rule.Kind == "port" {
		for _, address := range []string{location.LegacyPortPreviousURL, location.LegacyPortAllocatorURL} {
			if key := claim(address); !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	if rule.Kind == "port" {
		keys = append(keys, outletClaims(location, rule.SourcePort)...)
	}
	return keys
}

func (s *Store) AvailableNetworkPorts(ctx context.Context, node master.Node, instanceID string, candidates []string, limit int) ([]string, error) {
	result := make([]string, 0, limit)
	location := master.NetworkRuleLocation(node)
	if node.Type == "kvm" {
		location.LegacyPort = true
		location.LegacyPortAllocatorURL, location.ForwardURL = location.ForwardURL, ""
	}
	for batch := range slices.Chunk(candidates, 128) {
		keys := make([]string, 0, len(batch)*3)
		byKey := make(map[string]string, len(batch)*3)
		for _, port := range batch {
			for _, key := range locationNetworkRuleClaims(location, instanceID, master.NetworkRule{Kind: "port", SourcePort: port}) {
				keys = append(keys, key)
				byKey[key] = port
			}
		}
		var claimed []string
		if err := s.db.WithContext(ctx).Model(&networkRuleClaimRow{}).Where("claim_key IN ?", keys).Pluck("claim_key", &claimed).Error; err != nil {
			return nil, translate(err)
		}
		occupied := make(map[string]bool, len(claimed))
		for _, key := range claimed {
			occupied[byKey[key]] = true
		}
		for _, port := range batch {
			if occupied[port] {
				continue
			}
			result = append(result, port)
			if len(result) == limit {
				return result, nil
			}
		}
	}
	return result, nil
}
func (s *Store) BeginNetworkRule(ctx context.Context, instance master.Instance, node master.Node, rule master.InstanceNetworkRule, task master.Task, add bool) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		expiryStatus := ""
		if !add && instance.ExpiryStatus == "applied" {
			expiryStatus = "applied"
		}
		if err := changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = 0 AND state = ? AND COALESCE(expiry_status,'') = ?", instance.ID, instance.State, expiryStatus).Update("busy_task", task.ID), master.ErrConflict); err != nil {
			return err
		}
		var current instanceRow
		if err := tx.Where("id = ?", instance.ID).First(&current).Error; err != nil {
			return err
		}
		if (add && current.NodeID != node.ID) || !reflect.DeepEqual(decode(current.NetworkJSON), instance.Network) {
			return master.ErrConflict
		}
		if add {
			if rule.Rule.Kind == "port" {
				if err := checkPortPool(tx, rule.Location); err != nil {
					return err
				}
			}
			if rule.Rule.Kind == "firewall" && !current.FirewallEnabled {
				return master.ErrForbidden
			}
			if (rule.Rule.Kind == "port" && !rule.Rule.LegacySystem) || rule.Rule.Kind == "domain" {
				count, err := countCustomNetworkRules(tx, instance.ID, rule.Rule.Kind)
				if err != nil {
					return err
				}
				limit := current.PortLimit
				if rule.Rule.Kind == "domain" {
					limit = current.DomainLimit
				}
				if count >= limit {
					return fmt.Errorf("%w: 已达到实例规则数量限制", master.ErrConflict)
				}
			}
			encoded, err := json.Marshal(rule.Rule)
			if err != nil {
				return err
			}
			location, err := json.Marshal(rule.Location)
			if err != nil {
				return err
			}
			keys := locationNetworkRuleClaims(rule.Location, instance.ID, rule.Rule)
			for _, key := range keys {
				if err := tx.Create(&networkRuleClaimRow{ClaimKey: key, RuleID: rule.ID}).Error; err != nil {
					if rule.Rule.Kind == "port" && errors.Is(translate(err), master.ErrConflict) {
						return domain.ErrPortOccupied
					}
					return err
				}
			}
			row := networkRuleRow{ID: rule.ID, InstanceID: instance.ID, Kind: rule.Rule.Kind, ClaimKey: keys[0], RuleJSON: string(encoded), State: "adding", TaskID: task.ID, NodeID: node.ID, LocationJSON: string(location)}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		} else {
			if err := changed(tx.Model(&networkRuleRow{}).Where("id = ? AND instance_id = ? AND state = ? AND task_id = 0", rule.ID, instance.ID, rule.State).Updates(map[string]any{"state": "removing", "task_id": task.ID, "previous_state": rule.State}), master.ErrConflict); err != nil {
				return err
			}
		}
		row := taskRow{ID: task.ID, InstanceID: instance.ID, Action: task.Action, State: task.State, PreviousState: task.PreviousState, CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt}
		row.attachBilling(ctx, instance.Name)
		return tx.Create(&row).Error
	}))
}
func (s *Store) FinishNetworkRule(ctx context.Context, task master.Task, success bool, message string, now time.Time) error {
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rule networkRuleRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("task_id = ? AND instance_id = ?", task.ID, task.InstanceID).First(&rule).Error; err != nil {
			return err
		}
		state := "failed"
		if success {
			state = "succeeded"
		}
		if err := changed(tx.Model(&taskRow{}).Where("id = ? AND state IN ?", task.ID, []string{"pending", "unknown"}).Updates(map[string]any{"state": state, "message": message, "updated_at": now}), master.ErrConflict); err != nil {
			return err
		}
		if (success && task.Action == "rule_remove") || (!success && task.Action == "rule_add") {
			if err := tx.Where("rule_id = ?", rule.ID).Delete(&networkRuleClaimRow{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&rule).Error; err != nil {
				return err
			}
		} else {
			state := "ready"
			if !success && task.Action == "rule_remove" && rule.PreviousState != "" {
				state = rule.PreviousState
			}
			if err := tx.Model(&rule).Updates(map[string]any{"state": state, "task_id": 0, "message": message, "previous_state": ""}).Error; err != nil {
				return err
			}
		}
		if err := recordBillingResult(tx, task); err != nil {
			return err
		}
		return changed(tx.Model(&instanceRow{}).Where("id = ? AND busy_task = ?", task.InstanceID, task.ID).Update("busy_task", 0), master.ErrConflict)
	}))
}
func countCustomNetworkRules(tx *gorm.DB, instanceID, kind string) (int, error) {
	var encoded []string
	if err := tx.Model(&networkRuleRow{}).Where("instance_id = ? AND kind = ?", instanceID, kind).Pluck("rule_json", &encoded).Error; err != nil {
		return 0, err
	}
	count := 0
	for _, raw := range encoded {
		var rule master.NetworkRule
		if err := json.Unmarshal([]byte(raw), &rule); err != nil {
			return 0, err
		}
		if kind != "port" || !rule.LegacySystem {
			count++
		}
	}
	return count, nil
}

func validateNetworkRuleLimits(tx *gorm.DB, instanceID string, task master.Task) error {
	for kind, limit := range map[string]*int{"port": task.NextPortLimit, "domain": task.NextDomainLimit} {
		if limit == nil {
			continue
		}
		count, err := countCustomNetworkRules(tx, instanceID, kind)
		if err != nil {
			return err
		}
		if count > *limit {
			return fmt.Errorf("%w: 配额低于现有规则数量", master.ErrConflict)
		}
	}
	if task.NextFirewallEnabled != nil && !*task.NextFirewallEnabled {
		var count int64
		if err := tx.Model(&networkRuleRow{}).Where("instance_id = ? AND kind = ?", instanceID, "firewall").Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("%w: 请先移除已有防火墙规则", master.ErrConflict)
		}
	}
	return nil
}
