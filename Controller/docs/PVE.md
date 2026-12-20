# Proxmox VE 控制器与 Guest

入口：管理台 → 宿主机 → **PVE · pve** → 控制台。`Guest 终端` 选机后点击连接。已有 VM 也可以直接进入终端，无需先创建云主机业务记录。

控制台左侧 **宿主机设置** 可直接编辑资源限额、线路与地址池、存储池（含备份）、端口映射与网络灾备、ISO 与系统模板、快照。各项独立保存并在线生效。[首次配置顺序与示例](../../docs/controller-install.md#pve-开通资源示例)。模板目录支持多行；在文件旁编辑[同名 meta](../../docs/templates.md)，系统类型、显示名称和指纹符均为必填，不根据文件名猜测。勾选快照的“运行时保存内存状态”只影响之后创建的运行中快照。

## Web 管理和转发

- **PVE Web 管理** 打开本节点的 Proxmox VE 登录页，需要主控管理员的宿主机管理权限和 PVE 账号。主控与被控均须更新。被控只访问本机 `https://127.0.0.1:8006`，核对节点证书，不新增公网监听。登录票据只保存在当前页面，刷新后需重新登录。中继请求上限 2 MiB，读取响应上限 16 MiB；上传大文件或使用依赖 WebSocket 的 noVNC、xterm 时请直连 PVE。日常命令可走侧栏的宿主机 Shell 或 Guest 终端。
- **Web 建站 → 网站与 TCP 转发** 管理来宾服务。先确认对应 GuestService 已连接。可按域名共享 HTTP/HTTPS 端口，也可映射独立 TCP 端口。编辑保留原规则 ID，遇到端口冲突时按提示更换端口。由主控发布的域名请从主控编辑，直接修改节点本地规则不会同步更新主控记录。

## GMK 实机记录（2026-12-15）

GMK 运行 PVE 9.2.21，主控宿主机 ID 2，systemd 服务 `openqz-pve.service`，目录 `/var/lib/openqz-pve`。原有轻舟服务和原模板独立保留。配置的 256 是 vCPU 分配上限，物理逻辑核 16。控制器只接管下表两台既有 VM，另有临时开通范围 19100–19149。

| PVE VMID | 主控操作实例 ID | 系统 | 已验证 |
|---|---|---|---|
|19024|4|Debian 13|VSOCK 注册、重连、终端、资源探针、快照、开关机、HTTP/HTTPS 转发|
|19025|3|Windows Server 2022 Datacenter|VSOCK 注册、重连、终端、资源探针|

这两台测试机原本没有虚拟网卡，Guest 走 VSOCK。控制器会核对 SMBIOS UUID 和 CID。已有 VM 的删除请求必须通过开通账本的归属检查。

| 主控任务 | 实测内容 |
|---|---|
|282–285|Debian 快照创建/回读/删除，关机和启动|
|286–289|从注入的 QCOW2 新建 Debian，自动注册，数据盘 1 → 2 GiB、3456 IOPS，修改 root 密码，关机|
|290–296|冷备两盘，校验，按槽位恢复数据盘，清理备份，重装系统盘，开机后 Guest 重新注册，删除实例|
|297–302|隔离桥 vmbr1 上从模板开通并初始化密码和静态 IP，停用/启用网卡，8 Mbps 限速，192.0.2.13 → 192.0.2.14，重启回读后删除|
|303–304|创建双端口转发，宿主机实测 HTTP 80 和 TLS 443，删除转发并回读空列表|

23 个任务状态均为 succeeded。另通过主控控制台分别打开宿主机 Bash、Linux 和 Windows 的交互终端，调整窗口、发送输入、验证输出和关闭。两台临时实例、测试转发和备份已清理。后续通过管理员业务开通接口在 GMK 线路（节点 1399、控制器 2）验证 Debian 13 和 Windows Server 2022。快照回滚、ISO 启动、LVM 和 Ceph 待单独验收。

[Guest 列表](PVE-GMK-guest.png) · [交互终端](PVE-GMK-terminal.png) · [存储](PVE-GMK-storage.png) · [网络](PVE-GMK-network.png)

## 业务线路与灾备验收

- 订单 7360、7374（任务 7364、7378）通过管理台的实例创建接口开通，自动分配共享 IP、设置密码和静态网卡，回读地址分别为 192.168.9.62、192.168.9.66。iKuai 的 wan1 直接转发到虚拟机的 22、3389，实测公网 SSH 和 RDP 协议握手。
- 任务 332–335 分别断开和恢复两台临时实例网卡；Guest 通过 VSOCK 保持在线。连续 3 次探测网关失败后转到宿主机 51001、51002，连续 3 次成功后恢复直连，两个阶段公网握手均通过。Windows 另测手动启用和关闭。任务 7466、7470 删除临时订单。
- 临时实例 7489 增加 40003 → 18081 测试服务。仅远程模式下只切换 SSH，全部端口模式下 SSH 与 18081 同时切换，关闭后恢复直连。四种状态都已从外网读回预期内容，任务 7524、7529 清理规则与实例。
- [端口映射面板](PVE-GMK-nat.png) 提供 iKuai 管理入口。通过浏览器验证侧栏入口、资源池、代理登录、系统概况和网络设置。主控面板接入的 NAT 网络 ID 为 1332323138，原 public 网络独立保留。每台实例在 MMUI → GuestService 设置模式和范围。

## 安装与配置

在 `Controller/` 编译 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o controller ./cmd/openqz-controller`。如调整终端前端，在 `Frontend/portal` 先执行 `node build-host-terminal.mjs`。节点上需要 qm、pvesh、qemu-img 和 vhost_vsock，服务目录 0700，配置和身份文件 0600。使用主控签发的配对码流程：

```sh
cd /var/lib/openqz-pve
./controller managed -platform pve -home "$PWD" -master "$OPENQZ_MASTER" pair
./controller managed -platform pve -home "$PWD" -config "$PWD/pve.json" -guest-config "$PWD/guest-service.json" run
```

`pve.json` 示例（路径、存储名、CPU 配额和 VM 编号段按节点调整）：

```json
{
  "node":"pve",
  "machines":[],
  "limits":{"cpu":256},
  "iso":{"local":"/var/lib/vz/template/iso"},
  "backup":"backup",
  "forwarding":{
    "bridge":"vmbr0", "natPool":"192.168.9.0/24", "natInterface":"wan1",
    "rescueIp":"192.168.9.20", "forwardAddress":"s0.sermc.net",
    "forwardPortStart":40001, "forwardPortEnd":41001,
    "vsockPortStart":51001, "vsockPortEnd":52001, "vsockRemoteOnly":false
  },
  "provision":{"first":19100,"last":19149,"store":"os","templates":"/var/lib/openqz-pve/templates","cpuModel":"x86-64-v3"}
}
```

`forwarding` 可选。启用时在服务目录中创建 0600 权限的 `ikuai-settings.json`（字段 `url`、`username`、`tlsFingerprint`，指纹为路由器 TLS 叶证书 SHA-256 十六进制）和 `ikuai-password`（密码单独存放）。两个端口范围须等长。GMK 使用相同偏移固定配对，灾备时 iKuai 的目标改为宿主机地址及配对端口。服务端重启后运行中的策略自动重新核对。常规开通使用默认关闭策略。

同一主控的 Hyper-V、PVE 节点共用公网出口时，主控按转发地址的主机名和公网端口预占，忽略协议、管理端口和大小写。一个出口使用多个域名时，在「节点 → 转发配置 → 共享端口池名称」填相同名称（`options.port_pool`）。保存时同步已有规则，重号会回滚该次配置。独立出口可留空。

选端口合并同一控制器的并发查询，成功快照保留 4 秒，映射变更后立即失效。主控查询实时预占，控制器写入前再查 iKuai，写入后核对结果。自动分配遇到明确占用会尝试下一候选端口，指定端口冲突返回 409，结果待核对时保留预占。独立轻舟、人工操作等外部写入方通过 iKuai 实况识别；并行管理同一出口时，建议给独立写入方划分互斥端口段。面板按端口去重统计本机登记、其他控制器、外部规则；主控选择器还会扣除禁用端口和待完成任务的预占。

`machines` 每个条目填写 `id`（主控操作 ID）、`vmid`（PVE 数字编号）、`uuid`（小写 SMBIOS UUID）、`cid`（VSOCK 来宾编号）、`os`（linux/windows）和 `system`（如 scsi0）。已有 VM 配置 `args` 需含唯一 `-device vhost-vsock-pci,guest-cid=数字`。新开通 VM 自动分配 CID、生成 UUID，并在配对身份对应的 SQLite 数据库中保存。保留控制器目录、身份、账本和 CA 材料做迁移与恢复。

新建使用 PVE `dir` 存储与 QCOW2，配置 `provision.store` 同时放置系统盘和数据盘。`backup` 指向目录型存储，备份写到其 `openqz-pve` 子目录。冷备份包含选定实例所有登记 QCOW2 磁盘及校验清单，恢复按盘执行，需要先关机并清理快照。网桥带 IPv4 网关的归入 public，其余归入 vpc，请核对节点实际拓扑。Guest 地址来自在线来宾的接口信息；开机早期请在网卡就绪后刷新。

## 重建与网站转发

MMUI「重建」沿用原实例、网络、存储和镜像参数。原开通在分配资源前失败时直接重试；原生分配中途失败时，控制器按资源记录检查归属，清理未完成的副本后重新创建。已有完整虚拟机时重写系统盘，保留数据盘、网卡和原映射。失败记录一直保留地址，主动删除后释放。若历史地址已被占用，需先核对归属。

在 MMUI 设置域名配额后添加域名规则，或在控制器「网站与 TCP 转发」配置。多个网站可共用同一台宿主机的 80/443，DNS 指向公网入口，外部路由器将这两个 TCP 端口转到该宿主机。HTTP 逐请求匹配 Host，传递 Host、X-Forwarded-Host、X-Forwarded-For、X-Forwarded-Proto 和 X-Real-IP；HTTPS 按 TLS SNI 透传，证书及解密由来宾负责。旧独占端口转发继续按原配置运行。未知域名 HTTP 返回 421，未知 SNI 关闭连接。

2026-12-15 GMK 实测：任务 7690 重建已开通实例，用时 54 秒，保留 GUID、数据盘编号和路径、MAC、静态 IP、SSH 映射。任务 7696、7699 绑定两个临时域名，宿主机入口实测两站 HTTP 和 HTTPS 均为 200，撤销一站后另一站仍为 200。任务 7716 模拟模板缺失，补齐模板后 7718 重建原实例，36 秒后 Guest 在线，原 IP 和配置一致，7722 恢复 SSH 映射。临时实例、域名和镜像副本已清理。

## 模板与证书

GuestService 证书、签名 CA、首次注册和本机连接见 [Guest 文档](GUEST_AGENT.md)。GMK 使用独立证书目录，VSOCK 控制、转发、文件和注册端口依次为 48123、48124、48125、48126。`guest.toml` 与服务端端口保持一致。模板只包含 Guest 程序和配置，实例首次启动独立注册。

系统模板使用 `-guest.qcow2` 后缀。例如 `/var/lib/openqz-pve/templates/debian13-guest.qcow2` 对应同目录的 `debian13-guest.qcow2.meta.json`，内容示例 `{"guestOs":"linux","displayName":"Debian 13","systemId":"DEBIAN13-abc123","generation":1,"virtualSize":32212254720}`。generation 1 对应 SeaBIOS，2 对应 OVMF。ISO 也需同名元数据，例如 `rescue.iso.meta.json` 可写 `{"guestOs":"other","displayName":"救援盘","systemId":"RESCUE-01"}`。

在宿主机设置中补录和修改元数据。缺少有效元数据的文件不会进入介质目录。同一系统跨平台、跨节点应使用相同的系统指纹 `systemId`，同一节点内指纹重复时所有冲突条目均不收录。详见[模板制作教程](../../docs/templates.md)。

[离线注入脚本](../tools/pve/inject-debian.sh) 针对 GMK 的 Debian 13、MBR 单 ext4 分区。以 root 在 PVE 执行 `bash inject-debian.sh 源镜像.qcow2 payload 目标-guest.qcow2 'Debian 13' 'DEBIAN13-abc123'`。payload 中需要 linux-agent、linux-supervisor 和 guest.toml。工具在临时 RAW 副本上移除旧 qzcloud 服务，写入新程序和 systemd 单元，校验二进制、ext4 和 QCOW2 后输出新文件，遇到已有目标立即退出。GMK 已实测重复生成及校验通过。

### 批量模板与开机验证（2026-12-15）

GMK 原 `/qzsystem/template/images` 只读作为来源。13 个文件对应 11 个不同的模板。`almalinux8.qcow2`、`almalinux9.qcow2`、`debian13.qcow2` 的 SHA-256 同为 `c77e7b9f732f8b733b7001fc490286f10de863a0e8e8912e13b55593be9070d8`，镜像内为 Debian 13，只发布 Debian 13。原 `debain12.5/12.8` 文件名在新目录纠正为 `debian12.5/12.8`。GMK 线路 395 按文件名匹配共 11 项；AlmaLinux 10.0 暂归 CentOS 兼容组。

| 新增模板 | 创建 / 改密 / 静态 IP / 删除任务（控制器 2） |
|---|---|
|Windows 10 Enterprise LTSC 2021|423 / 428 / 429 / 433|
|Debian 12|435 / 437 / 438 / 439|
|CentOS 7.9|441 / 447 / 448 / 449|
|Ubuntu 24.04|450 / 452 / 453 / 454|
|Debian 12.5|451 / 455 / 457 / 458|
|Ubuntu 22.04|456 / 460 / 461 / 462|
|Debian 12.8|463 / 464 / 465 / 466|
|CentOS 8|459 / 467 / 468 / 469|
|AlmaLinux 10.0|470 / 471 / 472 / 473|

均从模板创建隔离测试机，等待 Guest VSOCK 在线后执行任务。隔离 `vmbr1` 的 VPC 网卡留空网关。AlmaLinux 10 在 GMK 原 `kvm64` 下启动出现内核崩溃，切换 `x86-64-v3` 成功。节点 `provision.cpuModel` 只影响新建 VM；在其他节点需按宿主 CPU 能力选择，留空沿用 PVE 默认。其余 8 项在原模型下完成验收。原 Debian 13、Server 2022 验收见下文。

Linux 通用入口（在 PVE amd64 以 root 执行，需本机运行内核对应的 `/boot/vmlinuz-*` 和模块、KVM、QEMU、busybox、cpio、lvm2）。源文件为独立的 SeaBIOS 系统盘，目标文件与元数据均须空闲：

```sh
sha256sum -c SHA256SUMS
bash inject-linux.sh /qzsystem/template/images/ubuntu24.04.qcow2 payload /var/lib/openqz-pve/templates/ubuntu24.04-guest.qcow2 'Ubuntu 24.04' 'UBUNTU24.04-2f651b'
```

脚本由本机内核、模块和配套 `linux-init.sh` 生成临时 initramfs。独立 QEMU 只连接新副本，在来宾内激活 LVM、识别 ext4/XFS 根分区，写入 systemd 服务、程序和配置并比对。原 qzcloud 启动项只在新副本内移除。校验完成才发布 QCOW2 和元数据。检查输出的 `ID`、`VERSION_ID`，并从成品试开机再授权到线路。若有加密、独立 `/usr`、UEFI、多盘卷组请另行适配。

### Windows 10 和 Windows Server 2022 模板与发布包

`windows2022-guest.qcow2` 使用 Windows Server 2022、SeaBIOS、VirtIO SCSI、40 GiB。新开通 Windows 实例使用本地硬件时钟，避免东八区系统首次启动时证书生效时间晚于来宾时钟。模板制作时保留原 QCOW2，在独立制作机副本中禁用旧服务，安装 VirtIO Socket，注册自动启动的 Guest Supervisor，关机后导出。首次开通再生成实例凭据。

1. 在 `Controller` 目录执行 `python tools/pve/package.py ../Deploy/tools/OpenQZ-PVE-amd64.tar.gz`。脚本同步构建控制器、两个平台的 Agent 与 Supervisor，并校验包内容。解包后 `sha256sum -c SHA256SUMS`。
2. 在 `payload/driver/` 放入 Windows 对应的签名 VirtIO Socket 驱动目录内容（含 viosock.inf、CAT、SYS 等），用 `genisoimage -J -R -V OPENQZ_GMK -o /var/lib/vz/template/iso/openqz-guest.iso payload` 制作光盘。驱动也可预先装入制作机副本。
3. 选择空闲的制作机编号，命名 `openqz-template-work-编号`。导入已带 QEMU Guest Agent 的干净系统镜像副本到 scsi0，使用 q35、SeaBIOS、virtio-scsi-pci、`--localtime 1 --agent 1`，加入 `-device vhost-vsock-pci,guest-cid=独立编号`，挂载光盘，无网卡启动。等 `qm guest cmd 编号 ping` 成功后执行 `python3 inject-windows.py 编号 /var/lib/openqz-pve/templates/windows2022-guest.qcow2 'Windows Server 2022' 'WIN2022-b321c2'`。工具会检查制作机名称、设备和目标路径，关机后转换并校验，输出 QCOW2 和元数据。验证后按制作机名称和编号清理工作副本。
4. 同一发布包的 `payload/guest.toml`、程序与守护进程配套使用。`rescue_all_ports=true` 将目标端口交给已认证的控制器按映射表选择；若需限制特定端口，改用 `rescue_ports=[22,80,443,3389]`。两个配置互斥。

最终模板复测：主控开通任务 7538（Debian，42 秒）、7550（Windows，66 秒），网卡任务 360/362、366/367。各自三次连续失败后切换，三次连续成功后回切。Guest 回连退避和路由生效需要额外时间。公网验证为协议握手与测试服务响应。主控凭据接口回读初始化结果。 删除任务 7575、7583 完成后，新控制器仅保留两台原测试机，端口池占用为零。
