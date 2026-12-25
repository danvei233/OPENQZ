$ErrorActionPreference='Stop'
$WarningPreference='SilentlyContinue'
$request=[Console]::In.ReadToEnd() | ConvertFrom-Json
$size=[uint64]$request.sizeBytes
$fresh=$request.initialize -eq $true
$skipped='{"skipped":true}'

# Dynamic disks can be missing from Get-Disk. Verify both inventories and
# identify the system drive explicitly, never by assuming it is disk zero.
function Find-DataDisk {
    $all=@(Get-Disk)
    $devices=@(Get-CimInstance -ClassName Win32_DiskDrive)
    if ($all.Count -ne 2 -or $devices.Count -ne 2) {return}
    $os=Get-Partition -DriveLetter $env:SystemDrive.TrimEnd(':')
    $boot=@($all | Where-Object {$_.Number -eq $os.DiskNumber -and $_.IsBoot})
    $other=@($all | Where-Object {$_.Number -ne $os.DiskNumber})
    if ($boot.Count -ne 1 -or $other.Count -ne 1) {return}
    $d=$other[0]
    if ($d.IsBoot -or $d.IsSystem -or $d.IsClustered -or $d.BootFromDisk -or
        !$d.Path -or $d.Size -ne $size -or $d.Number -notin $devices.Index -or
        $d.BusType -notin @('SCSI','SAS','Virtual','File Backed Virtual')) {return}
    if ($d.IsOffline -and $d.OfflineReason -notin @($null,0,1,'None','Policy')) {return}
    return $d
}

$disk=Find-DataDisk
if (!$disk -and $fresh) {
    Update-HostStorageCache
    $disk=Find-DataDisk
}
if (!$disk) {return $skipped}
$path=$disk.Path
$wasOffline=$disk.IsOffline
if ($wasOffline) {
    Set-Disk -InputObject $disk -IsOffline $false
    $disk=Find-DataDisk
    if (!$disk -or $disk.Path -ne $path -or $disk.IsOffline) {throw 'Data disk changed during online transition'}
}

if ($fresh -and $disk.PartitionStyle -eq 'RAW' -and $disk.NumberOfPartitions -eq 0) {
    if ($disk.IsReadOnly) {
        Set-Disk -InputObject $disk -IsReadOnly $false
    }
    $disk=Find-DataDisk
    if (!$disk -or $disk.Path -ne $path -or $disk.IsReadOnly -or $disk.IsOffline -or
        $disk.PartitionStyle -ne 'RAW' -or $disk.NumberOfPartitions -ne 0 -or
        $disk.HealthStatus -ne 'Healthy') {throw 'New data disk is not blank and writable'}
    $initialized=Initialize-Disk -InputObject $disk -PartitionStyle GPT -PassThru -Confirm:$false
    if ($initialized.Path -ne $path) {throw 'Unexpected initialized disk'}
    $part=New-Partition -InputObject $initialized -UseMaximumSize -AssignDriveLetter
    if ($part.DiskNumber -ne $disk.Number -or $part.IsSystem -or $part.IsBoot) {throw 'Unexpected new partition'}
    Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Data' -Confirm:$false | Out-Null
} else {
    # No existing partition ever reaches Format-Volume. Ignore recovery,
    # reserved, hidden, intentionally unlettered and unsupported volumes.
    $part=$null
    if ($disk.PartitionStyle -in @('GPT','MBR') -and $disk.HealthStatus -eq 'Healthy') {
        $parts=@(Get-Partition -DiskNumber $disk.Number | Where-Object {
            !$_.IsBoot -and !$_.IsSystem -and !$_.IsHidden -and !$_.IsOffline -and
            !$_.IsShadowCopy -and !$_.NoDefaultDriveLetter -and
            ($_.GptType -eq '{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}' -or
             ($disk.PartitionStyle -eq 'MBR' -and [int]$_.MbrType -in @(6,7,11,12,14)))
        })
        if ($parts.Count -eq 1) {
            $volume=Get-Volume -Partition $parts[0] -ErrorAction SilentlyContinue
            if ($volume.HealthStatus -eq 'Healthy' -and $volume.FileSystem -in @('NTFS','ReFS','exFAT','FAT32','FAT')) {
                $part=$parts[0]
            }
        }
    }
    if (!$part) {
        if ($wasOffline) {Set-Disk -InputObject $disk -IsOffline $true}
        return $skipped
    }
    if ([string]$part.DriveLetter -notmatch '^[A-Z]$') {
        Add-PartitionAccessPath -InputObject $part -AssignDriveLetter
    }
}
$mounted=Get-Partition -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber
$verified=Get-Volume -Partition $mounted
if ([string]$mounted.DriveLetter -notmatch '^[A-Z]$' -or
    $verified.DriveLetter -ne $mounted.DriveLetter -or $verified.HealthStatus -ne 'Healthy') {
    throw 'Data volume drive letter verification failed'
}
@{driveLetter=[string]$mounted.DriveLetter} | ConvertTo-Json -Compress
