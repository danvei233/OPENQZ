package store

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"openqz/internal/master"
)

func resourceIdentity(kind string, data map[string]any) string {
	field := "name"
	if strings.HasSuffix(kind, "ips") {
		field = "ip"
	}
	value, _ := data[field].(string)
	return strings.ToLower(strings.TrimSpace(value))
}
func (r resourceRow) domain() map[string]any {
	var result map[string]any
	if json.Unmarshal([]byte(r.DataJSON), &result) != nil || result == nil {
		result = map[string]any{}
	}
	result["id"] = r.ID
	return result
}
func (s *Store) Resources(ctx context.Context, kind string) ([]map[string]any, error) {
	var rows []resourceRow
	err := s.db.WithContext(ctx).Where("kind = ?", kind).Order("identity, id").Find(&rows).Error
	result := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		value := row.domain()
		delete(value, "createdAt")
		delete(value, "updatedAt")
		if row.CreatedAt != nil {
			value["createdAt"] = *row.CreatedAt
		}
		if row.UpdatedAt != nil {
			value["updatedAt"] = *row.UpdatedAt
		}
		result = append(result, value)
	}
	return result, translate(err)
}
func (s *Store) Resource(ctx context.Context, kind, id string) (map[string]any, error) {
	id, err := s.ResolveID(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	var row resourceRow
	err = s.db.WithContext(ctx).Where("kind = ? AND id = ?", kind, id).First(&row).Error
	if err != nil {
		return nil, translate(err)
	}
	return row.domain(), nil
}
func (s *Store) SaveResource(ctx context.Context, kind, id string, data map[string]any, create bool) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	row := resourceRow{ID: id, Kind: kind, Identity: resourceIdentity(kind, data), DataJSON: string(payload)}
	if create {
		if strings.HasSuffix(kind, "ips") && (data["used"] == true || (data["instanceId"] != nil && data["instanceId"] != "") || (data["pendingTask"] != nil && data["pendingTask"] != "")) {
			return master.ErrConflict
		}
		if master.ValidBusinessID(id) {
			return translate(s.db.WithContext(ctx).Create(&row).Error)
		}
		// Offline callers can add identified archive rows. Reserve a numeric
		// identifier and commit it together with its original archive key.
		return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockBusinessCounter(tx); err != nil {
				return err
			}
			allocator, err := newMigrationIDs(tx)
			if err != nil {
				return err
			}
			row.ID, err = allocator.id(kind, id)
			if err != nil {
				return err
			}
			if err := allocator.flush(); err != nil {
				return err
			}
			return tx.Create(&row).Error
		}))
	}
	id, err = s.ResolveID(ctx, kind, id)
	if err != nil {
		return err
	}
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current resourceRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND id = ?", kind, id).First(&current).Error; err != nil {
			return err
		}
		previous := current.domain()
		if previous["pendingTask"] != nil && previous["pendingTask"] != "" {
			return master.ErrConflict
		}
		for _, field := range []string{"instanceId", "instanceName", "used", "pendingTask"} {
			if !reflect.DeepEqual(previous[field], data[field]) {
				return master.ErrConflict
			}
		}
		if strings.HasSuffix(kind, "ips") && (previous["used"] == true || (previous["instanceId"] != nil && previous["instanceId"] != "")) {
			for _, field := range []string{"ip", "netmask", "gateway", "poolId"} {
				if !reflect.DeepEqual(previous[field], data[field]) {
					return master.ErrConflict
				}
			}
		}
		result := tx.Model(&resourceRow{}).Where("kind = ? AND id = ? AND data_json = ?", kind, id, current.DataJSON).Updates(map[string]any{"identity": row.Identity, "data_json": row.DataJSON})
		return changed(result, master.ErrConflict)
	}))
}
func (s *Store) BatchResources(ctx context.Context, kind string, values []map[string]any) error {
	rows := make([]resourceRow, 0, len(values))
	for _, value := range values {
		if strings.HasSuffix(kind, "ips") && (value["used"] == true || (value["instanceId"] != nil && value["instanceId"] != "") || (value["pendingTask"] != nil && value["pendingTask"] != "")) {
			return master.ErrConflict
		}
		id, _ := value["id"].(string)
		data := make(map[string]any, len(value))
		for k, v := range value {
			if k != "id" {
				data[k] = v
			}
		}
		payload, err := json.Marshal(data)
		if err != nil {
			return err
		}
		rows = append(rows, resourceRow{ID: id, Kind: kind, Identity: resourceIdentity(kind, data), DataJSON: string(payload)})
	}
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return tx.CreateInBatches(rows, 100).Error }))
}
func (s *Store) DeleteResource(ctx context.Context, kind, id string) error {
	id, err := s.ResolveID(ctx, kind, id)
	if err != nil {
		return err
	}
	return translate(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target resourceRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND id = ?", kind, id).First(&target).Error; err != nil {
			return err
		}
		data := target.domain()
		if data["pendingTask"] != nil && data["pendingTask"] != "" {
			return master.ErrConflict
		}
		if value, _ := data["used"].(bool); value {
			return master.ErrConflict
		}
		if value, _ := data["instanceId"].(string); value != "" {
			return master.ErrConflict
		}
		var dependentKinds []string
		switch kind {
		case "areas":
			dependentKinds = []string{"lines"}
		case "ip-pools":
			dependentKinds = []string{"public-ips", "private-ips"}
		case "images":
			dependentKinds = []string{"lines"}
		}
		if len(dependentKinds) > 0 {
			var rows []resourceRow
			if err := tx.Where("kind IN ?", dependentKinds).Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				entry := row.domain()
				if entry["areaId"] == id || entry["poolId"] == id {
					return master.ErrConflict
				}
				images, _ := entry["imageIds"].([]any)
				for _, image := range images {
					if image == id {
						return master.ErrConflict
					}
				}
			}
		}
		if kind == "lines" || kind == "ip-pools" {
			var nodes []nodeRow
			if err := tx.Find(&nodes).Error; err != nil {
				return err
			}
			for _, node := range nodes {
				options := decode(node.OptionsJSON)
				if kind == "lines" && options["line_id"] == id {
					return master.ErrConflict
				}
				if kind == "ip-pools" && options["ip_pool_id"] == id {
					return master.ErrConflict
				}
			}
		}
		return tx.Delete(&target).Error
	}))
}
