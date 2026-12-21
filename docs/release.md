# 构建与发布

推送 `main` 或提交 PR 后，GitHub Actions 会构建并测试 Linux 和 Windows 安装包，默认 MSI 版本为 `0.0.1`。两端通过后，工作流校验六个文件并生成 `SHA256SUMS`。

推送 `vX.Y.Z` 或 `VX.Y.Z` 标签会自动发布。工作流保留标签的大小写，只把数字部分传给打包脚本。三个数字的上限分别为 255、255、65535。已有发布页会保留标题和说明，只补传缺少的附件。同名附件的 SHA-256 与本次构建不一致或无法核实时，工作流会停止，不会覆盖文件。

## 重建已有标签

1. 打开 [Build and release](https://github.com/danvei233/OPENQZ/actions/workflows/release.yml)，点击 **Run workflow**，在 **Use workflow from** 选择 `main`。这样能用最新的工作流构建旧版源码。
2. 在 `tag` 输入原始标签，例如 `V1.0.1`。两个平台都会使用该标签指向的同一份源码。
3. 仅验证构建时，保持 `publish` 未勾选。需要发布时，勾选后再点击 **Run workflow**。发布前会再次核对标签指向的提交。

仅发布任务有写权限，无需保存个人令牌。私有仓库的附件沿用仓库访问权限。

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
python Deploy/master/build.py
python Deploy/master/smoke.py dist
python -m pip install pycdlib==1.14.0
pwsh -File Controller/tools/guest-images/Build-GuestPayload.ps1 -OutputDirectory /tmp/oqz-guest
python Deploy/tools/package.py --guest /tmp/oqz-guest --output dist
```

Windows x64 构建机安装 .NET SDK 8，执行 `python Deploy/controller/build.py hyperv --version 1.0.0 --out dist`。将生成的 MSI 与 Linux 的五个包合并，在 `dist` 运行 `sha256sum OpenQZ-* > SHA256SUMS`。可用 `--alpine-cache 目录` 指定已下载的辅助盘和配套 APK，构建器检查固定摘要。

`smoke.py` 在临时目录解压、启动主控、验证安装、登录、CLI 下载、临时 HTTPS 代理、双平台身份配对与重启持久化。发布前另在独立 Hyper-V 和 PVE 宿主机验收真实服务启动、节点在线、测试 VM 的开通、重装、远程、快照和回退。Windows MSI 默认未做代码签名。升级须保留主控数据库与密钥、被控身份和账本，见 [运维手册](getting-started.md)。
