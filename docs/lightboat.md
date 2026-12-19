# 小黑财务接入 OpenQZ

小黑财务中继续选 **轻舟 / Lightboat** 自动化插件。每个插件实例填写对应主控的地址和密钥。各主控独立分配编号，允许两台主控同时有编号 123 的云主机。小黑保存订单和主控的对应关系。

## 1. 启用主控接口

主控默认关闭财务接口。超级管理员进入 **站点设置 → 系统对接 · 小黑财务**，点击「生成密钥」并复制，或输入现有插件的密钥，然后点击「保存并启用」。主控只保存摘要，提交后无法找回原文。更换或停用立即生效，无需重启。停用后重新启用需要重新填写密钥。

尚未从面板配置过的主控也可以从环境变量读取密钥。面板配置优先，停用后不会回退到环境变量。使用 `openssl rand -hex 32` 生成独立随机密钥。使用发布包的 systemd 服务时，编辑 `/etc/openqz.env`，文件仅允许管理员读取：

```ini
OPENQZ_LIGHTBOAT_API_KEY=替换为刚生成的随机密钥
```

密钥至少 24 字节，首尾去除空格。重启 `openqz` 服务，检查 `journalctl -u openqz`。只读部署关闭此接口，`OPENQZ_BLOCK_INSTANCE_DELETE` 同时限制财务删机。升级时请同步更新主控和 MMUI 静态资源，面板跳转需要新版前端。

该密钥具备本主控所有实例的管理权限，包含凭据读取和删除。建议仅允许小黑服务器经 HTTPS 访问 `/index.php/api/cloud/` 和 `/api/cloud/`。插件开通请求会把密码放进查询串，请关闭这两个前缀的请求详情日志，或只记录路径 `$uri`，同时限制小黑侧 HTTP 调试记录的访问权限。浏览器访问面板、VNC 使用原有站点域名。

## 2. 保留已售机器

全新主控跳过本节。使用本版本[导入轻舟库](legacy-import.md)会同时保存原主机、线路、地区、系统配置、产品编号。旧版已导入的主控需用**当时那份** `legacy-rows.json` 补录编号。备份目标库，停止主控，在迁移工具目录执行：

```bash
./openqz-import -lightboat-ids -source /secure/archive/legacy-rows.json -config /opt/openqz-master/openqz.json
```

核对预检输出 `sourceHosts` 和归档来源，确认对应当前主控后执行一次：

```bash
./openqz-import -lightboat-ids -source /secure/archive/legacy-rows.json -config /opt/openqz-master/openqz.json -apply
```

这一步只补编号映射，原实例和任务保持原样。重新启动主控。映射缺失或数量异常时财务接口会关闭，原因见主控日志。

小黑日常操作使用开通返回的 `host_id`；手动绑定使用完整机名查找，面板跳转用机名和面板密码。已归档编号保留，原订单仍使用旧编号。新订单以接口返回的编号为准，OpenQZ 后台内部编号可能不同。切换前先用旧订单查看详情，核对机名、IP、配置、到期日，再开放写操作。

## 3. 配置小黑、同步商品

| 小黑字段 | 示例 |
| --- | --- |
| `base_url` | `https://panel.example.com`，插件自动补 `/index.php/api/cloud`；也可填完整前缀 |
| `api_key` | 从当前主控「站点设置」复制的密钥，或尚未在面板配置时使用的环境变量密钥 |
| `timeout_sec` | `60` |
| `retry` | `0`，避免网络超时自动重复提交 |

先同步线路、套餐、镜像，再用测试商品下单。插件按线路推导地区，地区名显示为 `Area 编号`。开通传线路编号和镜像名，重装传镜像编号。旧被控用线路授权的轻舟镜像；新被控用绑定宿主机实际提供的模板，名称后带平台和「新控制器」。新增模板后重新同步。混合部署时，商品请选择对应来源的镜像。

开通按端口配额和节点 NAT 配置选择网络；新被控仅有一种网络时使用该网络。系统盘优先选名为「系统盘」的可用池，排除专供数据盘、备份和快照的池。开通接口返回编号后，小黑轮询主机状态；慢速电源操作先返回已保存的任务编号，结果见主控「任务中心」。日期时间按北京时间解析。

小黑后端调用插件还可能有独立的超时（本次验证版本为 12 秒），插件的 `timeout_sec` 只影响插件到主控的请求。新被控删机如果已确认接单但尚未结束，主控返回原任务编号和 `pending`，表示已受理。主控会继续核对这一次的回执，确认成功后才释放地址和端口。遇到 `unknown` 或连接超时时，先查任务中心，切勿重复删机或直接判定已删除。

## 4. 升级和排错

- **续费、升配已执行，却显示 `operation failed (ok)`**：先核对任务中心与到期时间，不要重复扣款或重试。财务后端与 `automation/lightboat` 插件必须使用同一版 RPC 协议。只更新财务主程序并不会替换旧插件。使用与财务后端相同提交的源码，在小黑 `backend` 下执行 `go build -trimpath -o plugin ./plugin-demo/pluginv1/automation_lightboat`（目标系统与架构须一致）。备份插件，替换对应平台的 `plugins/automation/lightboat/bin/<系统>_<架构>/plugin` 并重新加载。确认实际运行的插件与新文件的校验值一致。写操作应返回 `OperationResult.ok=true`。
- **重启后所有主机都无法刷新**：检查财务服务进程的代理环境、域名解析及 HTTPS 连通性。调度器显示执行完毕不代表每台主机都已同步。若仅单台报找不到记录，逐个核对插件实例、上游编号和归属，不要按相似名称自动重绑。
- **带宽**：新被控按主网卡出站 Mbps 下发并回读；单改带宽无需关机，`0` 取消上限。更改 CPU、内存或磁盘仍须先关机。Hyper-V 开通还受实际可启动内存约束，额度剩余并不等于主机可启动内存。
- **防火墙**：财务端方向为 `In/Out`，动作为 `allowed/denied`。PVE 需要配置[相应的防火墙模式](controller-install.md#pve-firewall)。快照、备份在财务接口使用状态枚举：1 创建中、2 可用、3 失败、4 恢复中、5 删除中。

## 5. 验证

可以先用只读请求检查线路，密钥通过当前 shell 环境传入：

```bash
curl -fsS -H "apikey: $OPENQZ_LIGHTBOAT_API_KEY" https://panel.example.com/index.php/api/cloud/line
```

`code: 1` 表示正常，`findport` 按原插件约定成功码为 `0`。响应 `msg` 提供错误原因。主控「操作日志」中可查 `lightboat`。面板、旧 KVM 和新被控跳转票据一次有效，60 秒过期；旧 Hyper‑V 使用节点提供的控制台链接。VNC 凭据由现有控制台管理，开通字段 `vnc_pwd` 仅作协议兼容。

开发联调：在 `Backend` 目录设置 `XIAOHEI_BACKEND` 为小黑源码的 `backend` 绝对路径，执行 `go test ./internal/httpapi ./internal/store -run Lightboat -count=1 -v`。测试通过 Go overlay 编译插件的 RPC 实现和 HTTP 客户端，使用临时数据库、回环端口和模拟宿主机，覆盖 34 个请求路径，并检查写操作的成功回执。未指定源码目录时将跳过跨仓库测试。
