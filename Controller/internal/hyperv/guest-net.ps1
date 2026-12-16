$ErrorActionPreference='Stop';[Console]::InputEncoding=[Text.UTF8Encoding]::new($false)
$p=[Console]::In.ReadToEnd()|ConvertFrom-Json
$n=@(Get-NetAdapter -IncludeHidden|Where-Object {($_.MacAddress -replace '-','') -eq $p.mac})
if($n.Count -ne 1){throw 'Guest MAC is missing or ambiguous'}
$i=$n[0].ifIndex
Set-NetIPInterface -InterfaceIndex $i -AddressFamily IPv4 -Dhcp Disabled
$old=@(Get-NetIPAddress -InterfaceIndex $i -AddressFamily IPv4 -ErrorAction SilentlyContinue|Where-Object { $_.PrefixOrigin -in @('Manual','Dhcp') -and ($_.IPAddress -ne $p.address -or $_.PrefixLength -ne $p.prefix) })
foreach($a in $old){Remove-NetIPAddress -InputObject $a -Confirm:$false}
if(-not @(Get-NetIPAddress -InterfaceIndex $i -AddressFamily IPv4 -ErrorAction SilentlyContinue|Where-Object {$_.IPAddress -eq $p.address -and $_.PrefixLength -eq $p.prefix}).Count){New-NetIPAddress -InterfaceIndex $i -AddressFamily IPv4 -IPAddress $p.address -PrefixLength $p.prefix|Out-Null}
$prefix='0.0.0.0/0'
foreach($route in @(Get-NetRoute -InterfaceIndex $i -AddressFamily IPv4 -DestinationPrefix $prefix -ErrorAction SilentlyContinue|Where-Object NextHop -ne $p.gateway)){Remove-NetRoute -InputObject $route -Confirm:$false}
if($p.gateway -and -not @(Get-NetRoute -InterfaceIndex $i -AddressFamily IPv4 -DestinationPrefix $prefix -ErrorAction SilentlyContinue|Where-Object NextHop -eq $p.gateway).Count){New-NetRoute -InterfaceIndex $i -DestinationPrefix $prefix -NextHop $p.gateway|Out-Null}
if(@($p.dns).Count -and $p.dns){Set-DnsClientServerAddress -InterfaceIndex $i -ServerAddresses ([string[]]$p.dns)}else{Set-DnsClientServerAddress -InterfaceIndex $i -ResetServerAddresses}
$a=@(Get-NetIPAddress -InterfaceIndex $i -AddressFamily IPv4|Where-Object {$_.IPAddress -eq $p.address -and $_.PrefixLength -eq $p.prefix}); if($a.Count -ne 1 -or $a[0].AddressState -eq 'Duplicate'){throw 'Guest IPv4 readback failed'}
$gateways=@(Get-NetRoute -InterfaceIndex $i -AddressFamily IPv4 -DestinationPrefix $prefix -ErrorAction SilentlyContinue | ForEach-Object NextHop)
if (($p.gateway -and ($gateways.Count -ne 1 -or $gateways[0] -ne $p.gateway)) -or (-not $p.gateway -and $gateways.Count)){throw 'Guest IPv4 default route readback failed'}
$actualDNS=@((Get-DnsClientServerAddress -InterfaceIndex $i -AddressFamily IPv4).ServerAddresses)
if (($actualDNS -join ',') -ne ($p.dns -join ',')){throw 'Guest IPv4 DNS readback failed'}
[pscustomobject]@{mac=$p.mac;address=$a[0].IPAddress;prefix=$a[0].PrefixLength;gateway=($gateways -join ',');dns=$actualDNS}|ConvertTo-Json -Compress
