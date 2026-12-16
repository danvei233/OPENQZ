$ErrorActionPreference='Stop';[Console]::InputEncoding=[Text.UTF8Encoding]::new($false)
$p=[Console]::In.ReadToEnd()|ConvertFrom-Json
$u=Get-LocalUser -Name $p.username; if($u.Name -ne $p.username){throw 'Local account identity mismatch'}
$secure=ConvertTo-SecureString $p.password -AsPlainText -Force
try {Set-LocalUser -InputObject $u -Password $secure} finally {$secure.Dispose();$p.password=$null}
'{"changed":true}'
