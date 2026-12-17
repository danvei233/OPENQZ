package managednode

import (
	"context"
	"fmt"
	"openqz/internal/master"
)

// BillingPlacement uses the same provisionable system pools as the admin UI.
func (c *Client) BillingPlacement(ctx context.Context, host int64, mode string) (int64, int64, string, error) {
	var pools []struct {
		PoolID        int64
		PoolName      string
		Available     float64
		Provisionable *bool
		Error         string
	}
	if err := c.call(ctx, host, 0, "storage.pools", "", nil, &pools); err != nil {
		return 0, 0, "", fmt.Errorf("%w: 读取系统存储池失败，请检查被控连接", master.ErrConflict)
	}
	var pool int64
	for _, p := range pools {
		if p.PoolID <= 0 || p.Available <= 0 || p.Error != "" || p.Provisionable != nil && !*p.Provisionable {
			continue
		}
		switch p.PoolName {
		case "数据盘", "备份", "快照":
			continue
		}
		if pool == 0 || p.PoolName == "系统盘" {
			pool = p.PoolID
		}
		if p.PoolName == "系统盘" {
			break
		}
	}
	if pool == 0 {
		return 0, 0, "", fmt.Errorf("%w: 被控缺少可用的系统存储池", master.ErrConflict)
	}
	var networks []master.ManagedNetwork
	if e := c.call(ctx, host, 0, "network.catalog", "", nil, &networks); e != nil {
		return 0, 0, "", fmt.Errorf("%w: 读取虚拟网络失败，请检查被控连接", master.ErrConflict)
	}
	for _, n := range networks {
		if n.ID > 0 && n.Role == mode {
			return pool, n.ID, mode, nil
		}
	}
	if len(networks) == 1 && networks[0].ID > 0 && (networks[0].Role == "nat" || networks[0].Role == "public") {
		return pool, networks[0].ID, networks[0].Role, nil
	}
	return 0, 0, "", fmt.Errorf("%w: 请为被控配置 %s 虚拟网络", master.ErrConflict, mode)
}
