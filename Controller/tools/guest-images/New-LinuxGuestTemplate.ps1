param([Parameter(Mandatory)][string]$Source,[Parameter(Mandatory)][string]$Destination,[Parameter(Mandatory)][string]$Helper)
$ErrorActionPreference='Stop';$Source=(Resolve-Path -LiteralPath $Source).Path;$Helper=(Resolve-Path -LiteralPath $Helper).Path;$Destination=[IO.Path]::GetFullPath($Destination);if(Test-Path -LiteralPath $Destination){throw 'Destination exists'};if((Get-VHD -Path $Source).ParentPath){throw 'Expected standalone source'}
$id=[guid]::NewGuid().ToString('N');$name='OpenQZ-offline-build-'+$id;$dir=Join-Path (Split-Path -Parent $Destination) ($id+'.building');New-Item -ItemType Directory -Path $dir|Out-Null;$copy=Join-Path $dir 'build.vhdx';Copy-Item -LiteralPath $Source -Destination $copy
$vm=New-VM -Name $name -Path $dir -Generation 1 -NoVHD -MemoryStartupBytes 1GB;$pipe=$null;$reader=$null;$ok=$false
try{
 $vm|Set-VM -AutomaticCheckpointsEnabled $false -CheckpointType Disabled|Out-Null;$vm|Get-VMNetworkAdapter|Remove-VMNetworkAdapter;$vm|Add-VMHardDiskDrive -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -Path $copy
 $dvd=@($vm|Get-VMDvdDrive);if($dvd.Count){$dvd[0]|Set-VMDvdDrive -Path $Helper}else{$vm|Add-VMDvdDrive -Path $Helper};$vm|Set-VMBios -StartupOrder CD,IDE,LegacyNetworkAdapter,Floppy
 $vm|Set-VMComPort -Number 1 -Path "\\.\pipe\$name";$vm|Start-VM|Out-Null
 $pipe=[IO.Pipes.NamedPipeClientStream]::new('.',$name,[IO.Pipes.PipeDirection]::InOut);$pipe.Connect(30000);$reader=[IO.StreamReader]::new($pipe);$limit=[datetime]::UtcNow.AddMinutes(4)
 while([datetime]::UtcNow -lt $limit){$line=$reader.ReadLineAsync();$ms=[int][math]::Max(1,($limit-[datetime]::UtcNow).TotalMilliseconds);if(!$line.Wait($ms)){break};$text=$line.Result;if($null -eq $text){break};[IO.File]::AppendAllText((Join-Path $dir 'console.txt'),$text+"`n");if($text -match 'OPENQZ VERIFIED'){$ok=$true;break};if($text -match 'OPENQZ FAILED'){throw $text}}
 if(!$ok){throw 'No installation readback from offline helper'}
}finally{if($reader){$reader.Dispose()};if($pipe){$pipe.Dispose()};$own=Get-VM -Id $vm.Id;if($own.Name -ne $name){throw 'Helper identity mismatch'};for($i=0;$i -lt 15 -and $own.State -ne 'Off';$i++){Start-Sleep -Seconds 1;$own=Get-VM -Id $vm.Id};if($own.State -ne 'Off'){try{$own|Stop-VM -TurnOff -Force -ErrorAction Stop}catch{if((Get-VM -Id $own.Id).State -ne 'Off'){throw}}};Get-VM -Id $own.Id|Remove-VM -Force}
if(!(Test-VHD -Path $copy)){throw 'VHD validation failed'};Move-Item -LiteralPath $copy -Destination $Destination
