# OpenQZ · 云主机管理平台

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)

**[项目文档 · Wiki](https://danvei233.github.io/OPENQZ/)　·　[远程前端演示](https://danvei233.github.io/RemoteWebPlus/)　·　[下载发行版](https://github.com/danvei233/OPENQZ/releases)　·　[最新构建](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml)**

OpenQZ 是一套可自行部署的云主机管理平台。你可以把 **Proxmox VE 和 Windows Hyper‑V** 宿主机接到同一个管理台，按地区和线路分配资源，为客户开通云主机。客户用浏览器登录自己的控制台，就能重装系统、远程连接、管理网络和备份。

已有轻舟业务也可以分步迁移：先导入客户和实例记录，保留原被控；再选择要接管的机器，逐台切换。小黑财务可以沿用轻舟插件与 OpenQZ 对接。

| 管理员 · 资源与实例 | 客户 · MMUI 云主机控制台 |
| :---: | :---: |
| ![管理台首页](docs/images/admin.png) | ![客户在 MMUI 查看云主机](docs/images/mmui.png) |

**想先体验？** [RemoteWebPlus](https://danvei233.github.io/RemoteWebPlus/) 用模拟数据展示远程桌面、触控和 SSH 终端。完整管理台和客户面板需要自行部署，安装、迁移和开发教程都在 [OpenQZ Wiki](https://danvei233.github.io/OPENQZ/)。

## 能做什么

| 场景 | 主要功能 |
| --- | --- |
| 管理宿主机 | 配对两种平台，查看在线情况和资源余量，按磁盘用途配置存储池，为节点分配地区、线路和地址池。 |
| 开通与运维 | 管理客户和套餐，按线路调度开通，调整配置、重装、改密、设置到期停用和自动删除；在任务中心核对执行结果。 |
| 发布系统镜像 | 注入来宾服务，用指纹关联不同平台的同一系统，按线路展示可用镜像，重装时核对当前节点是否支持。 |
| 更新主控与被控 | 主控、PVE 和 Hyper-V 可分别在[系统更新](docs/system-update.md)选择 GitHub 或 [CNB 国内镜像](https://cnb.cool/XiaoheiCloud/openqz/-/releases)。支持正式版和 Beta，更新前验证发布签名，启动失败自动回退。 |
| 远程与自助 | 在浏览器使用 Windows 远程桌面、Linux 终端和辅助控制台。按权限管理快照、冷备份、端口映射、防火墙和网站转发。 |
| 业务对接 | 兼容轻舟接口，支持小黑财务查询线路、同步镜像、开通和续费；通过任务编号跟踪耗时操作。单台实例也能用 `oqc` 命令行管理。 |

## 从哪里开始

主控提供网页、接口、账号和任务记录。每台宿主机上的控制器（被控）主动连接主控，负责执行虚拟机操作。镜像里的来宾服务（Guest）则负责在系统内配置网络、改密和提供终端等能力。

- **全新安装**：[安装主控](docs/getting-started.md) → [接入宿主机](docs/controller-install.md) → [制作镜像](docs/templates.md) → [开通第一台云主机](docs/instances.md)。
- **配置被控**：[PVE 设置](docs/pve-settings.md) · [Hyper-V 设置](docs/hyperv-settings.md) · [控制台图解：存储、GuestAgent、端口映射和 Web 建站](docs/controller-tour.md)。
- **已有轻舟**：先阅读[迁移路线](docs/migration.md)。导入旧库要使用刚初始化的空主控，请在添加节点前完成。
- **开发与集成**：[小黑财务](docs/lightboat.md) · [异步任务接口](docs/lightboat-async.md) · [源码结构和开发环境](docs/development.md) · [构建与发布](docs/release.md)。

在 Linux x86_64 上试用主控，解压后启动：

```bash
tar -xzf OpenQZ-Master-linux-amd64.tar.gz
cd openqz-master
./start.sh
```

复制终端中的一次性安装码，打开 **[本机安装向导 /install](http://127.0.0.1:8080/install)**。向导会生成 `openqz.json`，请与数据库一起备份。主控装在远程服务器上时，按[安装教程](docs/getting-started.md)建立 SSH 隧道。安装后管理台在 `/admin/`，客户面板在 `/`。

> **开通前要把镜像和元数据一起发布。** 例如 `debian12-guest.qcow2` 和 `debian12-guest.qcow2.meta.json` 应在同一目录。新被控不会通过文件名猜测系统类型；[查看填写示例](docs/templates.md)。

## 许可证

除另有声明外，OpenQZ 的原创代码和文档采用 [MIT + NO CLAUDE（MITNC-1.0）](LICENSE)。该协议允许商业使用，但不向 Anthropic 及第 2 条列明的其他主体授权。再分发时须保留版权声明、许可声明和第 2 条限制。

MMUI 继续适用 GPL-3.0，管理台上游模板继续适用 MIT。其他第三方组件按各自许可证使用，详见[第三方声明](docs/THIRD_PARTY_NOTICES.md)。
