# OpenQZ 远程连接窗口

基于 `RemoteWebPlus-V8.zip` 的 Vue 源码。原包的演示说明见 [PROTOTYPE.md](PROTOTYPE.md)。在这里编译窗口，然后在 `../portal` 构建 MMUI：

```powershell
npm.cmd ci --ignore-scripts
npm.cmd test
npm.cmd run build
```

构建结果写入 `../portal/public/remote/windows/`。随 `remote.js`、`rdp`、`vnc`、`ssh` 一同发布。从 MMUI 中的测试实例打开控制台或网页连接进行验收，独立运行原型首页没有实例票据。

- `src/App.vue` 根据主控授权的目标显示连接、设置和工具。目标由主控确定，地址与端口不接受界面输入。
- `src/components/Session.vue` 统一处理 FreeRDP、Hyper-V 与 noVNC 画面、缩放、手势和键盘。切换会话时使用 Vue Teleport 展示实时画布。
- `src/lib/remote.ts` 把输入交给 SDL、noVNC 或 sshterm。`TerminalSession.vue` 和 `TerminalPane.vue` 为各 SSH 标签维护独立终端。
- `../portal/public/remote/remote.js` 负责授权、传输与重连。SSH 新标签串行换取票据，随后使用各自的 WebSocket。
- 三个入口共用 `public/manifest.webmanifest` 和图标，桌面图标启动 MMUI，连接票据仅用于当次打开的窗口。更新入口时保持 `viewport-fit=contain` 和 `interactive-widget=resizes-content`。
- 浏览器偏好按协议与设备名分别存储，首次读取兼容原有的协议级偏好。只保存显示、输入、剪贴板、音频和字体选项。

交互及部署说明见 [远程连接](../../docs/remote-access.md)。
