# Hyper‑V 宿主机控制器

本版复用现有 OPENICE 插件骨架、宿主 SDK 与 GuestService。`hyperv` 提供本机 JSON 命令和主动连接主控的 WSS 通道。创建和删除虚拟机使用独立能力 `provisioning.v1`。R620 的钦州 Legacy 与新 Controller 并存，已有业务继续使用原有节点入口。新控制器按显式绑定和持久资源记录管理实例。

## 标准能力与职责

| 模块 | 本版接口和细节 | 后续接入 |
| --- | --- | --- |
| 安装、配对、设置 | CLI 六位码配对、受保护的绑定凭据、主动出站 WSS、Windows 服务安装/启动/停止/重启/卸载；支持更换主控和解绑。主控只填配对码，默认首个地区和线路，绑定后可改。撤销绑定会断开会话并停止服务。 | Windows 首次设置界面、可选密钥轮换、双向配置版本同步。详见 [配对和安全设计](DESIGN.md)。 |
| 主控管理界面 | 宿主机列表打开控制台，展示已登记 VM、媒体和持久任务。支持电源操作、名称与规格、ISO、优先启动设备、磁盘容量与 IOPS、网卡连接和出站带宽。运行中禁用 CPU、内存、启动顺序和磁盘容量编辑；提交失败保留输入及请求键，直接显示原始错误。任务每 5 秒更新，支持加载历史记录，历史待完成任务持续查询。 | 快照、备份、静态网络、改密与 NAT 的界面；宿主本地控制台转发。 |
| 实例与探针 | `host`、`list`、`get`、`probe`、`watch`。主机读 Hyper‑V/CIM；实例主动轮询变化、按需强制查询。读取主机 CPU、物理内存和磁盘用量，以及 VM 电源、CPU 使用率、配置、盘和 NIC。 | WSS 状态事件、游标补偿、完整 I/O 和网速；缺失来宾指标显示未知。 |
| 生命周期与配额 | `power` 支持正常关机、正常重启、强制关闭/重启、启动已有 VM、暂停和恢复。`update` 支持名称、vCPU、启动内存；CPU、内存需停机。`capacity` 有宿主机观测和管理员限制。`guest.password` 由 GuestService 执行。 | 主控统一资源预留、插件覆盖统计来源、跨进程准入锁、配置版本与平台任务对账。 |
| 存储 | `storage.list` 读盘位置、虚拟容量、已占容量、快照父盘及 IOPS；`disk.edit` 支持断电扩容、最大 IOPS，检查快照链；`guest.grow-root` 在开机后扩展系统分区与文件系统，返回扩展前后字节数；`disk.reinstall` 在同一 VM GUID 下换已登记系统盘镜像，保留原盘。`storage.pools` 返回多位置存储池及容量，创建时自动选择可用空间最多的位置，同卷目录共享物理空间核算，支持预留空间和池容量上限。 | 数据盘热插拔、数据盘文件系统扩容、吞吐限额及时间序列。 |
| 开通与删除 | `instance.create` 支持两代 VM、CPU、内存、系统盘与数据盘、已登记镜像或 ISO、网络及开机。资源记录在原生操作前持久化，保存业务数字 ID、VM GUID、盘槽位、MAC、位置和任务错误。`instance.delete` 按资源记录释放专属端口映射、救援监听、专属防火墙组及 VM，可选保留磁盘、删除备份和强制关机。保留磁盘继续占用池配额，删除记录长期保留，失败后继续清理。 | 主控线路自动分配地址、镜像系统首次启动初始化和完整联网验收。 |
| 镜像和 ISO | 指定媒体根目录扫描 `.iso`、`.vhd`、`.vhdx`，目录有 30 秒缓存及 revision。已分配 `mediaId` 的文件能挂载；ISO 挂载/卸载、启动顺序可读回；创建媒体目录无需复制系统盘。 | 主控全局镜像目录、可信下载源、缓存磁盘策略；第 2 代固件实机验证。 |
| 来宾网络 | `network.apply` 按稳定 MAC 用 GuestAgent 写静态 IPv4/网关/DNS，`network.enabled` 走 Hyper‑V 交换机并支持出站上限。Windows 用 NetTCPIP，Linux 首版支持已有 NetworkManager profile。NAT 池显式配置，VPC 独立；VPC 无默认路由配置。 | Netplan、systemd-networkd、IPv6、ACL/防火墙、进一步的 QoS；主控从线路配置和 IP 池完成分配。 |
| iKuai 规则与救援 | `nat.create/list/update/delete` 操作专属标签的 TCP、UDP 或同时映射；`update` 原地更新内网端口。写后核对规则 ID、入口和真实目标。`nat.rescue` 将原规则指向宿主机 TCP/UDP 临时端口，经 HVSocket 转发；`nat.normal` 恢复普通目标。当前每个原生救援监听地址同一时刻承载一条救援，调用方控制持续时间；持久进程启动和正常退出时按记录恢复遗留映射。 | 生产路由多 WAN 配置，主控持续观察漂移和宿主任务状态。 |
| 快照与备份 | 快照列表、创建、恢复、删除；支持 `standard` 和 `application`（ProductionOnly）。关机冷备份导出到专用目录，全量 SHA‑256 校验；支持按数字卷 ID 从已验证备份替换卷。 | 带实际数据的还原验收、连续/异地备份、完整 VM 配置恢复；VM 创建仍交由高级插件。 |
| 建站、宿主管理台、VNC | 现有版本化契约。 | Web 反代/TLS；节点编辑打开经主控中继的宿主控制台；iKuai 页面固定目标需独立授权。VNC 传输延后。 |

## ID、任务与配置约定

- `hostId`、`instanceId`、`taskId`、镜像、卷、网卡、备份、快照及端口映射使用正整数。`vmId` 是 Hyper‑V 原生 GUID，重命名不会改变绑定；读取默认按 GUID，配置里的 VM 名仅作展示。提供 `vmId` 时额外核对。
- 盘按 GUID + 控制器类型/编号/位置，NIC 按 GUID + 静态 MAC；业务 ID 与提供者引用持久锁定。先发现镜像文件，可再为其分配数字 ID；挂载、重装走数字 ID，另可附提供者引用作一致性检查。
- 主控先持久化任务，再下发到宿主机。同一请求键和相同内容复用任务，内容冲突返回 HTTP 409。同一 `taskId` 重发读取宿主机原结果，同一实例上的变更串行。连接中断后自动重新下发相同任务 ID；`task.get` 用 `lookupTaskId` 查询状态和原始错误。宿主机启动时将上次中断的运行记录标记失败并保留中断原因，主控自动同步结果。
- `natPool` 由该宿主机/线路提供，例如 R620 的 `192.168.9.0/24`。来宾实际 IP 来自主控指定并由 Agent 读回确认；DNAT 只接受已记录的 NAT 地址。救援复用相同公网地址和端口，先等 Agent 原生通道就绪，再修改路由。切回时先核对并恢复正常路由，再关掉宿主机临时端口。
- 控制器状态、配置、备份、媒体和密码凭据目录需用宿主机 ACL 保护。密码任务提供 `password` 或 `secretRef`，两者择一；`secretRef` 读取 `secretRoot` 下单个文件。密码通过 GuestService stdin 下发，执行脚本按目标用户修改。修改旧机器、发布公网入口和恢复备份按主控授权流程接入。

## 本机运行

在 Windows Hyper‑V 宿主机用具有虚拟化管理权限的账号执行。配置结构见 [hyperv.example.json](../hyperv.example.json)。

```powershell
'{"action":"list"}' | .\openqz-controller.exe hyperv -home C:\OpenQZ\state -config C:\OpenQZ\hyperv.json call
'{"action":"get","instanceId":1001}' | .\openqz-controller.exe hyperv -home C:\OpenQZ\state -config C:\OpenQZ\hyperv.json call
.\openqz-controller.exe hyperv -home C:\OpenQZ\state -config C:\OpenQZ\hyperv.json -interval 5s watch
```

`stream` 从 stdin 读每行 JSON，并返回 `{ "result": ... }` 或 `{ "error": ... }`。加 `-guest-config <文件>` 监听来宾原生控制通道；GuestService 的 `id`、`peer`、`provider_ref` 分别对应业务 ID、GUID、同一个 GUID。执行类能力需要已配置且允许 `exec` 的 Agent。加 `-rescue-config <文件>` 维护救援监听的进程生命周期；来宾救援端口需显式列入其允许清单。路由使用 `-ikuai-url`、`-ikuai-user`、`-ikuai-secret-file`，自签证书再提供独立核实的 `-ikuai-pin`。同一宿主机日常使用同一个 `-home`。

示例消息：

```json
{"action":"power","instanceId":1001,"taskId":6001,"params":{"action":"shutdown"}}
{"action":"dvd","instanceId":1001,"taskId":6002,"params":{"mediaId":4001}}
{"action":"dvd","instanceId":1001,"taskId":6003,"params":{"mediaId":null}}
{"action":"task.get","lookupTaskId":6003}
{"action":"network.apply","instanceId":1001,"taskId":6004,"params":{"attachmentId":3001,"cidr":"192.168.9.28/24","gateway":"192.168.9.1","dns":["192.168.9.1"]}}
```

## R620 实机验收

- 2026-12-12 在独立目录创建两代临时 VM，各使用 1 vCPU、512 MiB 内存、2 GiB 系统盘及 1 GiB 数据盘。原生读回 Running、VM GUID、盘槽位及 MAC，分别验证保留磁盘删除和后续彻底释放，最终测试 VM 数量为零。验收覆盖同卷两个位置的空间预留与释放。
- 同日完成生产主控六位码配对，宿主机 ID 为 1，Windows 服务 `openqz-host-controller` 与 `QZCloudService` 同时运行。实例 1409 `Danvei` 显式绑定到宿主机本地实例 1 和原 VM GUID，保留原 Legacy 节点记录。业务库核对为 63 台实例、6 个 Legacy 节点、9 个管理员和 2 个客户。
- 经生产 WSS 通道验证资源准入、创建、保留磁盘删除及后续彻底释放。宿主当前分配量超过默认物理容量，首次创建被容量检查拒绝。为验收临时调整限制后，开机请求返回 Hyper-V 内存不足 `0x8007000E`，已清理该次部分创建资源；随后成功创建关机状态的第 2 代 VM，自动选择可用空间最多的位置，持久保存 GUID、盘槽位、MAC 和 3 GiB 预留。保留磁盘删除和彻底删除分别完成，测试 VM、目录和预留最终均为零。原容量配置已恢复。此次经生产通道的新机启动与首次联网仍待宿主机具备足够可用内存后验收。
- `Danvei` 的 GuestAgent 升级至 0.1.4，通过 HVSocket 以 SYSTEM 身份连接新服务。从生产 MMUI 接口完成原账户改密验证及 NAT/VPC 静态网络重置，随后恢复两张网卡连接。Chromium 验证状态后显示“新的”标签，Guest 服务页面显示真实版本、权限、Shell 和能力；暗亮主题均完成切换，页面脚本错误为零。Linux 专用测试机仍使用原基础 Agent，尚未登记为主控实例。
- 经生产 WSS 创建一条临时 iKuai `tcp+udp` 映射，公网 TCP 成功连接来宾 RDP，随后删除临时规则。完整对比测试前后 137 条既有 DNAT 规则，内容一致。此次 UDP 验证覆盖规则读回。
- 主控已接入的新实例操作包括电源、规格、Guest 改密和静态网络、ISO、启动顺序、快照、备份及普通 NAT。宿主机原生创建和删除已通过任务接口验收，MMUI 的开通、重装、删除入口仍需接入；VNC、缩略图、校时及完整监控历史也需继续适配。旧实例的控制器标记“青州”和 Legacy 路由已通过生产只读接口验证。
- 在隔离主控上完成六位码配对，安装并启动临时 Windows 服务，通过出站 WSS 读取宿主机、两台测试 VM、容量、能力和媒体列表。验证暂停/恢复、ISO 挂载/弹出、相同请求重试和冲突请求 HTTP 409，并用原生 Hyper‑V 命令读回。重启服务后绑定和四条成功任务记录保持。解绑后会话关闭，测试结束卸载临时服务并恢复测试机状态。
- 使用 Chromium 打开隔离主控的真实管理页面，验证宿主机控制台、VM 原生配置回填、运行状态下的编辑限制、暗亮主题和页面脚本错误检查。通过页面将专用 Linux 测试机的硬盘设为优先启动设备，等待持久任务完成并读取原生 BIOS 顺序；随后恢复原启动顺序与运行状态。实测确认更改启动顺序需要关机，界面据此禁用运行中 VM 的启动设备选择。
- 在 Windows Server 2022 Hyper‑V 上读取两台专用测试机和宿主资源；其他 VM 仅计入宿主汇总容量。
- `HYP-TEST-GUST-LINUX`：ISO 发现、挂载和卸载，已有 VM 停止与启动、暂停/恢复，BIOS 启动顺序、vCPU 和内存配置、快照创建/恢复/删除、冷备份导出/校验/删除。另挂一块临时 VHDX，验证从 128 MiB 扩到 256 MiB、450 IOPS 限额读回及从备份恢复单卷；VM GUID 保持不变，原临时盘文件保留至清理步骤。测试后恢复原有启动介质、规格和电源状态。
- `Danvei`：两张虚拟网卡断开时，通过 GuestAgent 写入并读回已有 NAT/VPC 静态地址；用临时 Windows 本地账户改密，并通过 PowerShell Direct 使用新密码验证认证。临时 iKuai `tcp+udp` 规则创建、读回、切换原目标至 HVSocket、宿主 TCP 口收到来宾 RDP 握手、切回和清理。原公网 RDP 验证规则继续保留。此次没有通过公网重新验证该临时规则的 UDP 流；之前的独立 RDP 演示已经验证过 UDP 路径。
