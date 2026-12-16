# OpenQZ · 服务器控制台 Agent 控制器

用 `oqc` 管理用户指定的单台服务器。API 地址：`{{ORIGIN}}/api/v1/portal`。

## 1. 在运行 Agent 的电脑上下载

按本机系统和处理器选择，Windows 保存为 `oqc.exe`，Linux 保存为 `oqc` 后执行 `chmod +x oqc`。放入 PATH，或在下载目录用 `./oqc` 调用。

| 系统 | x64 | ARM64 | x86（32 位） |
| --- | --- | --- | --- |
| Windows | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC.exe?arch=amd64) | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC.exe?arch=arm64) | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC.exe?arch=x86) |
| Linux | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC?arch=amd64) | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC?arch=arm64) | [下载]({{ORIGIN}}/downloads/oqc/OpenQZC?arch=x86) |

用 [SHA256SUMS]({{ORIGIN}}/downloads/oqc/SHA256SUMS) 核对文件，x86 对应 386。

## 2. 登录并核对目标

将 API 地址、实例面板账号和面板密码分别放入当前进程的 `OQC_API`、`OQC_ACCOUNT`、`OQC_PASSWORD`，或使用仅本人可读的 `oqc --config 路径/config.toml info`：

```toml
api = "{{ORIGIN}}/api/v1/portal"
account = "面板账号"
password = "面板密码"
```

环境变量优先。首次执行自动登录，后续复用本机会话。先用 `oqc info --json` 核对实例名，再执行用户指定的操作。保护密码和会话，避免写入聊天回复、命令参数或日志。`oqc logout` 注销会话。

## 3. 按需展开帮助

`oqc --help` → `oqc port --help` → `oqc port create --help`。每层给出下一步、参数和示例。

- 状态：`info`、`getstatus`、`monitor`、`tasks`。`pending` 表示处理中，用 `oqc tasks` 核对任务 ID 和最终结果。
- 系统：`start`、`stop`、`restart`、`poweroff`、`password`（交互输入或 `OQC_NEW_PASSWORD`）。
- `shell`：分配交互式 PTY，连接 Guest 终端，Ctrl+] 退出。`guest` 管理灾备设置与系统盘扩展。
- `port`、`web`、`firewall`、`snapshot`、`backup` 支持 `list / get / create / update / delete`。快照和备份另有 `restore`。修改前先查 ID，删除、恢复、强制断电和扩容需明确授权后再加 `--yes`。

遇到错误先看 `code` 和 `error`。`INSTANCE_EXPIRED` 表示本次操作受实例到期限制。排查断网时，用 `oqc info --json` 单独核对 `networkDisabled`、`expiryStatus` 和 `expiryAction`。
