package managednode

import (
	"context"
	"fmt"
	"strconv"

	"openqz/domain"
	"openqz/internal/master"
)

type observedDisk struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
	Size uint64 `json:"size"`
}

type diskGrowth struct {
	disk observedDisk
	size uint64
}

func (c *Client) updateInstance(ctx context.Context, hostID, instanceID int64, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	var observed observation
	if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
		return master.NodeResult{}, err
	}
	var growth []diskGrowth
	selectDisk := func(role string, sizeGB int) error {
		if sizeGB <= 0 {
			return nil
		}
		size := uint64(sizeGB) << 30
		var selected *observedDisk
		for index := range observed.Disks {
			disk := &observed.Disks[index]
			if disk.Role != role {
				continue
			}
			if selected != nil {
				return failure("存在多个" + domain.DiskName(role) + "，请先明确磁盘绑定")
			}
			selected = disk
		}
		if selected == nil || selected.ID <= 0 {
			return failure("未找到已绑定的" + domain.DiskName(role) + "，无法扩容")
		}
		if size < selected.Size {
			return failure(domain.DiskShrink(role, selected.Size, size).Error())
		}
		if size > selected.Size {
			growth = append(growth, diskGrowth{disk: *selected, size: size})
		}
		return nil
	}
	if op.DiskGB > instance.DiskGB {
		if err := selectDisk("data", op.DiskGB); err != nil {
			return master.NodeResult{}, err
		}
	}
	if value, ok := op.Configuration["os_size"]; ok {
		size, err := strconv.Atoi(fmt.Sprint(value))
		if err != nil {
			return master.NodeResult{}, failure("系统盘大小无效")
		}
		if size > 0 {
			if err := selectDisk("system", size); err != nil {
				return master.NodeResult{}, err
			}
		}
	}
	if powerState(observed.State) != "stopped" {
		return master.NodeResult{}, failure("修改 CPU、内存或磁盘前请先关闭云主机，待关机完成后再提交")
	}
	completed := 0
	for _, change := range growth {
		err := c.call(ctx, hostID, instanceID, "disk.edit", op.TaskID+"/disk/"+strconv.FormatInt(change.disk.ID, 10), map[string]any{"volumeId": change.disk.ID, "sizeBytes": change.size}, nil)
		if err != nil {
			if completed > 0 {
				return master.NodeResult{}, nodeError{message: fmt.Sprintf("部分磁盘已扩容，请核对宿主机磁盘后处理：%v", err)}
			}
			return master.NodeResult{}, err
		}
		completed++
	}
	err := c.call(ctx, hostID, instanceID, "update", op.TaskID, map[string]any{"cpu": op.CPU, "memoryBytes": uint64(op.MemoryMB) << 20}, nil)
	if err != nil {
		if completed > 0 {
			return master.NodeResult{}, nodeError{message: fmt.Sprintf("磁盘已扩容，CPU 或内存修改未完成，请核对宿主机资源：%v", err)}
		}
		return master.NodeResult{}, err
	}
	return master.NodeResult{State: powerState(observed.State)}, nil
}
