# R620 在线部署 GuestAgent

专用于节点 1396、控制器 1 的接管清单。安装机需 Python 3.10+、`requests`、`paramiko`。解压后执行，主控和宿主机密码在终端单独输入。包内包含本节点的 VM 清单和宿主公钥，仅供内部运维使用。

```powershell
python -m pip install requests paramiko
python r620.py --master https://idc.sermc.net --host <宿主地址> --port <SSH端口> --user <宿主账户> --ids 1414 1435
```

默认预检。指定 `--apply` 才安装；`--workers 2` 默认并发两台，最多三台。`--report result.json` 指定结果路径。仅在凭据或主机密钥问题解决后重跑相关编号。原本关机的实例等正常启动后按编号执行。

Windows 通过 PowerShell Direct 按 VM GUID 连接，使用主控中该实例的 Administrator 凭据，校验安装包后在 Program Files 安装 Supervisor 和 Agent。系统盘空间低于 256 MiB 时选择可用空间超过 1 GiB 的固定 NTFS 数据盘。Linux 通过宿主的 SSH 通道连接 NAT 地址 22 端口，核实虚拟网卡、已存主机密钥及 BIOS UUID，使用主控登记的 root 凭据，按需加载 hv_sock，在 /opt/openqz-guest 安装服务。首次注册由每台机器自行生成身份，主控确认在线才记为 enrolled。

| 结果 | 处理 |
|---|---|
| online / enrolled | 原已在线 / 本次安装并确认在线 |
| off / registered | 关机 / 原有注册状态，跳过 |
| ready | 预检通过 |
| existing / pending | 已有服务或目录 / 等待注册，先核对现场 |
| host_key_changed | SSH 主机密钥与宿主记录有差异，核实指纹 |
| BadAuthenticationType | SSH 服务端要求其他认证方式 |
| direct_invalid_credentials | 客机拒绝当前 Administrator 凭据，核对账号名和最新密码 |
| direct_timeout | PowerShell Direct 套接字超时（10060），核对客机 vmicvmsession 服务及事件日志 |
| failed:direct | 其他 PowerShell Direct 建连错误，需单独核对 |
| space / driver | 检查存储空间 / 虚拟机套接字驱动 |

脚本只安装新增服务，不执行虚拟机开关机、系统盘挂载、改密、重置网络或修改端口转发。已注册、已有目录的实例保留原状；安装中断后检查目标机服务状态和目录，再决定如何处理。工具仅核验安装结果和 Guest 在线状态，业务健康度由各业务自己的指标确认。
