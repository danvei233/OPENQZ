# OpenQZ Guest 离线注入工具

发布附件 `OpenQZ-GuestInjector-amd64.zip` 同时包含 Hyper‑V 和 PVE 工具，完整步骤和源码构建命令见[模板制作教程](../../../docs/templates.md)。

在安装 Hyper-V 的 Windows 宿主机上解压，用管理员 PowerShell 运行：

```powershell
.\Inject-Guest.ps1 -OS linux -Source C:\vhd\debian12.5.vhdx -Destination E:\MyTemplates\debian12.5-guest.vhdx
.\Inject-Guest.ps1 -OS windows -Source C:\vhd\windows2022.vhdx -Destination E:\MyTemplates\windows2022-guest.vhdx
```

请先创建输出目录。输入为独立 VHDX，输出文件名必须空闲。Windows 在副本内写入服务程序、TOML 和离线 SYSTEM 注册表；Linux 用无网卡临时虚拟机启动包内的 Alpine ISO，识别 ext4、XFS 和 LVM 中的 systemd 根文件系统，写入程序、unit 和 hv_sock 模块加载配置。保留源 `.meta.json` 标签并更新系统归属、虚拟容量。可用 `-Generation 1` 或 `-Generation 2` 写入实测的启动代数。例如 R620 这批 Ubuntu 20.04 / 22.04 两个模板均采用 `-Generation 1`。原盘保留。

首次启动时虚拟机自行生成私钥，经 47126 申请绑定本机 GUID 的证书，47123 建立控制连接；47124 用于救援连接，Linux 放行 22、Windows 放行 3389。包内无私钥、登录凭据或已注册身份。已启用交互终端和通用命令执行，供主控设置密码和配置网络。测试时使用新实例、差分盘，分别检查系统启动、Guest 在线、交互终端、网络及业务初始化。仅启动系统无法证明密码、网络配置或 cloud-init 已完成。

包内包含可直接运行的构建产物和 SHA-256 清单。源码工程中的 `Build-GuestPayload.ps1` 从同一次源码构建 Agent 和 Supervisor；`build-linux-helper.py` 需要 pycdlib、Alpine virt 安装 ISO 及签名的 LVM APK 依赖。`pki` 为宿主机专用的签发工具源码，日常注入无需生成新 CA。
