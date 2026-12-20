[CmdletBinding()]param(
    [Parameter(Mandatory)][ValidateSet('linux','windows')][string]$OS,
    [Parameter(Mandatory)][string]$Source,
    [Parameter(Mandatory)][string]$Destination,
    [Parameter(Mandatory)][ValidateSet(1,2)][int]$Generation,
    [Parameter(Mandatory)][ValidateScript({$_.Trim() -and $_ -notmatch '\p{Cc}'})][string]$DisplayName,
    [Parameter(Mandatory)][Alias('Fingerprint')][ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._+-]*\z')][string]$SystemId
)
$ErrorActionPreference='Stop';$Source=(Resolve-Path -LiteralPath $Source).Path;$Destination=[IO.Path]::GetFullPath($Destination);$targetDir=Split-Path -Parent $Destination
if(!(Test-Path -LiteralPath $targetDir -PathType Container)){throw 'Create the output directory first'}
if((Test-Path -LiteralPath $Destination) -or (Test-Path -LiteralPath "$Destination.meta.json")){throw 'Destination already exists'}
$metadata = if(Test-Path -LiteralPath "$Source.meta.json"){Get-Content -LiteralPath "$Source.meta.json" -Encoding UTF8 -Raw | ConvertFrom-Json}else{[pscustomobject]@{}}
if($metadata -isnot [pscustomobject]){throw 'Source metadata must be a JSON object'}
$metadata.PSObject.Properties.Remove('fingerprint')
$metadata | Add-Member -MemberType NoteProperty -Name systemId -Value $SystemId -Force
$metadata | Add-Member -MemberType NoteProperty -Name displayName -Value $DisplayName.Trim() -Force
$metadata | Add-Member -MemberType NoteProperty -Name guestOs -Value $OS.ToLowerInvariant() -Force
$metadata | Add-Member -MemberType NoteProperty -Name generation -Value $Generation -Force
$artifacts=Join-Path $PSScriptRoot 'artifacts';$sum=Get-Content (Join-Path $artifacts 'hashes.json') -Raw|ConvertFrom-Json
$files=if($OS -eq 'windows'){@('windows/guest-agent.exe','windows/guest-supervisor.exe','windows/guest.toml')}else{@('helper.iso')}
foreach($f in $files){if((Get-FileHash -LiteralPath (Join-Path $artifacts $f)).Hash -ne $sum.$f){throw "Artifact hash mismatch: $f"}}
if($OS -eq 'windows'){& (Join-Path $PSScriptRoot 'New-WindowsGuestTemplate.ps1') -Source $Source -Destination $Destination -Payload (Join-Path $artifacts 'windows')}else{& (Join-Path $PSScriptRoot 'New-LinuxGuestTemplate.ps1') -Source $Source -Destination $Destination -Helper (Join-Path $artifacts 'helper.iso')}
$metadata | Add-Member -MemberType NoteProperty -Name virtualSize -Value (Get-VHD -Path $Destination).Size -Force
[IO.File]::WriteAllText("$Destination.meta.json",($metadata | ConvertTo-Json -Depth 100),[Text.UTF8Encoding]::new($false))
