package hyperv

import (
	"os/exec"
	"strings"
	"testing"
)

// Exercise the PowerShell policy against in-memory objects only. Rename every
// storage command, disable module autoload and reject any unexpected command
// in the parsed script before it is evaluated.
func TestWindowsDataGuestPolicy(t *testing.T) {
	script := strings.Replace(windowsData, "[Console]::In.ReadToEnd()", "$payload", 1)
	for _, cmd := range []string{
		"Get-Disk", "Get-CimInstance", "Get-Partition", "Get-Volume", "Set-Disk",
		"Initialize-Disk", "New-Partition", "Format-Volume", "Update-HostStorageCache", "Add-PartitionAccessPath",
	} {
		script = strings.ReplaceAll(script, cmd, "Mock"+cmd)
	}
	const fixture = `
$ErrorActionPreference='Stop'
Import-Module Microsoft.PowerShell.Utility
$PSModuleAutoLoadingPreference='None'
$code=[Console]::In.ReadToEnd()
$errors=$null
$ast=[System.Management.Automation.Language.Parser]::ParseInput($code,[ref]$null,[ref]$errors)
if ($errors) {throw $errors[0]}
foreach ($cmd in $ast.FindAll({param($node) $node -is [System.Management.Automation.Language.CommandAst]},$true)) {
    $name=$cmd.GetCommandName()
    if ($name -notlike 'Mock*' -and $name -notin @('ConvertFrom-Json','ConvertTo-Json','Where-Object','Out-Null','Find-DataDisk')) {
        throw "Unexpected command: $name"
    }
}
$action=$ast.GetScriptBlock()
function MockGet-Disk { $boot; $data }
function MockGet-CimInstance { [pscustomobject]@{Index=0}; [pscustomobject]@{Index=1} }
function MockGet-Partition {
    param($DriveLetter,$DiskNumber,$PartitionNumber)
    if ($DriveLetter) {return [pscustomobject]@{DiskNumber=1}}
    if ($DiskNumber -ne 0) {throw 'Touched the boot partition'}
    return $partition
}
function MockGet-Volume { return $volume }
function MockSet-Disk {
    param($InputObject,$IsOffline,$IsReadOnly)
    if ($InputObject.Number -ne 0) {throw 'Touched the boot disk'}
    if ($null -ne $IsOffline) {$InputObject.IsOffline=$IsOffline}
    if ($null -ne $IsReadOnly) {$InputObject.IsReadOnly=$IsReadOnly}
}
function MockInitialize-Disk {
    param($InputObject,$PartitionStyle,[switch]$PassThru,$Confirm)
    if ($InputObject.Number -ne 0 -or $InputObject.IsOffline -or $InputObject.IsReadOnly) {throw 'Unsafe initialization'}
    $InputObject.PartitionStyle=$PartitionStyle
    return $InputObject
}
function MockNew-Partition {
    param($InputObject,[switch]$UseMaximumSize,[switch]$AssignDriveLetter)
    if ($InputObject.PartitionStyle -ne 'GPT' -or !$UseMaximumSize -or !$AssignDriveLetter) {throw 'Invalid new partition'}
    $partition.DriveLetter='E'
    return $partition
}
function MockFormat-Volume {
    param($Partition,$FileSystem)
    if ($Partition.DiskNumber -ne 0 -or $volume.FileSystem) {throw 'Reformatted an existing volume'}
    $volume.FileSystem=$FileSystem
    $volume.DriveLetter=$Partition.DriveLetter
}
function MockAdd-PartitionAccessPath {
    param($InputObject,[switch]$AssignDriveLetter)
    if (!$AssignDriveLetter -or $InputObject.DriveLetter) {throw 'Reassigned an existing drive'}
    $InputObject.DriveLetter=$volume.DriveLetter='F'
}
function MockUpdate-HostStorageCache {}
$boot=[pscustomobject]@{Number=1;IsBoot=$true;Path='os';Size=50GB}
foreach ($case in @('fresh','existing','mounted','raw','foreign','hidden','wrongSize','unexpectedPartition')) {
    $data=[pscustomobject]@{Number=0;Path='data';Size=50GB;IsOffline=$true;IsReadOnly=$false;BusType='SCSI';HealthStatus='Healthy';PartitionStyle='GPT';NumberOfPartitions=1}
    $partition=[pscustomobject]@{DiskNumber=0;PartitionNumber=2;IsHidden=$false;DriveLetter='';GptType='{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}'}
    $volume=[pscustomobject]@{FileSystem='NTFS';HealthStatus='Healthy';DriveLetter=''}
    $payload=@{sizeBytes=50GB;initialize=($case -in @('fresh','wrongSize','unexpectedPartition'))} | ConvertTo-Json
    if ($case -in @('fresh','raw','wrongSize','unexpectedPartition')) {
        $data.PartitionStyle='RAW'
        $data.NumberOfPartitions=0
        $volume.FileSystem=''
    }
    switch ($case) {
        'fresh' {$data.IsReadOnly=$true}
        'foreign' {$volume.FileSystem='Unknown'}
        'hidden' {$partition.IsHidden=$true}
        'mounted' {$partition.DriveLetter=$volume.DriveLetter='G'}
        'wrongSize' {$data.Size=49GB}
        'unexpectedPartition' {$data.NumberOfPartitions=1}
    }
    $out=& $action | ConvertFrom-Json
    $want=@{fresh='E';existing='F';mounted='G'}[$case]
    if ($want) {
        if ($data.IsOffline -or $out.driveLetter -ne $want -or $volume.FileSystem -ne 'NTFS') {throw "Bad mount: $case"}
    } elseif (!$out.skipped -or !$data.IsOffline -or $partition.DriveLetter) {throw "Unexpected mount: $case"}
}
`
	cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded(fixture))
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PowerShell policy: %v: %s", err, out)
	}
}
