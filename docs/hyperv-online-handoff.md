# 轻舟 → OpenQZ：Hyper‑V 原机在线接管手册

适用于虚拟机留在原宿主机、更换管理控制器的场景。保留现有 VM、系统盘、数据盘、IP、MAC、端口、业务归属和到期时间。原先关机的机器保持关机。**接管实例和安装 Guest 分两次验收**：Guest 暂时离线的机器也能先核实宿主侧绑定。

## 从哪里继续

| 场景 | 下一步 |
| --- | --- |
| R620 已绑定的单台 Windows，后续补装 Guest | 直接看第 4 节。先查暂停名单，再按主控实例 ID 预检。 |
| 新增另一台 Windows Hyper‑V 宿主机 | 从第 1 节开始。重新建立该节点的绑定清单、安装包和回滚点。 |
| 制作后续新开机的模板 | 使用[模板工具说明](../Controller/tools/guest-images/README.md)，操作模板副本，和运行中的 VM 分开。 |

**暂停名单（2026-12-15）**：1454 `tianxing`、2057 `2740501753-1` 暂停连接、预检、改密和安装。现有 R620 包的清单里仍有这两台，运行时只显式选择本批批准的 ID。1429、1437 等待合适的 SSH 认证方式。

## 1. 建立基线

1. 记录批次号、主控节点 ID、新控制器 Host ID、宿主机名和核验过的 SSH 公钥。划出本次实例白名单；对照轻舟、主控、Hyper‑V 和新控制器，排除模板、授权范围外的机器和正在执行任务的实例。
2. 暂停本批实例的开通、删除、重装、迁移、改网、到期处置和规则变更；让现有转发继续工作。核实业务探针、现有连接、VM 电源和运行时长，作为验收对照。记录旧控制器、新控制器分别承载的代理、灾备和转发依赖。
3. 使用数据库原生一致性备份，分别保存主控库、轻舟 `qzsystem.db`、新控制器资源账本。SQLite 备份逐个执行 `PRAGMA quick_check`，以 `ok` 为通过。另存新控制器程序、`hyperv.json`、iKuai 实际规则导出和文件哈希。记录恢复路径，限制备份访问权限。
4. 主控已有实例时按节点增量核对。`Backend/internal/store/legacy_import.go` 是空库初次导入路径；已运行的主控保留现有客户、实例及规则 ID。轻舟原库和服务保留。

## 2. 逐台比对并生成接管计划

| 对象 | 必须匹配的字段 | 异常处理 |
| --- | --- | --- |
| VM | 主控 ID、控制器实例 ID、宿主 ID、名称、Hyper‑V VM GUID、电源状态 | 同名、GUID 变化、已有绑定冲突时隔离复核。已有绑定沿用原 ID。 |
| 网卡 | 交换机、用途、MAC、IP、地址池、网关和 VLAN | 校验唯一归属；缺少来宾上报时结合宿主记录核实。保留所有网卡。 |
| 磁盘、快照 | VM 代数、启动配置、控制器/编号/槽位、盘用途；快照所属 VM 和原生 ID | 按实际启动盘识别，第二代 VM 单独核对 SCSI。保留原路径和快照链。 |
| 端口 | 轻舟记录、主控规则和 iKuai 实况逐条比对：路由器、线路、外网地址、协议、外端口、目标 IP/端口、启用状态、来源限制、规则 ID | 唯一匹配才接管；冲突和他人占用先保留。记录池外历史端口，禁止当作新分配。 |
| 防火墙 | VM/网卡、方向、协议、来源、端口、优先级、动作与宿主 ACL | 未匹配项记为 `unverified`，单列复核，保留现场策略。 |

同一路由器和公网入口的分配由一个写入方负责。分配前合并路由器实况、两端占用和待提交预留，处理 `tcp+udp` 与单协议交叉冲突；有并发写入时重新对账。正常映射继续走 iKuai 直达来宾。灾备按配置配对预留，检查两段等长和宿主端口可用性，接管期间保持原转发路径。

## 3. 先核验控制器，再切主控

1. 生成差异清单：新增绑定、已绑定、跳过、冲突、预期写入数。用主控资源 ID 分配接口生成新增设备 ID。保留原有 `hyperv.json` 条目。将 VM 设备、地址声明、映射与快照引用登记到新控制器；复用 iKuai 原规则 ID。
2. 写入前复核配置哈希、任务锁和规则变化。R620 当时短暂停过**新控制器服务**以切换账本和配置。其他节点先确认该服务是否承载在线转发或终端；存在依赖时先安排连续服务路径或推迟切换。对账本使用事务，核对写入数并验证服务恢复。
3. 在新控制器查询 `list`、`nat.ports`、`nat.inventory`（或逐台 `nat.list`），逐条核实 GUID、MAC、IP 归属、内外端口和 `normal` 状态。检查池外例外及其他节点的保留项。出现差异先停在此处。
4. 切换前重新读取主控。按节点、旧绑定、GUID、名称、网络配置、任务状态检查并发变化；事务内逐台更新 `controller_host_id`、`controller_instance_id`、`controller_vm_id`、`controller_binding_key`，保留 `_qz_hyperv_origin` 供轻舟兼容路径校验。每条预期恰好命中一行，任何偏差回滚。
5. 从 MMUI 和业务侧交叉验收：实例归属、原 IP、端口、业务健康、开机时长和旧连接。确认同一资源只有一个控制器负责写入，再恢复本批管理操作。

## 4. 已接管的 Windows 在线补装

使用[在线安装包](../Deploy/tools/R620-GuestOnline-amd64.zip)，解压后在包目录执行。该包固定绑定 R620 节点 `1396`、控制器 `1`、宿主公钥和实例清单。只选一台先预检；命令里的占位符需替换。账号密码按提示输入。

```powershell
python -m pip install requests paramiko
$batchArgs = @('--master','https://<主控域名>','--host','<R620地址>','--port','<SSH端口>','--user','<宿主账户>','--ids','<主控实例ID>','--workers','1')
python .\r620.py @batchArgs --report .\preflight.json
```

预检会尝试实际登录。先核对宿主上 `C:\ProgramData\OpenQZControllerR620` 内 `Install-GuestDirect.ps1` 与 `windows-online-<包哈希前12位>.zip` 已就位且哈希符合本批包。Windows 通过宿主 PowerShell Direct 和 VM GUID 建立会话，使用主控记录的来宾 `Administrator` 凭据。检查 `hvsocket.sys`、64 位系统和剩余空间。`ready` 才进入安装：

```powershell
python .\r620.py @batchArgs --apply --report .\install.json
```

默认安装在 `Program Files\OpenQZGuest`；系统盘空闲小于 256 MiB 时会选择空闲大于 1 GiB 的固定 NTFS 数据盘。先确认该选择符合业务要求。服务启动后每 2 秒检查一次，共 15 次。首台验证业务正常后再扩大批次，通常并发 2 台，上限 3 台。

| 返回值 | 下一步 |
| --- | --- |
| `online` / `enrolled` | 原已在线 / 本次上线。再确认心跳持续更新、系统类型和业务探针。 |
| `off` / `registered` / `existing` / `pending` | 保持电源状态；查已注册身份、现有目录、服务和注册日志，避免重复安装。 |
| `direct_timeout` / `direct_invalid_credentials` | 前者核对 PowerShell Direct 通道和 `vmicvmsession`；后者核对账户名称与凭据。保留原密码。 |
| `failed:package` / `script_mismatch` | 核对宿主预置包和脚本版本。其余结果查[工具说明](../Controller/tools/guest-online/README.md)。 |
| `binding_mismatch` / `master_mismatch` / `nic_mismatch` | 返回第 2 节重新核对该实例。 |

Linux 使用宿主 SSH 通道，检查宿主公钥、来宾主机密钥、NAT 归属和 BIOS UUID，安装到 `/opt/openqz-guest`。工具的登录步骤依赖现有 SSH 认证方式。改密单独处理，保留其他实例凭据与认证策略。

**另一台宿主机**：按新节点生成 `mid/cid/guid/name/mac/ip` 绑定清单、宿主公钥、该节点注册配置及二进制。先适配 [r620.py](../Controller/tools/guest-online/r620.py)、[rollout.py](../Controller/tools/guest-online/rollout.py)、[Windows 脚本](../Controller/tools/guest-online/Install-GuestDirect.ps1) 和[打包入口](../Controller/tools/guest-online/package.py) 中的节点 ID、宿主路径、交换机、宿主 NAT 地址及实例范围。R620 现场迁移脚本还固定了机器数、第一代 IDE 槽位、ACL、快照及旧账本状态，仅供复盘。

## 5. 停止条件和恢复

- 接管前后出现错绑、端口冲突、原连接中断或业务指标恶化，暂停该批次，保存差异和时间。首先恢复原业务路径。
- 主控切换前：撤回本批新账本与配置变更；若无并发变更可按同一批次恢复新控制器程序、配置和账本。复核原控制器及路由器规则。
- 主控切换后：冻结本批写入，核对切换后的增量，再用前镜像逐行恢复本批绑定和规则状态，恢复原管理路径。保留其他实例及后续业务写入。复查 VM 电源、映射和客户连接。
- 仅 Guest 安装失败：停止该台重试，保留注册记录，检查新增服务和安装日志。业务异常时仅隔离此次新增的服务。VM、电源和原磁盘保持原状。

## R620 基线（2026-12-15，历史记录）

- 接管清单 26 台，1409 沿用控制器实例 ID `1`。按[逐台报告](../Deploy/tools/R620-GuestOnline-20261215.csv)核对，运行 19 台，其中 Guest 在线 15 台；关机 7 台。
- 137 条网络记录：120 条端口映射，17 条防火墙。转发与 vsock 池均为 `20000–45000`。池外历史映射：1425 的 `10008、10009` 和 1435 的 `10010、10011`。
- 7 条防火墙匹配宿主 ACL。其余 10 条待核：1410 的 9 条、1448 的 1 条；其中 3 条原已标为待核。单独跟进，避免按数据库行数推断实际生效数。
- 批次 `20261215204625`。按当时脚本，主控备份目录 `/www/openqz/releases/r620-handoff-20261215204625/`，宿主目录 `C:\ProgramData\OpenQZControllerR620\handoff-20261215204625`。恢复前重新确认文件、时间、哈希与库完整性。
