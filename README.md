# OpenQZ

基于 Go 和 Vue 的 QZ 云主机主控，包含管理台、MMUI 用户台、节点协议适配和独立数据存储。

## 从发行包开始

先读 [完整安装与使用手册](docs/getting-started.md)。Linux x86_64 解压 `OpenQZ-Master-linux-amd64.tar.gz`，进入 `openqz-master` 运行 `./start.sh`，访问 `http://127.0.0.1:8080/install`，填写终端显示的一次性安装码。安装后从 `/admin/` 进入管理台，`/` 进入 MMUI。保管 `openqz.json` 和配套数据库。

- 全新业务：[安装 PVE / Hyper-V 被控并配对](docs/controller-install.md) → [制作 Guest 模板](docs/templates.md) → [配置资源和开通首台实例](docs/getting-started.md)。
- 现有业务：[一键导入轻舟记录](docs/legacy-import.md) 保留旧控制器，先于添加新宿主机执行。选择切换时，再使用 [单台接管工具包](docs/adoption.md) 逐台核对。
- 发布维护：[GitHub Actions、构建与发行](docs/release.md)。

## 项目目录

| 路径 | 用途 |
| --- | --- |
| `Backend` | Go、Gin、validator、GORM 服务 |
| `Backend/internal/master` | 实例、节点、授权、资源目录、到期策略等业务用例 |
| `Backend/internal/store` | SQLite、MySQL、PostgreSQL 持久化适配 |
| `Backend/internal/qz` | QZ KVM、Hyper-V 节点及回调协议 |
| [`Controller`](Controller/README.md) | 新宿主机控制器：Hyper-V、Proxmox VE、GuestService、控制台及插件 |
| `Frontend/admin` | 基于 Whbbit1999/shadcn-vue-admin 的管理台，源码随仓库一起检出 |
| `Frontend/portal` | 从本地 MMUI 完整复制并适配的用户台 |
| `Frontend/remote-ui` | Web RDP、VNC 和 SSH 会话界面，构建时同步到用户台 |
| `Controller/guest`、`Controller/protocol` | Guest 执行器及主控、被控、Guest 间的协议 |
| `domain` | 主控与被控共享的领域模型 |
| `Backend/cmd/oqc`、`Deploy` | 实例 CLI、发布及迁移工具 |
| [网页远程连接](docs/remote-access.md) | 直连、中转、证书配置及会话诊断 |
| `docs/FEATURE_INVENTORY.md` | 功能清单、实现状态和现场验收记录 |
| [Hyper-V 在线接管手册](docs/hyperv-online-handoff.md) | 轻舟存量接管、Windows 在线补装 Guest、R620 例外和回滚 |
| [MMUI 网页控制台方案](docs/mmui-web-console.md) | Hyper-V VMConnect、PVE noVNC、交互设计和验收目标 |

## 开发环境 / 原环境变量部署

完整构建使用 Go 1.26、Node.js 22.15 及以上、npm、Python 3 和管理台 `package.json` 指定的 pnpm。Go 模块通过相对路径引用本仓库的共享代码，请保留目录结构。

在 PowerShell 中启动后端。

```powershell
Set-Location D:\项目\OpenQZ\Backend
$storageKeyBytes = New-Object byte[] 32
[System.Security.Cryptography.RandomNumberGenerator]::Fill($storageKeyBytes)
$env:OPENQZ_STORAGE_KEY = [Convert]::ToBase64String($storageKeyBytes)
$env:OPENQZ_DB_DRIVER = 'sqlite'
$env:OPENQZ_DB_DSN = './openqz.db'
$env:OPENQZ_ADMIN_USER = 'admin'
$env:OPENQZ_ADMIN_PASSWORD = '<填写初始管理员密码>'
$env:OPENQZ_PUBLIC_URL = 'https://<节点可访问的主控域名>'
$env:OPENQZ_ADDR = '127.0.0.1:8080'
$env:GIN_MODE = 'release'
go run ./cmd/openqz
```

`OPENQZ_STORAGE_KEY` 用于加密数据库中的节点密钥。首次启动后保存该值，后续启动沿用同一个值。初始管理员通过环境变量创建，后续账号与权限在管理台管理。

| 环境变量 | 用途 |
| --- | --- |
| `OPENQZ_DB_DRIVER` | `sqlite`、`mysql` 或 `postgres`，默认 `sqlite` |
| `OPENQZ_DB_DSN` | 对应数据库连接字符串，默认 `./openqz.db` |
| `OPENQZ_STORAGE_KEY` | 32 字节随机密钥的 Base64 编码 |
| `OPENQZ_ADMIN_USER` | 初始管理员用户名 |
| `OPENQZ_ADMIN_PASSWORD` | 初始管理员密码 |
| `OPENQZ_PUBLIC_URL` | QZ 节点可访问的主控根地址 |
| `OPENQZ_ADDR` | API 监听地址，默认 `127.0.0.1:8080` |
| `OPENQZ_ENABLE_HOST_CONTROL` | 新被控服务；网页安装默认开启，原环境变量部署需显式设为 `true` |
| `OPENQZ_CONFIG` | 网页安装配置路径，默认 `./openqz.json` |
| `OPENQZ_STATIC_DIR` | 合并后的前端目录（发布包 `web`） |
| `OPENQZ_SITE_IMAGE_DIR` | 站点图片保存目录，默认 `./uploads/site` |
| `OPENQZ_LOG_DIR` | 主控运行日志专用目录，默认 `./logs`，文件名 `openqz.log` |
| `OPENQZ_LOG_FILE_MB` | 主控、被控分别设置单个文件上限，默认 4 MiB |
| `OPENQZ_LOG_TOTAL_MB` | 每个运行日志目录内所有活动文件和轮转文件的总上限，默认 64 MiB |

日志大小按正整数 MiB 配置，各服务重启后生效。被控的 `runtime/data/log` 内，插件日志、`events.jsonl` 和 `.service.jsonl` 服务诊断共享预算。文件写满即轮转，超出总量时优先清理最早的归档，再清理最久未写的日志。设置的单文件上限高于总量时按总量执行。调低上限后，启动时会清理超限的旧文件。系统事件日志由宿主系统管理，数据库的操作审计、任务记录独立保存。

MySQL DSN 示例为 `user:password@tcp(127.0.0.1:3306)/openqz?charset=utf8mb4&parseTime=True&loc=UTC`。PostgreSQL DSN 示例为 `host=127.0.0.1 user=openqz password=password dbname=openqz port=5432 sslmode=disable TimeZone=UTC`。本地自动化测试使用 SQLite，MySQL 和 PostgreSQL 的实际实例联调待验收。

在另一个终端启动管理台，访问 `http://127.0.0.1:5173/admin/`。

```powershell
Set-Location D:\项目\OpenQZ\Frontend\admin
pnpm install
$env:OPENQZ_DEV_API = 'http://127.0.0.1:8080'
pnpm exec vite --host 127.0.0.1 --port 5173 --strictPort
```

启动用户台，访问 `http://127.0.0.1:5188/`。

```powershell
Set-Location D:\项目\OpenQZ\Frontend\portal
npm install
$env:OPENQZ_DEV_API = 'http://127.0.0.1:8080'
node ./node_modules/vite/bin/vite.js --host 127.0.0.1 --port 5188 --strictPort
```

用户台登录界面提供客户账号、单机账号两种模式和客户注册。客户与实例的归属关系由管理台分配。

## 构建与验证

分别在注释标明的目录运行。先生成被控内嵌的控制台，再编译 Go 服务。远程界面会同步脚本、样式和资源版本到用户台，CLI 下载包也需要在用户台打包前生成。

```powershell
# Controller/panelweb
npm ci
npm run build

# Controller
go test ./...
go build ./cmd/openqz-controller

# 分别在 Controller/guest、Controller/protocol/guest、Controller/protocol/host、domain
go test ./...

# Backend
go test ./...
go build ./cmd/openqz

# Frontend/admin
pnpm install --frozen-lockfile
pnpm exec vitest run --maxWorkers=2
pnpm build

# Frontend/remote-ui
npm ci
npm test
npm run build

# Frontend/portal
npm ci
python ../../Deploy/build-oqc.py  # 构建主控下载的 Windows / Linux 客户端和 SHA256SUMS
npm test
npm run build
```

管理台静态文件生成到 `Frontend/admin/dist`，部署路径为 `/admin/`。用户台静态文件生成到 `Frontend/portal/dist`，部署路径为 `/`。同源代理 `/api/` 到 Go 服务，两个前端使用 History 路由并需要对应的首页回退。

后台实例子标签加载用户台构建产物 `/admin-instance.html`。网关应直接返回此文件，并允许同源框架嵌入（`Content-Security-Policy: frame-ancestors 'self'`）。分域部署时，将管理台的 `VITE_OPENQZ_PORTAL_ORIGIN` 设为用户台来源，将用户台的 `OPENQZ_ADMIN_ORIGIN` 设为管理台来源，并在生产网关的 `frame-ancestors` 中列出管理台的精确来源。嵌入入口和独立用户台都通过各自同源的 `/api/` 访问 Go 服务。开发环境的默认端口为 5173/5188；自定义端口也通过这两个变量指定来源。

QZ 回调地址为 `POST /api/callback/index`，也兼容 `/api/callback` 和 `/api/Callback/index`。`OPENQZ_PUBLIC_URL` 填可被节点访问的主控公开基址；OpenQZ 按节点协议生成回调字段。服务验证旧 QZ RSA 签名、时间戳、任务、动作和幂等回执。

## 功能范围

系统镜像（轻舟）管理旧节点目录。新控制器开通、重装直接查询目标宿主机的可用模板，按该宿主机的镜像标识校验。模板管理入口为节点控制台的「镜像与启动介质」。

管理台覆盖控制台、多工作区、实例开通与配置、批量操作、管理员、权限组、客户、节点、资源目录、IP 管理、到期规则、任务、日志和站点设置。用户台保留 MMUI 页面及 Ant Design Vue，接入监控、电源、重装、VNC、ISO、密码、时间、快照、备份及网络规则。

裸金属、虚拟主机和数据库托管功能已移除。轻舟业务数据可用独立的 Legacy 工具导入。两台真实节点的验收结果及已知问题见 `docs/FEATURE_INVENTORY.md`。

第三方来源与许可证见 `docs/THIRD_PARTY_NOTICES.md`。


### 实例 Agent CLI

发布前在仓库根目录执行 `python Deploy/build-oqc.py`，再构建用户台，保留 `dist/downloads/oqc`。由主控托管静态目录，外层代理将 `/downloads/oqc/` 原样转给主控并保留原 Host 和查询参数。`/downloads/oqc/AGENT.md` 随主控编译，按请求域名生成 API 和下载地址。开发时在 `Backend` 运行 `go run ./cmd/oqc --help`。
