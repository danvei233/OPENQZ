$ErrorActionPreference='Stop'; $WarningPreference='SilentlyContinue'; $ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
try {
 $req=[Console]::In.ReadToEnd() | ConvertFrom-Json; $p=$req.params
 Import-Module Hyper-V -ErrorAction Stop
 function NICBandwidth($adapter) {
   if($null -ne $adapter.BandwidthSetting.MaximumBandwidth){return $adapter.BandwidthSetting.MaximumBandwidth}
   $adapter.MaximumBandwidth
 }
 function HyperVAvailableMemory {
   # The Hyper-V balancer reports MiB available for VM startup, excluding host reserves.
   try {
     $rows=@(Get-CimInstance -ClassName Win32_PerfFormattedData_BalancerStats_HyperVDynamicMemoryBalancer -ErrorAction Stop)
     if($rows.Count -gt 1){$rows=@($rows|Where-Object Name -eq 'System Balancer')}
     if($rows.Count -eq 1 -and $null -ne $rows[0].AvailableMemory){
       # WMI exposes negative headroom as a wrapped 32-bit MiB counter.
       $mib=[int64]$rows[0].AvailableMemory
       if($mib -le 0 -or $mib -gt [int32]::MaxValue){return [uint64]0}
       return [uint64]$mib*1MB
     }
   } catch {return $null}
 }
 function VMInfo($vm) {
   $disk=@($vm | Get-VMHardDiskDrive | ForEach-Object {
     $size=$null; $used=$null; $parent=$null
     if ($_.Path) { $vhd=Get-VHD -Path $_.Path -ErrorAction Stop; $size=$vhd.Size; $used=$vhd.FileSize; $parent=$vhd.ParentPath }
     [pscustomobject]@{controller=([string]$_.ControllerType).ToUpperInvariant();number=$_.ControllerNumber;location=$_.ControllerLocation;path=$_.Path;size=$size;fileSize=$used;parent=$parent;maximumIops=$_.MaximumIOPS;minimumIops=$_.MinimumIOPS}
   })
   [pscustomobject]@{guid=[string]$vm.Id; name=$vm.Name; generation=$vm.Generation; state=[string]$vm.State; cpu=$vm.ProcessorCount; cpuUsage=$vm.CPUUsage; memory=$vm.MemoryStartup; assigned=$vm.MemoryAssigned; dynamicMemory=$vm.DynamicMemoryEnabled; uptime=$vm.Uptime.TotalSeconds; disks=$disk; nics=@($vm | Get-VMNetworkAdapter | ForEach-Object {[pscustomobject]@{mac=$_.MacAddress;switch=$_.SwitchName;egress=(NICBandwidth $_);static=[bool](-not $_.DynamicMacAddressEnabled);addresses=@($_.IPAddresses)}}); dvds=@($vm|Get-VMDvdDrive|ForEach-Object{[pscustomobject]@{controller=([string]$_.ControllerType).ToUpperInvariant();number=$_.ControllerNumber;location=$_.ControllerLocation;path=$_.Path}}); boot=@(if($vm.Generation -eq 1){($vm|Get-VMBios).StartupOrder|ForEach-Object{[string]$_}}else{($vm|Get-VMFirmware).BootOrder|ForEach-Object{[string]$_.BootType}})}
 }
 function MatchDisk($vm,$slot){
   $m=@($vm|Get-VMHardDiskDrive|Where-Object{[string]$_.ControllerType -eq $slot.controller -and $_.ControllerNumber -eq $slot.number -and $_.ControllerLocation -eq $slot.location}); if($m.Count -ne 1){throw 'The configured Hyper-V disk slot is missing or ambiguous'}; $m[0]
 }
 function MatchNIC($vm,$mac){
   $m=@($vm|Get-VMNetworkAdapter|Where-Object{$_.MacAddress -eq $mac}); if($m.Count -ne 1){throw 'The configured Hyper-V MAC is missing or ambiguous'}; $m[0]
 }
 function NeedOff($vm){if ($vm.State -ne 'Off'){throw "VM must be off; state: $($vm.State)"}}
 function GracefulOff($vm) {
   $namespace='root/virtualization/v2'; $guid=[string]$vm.Id
   $c=@(Get-CimInstance -Namespace $namespace -ClassName Msvm_ShutdownComponent -Filter "SystemName='$guid'")
   if($c.Count -ne 1){throw 'Hyper-V guest shutdown integration service is unavailable'}
   $response=Invoke-CimMethod -InputObject $c[0] -MethodName InitiateShutdown -Arguments @{Force=$false;Reason='OpenQZ requested guest shutdown'}
   if($response.ReturnValue -ne 0){throw "Hyper-V guest shutdown service returned $($response.ReturnValue); status: $($c[0].StatusDescriptions -join ', ')"}
   $until=[DateTime]::UtcNow.AddSeconds(90)
   do {
      $a=Get-VM -Id $vm.Id; if($a.State -eq 'Off'){return}
      Start-Sleep -Milliseconds 500
   } while ([DateTime]::UtcNow -lt $until)
   throw "Hyper-V guest did not shut down within 90 seconds; observed state: $($a.State)"
 }
 function SnapshotRows($vm){ @($vm|Get-VMSnapshot|ForEach-Object{[pscustomobject]@{guid=[string]$_.Id;name=$_.Name;created=$_.CreationTime.ToUniversalTime().ToString('o')}}) }
 function Checkpoint($vm,$id){ $s=@($vm|Get-VMSnapshot|Where-Object Id -eq ([guid]$id));if($s.Count -ne 1){throw 'The configured checkpoint is missing or ambiguous'};$s[0] }
 function Inside($root,$child) {
   $a=[IO.Path]::GetFullPath($root).TrimEnd('\')+'\'
   [IO.Path]::GetFullPath($child).StartsWith($a,[StringComparison]::OrdinalIgnoreCase)
 }
 function NoLinks($path) {
   $item=Get-Item -LiteralPath $path -Force
   while($item) {
     if(($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0){throw "Reparse point in managed storage path: $($item.FullName)"}
     $item=$item.Parent
   }
 }
 # A static import has no OpenQZ allocation directory. Recheck the exact
 # attachments on both preflight and execution; never recurse into the folder.
 function CheckImportedVM($p) {
   $id=[guid]$p.vmId
   $machine=Get-VM -ErrorAction Stop | Where-Object {$_.Id -eq $id}
   $disks=@($p.importedDisks)
   if(!$disks.Count -or !$p.importedName){throw 'Missing imported disk inventory'}
   if(!$machine){
     foreach($d in $disks){
       if(Test-Path -LiteralPath $d.path){throw 'Imported VM missing but a disk still exists; verify disk ownership'}
     }
     return
   }
   if($machine.Name -ne $p.importedName){throw 'Imported VM name changed'}
   if(Get-VMSnapshot -VM $machine -ErrorAction Stop){throw 'Imported VM has checkpoints; merge them before removal'}
   $all=@(Get-VMHardDiskDrive -VMName '*' -ErrorAction Stop)
   if(@($all|Where-Object {$_.VMId -eq $id}).Count -ne $disks.Count){throw 'Imported disk count changed'}
   foreach($d in $disks){
     $file=[IO.Path]::GetFullPath($d.path)
     $owners=@($all|Where-Object {$_.Path -and [IO.Path]::GetFullPath($_.Path) -eq $file})
     if($owners.Count -ne 1 -or $owners[0].VMId -ne $id -or [string]$owners[0].ControllerType -ne $d.controller -or $owners[0].ControllerNumber -ne $d.number -or $owners[0].ControllerLocation -ne $d.location){throw 'Imported disk is shared or its attachment changed'}
     NoLinks ([IO.Path]::GetDirectoryName($file))
     NoLinks $file
     $vhd=Get-VHD -Path $file -ErrorAction Stop
     if(!$vhd -or $vhd.ParentPath){throw 'Imported disk has an unresolved parent'}
   }
   return $machine
 }
 function ResourceRoot($p,$create,$data=$false) {
   $path=if($data){$p.dataLocation}else{$p.location}
   if($data -and -not $path){return $null}
   $location=[IO.Path]::GetFullPath([string]$path)
   $expected=Join-Path $location ("openqz-"+$p.hostId+"-"+$p.instanceId)
   if(-not $data -and -not [string]::Equals($expected,[IO.Path]::GetFullPath([string]$p.directory),[StringComparison]::OrdinalIgnoreCase)){throw 'Owned storage directory does not match resource record'}
   NoLinks $location
   $marker=Join-Path $expected '.openqz-owner.json'
   $created=$false
   if(-not(Test-Path -LiteralPath $expected)){
     if(-not $create){return $null}
     New-Item -ItemType Directory -Path $expected -ErrorAction Stop|Out-Null
     $created=$true
     $identity=[pscustomobject]@{hostId=$p.hostId;instanceId=$p.instanceId;vmId='';dataRoot=$data}
     [IO.File]::WriteAllText($marker,($identity|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
   }
   NoLinks $expected
   NoLinks $marker
   $owner=Get-Content -LiteralPath $marker -Raw|ConvertFrom-Json
   if($owner.hostId -ne $p.hostId -or $owner.instanceId -ne $p.instanceId -or [bool]$owner.dataRoot -ne $data){throw 'Storage ownership marker differs from resource record'}
   [pscustomobject]@{directory=$expected;marker=$marker;owner=$owner;created=$created}
 }
 function OwnedVM($root,$requested) {
   if(-not $root){
     if($requested -and (Get-VM -Id ([guid]$requested) -ErrorAction SilentlyContinue)){throw 'Recorded VM still exists while its ownership directory is missing'}
     return $null
   }
   $id=[string]$root.owner.vmId
   if($requested -and $id -and $requested -ne $id){throw 'Recorded native VM GUID differs from storage marker'}
   $found=@()
   if($id){$found=@(Get-VM -Id ([guid]$id) -ErrorAction SilentlyContinue)}
   else {$found=@(Get-VM|Where-Object{Inside $root.directory $_.ConfigurationLocation})}
   if($found.Count -gt 1){throw 'Multiple virtual machines use the recorded resource directory'}
   if($found.Count -eq 0){return $null}
   if(-not(Inside $root.directory $found[0].ConfigurationLocation)){throw 'VM configuration is outside its recorded resource directory'}
   $found[0]
 }
 function StorageChildren($directory) {
   NoLinks $directory
   $children=@(Get-ChildItem -LiteralPath $directory -Recurse -Force)
   if(@($children|Where-Object{($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0}).Count){throw 'Reparse point inside recorded resource directory'}
   $children
 }
 function CheckOwnedStorage($root,$dataRoot,$machine) {
   foreach($item in @($root,$dataRoot)){
     if($item){StorageChildren $item.directory | Out-Null}
   }
   if($machine){
     foreach($disk in @($machine|Get-VMHardDiskDrive)){
       if(Inside $root.directory $disk.Path){continue}
       if($dataRoot -and (Inside $dataRoot.directory $disk.Path)){continue}
       throw "Attached disk is outside the owned resource directory: $($disk.Path)"
     }
   }
 }
 function RemoveOwnedStorage($root,$dataRoot) {
   # Keep the VM marker until the data directory is gone so cleanup can resume.
   foreach($item in @($dataRoot,$root)){
     if(-not $item){continue}
     Remove-Item -LiteralPath $item.directory -Recurse -Force
     if(Test-Path -LiteralPath $item.directory){throw 'Owned storage remains after deletion'}
   }
 }
 function UndoNewVM($p,$id) {
   $root=ResourceRoot $p $false
   if(-not $root -or -not $id -or $root.owner.vmId -ne [string]$id){throw 'Cannot verify new VM ownership for cleanup'}
   $machine=OwnedVM $root $id
   if(-not $machine){throw 'Cannot verify new VM for cleanup'}
   NeedOff $machine
   $dataRoot=ResourceRoot $p $false $true
   CheckOwnedStorage $root $dataRoot $machine
   $machine|Remove-VM -Force|Out-Null
   if(Get-VM -Id $id -ErrorAction SilentlyContinue){throw 'New VM is still registered'}
   RemoveOwnedStorage $root $dataRoot
 }
 if($req.op -notin @('host','list','states','network.switches','network.host','storage.inventory','storage.discover','storage.inspect','host.process.list','host.process.stop','host.task.data','host.shell','instance.create','instance.delete','instance.delete.check')) { $vm=Get-VM -Id ([guid]$p.vmId);if ($vm.Id -ne [guid]$p.vmId){throw 'VM identity mismatch'} }
 $result=switch($req.op){
  'host.task.data' {
   $rows=@(switch($p.view){
    'processes' {Get-Process | ForEach-Object {
     $beg=$null;try{$beg=$_.StartTime.ToUniversalTime().ToString('o')}catch{}
     [pscustomobject]@{name=$_.ProcessName;pid=$_.Id;memory=$_.WorkingSet64;cpu=$_.CPU;threads=$_.Threads.Count;handles=$_.HandleCount;start=$beg}
    }}
    'performance' {
      $os=Get-CimInstance Win32_OperatingSystem;$proc=@(Get-CimInstance Win32_Processor)
      $disk=Get-CimInstance Win32_PerfFormattedData_PerfDisk_PhysicalDisk -Filter "Name='_Total'" -ErrorAction SilentlyContinue
      $adapter=@(Get-CimInstance Win32_PerfFormattedData_Tcpip_NetworkInterface -ErrorAction SilentlyContinue)
      [pscustomobject]@{name=$env:COMPUTERNAME;model=$proc[0].Name;cores=($proc|Measure-Object NumberOfLogicalProcessors -Sum).Sum;cpu=($proc|Measure-Object LoadPercentage -Average).Average;total=[int64]$os.TotalVisibleMemorySize*1024;free=[int64]$os.FreePhysicalMemory*1024;boot=$os.LastBootUpTime.ToUniversalTime().ToString('o');disk=$disk.DiskBytesPersec;net=($adapter|Measure-Object BytesTotalPersec -Sum).Sum}
    }
    'services' {Get-CimInstance Win32_Service|Select-Object @{n='name';e={$_.Name}},DisplayName,State,StartMode,ProcessId}
    'startup' {Get-CimInstance Win32_StartupCommand|Select-Object Name,Location,User}
    'connections' {
      Get-NetTCPConnection|Select-Object @{n='protocol';e={'TCP'}},LocalAddress,LocalPort,RemoteAddress,RemotePort,@{n='state';e={[string]$_.State}},OwningProcess
      Get-NetUDPEndpoint|Select-Object @{n='protocol';e={'UDP'}},LocalAddress,LocalPort,OwningProcess
    }
    'hardware' {
      Get-CimInstance Win32_Processor|ForEach-Object{[pscustomobject]@{kind='处理器';name=$_.Name;detail="$($_.NumberOfCores) 核 / $($_.NumberOfLogicalProcessors) 线程"}}
      Get-CimInstance Win32_PhysicalMemory|ForEach-Object{[pscustomobject]@{kind='内存';name=$_.DeviceLocator;detail="$([math]::Round($_.Capacity/1GB,1)) GiB · $($_.Speed) MHz"}}
      Get-CimInstance Win32_DiskDrive|ForEach-Object{[pscustomobject]@{kind='磁盘';name=$_.Model;detail="$([math]::Round($_.Size/1GB,1)) GiB"}}
      Get-NetAdapter|ForEach-Object{[pscustomobject]@{kind='网卡';name=$_.Name;detail="$($_.InterfaceDescription) · $($_.LinkSpeed)"}}
      Get-CimInstance Win32_VideoController|ForEach-Object{[pscustomobject]@{kind='显示适配器';name=$_.Name;detail=$_.DriverVersion}}
    }
    default {throw 'Unknown task view'}
   });[pscustomobject]@{rows=$rows}
  }
  'host.process.list' {
   @(Get-Process | ForEach-Object {
     try {
       [pscustomobject]@{
         processId=$_.Id
         name=$_.ProcessName
         cpuSeconds=[double]($_.CPU)
         memoryBytes=[uint64]$_.WorkingSet64
         threads=$_.Threads.Count
         handles=$_.HandleCount
         startTime=$_.StartTime.ToUniversalTime().ToString('o')
       }
     } catch {}
   } | Sort-Object @{Expression='cpuSeconds';Descending=$true})
  }
  'host.process.stop' {
   $process=Get-Process -Id ([int]$p.processId) -ErrorAction Stop
   $observedStart=$process.StartTime.ToUniversalTime().ToString('o')
   if($observedStart -ne [string]$p.startTime){throw 'The selected process has exited or its PID has been reused'}
   Stop-Process -Id $process.Id -Force -ErrorAction Stop
   [pscustomobject]@{processId=$process.Id;stopped=$true}
  }
  'host.shell' {
   $command=[string]$p.command
   if([string]::IsNullOrWhiteSpace($command) -or $command.Length -gt 8192){throw 'PowerShell command must contain 1 to 8192 characters'}
   try {
     $output=(Invoke-Expression -Command $command 2>&1 | Out-String -Width 240)
     [pscustomobject]@{output=$output}
   } catch {
     [pscustomobject]@{output=($_ | Out-String -Width 240);error=$true}
   }
  }
  'network.switches' { ,@(Get-VMSwitch | Sort-Object Name | ForEach-Object {[pscustomobject]@{name=$_.Name;type=[string]$_.SwitchType;netAdapterName=$_.NetAdapterInterfaceDescription}}) }
  'network.host' {
   ,@(Get-NetIPConfiguration | ForEach-Object {
    [pscustomobject]@{
     name=$_.InterfaceAlias
     description=$_.InterfaceDescription
     ipv4=@($_.IPv4Address | ForEach-Object {"$($_.IPAddress)/$($_.PrefixLength)"})
     ipv6=@($_.IPv6Address | ForEach-Object {"$($_.IPAddress)/$($_.PrefixLength)"})
     gateway=@($_.IPv4DefaultGateway.NextHop)
     dns=@($_.DNSServer.ServerAddresses)
    }
   })
  }
  'storage.discover' {
   $known=@{
    host_backup='backup';backup='backup';Snapshots='snapshot';snapshot='snapshot'
    system_vhd='system';data_vhd='data';'Virtual Machines'='system'
   }
   @(Get-Volume | Where-Object DriveLetter | Sort-Object DriveLetter | ForEach-Object {
     $volume=$_
     $volumeRoot="$($volume.DriveLetter):\"
     $directories=@()
     $parents=@(Get-ChildItem -LiteralPath $volumeRoot -Directory -Force -ErrorAction SilentlyContinue |
       Where-Object {($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0})
     foreach($parent in $parents){
       if($known.ContainsKey($parent.Name)){
         $directories+=,[pscustomobject]@{path=$parent.FullName;kind=$known[$parent.Name]}
       }
       if($parent.Name -ne 'System Volume Information'){
         foreach($child in @(Get-ChildItem -LiteralPath $parent.FullName -Directory -Force -ErrorAction SilentlyContinue |
           Where-Object {($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0 -and $known.ContainsKey($_.Name)})){
           $directories+=,[pscustomobject]@{path=$child.FullName;kind=$known[$child.Name]}
         }
       }
     }
     [pscustomobject]@{path=$volumeRoot;label=$volume.FileSystemLabel;size=[uint64]$volume.Size;free=[uint64]$volume.SizeRemaining;directories=$directories}
   })
  }
  'storage.inspect' {
   # Match the actual volume, including mount points. Unsupported storage
   # providers fall back to capacity-based placement.
   $fastVolumes=@{}
   try {
     $ssdIds=@(Get-PhysicalDisk -ErrorAction SilentlyContinue | Where-Object { $_.MediaType -eq 'SSD' -and $_.UniqueId } | ForEach-Object { $_.UniqueId })
     $fastDisks=@(Get-Disk | Where-Object { $_.BusType -eq 'NVMe' -or ($_.UniqueId -and $_.UniqueId -in $ssdIds) } | ForEach-Object { $_.Number })
     foreach($part in Get-Partition){
       if($part.DiskNumber -in $fastDisks){foreach($mount in $part.AccessPaths){if($mount){$fastVolumes[$mount]=$true}}}
     }
   } catch {}
   $locations=@(foreach($path in $p.paths){
     try {
       NoLinks $path
       $item=Get-Item -LiteralPath $path
       if(-not $item.PSIsContainer){throw 'Storage location is not a directory'}
       $volume=@(Get-Volume -FilePath ($item.FullName.TrimEnd('\')+'\'))
       if($volume.Count -ne 1){throw 'Storage location has an ambiguous volume'}
       $files=@(Get-ChildItem -LiteralPath $item.FullName -Recurse -File -Force -Attributes !ReparsePoint)
       $physical=[uint64](($files|Measure-Object Length -Sum).Sum)
       [pscustomobject]@{path=$path;volume=[string]$volume[0].UniqueId;solidState=$fastVolumes.ContainsKey([string]$volume[0].UniqueId);size=[uint64]$volume[0].Size;free=[uint64]$volume[0].SizeRemaining;used=$physical;error=''}
     } catch {[pscustomobject]@{path=$path;volume='';size=0;free=0;error=$_.Exception.Message}}
   })
   function DiskUsage($directory) {
     if(-not(Test-Path -LiteralPath $directory)){return [uint64]0}
     $bytes=(StorageChildren $directory|Where-Object{-not $_.PSIsContainer -and $_.Extension -in @('.vhd','.vhdx','.avhd','.avhdx')}|Measure-Object Length -Sum).Sum
     [uint64]$bytes
   }
   $used=@{}
   $dataUsed=@{}
   foreach($record in $p.records){
     $used[[string]$record.id]=DiskUsage $record.directory
     if($record.dataLocation){
       $dataUsed[[string]$record.id]=DiskUsage (Join-Path $record.dataLocation ([IO.Path]::GetFileName($record.directory)))
     }
   }
   [pscustomobject]@{locations=$locations;used=$used;dataUsed=$dataUsed}
  }
  'instance.create' {
   function ReportStage($stage,$done=0,$total=0){
     if($p.reportProgress){[Console]::Error.WriteLine("OQZ:$stage $done $total")}
   }
   $c=$p.config
   $root=ResourceRoot $p $false
   $dataRoot=ResourceRoot $p $false $true
   $machine=OwnedVM $root ''
   if($machine -and $p.dataLocation -and -not $dataRoot){throw 'Recorded data disk directory is missing'}
   if($root.owner.completed -and $machine.State -eq 'Running' -and $c.start){
     if($machine.ProcessorCount -ne $c.cpu -or $machine.MemoryStartup -ne $c.memoryBytes){throw 'Completed creation resource readback differs'}
     VMInfo $machine
     break
   }
   if($c.start){
     $available=[uint64](Get-CimInstance Win32_OperatingSystem).FreePhysicalMemory*1024
     $balancer=HyperVAvailableMemory
     if($null -ne $balancer -and $balancer -lt $available){$available=$balancer}
     if([uint64]$c.memoryBytes -gt $available){throw "Insufficient Hyper-V startup memory: $([Math]::Floor($available/1MB)) MiB available, $($c.memoryBytes/1MB) MiB required"}
   }
   if($p.image){
     $source=Get-VHD -Path $p.image
     if($source.ParentPath){throw 'Installation image must be a standalone virtual disk'}
     if($source.Attached){throw 'Installation image is attached; use an offline standalone virtual disk'}
     if([uint64]$source.Size -gt [uint64]$c.systemBytes){throw 'Requested system disk is smaller than the installation image'}
   }
   if($p.binding.nics.Count -gt 0){Get-VMSwitch -Name $p.binding.nics[0].switch -ErrorAction Stop|Out-Null}
   $newVM=$false
   $imageRead=$null
   try {
   if($p.image -and [IO.Path]::GetExtension($p.image) -ieq '.vhdx'){
     # Allow parallel readers, but never copy an image being written to.
     try {$imageRead=[IO.File]::Open($p.image,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)}
     catch [IO.IOException] {throw "Installation image is locked or unreadable: $($_.Exception.Message)"}
   }
   if(-not $root){$root=ResourceRoot $p $true; $machine=OwnedVM $root ''}
   if(-not $dataRoot){$dataRoot=ResourceRoot $p $true $true}
   if(-not $machine){
     $machine=New-VM -Name ("OpenQZ-"+$p.hostId+"-"+$p.instanceId) -Path $root.directory -Generation $c.generation -MemoryStartupBytes ([uint64]$c.memoryBytes) -NoVHD
     $newVM=$true
     $root.owner.vmId=[string]$machine.Id
     $temp=$root.marker+'.tmp'
     [IO.File]::WriteAllText($temp,($root.owner|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
     Move-Item -LiteralPath $temp -Destination $root.marker -Force
   }
   if($machine.State -ne 'Off'){throw "Provisioning requires the recorded VM to be off; state: $($machine.State)"}
   $machine|Set-VM -Notes ("OpenQZ/"+$p.hostId+"/"+$p.instanceId) -AutomaticCheckpointsEnabled $false|Out-Null
   $machine|Set-VMProcessor -Count $c.cpu|Out-Null
   $machine|Set-VMMemory -DynamicMemoryEnabled $false -StartupBytes ([uint64]$c.memoryBytes)|Out-Null
   $createdDataPath=$null
   foreach($binding in $p.binding.disks){
     $size=if($binding.role -eq 'system'){[uint64]$c.systemBytes}else{[uint64]$c.dataBytes}
     $diskRoot=if($binding.role -eq 'data' -and $dataRoot){$dataRoot}else{$root}
     $diskPath=Join-Path $diskRoot.directory ($binding.role+'.vhdx')
     if(-not(Test-Path -LiteralPath $diskPath)){
       if($binding.role -eq 'system' -and $p.image){
         $copy=$diskPath+'.copying.vhdx'
         if(Test-Path -LiteralPath $copy){Remove-Item -LiteralPath $copy -Force}
         if([IO.Path]::GetExtension($p.image) -ieq '.vhd'){
           ReportStage 'convert'
           Convert-VHD -Path $p.image -DestinationPath $copy -VHDType Dynamic|Out-Null
         }else{
           $target=[IO.File]::Open($copy,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
           try {
             $buf=New-Object byte[] 4194304
             $clock=[Diagnostics.Stopwatch]::StartNew()
             ReportStage 'copy' 0 $imageRead.Length
             while(($count=$imageRead.Read($buf,0,$buf.Length)) -gt 0){
               $target.Write($buf,0,$count)
               if($clock.ElapsedMilliseconds -ge 1500){
                 ReportStage 'copy' $target.Position $imageRead.Length
                 $clock.Restart()
               }
             }
             if($target.Position -ne $imageRead.Length){throw 'Incomplete system disk copy'}
             $target.Flush($true)
           } finally {$target.Dispose()}
         }
         ReportStage 'attach'
         Move-Item -LiteralPath $copy -Destination $diskPath -Force
       } else {
         New-VHD -Path $diskPath -SizeBytes $size -Dynamic|Out-Null
         if($binding.role -eq 'data' -and $c.guestOs -eq 'windows'){$createdDataPath=$diskPath}
       }
     }
     $vhd=Get-VHD -Path $diskPath
     if($vhd.Size -gt $size){throw 'Recorded disk size exceeds the creation request'}
     if($vhd.Size -lt $size){Resize-VHD -Path $diskPath -SizeBytes $size|Out-Null}
     $attached=@($machine|Get-VMHardDiskDrive|Where-Object{[string]$_.ControllerType -eq $binding.controller -and $_.ControllerNumber -eq $binding.number -and $_.ControllerLocation -eq $binding.location})
     if($attached.Count -eq 0){Add-VMHardDiskDrive -VM $machine -Path $diskPath -ControllerType $binding.controller -ControllerNumber $binding.number -ControllerLocation $binding.location|Out-Null}
     elseif($attached.Count -ne 1 -or $attached[0].Path -ne $diskPath){throw 'Recorded disk slot is occupied by a different disk'}
   }
   $nics=@($machine|Get-VMNetworkAdapter)
   if($p.binding.nics.Count -eq 0){
     $nics|Remove-VMNetworkAdapter|Out-Null
   }else{
     foreach($want in $p.binding.nics){
       $adapterName='OpenQZ-'+$want.id
       $matches=@($machine|Get-VMNetworkAdapter|Where-Object{$_.Name -ceq $adapterName})
       if($matches.Count -gt 1){throw "Duplicate provisioned network adapter $adapterName"}
       if($matches.Count -eq 0){
         $byMac=@($machine|Get-VMNetworkAdapter|Where-Object{$_.MacAddress -eq $want.mac})
         if($byMac.Count -gt 1){throw "Duplicate provisioned network adapter MAC $($want.mac)"}
         if($byMac.Count -eq 1){
           $byMac[0]|Rename-VMNetworkAdapter -NewName $adapterName|Out-Null
         }else{
           $default=@($machine|Get-VMNetworkAdapter|Where-Object{$_.Name -notlike 'OpenQZ-*' -and !$_.SwitchName -and $_.DynamicMacAddressEnabled})
           if($default.Count -gt 1){throw 'Ambiguous default network adapters during provisioning'}
           if($default.Count -eq 1){
             $default[0]|Rename-VMNetworkAdapter -NewName $adapterName|Out-Null
           }else{
             $machine|Add-VMNetworkAdapter -Name $adapterName|Out-Null
           }
         }
       }
       $nic=@($machine|Get-VMNetworkAdapter|Where-Object{$_.Name -ceq $adapterName})
       if($nic.Count -ne 1){throw "Provisioned network adapter $adapterName is missing or ambiguous"}
       if(-not $nic[0].DynamicMacAddressEnabled -and $nic[0].MacAddress -ne $want.mac){throw "Provisioned network adapter $adapterName has an unexpected static MAC"}
       $nic[0]|Set-VMNetworkAdapter -StaticMacAddress $want.mac|Out-Null
       $nic[0]|Connect-VMNetworkAdapter -SwitchName $want.switch|Out-Null
     }
     $expected=@($p.binding.nics|ForEach-Object{'OpenQZ-'+$_.id})
     $unexpected=@($machine|Get-VMNetworkAdapter|Where-Object{$_.Name -cnotin $expected})
     if($unexpected.Count -gt 0){throw 'Unexpected network adapters during provisioning'}
   }
   $dvd=@($machine|Get-VMDvdDrive)
   if($dvd.Count -eq 0){$machine|Add-VMDvdDrive|Out-Null;$dvd=@($machine|Get-VMDvdDrive)}
   if($p.iso){$dvd[0]|Set-VMDvdDrive -Path $p.iso|Out-Null}
   if($c.generation -eq 2 -and $c.guestOs -eq 'linux'){$machine|Set-VMFirmware -EnableSecureBoot Off|Out-Null}
   if($machine.Name -cne $c.name){$machine|Rename-VM -NewName $c.name|Out-Null}
   $root.owner|Add-Member -NotePropertyName completed -NotePropertyValue $true -Force
   $temp=$root.marker+'.tmp'
   [IO.File]::WriteAllText($temp,($root.owner|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
   Move-Item -LiteralPath $temp -Destination $root.marker -Force
   if($c.start){ReportStage 'boot';$machine|Start-VM|Out-Null}
   $actual=Get-VM -Id $machine.Id
   if($actual.ProcessorCount -ne $c.cpu -or $actual.MemoryStartup -ne $c.memoryBytes -or ($c.start -and $actual.State -ne 'Running')){throw 'Created VM configuration readback differs'}
   $created=VMInfo $actual
   if($createdDataPath){$created|Add-Member -NotePropertyName createdDataPath -NotePropertyValue $createdDataPath}
   $created
   } catch {
     $failure=$_
     if($newVM -and $root.created){
       try {UndoNewVM $p $machine.Id}
       catch {throw "$($failure.Exception.Message); cleanup failed: $($_.Exception.Message)"}
     }
     throw
   } finally {
     if($null -ne $imageRead){$imageRead.Dispose()}
   }
  }
  {$_ -in @('instance.delete.check','instance.delete')} {
   if($p.importedDisks){
     $machine=CheckImportedVM $p
   }else{
     $root=ResourceRoot $p $false
     $machine=OwnedVM $root $p.vmId
   }
   if($machine -and $machine.State -ne 'Off' -and -not $p.force){throw "VM must be off before deletion; state: $($machine.State)"}
   if($p.deleteStorage -and !$p.importedDisks){
     $dataRoot=ResourceRoot $p $false $true
     CheckOwnedStorage $root $dataRoot $machine
   }
   if($req.op -eq 'instance.delete'){
     if($machine){
       if($machine.State -ne 'Off'){$machine|Stop-VM -TurnOff -Confirm:$false|Out-Null}
       if($p.importedDisks){$machine=CheckImportedVM $p}
       $machine|Remove-VM -Force|Out-Null
       if(Get-VM -Id $machine.Id -ErrorAction SilentlyContinue){throw 'Deleted VM is still registered'}
       if($p.importedDisks -and $p.deleteStorage){
         foreach($disk in $p.importedDisks){
           Remove-Item -LiteralPath $disk.path -Force -ErrorAction Stop
         }
       }
     }
     $group="OpenQZ/"+$p.hostId+"/"+$p.instanceId
     $rules=@(Get-NetFirewallRule -ErrorAction Stop|Where-Object{$_.Group -ceq $group})
     $rules|Remove-NetFirewallRule -ErrorAction Stop
     if($p.deleteStorage -and !$p.importedDisks){RemoveOwnedStorage $root $dataRoot}
   }
   [pscustomobject]@{removed=($req.op -eq 'instance.delete');storageDeleted=[bool]$p.deleteStorage}
  }
  'host' {
   $h=Get-VMHost; $os=Get-CimInstance Win32_OperatingSystem; $v=@(Get-VM); $sys=Get-CimInstance Win32_ComputerSystem
   $allocations=@($v|ForEach-Object {
     if($_.Notes -match '^OpenQZ/([0-9]+)/([0-9]+)$'){
       [pscustomobject]@{hostId=[int64]$Matches[1];id=[int64]$Matches[2];memory=[uint64]$_.MemoryStartup;cpu=$_.ProcessorCount;path=$_.Path}
     }
   })
   $network=@(Get-NetIPConfiguration -ErrorAction SilentlyContinue | Where-Object {$_.NetAdapter.Status -eq 'Up'} | ForEach-Object {
    [pscustomobject]@{
     name=$_.InterfaceAlias
     description=$_.NetAdapter.InterfaceDescription
     mac=$_.NetAdapter.MacAddress
     ipv4=@($_.IPv4Address | ForEach-Object {$_.IPAddress})
     ipv6=@($_.IPv6Address | ForEach-Object {$_.IPAddress})
     gateways=@($_.IPv4DefaultGateway | ForEach-Object {$_.NextHop})
     dns=@($_.DNSServer.ServerAddresses)
    }
   })
   [pscustomobject]@{name=$env:COMPUTERNAME;os=$os.Caption;version=$os.Version;logicalCPU=$sys.NumberOfLogicalProcessors;memory=[uint64]$sys.TotalPhysicalMemory;freeMemory=([uint64]$os.FreePhysicalMemory*1024);hypervAvailableMemory=(HyperVAvailableMemory);uptime=((Get-Date)-$os.LastBootUpTime).TotalSeconds;cpuUse=(Get-CimInstance Win32_Processor|Measure-Object LoadPercentage -Average).Average;running=@($v|Where-Object State -eq 'Running').Count;instances=$v.Count;allocatedCPU=($v|Measure-Object ProcessorCount -Sum).Sum;allocatedMemory=($v|Measure-Object MemoryStartup -Sum).Sum;volumes=@(Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3'|Select-Object DeviceID,Size,FreeSpace);defaultDiskPath=$h.VirtualHardDiskPath;network=$network;allocations=$allocations;assignedMemory=($v|Measure-Object MemoryAssigned -Sum).Sum;offMemory=($v|Where-Object State -eq 'Off'|Measure-Object MemoryStartup -Sum).Sum}
  }
  'storage.inventory' {
   $allowed=@{};foreach($id in $p.vmIds){$allowed[[guid]$id]=$true}
   $drives=@(Get-VMHardDiskDrive -VMName '*' | Where-Object {$allowed.ContainsKey($_.VMId) -and $_.Path})
   $images=@{}
   if($drives.Count){
    foreach($image in Get-VHD -Path @($drives.Path | Sort-Object -Unique)){$images[$image.Path]=$image}
   }
   ,@(foreach($group in $drives | Group-Object VMId){
    $disks=@(foreach($d in $group.Group){
     $image=$images[$d.Path]
     if(!$image){throw '无法读取虚拟磁盘容量'}
     [pscustomobject]@{controller=([string]$d.ControllerType).ToUpperInvariant();number=$d.ControllerNumber;location=$d.ControllerLocation;path=$d.Path;size=$image.Size;fileSize=$image.FileSize;parent=$image.ParentPath;maximumIops=$d.MaximumIOPS}
    })
    [pscustomobject]@{guid=$group.Name;name=$group.Group[0].VMName;disks=$disks}
   })
  }
  'list' {
   # Read current configurations by VM and adapter GUID. Per-disk VHD
   # inspection and boot order belong to the single-VM detail request.
   $byVM=@{};foreach($id in $p.vmIds){$byVM[[string]$id]=@()}
   $namespace='root/virtualization/v2'
   $switches=@{}; $ports=@{}; $addresses=@{}
   foreach($s in Get-CimInstance -Namespace $namespace -ClassName Msvm_VirtualEthernetSwitch){$switches[$s.Name]=$s.ElementName}
   foreach($port in Get-CimInstance -Namespace $namespace -ClassName Msvm_EthernetPortAllocationSettingData){
    if($port.HostResource -and $port.HostResource[0] -match ',Name="([^"]+)"$'){
     $ports[$port.InstanceID]=$switches[$Matches[1]]
    }
   }
   foreach($a in Get-CimInstance -Namespace $namespace -ClassName Msvm_GuestNetworkAdapterConfiguration){
    $addresses[$a.InstanceID]=@($a.IPAddresses | Where-Object {$_})
   }
   foreach($a in Get-CimInstance -Namespace $namespace -ClassName Msvm_SyntheticEthernetPortSettingData){
    if($a.InstanceID -notmatch '^Microsoft:([^\\]+)\\([^\\]+)$'){continue}
    $id=$Matches[1];if(!$byVM.ContainsKey($id)){continue}
    $key='Microsoft:GuestNetwork\'+$id+'\'+$Matches[2]
    $byVM[$id]+=[pscustomobject]@{mac=$a.Address;switch=$ports[$a.InstanceID+'\C'];static=$a.StaticMacAddress;addresses=@($addresses[$key] | Where-Object {$_})}
   }
   ,@(foreach($v in Get-VM){
    $id=[string]$v.Id;if(!$byVM.ContainsKey($id)){continue}
    [pscustomobject]@{guid=$id;name=$v.Name;generation=$v.Generation;state=[string]$v.State;cpu=$v.ProcessorCount;cpuUsage=$v.CPUUsage;memory=$v.MemoryStartup;assigned=$v.MemoryAssigned;dynamicMemory=$v.DynamicMemoryEnabled;uptime=$v.Uptime.TotalSeconds;nics=$byVM[$id]}
   })
  }
  'states' {
   $allowed=@{}; foreach($id in $p.vmIds){$allowed[[guid]$id]=$true}
   ,@(Get-VM -ErrorAction Stop | Where-Object { $allowed.ContainsKey($_.Id) } | ForEach-Object {
    [pscustomobject]@{guid=[string]$_.Id;name=$_.Name;state=[string]$_.State;cpu=$_.ProcessorCount;cpuUsage=$_.CPUUsage;memory=$_.MemoryStartup;assigned=$_.MemoryAssigned;uptime=$_.Uptime.TotalSeconds}
   })
  }
  'get' { VMInfo $vm }
  'firewall.create' {
   $added=@();$entries=@()
   try {
    foreach($nic in $p.nics) {
     $adapter=MatchNIC $vm $nic.mac
     $collision=@(Get-VMNetworkAdapterExtendedAcl -VMNetworkAdapter $adapter | Where-Object {$_.Weight -eq $p.weight -and $_.Direction -eq $p.direction})
     if($collision.Count){throw 'Firewall priority is already used in this direction'}
     $argsAcl=@{VMNetworkAdapter=$adapter;Action=$p.action;Direction=$p.direction;Weight=[int]$p.weight}
     if($p.protocol -ne 'ANY'){$argsAcl.Protocol=$p.protocol}
     if($p.ip -ne 'ANY'){$argsAcl.RemoteIPAddress=$p.ip}
     if($p.port -ne 'ANY'){
      if($p.direction -eq 'Inbound'){$argsAcl.LocalPort=$p.port}else{$argsAcl.RemotePort=$p.port}
     }
     $added+=@(Add-VMNetworkAdapterExtendedAcl @argsAcl -Passthru)
     $read=@(Get-VMNetworkAdapterExtendedAcl -VMNetworkAdapter $adapter | Where-Object {$_.Weight -eq $p.weight -and $_.Direction -eq $p.direction})
     if($read.Count -ne 1 -or $read[0].Action -ne $p.action){throw 'Firewall rule readback differs'}
     $entry=@{mac=$nic.mac}
     foreach($key in 'Weight','Direction','Action','LocalIPAddress','RemoteIPAddress','LocalPort','RemotePort','Protocol','Stateful','IsolationID'){$entry[$key]=[string]$read[0].$key}
     $entries+=$entry
    }
    ,$entries
   } catch {
    foreach($item in $added){Remove-VMNetworkAdapterExtendedAcl -InputObject $item -Confirm:$false}
    throw
   }
  }
  'firewall.delete' {
   $remove=@()
   foreach($entry in $p.entries){
    $adapter=MatchNIC $vm $entry.mac
    $read=@(Get-VMNetworkAdapterExtendedAcl -VMNetworkAdapter $adapter | Where-Object {$_.Weight -eq $entry.Weight -and $_.Direction -eq $entry.Direction})
    if(!$read.Count){continue}
    if($read.Count -ne 1){throw 'Ambiguous firewall rule'}
    foreach($key in 'Weight','Direction','Action','LocalIPAddress','RemoteIPAddress','LocalPort','RemotePort','Protocol','Stateful','IsolationID'){
     if([string]$read[0].$key -ne [string]$entry.$key){throw 'Firewall rule was changed outside the controller'}
    }
    $remove+=$read[0]
   }
   foreach($item in $remove){Remove-VMNetworkAdapterExtendedAcl -InputObject $item -Confirm:$false}
   $true
  }
  'power' {
   switch ($p.action) {
    'start' {if ($vm.State -ne 'Running') { $vm|Start-VM|Out-Null }}
    'shutdown' {if ($vm.State -ne 'Off') { GracefulOff $vm }}
    'force_off' {if ($vm.State -ne 'Off') { $vm|Stop-VM -TurnOff -Confirm:$false|Out-Null }}
    'reboot' {if ($vm.State -ne 'Running'){throw 'Graceful reboot requires a running VM'}; GracefulOff $vm; Get-VM -Id $vm.Id|Start-VM|Out-Null}
    'force_reset' {if ($vm.State -ne 'Running'){throw 'Hard reset requires a running VM'};$vm|Restart-VM -Force -Confirm:$false|Out-Null}
    'pause' {if ($vm.State -ne 'Paused'){ $vm|Suspend-VM|Out-Null }}
    'resume' {if ($vm.State -ne 'Running'){ $vm|Resume-VM|Out-Null }}
    default {throw 'Invalid power action'}
   }; $after=Get-VM -Id $vm.Id; $target=if($p.action -in @('shutdown','force_off')){'Off'}elseif($p.action -eq 'pause'){'Paused'}else{'Running'};if($after.State -ne $target){throw "Power readback: expected $target; got $($after.State)"}; VMInfo $after
  }
  'update' {
   if($null -ne $p.cpu -or $null -ne $p.memory){NeedOff $vm}
   if($null -ne $p.cpu){$vm|Set-VMProcessor -Count $p.cpu|Out-Null}
   if($null -ne $p.memory){$vm|Set-VMMemory -StartupBytes $p.memory|Out-Null}
   if($null -ne $p.name -and $vm.Name -cne $p.name){$vm|Rename-VM -NewName $p.name|Out-Null}
   $a=Get-VM -Id $vm.Id;if (($null -ne $p.cpu -and $a.ProcessorCount -ne $p.cpu) -or ($null -ne $p.memory -and $a.MemoryStartup -ne $p.memory) -or ($null -ne $p.name -and $a.Name -cne $p.name)){throw 'VM configuration readback differs'}; VMInfo $a
  }
  'nic' {
   $n=MatchNIC $vm $p.mac
   $expectedSwitch=$n.SwitchName
   if($null -ne $p.enabled){$expectedSwitch=if($p.enabled){$p.switch}else{''}}
   if($p.enabled -and $n.SwitchName -ne $p.switch){$sw=Get-VMSwitch -Name $p.switch;if(-not $sw -or $sw.Name -ne $p.switch){throw 'Configured virtual switch is missing'}; $n|Connect-VMNetworkAdapter -SwitchName $sw.Name|Out-Null}
   if($null -ne $p.enabled -and -not $p.enabled -and $n.SwitchName){$n|Disconnect-VMNetworkAdapter|Out-Null}
   if ($null -ne $p.egress){$n|Set-VMNetworkAdapter -MaximumBandwidth $p.egress|Out-Null}
   $actual=MatchNIC (Get-VM -Id $vm.Id) $p.mac
   if([string]$actual.SwitchName -ne [string]$expectedSwitch -or ($null -ne $p.egress -and (NICBandwidth $actual) -ne $p.egress)){throw 'NIC readback differs'}
   VMInfo (Get-VM -Id $vm.Id)
  }
  'disk.edit' {
   $d=MatchDisk $vm $p.slot; if(-not $d.Path){throw 'The configured disk has no VHD path'}
   $v=Get-VHD -Path $d.Path
   if($null -ne $p.size){
     if($p.size -lt $v.Size){throw 'VHD shrinking is disabled'}
     if($p.size -gt $v.Size){NeedOff $vm;if ($v.ParentPath -or @($vm|Get-VMSnapshot).Count){throw 'VHD resizing requires a disk without a checkpoint chain'};Resize-VHD -Path $d.Path -SizeBytes $p.size|Out-Null}
   }
   if($null -ne $p.iops){Set-VMHardDiskDrive -VMHardDiskDrive $d -MaximumIOPS $p.iops|Out-Null}
   $a=MatchDisk (Get-VM -Id $vm.Id) $p.slot
   if(($null -ne $p.size -and (Get-VHD -Path $a.Path).Size -lt $p.size) -or ($null -ne $p.iops -and $a.MaximumIOPS -ne $p.iops)){throw 'VHD readback differs'}; VMInfo (Get-VM -Id $vm.Id)
  }
  'sync-time' {
   $suffix='\2497F4DE-E9FA-4204-80E4-4B75C46419C0'
   $svc=@($vm|Get-VMIntegrationService|Where-Object { $_.Id -like "*$suffix" })
   if($svc.Count -ne 1){throw 'Time synchronization integration service missing'}
   if($p.enabled){$svc[0]|Enable-VMIntegrationService|Out-Null}else{$svc[0]|Disable-VMIntegrationService|Out-Null}
   $current=$vm|Get-VMIntegrationService|Where-Object { $_.Id -like "*$suffix" }
   if($current.Enabled -ne $p.enabled){throw 'Time synchronization readback differs'}
   [pscustomobject]@{enabled=$current.Enabled}
  }
  'thumbnail' {
   if($vm.State -ne 'Running'){[pscustomobject]@{pic=''};break}
   $ns='root/virtualization/v2'
   $target=Get-CimInstance -Namespace $ns -ClassName Msvm_ComputerSystem -Filter ("Name='"+$vm.Id+"'")
   $mg=Get-CimInstance -Namespace $ns -ClassName Msvm_VirtualSystemManagementService
   $frame=Invoke-CimMethod -InputObject $mg -MethodName GetVirtualSystemThumbnailImage -Arguments @{TargetSystem=$target;WidthPixels=[uint16]320;HeightPixels=[uint16]180}
   if($frame.ReturnValue -ne 0 -or $frame.ImageData.Length -notin 115200,115204){throw 'Hyper-V thumbnail unavailable'}
   Add-Type -AssemblyName System.Drawing
   $pin=[Runtime.InteropServices.GCHandle]::Alloc($frame.ImageData,[Runtime.InteropServices.GCHandleType]::Pinned)
   $stream=[IO.MemoryStream]::new()
   try{
     $ptr=[IntPtr]::Add($pin.AddrOfPinnedObject(),$frame.ImageData.Length-115200)
     $img=[Drawing.Bitmap]::new(320,180,640,[Drawing.Imaging.PixelFormat]::Format16bppRgb565,$ptr)
     try{$img.Save($stream,[Drawing.Imaging.ImageFormat]::Jpeg)}finally{$img.Dispose()}
     [pscustomobject]@{pic=[Convert]::ToBase64String($stream.ToArray())}
   }finally{$pin.Free();$stream.Dispose()}
  }
  'dvd' {
   $drives=@($vm|Get-VMDvdDrive);if($drives.Count -ne 1){throw 'Exactly one existing DVD drive is required'}
   $expected=[string]$p.path
   if($expected){$drives[0]|Set-VMDvdDrive -Path $expected|Out-Null}else{$drives[0]|Set-VMDvdDrive -Path $null|Out-Null}
   $attempt=0
   do {
     $a=@((Get-VM -Id $vm.Id)|Get-VMDvdDrive); $actual=[string]$a[0].Path
     if($a.Count -eq 1 -and $actual -eq $expected){break}
     Start-Sleep -Milliseconds 250
   } while (++$attempt -lt 25)
   if($a.Count -ne 1 -or $actual -ne $expected){throw "DVD readback differs: expected '$expected', got '$actual' (drives: $($a.Count))"}; VMInfo (Get-VM -Id $vm.Id)
  }
  'boot' {
   if($vm.Generation -eq 1){$vm|Set-VMBios -StartupOrder ([string[]]@($p.devices))|Out-Null; $a=@(($vm|Get-VMBios).StartupOrder|ForEach-Object{[string]$_});if(($a -join ',') -ne ($p.devices -join ',')){throw 'BIOS boot order readback differs'}}else{
    $flags=@{disk='Drive';dvd='Drive';network='Network'};$old=@(($vm|Get-VMFirmware).BootOrder);$chosen=@();foreach($key in $p.devices){
      $m=@(switch($key){'disk'{$old|Where-Object{$_.Device -is [Microsoft.HyperV.PowerShell.HardDiskDrive]}};'dvd'{$old|Where-Object{$_.Device -is [Microsoft.HyperV.PowerShell.DvdDrive]}};'network'{$old|Where-Object BootType -eq 'Network'}});if($m.Count -eq 0){throw "No firmware boot item: $key"};$chosen+=$m[0]
    }; if($chosen.Count -ne $p.devices.Count){throw 'Unexpected firmware boot entries'}; $order=@($chosen)+@($old|Where-Object{$_ -notin $chosen});$vm|Set-VMFirmware -BootOrder $order|Out-Null
    $a=@(($vm|Get-VMFirmware).BootOrder);for($i=0;$i -lt $chosen.Count;$i++){if ([string]$a[$i].FirmwarePath -ne [string]$chosen[$i].FirmwarePath -or [string]$a[$i].BootType -ne [string]$chosen[$i].BootType){throw 'Firmware boot order readback differs'}}
   }; VMInfo (Get-VM -Id $vm.Id)
  }
  'snapshot.list' { ,@(SnapshotRows $vm) }
  'snapshot.create' {
   $label=$p.label;$list=@($vm|Get-VMSnapshot|Where-Object Name -ceq $label)
   if($list.Count -gt 0){throw 'Checkpoint label already exists'}
   $previous=$vm.CheckpointType
   try{$vm|Set-VM -CheckpointType $p.checkpointType|Out-Null; $vm|Checkpoint-VM -SnapshotName $label|Out-Null}finally{(Get-VM -Id $vm.Id)|Set-VM -CheckpointType $previous|Out-Null}
   $attempt=0
   do {
      $fresh=Get-VM -Id $vm.Id
      $m=@(SnapshotRows $fresh | Where-Object { $_.name -ceq $label })
      if($m.Count -eq 1){break}
      Start-Sleep -Milliseconds 250
   } while (++$attempt -lt 25)
   if($m.Count -ne 1){throw "Checkpoint readback differs: '$label' returned $($m.Count) matches"}
   $m[0]
  }
  'snapshot.restore' {NeedOff $vm;$s=Checkpoint $vm $p.guid;Restore-VMSnapshot -VMSnapshot $s -Confirm:$false|Out-Null;VMInfo (Get-VM -Id $vm.Id)}
  'snapshot.delete' {$s=Checkpoint $vm $p.guid;Remove-VMSnapshot -VMSnapshot $s -Confirm:$false|Out-Null;if(@($vm|Get-VMSnapshot|Where-Object Id -eq ([guid]$p.guid)).Count){throw 'Checkpoint still exists'};$true}
  'backup.export' {Export-VM -VM $vm -Path $p.path|Out-Null;$true}
  'disk.replace' {
   NeedOff $vm
   if(@($vm|Get-VMSnapshot).Count){throw 'Disk replacement requires a VM without checkpoints'}
   $d=MatchDisk $vm $p.slot
   $old=$d.Path
   if(-not $old -or $old -ne $p.previousPath){throw 'Disk changed since it was observed'}
   if($p.owner){
     $root=ResourceRoot $p.owner $false
     $owned=OwnedVM $root $p.vmId
     if(-not $owned -or $owned.Id -ne $vm.Id -or -not (Inside $root.directory $old) -or -not (Inside $root.directory $p.path)){throw 'System disk is outside its managed VM directory'}
     NoLinks $p.path
   }
   $nv=Get-VHD -Path $p.path
   if($nv.ParentPath -or $nv.Attached){throw 'Replacement VHD must be standalone and offline'}
   if($p.generation){
     $current=Get-VHD -Path $old
     if($vm.Generation -ne $p.generation -or $current.ParentPath -or $current.Size -ne [uint64]$p.size -or $nv.Size -gt $current.Size){throw 'Installation image does not match the VM or system disk'}
     if($nv.Size -lt $current.Size){Resize-VHD -Path $p.path -SizeBytes $current.Size|Out-Null}
     if((Get-VHD -Path $p.path).Size -ne $current.Size){throw 'Replacement VHD size readback differs'}
   }
   $boot=$p.secureBoot
   if($vm.Generation -eq 2 -and $p.guestOs){$boot=if($p.guestOs -eq 'linux'){'Off'}else{'On'}}
   $prior=$null
   if($boot){$prior=[string]($vm|Get-VMFirmware).SecureBoot}
   try {
     if($boot -and $prior -ne $boot){$vm|Set-VMFirmware -EnableSecureBoot $boot|Out-Null}
     Set-VMHardDiskDrive -VMHardDiskDrive $d -Path $p.path|Out-Null
     $fresh=Get-VM -Id $vm.Id
     $a=MatchDisk $fresh $p.slot
     if($a.Path -ne $p.path -or ($boot -and [string]($fresh|Get-VMFirmware).SecureBoot -ne $boot)){throw 'Disk replacement readback differs'}
   } catch {
     $fresh=Get-VM -Id $vm.Id
     NeedOff $fresh
     $a=MatchDisk $fresh $p.slot
     if($a.Path -eq $p.path){Set-VMHardDiskDrive -VMHardDiskDrive $a -Path $old|Out-Null}
     if($prior -and $prior -ne $boot){$fresh|Set-VMFirmware -EnableSecureBoot $prior|Out-Null}
     throw
   }
   [pscustomobject]@{previousPath=$old;currentPath=$a.Path;previousSecureBoot=$prior}
  }
  default {throw 'Unknown Hyper-V operation'}
 }
 if($null -eq $result){[Console]::WriteLine('null')}else{[Console]::WriteLine((ConvertTo-Json -InputObject $result -Depth 12 -Compress))}
} catch { [Console]::Error.WriteLine(($_ | Out-String).Trim()); exit 1 }

