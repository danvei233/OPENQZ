# OpenQZ 用户台

用户台使用从 `D:\mui3\MMUI-project` 复制的原版应用源码和静态资源。`src/mmui-login` 是登录页，`src/mmui` 是登录后的云主机控制台。两者保留 Ant Design Vue，由 `src/App.vue` 管理 OpenQZ 登录会话和实例切换。

`src/mmui/api/adapters/openqzAdapter.js` 将 OpenQZ 的数据和操作接到原版 MMUI 页面，包括系统、网络、远程、快照、备份、端口映射、安全策略、建站和监控。节点能力决定可用操作：例如历史监控由 Hyper-V 提供，建站需要节点支持域名转发。系统和面板密码在点击查看或复制时读取。

在 PowerShell 中运行：

```powershell
Set-Location -LiteralPath 'D:\项目\OpenQZ\Frontend\portal'
npm ci
npm run dev
```

打开 `http://127.0.0.1:5188/`。这个端口专用于 OpenQZ 用户台；如果已被占用，Vite 会报错。登录和实例操作通过 Vite 将 `/api` 转发到 `http://127.0.0.1:8080`。若 Go API 使用其他本机端口，请在启动 Vite 前设置 `OPENQZ_DEV_API`。

`npm test` 运行用户台测试，`npm run build` 将部署文件输出到 `dist`。部署后由站点将 `/api` 反向代理到 OpenQZ Go 服务。

后台的实例标签使用同一套 MMUI 组件，入口为 `dist/admin-instance.html`。同源部署时，将它和该入口引用的 `/assets`、`/images`、`/openqz-vnc.html`、`/vnc` 资源路由到用户台发布目录，且为入口响应设置 `Content-Security-Policy: frame-ancestors 'self'`。如果后台与用户台部署在不同来源，构建用户台时设置 `OPENQZ_ADMIN_ORIGIN` 为允许的后台来源（多个以逗号分隔），同时将这些来源加到用户台服务器的 `frame-ancestors` 响应头。后台设置 `VITE_OPENQZ_PORTAL_ORIGIN` 指向用户台来源。

本地开发默认允许 `127.0.0.1` 或 `localhost` 上后台的 `5173` 和 `15173` 端口。嵌入式控制台使用后台为当前实例签发的短期凭证，凭证从窗口消息取得，仅保存在当前标签内存。
