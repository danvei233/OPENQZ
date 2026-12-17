package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"gorm.io/gorm"
	"openqz/internal/legacyqz"
	"openqz/internal/master"
)

// ImportLegacy inserts metadata into an empty database without contacting nodes.
func (s *Store) ImportLegacy(ctx context.Context, batch legacyqz.Batch, report *legacyqz.Report) error {
	return s.importLegacy(ctx, batch, report, false)
}

func (s *Store) importLegacy(ctx context.Context, batch legacyqz.Batch, report *legacyqz.Report, installed bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		dst := &Store{db: tx, seal: s.seal}
		if err := lockBusinessCounter(tx); err != nil {
			return err
		}
		if err := dst.checkLegacyDestination(ctx, batch, installed); err != nil {
			return err
		}
		var err error
		batch, err = translateImportIDs(tx, batch)
		if err != nil {
			return err
		}
		mustCreate := func(row any, description string) error {
			if e := tx.Create(row).Error; e != nil {
				return fmt.Errorf("%s: %w", description, e)
			}
			return nil
		}
		nodes := make(map[string]master.Node, len(batch.Nodes))
		for _, n := range batch.Nodes {
			if _, present := n.Options["controllerHostId"]; present {
				return fmt.Errorf("legacy node %s has a controller binding", n.ID)
			}
			opts, err := mapJSON(n.Options)
			if err != nil {
				return err
			}
			secret, err := dst.encrypt(n.ID, n.APIKey)
			if err != nil {
				return err
			}
			if err = mustCreate(&nodeRow{ID: n.ID, Name: n.Name, Type: n.Type, URL: n.URL, Secret: secret,
				OptionsJSON: opts, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt}, "import node"); err != nil {
				return err
			}
			nodes[n.ID] = n
		}
		for _, role := range batch.Roles {
			row := roleRow{ID: role.ID, Name: role.Name, Description: role.Description,
				PermissionsJSON: listJSON(role.Permissions), CreatedAt: role.CreatedAt, UpdatedAt: role.UpdatedAt}
			if role.ArchivedAt != nil {
				row.ArchivedAt = gorm.DeletedAt{Time: *role.ArchivedAt, Valid: true}
			}
			if err := mustCreate(&row, "import role"); err != nil {
				return err
			}
		}
		for _, admin := range batch.Admins {
			row := adminRow{ID: admin.ID, Username: admin.Username, DisplayName: admin.DisplayName, PasswordHash: admin.PasswordHash,
				Disabled: admin.Disabled, Super: admin.Super, RoleIDsJSON: listJSON(admin.RoleIDs),
				PermissionsJSON: listJSON(admin.Permissions), CreatedAt: admin.CreatedAt, UpdatedAt: admin.UpdatedAt}
			if admin.ArchivedAt != nil {
				row.ArchivedAt = gorm.DeletedAt{Time: *admin.ArchivedAt, Valid: true}
			}
			if err := mustCreate(&row, "import administrator"); err != nil {
				return err
			}
		}
		for _, customer := range batch.Customers {
			if err := dst.AddCustomer(ctx, customer); err != nil {
				return err
			}
		}
		active := make(map[string]bool, len(batch.Instances))
		for _, i := range batch.Instances {
			if _, ok := nodes[i.NodeID]; !ok {
				return fmt.Errorf("import instance %s: node is missing", i.ID)
			}
			network, err := mapJSON(i.Network)
			if err != nil {
				return err
			}
			row := instanceRow{
				ID: i.ID, Name: i.Name, Remark: i.Remark, NodeID: i.NodeID, CustomerID: i.CustomerID,
				OS: i.OS, OSType: i.OSType, State: i.State, CPU: i.CPU, MemoryMB: i.MemoryMB,
				DiskGB: i.DiskGB, SnapshotLimit: i.SnapshotLimit, BackupLimit: i.BackupLimit,
				PortLimit: i.PortLimit, DomainLimit: i.DomainLimit, FirewallEnabled: i.FirewallEnabled,
				ReinstallLimit: i.ReinstallLimit, ReinstallUsed: i.ReinstallUsed, ReinstallDay: i.ReinstallDay,
				BootMode: i.BootMode, MountedISO: i.MountedISO, NetworkJSON: network, ExpiresAt: i.ExpiresAt,
				NetworkDisabled: i.NetworkDisabled, PanelHash: i.PanelHash,
				PanelPassword: i.InitialPanelPassword, SystemPassword: batch.SystemPasswords[i.ID],
			}
			if err := mustCreate(&row, "import instance"); err != nil {
				return err
			}
			active[i.ID] = true
			addresses, err := networkAddresses(i.Network)
			if err != nil {
				return fmt.Errorf("instance %s: %w", i.ID, err)
			}
			for _, addr := range addresses {
				if err := mustCreate(&ipClaimRow{Address: addr, InstanceID: i.ID}, "import IP claim "+addr); err != nil {
					return err
				}
			}
		}
		for _, r := range batch.Resources {
			payload, err := mapJSON(r.Data)
			if err != nil {
				return err
			}
			id := resourceIdentity(r.Kind, r.Data)
			if id == "" {
				return fmt.Errorf("empty identity for %s/%s", r.Kind, r.ID)
			}
			if err := mustCreate(&resourceRow{ID: r.ID, Kind: r.Kind, Identity: id, DataJSON: payload,
				CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, "import "+r.Kind); err != nil {
				return err
			}
		}
		for _, t := range batch.Tasks {
			if !active[t.InstanceID] || t.Action != "create" || t.State != "succeeded" {
				return fmt.Errorf("invalid legacy opening record %s", t.ID)
			}
			if err := mustCreate(&taskRow{ID: t.ID, InstanceID: t.InstanceID, Action: t.Action, State: t.State,
				Message: t.Message, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}, "import opening record"); err != nil {
				return err
			}
		}
		for _, point := range batch.Recovery {
			row := recoveryPointRow{ID: point.ID, InstanceID: point.InstanceID, Kind: point.Kind,
				Name: point.Name, State: point.State, SourceNodeID: dbID(point.SourceNodeID),
				SourceNodeName: point.SourceNodeName, SourcePath: point.SourcePath, CreatedAt: point.CreatedAt}
			if !active[point.InstanceID] {
				return fmt.Errorf("unknown instance for recovery point %s", point.ID)
			}
			if err := mustCreate(&row, "import recovery point"); err != nil {
				return err
			}
		}
		keys := map[string]bool{}
		claimCounts := map[string]int{}
		previousClaims := map[string]bool{}
		for _, rule := range batch.Rules {
			for _, key := range locationNetworkRuleClaims(rule.Location, rule.InstanceID, rule.Rule) {
				claimCounts[key]++
			}
			previousClaims[legacyImportPrimaryClaim(rule)] = true
		}
		for _, rule := range batch.Rules {
			_, ok := nodes[rule.NodeID]
			if !ok || !active[rule.InstanceID] {
				return fmt.Errorf("unknown instance or node for network rule %s", rule.ID)
			}
			location, err := json.Marshal(rule.Location)
			if err != nil {
				return err
			}
			payload, err := json.Marshal(rule.Rule)
			if err != nil {
				return err
			}
			claimKeys := locationNetworkRuleClaims(rule.Location, rule.InstanceID, rule.Rule)
			key := claimKeys[0]
			if rule.Location.LegacyPort && slices.ContainsFunc(claimKeys, func(claim string) bool { return claimCounts[claim] > 1 }) {
				rule.State, rule.Message = "unverified", "旧版端口的占用记录有冲突，请核实原规则"
				report.Warnf("Legacy port rule %s has ambiguous port reservations and needs review", rule.ID)
				key = legacyImportPrimaryClaim(rule)
			}
			if keys[key] {
				report.Warnf("Network rule %s conflicts with another legacy rule and remains in archive", rule.ID)
				report.Imported["network_rules"]--
				continue
			}
			// Reserve shared dispatch and allocation keys once. Keep each
			// original reservation with its own record whenever possible.
			claimKeys = slices.DeleteFunc(claimKeys, func(other string) bool {
				return other != key && (keys[other] || (claimCounts[other] > 1 && previousClaims[other]))
			})
			row := networkRuleRow{ID: rule.ID, InstanceID: rule.InstanceID, Kind: rule.Rule.Kind,
				ClaimKey: key, RuleJSON: string(payload), State: rule.State, NodeID: rule.NodeID,
				LocationJSON: string(location), Message: rule.Message}
			if err := mustCreate(&row, "import network rule"); err != nil {
				return err
			}
			for _, claim := range claimKeys {
				if err := mustCreate(&networkRuleClaimRow{ClaimKey: claim, RuleID: rule.ID}, "import network rule claim"); err != nil {
					return err
				}
				keys[claim] = true
			}
		}
		if !installed {
			if err := dst.SaveSiteSettings(ctx, batch.Site); err != nil {
				return err
			}
		}
		if err := dst.SaveExpirySettings(ctx, master.DefaultExpirySettings()); err != nil {
			return err
		}
		if err := verifyLegacyImport(tx, batch, report); err != nil {
			return err
		}
		if err := saveLightboatIDs(tx, batch.ExternalIDs); err != nil {
			return err
		}
		return tx.Create(&settingRow{Key: legacyImportMarker, ValueJSON: "true"}).Error
	})
}

func translateImportIDs(tx *gorm.DB, batch legacyqz.Batch) (legacyqz.Batch, error) {
	ids, err := newMigrationIDs(tx)
	if err != nil {
		return batch, err
	}
	// Source snapshots keep their stable archive keys in the alias table for
	// offline revalidation and for browser links from earlier imports.
	for _, node := range batch.Nodes {
		ids.keep(node.ID)
	}
	for _, instance := range batch.Instances {
		ids.keep(instance.ID)
	}
	for _, task := range batch.Tasks {
		ids.keep(task.ID)
	}
	for _, customer := range batch.Customers {
		ids.keep(customer.ID)
	}
	for _, resource := range batch.Resources {
		ids.keep(resource.ID)
	}
	for _, point := range batch.Recovery {
		ids.keep(point.ID)
	}
	for _, rule := range batch.Rules {
		ids.keep(rule.ID)
	}
	for _, role := range batch.Roles {
		ids.keep(role.ID)
	}
	batch.Nodes = slices.Clone(batch.Nodes)
	for i := range batch.Nodes {
		node := &batch.Nodes[i]
		if node.ID, err = ids.id("node", node.ID); err != nil {
			return batch, err
		}
		node.Options, err = cloneJSONMap(node.Options, ids.options)
		if err != nil {
			return batch, err
		}
	}
	batch.Roles = slices.Clone(batch.Roles)
	for i := range batch.Roles {
		role := &batch.Roles[i]
		if role.ID, err = ids.id("role", role.ID); err != nil {
			return batch, err
		}
	}
	batch.Admins = slices.Clone(batch.Admins)
	for i := range batch.Admins {
		admin := &batch.Admins[i]
		if admin.ID, err = ids.id("admin", admin.Username); err != nil {
			return batch, err
		}
		admin.RoleIDs = slices.Clone(admin.RoleIDs)
		if err := ids.list("role", admin.RoleIDs); err != nil {
			return batch, err
		}
	}
	batch.Customers = slices.Clone(batch.Customers)
	for i := range batch.Customers {
		customer := &batch.Customers[i]
		if customer.ID, err = ids.id("customer", customer.ID); err != nil {
			return batch, err
		}
	}
	batch.Instances = slices.Clone(batch.Instances)
	passwords := make(map[string]string, len(batch.SystemPasswords))
	for i := range batch.Instances {
		row := &batch.Instances[i]
		oldID := row.ID
		if row.ID, err = ids.id("instance", row.ID); err != nil {
			return batch, err
		}
		if row.NodeID, err = ids.id("node", row.NodeID); err != nil {
			return batch, err
		}
		if row.CustomerID, err = ids.id("customer", row.CustomerID); err != nil {
			return batch, err
		}
		row.Network, err = cloneJSONMap(row.Network, ids.network)
		if err != nil {
			return batch, err
		}
		passwords[row.ID] = batch.SystemPasswords[oldID]
	}
	batch.SystemPasswords = passwords
	batch.Resources = slices.Clone(batch.Resources)
	for i := range batch.Resources {
		row := &batch.Resources[i]
		if row.ID, err = ids.id(row.Kind, row.ID); err != nil {
			return batch, err
		}
		row.Data, err = cloneJSONMap(row.Data, ids.resource)
		if err != nil {
			return batch, err
		}
	}
	batch.Tasks = slices.Clone(batch.Tasks)
	for i := range batch.Tasks {
		if err := ids.task(&batch.Tasks[i]); err != nil {
			return batch, err
		}
	}
	batch.Recovery = slices.Clone(batch.Recovery)
	for i := range batch.Recovery {
		point := &batch.Recovery[i]
		if point.ID, err = ids.id("recovery", point.ID); err != nil {
			return batch, err
		}
		if point.InstanceID, err = ids.id("instance", point.InstanceID); err != nil {
			return batch, err
		}
		if point.SourceNodeID, err = ids.id("node", point.SourceNodeID); err != nil {
			return batch, err
		}
	}
	batch.Rules = slices.Clone(batch.Rules)
	for i := range batch.Rules {
		if err := ids.rule(&batch.Rules[i]); err != nil {
			return batch, err
		}
	}
	return batch, ids.flush()
}

func cloneJSONMap(data map[string]any, migrate func(map[string]any) error) (map[string]any, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var clone map[string]any
	if err := json.Unmarshal(raw, &clone); err != nil {
		return nil, err
	}
	return clone, migrate(clone)
}
