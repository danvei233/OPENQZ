[CmdletBinding()]param([Parameter(Mandatory)][ValidateSet('linux','windows')][string]$OS,[Parameter(Mandatory)][string]$Source,[Parameter(Mandatory)][string]$Destination,[ValidateSet(0,1,2)][int]$Generation=0)
$ErrorActionPreference='Stop';$Source=(Resolve-Path -LiteralPath $Source).Path;$Destination=[IO.Path]::GetFullPath($Destination);$targetDir=Split-Path -Parent $Destination
if(!(Test-Path -LiteralPath $targetDir -PathType Container)){throw 'Create the output directory first'}
if((Test-Path -LiteralPath $Destination) -or (Test-Path -LiteralPath "$Destination.meta.json")){throw 'Destination already exists'}
$artifacts=Join-Path $PSScriptRoot 'artifacts';$sum=Get-Content (Join-Path $artifacts 'hashes.json') -Raw|ConvertFrom-Json
$files=if($OS -eq 'windows'){@('windows/guest-agent.exe','windows/guest-supervisor.exe','windows/guest.toml')}else{@('helper.iso')}
foreach($f in $files){if((Get-FileHash -LiteralPath (Join-Path $artifacts $f)).Hash -ne $sum.$f){throw "Artifact hash mismatch: $f"}}
if($OS -eq 'windows'){& (Join-Path $PSScriptRoot 'New-WindowsGuestTemplate.ps1') -Source $Source -Destination $Destination -Payload (Join-Path $artifacts 'windows')}else{& (Join-Path $PSScriptRoot 'New-LinuxGuestTemplate.ps1') -Source $Source -Destination $Destination -Helper (Join-Path $artifacts 'helper.iso')}
$metadata = if(Test-Path -LiteralPath "$Source.meta.json"){Get-Content -LiteralPath "$Source.meta.json" -Encoding UTF8 -Raw | ConvertFrom-Json}else{[pscustomobject]@{}}
$metadata | Add-Member -MemberType NoteProperty -Name guestOs -Value $OS -Force
$metadata | Add-Member -MemberType NoteProperty -Name virtualSize -Value (Get-VHD -Path $Destination).Size -Force
if($Generation){$metadata | Add-Member -MemberType NoteProperty -Name generation -Value $Generation -Force}
[IO.File]::WriteAllText("$Destination.meta.json",($metadata | ConvertTo-Json -Depth 12),[Text.UTF8Encoding]::new($false))
