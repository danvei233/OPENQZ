package managednode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"openqz/domain"
	hostwire "openqz/host-protocol"
	"openqz/internal/hostcontrol"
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
		if instance.State == "failed" {
			return c.createManaged(ctx, node, instance, op)
		}
	case "create":
		return c.createManaged(ctx, node, instance, op)
	case "reset_network", "create_snapshot", "restore_snapshot", "remove_snapshot", "create_backup", "restore_backup", "remove_backup":
		return c.Execute(ctx, node, instance, op)
	}
	if op.Action != "reinstall" && op.Action != "recreate" {
		return master.NodeResult{}, nodeError{cause: domain.UnsupportedOperation(op.Action), rejected: true}
	}
	hostID, instanceID, err := master.ControllerIDs(node, instance)
	if err != nil {
		return master.NodeResult{}, err
	}
	if hostID == 0 || instanceID == 0 {
		return master.NodeResult{}, failure("实例缺少新控制器绑定")
	}
	crossOS := strings.EqualFold(instance.OSType, "windows") != strings.EqualFold(op.OSType, "windows")
	var capabilities struct {
		GuestBootstrap struct {
			IdentityInjection          bool `json:"identityInjection"`
			CrossOSReinstall           bool `json:"crossOSReinstall"`
			ConfiguredCrossOSReinstall bool `json:"configuredCrossOSReinstall"`
			WindowsDataActivation      bool `json:"windowsDataActivation"`
		} `json:"guest-bootstrap.v1"`
	}
	if err := c.call(ctx, hostID, 0, "capabilities", "", nil, &capabilities); err != nil {
		return master.NodeResult{}, nodeError{message: "读取宿主机能力: " + err.Error()}
	}
	if !capabilities.GuestBootstrap.IdentityInjection {
		return master.NodeResult{}, failure("宿主机尚未提供镜像 Guest 身份初始化，系统盘未更改")
	}
	if crossOS && !capabilities.GuestBootstrap.CrossOSReinstall {
		return master.NodeResult{}, failure("当前宿主机控制器不支持 Windows 与 Linux 互换重装，请先升级控制器，系统盘未更改")
	}
	catalog, err := c.media(ctx, hostID, true)
	if err != nil {
		return master.NodeResult{}, nodeError{message: "获取宿主机镜像目录: " + err.Error()}
	}
	platform := node.Type
	if platform == "" {
		platform = "hyperv"
	}
	selected, ok := selectedTemplate(catalog, platform, instance, op)
	if !ok {
		return master.NodeResult{}, failure("宿主机系统镜像未找到或系统类型不匹配: " + op.OS)
	}
	if op.Password == "" {
		return master.NodeResult{}, failure("重装任务缺少系统密码")
	}
	var vm reinstallVM
	if err := c.call(ctx, hostID, instanceID, "get", "", nil, &vm); err != nil {
		return master.NodeResult{}, err
	}
	data, err := checkReinstallDisk(vm, selected, crossOS)
	if err != nil {
		return master.NodeResult{}, err
	}
	configureNetwork := instance.Network["eth1"] != nil || managedNIC(instance) != 0
	if crossOS && (managedOption(instance, "managed_system_id") == 0 || instance.ControllerVMID != "") {
		var records []struct {
			HostID, ID int64
			State      string
		}
		if err := c.call(ctx, hostID, 0, "instance.records", "", nil, &records); err != nil {
			return master.NodeResult{}, err
		}
		found, ready := false, false
		for _, record := range records {
			if record.HostID == hostID && record.ID == instanceID {
				found, ready = true, record.State == "ready"
				break
			}
		}
		if !ready {
			// A failed or deleting reservation is never a configured import.
			if found || !capabilities.GuestBootstrap.ConfiguredCrossOSReinstall {
				return master.NodeResult{}, failure("控制器没有可更新的实例托管记录，无法跨系统重装，系统盘未更改")
			}
			if err := vm.checkImport(node, instance, configureNetwork); err != nil {
				return master.NodeResult{}, err
			}
		}
	}
	diskParams := map[string]any{"mediaId": selected.ID, "mediaRef": selected.Ref}
	// Keep the original payload for same-OS tasks already accepted before an upgrade.
	if crossOS {
		diskParams["guestOs"] = selected.GuestOS
	}
	stages := []struct {
		action, suffix string
		params         any
	}{
		{"power", "/reinstall/stop", map[string]any{"action": "force_off"}},
		{"disk.reinstall", "/reinstall/disk", diskParams},
		{"power", "/reinstall/start", map[string]any{"action": "start"}},
	}
	for index, stage := range stages {
		if err := c.call(ctx, hostID, instanceID, stage.action, op.TaskID+stage.suffix, stage.params, nil); err != nil {
			return master.NodeResult{}, provisionStageError(stage.action, err, index > 0)
		}
	}
	instance.OS, instance.OSType = op.OS, op.OSType
	status, err := c.GuestStatus(ctx, node, instance)
	if err != nil {
		return master.NodeResult{}, provisionStageError("guest.status", err, true)
	}
	if status.State != "online" {
		return master.NodeResult{}, nodeError{cause: domain.ErrGuestRestarting, started: true}
	}
	if crossOS && len(status.Environment) > 0 {
		var env struct{ OS string }
		if json.Unmarshal(status.Environment, &env) != nil || (env.OS != "" && env.OS != selected.GuestOS) {
			return master.NodeResult{}, nodeError{cause: domain.ErrGuestRestarting, started: true}
		}
	}
	username := "root"
	if selected.GuestOS == "windows" {
		username = "Administrator"
	}
	if err := c.call(ctx, hostID, instanceID, "guest.password", op.TaskID+"/reinstall/password", map[string]any{"username": username, "password": op.Password}, nil); err != nil {
		return master.NodeResult{}, provisionStageError("guest.password", err, true)
	}
	if configureNetwork {
		if _, err := c.applyNetwork(ctx, node, instance, master.Operation{TaskID: op.TaskID + "/reinstall/network"}); err != nil {
			return master.NodeResult{}, provisionStageError("network.apply", err, true)
		}
	}
	if selected.GuestOS == "windows" && capabilities.GuestBootstrap.WindowsDataActivation && data != nil {
		target := map[string]any{"volumeId": data.ID, "sizeBytes": data.Size}
		if err := c.call(ctx, hostID, instanceID, "guest.activate-data", op.TaskID+"/reinstall/data", target, nil); err != nil {
			return master.NodeResult{}, provisionStageError("guest.activate-data", err, true)
		}
	}
	return master.NodeResult{State: "running"}, nil
}

type reinstallVM struct {
	observation
	Generation int
}

func (vm reinstallVM) checkImport(node master.Node, instance master.Instance, configureNetwork bool) error {
	origin, imported := instance.Network["_qz_hyperv_origin"]
	if instance.ControllerVMID == "" || !strings.EqualFold(instance.ControllerVMID, vm.GUID) ||
		instance.Name == "" || instance.Name != vm.Name || (imported && origin != instance.ControllerVMID) {
		return failure("导入实例与宿主机虚拟机绑定不匹配，系统盘未更改")
	}
	seen := map[int64]bool{}
	for _, d := range vm.Disks {
		if d.ID <= 0 || seen[d.ID] || (d.Role != "system" && d.Role != "data") || d.Size == 0 || d.Parent != "" {
			return failure("导入实例磁盘绑定不完整或存在差分盘，系统盘未更改")
		}
		seen[d.ID] = true
	}
	if configureNetwork {
		_, err := networkChanges(node, instance, vm.observation)
		return err
	}
	return nil
}

func checkReinstallDisk(vm reinstallVM, selected mediaItem, crossOS bool) (*observedDisk, error) {
	if vm.Generation != 0 && vm.Generation != selected.Generation {
		return nil, failure(fmt.Sprintf("镜像代次 Gen%d 与虚拟机 Gen%d 不匹配，系统盘未更改", selected.Generation, vm.Generation))
	}
	var system, data *observedDisk
	for i := range vm.Disks {
		if d := &vm.Disks[i]; len(vm.Disks) == 2 && d.Role == "data" && d.ID > 0 && d.Size > 0 && d.Parent == "" {
			data = d
		}
		if vm.Disks[i].Role != "system" {
			continue
		}
		if system != nil {
			return nil, failure("虚拟机系统盘绑定不唯一，系统盘未更改")
		}
		system = &vm.Disks[i]
	}
	if crossOS && (vm.Generation == 0 || system == nil || system.Size == 0) {
		return nil, failure("未能确认虚拟机代次或系统盘容量，系统盘未更改")
	}
	if system != nil && system.Parent != "" {
		return nil, failure("系统盘仍有快照或差分盘，请先确认快照已合并，系统盘未更改")
	}
	if system != nil && system.Size > 0 && selected.VirtualSize > system.Size {
		return nil, failure(fmt.Sprintf("镜像需要 %.1f GiB，当前系统盘仅 %.1f GiB，请先扩容系统盘", float64(selected.VirtualSize)/(1<<30), float64(system.Size)/(1<<30)))
	}
	if system == nil || data == nil || system.ID <= 0 || system.ID == data.ID {
		return nil, nil
	}
	return data, nil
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
	// Once admitted, follow the original receipt. The template, catalog and
	// network may change while a large disk is being copied.
	if reader, ok := c.Hub.(interface {
		TaskByKey(context.Context, int64, string) (hostcontrol.Task, error)
	}); ok && op.TaskID != "" {
		t, lookupErr := reader.TaskByKey(ctx, hostID, requestKey(hostID, instanceID, "instance.create", op.TaskID))
		switch {
		case lookupErr == nil:
			if t.ID <= 0 || t.HostID != hostID || t.InstanceID != instanceID || t.Action != "instance.create" {
				return master.NodeResult{}, nodeError{message: "开通回执与当前实例不符，已暂停下发"}
			}
			switch t.State {
			case "succeeded":
				var vm observation
				if json.Unmarshal(t.Result, &vm) != nil {
					return master.NodeResult{}, nodeError{message: "开通回执格式异常，正在核对"}
				}
				return c.finishCreate(ctx, hostID, instanceID, i, op, vm)
			case "failed":
				return master.NodeResult{}, failure(t.Error)
			default:
				return master.NodeResult{}, c.createProgress(ctx, t)
			}
		case !errors.Is(lookupErr, hostcontrol.ErrMissing):
			return master.NodeResult{}, nodeError{message: "暂时无法读取开通回执，正在重试查询"}
		}
	}
	media, err := c.media(ctx, hostID, op.Action == "recreate")
	if err != nil {
		return master.NodeResult{}, err
	}
	selected, ok := selectedTemplate(media, node.Type, i, op)
	if !ok {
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
	if _, _, err := createBandwidth(i); err != nil {
		return master.NodeResult{}, err
	}
	var vm observation
	if err := c.invoke(ctx, hostID, instanceID, "instance.create", op.TaskID, p, &vm, true); err != nil {
		return master.NodeResult{}, err
	}
	return c.finishCreate(ctx, hostID, instanceID, i, op, vm)
}

func (c *Client) createProgress(ctx context.Context, t hostcontrol.Task) error {
	detail := "等待宿主机接单"
	if t.State == "running" {
		detail = "正在创建虚拟机，等待阶段回报"
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		res, err := c.Hub.Query(probe, t.HostID, hostwire.Operation{Action: "task.get", LookupTaskID: t.ID})
		var live struct {
			ID, InstanceID int64
			State          string
			Progress       struct {
				Stage       string
				Done, Total uint64
				UpdatedAt   time.Time
			}
		}
		if err == nil && res.State == "succeeded" && json.Unmarshal(res.Result, &live) == nil && live.ID == t.ID && live.InstanceID == t.InstanceID {
			p := live.Progress
			if live.State == "running" {
				// Only expose fixed stage labels and measured counters, never host paths or credentials.
				if stage := map[string]string{
					"prepare": "正在核对镜像、内存和存储空间", "disks": "正在创建虚拟机和磁盘",
					"copy": "正在复制系统盘", "convert": "正在转换系统盘", "attach": "正在挂载磁盘和配置网卡",
					"boot": "正在启动虚拟机", "guest": "已启动，等待 Guest 上线", "password": "正在设置系统密码", "network": "正在配置网络",
					"data": "正在准备 Windows 数据盘",
				}[p.Stage]; stage != "" {
					detail = stage
				}
				if p.Stage == "copy" && p.Total > 0 && p.Done <= p.Total && p.Total <= 64<<40 {
					detail += fmt.Sprintf(" %d%%（%.1f / %.1f GiB）", p.Done*100/p.Total, float64(p.Done)/(1<<30), float64(p.Total)/(1<<30))
					if age := time.Since(p.UpdatedAt); !p.UpdatedAt.IsZero() && age > time.Minute && p.Done < p.Total {
						detail += fmt.Sprintf("，%d 秒未收到新增写入进度", int(age.Seconds()))
					}
				}
			} else if live.State == "succeeded" || live.State == "failed" {
				detail = "正在确认宿主机最终回执"
			}
		} else if err != nil || res.State != "succeeded" {
			detail = "暂未取得实时进度，正在核对原任务"
		}
	}
	return nodeError{message: fmt.Sprintf("宿主机任务 %d：%s", t.ID, detail), started: t.State == "running", waiting: true}
}

func createBandwidth(i master.Instance) (uint64, bool, error) {
	value, ok := master.InstanceConfiguration(i.Network)["bandwidth"]
	if !ok {
		return 0, false, nil
	}
	bps, err := bandwidthBits(value)
	if err == nil && bps > 0 && managedNIC(i) == 0 {
		err = failure("未指定主网卡，无法设置出站带宽")
	}
	return bps, true, err
}

func (c *Client) finishCreate(ctx context.Context, hostID, instanceID int64, i master.Instance, op master.Operation, vm observation) (master.NodeResult, error) {
	bps, configured, err := createBandwidth(i)
	if err != nil {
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
