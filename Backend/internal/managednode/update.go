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

func bandwidthBits(value any) (uint64, error) {
	// Billing passes integers; JSON snapshots may contain large floats in exponent notation.
	mbps, err := strconv.ParseFloat(fmt.Sprint(value), 64)
	if err != nil || mbps < 0 || mbps > 10000000 || mbps != float64(uint64(mbps)) {
		return 0, failure("出站带宽须为 0 至 10000000 的整数")
	}
	return uint64(mbps) * 1000000, nil
}

func primaryAttachment(instance master.Instance, vm observation) (int64, error) {
	bound := managedNIC(instance)
	primary, _ := instance.Network["eth1"].(map[string]any)
	mac, _ := primary["mac"].(string)
	var id int64
	for _, nic := range vm.NICs {
		if nic.ID <= 0 || nic.Role == "vpc" || (instance.Network["is_nat"] == true && nic.Role != "nat") {
			continue
		}
		if bound > 0 && nic.ID != bound || bound == 0 && mac != "" && normalizedMAC(nic.MAC) != normalizedMAC(mac) {
			continue
		}
		if id != 0 {
			return 0, failure("主网卡绑定不唯一，无法修改出站带宽")
		}
		id = nic.ID
	}
	if id == 0 {
		return 0, failure("未找到已绑定的主网卡，无法修改出站带宽")
	}
	return id, nil
}

func (c *Client) setBandwidth(ctx context.Context, hostID, instanceID, attachmentID int64, taskID string, bps uint64) error {
	// Leave enabled absent so an offline adapter stays disconnected.
	params := map[string]any{"attachmentId": attachmentID, "egressBitsSec": bps}
	if err := c.call(ctx, hostID, instanceID, "network.enabled", taskID+"/bandwidth", params, nil); err != nil {
		return err
	}
	var vm observation
	if err := c.call(ctx, hostID, instanceID, "get", "", nil, &vm); err != nil {
		return err
	}
	if !vm.hasBandwidth(attachmentID, bps) {
		return failure("宿主机主网卡出站带宽回读与请求不一致，请核对网卡配置")
	}
	return nil
}

func (vm observation) hasBandwidth(attachmentID int64, bps uint64) bool {
	for _, nic := range vm.NICs {
		if nic.ID == attachmentID {
			return nic.Egress != nil && *nic.Egress == bps
		}
	}
	return false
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
	var attachmentID int64
	var bps uint64
	if value, ok := op.Configuration["bandwidth"]; ok {
		var err error
		if bps, err = bandwidthBits(value); err != nil {
			return master.NodeResult{}, err
		}
		if attachmentID, err = primaryAttachment(instance, observed); err != nil {
			return master.NodeResult{}, err
		}
	}
	state := powerState(observed.State)
	resize := attachmentID == 0 || op.CPU != instance.CPU || op.MemoryMB != instance.MemoryMB || op.DiskGB != instance.DiskGB || len(growth) > 0
	if resize {
		if state != "stopped" {
			return master.NodeResult{}, failure("修改 CPU、内存或磁盘前请先关闭云主机，待关机完成后再提交")
		}
		if err := c.resizeResources(ctx, hostID, instanceID, op, growth); err != nil {
			return master.NodeResult{}, err
		}
	}
	if attachmentID > 0 {
		if err := c.setBandwidth(ctx, hostID, instanceID, attachmentID, op.TaskID, bps); err != nil {
			if resize {
				return master.NodeResult{}, nodeError{message: fmt.Sprintf("资源已调整，出站带宽未确认，请核对宿主机配置：%v", err), started: true}
			}
			return master.NodeResult{}, err
		}
		if instance.State == "locked" || instance.State == "suspended" {
			state = instance.State
		}
	}
	return master.NodeResult{State: state}, nil
}

func (c *Client) resizeResources(ctx context.Context, hostID, instanceID int64, op master.Operation, growth []diskGrowth) error {
	completed := 0
	for _, change := range growth {
		err := c.call(ctx, hostID, instanceID, "disk.edit", op.TaskID+"/disk/"+strconv.FormatInt(change.disk.ID, 10), map[string]any{"volumeId": change.disk.ID, "sizeBytes": change.size}, nil)
		if err != nil {
			if completed > 0 {
				return nodeError{message: fmt.Sprintf("部分磁盘已扩容，请核对宿主机磁盘后处理：%v", err)}
			}
			return err
		}
		completed++
	}
	err := c.call(ctx, hostID, instanceID, "update", op.TaskID, map[string]any{"cpu": op.CPU, "memoryBytes": uint64(op.MemoryMB) << 20}, nil)
	if err != nil {
		if completed > 0 {
			return nodeError{message: fmt.Sprintf("磁盘已扩容，CPU 或内存修改未完成，请核对宿主机资源：%v", err)}
		}
		return err
	}
	return nil
}
