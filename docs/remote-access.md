# 网页远程连接与排查

如果要操作已经启动的系统，Windows 选择远程桌面（RDP），Linux 选择 SSH。需要查看开机画面时选辅助控制台。先用主控中转验证连接，再按需配置节点直连。

## 连接失败时先查哪里

| 现象 | 建议检查 |
| --- | --- |
| 所有方式都无法打开 | 查看主控中的节点状态、账号权限、实例到期和锁定状态。反向代理需要支持 WebSocket。 |
| 能看到启动画面，无法登录系统 | 确认系统已经启动、远程服务正在监听、系统账号和密码正确。 |
| 中转正常，直连失败 | 核对节点域名、证书、入口端口和映射。切回中转后再做对照。 |
| 画面静止且带宽很低 | 先移动窗口。若画面仍无变化，对照最后收包时间、帧率和采样时钟。 |

## 会话诊断

Windows 网页远程的「会话设置 → 侧重 → 高带宽」使用 FreeRDP `/network:lan` 配置并保留默认压缩，保存后重连。默认「推荐」保留自动协商。高带宽选项调整客户端向服务端声明的网络类型，实际吞吐量取决于链路、服务端策略、编码和画面内容。

会话设置 → 显示调试信息。查看连接路径、RDP 服务端估算带宽、最近一秒实际 WebSocket 有效载荷收发速率、最后收包时间和采样时钟。静止桌面的实时速率可以接近零。对比带宽时保持同一分辨率、相同画面变化；在「工具」中切换节点直连与主控中转，每次重连都会重新授权。

RDP 引擎每秒检查接收队列、视频帧复制与发送进度。读取或复制停滞 12 秒、发送堆积且 15 秒无进展，或多次间隔操作发出后持续 18 秒无回包，触发会话恢复。页面隐藏期间暂停判断。直连收发异常时尝试中转，90 秒内连续恢复两次仍然异常则提示手动处理。恢复过程中只延续授权，不重放输入。

更新 FreeRDP Web 发行包时，同时保留 `rdp/` 和 `rdp/jspi/` 下 `sdl-freerdp.js` 的 SOCKFS 入队与实际读取字节统计、WebCodecs 帧复制跟踪、解码器与输入适配，并同步更新 `rdp/index.html` 的脚本版本。

## 路由与部署

MMUI → 远程登录，或管理员节点虚拟机列表 → 控制台 / 网页连接。每次点击打开独立窗口。控制台自动连接，显示当前虚拟机屏幕，包括启动过程、系统锁屏及登录提示。需要直接登录 Windows 桌面时选择 Web RDP。

|入口|路由|登录凭据|
|--|--|--|
|PVE 控制台|noVNC → 节点本地 `pvesh … vncproxy --websocket 1 --generate-password 1`|代理的临时 RFB 密码由节点提供|
|Hyper-V 控制台|FreeRDP → 节点会话桥 → 本机 VMMS 2179|由被控服务在本机完成 SSPI 认证，无需用户提供宿主账号|
|Windows 网页连接|FreeRDP → GuestService → 来宾 3389|有实例系统密码读取权限且已保存密码时自动以 Administrator 登录；缺少密码或凭据被拒时手动输入|
|Linux 网页连接|sshterm → GuestService → 来宾 22|来宾 SSH 账号，首次确认主机密钥|

系统登录需要在线的 Guest 和已开启的系统服务。控制器为在线 Guest 预热空闲加密通道，实际连接时再打开来宾端口。MMUI 的 Windows 或 Hyper-V 远程入口空闲时预取当前浏览器对应的 WASM，节流模式和 2G 网络跳过。打开窗口时并行准备客户端和网络通道。Web RDP 会话切换页的“工具”选项中发送文件或拖入文件会将文件放入远程剪贴板，在目标目录粘贴；接收时在远端复制，使用浏览器的保存提示。音频使用会话设置中的声音开关。Hyper-V 基础控制台的文字发送使用英文键盘逐键输入。

Hyper-V 控制台、PVE 控制台和 Web RDP 共用同一套 Windows App 操作。点顶部 Windows 标志查看实时预览、切换触控方式或打开工具。按住标志可左右移动控制栏；放大镜切换两倍显示，双指捏合可连续缩放。键盘图标呼出输入法和快捷栏，点 123 使用功能键、数字键和导航键。

- 悬浮鼠标：单指移动指针，轻点左键，长按或双指轻点右键，双指平行滑动滚动。单指或双指双击、第二次按住移动分别拖动左键或右键。
- 直接触控：轻点当前位置，长按右键，单指滑动滚动，双指平移。双击并按住第二次触点即可拖动或框选。放大或打开键盘时拖动四向按钮可移动视野。
- 电脑顶栏：连接后默认展示约 2.6 秒，再向上收起。鼠标移到顶部白条即可展开；在 Windows 标志上停留约 0.75 秒，下方会出现圆形图钉，点击可固定或取消固定。点 Windows 标志，在调试信息旁点击「工具栏：自动隐藏 / 已固定」也能切换，和「编辑 → 输入 → 自动隐藏顶部工具栏」同步。偏好按当前浏览器、设备和协议保存。
- 触屏顶栏：上滑任一按钮收起，轻点横线或下滑展开。手机在连接页轻触可进入全屏，切回应用时若全屏丢失，可通过短暂显示的全屏键恢复。
- 电脑 Web RDP 上传：点顶部键盘图标，在底栏点「上传文件」，或直接拖入文件。提示就绪后，在远程目标文件夹按 Ctrl + V 或右键粘贴，传输完成前保持会话打开。
- 连接诊断：在会话切换页开启「显示调试信息」，可查看实际握手路径、主控中转状态、缩放、帧率、图形编码和解码方式。硬件加速状态取自解码器的运行统计。
- Web RDP 与 Hyper-V 默认开启「编辑 → 图形解码 → 优先硬件解码」。自动模式优先协商适合硬解的视频流，保留传统图形兼容性。浏览器的支持列表只表示可请求的格式，实际加速看运行统计。ClearCodec、Progressive 等位图由 FreeRDP 软件处理。关闭开关恢复浏览器默认策略。
- SSH：顶部加号为当前实例新增独立终端。双指捏合、Ctrl 加滚轮或标签菜单可调整字号（8–26 px），所有标签共享。键盘辅助栏可展开 Ctrl、Alt、方向键和导航键。首次连接核对主机密钥，再按提示登录。

## 信任与隔离

主控通过 `POST /api/v1/{portal|admin}/instances/:id/remote/{console|desktop}` 核对归属、状态和权限。普通用户受过期和网络停用限制。节点清单入口 `POST /api/v1/admin/managed-hosts/:host/machines/:machine/remote/:kind` 仅允许有 `nodes.write` 和 `instances.write` 的完整管理员。委托的 MMUI 令牌仅适用指定实例。

启动票据仅在地址 fragment 短暂传递，窗口立即清除，60 秒内通过 `/api/v1/remote/prepare` 一次兑换。WebSocket 使用 `binary` 和一次性子协议凭证，三分钟内由同一个节点原子认领。节点从本地登记表读取原生标识、名称、状态和系统类型，Guest 另验 ProviderRef。Hyper-V 经 WMI 验证目标 GUID、名称和运行状态，再按登记的 GUID 创建预连接 PDU，本机校验 VMMS 证书并完成绑定。浏览器使用本次会话的证书指纹。主控中转通过独立的、临时授权的节点反向 WebSocket `/api/v1/controller/remote`，与管理通道分开。反代需保留 Host、Origin、Upgrade、Connection 和 Sec-WebSocket-Protocol。

单次连接最长两小时。断线或后台超过 70 秒后回到前台，原窗口用一次性恢复票据重新请求 `/api/v1/remote/prepare`，请求头 `X-Remote-Resume: 1`。恢复票据每次成功兑换后轮换，有效期三小时，每次核对原登录会话、权限和目标。窗口被系统回收、登录过期或主控重启丢失票据后，从原实例重新打开。

## 直连和自动签发

默认 TCP 8108。节点绑定成功后主控定期拉取节点生成的 CSR；私钥保存在节点自己的配对状态目录。主控校验申请签名、CN 和唯一 SAN，通过 go-acme/lego 5.10.3 的 `run --csr … --dns …` 签发并把证书链发回原节点。证书剩余 30 天内尝试更新。节点校验公钥、域名、证书链后启动 HTTPS；直连建立前 2.8 秒握手超时则回退主控。已经成功认领的会话断开后需重新授权。

在主控「基础设施 → HTTPS 证书」查看分发状态，也可以从「节点 → 宿主机 → 证书」进入对应节点。超级管理员在「签发设置」填写联系邮箱、DNS 服务商和凭据，已配置的凭据留空保留。具备节点写权限的管理员可配置每台宿主机的独立域名和 8000–8111 端口，并通过「立即分发」触发检查。请先完成 DNS 解析及 iKuai 同端口 TCP 转发。暂停后新连接使用主控中转，恢复后自动检查。签发失败时一小时后重试，也可修正配置后手动触发。

主控环境 `OPENQZ_REMOTE_CONFIG=/opt/openqz-master/remote-acme.json`，文件权限 0600，按分钟重新读取。`command` 为 lego 可执行文件的绝对路径；也可指向由管理员维护、接受相同参数的包装程序。`dns` 是 lego DNS 服务商名称，`environment` 配置其要求的环境变量，适用 DNS-01。使用自定义 DNS 命令时可用 `dns: "exec"`，在 `environment` 中设置 `EXEC_PATH`。证书账号与验证资料只放在主控。

```json
{
  "command": "/opt/openqz-master/bin/lego-5.10.3",
  "directory": "/opt/openqz-master/acme-remote",
  "email": "",
  "dns": "",
  "environment": {},
  "hosts": {
    "1": {"domain":"hv.example.com","port":8108},
    "2": {"domain":"pve.example.com","port":8108}
  }
}
```

上面是待填写的部署模板。域名应解析至对应节点出口；独立配置 iKuai 入站 TCP 到相应宿主机。例如公网 TCP 8108 转发至被控内网地址的 TCP 8108。

## 前端来源

更新 FreeRDP kit 时，在 `rdp/sdl-freerdp.js` 和 `rdp/jspi/sdl-freerdp.js` 的 AV1、H.264/HEVC 两处解码器创建点保留 `new (Module.oqzVideoDecoder||VideoDecoder)(...)`，以接入 `app.js` 的会话级解码策略与首帧回退。

`Frontend/portal/public/remote` 随 Vite 复制，无需在浏览器下载构建工具。`rdp` 采用 congzhangzh/freerdp-web 官方 kit `web-20261213.3-1e569726383a`，页面源码提交 `1b8db96928cf`，JSPI 和 Asyncify 版本均保留。`ssh` 采用 c2FmZQ/sshterm 的 `sshterm-docroot-v0.15.0`。`vnc` 直接加载已有 `/vnc/rfb.js`。Vue 界面、触控、键盘和终端组件来自 WindowsApp-Vue-Shadcn，按 `Frontend/remote-ui/README.md` 预编译到 `remote/windows`。各自许可证随包分发。更新时保留 rdp/index.html、rdp/app.js、ssh/index.html、ssh/ssh.mjs 中的窗口适配。静态服务对 `/remote/` 发送 COOP/COEP，`.mjs` 用 `text/javascript`，`.wasm` 用 `application/wasm`，建议反代专门为 WASM 开启 gzip。
