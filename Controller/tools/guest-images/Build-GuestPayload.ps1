param([Parameter(Mandatory)][string]$OutputDirectory)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Force -Path $root | Out-Null
$oldOS = $env:GOOS
$oldArch = $env:GOARCH
$oldCGO = $env:CGO_ENABLED
Push-Location (Join-Path $PSScriptRoot '..\..\guest')
try {
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    foreach ($platform in 'linux','windows') {
        $env:GOOS = $platform
        $transport = if ($platform -eq 'windows') { 'hyperv' } else { 'vsock' }
        $remotePort = if ($platform -eq 'windows') { 3389 } else { 22 }
        $fileRoot = if ($platform -eq 'windows') { 'C:/Program Files/OpenQZGuest/files' } else { '/opt/openqz-guest/files' }
        @("transport = `"$transport`"", 'control_port = 47123', 'enrollment_port = 47126', 'rescue_port = 47124',
          "file_root = `"$fileRoot`"", 'file_port = 47125',
          "rescue_ports = [$remotePort, 80, 443]", 'allow_exec = true', 'allow_terminal = true') |
            Set-Content -Encoding ASCII -LiteralPath (Join-Path $root "$platform-guest.toml")
        $suffix = if ($platform -eq 'windows') { '.exe' } else { '' }
        foreach ($component in 'guest-agent','guest-supervisor') {
            $path = Join-Path $root "$platform-$component$suffix"
            & go build -trimpath -o $path "./cmd/$component"
            if ($LASTEXITCODE) { throw "Failed to build $platform/$component" }
            Get-FileHash -Algorithm SHA256 -LiteralPath $path
        }
    }
} finally {
    Pop-Location
    $env:GOOS = $oldOS
    $env:GOARCH = $oldArch
    $env:CGO_ENABLED = $oldCGO
}
