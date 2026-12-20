# 制作 OpenQZ 系统模板

下载发行附件 `OpenQZ-GuestInjector-amd64.zip`。一个压缩包覆盖 Hyper‑V 和 PVE，内含 Windows、Linux 的 amd64 Agent 与 Supervisor，以及 Hyper‑V 离线辅助盘。宿主机上的新控制器应已配对、启用 GuestService 和首次注册。工具在独立副本里安装服务，实例首次开机再生成自己的私钥和证书。

先选一份已关机、文件系统正常的干净系统盘，清理原来宾身份、机器专属密钥、固定 IP 和旧管理服务，另存原盘。预留至少两份系统盘的可用空间。在工作目录制作，验收后再发布。校验发行版的压缩包 SHA‑256 后解压，进入解压目录。

## 先确定系统指纹

为每个系统版本指定一个显示名称和一个稳定的系统指纹。例如显示名称为 “Windows 11 专业版”，指纹为 `WIN11-ac1bf6`。同一系统在不同节点、不同平台发布时复用同一个指纹。主控据此生成数字编号；改名、移动镜像时请保留原指纹。节点内不允许重复，大小写视为相同。指纹以英文字母或数字开头，其余字符允许英文字母、数字和 `._+-`。

控制器只读取镜像旁边的 `完整文件名.meta.json`，例如 `debian12-guest.vhdx.meta.json`。系统类型、显示名称和系统指纹须显式填写。系统盘另需启动代数和虚拟容量（字节）。示例：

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

旧模板在 **宿主机设置 → ISO 与系统模板** 中点「补录 meta」，已有元数据可点「编辑 meta」。保存写入对应文件旁的 JSON。缺失、无效或重复的条目只在设置中列出。系统类型以元数据为准，目录名、文件名和旧的手工归属均不参与判断。

指纹符如 `WIN11-ac1bf6`，首位为字母或数字，其余可用英文字母、数字、`.`、`_`、`+`、`-`，不区分大小写，不限制为固定长度。单个 meta 文件上限 64 KiB。同一版本跨节点、跨平台应复用相同指纹；需要独立发布的变体请使用不同指纹。在同一个节点内，同一指纹只能出现一次。

**升级顺序**：先备份原 meta 和主控数据库，在「线路 → 节点镜像」记录原系统标识及财务编号，沿用该标识填写 `systemId`，再更新被控和主控。最后在两端核对镜像数量及[财务编号](lightboat.md)。主控按指纹在数据库中维护数字编号，修改显示名不换号；不同主控的空库不会自动生成相同编号。

## Hyper‑V：独立 VHDX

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
```

## 发布与验收

1. 核对原盘哈希、目标盘健康及同名 `.meta.json` 的系统类型、显示名称、系统指纹、启动代数和虚拟容量。将镜像和元数据一起放到目标控制器的 Hyper‑V `mediaRoots` 或 PVE `provision.templates` 目录，刷新宿主机模板列表，核对测试线路的镜像权限。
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
