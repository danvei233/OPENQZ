$ErrorActionPreference = 'Stop'
$letter = $env:SystemDrive.TrimEnd(':')
$part = Get-Partition -DriveLetter $letter
$volume = Get-Volume -DriveLetter $letter
if (!$part.IsBoot -or $volume.FileSystem -ne 'NTFS' -or $volume.HealthStatus -ne 'Healthy') {
    throw 'Expected a healthy NTFS Windows boot volume'
}
$before = $volume.Size
$limit = Get-PartitionSupportedSize -DriveLetter $letter
if ($limit.SizeMax -gt ($part.Size + 1MB)) {
    Resize-Partition -DriveLetter $letter -Size $limit.SizeMax -Confirm:$false
} elseif ((Get-Disk -Number $part.DiskNumber).LargestFreeExtent -gt 16MB) {
    throw 'No adjacent free space after the Windows volume; check recovery partitions'
}
$after = (Get-Volume -DriveLetter $letter).Size
if ($after -lt $before -or ($limit.SizeMax -gt ($part.Size + 1MB) -and $after -eq $before)) {
    throw 'Windows volume size verification failed'
}
@{beforeBytes=$before;afterBytes=$after} | ConvertTo-Json -Compress
