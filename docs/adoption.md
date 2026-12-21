# 轻舟实例逐台切换到新控制器

使用发行附件 `OpenQZ-Adoption.zip`。虚拟机留在原宿主机，原盘、业务 ID、客户和到期时间继续沿用。先在 OpenQZ 管理台核对 Legacy 实例。新装主控若还缺少轻舟业务数据，先使用独立的 `OpenQZ-Legacy-linux-amd64.tar.gz`，按 `docs/legacy-import.md` 完成主控数据导入。

接管分两步：运维人员或受托 AI 在新控制器登记已有 VM，再用 `adopt.py` 切换这一台的主控管理入口。默认只读，写入需要本次预检的 SHA‑256。每次处理一台。脚本只调用主控的实例列表、宿主机 `get` 查询和逐实例绑定接口。网络与快照账本、Guest 服务安装分别安排，保留旧服务直到所有依赖验收。

> **先预检，再切换。** 预检不会修改绑定。确认时需要本次报告的摘要；只有重新查询结果为 `verified`，才表示已读到目标绑定。切换完成后还要验证公网连接和客户权限。

## 准备与回退点

1. 校验压缩包哈希，解压到受限目录。准备 Python 3.10+，脚本只用标准库。在目标宿主机安装并配对新控制器，核实主控 HTTPS 地址、宿主机名、平台和宿主机 ID。保持轻舟控制器及现有转发运行。按实例操作，保留原节点的路由设置。
2. 选一台测试实例，记录原管理入口、客户、到期、实例和节点 ID、电源状态、开机时长、磁盘、交换机、IP/MAC、端口、快照及外部探针结果。等待任务完成，暂停本台的开通、重装、删除、迁移、改网、改密和到期处置，安排单人写入窗口。
3. 对主控数据库、轻舟库、宿主机配置和控制器账本做一致性备份，导出路由器规则并记录哈希。SQLite 使用备份 API 和 `PRAGMA quick_check`。另存主控 `openqz_instances` 对应行中的 `id`、`node_id`、`name`、`controller_host_id`、`controller_instance_id`、`controller_vm_id`、`controller_binding_key` 原值，保留空值与 NULL 的差异。先在隔离环境验证恢复路径。

## 登记原机

`masterId` 是 OpenQZ 主控实例 ID，`nodeId` 是该实例原节点 ID，`hostId` 是新控制器配对后的宿主机 ID，`instanceId` 是该控制器里的实例 ID。已有登记沿用原 ID。新增登记通过主控分配资源 ID，按设备逐个使用。以下 PowerShell 示例使用短期管理员令牌，`resource-ids` 会消耗编号，先按需要确定 `count`（1 至 16）。已有编号时跳过此步。

```powershell
$master = 'https://admin.example.org'
$headers = @{Authorization = 'Bearer ' + $env:OPENQZ_ADMIN_TOKEN}
Invoke-RestMethod -Headers $headers -Uri "$master/api/v1/admin/managed-hosts" |
    Select-Object id,name,platform,online
Invoke-RestMethod -Method Post -Headers $headers -ContentType application/json `
    -Uri "$master/api/v1/admin/managed-hosts/7/resource-ids" -Body '{"count":3}'
```

**Hyper‑V**：在宿主机用管理员 PowerShell 运行包里的采集脚本。使用从原记录独立核对的 GUID，结果仅含指定 VM 的硬件、电源和快照信息。

```powershell
.\Export-HyperV.ps1 -VMId 2fc91a12-2c45-47ad-8260-f76b4d3df34f -OutputFile .\before-2101.json
```

核对控制器安装目录 `state\hyperv.json` 中的 `hostId`。在副本的 `instances` 数组追加一条记录，保留既有条目。示例使用一块系统盘和一块 NAT 网卡，实机按启动顺序核对系统盘，补齐每个数据盘和网卡。`role` 可选 `system/data` 或 `nat/public/vpc`，`natPool` 仅填 NAT 网卡。检查每个盘槽位、MAC 和设备 ID 的唯一性。

```json
{
  "id": 3201, "vmId": "2fc91a12-2c45-47ad-8260-f76b4d3df34f", "guestOs": "linux",
  "disks": [{"id":3202,"role":"system","controller":"SCSI","number":0,"location":0}],
  "nics": [{"id":3203,"mac":"00155D000001","switch":"nat","role":"nat","natPool":"192.0.2.0/24"}]
}
```

**PVE**：用 `qm config 9001`、`qm status 9001`、`qm listsnapshot 9001` 核对原机。`guid` 取 `smbios1` 中的 UUID，`vmid` 取 PVE 本地编号，`cid` 取 `args` 中 `-device vhost-vsock-pci,guest-cid=...` 的唯一编号。若原机缺少相关设备，先另行安排维护窗口。向 `/var/lib/openqz-pve/pve.json` 副本的 `machines` 数组追加，例如：

```json
{"id":3201,"vmid":9001,"uuid":"2fc91a12-2c45-47ad-8260-f76b4d3df34f","cid":9001,"os":"linux","system":"scsi0"}
```

对比配置差异和原文件哈希。在新控制器的转发、终端和其他任务均可中断的窗口，停新服务，替换核准的配置，保留原 ACL，再启动服务（Windows `openqz-host-controller`，PVE `openqz-pve.service`）。在管理台宿主机控制台找到原 VM，核对名称、状态、盘和网卡。服务启动异常时恢复原配置与同批次账本，先处理日志中的冲突。

## 核对资源

- 同时检查轻舟、主控、路由器实况和新控制器。逐条核对 IP 归属、网关、VLAN、线路、公网 IP、协议、外端口、内网 IP/端口、来源限制和启用状态；`tcp+udp` 同时占用两类协议。保留池外历史端口和原路由器规则 ID，冻结重叠端口的再次分配。
- `instances` 或 `machines` 只登记设备。既有 NAT、ACL、快照与备份须按现场账本单独匹配，地址声明、原生快照 ID、规则归属和网络操作验收完成后再放开对应写入。使用宿主机查询 `nat.ports`、逐台 `nat.list` 和 `snapshot.list` 交叉核对。对差异或依赖轻舟兼容路径的机器，先保留原绑定，记录待处理项。
- 管理入口切换使用标准绑定 API；它保留原网络 JSON。需要 `_qz_hyperv_origin` 的旧来宾兼容操作先由维护人员核实适配。Guest 注册与控制器绑定各自验收，原来关机的机器保持关机。

## 预检和确认

按 `mapping.example.json` 创建一份本台映射，例如 `2101.json`。填写全部 MAC 和主控实例 `ipAddresses`，无地址写 `[]`，状态填 `Running` 或 `Off`。将小写 GUID 与原机、控制器、备份三方核对。用具备主控实例查询、宿主机查询及绑定权限的管理员令牌（`POST /api/v1/admin/login` 返回的 `token`）。可通过 `OPENQZ_ADMIN_TOKEN` 注入，或在脚本提示时输入。密钥留在操作者的私有环境。

```bash
python adopt.py --master https://admin.example.org --mapping 2101.json --report 2101-plan.json
```

`pending` 表示待审，`bound` 表示已绑定。检查报告的主控地址、原归属、期限、硬件槽位和网卡地址。脚本核对主控 IP 清单与宿主 MAC；来宾上报 IP 可能缺失，需与业务探针和路由器交叉验证。主控列表当前上限 500 台，目标缺失时先核查主控记录和权限。

确认备份、业务探针和全部依赖后，将本次报告的 64 位 `sha256` 代入。每次报告都用新文件名。

```bash
python adopt.py --master https://admin.example.org --mapping 2101.json --report 2101-result.json --confirm <预检sha256>
```

工具重查两端，摘要相符才调用 `PUT /api/v1/admin/instances/2101/controller`。主控检查任务锁、名称和已登记的原生身份。`verified` 表示重新查询时已读到目标绑定。再次核对原机开机时长、客户与到期信息、外部已有连接、端口以及主控查看状态。确认只有一个写入方后逐项恢复管理操作，再安排下一台。

## 停止与恢复

超时、`check-live-state`、核对失败或业务异常时，冻结该实例，使用新的报告文件再次执行只读预检，先确认写入结果。保留日志和报告，优先恢复原业务转发。

1. 主控仍为原绑定：按配置差异撤回新增登记。仅在确认同一时段其他实例没有新增写入时才整体恢复配置和账本。
2. 主控已切换：停止该实例管理写入，由数据库维护者在事务内按 `id`、原 `node_id`、名称、`busy_task=0` 及当前新绑定四字段（绑定键格式 `hostId/instanceId`）锁定一行。将四字段恢复为备份原值，核对影响恰好一行后提交，否则回滚。检查原管理入口恢复，再撤回本次新控制器登记。保留其他实例的增量变更。
3. 对照基线复核 VM 电源、磁盘、IP、已有连接和计费。仅 Guest 异常时单独排查来宾服务、注册身份和日志。

交给 AI 的预检指令示例：

> 只处理授权清单中 2101 这一台。对照原机、旧控制器和主控记录生成映射，使用接管包执行只读预检。列出身份、网络、快照与回退点的差异，给我报告路径和摘要。遇到冲突立即停下。写入、分配 ID、切换服务均等待我单独授权。令牌由本地环境提供，输出中隐去凭据。
