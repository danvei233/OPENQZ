# 参考源码与改动

OPENICE 本地副本 `D:\项目\golang\OPENICE`，基线 Git 提交 `b68dbcb8d994acf3961a868ad650e9e1b8052911`。按用户指定，从该工作区复制了这些源码：

- `internal/bootstrap`、`internal/bundle`、`internal/domain/plugin`、`internal/media`、`internal/pluginprocess`、`internal/protosig`、`internal/runtime`、`internal/sandbox` 和 `internal/storage/store.go`：运行时组装、归档校验、依赖与能力发现、进程沙箱、日志、插件状态。
- `internal/controller`：本机浏览器启动和 Wails 桌面壳，以及本机 URL 校验测试。
- `Interface/embed.go`、`Interface/plugin.json`、`sdk`、`pluginmodel` 及 Go 模块依赖：插件基础清单、进程协议和展示模型。

新的 Go 模块为 `openqz/controller`。有意保留复制代码中的 OPENICE 进程协议标记以便追踪传输来源；Windows 桌面壳改了 OpenQZ 品牌。OpenQZ 新增业务发现清单、Go 类型、命令入口和设计。旧的 OPENICE HTTP 服务、认证路由、实际机器配置、密钥、数据库、示例插件二进制和 Git 元数据均未复制。复制来源的根目录没有仓库级的许可证文件；对外分发前核对源码归属和授权。Go 第三方依赖通过独立的 `go.mod` / `go.sum` 追踪。

参考 `D:\项目\golang\xiaohei\pingbot` 的 `internal/service/service.go`、`internal/client/client.go` 和 `internal/collector/collector.go`：被控主动出站、认证后通过 WebSocket 心跳、重连和采样。现有 pingbot 用注册令牌，第一个绑定阶段使用本文档定义的 OpenQZ 六位码流程。

参考 `参考复刻/控制器1/qzkvm/routers/router.go` 的基本功能覆盖：开关机、创建/重装、改密、ISO、快照、备份、监控等。新运行时与协议为独立方案，Legacy 的现有适配留在 `Backend/internal/qz`。
