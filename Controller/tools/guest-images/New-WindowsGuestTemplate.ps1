# Build a standalone, identity-free Windows template. Publish only after dismount and readback.
[CmdletBinding()]param([Parameter(Mandatory)][string]$Source,[Parameter(Mandatory)][string]$Destination,[Parameter(Mandatory)][string]$Payload)
$ErrorActionPreference='Stop'
foreach($component in 'guest-agent.exe','guest-supervisor.exe'){if(-not [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes((Join-Path $Payload $component))).Contains('enrollment_port')){throw "$component lacks first enrollment; rebuild the pair"}}
$Source=(Resolve-Path -LiteralPath $Source).Path
$Destination=[IO.Path]::GetFullPath($Destination)
if ((Test-Path -LiteralPath $Destination) -or $Source -eq $Destination -or (Get-VHD -Path $Source).ParentPath) {throw 'Expected standalone source and unused destination'}
$dir=Split-Path -Parent $Destination
$stage=Join-Path $dir ('.'+[guid]::NewGuid()+'.building')
New-Item -ItemType Directory -Path $stage|Out-Null
$file=Join-Path $stage 'build.disk';$mount=Join-Path $stage 'os';$hive='OQZ'+[guid]::NewGuid().ToString('N');$loaded=$false;$attached=$false;$access=$false
try {
 Copy-Item -LiteralPath $Source -Destination $file
 # Hyper-V requires a recognized extension; staging is outside configured media roots.
 $diskfile=Join-Path $stage 'build.vhdx';Move-Item -LiteralPath $file -Destination $diskfile
 New-Item -ItemType Directory -Path $mount|Out-Null
 $v=Mount-VHD -Path $diskfile -NoDriveLetter -PassThru;$attached=$true;$disk=$v|Get-Disk
 $os=@($disk|Get-Partition|Where-Object {$vol=$_|Get-Volume -ErrorAction SilentlyContinue;$vol -and $vol.Path -and (Test-Path -LiteralPath ($vol.Path+'Windows\System32\config\SYSTEM'))});if($os.Count -ne 1){throw 'Expected one Windows system partition'}
 Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $os[0].PartitionNumber -AccessPath $mount;$access=$true
 $target=Join-Path $mount 'Program Files\OpenQZGuest';if(Test-Path -LiteralPath $target){throw 'Existing agent workspace requires inspection'};New-Item -ItemType Directory -Path $target|Out-Null
 New-Item -ItemType Directory -Path (Join-Path $target 'files') | Out-Null
 foreach($name in 'guest-agent.exe','guest-supervisor.exe','guest.toml'){Copy-Item -LiteralPath (Join-Path $Payload $name) -Destination $target;if((Get-FileHash -LiteralPath (Join-Path $target $name)).Hash -ne (Get-FileHash -LiteralPath (Join-Path $Payload $name)).Hash){throw 'Payload hash mismatch'}}
 & reg.exe load "HKLM\$hive" (Join-Path $mount 'Windows\System32\config\SYSTEM')|Out-Null;if($LASTEXITCODE){throw 'Offline hive load failed'};$loaded=$true
 $sel=Get-ItemProperty -LiteralPath "Registry::HKEY_LOCAL_MACHINE\$hive\Select";foreach($idx in @($sel.Current,$sel.Default)|Sort-Object -Unique){$base="Registry::HKEY_LOCAL_MACHINE\$hive\ControlSet{0:D3}\Services" -f [int]$idx;$key=Join-Path $base 'openqz-guest-supervisor';if(Test-Path -LiteralPath $key){throw 'Existing supervisor service requires inspection'};New-Item -Path $key|Out-Null;foreach($kv in @{Start=2;Type=16;ErrorControl=1}.GetEnumerator()){New-ItemProperty -LiteralPath $key -Name $kv.Key -PropertyType DWord -Value $kv.Value|Out-Null}; New-ItemProperty -LiteralPath $key -Name ImagePath -PropertyType ExpandString -Value '"%SystemDrive%\Program Files\OpenQZGuest\guest-supervisor.exe"'|Out-Null;New-ItemProperty -LiteralPath $key -Name ObjectName -PropertyType String -Value LocalSystem|Out-Null;New-ItemProperty -LiteralPath $key -Name DisplayName -PropertyType String -Value 'OpenQZ Guest Supervisor'|Out-Null;if((Get-ItemProperty -LiteralPath $key).Start -ne 2){throw 'Service readback failed'}}
}finally{if($loaded){[gc]::Collect();[gc]::WaitForPendingFinalizers(); & reg.exe unload "HKLM\$hive"|Out-Null;if($LASTEXITCODE){throw 'Offline hive unload failed'}};if($access){Remove-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $os[0].PartitionNumber -AccessPath $mount};if($attached){Dismount-VHD -Path $diskfile}}
if(!(Test-VHD -Path $diskfile)){throw 'VHD validation failed'};Move-Item -LiteralPath $diskfile -Destination $Destination
