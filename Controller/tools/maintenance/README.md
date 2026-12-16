# R620 网关维护

`Watch-R620Router.ps1` 只适用于已登记的 R620 和 iKuai VM。默认 `Check` 只读。`Watch` 在宿主机上等待关机，调整静态内存并拉起虚拟机。它没有关机指令。默认 6 → 6 GB，用于单次维护后拉起；如需变更须明确传入当前与目标值。窗口超时后退出，以免把后续有意关机误当成故障。

1. 把脚本放在宿主机仅 Administrators 和 SYSTEM 可写的 `C:\Program Files\OpenQZ\Maintenance` 下。先执行默认检查，核对目标、运行状态和内存。
2. 在宿主机管理员 PowerShell 中启动独立的 SYSTEM 任务，示例如下。确认任务处于 Running，且日志末尾有本次新写入的 `ready` 和截止时间。
3. 在维护窗口内通过 iKuai 正常关机。离截止时间不足两分钟时应等待本次监听退出，重新布置监听。断网期间由本地任务执行后续动作。
4. 恢复后核对 Hyper-V 状态、内存、外网回连、管理接口和端口转发清单。任务成功结束后清理本次计划任务。

```powershell
$file = 'C:\Program Files\OpenQZ\Maintenance\Watch-R620Router.ps1'
& $file
$taskName = 'OpenQZ-R620-Router-' + (Get-Date -Format yyyyMMddHHmmss)
$action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument ('-NoProfile -NonInteractive -File "{0}" -Mode Watch -ExpectedGB 6 -TargetGB 6 -Minutes 10' -f $file)
Register-ScheduledTask -TaskName $taskName -Action $action -User SYSTEM -RunLevel Highest
Start-ScheduledTask -TaskName $taskName
Get-ScheduledTask -TaskName $taskName
Get-Content "$env:SystemRoot\Temp\OpenQZ-ikuai-watch.log" -Tail 8
```

退出码 0：目标内存启动成功；2：窗口内未检测到关机；3：已按其他内存值恢复运行。设置失败仍尝试启动，前两次启动失败后尝试回退原内存，共尝试六次，全部失败时抛出错误。该脚本依赖宿主机、任务调度器和 Hyper-V 服务正常。`Running` 仅表示虚拟机已运行，仍需验证网关连通性。

2026-12-16 首次 2 → 6 GB 维护使用专项一次性任务；宿主机日志 `C:\Windows\Temp\OpenQZ-ikuai-6G-20261216.log`。本目录为后续维护版，已模拟正常启动、设置失败和连续两次启动失败回退。
