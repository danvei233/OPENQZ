# GuestAgent 与宿主机 GuestService

**GuestAgent 是来宾侧的薄执行内核。** 安装为 Linux `root` / Windows `LocalSystem` 服务。它负责五件事：连接、执行、终端、文件、自维护。改密、网络、防火墙、磁盘扩容、软件安装、Docker、监控、用户权限、计费和资源限制由宿主机插件或主控编排。来宾无需 Web、数据库、业务插件、SSH 或 IP 网络；配置用受系统权限保护的 TOML 与独立密钥文件。

```mermaid
flowchart LR
  Master["OpenQZ 主控：人员权限、实例归属、审计"] --> Host["宿主机控制器：任务和权限"]
  Host --> GuestService["内置 GuestService：授权、连接池、状态"]
  Features["改密 / 救援 / 网络等插件"] -->|"受控 SDK 调用"| GuestService
  Guest["VM 内 GuestAgent：root / LocalSystem"] -->|"Guest 主动连接：控制通道 / 文件通道"| GuestService
  Guest --> OS["执行器、进程、PTY / ConPTY、文件"]
  Supervisor["本机 Supervisor：守护、健康检查、更新、回滚"] --> Guest
```

## 传输矩阵与信任

| 宿主机 | 来宾 | 首选原生目标 | 宿主机准备 / 验收 |
| --- | --- | --- | --- |
| Hyper-V | Linux | `AF_VSOCK`，`VMADDR_CID_HOST=2` | 主机注册与端口对应的 Hyper-V Service GUID；校验来宾内核 VMBus/vsock 和启停后重连。 |
| Hyper-V | Windows | `AF_HYPERV`，`HV_GUID_PARENT` | 主机注册 Service GUID；校验来宾的 Hyper-V Socket API 及主机监听端的来宾标识。 |
| PVE/KVM | Linux | `AF_VSOCK`，`VMADDR_CID_HOST=2` | VM 启用 virtio-vsock，宿主机维护 Guest CID 分配及库存映射。 |
| PVE/KVM | Windows | `AF_VSOCK`，`VMADDR_CID_HOST=2` | VM 启用 virtio-vsock，镜像预装并验收适配版本的 VioSock 驱动及用户态接口。 |

平台参考：[Microsoft Hyper-V sockets](https://learn.microsoft.com/en-us/windows-server/virtualization/hyper-v/make-integration-service)、[virtio-win VioSock 头文件](https://github.com/virtio-win/kvm-guest-drivers-windows/blob/master/viosock/inc/vio_sockets.h)。目标组合都要实测，尤其 PVE + Windows 的驱动版本、镜像部署、冷启动与重连。来宾按启动配置和本机驱动探测选择候选；宿主机只接受白名单服务标识，来宾仅拨表中固定父宿主机地址及配置服务端口。连接失败进入带抖动的退避。套接字地址、系统自报的 hypervisor 和主机名用于定位或诊断；身份以以下认证结果为准。

1. 制作镜像时只预装可执行文件和服务。新建或重装时，通过受控的按 VM 注入流程提供宿主机信任材料和单次绑定材料；由来宾生成独立密钥。克隆生成新绑定；重装、迁移和恢复到旧快照由控制器校验绑定代数和当前宿主机。过期绑定必须重新建立。
2. 开始协议前做双向认证。设计基线为在原生套接字上使用 TLS，来宾验证宿主机证书和预置身份，宿主机验证来宾凭据、绑定代数和已分配的数字实例 ID。宿主机同时将传输提供的来宾端点元数据（Guest CID 或平台提供的 VM 身份）与虚拟化库存核对。若目标平台取不到可核对的端点元数据，保持 `trust_failed`，另行验证受信绑定方案后再启用执行类能力。
3. 控制连接认证成功才发放短期、单次文件通道票据；同一来宾主动建立文件连接，完成相同身份认证并核对控制会话 ID、对端和连接代数。替换控制连接时撤销旧文件连接与票据。
4. 生命周期操作、救援终端、文件和更新各自授权。实际调用由宿主机从已认证通信上下文识别插件身份；授权绑定实例、行为、请求用途和截止时间，撤销实时传播并关闭对应流。同一物理宿主机上的两个来宾也单独授权。默认记录操作者、用途、实例、开始/结束、退出码和更新版本；密码、stdin、文件内容、终端内容默认排除。

## 宿主机 GuestService

`GuestService` 是每台宿主机上的内置函数契约 `guest-service.v1`。它持有原生 socket、密钥、文件通道票据和连接池。业务插件通过 `app.GuestService()` 调用函数，自己提供改密、在线终端等业务入口。更新与重启分别需要宿主明确授予的维护动作。

Controller SDK 提供 `app.PiAgent()` 作为 Pi CLI 的薄封装。它通过当前 GuestService 授权，在来宾内启动 `pigo -p … --output-format stream-json`，并提供进程状态、按游标读取输出和取消操作。Pi 可执行文件、模型凭据与默认模型由来宾镜像或后续签名安装包管理，宿主服务继续负责授权、审计、输出读取和进程生命周期。镜像预装及来宾侧安装流程尚未接入。

- 连接池使用 `(HostID, InstanceID, BindingGeneration)` 索引；每个实例最多一个有效控制连接和一个按需文件连接。新连接经过完整认证再以代数替换旧连接，老连接的状态写入和响应自动失效。连接状态、VM 电源状态、来宾业务状态独立维护。
- 上报 `not_configured / connecting / online / offline / incompatible / trust_failed / updating`、原因码、agent/协议版本、能力、上次通信与观测时间。宿主机重启后从库存重建；在线状态由真实新连接确认。主控/插件可读当前快照和带游标的状态变化，游标超期回全量快照。离线时保留过时的最后版本与诊断。
- 各宿主机、实例和调用方分别限制连接、并发操作、帧、输出、带宽和队列；流使用窗口和取消控制，文件积压让出心跳和取消。断线关闭终端和输入流，运行中的程序按任务策略继续有界运行或终止。执行结果从已记录的请求 ID 或本机有限结果缓存查询；未知效果由宿主机自动对账，避免以新 ID 重复执行有副作用的指令。
- 改密由宿主机生命周期插件选择 OS 策略，凭据通过受权标准输入或等价密钥传递，输出过滤后按退出结果及适用平台的验证结果回执。Guest 的协议只有通用执行能力，Linux/Windows 的账户命名与权限规则留在插件。

## 协议与平台实现

使用长度前缀的 Protobuf 帧。启用 `file_port` 时，上传与下载分块走独立原生连接，内容写进 Protobuf `bytes`。解码帧上限为 256 KiB，文件数据块为 16 KiB；命令和终端按有界批次读取输出。来宾发起连接；认证握手完成后，宿主机发送操作请求、来宾返回执行结果或输出批次。

初版约定 4 字节无符号大端长度，握手前后均使用固定上限校验，认证成功后可协商更小的帧。`request_id` 关联回执与同步调用的最终结果；带 stdin 或流式输出的 `exec.run` 先回运行记录及 `stream_id`，相同流按 stdin/stdout/stderr 区分字节方向，断开时可用已保存请求 ID 查询最终状态。上传结束后由 `commit_upload` 提交，重复提交经上传票据返回同一结果；未收到平台写入回执时先查询该上传的状态。文件目录和元数据请求仍在控制面，上传下载的数据帧才走文件连接。

| 模块 | 接口 | P0 行为 |
| --- | --- | --- |
| Agent | `agent.ping/info/capabilities/update/update_status/restart` | 探测、版本、基本 OS/架构/主机名/权限和 shell；协商后按能力执行，重连有抖动。更新/重启交给 Supervisor。宿主可按签名清单摘要查询最近一次更新结果。 |
| 执行 | `exec.run/status/output/cancel/list` | 同步、异步、流式；程序与参数或明确 shell 脚本二选一；传入 cwd、env、stdin、超时。stdout 与 stderr 分开，状态区分启动失败、退出、超时、取消和未知，退出码可为空。取消与超时清进程树：Linux 校验进程组/隔离边界，Windows 使用 Job Object。 |
| 终端 | `terminal.open/write/output/resize/close` | Linux 用 PTY，Windows 用 ConPTY；二进制数据双向流，取消及断线回收，调整窗口大小。现有管理台可在获得实例救援授权后显示网络独立的在线终端。 |
| 文件 | `file.upload/download/stat/list/mkdir/remove/rename/chmod/checksum` | 数据通道支持并发、分块、有界续传和 SHA-256；上传先写同卷临时文件，校验后原子提交。续传绑定路径、内容版本、实例和授权，拒绝偏移或摘要冲突。根据授权工作区约束路径并处理符号链接、Windows 重解析点及目标替换竞态；Windows `chmod` 无兼容能力时返回 `unsupported`。 |
| 自维护 | 系统服务、Supervisor、签名发布包 | Supervisor 在当前 Agent 运行时独立检查 Ed25519 签名、平台、大小、SHA-256 和递增代数，再暂存至非活动槽。候选连续通过约 20 秒的认证心跳后提交；75 秒内未健康、启动失败或试运行中服务中断时恢复已提交的版本。持久化活动槽和最近一次尝试结果，坏包保留原进程。 |

业务以外的最小运行日志和诊断列 P1；P0 保留启动、身份校验、进程错误与更新结果所需的诊断。Supervisor 状态使用小型本地文件和原子更新。控制、文件和终端的句柄生命周期独立，文件流中断后适用续传，终端关闭后重新开会话；宿主机收到文件原子提交结果才报完成。

## 临时转发

GMK 的 PVE 模板使用 `rescue_all_ports = true`，由控制器根据该实例已登记的映射选择目标。固定列表模式与全部端口模式互斥，切换版本请同时更新 Supervisor 和 Agent。

在需使用转发的来宾 TOML 中配置 `rescue_port = 47124` 与 `rescue_ports = [3389]`，宿主 JSON 中配置 `"rescue_port": 47124`。`rescue_port` 是独立的原生套接字服务端口；Hyper-V 宿主需注册对应 Service GUID。`rescue_ports` 是该来宾允许接入的本机服务端口；例如 RDP 使用 `3389`。Guest 主动通过 VSOCK/HVSocket 连接，并使用独立 ALPN、双向 TLS、证书指纹和 VM 端点身份认证。

```text
openqz-controller rescue-forward -config guest-service.json -instance 3 -guest-port 3389
```

看到 `state: ready` 时，来宾已经通过身份认证并确认允许目标端口。`host_port` 是操作系统分配的端口，宿主机在全部 IPv4 接口上以相同端口监听 TCP 和 UDP；来宾目标服务继续使用自己的身份验证。iKuai 的目的地址填宿主机在 iKuai 侧可达的 IP，并将两种协议转到这个 `host_port`。每次命令绑定一台 VM 和一个目标端口；调用方结束进程或取消上下文即可关闭监听和已有连接，入口本身没有到期时间。每个原生 `rescue_port` 同时由一个转发进程监听。

实际数据转发使用 [VPNKit libproxy](../protocol/guest/internal/vpnkit/README.md)（`42340d105737658de198210f3fac377ff56c7256`）：TCP 使用 `ProxyStream`，UDP 使用 `UDPProxy` 跟踪客户端并使用 VPNKit 数据报封装。UDP 保留报文边界，空闲流可回收，同一来源后续发包会重建流。控制器与来宾需使用相同的转发协议版本（本版 ALPN 为 `openqz-rescue/2`）；健康、心跳和系统信息仍走原控制通道。

2026 年 12 月 11 日，VPNKit 版本在 GMK/PVE 与 R620/Hyper-V 各一台 Windows、Linux 测试 VM 上验证了 TCP 半关闭、两个独立的 UDP 客户端、65,507 字节 UDP 数据报和端口回收。两台 Windows 来宾还通过了真实 RDP 服务的 X.224 协商；测试到协议握手为止。测试流量从宿主本地发出，公网 NAT 规则保持原样。

## 系统服务管理

选用 [`kardianos/service`](https://github.com/kardianos/service) 封装 Windows Service 和 Linux systemd 的安装、卸载、启停、状态查询和服务入口。宿主机注册 `openqz-controller`，Windows 交互窗口仍独立运行；来宾只注册 `openqz-guest-supervisor`，服务以 Linux `root` 或 Windows `LocalSystem` 运行，Supervisor 启动具体槽位的 Agent。系统服务重启整个 Supervisor 与其子进程；`agent.restart/update` 只重启或切换 Agent。这样更新期间 Supervisor 仍能做健康检测与回滚。

Go 的 system-service 适配器放在宿主机和来宾各自的启动层：`Start` 拉起运行循环后及时返回，`Stop` 通知取消并等待有界退出；控制器、Agent 和 Supervisor 自己处理连接关停、进程回收和状态落盘。安装程序需要管理权限，使用绝对路径和受保护的配置/状态目录。验收覆盖 Windows SCM 与 systemd 的安装、自动启动、状态查询、停止、崩溃重启及卸载保留设置。依赖版本在服务入口实现时固定到各模块的 `go.mod`。

## 代码与验收

- `guest/`：独立 Go 模块。0.1.3 在原生传输、认证、心跳和守护的基础上加入执行、交互终端、独立文件通道和签名更新。[Guest README](../guest/README.md) 包含构建和测试配置。
- `internal/guestservice/`：宿主侧多 VM 控制连接池。`openqz-controller guest-service -config <path>` 监听原生套接字，并定期向 stdout 输出 JSONL 快照。新连接通过端点、凭据、协议及初次心跳验证后接替旧连接。失败的候选连接保留当前会话，旧会话的迟到心跳和断线事件会被丢弃。
- `sdk/host/v1/guest.go` 的 `GuestService` 和 `GuestMaintenance` 已实现为宿主进程内接口。每次调用由宿主授权回调检查实例和操作。每台 VM 保留最近 64 个状态变化；空游标、过期游标或宿主重启时返回当前快照。
- `openqz-controller -home <runtime-directory> -guest-config <path> run` 在同一宿主进程内启动 GuestService 并恢复已批准的插件。`Interface/guest-service.v1.json` 列出内置能力，路由为空；其他插件调用 `sdk.App.GuestService()`。来宾按本机配置声明已开启的能力。
- `protocol/guest/v1/guest.proto` 是宿主和来宾共用的协议。插件函数通过现有 OPENICE 私有 RPC 回调，原始来宾错误透传给调用插件；审计仅记录动作和结果。

### 插件调用

宿主可信调度入口 `Manager.CallWithGuestGrant` 为插件函数传入授权。授权由外部业务调度负责，绑定插件包、操作者、用途、VM ID 及库存引用、允许的动作、授权编号和截止时间。后续调用使用同一授权编号来读取同一进程、终端或继续上传。插件每次传入当前函数调用的 `ctx`，跨调用只保存返回的句柄或上传票据。主控与控制器的远程调度及业务端点由各自模块接入。

| 能力 | SDK 函数 | 授权动作 |
| --- | --- | --- |
| 来宾状态 | `GetStatus`、`ReadStatusEvents` | `getStatus`、`readStatusEvents` |
| 执行与进程 | `Run`、`GetProcess`、`ReadOutput`、`CancelProcess`、`ListProcesses` | 分别为 `exec.run/status/output/cancel/list` |
| 交互终端 | `OpenTerminal`、`ReadTerminal`、`WriteTerminal`、`ResizeTerminal`、`CloseTerminal` | `terminal` |
| 上传 | `OpenUpload`、`WriteUpload`、`UploadStatus`、`CommitUpload`、`CloseUpload` | `file.upload` |
| 下载 | `OpenDownload`、`ReadDownload`、`CloseDownload` | `file.download` |
| 文件管理 | `StatFile`、`ListFiles`、`ChangeFile`、`ChecksumFile` | 分别为 `file.stat/list/change/checksum` |
| Agent 维护 | `RestartAgent`、`UpdateAgent`、`GetUpdateStatus` | 分别为 `agent.restart/update/update.status` |
| VPNKit 救援 | `OpenForward`、`GetForward`、`CloseForward` | `rescue.forward` |

- 终端读取最多返回 16 KiB；暂时无输出时返回空数据和 `EOF=false`。读到 `EOF`、主动关闭、授权过期、插件停止或来宾连接失效时，宿主回收句柄。长时间运行的程序用 `Run` 异步模式配合 `ReadOutput` 游标；OPENICE 单次函数 RPC 有 30 秒上限。
- 上传打开时提供路径、总大小和 SHA-256，每次提交至多 16 KiB，并使用最后收到的偏移继续写。`CommitUpload` 成功后 `Published=true`。若中断，用原授权及上传票据查询已确认偏移，再用路径、总大小、SHA-256 重新打开；`CloseUpload` 释放宿主句柄并保留来宾暂存文件。Agent 的暂存记录有 15 分钟空闲窗口。
- 下载按返回的起始偏移和二进制块推进，读到 `EOF` 后调用 `CloseDownload`。续传重新打开时提供已保存的偏移和 SHA-256；完整新下载由宿主校验摘要，续传调用方还应合并已有文件并校验整份摘要。
- `OpenForward` 为已授权来宾和目标端口创建 VPNKit 转发。用 `GetForward` 查询 `ready`、宿主地址及端口，或读取启动和连接失败的原始错误。宿主同一个原生救援端口一次服务一个转发。数据面没有自动到期时间，调用方用 `CloseForward` 主动回收；插件和控制器退出也会回收。iKuai 和公网规则由网络业务插件或运营侧处理。

联测时可复制 [宿主配置示例](../guest-service.example.json)。`id` 填 OpenQZ 实例 ID，`provider_ref` 填本宿主的库存引用，`cert_sha256` 填该 VM 独立来宾证书的 DER SHA-256。PVE 的 `peer` 填实际分配的 VSOCK CID；Hyper-V 的 `peer` 填 VM GUID，Linux 来宾的 `transport` 仍填 `vsock`，Windows 来宾填 `hvsock`。配置中的相对凭据路径以配置文件所在目录为准。宿主和来宾凭据的签发要求见 [Guest README](../guest/README.md)。

Hyper-V 新实例可启用原生 CSR 注册。GuestService 配置增加独立的 `enrollment_port`、`signing_ca` 和 `signing_key`，签发 CA 必须由 `peer_ca` 信任；签发私钥留在受限的宿主机配置目录。新建 VM 的持久化资源记录进入 `ready` 后，来宾通过 HVSocket 提交 Ed25519 CSR。控制器按来宾 VM GUID 查找当前活动记录，从服务端取得 OpenQZ 实例 ID 和 ProviderRef，再签发带 `clientAuth` 用途及实例范围 SPIFFE URI 的证书。重复请求只会返回同一实例、同一公钥的已存证书。来宾将私钥、证书、CA 和宿主证书指纹写入配置目录旁的 `guest-identity`，后续控制连接继续执行双向 TLS 与宿主证书指纹校验。首次部署和新机镜像可在 Guest TOML 中省略三项 TLS 文件，启用 `enrollment_port` 后由 Agent 创建身份文件。该流程已有本地签发、配置和证书链测试，指定测试机的首次注册验收仍待执行。

2026 年 12 月 11 日，四台专用测试 VM 使用 Guest Agent 0.1.1 与两台宿主的 GuestService 完成以下联测：

| 宿主 | 来宾 | 通道 | 实测结果 |
| --- | --- | --- | --- |
| R620 / Hyper-V | `Danvei`，Windows Server 2022 | HVSocket | 双向认证、系统信息、心跳；断开两个虚拟交换机后停启服务，离线后重新认证并恢复心跳。验收后恢复网卡连接。 |
| R620 / Hyper-V | `HYP-TEST-GUST-LINUX`，实验 Linux | VSOCK | 无网卡启动；双向认证、系统信息、心跳、VM 重启后重连。 |
| GMK / PVE | `PVE-TEST-GUST-LINUX`（19024），Debian 13 | VSOCK | 仅有 loopback；双向认证、系统信息、心跳、systemd 服务停启后重连。 |
| GMK / PVE | `PVE-TEST-GUST-WIN`（19025），Windows Server 2022 | VSOCK | 无网卡；微软签名 VioSock 驱动正常，LocalSystem 服务停启后重连并恢复心跳。 |

每台来宾断开时，宿主记录 `offline/control_disconnected`，重连后代数递增；同一宿主上的另一台来宾保持在线，代数不变。测试使用预置的独立 VM 证书。
- **Guest P0 启动链路：** 实测结果见上表。连接替换、候选连接鉴权失败和游标隔离由自动化测试覆盖。剩余真机故障场景包括驱动缺失、凭据失效、协议版本不交集，以及异常中断后的恢复。
- **Guest P0 功能链路：** 四种组合均在专用测试机验证了命令执行、标准输入和输出、退出码、超时、交互终端和尺寸调整，以及独立文件通道、上传续传、提交可见性、摘要和逐字节下载。改密属于宿主插件，待接入真实权限后进行改密与登录验收。
- **OPENICE 插件链路：** 四种组合通过真实沙箱插件验证了在线状态、命令、跨调用终端、文件分块续传及二进制校验，并覆盖跨操作者访问、授权过期和插件重启后的旧句柄隔离。R620 的 `Danvei` 断开两张网卡后，由插件创建 VPNKit 转发并通过 RDP 协商；显式关闭后端口可回收，测试结束恢复两张网卡。此项流量从宿主本地发出。
- **签名更新：** R620 Windows 和 GMK Debian 实测通过坏签名、摘要不符时保留旧进程、启动失败自动回滚、签名更新成功、拒绝降级，以及试运行期间丢失认证心跳后的自动回滚。回执由 Supervisor 写入并通过已认证的 GuestService 返回。
- **Guest P1 诊断：** 记录可定位原因的状态与日志，确保身份凭据、明文密码和原始会话数据不进入日常诊断。宿主机和主控分别呈现连接状态、最近在线和操作失败原因。

Guest 的 P0/P1 是此模块自己的优先级。整体路线将传输、身份、GuestService 状态接到主控；首次发布改密与救援能力前通过本页 Guest P0 的端到端门槛。原生 CSR 首次注册已实现，凭据轮转仍待设计和联测。

最小实机环境为两台宿主机、四台独立测试 VM：每台宿主机各运行一台 Linux、一台 Windows。先用两台 Linux 打通原生通道即可开工。每台 VM 建立一份干净快照，复用于改密、关网卡、重启与回滚；克隆身份测试如需额外来宾，当场临时克隆一台即可。
