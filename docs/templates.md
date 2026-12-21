# 镜像注入与 meta 文件

> **发布时必须同时复制镜像和同名 `.meta.json` 文件。** 新被控只根据元数据识别系统。只有磁盘文件、必填信息不完整或同节点指纹重复，都不能用于开通和重装。主控的「系统镜像（轻舟）」只供旧被控使用。

## 准备干净的系统盘

下载发行附件 `OpenQZ-GuestInjector-amd64.zip`。一个压缩包覆盖 Hyper‑V 和 PVE，内含 Windows、Linux 的 amd64 Agent 与 Supervisor，以及 Hyper‑V 离线辅助盘。宿主机上的新控制器应已配对、启用 GuestService 和首次注册。工具在独立副本里安装服务，实例首次开机再生成自己的私钥和证书。

先选一份已关机、文件系统正常的干净系统盘，清理原来宾身份、机器专属密钥、固定 IP 和旧管理服务，另存原盘。预留至少两份系统盘的可用空间。在工作目录制作，验收后再发布。校验发行版的压缩包 SHA‑256 后解压，进入解压目录。

## 写好 meta 文件

新版注入工具会根据命令中的显示名称、系统指纹和实际磁盘信息生成 meta。**你负责选择正确的系统类型和指纹，并核对生成的内容。** 已经注入过来宾服务的旧模板不必为了补字段重新注入，在「宿主机设置 → ISO 与系统模板」用「补录 meta」或「编辑 meta」即可。保存会写入镜像旁的文件。

### 文件放在哪里

在镜像的**完整文件名后**加上 `.meta.json`，不能去掉 `.qcow2` 或 `.vhdx`。下面是同一系统分别放在两台宿主机上的例子：

```text
PVE 模板目录/
  debian12-guest.qcow2
  debian12-guest.qcow2.meta.json
Hyper-V 模板目录/
  debian12-guest.vhdx
  debian12-guest.vhdx.meta.json
```

### 哪些字段必填

| 字段 | 怎么填 |
| --- | --- |
| `guestOs` | 系统类型：`windows`、`linux` 或 `other`。按来宾实际系统填写。 |
| `displayName` | 面板给客户看的名称，例如 `Debian 12`。 |
| `systemId` | 稳定的系统指纹，例如 `DEBIAN12-34a9c1` 或 `WIN11-ac1bf6`。不填财务数字编号。 |
| `generation` | **系统盘必填**。按实际启动方式填写：1 代为 BIOS，2 代为 UEFI。下文 PVE 脚本使用 SeaBIOS。 |
| `virtualSize` | **系统盘必填**。虚拟容量，单位字节。不要填压缩后的文件大小或宿主机上的实际占用。 |

以下是 **30 GiB、BIOS 启动**的 Debian 系统盘示例。手工补录时，PVE 用 `qemu-img info --output=json` 查看 `virtual-size`，Hyper-V 用 `Get-VHD` 查看 `Size`，按实际数值填写。

```json
{
  "guestOs": "linux",
  "osType": "debian",
  "displayName": "Debian 12",
  "systemId": "DEBIAN12-34a9c1",
  "generation": 1,
  "virtualSize": 32212254720,
  "tags": ["稳定版"]
}
```

`guestOs` 可填 `linux`、`windows` 或 `other`。`osType` 和 `tags` 可选；Linux 可用 `osType` 明确标注 `debian`、`ubuntu`、`centos`、`almalinux` 或 `rocky`。`fingerprint` 是 `systemId` 的兼容写法；若两者都有，值必须一致。ISO 同样需要同名元数据，例如 `rescue.iso.meta.json` 可写 `{"guestOs":"other","displayName":"系统救援盘","systemId":"RESCUE-01"}`。

### 怎样保持财务镜像编号稳定

- **同一系统、不同节点**：复用相同指纹。文件名、平台和显示名称可以不同。两个需要独立出售的版本使用不同指纹。
- **同一节点**：同一个指纹只能出现一次，大小写视为相同。旧镜像需要留档时，把它和 meta 一起移到扫描目录之外。
- **命名规则**：以英文字母或数字开头，其余可用英文字母、数字和 `._+-`。指纹不要求固定长度。单个 meta 文件不能超过 64 KiB。
- **已有财务订单**：先备份 meta 和主控数据库，在「线路 → 节点镜像」记录系统标识和财务编号。把原标识写进 `systemId`，更新后再核对编号并同步商品。编号由各自主控持久保存，另建空库不保证得到相同编号。

## Hyper-V：独立 VHDX

在安装 Hyper‑V 管理模块的 Windows 宿主机上打开管理员 PowerShell。检查源盘未挂载，`ParentPath` 为空；检查点或差分盘先在单独的工作区整理成独立副本。输出目录需存在，目标文件及 `.meta.json` 使用新名称。按原盘实际启动方式选择 `-Generation 1`（BIOS）或 `2`（UEFI），此参数写入元数据。

```powershell
Get-Content .\SHA256SUMS | ForEach-Object {
    $hash, $name = $_ -split '  ', 2
    if ((Get-FileHash -LiteralPath $name -Algorithm SHA256).Hash -ne $hash) { throw $name }
}
New-Item -ItemType Directory -Force D:\TemplateWork
Get-VHD -Path D:\Source\server2022.vhdx | Select-Object Path,Attached,ParentPath,Size
.\Inject-Guest.ps1 -OS windows -Generation 2 -Source D:\Source\server2022.vhdx -Destination D:\TemplateWork\server2022-guest.vhdx -DisplayName 'Windows Server 2022' -SystemId 'WIN2022-b321c2'
.\Inject-Guest.ps1 -OS linux -Generation 1 -Source D:\Source\debian12.vhdx -Destination D:\TemplateWork\debian12-guest.vhdx -DisplayName 'Debian 12' -SystemId 'DEBIAN12-34a9c1'
Test-VHD -Path D:\TemplateWork\server2022-guest.vhdx
Get-Content D:\TemplateWork\server2022-guest.vhdx.meta.json
```

Windows 路径假定来宾系统盘为 `C:`。工具挂载副本，查找唯一的系统分区，写入 `Program Files\OpenQZGuest` 和离线 SYSTEM 注册表，卸载后校验。Linux 路径需要约 1 GiB 可用内存，用无网卡临时虚拟机从包内 Alpine ISO 启动，查找 systemd 根分区（ext4、XFS、LVM），安装到 `/opt/openqz-guest`，写入 `hv_sock` 和开机服务。失败时查看工作目录中 `.building` 子目录和 `console.txt`，确认临时机和盘已释放，再用新目标名重试。

## PVE：独立 QCOW2

以 root 在 amd64 PVE 节点解压，按本机目录调整示例。准备 SeaBIOS 系统盘，目标名以 `-guest.qcow2` 结尾。Linux 制模需要 KVM、当前内核及其模块、QEMU、Python 3、busybox、cpio、lvm2、kmod、xz 和 zstd。

```bash
sha256sum -c SHA256SUMS
cd pve
mkdir -p /srv/openqz-work
qemu-img info /srv/source/debian12.qcow2
bash inject-linux.sh /srv/source/debian12.qcow2 payload /srv/openqz-work/debian12-guest.qcow2 'Debian 12' 'DEBIAN12-34a9c1'
qemu-img check /srv/openqz-work/debian12-guest.qcow2
cat /srv/openqz-work/debian12-guest.qcow2.meta.json
```

脚本将副本连接到隔离的 QEMU，使用本机内核和临时 initramfs 处理 ext4、XFS 或 LVM，写入 `/opt/openqz` 及 systemd 服务。先核对输出的发行版信息。加密盘、跨盘卷组、独立 `/usr` 和 UEFI 布局请先在专用环境验证适配。

**PVE Windows**：使用安装好 QEMU Guest Agent 和 VirtIO SCSI 的干净副本。准备对应系统的签名 VirtIO Socket 驱动，将 INF、CAT、SYS 等放入 `pve/payload/driver/`，其中应有 `viosock.inf`。预装过该驱动时可直接制盘。在 `pve` 目录执行：

```bash
genisoimage -J -R -V OPENQZ_GMK -o /var/lib/vz/template/iso/openqz-guest.iso payload
```

1. 选择空闲 VMID（示例 `9001`）和唯一的 VSOCK CID，在 PVE 创建专用无网卡制作机，命名 `openqz-template-work-9001`。使用 q35、SeaBIOS、virtio-scsi-pci、`localtime=1`、`agent=1`。在目录型存储导入副本，挂到 `scsi0`，确认实际路径为该 VMID 目录下的 `.qcow2`。
2. 仅给该制作机配置 `args: -device vhost-vsock-pci,guest-cid=9001`（按实际 CID 调整），挂载刚生成的 ISO，启动后等 `qm guest cmd 9001 ping` 成功。确认 VioSock、QEMU Guest Agent 和目标路径，再执行下列命令。脚本会修改制作机、禁用其旧 `qzcloud` 服务、注册新服务、关机并转换磁盘。
3. 导出后制作机保持关机，用新模板创建测试实例。确认模板独立且通过验收后，按 VMID 核对并清理该工作副本。

```bash
qm config 9001
python3 inject-windows.py 9001 /srv/openqz-work/server2022-guest.qcow2 'Windows Server 2022' 'WIN2022-b321c2'
qemu-img check /srv/openqz-work/server2022-guest.qcow2
cat /srv/openqz-work/server2022-guest.qcow2.meta.json
```

## 发布与验收

1. 核对原盘哈希、目标盘健康及同名 `.meta.json` 的系统类型、显示名称、系统指纹、启动代数和虚拟容量。将镜像和元数据一起放到目标控制器的 Hyper‑V `mediaRoots` 或 PVE `provision.templates` 目录，刷新宿主机模板列表，在主控「线路 → 节点镜像」核对系统指纹、节点、编号和可用状态。
2. 用新实例试开机，保留模板母盘离线。检查 Guest 注册、持续心跳、交互终端、文件传输、改密、静态 IP 与 DNS、网关、外部 SSH/RDP、重启重连。再开第二台，核实两台分配到不同的 VM 身份与地址。
3. Hyper‑V 控制、救援、文件、注册端口依次为 `47123/47124/47125/47126`，PVE 为 `48123/48124/48125/48126`。这些是原生虚拟化通道。Hyper‑V 模板默认放行救援 22 或 3389 以及 80、443；PVE 的 `rescue_all_ports=true` 由控制器按映射选择端口。模板启用命令执行和终端，按宿主机权限授予操作员访问。
4. 上线后保留上一版模板及元数据；回退时先暂停新开通，恢复旧文件关联，再用测试实例复查。已有实例单独处理。

## 从源码重建

仓库根目录执行，需 Go（版本见 `Controller/guest/go.mod`）、PowerShell 7、Python 3.10+ 和 curl。打包脚本同时生成独立接管工具包。

```bash
python -m pip install pycdlib==1.14.0
pwsh -File Controller/tools/guest-images/Build-GuestPayload.ps1 -OutputDirectory ./dist/guest
python Deploy/tools/package.py --guest ./dist/guest --output ./dist
```

辅助盘来自 Alpine Linux 3.22.2 x86_64 virt 和 v3.22 main 的 LVM 组件，原始下载地址及哈希见包内 `ALPINE-SOURCES.txt`，对应源码与许可证可在 Alpine 的 `aports` 3.22 分支及各包上游查询。离线重建时将清单列出的 ISO 和 APK 以原文件名放到同一个目录，最后一条命令追加 `--alpine-cache 目录`。构建时核验每个来源、ISO 引导目录、内嵌载荷和最终 ZIP。
