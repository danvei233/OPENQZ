#!/usr/bin/env python3
"""Finalize a dedicated, freshly imported, NIC-less Windows VM via QEMU GA."""
import argparse, base64, json, os, pathlib, re, subprocess

def run(*args):
    return subprocess.check_output(args, text=True).strip()

def finalize(vmid, target, display_name, system_id):
    os.umask(0o077)
    if not display_name.strip() or re.search(r'[\x00-\x1f\x7f-\x9f]', display_name) or not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._+-]*', system_id):
        raise ValueError('显示名称或系统指纹无效')
    if not vmid.isdecimal() or not target.name.endswith('-guest.qcow2'):
        raise ValueError('请使用数字制作机编号，输出文件须以 -guest.qcow2 结尾')
    meta = pathlib.Path(str(target)+'.meta.json')
    if target.exists() or meta.exists():
        raise FileExistsError(target)
    cfg = dict(line.split(': ', 1) for line in run('qm','config',vmid).splitlines() if ': ' in line)
    if (cfg.get('name') != 'openqz-template-work-'+vmid or any(k.startswith('net') for k in cfg)
            or cfg.get('bios','seabios') != 'seabios' or 'vhost-vsock-pci,guest-cid=' not in cfg.get('args','')):
        raise ValueError('请使用独立、无网卡的 SeaBIOS 模板制作机')
    disk = run('pvesm','path',cfg['scsi0'].split(',')[0])
    if not pathlib.Path(disk).is_file() or pathlib.Path(disk).parent.name != vmid or not disk.endswith('.qcow2'):
        raise ValueError('请先导入独立的制模机 QCOW2 副本')
    run('qm','guest','cmd',vmid,'ping')
    script = r'''$ErrorActionPreference='Stop'
$src=(Get-Volume -FileSystemLabel OPENQZ_GMK).DriveLetter+':\'
if (!(Test-Path ($src+'windows-agent.exe'))) { throw 'missing payload' }
$dev='PCI\VEN_1AF4&DEV_1053*'
if (!(Get-PnpDevice -PresentOnly | where { $_.InstanceId -like $dev -and $_.Status -eq 'OK' })) {
  $inf=(Get-PSDrive -PSProvider FileSystem | ForEach-Object { Join-Path $_.Root 'driver\viosock.inf' } | where {Test-Path $_} | select -First 1)
  if (!$inf) { throw 'missing viosock driver disc' }
  pnputil /add-driver $inf /install | Out-Null
  Start-Sleep 3
}
if (!(Get-PnpDevice -PresentOnly | where { $_.InstanceId -like $dev -and $_.Status -eq 'OK' })) { throw 'VirtIO Socket failed' }
if (Get-Service qzcloud -ErrorAction SilentlyContinue) {
  Stop-Service qzcloud -Force
  Set-Service qzcloud -StartupType Disabled
}
$dir='C:\ProgramData\OpenQZGuest'
if ((Test-Path $dir) -or (Get-Service openqz-guest-supervisor -ErrorAction SilentlyContinue)) {throw 'use a clean template'}
New-Item -ItemType Directory $dir | Out-Null
New-Item -ItemType Directory -Force C:\ProgramData\OpenQZGuestFiles | Out-Null
Set-Location $dir
Copy-Item ($src+'windows-agent.exe') guest-agent.exe
Copy-Item ($src+'windows-supervisor.exe') guest-supervisor.exe
Copy-Item ($src+'guest.toml') guest.toml
foreach ($item in 'agent','supervisor') {
  if ((Get-FileHash ($src+"windows-$item.exe")).Hash -ne (Get-FileHash "guest-$item.exe").Hash) {throw 'Guest checksum failed'}
}
Set-ItemProperty guest.toml -Name IsReadOnly -Value $false
Add-Content guest.toml -Encoding Ascii -Value 'file_root = "C:/ProgramData/OpenQZGuestFiles"'
Add-Content guest.toml -Encoding Ascii -Value 'file_port = 48125'
New-Service -Name openqz-guest-supervisor -BinaryPathName "$dir\guest-supervisor.exe -agent $dir\guest-agent.exe -config $dir\guest.toml" -StartupType Automatic | Out-Null
(Get-Service openqz-guest-supervisor).Status.ToString()'''
    res=json.loads(run('qm','guest','exec',vmid,'--timeout','90','--','powershell.exe','-NoProfile','-NonInteractive','-EncodedCommand',base64.b64encode(script.encode('utf-16le')).decode()))
    if res.get('exitcode') != 0 or res.get('out-data','').strip()!='Stopped':
        raise RuntimeError(res.get('err-data','Guest installation failed')[:600])
    run('qm','shutdown',vmid,'--timeout','120')
    if run('qm','status',vmid)!='status: stopped':
        raise RuntimeError('请先关闭制作机')
    if cfg != dict(line.split(': ', 1) for line in run('qm','config',vmid).splitlines() if ': ' in line):
        raise RuntimeError('制模机配置有变动，请核对磁盘后再导出')
    partial=target.with_suffix('.partial')
    with partial.open('xb'):
        pass
    run('qemu-img','convert','-f','qcow2','-O','qcow2',disk,str(partial))
    run('qemu-img','check',str(partial))
    size=json.loads(run('qemu-img','info','--output=json',str(partial)))['virtual-size']
    with meta.open('x') as f:
        json.dump(dict(guestOs='windows',displayName=display_name.strip(),systemId=system_id,
                       generation=1,virtualSize=size),f)
    os.link(partial,target)
    partial.unlink()
    print(target,size)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('vmid')
    parser.add_argument('target', type=pathlib.Path)
    parser.add_argument('display_name')
    parser.add_argument('system_id')
    args=parser.parse_args()
    finalize(args.vmid,args.target,args.display_name,args.system_id)
