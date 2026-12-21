# OpenQZ · 云主机管理平台

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)

OpenQZ 让你用一套网页管理 **Proxmox VE 和 Windows Hyper‑V** 上的云主机。管理员可以接入宿主机、分配网络和存储、开通实例；客户可以在 MMUI 自助重装、远程连接、做快照和备份。已有轻舟业务也可以先导入原有记录，继续使用旧被控。

**首次安装：** 启动主控 → 打开 [http://127.0.0.1:8080/install](http://127.0.0.1:8080/install) → 创建管理员。向导会自动生成 **`openqz.json`**，无需手写配置。

[下载安装包](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml) · [部署手册](docs/getting-started.md) · [安装被控](docs/controller-install.md) · [轻舟迁移](docs/legacy-import.md) · [开发文档](docs/development.md)

## 安装主控：`/install`

### 1. 下载并启动

准备一台 **Linux x86_64** 主机。只体验管理台时，下载主控包即可，包内已包含管理台、MMUI、网页远程和 `oqc` 客户端。

从 [GitHub Actions](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml) 选择 `main` 上最近一次成功的构建，在 **Artifacts** 下载 `linux-and-tools`，解开外层 ZIP，取出 `OpenQZ-Master-linux-amd64.tar.gz`。已发布的版本也可以从 [Releases](https://github.com/danvei233/OPENQZ/releases) 直接下载该文件。

在主控服务器上运行：

```bash
tar -xzf OpenQZ-Master-linux-amd64.tar.gz
cd openqz-master
./start.sh
```

保留这个终端，复制启动时显示的**一次性安装码**。准备长期运行时，建议从一开始就按 [systemd 部署步骤](docs/getting-started.md#生产环境使用-systemd) 固定安装目录。

### 2. 在浏览器打开安装向导

主控默认监听 `127.0.0.1:8080`。浏览器就在主控机器上时，直接打开 **[http://127.0.0.1:8080/install](http://127.0.0.1:8080/install)**。

如果主控装在远程服务器上，在**自己的电脑**另开一个终端，替换用户名和服务器地址后执行：

```bash
ssh -N -L 8080:127.0.0.1:8080 user@server.example.com
```

保持 SSH 连接，在自己电脑上打开上面的安装链接。已配置 [HTTPS 反向代理](docs/getting-started.md#3-https-与被控配对) 时，也可以直接访问 `https://你的域名/install`。

<p align="center">
  <img src="docs/images/install.png" width="540" alt="OpenQZ 首次安装向导：一次性安装码、主控访问地址、数据库和管理员账号密码">
</p>

| 表单项 | 怎么填 |
| --- | --- |
| 一次性安装码 | 复制本次启动终端中的安装码。重启后使用新码。使用 systemd 时运行 `journalctl -u openqz -n 10 --no-pager` 查看。 |
| 主控访问地址 | 本机体验可保留 `http://127.0.0.1:8080`。接入宿主机时填写它能访问的 HTTPS 根地址，例如 `https://panel.example.com`，省略 `/install`。 |
| 数据库 | 首次体验选 **SQLite**，自动建库。MySQL 或 PostgreSQL 先准备独立空库，再按页面示例填写连接串。 |
| 管理员 | 输入首个管理员的账号和密码，密码长度为 12–72 字节。 |

点击 **安装并创建管理员**。看到下图后，点击 **进入管理台**，用刚创建的账号登录。

<p align="center">
  <img src="docs/images/installed.png" width="540" alt="安装完成，点击进入管理台登录">
</p>

### 3. 确认配置和登录入口

使用 `./start.sh` 安装后，主控会在 `openqz-master/` 下保存以下文件：

| 文件 | 用途 |
| --- | --- |
| `openqz.json` | 自动生成的主控配置，保存主控地址、数据库类型、连接信息和存储加密密钥。重启时自动读取。 |
| `openqz.db` | 选用 SQLite 时自动创建的数据库。管理员密码以哈希形式保存在数据库中。 |

**请一起备份 `openqz.json` 和数据库。** 使用 `OPENQZ_CONFIG` 可指定配置路径。`config.toml` 由使用命令行工具 `oqc` 的人按需配置，主控安装不会生成它。

- **管理员**访问 [`/admin/`](http://127.0.0.1:8080/admin/)；**客户**访问 [`/`](http://127.0.0.1:8080/)。使用域名时替换链接中的主机和端口。
- 首次访问 `/` 自动进入 `/install`。安装完成后，再打开 `/install` 会转到管理台。已有环境变量部署和安装中断的处理见 [配置参考](docs/development.md) 与 [恢复说明](docs/getting-started.md#5-维护升级和恢复)。

## 接入宿主机，开通第一台云主机

**准备导入轻舟旧库？** 请在刚安装好的空主控上先完成 [Legacy 导入](docs/legacy-import.md)，再添加新宿主机。全新部署从下方开始。

主控负责账号、资源分配和任务记录。每台宿主机安装一份对应的被控，由它主动连接主控、执行虚拟机操作。请先确认宿主机能访问主控 HTTPS 地址。

| 宿主机 | 下载文件 | 在宿主机上操作 |
| --- | --- | --- |
| Proxmox VE | `linux-and-tools` 中的 `OpenQZ-Controller-PVE-linux-amd64.tar.gz` | 解压进入 `openqz-pve/`，用 root 执行 `./install.sh --master https://panel.example.com`，替换为实际域名。 |
| Windows Hyper‑V | `windows-msi` 中的 `OpenQZ-Controller-HyperV-windows-amd64.msi` | 安装 MSI，双击桌面 **OpenQZ Controller**，输入主控 HTTPS 地址，点「生成配对码」→「复制配对码」。 |

1. **配对。** 进入管理台的「节点 → 添加宿主机」，在 5 分钟内粘贴六位配对码并提交。刷新列表，确认节点在线。Windows 配对成功后自动进入本机控制台，以后双击快捷方式直接进入。
2. **配置资源。** 为节点绑定地区和线路，在节点控制台设置系统盘、数据盘存储池、虚拟交换机或网桥、IP 地址池。
3. **准备模板。** 用 [Guest 模板工具](docs/templates.md) 制作镜像，连同同名 `.meta.json` 一起发布。在宿主机设置中核对系统类型、显示名称和系统指纹。新被控开通、重装使用该节点的模板；「系统镜像（轻舟）」仅供旧被控使用。
4. **开通并验收。** 创建客户，在「云主机 → 开通实例」选择线路、节点、模板和配置。到「任务中心」检查结果，再从客户面板测试远程连接。

| 管理台首页 | 节点 → 添加宿主机 |
| :---: | :---: |
| ![全新安装后的管理台，左侧是云主机和节点等入口](docs/images/admin.png) | ![被控配对码输入框](docs/images/pairing.png) |

| Windows 被控 · 填写主控地址 | Windows 被控 · 复制配对码 |
| :---: | :---: |
| ![OpenQZ Controller 首次启动](docs/images/hyperv-connect.png) | ![复制六位配对码，等待主控确认](docs/images/hyperv-code.png) |

本机窗口右上角提供 **解绑** 和 **卸载服务**。在主控解绑后，被控收到撤销结果会自动回到配对页。[Windows 安装、升级及解绑说明](docs/controller-install.md#windows-hyper-v)

## 客户怎样使用 MMUI

客户用单机账号或客户账号登录，选择自己的云主机。面板显示运行状态、资源使用、到期时间和连接方式。下图使用演示实例。

![MMUI 演示实例：配置、监控、网页远程及辅助控制台](docs/images/mmui.png)

- **远程与维护**：Windows 用 Web RDP，Linux 用 SSH。系统启动异常时，可打开辅助控制台查看启动画面。[连接与诊断](docs/remote-access.md)
- **自助管理**：按实例权限执行电源操作、重装、修改密码、管理端口映射和防火墙、创建快照和备份。
- **命令行与 Agent**：在「终端管理 → 接入本机 Agent」下载 `oqc`。打开主控的 `/downloads/oqc/AGENT.md` 查看配置说明，使用实例面板账号登录。执行 `oqc info` 核对目标，`oqc getstatus` 查看状态，`oqc port --help` 查看端口管理命令。

## 迁移、运维与开发

| 目标 | 工具与说明 |
| --- | --- |
| 导入轻舟数据，继续使用旧被控 | [Legacy 迁移工具](docs/legacy-import.md) · 先预检，再导入 |
| 接入小黑财务，继续管理已售主机 | [配置自带的轻舟插件](docs/lightboat.md) · 主控启用密钥、旧编号补录与联调 |
| 将已有 VM 交给新被控 | [Adoption 接管工具包](docs/adoption.md) · 人工或 AI 逐台核对和接管 |
| 制作 Windows / Linux 模板 | [GuestInjector](docs/templates.md) · Hyper‑V VHDX 与 PVE QCOW2 |
| 部署、升级和恢复 | [主控使用手册](docs/getting-started.md) · [被控安装与维护](docs/controller-install.md) |
| 参与开发与发布 | [源码结构与开发配置](docs/development.md) · [构建与发布](docs/release.md) · [第三方声明](docs/THIRD_PARTY_NOTICES.md) |

## 许可证

除另有声明外，OpenQZ 的原创代码和文档采用 [MIT + NO CLAUDE（MITNC-1.0）](LICENSE)。该协议允许商业使用，但不向 Anthropic 及第 2 条列明的其他主体授权。再分发时须保留版权声明、许可声明和第 2 条限制。

MMUI 继续适用 GPL-3.0，管理台上游模板继续适用 MIT。其他第三方组件按各自许可证使用，详见[第三方声明](docs/THIRD_PARTY_NOTICES.md)。
