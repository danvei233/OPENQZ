# 下载与安装主控

首次体验只需一台 Linux x86_64 主机和主控安装包。想长期运行，请先看下方的 **systemd 部署**，选择固定目录。安装向导会生成配置文件，不用先写配置。

> **准备迁移轻舟？** 请在初始化完成后、添加节点前[导入旧库](legacy-import.md)。

## 1. 选择安装包

从 [GitHub Releases](https://github.com/danvei233/OPENQZ/releases) 下载发行版，或打开 [Build and release](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml)，选择 `main` 上一次成功构建。构建页底部的 `linux-and-tools` 包含主控、PVE 被控和工具，`windows-msi` 包含 Windows 安装程序。先解开外层 ZIP。

下载同一版本的发行附件，保存 `SHA256SUMS`。Linux 在下载目录执行 `sha256sum -c SHA256SUMS --ignore-missing`，Windows 使用 `Get-FileHash -Algorithm SHA256 文件名` 与清单比对。

| 要做的事 | 附件 | 操作 |
|---|---|---|
| 启动 Linux 主控、管理台和 MMUI | `OpenQZ-Master-linux-amd64.tar.gz` 或 `OpenQZ-Master-linux-arm64.tar.gz` | 下方首次安装 |
| 启动 Windows 主控、管理台和 MMUI | `OpenQZ-Master-windows-amd64.zip` 或 `OpenQZ-Master-windows-arm64.zip` | 解压后运行 `start.cmd` |
| 添加 Proxmox VE 节点 | `OpenQZ-Controller-PVE-linux-amd64.tar.gz` | [安装配对](controller-install.md) |
| 添加 Windows Hyper-V 节点 | `OpenQZ-Controller-HyperV-windows-amd64.msi` | [安装配对](controller-install.md) |
| 导入原轻舟业务，继续用原被控 | `OpenQZ-Legacy-linux-amd64.tar.gz` | [旧库导入](legacy-import.md)，安装主控后立即做，先于添加宿主机 |
| 制作新控制器的系统模板 | `OpenQZ-GuestInjector-amd64.zip` | [模板制作与验收](templates.md) |
| 选择现有 VM 逐台交给新控制器 | `OpenQZ-Adoption.zip` | [人工或 AI 预检与切换](adoption.md) |

## 2. 启动主控

国内也可从 [CNB Releases](https://cnb.cool/XiaoheiCloud/openqz/-/releases) 下载同一套附件。**首次安装主控选 `.tar.gz` 或 `.zip`，PVE 选 `.tar.gz`，Hyper-V 选 `.msi`。单独的 `.gz` 是在线更新包。** 后续升级见 [主控与被控更新、回滚](system-update.md)。

### 临时体验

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

![安装向导：填写安装码、访问地址、数据库和管理员信息](images/install.png)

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

## 3. 配置 HTTPS 与反向代理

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

## 4. 安装完成后

![创建管理员后的完成页面](images/installed.png)

- **全新部署**：[接入宿主机](controller-install.md)，准备[系统镜像和 meta 文件](templates.md)，再[开通测试实例](instances.md)。
- **已有轻舟业务**：先看[迁移路线](migration.md)，按需保留旧被控。
- **日常运维**：阅读[主控升级、安装恢复和到期策略](operations.md)。
