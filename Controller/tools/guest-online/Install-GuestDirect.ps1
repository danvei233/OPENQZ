# Run on the Hyper-V host. The caller supplies one existing credential via
# stdin, never a process argument, a file, or a deployment manifest.
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$stage='request'
$session=$null
try {
    $r=ConvertFrom-Json ([Console]::In.ReadLine())
    $id=[guid]$r.guid
    $stage='binding'
    $vm=Get-VM -Id $id
    if($vm.State -ne 'Running' -or $vm.Name -cne $r.name){throw 'identity'}
    $nic=@($vm | Get-VMNetworkAdapter | Where-Object {$_.MacAddress -eq $r.mac -and $_.SwitchName -eq 'nat'})
    if($nic.Count -ne 1){throw 'adapter'}
    $stage='package'
    if($r.digest -notmatch '^[0-9a-f]{64}$'){throw 'hash'}
    $archive=Join-Path $PSScriptRoot ('windows-online-'+$r.digest.Substring(0,12)+'.zip')
    if((Get-FileHash -LiteralPath $archive).Hash -ne $r.digest){throw 'package'}
    $stage='direct'
    $secret=ConvertTo-SecureString $r.password -AsPlainText -Force
    $r.password=$null
    $cred=[pscredential]::new('Administrator',$secret)
    $session=New-PSSession -VMId $id -Credential $cred
    $stage='preflight'
    $check=Invoke-Command -Session $session -ScriptBlock {
        $ErrorActionPreference='Stop'
        if(Get-Service -Name openqz-guest-supervisor -ErrorAction SilentlyContinue){return 'existing'}
        if(!(Test-Path "$env:SystemRoot\System32\drivers\hvsocket.sys")){return 'driver'}
        if(![Environment]::Is64BitOperatingSystem){return 'architecture'}
        $global:OQZRoot=$env:ProgramFiles
        if(Test-Path -LiteralPath (Join-Path $env:ProgramFiles 'OpenQZGuest')){return 'existing'}
        if((Get-PSDrive -Name $env:SystemDrive.TrimEnd(':')).Free -lt 256MB){
            $fixed=Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' |
                Where-Object {$_.DeviceID -ne $env:SystemDrive -and $_.FileSystem -eq 'NTFS' -and $_.FreeSpace -gt 1GB} |
                Sort-Object FreeSpace -Descending | Select-Object -First 1
            if(!$fixed){return 'space'}
            $global:OQZRoot=$fixed.DeviceID+'\'
            if(Test-Path -LiteralPath (Join-Path $global:OQZRoot 'OpenQZGuest')){return 'existing'}
        }
        return 'ready'
    }
    if($check -ne 'ready' -or !$r.install){Write-Output $check;return}
    $stage='copy'
    $temp=Invoke-Command -Session $session -ScriptBlock {
        $dir=Join-Path $global:OQZRoot ('OpenQZ.stage.'+[guid]::NewGuid().ToString('N'))
        $acl=New-Object Security.AccessControl.DirectorySecurity
        $acl.SetAccessRuleProtection($true,$false)
        foreach($sid in 'S-1-5-18','S-1-5-32-544'){
            $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
                [Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
        }
        [IO.Directory]::CreateDirectory($dir,$acl).FullName
    }
    Copy-Item -LiteralPath $archive -ToSession $session -Destination "$temp\payload.zip"
    $stage='install'
    Invoke-Command -Session $session -ArgumentList $temp,$r.digest -ScriptBlock {
        param($dir,$digest)
        $ErrorActionPreference='Stop'
        $ProgressPreference='SilentlyContinue'
        $zip=Join-Path $dir 'payload.zip'
        if((Get-FileHash -LiteralPath $zip).Hash -ne $digest){throw 'hash'}
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::ExtractToDirectory($zip,$dir)
        Remove-Item -LiteralPath $zip
        $dest=Join-Path $global:OQZRoot 'OpenQZGuest'
        [IO.Directory]::Move($dir,$dest)
        $supervisor=Join-Path $dest 'guest-supervisor.exe'
        & $supervisor install
        if($LASTEXITCODE){throw 'install'}
        Start-Service openqz-guest-supervisor
        if((Get-Service openqz-guest-supervisor).Status -ne 'Running'){throw 'start'}
        'started'
    }
} catch {
    $result='failed:'+$stage
    if($stage -eq 'direct'){
        # Only emit known status codes. Remoting errors can include input.
        for($err=$_.Exception; $null -ne $err; $err=$err.InnerException){
            if($err -is [Net.Sockets.SocketException] -and $err.ErrorCode -eq 10060){
                $result='direct_timeout'
                break
            }
            if($err.GetType().Name -eq 'PSDirectException' -and
               $err.Message -match '(\u51ed\u636e\u65e0\u6548|invalid credentials|credentials (are|were) invalid)'){
                $result='direct_invalid_credentials'
                break
            }
        }
    }
    Write-Output $result
} finally {
    if($session){Remove-PSSession -Session $session -ErrorAction SilentlyContinue}
    if($secret){$secret.Dispose()}
}
