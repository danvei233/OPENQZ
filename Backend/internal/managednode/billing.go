package managednode

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	hostwire "openqz/host-protocol"
	"openqz/internal/master"
)

type hostResources struct {
	Memory                uint64
	FreeMemory            *uint64
	HyperVAvailableMemory *uint64
	CPUUse                *float64
	LogicalCPU            int
}

// Match the controller's startup check. Zero is a measurement; older hosts
// may omit the Hyper-V balancer entirely.
func (p hostResources) startupMemory() *uint64 {
	available := p.FreeMemory
	if balancer := p.HyperVAvailableMemory; balancer != nil && (available == nil || *balancer < *available) {
		available = balancer
	}
	return available
}

func (c *Client) recentResources(ctx context.Context, host int64) hostResources {
	hub, ok := c.Hub.(interface {
		Sample(context.Context, int64, bool) (*hostwire.Sample, error)
	})
	if !ok {
		return hostResources{}
	}
	s, err := hub.Sample(ctx, host, false)
	var p hostResources
	if err != nil || s == nil || s.HostError != "" || time.Since(s.At) > 2*time.Minute || json.Unmarshal(s.Host, &p) != nil {
		return hostResources{}
	}
	return p
}

// CheckStartupMemory rechecks the selected host before allocating an instance
// and its addresses. The controller remains authoritative at actual VM start.
func (c *Client) CheckStartupMemory(ctx context.Context, host int64, memoryMB int) error {
	var p hostResources
	if err := c.call(ctx, host, 0, "host", "", map[string]bool{"refresh": true}, &p); err != nil || p.startupMemory() == nil {
		p = c.recentResources(ctx, host)
	}
	if available := p.startupMemory(); available != nil && *available < uint64(memoryMB)<<20 {
		return fmt.Errorf("%w，被控 %d 可用 %d MiB，本次需要 %d MiB。请释放内存或选择其他节点", master.ErrStartupMemoryShortage, host, *available>>20, memoryMB)
	}
	return ctx.Err()
}

// BillingHeadroom estimates how many requests of this size fit the latest probe.
// An absent or stale probe is unknown, not a measurement of zero capacity.
func (c *Client) BillingHeadroom(ctx context.Context, host int64, cpu, memoryMB int) (float64, bool) {
	p := c.recentResources(ctx, host)
	available := p.startupMemory()
	if available == nil || p.Memory == 0 || *available > p.Memory {
		return 0, false
	}
	ram := float64(*available) / float64(int64(memoryMB)<<20)
	if ram < 1 {
		return -1, true
	}
	if p.CPUUse == nil || p.LogicalCPU <= 0 {
		return ram, true
	}
	return min(ram, max(0, 1-*p.CPUUse/100)*float64(p.LogicalCPU)/float64(cpu)), true
}

// BillingPlacement uses the same provisionable system pools as the admin UI.
func (c *Client) BillingPlacement(ctx context.Context, host int64, mode string) (int64, int64, string, error) {
	var pools []struct {
		PoolID        int64
		PoolName      string
		Kind          string
		Available     float64
		Allocated     float64
		Provisionable *bool
		Error         string
	}
	if err := c.call(ctx, host, 0, "storage.pools", "", nil, &pools); err != nil {
		return 0, 0, "", fmt.Errorf("%w: 读取系统存储池失败，请检查被控连接", master.ErrConflict)
	}
	var pool int64
	var available, allocated float64
	for _, p := range pools {
		if p.PoolID <= 0 || p.Available <= 0 || p.Error != "" || p.Provisionable != nil && !*p.Provisionable || p.Kind != "" && p.Kind != "system" {
			continue
		}
		// Older Hyper-V controllers only returned a display name.
		if p.Kind == "" && p.Provisionable == nil {
			switch p.PoolName {
			case "数据盘", "备份", "快照":
				continue
			}
		}
		if p.Available > available || p.Available == available && p.Allocated < allocated {
			pool, available, allocated = p.PoolID, p.Available, p.Allocated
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
