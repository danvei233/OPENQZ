package managednode

import (
	"context"
	"fmt"
	"strconv"

	"openqz/domain"
	"openqz/internal/master"
)

type observedDisk struct {
	ID     int64  `json:"id"`
	Role   string `json:"role"`
	Size   uint64 `json:"size"`
	Parent string `json:"parent"`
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

func (c *Client) setBandwidth(ctx context.Context, hostID, instanceID, attachmentID int64, taskID string, bps uint64, deferred bool) error {
	// Leave enabled absent so an offline adapter stays disconnected.
	params := map[string]any{"attachmentId": attachmentID, "egressBitsSec": bps}
	if err := c.invoke(ctx, hostID, instanceID, "network.enabled", taskID+"/bandwidth", params, nil, deferred); err != nil {
		return err
	}
	if deferred {
		return nil
	} // Read back all stages together on completion.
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
	plan, err := c.PrepareManagedUpdate(ctx, hostID, instanceID, instance, op)
	if err != nil {
		return master.NodeResult{}, err
	}
	return c.applyUpdate(ctx, instance, op, plan, false)
}

func (c *Client) PrepareManagedUpdate(ctx context.Context, hostID, instanceID int64, instance master.Instance, op master.Operation) (*master.ManagedUpdatePlan, error) {
	var observed observation
	if err := c.call(ctx, hostID, instanceID, "get", "", nil, &observed); err != nil {
		return nil, err
	}
	var growth []master.ManagedDiskGrowth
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
			growth = append(growth, master.ManagedDiskGrowth{ID: selected.ID, Size: size})
		}
		return nil
	}
	if op.DiskGB > instance.DiskGB {
		if err := selectDisk("data", op.DiskGB); err != nil {
			return nil, err
		}
	}
	if value, ok := op.Configuration["os_size"]; ok {
		size, err := strconv.Atoi(fmt.Sprint(value))
		if err != nil {
			return nil, failure("系统盘大小无效")
		}
		if size > 0 {
			if err := selectDisk("system", size); err != nil {
				return nil, err
			}
		}
	}
	var attachmentID int64
	var bps uint64
	if value, ok := op.Configuration["bandwidth"]; ok {
		var err error
		if bps, err = bandwidthBits(value); err != nil {
			return nil, err
		}
		if attachmentID, err = primaryAttachment(instance, observed); err != nil {
			return nil, err
		}
	}
	state := powerState(observed.State)
	quotaOnly := op.PortLimit != nil || op.DomainLimit != nil || op.FirewallEnabled != nil
	resize := (attachmentID == 0 && !quotaOnly) || op.CPU != instance.CPU || op.MemoryMB != instance.MemoryMB || op.DiskGB != instance.DiskGB || len(growth) > 0
	if resize {
		if state != "stopped" {
			return nil, failure("修改 CPU、内存或磁盘前请先关闭云主机，待关机完成后再提交")
		}
	}
	return &master.ManagedUpdatePlan{HostID: hostID, InstanceID: instanceID, State: state, Resize: resize, Disks: growth, AttachmentID: attachmentID, BPS: bps}, nil
}

func updateStepError(err error, prefix string, deferred bool) (master.NodeResult, error) {
	e, _ := err.(nodeError)
	if deferred && e.waiting {
		return master.NodeResult{Pending: true}, nil
	}
	if prefix != "" {
		return master.NodeResult{}, nodeError{message: prefix + err.Error(), started: true, rejected: deferred && e.rejected}
	}
	return master.NodeResult{}, err
}

func (c *Client) applyUpdate(ctx context.Context, instance master.Instance, op master.Operation, plan *master.ManagedUpdatePlan, deferred bool) (master.NodeResult, error) {
	hostID, instanceID, state := plan.HostID, plan.InstanceID, plan.State
	prefix := ""
	if plan.Resize {
		for _, change := range plan.Disks {
			err := c.invoke(ctx, hostID, instanceID, "disk.edit", op.TaskID+"/disk/"+strconv.FormatInt(change.ID, 10), map[string]any{"volumeId": change.ID, "sizeBytes": change.Size}, nil, deferred)
			if err != nil {
				return updateStepError(err, prefix, deferred)
			}
			prefix = "部分磁盘已扩容，请核对宿主机磁盘后处理："
		}
		if len(plan.Disks) > 0 {
			prefix = "磁盘已扩容，CPU 或内存修改未完成，请核对宿主机资源："
		}
		err := c.invoke(ctx, hostID, instanceID, "update", op.TaskID, map[string]any{"cpu": op.CPU, "memoryBytes": uint64(op.MemoryMB) << 20}, nil, deferred)
		if err != nil {
			return updateStepError(err, prefix, deferred)
		}
		prefix = "资源已调整，出站带宽未确认，请核对宿主机配置："
	}
	if plan.AttachmentID > 0 {
		if err := c.setBandwidth(ctx, hostID, instanceID, plan.AttachmentID, op.TaskID, plan.BPS, deferred); err != nil {
			return updateStepError(err, prefix, deferred)
		}
		if instance.State == "locked" || instance.State == "suspended" {
			state = instance.State
		}
	}
	if state == "" {
		state = instance.State
	}
	return master.NodeResult{State: state}, nil
}

// A failed later stage doesn't undo an earlier one. Save the host's observation
// independently of whether all requested changes can be committed on the master.
func (c *Client) confirmUpdate(ctx context.Context, i master.Instance, op master.Operation, r master.NodeResult, stepErr error) (master.NodeResult, error) {
	p := op.UpdatePlan
	var vm observation
	if err := c.call(ctx, p.HostID, p.InstanceID, "get", "", nil, &vm); err != nil {
		if stepErr != nil {
			return r, stepErr
		}
		return r, nodeError{message: "正在等待调配后宿主机配置回读：" + err.Error()}
	}
	state := powerState(vm.State)
	if vm.CPU <= 0 || vm.Memory <= 0 || state == "" {
		if stepErr != nil {
			return r, stepErr
		}
		return r, nodeError{message: "宿主机尚未返回 CPU、内存或电源状态，正在重新核对"}
	}
	observed := &master.ResourceObservation{CPU: vm.CPU, MemoryMB: int(vm.Memory / (1 << 20)), State: state}
	r.Observed = observed
	if i.State != "locked" && i.State != "suspended" {
		r.State = state
	}
	nicID := p.AttachmentID
	if nicID == 0 {
		nicID, _ = primaryAttachment(i, vm)
	}
	for _, nic := range vm.NICs {
		if nicID > 0 && nic.ID == nicID && nic.Egress != nil {
			mbps := int(*nic.Egress / 1000000)
			observed.Bandwidth = &mbps
		}
	}
	count := 0
	for _, d := range vm.Disks {
		if d.Role == "data" {
			count++
			size := int(d.Size >> 30)
			observed.DataGB = &size
		}
	}
	if count > 1 {
		observed.DataGB = nil
	}
	if stepErr != nil {
		return r, stepErr
	}

	if p.Resize && (observed.CPU != op.CPU || observed.MemoryMB != op.MemoryMB) {
		return r, failure("宿主机 CPU 或内存回读与请求不一致，请核对实际配置")
	}
	for _, change := range p.Disks {
		ok := false
		for _, disk := range vm.Disks {
			if disk.ID == change.ID && disk.Size >= change.Size {
				ok = true
			}
		}
		if !ok {
			return r, failure("宿主机磁盘容量回读与请求不一致，请核对实际配置")
		}
	}
	if p.AttachmentID > 0 && !vm.hasBandwidth(p.AttachmentID, p.BPS) {
		return r, failure("宿主机主网卡出站带宽回读与请求不一致，请核对网卡配置")
	}
	return r, nil
}
