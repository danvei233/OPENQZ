# OpenQZ 使用手册

## 1. 选择入口

下载同一版本的发行附件，保存 `SHA256SUMS`。Linux 在下载目录执行 `sha256sum -c SHA256SUMS --ignore-missing`，Windows 使用 `Get-FileHash -Algorithm SHA256 文件名` 与清单比对。

| 要做的事 | 附件 | 操作 |
|---|---|---|
| 启动主控、管理台和 MMUI | `OpenQZ-Master-linux-amd64.tar.gz` | 下方首次安装 |
| 添加 Proxmox VE 节点 | `OpenQZ-Controller-PVE-linux-amd64.tar.gz` | [安装配对](controller-install.md) |
| 添加 Windows Hyper-V 节点 | `OpenQZ-Controller-HyperV-windows-amd64.msi` | [安装配对](controller-install.md) |
| 导入原轻舟业务，继续用原被控 | `OpenQZ-Legacy-linux-amd64.tar.gz` | [旧库导入](legacy-import.md)，安装主控后立即做，先于添加宿主机 |
| 制作新控制器的系统模板 | `OpenQZ-GuestInjector-amd64.zip` | [模板制作与验收](templates.md) |
| 选择现有 VM 逐台交给新控制器 | `OpenQZ-Adoption.zip` | [人工或 AI 预检与切换](adoption.md) |

## 2. 最小启动

在 Linux x86_64 主机上用普通用户执行：

```bash
tar xzf OpenQZ-Master-linux-amd64.tar.gz
cd openqz-master
./start.sh
```

### 打开 `/install`

1. 在启动终端找到**一次性安装码**，保持主控运行。安装前重启会生成新码。
2. 主控默认只监听回环地址。如果主控在远程服务器上，在个人电脑另开终端运行 `ssh -N -L 8080:127.0.0.1:8080 用户@主控服务器`，保持连接。浏览器访问 [http://127.0.0.1:8080/install](http://127.0.0.1:8080/install)。
3. 输入安装码和被控可达的主控 HTTPS 根地址，例如 `https://panel.example.com`。单机评估可保留本地地址，接入被控前停服修改 `openqz.json` 的 `publicURL` 并重启。
4. 选择数据库。SQLite 自动创建本地数据库，使用 MySQL 或 PostgreSQL 时按下方说明准备空库。输入管理员账号和密码，点击**安装并创建管理员**。
5. 点击**进入管理台**，在 `/admin/` 使用刚创建的账号登录。客户从 `/` 登录。安装完成后，访问 `/install` 会转到 `/admin/`。

### 安装后生成的文件

`./start.sh` 会切换到脚本所在目录。向导在这里自动写入 `openqz.json`，重启直接读取。若设置了 `OPENQZ_CONFIG`，配置写到指定位置。SQLite 的 `openqz.db` 与配置文件放在同一目录。

`openqz.json` 包含 `dbDriver`（数据库类型）、`dbDSN`（连接串或数据库路径）、`storageKey`（加密密钥）和 `publicURL`（主控地址）。**请限制配置文件的读取权限，并与数据库一起备份。** 管理员密码以哈希形式保存在数据库里。`config.toml` 是实例 CLI `oqc` 的可选本机配置，首次安装主控时无需准备。

### 生产环境使用 systemd

生产环境推荐将解压目录固定为 `/opt/openqz-master` 后再安装。首次安装会保存 SQLite 的绝对路径。首次部署 systemd 示例（root 执行，主控使用专用用户）：

```bash
useradd --system --home-dir /opt/openqz-master --shell /usr/sbin/nologin openqz
tar -C /opt -xzf OpenQZ-Master-linux-amd64.tar.gz
cd /opt/openqz-master
install -m 0644 openqz.service /etc/systemd/system/
chown openqz:openqz /opt/openqz-master
chmod 750 /opt/openqz-master
systemctl daemon-reload
systemctl enable --now openqz
journalctl -u openqz -n 10 --no-pager
```

从 `journalctl` 输出复制安装码，按上面步骤打开 `/install`。示例安装路径下的主控配置为 `/opt/openqz-master/openqz.json`。`/etc/openqz.env` 可选，每行 `变量名=值`，例如 `OPENQZ_ADDR=127.0.0.1:8080`。若已有部署设置了 `OPENQZ_STORAGE_KEY`，主控优先使用原环境变量配置并跳过向导。

### 外部数据库

MySQL 或 PostgreSQL 先建独立空库，使用有建表、索引、修改表和读写权限的专用账号。数据库只需对主控可达。连接串示例：

- MySQL：`user:password@tcp(127.0.0.1:3306)/openqz?charset=utf8mb4`
- PostgreSQL：`postgres://user:password@db.example.com:5432/openqz?sslmode=verify-full`，URL 中密码的特殊字符需做百分号编码。

## 3. HTTPS 与被控配对

为主控域名配置有效证书并反向代理整个站点，含 API、下载、静态文件、回调和 WebSocket。以下配置放在已经配置 TLS 的 nginx `server` 内：

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    proxy_buffering off;
}
```

用浏览器访问公开域名确认管理台和 MMUI。若要迁移轻舟库，先停主控并完成 [Legacy 导入](legacy-import.md)，之后检查老节点、客户、实例归属和网络规则。继续使用老被控时即可从实例页进行验收。

新装环境按 [控制器安装](controller-install.md) 添加一台被控，在管理台「节点 → 添加宿主机」输入配对码。等节点在线，打开其控制台，确认宿主机型号、容量、系统时间与实际一致。首次连接走主控中转即可。

如需直连，在主控安装 `lego`，用服务账号在主控工作目录创建权限 `0600` 的 `remote-acme.json`（按实际可执行文件和可写目录调整）：

```json
{"command":"/usr/local/bin/lego","directory":"/opt/openqz-master/acme","hosts":{}}
```

重启服务后在「HTTPS 证书」设置邮箱、DNS 服务商和授权，为节点绑定指向该节点的独立域名及 8000–8111 中可达的 TCP 端口，检查签发状态。详见 [网页远程](remote-access.md)。

## 4. 开通第一台测试机

1. 在资源目录创建地区和线路，在节点的「地区与线路」绑定新宿主机。先用独立测试网段。在宿主机控制台设置真实存储路径或 PVE 存储 ID、系统盘和数据盘用途，核对空间、内存余量和分配上限。
2. 在「网络管理」绑定实际存在的虚拟交换机或桥。自定义地址池填写 CIDR，避开网关、DHCP 和其他宿主机已占用范围；继承上游时先在主控为对应线路配置可用地址。共享公网出口统一管理协议与端口，避免多节点重复映射。
3. 按 [模板教程](templates.md) 注入 Guest，登记到宿主机的「镜像与启动介质」。核对文件名、系统类别、虚拟化平台和启动方式。主控「系统镜像（轻舟）」用于旧控制器。
4. 建立测试客户，在「云主机 → 开通实例」选择对应线路、节点、网络、模板，填写资源、密码和将来到期日，确认后在任务中心核对开通结果。首次试用可从默认套餐开始，调整到宿主机可用容量。
5. 进入云主机控制台，检查 Guest 在线、系统版本、IP、网关、磁盘和远程连接。终端中用 `hostname` 检查目标；Windows 走 RDP，Linux 走 SSH；启动异常用辅助控制台。测试映射和防火墙时仅开放所需来源。制作快照和独立备份，用隔离测试机验证恢复。
6. 在 MMUI 使用单机账号或客户账号登录，核实可见实例、资源和权限。「终端管理 → 接入本机 Agent」可下载 `oqc`。按 `/downloads/oqc/AGENT.md` 配置面板登录信息，运行 `oqc --help`、`oqc info`、`oqc getstatus`，再读各级子命令帮助。复制给 AI 的登录信息应按实例凭据保管。

## 5. 维护、升级和恢复

- 先给运维人员分配最小权限，复核套餐、备份、到期策略与客户通知后再开放业务。遇到操作超时，先看任务中心和节点实际状态，再决定是否重试。主控日志 `logs/openqz.log`，默认单文件 4 MiB、总额 64 MiB。服务日志用 `journalctl -u openqz -n 100`。
- 安装中断：停服务，保留 `openqz.json.pending` 和数据库快照。若初始化已完成且只差配置改名，确认没有正式文件再将临时文件改名为 `openqz.json`，权限 `0600`，按原账户重启。若数据库仅部分初始化，请保留现场并换全新空库和配置目录重试。已有安装需恢复匹配的数据库与密钥。
- 升级前停止写入、停主控，备份数据库（SQLite 连同 WAL/SHM 或用备份 API）、配置、`uploads/`、证书配置和 ACME 目录。保留上一版程序。校验发行哈希后整体替换 `openqz`、`web/`、`start.sh`，保留数据和原目录权限。启动后检查登录、节点、历史任务和一台测试实例。回滚使用升级前程序、同一时点的数据库和配套配置。被控升级按对应教程保留身份、证书和账本。

## 到期策略

在管理台打开 **运营 → 到期策略**。全局默认适用于没有独立规则的节点；添加节点规则后，两步都以该节点的配置为准。关闭节点规则会暂停该节点的自动处理，移除规则则恢复继承全局设置。

例如要在到期满 7 天后断网、满 14 天后删除：

1. 勾选“自动处理到期云主机”，停用天数填 `7`，动作选“断网”。也可选“正常关机”，填 `0` 表示到期立即执行。
2. 勾选“自动删除”，删除天数填 `14`，保存并核对确认框中的规则。两步均从到期时刻算起，每天为 24 小时。主控每分钟检查一次，删除天数须大于停用天数。
3. 自动删除默认关闭。首次启用或关闭后重新启用时，跳过启用前已到期的实例。主控只对成功停用、仍处于同一次到期且没有在途任务的实例提交删除，结果可在任务中心查看。删除会清理关联存储，重要数据请事先另行备份。

续期宽限期从计划停用时刻起算。例如填 `72` 小时，在上述示例中到期满 10 天前续期可自动恢复。超过宽限期仍可在删除任务提交前续期或清除到期时间，取消本次删除，再手动解除停用。宽限期不会推迟删除。

从暂停调度的环境上线时，可设置 `OPENQZ_DISABLE_EXPIRY_SCHEDULER=false` 和 `OPENQZ_EXPIRY_ARM_ON_SAVE=true`，重启主控后由管理员首次保存策略开始生效。生效时间随配置持久化，早于该时刻到期的实例保持原状。`OPENQZ_BLOCK_INSTANCE_DELETE=true` 同时拦截手动和自动删除。
