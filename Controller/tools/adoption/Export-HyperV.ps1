[CmdletBinding()]
param(
    [Parameter(Mandatory)][guid]$VMId,
    [Parameter(Mandatory)][string]$OutputFile
)
$ErrorActionPreference = 'Stop'
Import-Module Hyper-V
$vm = Get-VM -Id $VMId
$drives = @($vm | Get-VMHardDiskDrive)
$adapters = @($vm | Get-VMNetworkAdapter)
$report = [ordered]@{
    computer = $vm.ComputerName
    name = $vm.Name
    guid = [string]$vm.Id
    generation = $vm.Generation
    state = [string]$vm.State
    uptimeSeconds = $vm.Uptime.TotalSeconds
    disks = @($drives | ForEach-Object {
        [ordered]@{controller = [string]$_.ControllerType; number = $_.ControllerNumber;
            location = $_.ControllerLocation; path = $_.Path}
    })
    nics = @($adapters | ForEach-Object {
        [ordered]@{mac = $_.MacAddress; switch = $_.SwitchName; addresses = @($_.IPAddresses);
            dynamic = $_.DynamicMacAddressEnabled}
    })
    snapshots = @($vm | Get-VMSnapshot | ForEach-Object {
        [ordered]@{id = [string]$_.Id; name = $_.Name}
    })
}
$path = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputFile)
$data = [Text.Encoding]::UTF8.GetBytes(($report | ConvertTo-Json -Depth 8))
$stream = [IO.File]::Open($path, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write)
try { $stream.Write($data, 0, $data.Length) } finally { $stream.Dispose() }
Get-FileHash -LiteralPath $path -Algorithm SHA256
