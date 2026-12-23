# 构建与发布

推送 `main` 或提交 PR 后，GitHub Actions 会构建并测试 Linux 和 Windows 安装包，主控标记为 `dev`，默认 MSI 版本为 `0.0.1`。两端通过后，工作流校验附件完整性并生成 `SHA256SUMS`。**分支构建不会发布、签名或自动安装。**

推送 `vX.Y.Z` 标签发布正式版，`vX.Y.Z-beta.N` 发布预发布版，兼容大写 `V` 前缀。主控版本由标签注入，运行 `openqz --version` 查看。MSI 只使用前三个数字，上限分别为 255、255、65535。已有发布页只补传缺少的附件，同名文件的 SHA256 不一致或无法核实时停止。

## 发布前配置

在 GitHub 仓库 **Settings → Secrets and variables → Actions** 配置两个必填的 Repository secrets。公钥已经内置，无需重复填写。

| 名称 | 内容 |
| --- | --- |
| `CNB_TOKEN` | 原始令牌，不做 Base64 编码。需要 `XiaoheiCloud/openqz` 的 `repo-release:rw` 权限，仓库必须公开且已有 `main` 分支。客户端匿名下载。 |
| `UPDATE_SIGNING_KEY` | Ed25519 私钥的 32 字节种子，按标准 Base64 编码。不能填 PEM、十六进制或 64 字节私钥。 |
| `UPDATE_PUBLIC_KEY`（可选） | 额外核对用的公钥，支持 Repository secret 或 Variable，前者优先。设置时必须是与 `Update/updater/public.key` 一致的 32 字节公钥，按标准 Base64 编码。 |

主仓库推送到 `main` 会检查密钥是否匹配以及 CNB 令牌是否配置。正式发布和 Beta 发布都会先校验密钥再签名。**无论是否另填公钥，从私钥推导的公钥都必须与程序内置公钥一致，否则停止发布。** 主控与两种被控共用公钥，使用各自平台独立的附件，不可互换。

GitHub 使用工作流自带令牌，只有发布任务可以写 Releases。**不要将私钥、令牌放入源码、构建产物或网页。** 如需独立发行，请在首次构建前换成自己的公钥，调整两边的仓库地址，并离线备份对应私钥。已经安装的主控只信任内嵌公钥，更换公钥需要用旧密钥签发包含新公钥的过渡版本。

同一个标签下，主控、PVE、Hyper-V 各平台的完整安装包与单程序 `.gz` 取自各自同一个可执行文件。可用 `openqz-controller --version` 检查被控版本。`SHA256SUMS` 前两行是标签与数据库兼容代号，随后是所有附件的哈希；`SHA256SUMS.sig` 为清单原文的 Ed25519 签名。发布任务先在 GitHub 发布，再读取同一份说明，把原文件、清单和签名镜像到 CNB。请同时验收两个发布页。

**兼容代号 `1` 只适用于可安全退回旧程序的数据库变更。** 如果迁移将删除列、改变数据含义或导致旧程序不可用，发布前必须在构建清单和新版验证器中同步提高代号，要求旧版用户备份后手动升级。不要因为客户端拒绝跨代升级就关闭校验。

## 重建已有标签

1. 打开 [Build and release](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml)，点击 **Run workflow**，在 **Use workflow from** 选择 `main`。这样能用最新的工作流构建旧版源码。
2. 在 `tag` 输入原始标签，例如 `V1.0.1`。两个平台都会使用该标签指向的同一份源码。
3. 仅验证构建时，保持 `publish` 未勾选。需要发布时，勾选后再点击 **Run workflow**。发布前会再次核对标签指向的提交。

重建只适用于包含当前打包与签名工具的提交。需要匿名在线更新时，应开放对应仓库的发布附件。管理员使用说明见[主控与被控更新、回滚](system-update.md)。

## 创建新版本

发布前先在 Actions 确认目标提交的 Build and release 任务通过，下载 `linux-and-tools`、`windows-msi`、`SHA256SUMS` 并验收。确定版本号后执行（仅示例）：

```bash
git tag -a v1.0.0 -m 'OpenQZ 1.0.0' <已验收提交>
git push origin v1.0.0
```

## 本地打包与验收

先按[开发文档的构建与验证步骤](development.md#构建与验证)构建管理台、远程 UI、六种 CLI 和 MMUI，保留生成的 `dist`。在仓库根目录执行以下命令（Linux、Python 3.13、PowerShell 7、Go 1.26、Node 24、OpenSSL）：

```bash
python Deploy/controller/build.py pve --version 1.0.0 --out dist
python Deploy/master/build.py --version v1.0.0
python Deploy/master/smoke.py dist
python -m pip install pycdlib==1.14.0
pwsh -File Controller/tools/guest-images/Build-GuestPayload.ps1 -OutputDirectory /tmp/oqz-guest
python Deploy/tools/package.py --guest /tmp/oqz-guest --output dist
```

Windows x64 构建机安装 .NET SDK 8，执行 `python Deploy/controller/build.py hyperv --version 1.0.0 --out dist`。将 MSI 与 Linux 构建机生成的附件合并，清单和签名由正式发布工作流统一生成。可用 `--alpine-cache 目录` 指定已下载的辅助盘和配套 APK，构建器检查固定摘要。

`smoke.py` 在临时目录解压、启动主控、验证安装、登录、CLI 下载、临时 HTTPS 代理、双平台身份配对与重启持久化。发布前另在独立 Hyper-V 和 PVE 宿主机验收真实服务启动、节点在线、测试 VM 的开通、重装、远程、快照和回退。Windows MSI 默认未做代码签名。升级须保留主控数据库与密钥、被控身份和账本，见 [运维手册](getting-started.md)。
