# 轻舟兼容 API：异步任务对接

适用于 OpenQZ 主控。沿用原轻舟插件的路径、表单参数和 `apikey` 请求头。已有插件可以继续使用；新版插件请保存 **主控标识 + request_id + task_id + host_id**。各主控独立编号。

**提交成功只表示请求已受理，查询成功只表示查到了任务。** 最终结果看 `data.state`，不要用 HTTP 200、`code=1`、实例正在运行或主机查不到来判断业务成功。

## 1. 先保存请求号，再提交

示例：为已关机的实例 2057 调整为 4 核、8 GiB、30 GiB 数据盘、20 Mbps 出站。把示例主控和编号替换为实际值，密钥通过环境变量提供。

```bash
base='https://panel.example.com/index.php/api/cloud'
curl -sS -H "apikey: $OPENQZ_LIGHTBOAT_API_KEY" \
  --data 'host_id=2057&cpu=4&memory=8&hard_disks=30&bandwidth=20&request_id=order-9302-resize-1' \
  "$base/elastic_update"
```

```json
{"code":1,"msg":"成功","data":{"task_id":32717,"state":"pending"}}
```

开通仍返回原字段，增加 `state`：

```json
{"code":1,"msg":"成功","data":{"host_id":2057,"id":2057,"host_name":"vm-example","task_id":32711,"state":"pending"}}
```

- `request_id` 可选，建议每次业务操作生成一个全主控唯一的值（1–128 个 ASCII 字母、数字、点、下划线、冒号或短横线）。同一订单的升配、重装等不同操作应分配不同的值。不要使用密码或密钥作为请求号。
- 对下表列出的任务，原任务与请求号在同一事务里保存。同一请求号、同一接口、相同表单字段和值（顺序不限）返回原任务；换参数或操作会被拒绝。重试不要重新生成密码、时间或更换字段别名。最终失败后有意发起新的操作，应先核对实际配置，再用新请求号。
- 未传请求号的旧插件仍可调用。实例忙时会拒绝冲突操作，但无法识别两个间隔较长的请求是否属于同一订单。
- 提交前参数或状态检查不通过，返回 `code=0` 和 `msg`，没有任务号。已落库的失败或未确认任务可随错误一起返回 `data.task_id` 与 `data.state`，应继续查详情。HTTP 请求本身超时不等于业务失败。

## 2. 查询任务

`GET` 或 `POST` **/index.php/api/cloud/task_info**，也支持 **/api/cloud/task_info**。GET 用查询串，POST 用 `application/x-www-form-urlencoded`。沿用 `apikey` 请求头，未授权返回 HTTP 401。仅返回本版本上线后从此主控轻舟兼容接口登记的任务，不能用来查询其他管理入口的任务。

| 参数 | 类型 | 规则 |
| --- | --- | --- |
| task_id | 正整数 | 提交返回的任务号。与 request_id 至少提供一个 |
| request_id | 字符串 | 响应丢失时可单独查询；两个号都传必须指向同一任务 |
| host_id | 正整数 | 可选，兼容 hostid。校验轻舟对外实例编号，不是宿主机 ID |

```bash
curl -sS -H "apikey: $OPENQZ_LIGHTBOAT_API_KEY" "$base/task_info?task_id=32717&host_id=2057"
# 如果没收到首次请求的返回值
curl -sS -H "apikey: $OPENQZ_LIGHTBOAT_API_KEY" --data 'request_id=order-9302-resize-1' "$base/task_info"
```

任务成功示例：

```json
{
  "code": 1,
  "msg": "成功",
  "data": {
    "task_id": 32717,
    "action": "elastic_update",
    "task_type": "update",
    "host_id": 2057,
    "host_name": "vm-example",
    "state": "succeeded",
    "message": "",
    "failure_reason": "",
    "submitted_at": "2026-12-20T03:10:00Z",
    "started_at": "2026-12-20T03:10:05Z",
    "updated_at": "2026-12-20T03:10:35Z",
    "finished_at": "2026-12-20T03:10:35Z",
    "result": {"success": true},
    "actual_config": {
      "source": "controller",
      "cpu": 4,
      "memory_mb": 8192,
      "hard_disks": 30,
      "bandwidth": 20,
      "port_num": 5,
      "os": "debian12-guest.vhdx",
      "power_state": "stopped"
    }
  }
}
```

失败示例（截取 `data`）。下面的 CPU 已改成 3 核，带宽仍为 20 Mbps，不能按整单未执行处理：

```json
{
  "task_id": 32721, "host_id": 2057, "action": "elastic_update", "task_type": "update",
  "state": "failed",
  "failure_reason": "节点操作未完成（资源已调整，出站带宽未确认，请核对宿主机配置：带宽调配被拒绝）",
  "result": {"success": false},
  "actual_config": {"source":"controller","cpu":3,"memory_mb":8192,"hard_disks":30,"bandwidth":20,"port_num":5,"os":"debian12-guest.vhdx","power_state":"stopped"}
}
```

| data.state | 终态 | 对接行为 |
| --- | --- | --- |
| pending | 否 | 已受理，可能正在等待回执，继续查原任务 |
| running | 否 | 主控后台已开始执行，继续查询 |
| unknown | 否 | 结果暂时无法确认，保留订单，继续核实，不当作失败 |
| succeeded | 是 | 已确认成功。销毁还可以校验 result.deleted 为 true |
| failed | 是 | 查看 failure_reason、实际配置和资源状态，再决定补偿，操作可能部分生效 |

建议 5 秒后首次查询，逐步退避到 15 秒。超出业务等待窗口仍未确定就转人工核对。查询返回 `code=0` 表示本次查询失败，例如编号不匹配、找不到记录或参数错误；**不是**原操作执行失败。刚提交就断线时可先按请求号查询，若记录尚未出现，带原请求号和原始参数重试，不能生成新请求号盲发。

### 字段与单位

- `action` 是轻舟接口名；`task_type` 是主控任务类型。时间为 UTC RFC 3339，可含小数秒。提交、主控开始处理、最近更新、结束对应 `submitted_at`、`started_at`、`updated_at`、`finished_at`。未开始或未结束的相应时间为 null。开始处理不代表宿主机已执行完。
- `message` 为进度或诊断；`failure_reason` 非失败时为空字符串。不要解析中文文本判断任务状态。非终态的 `result`、`actual_config` 为 null。
- 终态的 `result.success` 为布尔值；销毁另有 `deleted`，快照和备份另有 `recovery_point_id`（失败不保证资源存在）。销毁成功后仍可查询原任务，`actual_config` 为 null。
- `actual_config` 是任务结束时的快照，后续改配不会改写历史。新被控调配优先用 `source=controller` 的 CPU、内存、网卡出站和数据盘回读；`source=master` 表示主控记录，**不保证部分失败时与物理资源一致**。端口配额及系统镜像来自主控。无可确认值时可能为 null，不要用 0 代替。
- `cpu` 核数；提交 `memory` 为 GiB，返回 `memory_mb` 为 MiB；`hard_disks` 为数据盘 GiB；`bandwidth` 为出站 Mbps，0 为不限速；`port_num` 为端口配额。连接地址等实时信息继续用 `hostinfo` 查询。

## 3. 会返回任务的操作

在任一路径前缀下发送 POST。保留原有必填参数。已有操作可能在请求内完成并直接返回 `succeeded`。除开通外，以下操作都要提供 `host_id`。

| 接口 | task_type | 说明 |
| --- | --- | --- |
| create_host | create | 沿用原开通参数，额外返回 host_id、id、host_name；端口映射可能稍后就绪 |
| elastic_update | update | 至少指定 cpu、memory、hard_disks、bandwidth、port_num 之一。新被控先校验再入队；改 CPU、内存、磁盘先关机，数据盘不支持缩容；只调带宽允许在线操作 |
| reset_os | reinstall | 系统重装，沿用原镜像和密码参数 |
| start / shutdown / reboot | start / stop / restart | 电源操作；慢操作返回任务号 |
| lock / unlock | lock / unlock | 锁定或解锁 |
| delete | delete | 销毁；受理后不能立即回收。主控按原任务核对，不重发删除 |
| snapshot_add / snapshot_restore / snapshot_del | create_snapshot / restore_snapshot / remove_snapshot | 恢复、删除传 id；新被控恢复前会检查实际关机状态 |
| backups_add / backups_restore / backups_del | create_backup / restore_backup / remove_backup | 恢复、删除传 id；失败备份可单独清理记录 |
| add_port_host / security_acl_add | rule_add | 端口和防火墙规则添加 |
| remove_port_host / security_acl_del | rule_remove | 删除规则，传 id |
| renew | unlock | 仅续费触发解锁时返回此任务；它反映解锁结果，不代表日期修改也失败 |

普通续费（设置绝对到期时间）与改密仍同步。普通续费不产生异步任务，不依赖请求号去重。改密不带请求号时保留旧响应；提供请求号时可查询 `reset_password / password` 的任务。查询、监控、面板及 VNC 跳转保持原协议。

`snapshot_list`、`backups_list` 返回的是**资源状态**（1 创建中、2 可用、3 创建失败、4 恢复中、5 删除中），不同于任务状态。恢复失败时原快照可回到可用状态，应以恢复任务结果为准。删除状态为 3 的备份只清理失败记录，不删除未确认归属的宿主机文件。

[返回轻舟接入说明](lightboat.md)
