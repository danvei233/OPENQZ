# 宿主机控制器安装与配对

**每台宿主机只需安装对应平台的控制器。** Proxmox VE（下文简称 PVE）使用安装脚本，Windows Hyper-V 使用 MSI 安装包。两种平台最后都要回到管理台确认配对。

先确认宿主机能访问主控的 HTTPS 地址、信任证书链、时间已同步。下面用 `https://panel.example.com` 表示主控根地址，按实际情况替换，可含端口。反向代理需要将 `/api/v1/controller/` 转到主控 API，并允许 `/api/v1/controller/channel` 升级为 WebSocket。控制器主动连接主控。

## Proxmox VE

使用 x86_64 PVE 节点的 root 终端，在发行包所在目录执行：

```bash
tar -xzf OpenQZ-Controller-PVE-linux-amd64.tar.gz
cd openqz-pve
./install.sh --master https://panel.example.com
```

脚本检查 `qm`、`pvesh`、`pvesm`、`qemu-img`、节点名称和 systemd，加载 `vhost_vsock`。首次安装会以本机名生成 `pve.json`，在本机创建 GuestService 证书并显示配对码。省略 `--master` 可交互输入地址。

## Windows Hyper-V

在 x64 宿主机启用 Hyper-V 和 Hyper-V PowerShell 管理模块，确认 `Get-VMHost` 正常。图形界面使用 Microsoft Edge WebView2 Runtime。建议先升级主控，再安装新版被控，以便从本机同步解绑。

1. 双击 `OpenQZ-Controller-HyperV-windows-amd64.msi` 安装。桌面和开始菜单都会出现 **OpenQZ Controller**。
2. 双击快捷方式，确认管理员权限。输入例如 `https://panel.example.com`，点击 **生成配对码**。程序会检查 Hyper-V、准备本机配置并显示六位码。
3. 点击 **复制配对码**，保持窗口打开。在主控「节点 → 添加宿主机」中粘贴并确认。配对码有效期为 5 分钟，过期后可重新生成。
4. 配对成功自动启动服务，进入本机控制台。关闭窗口后服务继续运行。再次双击可直接管理这台宿主机。顶部「已连接」表示窗口已连上本机服务，主控连接情况见节点列表。

| 连接主控 | 等待确认（演示码） |
| --- | --- |
| ![主控地址输入框](images/hyperv-connect.png) | ![配对码和有效期](images/hyperv-code.png) |

**本机维护**：右上角的操作仅在 Windows 桌面端提供。

| 操作 | 结果 |
| --- | --- |
| 解绑 | 主控撤销绑定，未完成的主控任务会标记失败。本机停止服务、清除配对身份并返回配对页。 |
| 主控管理台解绑 | 被控下次连接原主控收到身份失效回执后自动返回配对页。断网期间原身份保留。 |
| 仅解除本机绑定 | 主控无法确认解绑时可选。确认后仅停止本机服务、清除本机身份；原主控上的记录需手动移除。 |
| 卸载服务 | 通过 Windows Installer 移除服务、程序和快捷方式，保留虚拟机及 `state` 目录（含现有身份）。永久退役时先解绑再卸载。 |

Server Core 或命令行安装可用管理员 Windows PowerShell：

```powershell
$msi = (Resolve-Path .\OpenQZ-Controller-HyperV-windows-amd64.msi).Path
$result = Start-Process msiexec.exe -ArgumentList "/i `"$msi`" /qn /norestart" -Wait -PassThru
if ($result.ExitCode -ne 0) { throw "Windows Installer exit: $($result.ExitCode)" }
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$env:ProgramFiles\OpenQZ Controller\Initialize.ps1" -Master https://panel.example.com
```

MSI 注册 `openqz-host-controller` 服务和 Hyper-V 通信服务。初始化脚本限制 `state` 目录仅 SYSTEM 和 Administrators 可访问，生成 GuestService 证书，按配对结果创建 `hyperv.json`，启动服务并设为自动启动。已有手动安装的同名服务时，请先备份原目录并规划迁移。

## 主控确认

1. 保持宿主机窗口或终端打开，进入主控管理台的「节点 → 添加宿主机」。
2. 选择地区、线路和对应资源节点，再在 5 分钟内输入六位码，提交后等待桌面窗口进入控制台，或等终端显示宿主机 ID 和服务启动结果。配对超时可重新生成或运行安装脚本。
3. 刷新宿主机列表，确认节点在线，核对宿主机名称、地区和线路。首次配置的管理清单为空；在开放开通业务前配置存储、镜像和网络，按需绑定已有 VM。

| 项目 | PVE | Hyper-V |
| --- | --- | --- |
| 状态目录 | `/var/lib/openqz-pve` | `%ProgramFiles%\OpenQZ Controller\state` |
| 程序 | `/opt/openqz-pve/controller` | `%ProgramFiles%\OpenQZ Controller\openqz-controller.exe` |
| 原生通道：控制 / 救援 / 文件 / 注册 | VSOCK 48123 / 48124 / 48125 / 48126 | HVSocket 47123 / 47124 / 47125 / 47126 |
| 资源配置 | 下方 PVE 配置示例 | [存储池、网卡和 VM 绑定](https://github.com/danvei233/OPENQZ/blob/main/Controller/hyperv.example.json) |

原生通道端口与来宾模板保持一致。通过控制台保存的设置即时生效，直接编辑配置文件后需重启对应服务。示例中的主机名、磁盘路径和资源 ID 请换成本机值。Guest 首次注册和制模见 [模板教程](templates.md)。

![管理台添加宿主机，输入配对码](images/pairing.png)

### PVE 开通资源示例

首次安装默认创建空清单。配对后进入 **节点 → 目标节点 → 控制台 → 宿主机设置**，各分组独立保存：

1. **宿主机资源限额**：对照物理资源和已分配量填写最大实例数、CPU 核数、内存（GiB）。开通时，留空表示不限制台数、CPU 和内存按物理容量计算；填 0 表示上限为 0。关机实例也占用配额。
2. **ISO 与系统模板**：每行填写一个 QCOW2 目录，ISO 填写相应目录存储的 `template/iso` 绝对路径。保存后，点文件旁的「补录 meta」或「编辑 meta」。开通使用 `*-guest.qcow2`；缺少[同名元数据](templates.md)、必填项不全或指纹重复的文件不参与开通和重装。
3. **存储池**：填写集群内独占的 VMID 范围和新实例的 CPU 型号。按系统盘、数据盘、备份、快照添加池，每池可填多个已在 PVE 注册、支持该用途的目录存储根路径，并分别设置限额和预留。没有单独的数据盘池时随系统盘放置。旧配置的 `provision.store` 和 `backup` 会显示为对应的池；切换前先迁移原池上的实例或备份。
4. 按需设置 **端口映射与网络灾备**、**线路与地址池** 和 **快照**。磁盘快照跟随原盘，快照池用于运行中快照的内存状态。

如需离线配置，备份 `/var/lib/openqz-pve/pve.json`，将下例 `provision` 合并到原文件，保留本机 `node`、`machines` 以及已有配置。

```json
{"node":"pve","machines":[],"provision":{"first":19100,"last":19149,"store":"os","templates":"/var/lib/openqz-pve/templates","cpuModel":"kvm64"}}
```

执行 `chmod 600 /var/lib/openqz-pve/pve.json` 和 `systemctl restart openqz-pve`，检查节点在线，并在宿主机控制台设置网络、存储及镜像。

<a id="pve-firewall"></a>

## PVE 虚拟机防火墙

默认使用 PVE 原生规则。需要先在数据中心、目标 VM 和对应网卡上启用防火墙。检查已有规则、IP 过滤和默认策略，再决定是否启用；控制器不会代开集群开关。管理面板只管理自身创建的条目，已有管理员规则优先。

如果节点使用 Linux 网桥且不启用集群防火墙，可在 `pve.json` 顶层添加 `"bridgeFirewall": true`，确认 `/usr/sbin/nft` 和内核的 nftables bridge 支持可用，再重启被控。此模式按虚拟机 UUID 建立单独的 `bridge oqz_…` 表，入站、出站只匹配该 VM 绑定的 tap 网卡。默认放行未匹配的流量，优先级数字越小越先匹配。它不修改宿主机防火墙，也不会覆盖其他防火墙的拒绝策略。

规则由被控从本机数据库恢复。切换模式前，在原模式删除面板下发的规则并备份，切换后重新添加。重启被控后可用 `nft list tables` 检查，再从独立来源测试目标端口。若有其他服务重载整个 nftables 规则集，需要重启被控恢复规则。此模式不适用于绕过 Linux 网桥的直通网卡。

## 开通前检查

在两种平台上都要检查系统盘、数据盘、虚拟网络和容量限额。将[镜像与同名 meta 文件](templates.md)放到宿主机配置的模板目录。确认「线路 → 节点镜像」能看到正确系统后，再[开通第一台云主机](instances.md)。

## 日常维护

PVE 使用 `systemctl status openqz-pve` 和 `journalctl -u openqz-pve -n 50`。Windows 使用 `Get-Service openqz-host-controller`，在事件查看器「Windows 日志 → 应用程序」查看 `openqz-host-controller`。若服务已启动但主控显示离线，检查主控证书、反向代理 WebSocket 和主控绑定状态。

升级前请停服并对整个状态目录做受限备份，包括 `identity.json`、`pki`、两份配置和数据库。PVE 解压新版后运行 `./install.sh`；Windows 安装更高版本的 MSI，再双击桌面的 **OpenQZ Controller**。两端都会复用已有身份和配置。

主控仅更换域名时，先停服，执行以下对应平台的命令验证同一主控的绑定并更新地址，再启动服务：

```bash
/opt/openqz-pve/controller managed -platform pve -home /var/lib/openqz-pve -master https://new.example.com change-master
```

```powershell
$dir = "$env:ProgramFiles\OpenQZ Controller"
& "$dir\openqz-controller.exe" managed -home "$dir\state" -master https://new.example.com change-master
```

如需建立全新绑定，先备份状态目录。Windows 使用桌面「解绑」。PVE 或命令行用户可在原主控选择「解绑」并停止宿主机服务，若 `identity.json` 仍存在，把对应命令末尾的 `-master https://new.example.com change-master` 换成 `unbind` 执行。随后再按首次安装步骤配对。新绑定会使用独立的资源账本，已有实例应先安排迁移。

## 从源码构建

构建机准备 Python 3.11+、Node.js 22.12+、Go 1.26。Windows 构建 MSI 另需 .NET SDK 8 或更高版本，脚本会在临时目录安装 WiX 4.0.6。仓库根目录执行，两个目标各自编译 `Controller/panelweb`，在同一工作区请依次运行。

```text
python Deploy/controller/build.py pve --version v0.0.1 --out dist
python Deploy/controller/build.py hyperv --version v0.0.1 --out dist
```

第一条可在 Linux 或 Windows 上运行；第二条在 Windows 上运行。版本格式为 `X.Y.Z` 或 `vX.Y.Z`，范围遵循 MSI 的 `255.255.65535` 上限。发行物位于 `dist/`。
