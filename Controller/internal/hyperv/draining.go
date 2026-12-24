package hyperv

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	host "openqz/controller/sdk/host/v1"
)

// The config is the allow-list for new disks. Older reservations retain their
// original path and pool in the ledger, even when the entire pool is removed.
// Derive the read-only rows so a restart or failed delete cannot lose them.
type DrainingPath struct {
	PoolID    host.ID `json:"poolId"`
	PoolName  string  `json:"poolName"`
	Kind      string  `json:"kind"`
	Path      string  `json:"path"`
	Instances int     `json:"instances"`
}

func (s *Service) DrainingPaths(ctx context.Context, pools []StoragePool) ([]DrainingPath, error) {
	if s.Ledger == nil {
		return nil, nil
	}
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	records, err := s.records(ctx)
	if err != nil {
		return nil, err
	}
	return drainingPaths(pools, records)
}

func drainingPaths(pools []StoragePool, records []instanceRecord) ([]DrainingPath, error) {
	key := func(path string) string { return strings.ToLower(filepath.Clean(path)) }
	byID := map[host.ID]StoragePool{}
	owners := map[string]host.ID{}
	for _, pool := range pools {
		byID[pool.ID] = pool
		for _, path := range pool.Locations {
			owners[key(path)] = pool.ID
		}
	}
	var out []DrainingPath
	seen := map[string]int{}
	add := func(id host.ID, path, kind string) error {
		if id == 0 || path == "" {
			return nil
		}
		k := key(path)
		pool, exists := byID[id]
		if exists && pool.Kind != kind && !(kind == "system" && pool.Kind == "") {
			return fmt.Errorf("存储池 %d 仍有实例使用，不能改变用途", id)
		}
		if owner := owners[k]; owner != 0 {
			if owner != id {
				return fmt.Errorf("目录 %q 仍有实例使用，不能移入其他存储池", path)
			}
			return nil
		}
		if idx, ok := seen[k]; ok {
			out[idx].Instances++
			return nil
		}
		if !exists {
			pool.Name = fmt.Sprintf("原存储池 #%d", id)
		}
		seen[k] = len(out)
		out = append(out, DrainingPath{PoolID: id, PoolName: pool.Name, Path: path, Kind: kind, Instances: 1})
		return nil
	}
	for _, row := range records {
		if row.State == "deleted" {
			continue
		}
		if err := add(row.PoolID, row.Location, "system"); err != nil {
			return nil, err
		}
		if err := add(row.DataPoolID, row.DataLocation, "data"); err != nil {
			return nil, err
		}
	}
	return out, nil
}
