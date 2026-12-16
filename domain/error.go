// Package domain owns errors shared by the master and host controller.
package domain

import (
	"errors"
	"fmt"
	"strconv"
)

// Use errors.Is for classification. Keep messages separate from wire status codes.
var (
	ErrNotFound            = errors.New("找不到对应的记录，请刷新后重试")
	ErrImportedDeletion    = errors.New("该实例由旧系统导入，缺少新控制器的磁盘归属记录。请核对并接管存储后再删除")
	ErrInvalid             = errors.New("请求参数有误，请检查填写的内容")
	ErrUnauthorized        = errors.New("账号或密码错误，或登录已失效，请重新登录")
	ErrForbidden           = errors.New("当前账号没有此操作权限")
	ErrConflict            = errors.New("操作与当前记录或任务状态冲突，请刷新后查看详细状态和任务记录")
	ErrPasswordMismatch    = errors.New("原密码错误")
	ErrPasswordLength      = fmt.Errorf("%w：密码长度须为 8–72 字节", ErrInvalid)
	ErrPanelPasswordLength = fmt.Errorf("%w：面板密码长度须为 6–72 字节", ErrInvalid)
	ErrAdminVerifier       = fmt.Errorf("%w：导入的管理员密码校验信息无效", ErrInvalid)
	ErrNodeURL             = fmt.Errorf("%w：节点地址须以 http:// 或 https:// 开头，仅填写主机地址和端口", ErrInvalid)
	ErrControllerID        = fmt.Errorf("%w：控制器绑定编号无效", ErrInvalid)
	ErrNodeState           = fmt.Errorf("%w：节点返回的云主机状态无法识别，请刷新后重试", ErrConflict)

	ErrPairInvalid       = errors.New("配对请求无效")
	ErrPairExpired       = errors.New("配对码无效、已使用或已过期")
	ErrPairPending       = errors.New("等待宿主机完成配对")
	ErrCertConfig        = fmt.Errorf("%w：请检查主控的证书配置文件和签发命令", ErrInvalid)
	ErrCertIssuer        = fmt.Errorf("%w：请填写有效的签发邮箱、DNS 服务商及验证凭据", ErrInvalid)
	ErrCertHost          = fmt.Errorf("%w：请填写完整域名和 8000–8111 之间的端口，每个节点使用独立域名", ErrInvalid)
	ErrCertChanged       = fmt.Errorf("%w：证书配置有更新，请刷新后重试", ErrInvalid)
	ErrCertBusy          = fmt.Errorf("%w：当前有证书任务正在执行，请稍后再试", ErrInvalid)
	ErrCertPending       = fmt.Errorf("%w：请先完成签发设置并启用节点证书", ErrInvalid)
	ErrLinePool          = fmt.Errorf("%w：继承线路的网卡需要从主控开通并分配地址", ErrInvalid)
	ErrSubnet            = fmt.Errorf("%w：请检查 NAT 私网网段（/8 到 /30）及网关", ErrInvalid)
	ErrPlacementImage    = fmt.Errorf("%w：请重新选择当前宿主机上可用的 Guest 系统模板", ErrInvalid)
	ErrPlacement         = fmt.Errorf("%w：请在宿主机的地区与线路中绑定同平台、同线路的资源节点", ErrInvalid)
	ErrHostAuth          = errors.New("宿主机认证失败")
	ErrHostName          = fmt.Errorf("%w：宿主机显示名最多 64 个字符，请勿使用控制字符", ErrInvalid)
	ErrHostLimit         = errors.New("请求过多，请稍后再试")
	ErrHostOffline       = errors.New("宿主机当前离线")
	ErrPairCollision     = errors.New("配对码重复，请重新生成")
	ErrHostMissing       = errors.New("找不到宿主机或任务记录，请刷新后重试")
	ErrRequestConflict   = errors.New("该请求编号已用于其他操作，请刷新后重新提交")
	ErrBusy              = errors.New("该云主机已有任务在执行，请等待任务完成")
	ErrTaskRunning       = errors.New("任务正在执行，请稍后查看结果")
	ErrTaskConflict      = errors.New("任务编号已用于其他请求，请刷新后重试")
	ErrGuestAccess       = errors.New("当前账号没有执行此来宾操作的权限")
	ErrGuestOffline      = errors.New("来宾服务离线，请确认云主机已开机且来宾服务已启动")
	ErrGuestRestarting   = errors.New("正在等待重装后的来宾服务连接，请稍后查看任务进度")
	ErrGuestUnsupported  = errors.New("来宾服务暂未提供此功能，请检查代理版本和配置")
	ErrGuestChanged      = errors.New("来宾连接已更新，请重新连接")
	ErrGuestTerminal     = errors.New("来宾终端暂时无法连接，请检查来宾服务状态")
	ErrTerminalSession   = errors.New("终端会话已失效，请重新连接")
	ErrTerminalLimit     = errors.New("终端连接数已达上限，请先关闭闲置终端")
	ErrStorageGrowth     = errors.New("存储池可用空间不足，请降低扩容目标或增加存储空间")
	ErrStorageLocation   = errors.New("存储池目录不可用，请检查磁盘和目录设置")
	ErrDiskSize          = errors.New("单块虚拟磁盘最大支持 64 TiB")
	ErrMediaUnavailable  = errors.New("安装镜像已失效，请刷新镜像列表后重新选择")
	ErrColdBackup        = errors.New("请先关闭云主机，再创建冷备份")
	ErrBackupChain       = errors.New("磁盘仍有快照链，请先处理快照再备份")
	ErrRouterMissing     = errors.New("请先在端口映射设置中配置爱快路由器")
	ErrRouterRuleMissing = errors.New("爱快路由器上找不到该映射，请刷新端口列表")
	ErrRouterRuleChanged = errors.New("爱快路由器上的规则已变更，请核对后重试")
	ErrMappingTarget     = errors.New("映射目标与来宾服务设置的地址不一致，请先同步网络配置")
	ErrRescueOnly        = errors.New("当前灾备策略仅允许转发远程登录端口")
	ErrMappingRange      = errors.New("公网端口超出允许转发的范围，请换用范围内的端口")
	ErrNATReserved       = errors.New("该内网地址已分配给其他网卡，请选择空闲地址")
	ErrMappingExists     = errors.New("端口映射已存在，请刷新后查看")
	ErrHostTimeout       = errors.New("等待节点响应超时，请先查看任务记录，确认执行结果后再操作")
	ErrService           = errors.New("服务暂时无法完成请求，请稍后重试")
	ErrUnknown           = errors.New("操作未完成，请联系技术人员查看对应时间的系统日志")
	ErrHostBodySize      = fmt.Errorf("%w：宿主机请求内容超过 68 KiB，请减少提交的内容", ErrInvalid)
)

func formatBytes(n uint64) string {
	for _, u := range []struct {
		size uint64
		unit string
	}{{1 << 40, "TiB"}, {1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if n >= u.size && n%u.size == 0 {
			return strconv.FormatUint(n/u.size, 10) + " " + u.unit
		}
	}
	return strconv.FormatUint(n, 10) + " 字节"
}

func InsufficientCapacity(resource string, allocated, requested, limit uint64) error {
	name, unit := "云主机数量", " 台"
	switch resource {
	case "cpu":
		name, unit = " CPU 配额", " 核"
	case "memory":
		name = "内存配额"
	case "instances":
	default:
		return errors.New("宿主机可用资源不足，请调整配置或选择其他节点")
	}
	format := func(n uint64) string {
		if resource == "memory" {
			if n >= 1<<30 && n%(1<<20) == 0 {
				return strconv.FormatFloat(float64(n)/(1<<30), 'f', -1, 64) + " GiB"
			}
			return formatBytes(n)
		}
		return strconv.FormatUint(n, 10) + unit
	}
	available := limit - min(limit, allocated)
	gap := requested - min(requested, available)
	excess := allocated - min(limit, allocated)
	info := fmt.Sprintf("宿主机%s不足：上限 %s，已分配 %s，本次申请 %s", name, format(limit), format(allocated), format(requested))
	if gap > 0 && excess <= ^uint64(0)-gap {
		info += "，还差 " + format(gap+excess)
	}
	if resource == "memory" {
		info += "。按虚拟机启动内存合计，含已关机实例和预留容量"
	}
	return errors.New(info + "。请减少申请量或联系管理员提高上限")
}

func HostTaskWaiting(id int64, state string) error {
	return fmt.Errorf("宿主机任务 %d 仍在%s，请稍后查看任务记录", id, TaskState(state))
}

func ProvisionStage(stage string, err error) error {
	label := map[string]string{"power": "切换电源状态", "disk.reinstall": "重装系统盘", "guest.status": "检查来宾服务", "guest.password": "设置系统密码", "network.apply": "配置网络"}[stage]
	if label == "" {
		label = "初始化云主机"
	}
	return fmt.Errorf("%s失败：%w", label, err)
}

func StorageShortage(pool, size uint64) error {
	return fmt.Errorf("存储池 %d 中没有可用空间达到 %s 的目录，请选择其他存储池或减少磁盘容量", pool, formatBytes(size))
}

func PortOccupied(rule string) error {
	return fmt.Errorf("爱快规则 %s 已占用该名称或公网端口和协议组合，请更换名称或选择空闲端口", rule)
}

func RouterLogin(code int) error {
	return fmt.Errorf("爱快路由器登录失败（错误码 %d），请核对账号和密码", code)
}

var ErrRouterSession = errors.New("爱快管理会话已过期，请重新登录")

func RouterHTTP(status int) error {
	if status == 401 {
		return ErrRouterSession
	}
	return fmt.Errorf("爱快管理接口请求失败（状态码 %d），请检查路由器地址和服务状态", status)
}

func RouterOperation(code int) error {
	return fmt.Errorf("爱快路由器未完成端口映射操作（错误码 %d），请核对规则和管理权限", code)
}

func FixedForwardPort(port uint64) error {
	return fmt.Errorf("该映射的宿主机转发端口固定为 %d，请使用此端口", port)
}

var fields = map[string]string{
	"cpu": "CPU 核数", "cpuLimit": "CPU 使用率上限", "cpu_limit": "CPU 使用率上限", "limitCpu": "镜像最低 CPU 核数",
	"memoryGB": "内存（GB）", "limitMemory": "镜像最低内存（GB）", "limitMemoryMB": "镜像最低内存（MB）", "ram_start": "动态内存起始值",
	"dataDiskGB": "数据盘容量（GB）", "os_size": "系统盘容量（GB）", "sort": "排序值",
	"data_disk_maxiops": "数据盘读写次数上限", "data_iops_max": "数据盘读写次数上限",
	"os_disk_maxiops": "系统盘读写次数上限", "os_iops_max": "系统盘读写次数上限",
	"os_read": "系统盘读取限速", "os_write": "系统盘写入限速", "data_read": "数据盘读取限速", "data_write": "数据盘写入限速",
	"bandwidth": "出站带宽", "bandwidth_in": "入站带宽", "trafficGB": "流量（GB）", "ipNum": "IP 数量",
	"portNum": "端口数量", "domainNum": "域名数量", "backupNum": "备份数量", "snapshotNum": "快照数量",
	"vlanid1": "主网卡虚拟局域网编号", "vlanid2": "副网卡虚拟局域网编号", "resolution": "显示分辨率",
	"gpuResolution": "显示分辨率", "gpuCapacity": "显存容量", "gpu_capacity": "显存容量", "metal": "嵌套虚拟化",
	"memory_dynamic": "动态内存", "diff_disk": "差分磁盘", "open_gpu": "显卡", "is_nat": "地址转换", "is_vnc": "远程控制台", "mdevid": "显卡设备编号",
}

func FieldName(key string) string {
	if label := fields[key]; label != "" {
		return label
	}
	return "该配置项"
}

func InvalidNumber(key string, low, high float64, integer bool) error {
	kind := "数字"
	if integer {
		kind = "整数"
	}
	return fmt.Errorf("%w：%s须填写 %s 至 %s 之间的%s", ErrInvalid, FieldName(key), strconv.FormatFloat(low, 'f', -1, 64), strconv.FormatFloat(high, 'f', -1, 64), kind)
}

func TaskState(state string) string {
	switch state {
	case "pending", "running", "applying":
		return "处理中"
	case "queued":
		return "排队中"
	case "failed":
		return "失败"
	case "succeeded", "applied":
		return "已完成"
	case "cancelled":
		return "已取消"
	case "restoring":
		return "恢复中"
	default:
		return "结果待确认"
	}
}

func DiskName(role string) string {
	if role == "system" {
		return "系统盘"
	}
	return "数据盘"
}

func DiskShrink(role string, current, target uint64) error {
	return fmt.Errorf("%s当前容量为 %s，仅支持扩容，请将目标容量从 %s 调高", DiskName(role), formatBytes(current), formatBytes(target))
}

var (
	ErrVMName               = errors.New("云主机名称无效，请修改后重试")
	ErrVMFields             = errors.New("请至少选择一项需要修改的配置")
	ErrVMSpec               = errors.New("请检查云主机名称、代数、配置和操作系统类型")
	ErrRebuildIdentity      = errors.New("原始开通配置或虚拟机归属与记录不一致，请先核对实例、存储和网卡绑定")
	ErrWebDomain            = errors.New("请填写完整网站域名，例如 www.example.com")
	ErrWebOccupied          = errors.New("该域名或宿主机监听端口已被其他服务占用")
	ErrVCPU                 = errors.New("请检查分配给云主机的 CPU 核数")
	ErrStartupMemory        = errors.New("启动内存至少为 32 MiB，且须为整数 MiB")
	ErrDiskEdit             = errors.New("请填写磁盘目标容量或读写次数上限")
	ErrBootDevice           = errors.New("请至少选择一个启动设备")
	ErrPowerAction          = errors.New("电源操作无效，请重新选择")
	ErrSystemDisk           = errors.New("请先为云主机配置系统盘")
	ErrDiskOffline          = errors.New("请先关闭云主机，再更换磁盘")
	ErrDiskFile             = errors.New("请先确认虚拟磁盘文件存在且已独立存储")
	ErrTemplate             = errors.New("请选择已安装来宾代理的系统模板")
	ErrTemplateMismatch     = errors.New("所选模板的虚拟机代数或系统盘容量不匹配")
	ErrImageOwnership       = errors.New("镜像系统归属与所选来宾系统不匹配")
	ErrMediaSelection       = errors.New("缺少镜像编号，请刷新镜像列表后重新选择")
	ErrMediaType            = errors.New("请选择有效的镜像类型")
	ErrMediaDuplicate       = errors.New("镜像已登记，请刷新镜像列表")
	ErrStorageType          = errors.New("请选择备份、快照、系统盘或数据盘存储池")
	ErrStorageDirectory     = errors.New("请填写完整的存储目录路径，各目录须互不重复")
	ErrStorageConfig        = errors.New("存储池的编号、名称或目录缺失或重复")
	ErrSnapshotName         = errors.New("快照编号或名称无效，请刷新后重试")
	ErrSnapshotConflict     = errors.New("快照编号已被使用，请刷新后重试")
	ErrSnapshotType         = errors.New("请选择应用一致性快照或标准快照")
	ErrBackupConflict       = errors.New("备份编号已被使用，请刷新后重试")
	ErrBackupManifest       = errors.New("备份与当前云主机不匹配，请重新选择")
	ErrBackupFiles          = errors.New("备份文件数量发生变化，请重新校验备份")
	ErrBackupDisk           = errors.New("请至少选择一块需要备份的磁盘")
	ErrBackupPath           = errors.New("备份目录无效，请检查存储池路径")
	ErrBackupPathMismatch   = errors.New("备份实际目录与登记目录不一致，请检查备份路径")
	ErrBackupEmpty          = errors.New("导出结果为空，请检查备份路径和宿主机磁盘空间")
	ErrGuestStatus          = errors.New("暂时无法读取来宾服务状态，请稍后重试")
	ErrGuestBootstrap       = errors.New("初始化时请选择已安装来宾代理的系统模板，并勾选创建后开机")
	ErrGuestBinding         = errors.New("请先绑定来宾服务并设置操作系统类型")
	ErrGuestOSMismatch      = errors.New("来宾代理上报的系统类型与实例配置不一致，请核对系统类型后重试")
	ErrGuestBindingMismatch = errors.New("来宾服务绑定信息与云主机不一致，请检查绑定")
	ErrGuestOutput          = errors.New("来宾操作返回内容过多，请缩小查询范围")
	ErrGuestReadback        = errors.New("来宾代理返回的数据无效，请核对操作结果")
	ErrGuestIncomplete      = errors.New("来宾操作尚未确认完成，请查看任务记录")
	ErrGuestRunning         = errors.New("云主机尚未运行，请刷新后核对电源状态")
	ErrGuestShutdown        = errors.New("尚未确认关机完成，请刷新云主机状态")
	ErrGuestFilesystem      = errors.New("当前操作系统暂不支持自动扩展系统分区")
	ErrGuestPassword        = errors.New("请输入非空的单行密码，去掉末尾换行符")
	ErrGuestAccount         = errors.New("请填写本地账号，并选择密码或已登记的凭据")
	ErrGuestSecret          = errors.New("请使用已登记的密码凭据")
	ErrGuestFileOffline     = errors.New("文件通道离线，请检查来宾服务连接")
	ErrGuestCommand         = errors.New("请检查命令、执行模式和超时时间")
	ErrGuestStatusDenied    = errors.New("当前账号没有查看来宾服务状态的权限")
	ErrGuestNotFound        = errors.New("找不到来宾服务绑定，请刷新后重试")
	ErrGuestPage            = errors.New("来宾状态每页显示数量无效")
	ErrTerminalInput        = errors.New("终端范围或输入内容无效")
	ErrTerminalSize         = errors.New("终端尺寸无效，请重新打开终端")
	ErrTerminalStream       = errors.New("终端数据流中断，请重新连接")
	ErrTerminalOutput       = errors.New("缺少终端输出，请重新连接")
	ErrTerminalResize       = errors.New("终端尺寸调整尚未确认，请重试")
	ErrTerminalClose        = errors.New("终端关闭尚未确认，请刷新查看连接状态")
	ErrForwardRangePair     = errors.New("请同时填写公网和灾备转发端口范围")
	ErrForwardRangeCount    = errors.New("公网和灾备转发端口范围的端口数量须一致")
	ErrForwardIP            = errors.New("请为转发地址填写有效的 IPv4 地址或域名")
	ErrRescueIP             = errors.New("请填写宿主机用于灾备的 IPv4 地址")
	ErrForwardConflict      = errors.New("该转发已启用，请刷新转发列表")
	ErrForwardStart         = errors.New("转发服务启动失败，请检查宿主机端口占用")
	ErrFailoverPolicy       = errors.New("请选择自动、手动或关闭灾备，并指定全部端口或仅远程端口")
	ErrFailoverConfig       = errors.New("请先配置来宾服务、爱快路由器和宿主机转发地址")
	ErrFailoverOffline      = errors.New("请等待来宾服务上线后再切换灾备")
	ErrFailoverNetwork      = errors.New("请先配置宿主机 IPv4 地址并创建常规端口映射")
	ErrFailoverPort         = errors.New("请先设置来宾服务的灾备端口")
	ErrFailoverActive       = errors.New("请先关闭灾备并恢复常规转发，再修改或删除映射")
	ErrMappingID            = errors.New("映射编号无效，请刷新列表后重试")
	ErrMappingMultiple      = errors.New("多条路由规则对应同一映射，请检查重复的转发规则")
	ErrMappingConflict      = errors.New("该公网端口已占用，请选择空闲端口以保留固定灾备配对")
	ErrPortOccupied         = fmt.Errorf("%w：该公网出口的端口已被占用，请选择其他端口", ErrConflict)
	ErrMappingUnconfirmed   = errors.New("爱快映射写入结果待核对，已保留端口，请检查路由器规则")
	ErrMappingFields        = errors.New("请填写爱快外网接口、协议、目标 IPv4 地址及内外网端口")
	ErrMappingNetwork       = errors.New("请先为云主机绑定地址转换网卡，再添加爱快映射")
	ErrMappingRelease       = errors.New("请先连接爱快路由器，再释放已登记的端口映射")
	ErrMappingIP            = errors.New("请先删除关联的爱快映射，再修改静态地址")
	ErrRouterRange          = errors.New("爱快公网端口范围无效，请检查路由规则")
	ErrRouterConfig         = errors.New("请填写爱快管理地址、账号和密码")
	ErrRouterHTTPS          = errors.New("验证爱快证书指纹需要使用 HTTPS 管理地址")
	ErrRouterFingerprint    = errors.New("爱快证书指纹格式有误，请核对 SHA-256 指纹")
	ErrRouterCertificate    = errors.New("爱快路由器未返回连接证书")
	ErrRouterTrust          = errors.New("爱快路由器证书指纹与设置不一致，请核对证书")
	ErrRouterResponse       = errors.New("爱快路由器返回内容超过 2 MiB，请缩小查询范围")
	ErrRouterRuleID         = errors.New("爱快返回的映射规则缺少编号，请检查路由器配置")
	ErrRouterPagination     = errors.New("爱快返回的规则分页数据无效，请刷新重试")
	ErrRouterChanged        = errors.New("读取期间爱快规则已变化，请刷新重试")
	ErrRouterLimit          = errors.New("爱快规则超过一万条，请先清理闲置规则")
	ErrRouterReadback       = errors.New("爱快上的实际规则与提交内容不一致，请刷新后核对")
	ErrRouterDelete         = errors.New("爱快上仍存在该映射，请刷新后核对删除结果")
	ErrNATPool              = errors.New("内网地址超出已配置的地址池，请更换地址")
	ErrStaticIP             = errors.New("请填写静态 IPv4 地址和子网前缀长度")
	ErrStaticNIC            = errors.New("请先选择网卡并填写有效的静态 IPv4 地址和前缀长度")
	ErrStaticMAC            = errors.New("请先固定网卡的 MAC 地址，再设置云主机 IP")
	ErrStaticGateway        = errors.New("网关须与云主机地址位于同一子网且地址各不相同")
	ErrVPCGateway           = errors.New("VPC 内网网卡请留空网关，默认网关应配置在出口网卡上")
	ErrDNSCount             = errors.New("最多支持四个 DNS 地址")
	ErrDNSAddress           = errors.New("请填写有效的 IPv4 格式 DNS 地址")
	ErrProbePort            = errors.New("测试 TCP 连通性时请填写目标端口")
	ErrProbeTimeout         = errors.New("连通性测试超时时间最多为 30 秒")
	ErrProbeAddress         = errors.New("请使用单播地址测试连通性")
	ErrProbeHost            = errors.New("请输入有效的 IPv4、IPv6 地址或主机名")
	ErrWebPorts             = errors.New("网站转发需要为 HTTP 和 HTTPS 分别设置宿主机端口")
	ErrWebOffline           = errors.New("请等待来宾服务上线后再创建服务转发")
)

func UnsupportedOperation(action string) error {
	return fmt.Errorf("当前控制器暂未提供“%s”功能，请联系管理员确认节点支持的操作", OperationName(action))
}

func NodeHTTP(code int) error {
	message := "节点未完成请求，请联系管理员核对节点状态"
	switch code {
	case 400:
		message = "节点拒绝了请求参数，请检查填写的内容"
	case 401:
		message = "节点身份验证失败，请联系管理员检查节点连接凭据"
	case 403:
		message = "节点拒绝了操作，请联系管理员检查节点权限"
	case 404:
		message = "节点找不到所请求的接口或资源，请联系管理员检查节点地址和资源记录"
	case 408, 504:
		message = ErrHostTimeout.Error()
	case 429:
		message = ErrHostLimit.Error()
	case 502, 503:
		message = "节点服务暂时不可用，请联系管理员检查节点连接"
	}
	return fmt.Errorf("%s（状态码 %d）", message, code)
}

func OperationName(action string) string {
	switch action {
	case "start":
		return "开机"
	case "stop":
		return "关机"
	case "poweroff":
		return "断电"
	case "restart":
		return "重启"
	case "lock":
		return "锁定"
	case "unlock":
		return "解锁"
	case "create":
		return "开通"
	case "recreate":
		return "重建"
	case "reinstall":
		return "重装系统"
	case "delete":
		return "删除"
	case "migrate":
		return "迁移"
	case "create_snapshot", "restore_snapshot", "remove_snapshot":
		return "快照操作"
	case "create_backup", "restore_backup", "remove_backup":
		return "备份操作"
	case "rule_add", "rule_remove", "rule_reapply":
		return "网络规则变更"
	case "ip_add", "ip_remove", "ip_primary", "reset_network":
		return "网络配置"
	case "guest-grow-root":
		return "扩展系统分区"
	case "password", "panel-password":
		return "修改密码"
	case "sync-time":
		return "时间同步"
	case "iso-mount":
		return "挂载或卸载镜像"
	case "guest-failover-set":
		return "设置网络灾备"
	case "boot-order":
		return "修改启动顺序"
	case "update":
		return "修改配置"
	default:
		return "云主机操作"
	}
}

// PVE host and VM binding failures.
var (
	ErrPVEDelete    = errors.New("仅支持删除本控制器创建的实例及所属磁盘，请核对实例和删除选项")
	ErrPVEProvision = errors.New("PVE 开通配置无效，请检查虚拟机编号范围、存储池及模板目录")
	ErrPVEFull      = errors.New("PVE 可分配的虚拟机编号已用完")
	ErrPVEConfig    = errors.New("PVE 配置有误，请核对节点、虚拟机编号和存储路径")
	ErrPVEIdentity  = errors.New("PVE 虚拟机身份或 VSOCK 编号与登记记录不一致，请核对绑定")
	ErrPVEPlatform  = errors.New("PVE 控制器需要在已安装 Proxmox VE 的 Linux 节点上运行")
	ErrPVELocked    = errors.New("该目录已有 PVE 控制器在运行")
	ErrPVEStorage   = errors.New("找不到对应的 PVE 存储或磁盘，请刷新后检查卷配置")
	ErrPVESlot      = errors.New("PVE 虚拟机缺少对应设备，请检查硬盘、光驱或网卡配置")
	ErrPVEState     = errors.New("PVE 操作后的状态与预期不符，请刷新任务及虚拟机状态")
	ErrPVESnapshot  = errors.New("找不到对应的 PVE 快照，请刷新后核对快照记录")
	ErrPVEGuest     = errors.New("来宾服务监听已退出，请检查 VSOCK 配置")
	ErrPVEReconfig  = errors.New("请先关闭虚拟机，再调整当前硬件配置")
	ErrPVEMedia     = errors.New("镜像没有对应的 PVE 存储地址，请刷新镜像目录")
)

func PVECommand(action string) error {
	return fmt.Errorf("PVE %s失败，请查看宿主机任务日志", action)
}
