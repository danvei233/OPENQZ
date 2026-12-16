# OpenQZ 宿主机控制器

`./controller` 在当前 Windows 工作区对应现有的 `Controller/`。这是安装到宿主机上的被控端；OpenQZ `Backend/` 继续承担主控。管理入口规划为 **添加宿主机** 和 **添加钦州宿主机（Legacy）**。

- [功能清单和验收标准](docs/FEATURES.md)：各模块要实现的操作、失败行为和验收场景。
- [架构和协议设计](docs/DESIGN.md)：配对、系统服务、反向连接、任务、设置、资源分配、目录缓存和控制台转发。
- [插件契约和开发顺序](docs/PLUGINS.md)：九类业务能力、基础 GuestService、数据与权限约定。
- [GuestAgent 与 GuestService](docs/GUEST_AGENT.md)：Hyper-V / PVE 原生通道、来宾执行、连接池和实机验收。
- [PVE 控制器与 GMK 验收](docs/PVE.md)：配置、QCOW2 模板、Guest 和控制台。
- [Hyper‑V 提供者](docs/HYPERV.md)：已有虚拟机管理、静态 IP、iKuai 与原生救援的配置、接口及验收记录。
- [参考源码与改动](docs/PROVENANCE.md)：OPENICE 复制范围，以及 pingbot、钦州的参考点。

当前包含独立 Go 模块、OPENICE 插件运行时及能力目录。`status` 检查本地发现，`-home <目录> -guest-config <配置> run` 同时启动内置 GuestService 和已批准的宿主插件。插件通过 `app.GuestService()` 调用来宾状态、执行、终端、文件和维护函数。独立的 `guest-service` 命令用于观察来宾连接。`hyperv` 提供本机管理、探针、存储池自动放置及资源记录驱动的创建和删除。`managed` 支持六位码配对、主动 WSS 和 Windows 服务，主控提供宿主机控制台、规格编辑、开通与删除界面。Windows 首次设置界面和反向控制台继续按设计接入。

```powershell
Set-Location .\Controller
go test ./...
go build -o .\bin\openqz-controller.exe ./cmd/openqz-controller
.\bin\openqz-controller.exe -home .\.runtime status
```

`status` 初始化独立运行目录、扫描插件包、输出内建契约和插件目录后退出。它只检查及登记插件包，默认目录为空时显示运行时本身；即使目录里已有插件包也无需启动插件进程。调试时始终传入控制器专用 `-home`。
