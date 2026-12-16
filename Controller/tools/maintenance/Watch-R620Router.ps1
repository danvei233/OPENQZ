# Run locally under SYSTEM as a one-shot task BEFORE a router maintenance window.
# This script only observes shutdown; it never issues Stop-VM.
[CmdletBinding()]
param(
    [ValidateSet('Check','Watch')][string]$Mode = 'Check',
    [ValidateRange(2,64)][int]$ExpectedGB = 6,
    [ValidateRange(2,64)][int]$TargetGB = 6,
    [ValidateRange(1,30)][int]$Minutes = 10
)
$ErrorActionPreference = 'Stop'
if ($env:COMPUTERNAME -ne 'WIN-0491BLNU0EC') { throw 'Wrong host' }
$routerId = [guid]'5b61d02f-57ad-41c1-87c4-b4beb3f5e8a3'
$logPath = Join-Path $env:SystemRoot 'Temp\OpenQZ-ikuai-watch.log'
function Get-Router {
    $router = Get-VM -Id $routerId
    if ($router.Name -ne 'ikuai') { throw 'Wrong VM' }
    return $router
}
function Write-Record([string]$Message) {
    try { Add-Content -LiteralPath $logPath -Value "$(Get-Date -Format o) pid=$PID $Message" }
    catch { Write-Warning $_.Exception.Message }
}
$initial = Get-Router
if ($Mode -eq 'Check') {
    $initial | Select-Object Id,Name,State,MemoryStartup,MemoryAssigned,DynamicMemoryEnabled,AutomaticStartAction
    return
}
if (-not [Security.Principal.WindowsIdentity]::GetCurrent().IsSystem) { throw 'Use a local SYSTEM task' }
if ($initial.State -ne 'Running' -or $initial.DynamicMemoryEnabled -or $initial.MemoryStartup -ne ($ExpectedGB * 1GB)) {
    throw 'Unexpected router state or startup memory'
}
$additional = ($TargetGB - $ExpectedGB) * 1GB
if ($additional -gt 0 -and (Get-CimInstance Win32_OperatingSystem).FreePhysicalMemory * 1KB -lt ($additional + 1GB)) {
    throw 'Insufficient host memory'
}
$created = $false
$lock = [Threading.Mutex]::new($true, 'Global\OpenQZ-R620-iKuai', [ref]$created)
if (-not $created) { $lock.Dispose(); throw 'Watcher already active' }
try {
    $until = (Get-Date).AddMinutes($Minutes)
    Write-Record "ready until=$($until.ToString('o')) from=$ExpectedGB to=$TargetGB"
    while ($true) {
        try { $state = (Get-Router).State }
        catch { Write-Record $_.Exception.Message; $state = 'Unknown' }
        if ($state -eq 'Off') { break }
        if ((Get-Date) -gt $until) { Write-Record 'expired'; exit 2 }
        Start-Sleep -Milliseconds 400
    }
    Write-Record 'off'
    $running = $false
    try {
        if ($additional -ne 0) { Set-VMMemory -VM (Get-Router) -StartupBytes ($TargetGB * 1GB) }
    } catch { Write-Record $_.Exception.Message }
    finally {
        for ($attempt = 1; $attempt -le 6; $attempt++) {
            try {
                $router = Get-Router
                if ($router.State -eq 'Off') {
                    if ($attempt -gt 2 -and $router.MemoryStartup -ne $initial.MemoryStartup) {
                        try { Set-VMMemory -VM $router -StartupBytes $initial.MemoryStartup }
                        catch { Write-Record $_.Exception.Message }
                    }
                    Start-VM -VM $router | Out-Null
                }
                $router = Get-Router
                if ($router.State -eq 'Running') {
                    Write-Record "running bytes=$($router.MemoryAssigned) attempt=$attempt"
                    $running = $true
                    break
                }
            } catch { Write-Record $_.Exception.Message }
            Start-Sleep -Seconds 3
        }
    }
    if (-not $running) { Write-Record 'start failed'; throw 'Router failed to start' }
    if ($router.MemoryStartup -ne ($TargetGB * 1GB)) { exit 3 }
} finally {
    $lock.ReleaseMutex()
    $lock.Dispose()
}
