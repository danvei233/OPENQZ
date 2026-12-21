"""Assemble the Linux master and independent legacy importer after frontend builds."""
from pathlib import Path
import hashlib
import os
import subprocess
import tarfile
import tempfile

ROOT=Path(__file__).resolve().parents[2]
OUT=ROOT/'dist'
PORTAL=ROOT/'Frontend/portal/dist'
ADMIN=ROOT/'Frontend/admin/dist'


def bundle(label, directory, binary, files):
    name=f'OpenQZ-{label}-linux-amd64.tar.gz'
    with tempfile.TemporaryDirectory(dir=OUT) as temp:
        exe=Path(temp)/binary
        subprocess.run(['go','build','-trimpath','-buildvcs=false','-ldflags=-s -w','-o',exe,'./cmd/'+binary],
                       cwd=ROOT/'Backend',env=dict(os.environ,GOOS='linux',GOARCH='amd64',CGO_ENABLED='0'),check=True)
        def permissions(info):
            info.uid=info.gid=0
            info.uname=info.gname='root'
            info.mode=0o755 if info.isdir() or info.name==directory+'/'+binary or info.name.endswith('.sh') else 0o644
            return info
        with tarfile.open(Path(temp)/name,'w:gz',compresslevel=6) as archive:
            for dest,src in {binary:exe,'LICENSE':ROOT/'LICENSE',**files}.items():
                archive.add(src,directory+'/'+dest,filter=permissions)
        (Path(temp)/name).replace(OUT/name)
    print(name,flush=True)


if __name__=='__main__':
    OUT.mkdir(exist_ok=True)
    clients=PORTAL/'downloads/oqc'
    sums=(clients/'SHA256SUMS').read_text().splitlines()
    if len(sums)!=6:
        raise ValueError('Run Deploy/build-oqc.py before building portal')
    for line in sums:
        checksum,path=line.split()
        if hashlib.sha256((clients/path).read_bytes()).hexdigest()!=checksum:
            raise ValueError(path)
    for path in [ADMIN/'index.html',PORTAL/'index.html',PORTAL/'admin-instance.html',PORTAL/'remote/rdp/sdl-freerdp.wasm']:
        if not path.stat().st_size:
            raise ValueError(path)
    bundle('Master','openqz-master','openqz',{
        'web':PORTAL,'web/admin':ADMIN,'start.sh':ROOT/'Deploy/master/start.sh',
        'Frontend/admin/LICENSE':ROOT/'Frontend/admin/LICENSE',
        'Frontend/portal/licenses':ROOT/'Frontend/portal/licenses',
        'openqz.service':ROOT/'Deploy/master/openqz.service',
        'Controller/hyperv.example.json':ROOT/'Controller/hyperv.example.json',
        **{'docs/images/'+name:ROOT/'docs/images'/name for name in [
            'hyperv-connect.png','hyperv-code.png','admin.png','install.png','installed.png','pairing.png','mmui.png',
            'pve-limits.png','pve-storage.png','hyperv-network.png','hyperv-meta.png',
            'controller-usage.png','controller-ports.png','controller-guest.png','controller-web.png']},
        **{'docs/'+file:ROOT/'docs'/file for file in [
            'getting-started.md','controller-install.md','templates.md','legacy-import.md','adoption.md',
            'pve-settings.md','hyperv-settings.md','controller-tour.md',
            'remote-access.md','THIRD_PARTY_NOTICES.md','migration.md','instances.md','console.md',
            'operations.md','lightboat.md','lightboat-async.md','overview.md']}})
    bundle('Legacy','openqz-legacy','openqz-import',{
        'migrate-qz.py':ROOT/'Deploy/legacy/migrate-qz.py','export-qz.py':ROOT/'Deploy/export-qz.py',
        'verify-qz.py':ROOT/'Deploy/verify-qz.py','legacy-import.md':ROOT/'docs/legacy-import.md'})
