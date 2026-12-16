# OpenQZ GuestAgent

GuestAgent 主动连接宿主机的原生虚拟机套接字。当前版本实现控制连接、TLS 1.3 双向认证、证书指纹校验、Protobuf 版本协商、心跳、系统信息和退避重连。Windows 以 LocalSystem 运行，Linux 以 root 运行；Supervisor 独立管理 Agent 子进程。宿主机探针在认证前先核对连接端点的 CID 或 VM ID，随后验证 `agent.info` 和 `agent.ping`。

宿主侧提供按 VM 隔离的连接池、状态与事件查询，以及插件可直接调用的执行、终端、文件、维护和 VPNKit 救援函数。执行及终端由 `allow_exec`、`allow_terminal` 分别启用；文件操作限制在 `file_root`。0.1.4 加入原生会话结束时的下载资源回收，以及空闲上传定期清理。四种来宾组合的实机结果见 [GUEST_AGENT.md](../docs/GUEST_AGENT.md)。

| 用途 | 依赖 | 选择 |
| --- | --- | --- |
| Windows/Linux 系统服务 | [`kardianos/service`](https://github.com/kardianos/service) | 封装 SCM 和 systemd，统一安装、启停和状态查询。 |
| Linux Guest、Linux 宿主机 | [`mdlayher/vsock`](https://github.com/mdlayher/vsock) | `AF_VSOCK`；支持带 context 的拨号和读取对端 CID。 |
| Hyper-V Windows Guest 和宿主机 | [`Microsoft/go-winio`](https://github.com/Microsoft/go-winio) | Hyper-V Socket、父分区 GUID 和子 VM 地址。 |
| PVE Windows Guest | [`FuturFusion/vsock`](https://github.com/FuturFusion/vsock) | 带 virtio-win VioSock 支持的 `mdlayher/vsock` 分支，固定到特定提交。在 GMK 的 Windows Server 2022 专用测试机上已验证。 |
| TOML | [`pelletier/go-toml/v2`](https://github.com/pelletier/go-toml) | 严格解析，拒绝未知配置字段。 |
| 序列化与平台 API | [`google.golang.org/protobuf`](https://github.com/protocolbuffers/protobuf-go)、[`golang.org/x/sys`](https://go.googlesource.com/sys) | 生成消息类型；读取 Windows 服务令牌和系统版本。TLS、X.509 和进程管理用 Go 标准库。 |

终端在 Linux 使用 [`creack/pty`](https://github.com/creack/pty)，Windows 使用系统 ConPTY 和 Job Object。启用 `file_port` 时，宿主与来宾须配置相同的原生端口，且与控制和救援端口不同。Hyper-V 还需注册该端口对应的服务 GUID。

二进制使用 Go 1.26 构建：`go build ./cmd/...`；本地联测用 `go test ./...`。协议及生成代码位于独立的 [guest-protocol 模块](../protocol/guest)，宿主机和来宾可共用这份定义。修改协议后在 `../protocol/guest` 执行：

```sh
protoc -I . --go_out=. --go_opt=paths=source_relative v1/guest.proto
```

测试机安装：将 `guest-agent` 和 `guest-supervisor` 放入仅管理员可写的目录，Windows 对应文件名有 `.exe` 后缀。在同目录创建 `guest.toml`（参见 [guest.example.toml](guest.example.toml)）。预置身份时，为每台测试 VM 签发独立的 `clientAuth` 证书，宿主机的 `serverAuth` 证书应包含 `host_name` 对应的 SAN；双方信任对方签发 CA，并配置对方叶证书 DER 的 SHA-256。Hyper-V 的首次注册模式可在 `guest.toml` 配置 `enrollment_port`，省略 `peer_ca`、`certificate` 和 `private_key`，并让受信的 GuestService 开放同一端口。Agent 在 HVSocket 上生成 Ed25519 私钥和 CSR，验证收到的客户端证书与宿主 `serverAuth` 证书链后，将身份保存在 `guest-identity` 子目录。GuestService 的签发 CA 和私钥保存在宿主受保护配置目录，签发 CA 应由 `peer_ca` 信任。配置、私钥分别放在 root 或 SYSTEM/Administrators 可访问的受保护路径。

在管理员终端运行 `guest-supervisor install`、`guest-supervisor start`、`guest-supervisor status`（Linux 从当前目录执行时命令为 `./guest-supervisor`，Windows 为 `.\guest-supervisor.exe`）。服务注册名是 `openqz-guest-supervisor`。停止或清理测试服务，用 `stop`、`uninstall`；配置和证书可另外保留。

需要启用更新时，把 Ed25519 公钥的 PEM 文件设为 `release_public_key`，签名私钥留在签发端。授权宿主先上传二进制到 `file_root`，再发送签名清单。清单包含 `version`、`generation`、`os`、`arch`、`size`、`sha256`；签名覆盖原始清单字节。宿主可用原始清单的 SHA-256 查询最近一次更新的阶段和原始错误。Supervisor 的状态目录与 `file_root` 分开，目录权限由安装者设置。

在宿主机运行探针进行只读联测：

```sh
guest-host-probe -port 47123 -peer <VM-CID-or-VM-ID> -peer-ca guest-ca.pem -cert host.pem -key host-key.pem -peer-sha256 <guest-leaf-fingerprint> -once
```

Linux 宿主机应已为测试机分配 VSOCK CID，`-peer` 使用其十进制值。Hyper-V 宿主机使用测试机的 VM GUID，并提前注册端口对应的 Hyper-V Socket Service GUID：`<port 的八位十六进制>-facb-11e6-bd58-64006a7986d3`。端口 `47123` 对应 `0000b813-facb-11e6-bd58-64006a7986d3`。探针默认持续验证心跳；带 `-once` 时在收到第一条有效 ping 回执后退出。
