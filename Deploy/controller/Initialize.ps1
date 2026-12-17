param(
    [string]$Master,
    [switch]$Interactive,
    [switch]$PrepareOnly,
    [switch]$ResumeOnly
)

$ErrorActionPreference = 'Stop'
$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    if (-not $Interactive) { throw 'Run this script in an elevated Windows PowerShell session.' }
    Start-Process "$PSHOME\powershell.exe" -Verb RunAs -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -Interactive"
    return
}

function Set-AdminOwner([string]$Path) {
    & "$env:SystemRoot\System32\icacls.exe" $Path /setowner '*S-1-5-32-544' /Q | Out-Null
    if ($LASTEXITCODE) { throw "Failed to set owner on $Path" }
}

function Initialize-Controller {
    $service = 'openqz-host-controller'
    Get-Service $service | Out-Null
    if ((Get-Service vmms -ErrorAction SilentlyContinue).Status -ne 'Running') { throw 'Start the Hyper-V Virtual Machine Management service first.' }
    Get-VMHost | Out-Null
    $state = Join-Path $PSScriptRoot 'state'
    $identity = Join-Path $state 'identity.json'
    $config = Join-Path $state 'hyperv.json'
    $guest = Join-Path $state 'guest-service.json'
    $pki = Join-Path $state 'pki'
    if (-not (Test-Path -LiteralPath $state)) {
        New-Item -ItemType Directory -Path $state | Out-Null
        & "$env:SystemRoot\System32\icacls.exe" $state /inheritance:r /grant:r '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F' /Q | Out-Null
        if ($LASTEXITCODE) { throw "Failed to protect $state" }
        Set-AdminOwner $state
    }
    # The managed CLI validates the state directory before accessing any secrets.
    $exe = Join-Path $PSScriptRoot 'openqz-controller.exe'
    & $exe managed -home $state -config $config status
    if ($LASTEXITCODE) { throw 'Check the service installation and state directory permissions.' }
    if (-not (Test-Path -LiteralPath $guest)) {
        if (-not (Test-Path -LiteralPath $pki)) {
            & "$PSScriptRoot\openqz-pki.exe" $pki openqz-guest.local
            if ($LASTEXITCODE) { throw 'Failed to generate GuestService credentials.' }
        }
        foreach ($name in 'ca.pem','signing-key.pem','server.pem','server-key.pem') {
            if (-not (Test-Path -LiteralPath (Join-Path $pki $name) -PathType Leaf)) {
                throw "Check the GuestService credentials in $pki."
            }
        }
        [IO.File]::Copy("$PSScriptRoot\guest-service.json", $guest)
        Set-AdminOwner $guest
    }
    if ($PrepareOnly) { return }
    if (-not (Test-Path -LiteralPath $identity)) {
        if ($ResumeOnly) { throw 'This host needs pairing.' }
        if (-not $Master) { $Master = Read-Host 'Master HTTPS origin (https://panel.example.com)' }
        Write-Host 'Enter the six-digit code in the admin panel under Hosts > Add host within 5 minutes.'
        & $exe managed -platform hyperv -home $state -master $Master pair
        if ($LASTEXITCODE) { throw 'Pairing failed. Run setup again to retry.' }
    }
    Set-AdminOwner $identity
    $binding = Get-Content -LiteralPath $identity -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($Master -and ($Master.TrimEnd('/') -cne $binding.origin)) {
        throw 'This host is paired with another origin. Check the address or use managed change-master.'
    }
    if (-not (Test-Path -LiteralPath $config)) {
        $defaults = @{hostId = [long]$binding.binding.hostId; instances = @()} | ConvertTo-Json
        [IO.File]::WriteAllText($config, $defaults, [Text.UTF8Encoding]::new($false))
        Set-AdminOwner $config
    }
    if ((Get-Service $service).Status -ne 'Running') { Start-Service $service }
    Start-Sleep -Seconds 3
    if ((Get-Service $service).Status -ne 'Running') {
        throw 'Controller stopped. Check the Application event log for openqz-host-controller.'
    }
    Set-Service $service -StartupType Automatic
    Write-Host "OpenQZ host $($binding.binding.hostId) started. Check its online status in the admin panel."
}

try {
    [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
    Initialize-Controller
} finally {
    if ($Interactive) { Read-Host 'Press Enter to close' | Out-Null }
}
