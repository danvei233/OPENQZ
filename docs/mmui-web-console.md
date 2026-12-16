# MMUI 网页控制台

当前实现、上线配置和验收范围见 [远程连接运行手册](remote-access.md)。下面保留最初的选型草案，实际版本使用 FreeRDP Web、noVNC 和 sshterm。

2026-12-15 · 设计稿，基于仓库代码检查与上游接口说明。实际首帧、延迟和兼容性待测试机验收。

## 用户看到什么

在实例页保留“远程桌面 / SSH”，旁边提供一个“网页控制台”入口。后者直接打开该 VM 的虚拟显示器，适用于系统启动、安装、网络失联和 Guest 离线。默认使用基本控制台，避免自动发起来宾桌面登录。进入 Windows 登录界面后仍按系统原有方式认证。

| 场景 | 交互约定 |
| --- | --- |
| 进入 | 用户点击时打开新窗口，立即显示实例名、所在节点和连接阶段：校验权限 → 连接节点 → 等待画面。收到首帧再显示在线。 |
| 多人同时打开 | Hyper-V 基本会话可能接管已有控制台。按 VM GUID 维护独占操作权，第二个窗口提示已有会话，默认取消接管；断线重连也需复核。宿主本地直连会话另行核实。 |
| 鼠标 | 默认等比适配；提供 1:1、全屏和拖动画布。缩放后按实际显示矩形换算坐标，测试四角、拖选和滚轮。 |
| 键盘 | 点击画面获取焦点，离开窗口释放所有按键。工具条提供 Ctrl+Alt+Del、Esc、Tab、Win、F1–F12 和组合键，输入弹窗独占键盘。 |
| 文字 | 按实际协商能力提供剪贴板；缺少共享剪贴板时可手动选择“模拟键入”，先预览内容，多行明确确认。中文输入、特殊字符和不同键盘布局分别验收。 |
| 手机上 | 横屏全屏、触控板/直接点按、双指滚动、长按右键、软键盘和可锁定的 Ctrl/Alt。 |
| 断线 | 区分网络中断、主机离线、权限变化、票据过期和无图形显示设备。网络故障有限次退避重连，每次重新签票，手动关闭立即停止。重连只恢复画面，丢弃旧按键。 |

## 两条数据路径

```text
MMUI → 主控（鉴权、实例绑定校验、发一次性会话）
  ├ Hyper-V：guacamole-common-js → WSS 网关 → guacd → 受控中继 → 宿主 VMConnect:2179 + VM GUID
  └ PVE：noVNC RFB → 同源 WSS 中继 → PVE vncwebsocket → 指定 VM 的显示器
```

前端复用上游显示和输入组件，统一操作栏、连接状态和错误文案。主控按当前用户对实例的控制权限、绑定和节点能力返回可用入口。保留旧轻舟路径。签票和重连均复核绑定，用户只提交实例 ID，服务端选择控制器、VM 和协议。

### Hyper-V：先打通 R620 测试 VM

1. [主控](../Backend/internal/httpapi/console_gateway.go) 已有 30 秒一次性票据。兑换后监听动态端口；[Java 兑换器](../Deploy/vnc-gateway/src/main/java/org/ovc/webrdp/tunnel/ConsoleSessionRedeemer.java) 只接受 2179，两个入口又固定传 2179。应传递可信中继的真实端口，[协议配置](../Deploy/vnc-gateway/src/main/java/org/ovc/webrdp/tunnel/RdpConnectionConfig.java) 显式选 `security=vmconnect` 和 `preconnection-blob=VM GUID`。最终由[节点](../Controller/internal/hostcontrol/console.go)连接本机 2179。确认容器与中继位于互通的私有网络，容器回环地址只指向容器自身。
2. 现有 Java 两条路径均传空账号密码。按宿主配置专用 VMConnect 连接身份，按 VM 授权，凭据仅在网关服务侧使用。验证宿主证书，替换全局忽略证书的设置。网关限制中继来源、目标和一次连接；公开页面、地址栏及日志均避开真实连接密钥。
3. 现有 `consoleRelayLifetime` 同时约束等待连接和已建立连接，后者会在 60 秒断开。分离建连超时与会话生命周期；关页、撤权、切换绑定、节点离线时及时清理。票据有效期只约束兑换。
4. [网关页面](../Deploy/vnc-gateway/src/main/webapp/app.js) 当前使用 HTTP 隧道。优先 WSS，回退 HTTP 时先申请新票。 [主控桥接](../Backend/internal/hostcontrol/console.go) 每次最多 32 KiB，逐块 Base64 请求并等待应答。建议使用独立、双向、带流量控制的二进制长连接；主控管理通道负责授权、开关会话和状态。以 50 ms 往返为例，逐块等待的单向理想上限约 0.625 MiB/s，实际需测量。只切换浏览器端 WSS 仍会受这一段限制。
5. [MMUI 适配器](../Frontend/portal/src/mmui/api/adapters/openqzAdapter.js) 当前对新版 Hyper-V 隐藏入口并拒绝打开。待节点能力和网关就绪后，管理员和客户两条入口统一走各自权限下的 `/instances/:id/vnc/session`，按能力显示。

### PVE：在 GMK 测试 VM 上验证

1. [会话目标](../Backend/internal/master/console_tunnel.go) 当前仅处理 Hyper-V。新增 PVE 分支，按绑定解析集群、节点和 VMID，并在建连前复核实际所属节点、VM 身份及 `VM.Console` 权限。
2. 控制器调用 `POST /nodes/{node}/qemu/{vmid}/vncproxy`，请求 `websocket=1`，立即用同一认证身份、返回的端口和票据连接 `vncwebsocket`。核对目标 PVE 版本的 RFB 认证字段，优先使用返回的临时 `password`。PVE 管理凭据及管理 Cookie 保留在服务侧。
3. [现有 noVNC 页面](../Frontend/portal/public/openqz-vnc.html) 使用旧 `6080/websockify` 路径。新路径通过站点同源 WSS 传递 RFB，按需提供本会话的临时 RFB 认证信息，客户端通过 noVNC `RFB` 直连代理。PVE 的 VNC 流无需再转一层 Guacamole。

## 首轮验收

仅用专用测试机；1454、2057 暂停。以下为建议门槛，记录浏览器、网络 RTT、样本数和 P95。

- 网络 RTT ≤ 50 ms，每种平台至少 20 次建连。首帧 P95 ≤ 3 秒，按键到屏幕回显 P95 ≤ 150 ms。在静态和滚动画面下分别测量。分段记录签票、节点握手、首帧耗时。
- 连续操作 30 分钟，跨过 60 秒；切后台、全屏、缩放、短时断网、手动关闭后检查连接释放。另测 4 路并发时 MMUI 查询和 Guest 心跳。
- 独立测试 VM 验证启动画面、来宾网络断开、Guest 离线、登录界面和 Linux 文本控制台。确认无自动开关机、无来宾 RDP 登录、无新增公网端口。
- 试验不同租户、只读用户、过期/复用票据、实例重新绑定。确认拒绝错机连接，旧会话回收。分别记录 Chrome、Edge、移动端的键盘、光标、剪贴板和中文输入结果。

上游依据：[Apache Guacamole VMConnect](https://guacamole.apache.org/doc/gug/configuring-guacamole.html) · [键鼠触控 API](https://guacamole.apache.org/doc/gug/guacamole-common-js.html) · [Microsoft VMConnect](https://learn.microsoft.com/en-us/windows-server/virtualization/hyper-v/virtual-machine-connection) · [按 VM 授权](https://learn.microsoft.com/en-us/powershell/module/hyper-v/grant-vmconnectaccess) · [noVNC API](https://novnc.com/noVNC/docs/API.html) · [Proxmox QEMU 接口源码](https://github.com/proxmox/qemu-server/blob/master/src/PVE/API2/Qemu.pm)。
