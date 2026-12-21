# 轻舟 MySQL 一键迁入 OpenQZ

适合刚完成 `/install` 的空主控。导入的 KVM 和 Hyper-V 实例继续由轻舟被控（Legacy）管理。工具只读轻舟 MySQL，在 OpenQZ 写入主控记录。迁移期间虚拟机继续运行，工具全程离线处理节点数据。后续如需切换到新被控，请单独安排接管。

> **先预检，不要一开始就执行 `--apply`。** 预检完成后先核对客户、机器和端口冲突。导入不会把虚拟机交给新被控。

## 准备

1. 在目标 OpenQZ 完成 `/install`，保留首次安装的管理员、默认开通模板和 `openqz.json`。目标数据库支持 SQLite、MySQL 和 PostgreSQL。SQLite 使用普通文件路径。停止目标主控，备份配置文件和目标数据库。
2. 在可访问两个数据库的 Linux amd64 主机上解压 `OpenQZ-Legacy-linux-amd64.tar.gz`，进入包含 `migrate-qz.py` 和 `openqz-import` 的目录。准备 Python 3.8+、`mysql` 和 `mysqldump`。配置文件默认取当前目录的 `./openqz.json`，示例通过 `--config` 指定绝对路径。
3. `--source` 指向轻舟程序目录。工具读取 `.env` 的 `[DATABASE]` 段或 `database.*` 项，缺失项从 `config/database.php` 的 `env(...)` 默认值补齐。也可以建一个仅含 `.env` 的私有目录，填写 `hostname`、`hostport`、`database`、`username`、`password`、`prefix`。建议使用具备读取表、视图和触发器权限的专用账号。
4. 源库需支持 `JSON_OBJECT`、`JSON_ARRAY` 和一致性只读事务，转换表使用 InnoDB。正式导入前暂停轻舟的写入入口和定时任务，等在途任务结束。SQL 备份和 JSON 快照分别读取，保持停写直到完成切换。

## 只读预检

在私有目录中运行。预检默认开启：目标库只读，试写使用内存 SQLite，终端给出归档目录、数量及警告。

```bash
python3 migrate-qz.py --source /srv/qingzhou --config /opt/openqz-master/openqz.json --dry-run
```

## 正式导入

核对 `report.json` 的 `source`、`imported` 和 `warnings`。确认源端已停写后，用一条命令重新备份、转换和正式导入：

```bash
python3 migrate-qz.py --source /srv/qingzhou --config /opt/openqz-master/openqz.json --apply
```

### 两台服务器不能直接互联时

源端与目标端分离部署时，可在源端执行 `mkdir -m 700 snapshot` 和 `python3 export-qz.py /srv/qingzhou snapshot`。将快照通过私有通道传到目标主机，使用 `--source /secure/snapshot/legacy-rows.json` 代替轻舟目录。此模式只需 Python 和发布包，支持对同一份快照预检和正式导入。JSON 上限为 128 MiB。

每次运行自动创建 `legacy-archive-*` 私有目录，也可用 `--archive /secure/new-directory` 指定新目录。直接导出时生成 `legacy.sql.gz`、`legacy.sql.gz.sha256` 和 `legacy-rows.json`。在归档目录运行 `sha256sum -c legacy.sql.gz.sha256` 校验 SQL 备份。快照和备份含密钥与密码，按数据库备份的权限和保留周期管理。

## 核对与恢复

- 目标库保留安装管理员、站点设置和默认模板。旧管理员与角色保留在归档。已有业务数据、新被控记录、额外管理员或到期策略会触发拦截。导入事务内复核空库、数量和 Legacy 绑定，成功后写入 `legacy_import_v1` 标记，重复运行将停止。
- 旧节点密钥通过配置中的 `storageKey` 加密。导入节点、可匹配的运行中/已停止/锁定实例、线路、镜像、IP、产品、网络规则、备份及快照记录。归档中保留已删除、未完成或缺少可信节点映射的实例。历史开通记录保存为已完成，旧任务只归档，到期策略保持关闭。
- 客户账号保留实例归属，默认停用。管理员核实身份后重置密码并启用。旧状态为 `normal` 或 `1` 的客户可继续通过兼容的实例面板密码登录；其他客户的实例登录同步停用。查看警告中的更名、端口冲突、缺失镜像及待核实规则。
- SQLite 提交后另生成 `verification.json`，按旧 ID 别名核对节点、实例、客户、IP、规则、历史任务和到期策略。可用 `python3 verify-qz.py 归档目录/legacy-rows.json /opt/openqz-master/openqz.db 归档目录/report.json` 复核。MySQL、PostgreSQL 以事务内校验和 `report.json` 为准。
- 事务中冲突会整批回滚。出现 `Import committed` 后的校验错误时，目标库已提交；保持目标停机，检查归档及 `error.log`。回退时恢复导入前的目标库和配套配置，恢复轻舟写入。确认结果后启动 OpenQZ，先抽查实例归属、网络和 Legacy 路由，再将业务入口切换至新主控，保持单一写入方。

## 源码验证

在 `Backend` 下运行 `go test ./cmd/openqz-import ./internal/legacyqz ./internal/store -count=1`。`TestLegacyImportMaster` 默认覆盖 SQLite；可再通过 `OPENQZ_TEST_LEGACY_MYSQL_DSN` 和 `OPENQZ_TEST_LEGACY_POSTGRES_DSN` 分别指定一次性空测试库，执行 `go test ./internal/store -run TestLegacyImportMaster -count=1 -v`。测试会建表并留存测试数据。

`TestLegacyMigrationCommand` 会构建导入器并调用 Python 入口，默认从模拟快照导入临时 SQLite 库。将 `OPENQZ_TEST_LEGACY_SOURCE` 设为指向测试 MySQL 库的轻舟配置目录绝对路径，执行 `go test ./cmd/openqz-import -run TestLegacyMigrationCommand -count=1 -v`，即可覆盖真实的 SQL 备份和 JSON 导出过程。该测试会分别在预检和正式导入时读取一次源库。

从源码运行时，先在 `Backend` 下执行 `go build -o ../Deploy/openqz-import ./cmd/openqz-import`，回到仓库根目录，使用 `python3 Deploy/legacy/migrate-qz.py` 加上述参数。
