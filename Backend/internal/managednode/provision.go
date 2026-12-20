package managednode

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"openqz/domain"
	"openqz/internal/master"
)

// ExecuteManagedProvision resumes each stage through its stable host task key.
func (c *Client) ExecuteManagedProvision(ctx context.Context, node master.Node, instance master.Instance, op master.Operation) (master.NodeResult, error) {
	switch op.Action {
	case "update":
		h, vm, e := master.ControllerIDs(node, instance)
		if e != nil || op.UpdatePlan == nil || h <= 0 || vm <= 0 || op.UpdatePlan.HostID != h || op.UpdatePlan.InstanceID != vm {
			return master.NodeResult{}, failure("调配任务与当前控制器绑定不符，已停止下发")
		}
		result, err := c.applyUpdate(ctx, instance, op, op.UpdatePlan, true)
		if result.Pending {
			return result, err
		}
		return c.confirmUpdate(ctx, instance, op, result, err)
	case "recreate":
		op.OS, op.OSType = instance.OS, instance.OSType
		if node.Type == "hyperv" && instance.ControllerVMID != "" && instance.Network["_qz_hyperv_origin"] == instance.ControllerVMID && !master.ManagedTemplate(node.Type, op.OS) {
			op.OS += "-guest.vhdx"
		}
		if instance.State == "failed" {
			return c.createManaged(ctx, node, instance, op)
		}
		op.Action = "reinstall"
	case "create":
		return c.createManaged(ctx, node, instance, op)
	case "reset_network", "create_snapshot", "restore_snapshot", "remove_snapshot", "create_backup", "restore_backup", "remove_backup":
		return c.Execute(ctx, node, instance, op)
	}
	if op.Action != "reinstall" {
		return master.NodeResult{}, nodeError{cause: domain.UnsupportedOperation(op.Action), rejected: true}
	}
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return master.NodeResult{}, err
	}
	if hostID == 0 || instanceID == 0 {
		return master.NodeResult{}, failure("实例缺少新控制器绑定")
	}
	if strings.EqualFold(instance.OSType, "windows") != strings.EqualFold(op.OSType, "windows") {
		return master.NodeResult{}, failure("镜像系统类型与虚拟机 Guest 绑定类型不同，请先更新控制器 Guest 绑定")
	}
	var capabilities struct {
		GuestBootstrap struct {
			IdentityInjection bool `json:"identityInjection"`
		} `json:"guest-bootstrap.v1"`
	}
	if err := c.call(ctx, hostID, 0, "capabilities", "", nil, &capabilities); err != nil {
		return master.NodeResult{}, nodeError{message: "读取宿主机能力: " + err.Error()}
	}
	if !capabilities.GuestBootstrap.IdentityInjection {
		return master.NodeResult{}, failure("宿主机尚未提供镜像 Guest 身份初始化，系统盘未更改")
	}
	catalog, err := c.media(ctx, hostID, true)
	if err != nil {
		return master.NodeResult{}, nodeError{message: "获取宿主机镜像目录: " + err.Error()}
	}
	var selected *mediaItem
	for _, item := range catalog {
		if item.Kind == "image" && item.Name == op.OS {
			if selected != nil {
				return master.NodeResult{}, failure("宿主机系统镜像名称重复: " + op.OS)
			}
			copy := item
			selected = &copy
		}
	}
	platform := node.Type
	if platform == "" {
		platform = "hyperv"
	}
	if selected == nil || selected.ID <= 0 || !master.ManagedTemplate(platform, selected.Name) || (selected.GuestOS != "linux" && selected.GuestOS != "windows") || (selected.GuestOS == "windows") != (op.OSType == "windows") {
		return master.NodeResult{}, failure("宿主机系统镜像未找到: " + op.OS)
	}
	if op.Password == "" {
		return master.NodeResult{}, failure("重装任务缺少系统密码")
	}
	stages := []struct {
		action, suffix string
		params         any
	}{
		{"power", "/reinstall/stop", map[string]any{"action": "force_off"}},
		{"disk.reinstall", "/reinstall/disk", map[string]any{"mediaId": selected.ID, "mediaRef": selected.Ref}},
		{"power", "/reinstall/start", map[string]any{"action": "start"}},
	}
	for index, stage := range stages {
		if err := c.call(ctx, hostID, instanceID, stage.action, op.TaskID+stage.suffix, stage.params, nil); err != nil {
			return master.NodeResult{}, provisionStageError(stage.action, err, index > 0)
		}
	}
	status, err := c.GuestStatus(ctx, node, instance)
	if err != nil {
		return master.NodeResult{}, provisionStageError("guest.status", err, true)
	}
	if status.State != "online" {
		return master.NodeResult{}, nodeError{cause: domain.ErrGuestRestarting, started: true}
	}
	username := "root"
	if strings.EqualFold(op.OSType, "windows") {
		username = "Administrator"
	}
	if err := c.call(ctx, hostID, instanceID, "guest.password", op.TaskID+"/reinstall/password", map[string]any{"username": username, "password": op.Password}, nil); err != nil {
		return master.NodeResult{}, provisionStageError("guest.password", err, true)
	}
	if instance.Network["eth1"] == nil && managedNIC(instance) == 0 {
		return master.NodeResult{State: "running"}, nil
	}
	if _, err := c.applyNetwork(ctx, node, instance, master.Operation{TaskID: op.TaskID + "/reinstall/network"}); err != nil {
		return master.NodeResult{}, provisionStageError("network.apply", err, true)
	}
	return master.NodeResult{State: "running"}, nil
}

func provisionStageError(stage string, err error, started bool) error {
	var rejected interface{ Rejected() bool }
	return nodeError{cause: domain.ProvisionStage(stage, err), rejected: errors.As(err, &rejected) && rejected.Rejected(), started: started}
}

func managedOption(i master.Instance, key string) int64 {
	opts, _ := i.Network["_qz_creation_options"].(map[string]any)
	// JSON stored in a map decodes numbers as float64. Sprint uses exponents
	// for large PVE IDs, which would silently drop the selected bridge/pool.
	if n, ok := opts[key].(float64); ok {
		if n > 0 && n < 1<<53 && float64(int64(n)) == n {
			return int64(n)
		}
		return 0
	}
	id, err := strconv.ParseInt(fmt.Sprint(opts[key]), 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}
func managedNIC(i master.Instance) int64 {
	if managedOption(i, "managed_network_id") == 0 {
		return 0
	}
	return managedOption(i, "managed_nic_id")
}

func (c *Client) createManaged(ctx context.Context, node master.Node, i master.Instance, op master.Operation) (master.NodeResult, error) {
	hostID, instanceID, err := master.ControllerIDs(node, i)
	if err != nil || hostID <= 0 || instanceID <= 0 || op.Password == "" {
		return master.NodeResult{}, failure("缺少宿主机、实例标识或初始化密码")
	}
	media, err := c.media(ctx, hostID, op.Action == "recreate")
	if err != nil {
		return master.NodeResult{}, err
	}
	var selected mediaItem
	for _, item := range media {
		if item.Kind == "image" && item.Name == op.OS && master.ManagedTemplate(node.Type, item.Name) {
			if selected.ID != 0 {
				return master.NodeResult{}, failure("模板名称重复")
			}
			selected = item
		}
	}
	if selected.ID <= 0 || selected.Generation == 0 || selected.VirtualSize == 0 || (selected.GuestOS != "linux" && selected.GuestOS != "windows") || (selected.GuestOS == "windows") != (op.OSType == "windows") {
		return master.NodeResult{}, failure("请选择与系统归属一致的已注入模板")
	}
	p := map[string]any{"name": i.Name, "cpu": i.CPU, "memoryBytes": uint64(i.MemoryMB) << 20, "systemBytes": max(selected.VirtualSize, uint64(managedOption(i, "os_size"))<<30), "generation": selected.Generation, "guestOs": selected.GuestOS, "mediaId": selected.ID, "storagePoolId": managedOption(i, "managed_pool_id"), "systemDiskId": managedOption(i, "managed_system_id"), "start": true, "password": op.Password}
	if i.DiskGB > 0 {
		p["dataBytes"] = uint64(i.DiskGB) << 30
		p["dataDiskId"] = managedOption(i, "managed_data_id")
	}
	if op.Action == "recreate" {
		p["rebuildFailed"] = true
	}
	if managedOption(i, "managed_pool_id") == 0 || managedOption(i, "managed_system_id") == 0 || (i.Network["eth1"] != nil && managedNIC(i) == 0) {
		return master.NodeResult{}, failure("缺少原始存储池、系统盘或网卡绑定，请检查实例配置")
	}
	if nic := managedNIC(i); nic > 0 {
		var networks []struct {
			ID       int64
			Role     string
			NATPool  string
			IPSource string
		}
		if err := c.call(ctx, hostID, 0, "network.catalog", "", nil, &networks); err != nil {
			return master.NodeResult{}, err
		}
		primary, _ := i.Network["eth1"].(map[string]any)
		ip, _ := primary["ip"].(string)
		matched := false
		for _, network := range networks {
			if network.ID != managedOption(i, "managed_network_id") {
				continue
			}
			if i.Network["is_nat"] == true && network.Role != "nat" {
				return master.NodeResult{}, failure("共享 IP 需要 NAT 网卡")
			}
			if network.Role == "nat" {
				if network.IPSource == "line" {
					network.NATPool, _ = primary["poolCidr"].(string)
					if network.NATPool == "" {
						network.NATPool = master.NATNetworkCIDR
					}
					p["lineCidr"] = network.NATPool
				}
				_, pool, err := net.ParseCIDR(network.NATPool)
				if err != nil || !pool.Contains(net.ParseIP(ip)) {
					return master.NodeResult{}, failure("共享 IP 超出宿主机 NAT 网段")
				}
			}
			matched = true
		}
		if !matched {
			return master.NodeResult{}, failure("所选宿主机网络已移除")
		}
		mask, _ := primary["netmask"].(string)
		gw, _ := primary["gateway"].(string)
		ones, bits := net.IPMask(net.ParseIP(mask).To4()).Size()
		if bits != 32 || ones == 0 || net.ParseIP(ip).To4() == nil {
			return master.NodeResult{}, failure("请填写静态 IPv4 和掩码")
		}
		var dns []string
		for _, k := range []string{"dns1", "dns2"} {
			v, _ := primary[k].(string)
			if v == "" {
				v, _ = node.Options[k].(string)
			}
			if v != "" {
				dns = append(dns, v)
			}
		}
		p["networkId"], p["attachmentId"] = managedOption(i, "managed_network_id"), nic
		p["initialNetwork"] = map[string]any{"cidr": fmt.Sprintf("%s/%d", ip, ones), "gateway": gw, "dns": dns}
	}
	var bps uint64
	bandwidth, configured := master.InstanceConfiguration(i.Network)["bandwidth"]
	if configured {
		bps, err = bandwidthBits(bandwidth)
		if err != nil {
			return master.NodeResult{}, err
		}
		if bps > 0 && managedNIC(i) == 0 {
			return master.NodeResult{}, failure("未指定主网卡，无法设置出站带宽")
		}
	}
	var vm observation
	if err := c.call(ctx, hostID, instanceID, "instance.create", op.TaskID, p, &vm); err != nil {
		return master.NodeResult{}, err
	}
	if vm.Name != i.Name || vm.GUID == "" || powerState(vm.State) != "running" {
		return master.NodeResult{}, failure("开通结果与实例标识或电源状态不一致")
	}
	if nic := managedNIC(i); configured && nic > 0 && !vm.hasBandwidth(nic, bps) {
		if err := c.setBandwidth(ctx, hostID, instanceID, nic, op.TaskID, bps, false); err != nil {
			return master.NodeResult{}, provisionStageError("network.enabled", err, true)
		}
	}
	return master.NodeResult{State: "running"}, nil
}
