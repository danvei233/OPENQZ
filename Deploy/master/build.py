"""Assemble self-contained masters and the independent Linux legacy importer."""
import argparse
import gzip
from pathlib import Path
import hashlib
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT=Path(__file__).resolve().parents[2]
OUT=ROOT/'dist'
PORTAL=ROOT/'Frontend/portal/dist'
ADMIN=ROOT/'Frontend/admin/dist'
WEB=ROOT/'Backend/cmd/openqz/dist/web'
PLATFORMS=('linux-amd64', 'linux-arm64', 'windows-amd64', 'windows-arm64')


def write_update(src, update, executable):
    # The updater checks the gzip member name before replacing the executable.
    with update.open('wb') as raw:
        with gzip.GzipFile(filename=executable, mode='wb', fileobj=raw, compresslevel=6, mtime=0) as gz:
            shutil.copyfileobj(src, gz)


def bundle(label, directory, binary, files, platform, version):
    system, arch = platform.split('-')
    base = f'OpenQZ-{label}-{platform}'
    name = base + ('.zip' if system == 'windows' else '.tar.gz')
    executable = binary + ('.exe' if system == 'windows' else '')
    flags = ['-ldflags=-s -w']
    if label == 'Master':
        flags = ['-tags=openqz_bundle', f'-ldflags=-s -w -X main.version={version}']
    with tempfile.TemporaryDirectory(dir=OUT) as temp:
        exe = Path(temp) / executable
        subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', *flags, '-o', exe, './cmd/'+binary],
                       cwd=ROOT/'Backend', env=dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED='0'),
                       check=True)
        if label == 'Master':
            update = Path(temp) / (base + '.gz')
            with exe.open('rb') as src:
                write_update(src, update, executable)
            update.replace(OUT/update.name)
            print(update.name, flush=True)
        payload = {executable: exe, 'LICENSE': ROOT/'LICENSE', **files}
        archive_path = Path(temp)/name

        def permissions(info):
            info.uid=info.gid=0
            info.uname=info.gname='root'
            info.mtime=0
            info.mode=0o755 if info.isdir() or info.name==directory+'/'+binary or info.name.endswith('.sh') else 0o644
            return info

        if system == 'windows':
            with zipfile.ZipFile(archive_path, 'w', zipfile.ZIP_DEFLATED) as archive:
                for dest, src in payload.items():
                    if src.is_dir():
                        for file in sorted(src.rglob('*')):
                            if file.is_file():
                                archive.write(file, f'{directory}/{dest}/{file.relative_to(src).as_posix()}')
                    else:
                        archive.write(src, f'{directory}/{dest}')
        else:
            with archive_path.open('wb') as raw, gzip.GzipFile(filename='', mode='wb', fileobj=raw,
                                                               compresslevel=6, mtime=0) as gz:
                with tarfile.open(fileobj=gz, mode='w|') as archive:
                    for dest,src in payload.items():
                        archive.add(src,directory+'/'+dest,filter=permissions)
        archive_path.replace(OUT/name)
    print(name,flush=True)


def check_web():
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


def master_files():
    return {
        'Frontend/admin/LICENSE':ROOT/'Frontend/admin/LICENSE',
        'Frontend/portal/licenses':ROOT/'Frontend/portal/licenses',
        'Controller/hyperv.example.json':ROOT/'Controller/hyperv.example.json',
        **{'docs/images/'+name:ROOT/'docs/images'/name for name in [
            'hyperv-connect.png','hyperv-code.png','admin.png','install.png','installed.png','pairing.png','mmui.png',
            'pve-limits.png','pve-storage.png','hyperv-network.png','hyperv-meta.png',
            'controller-usage.png','controller-ports.png','controller-guest.png','controller-web.png']},
        **{'docs/'+file:ROOT/'docs'/file for file in [
            'getting-started.md','controller-install.md','templates.md','legacy-import.md','adoption.md',
            'pve-settings.md','hyperv-settings.md','controller-tour.md',
            'remote-access.md','THIRD_PARTY_NOTICES.md','migration.md','instances.md','console.md',
            'operations.md','system-update.md','lightboat.md','lightboat-async.md','overview.md']}}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', default='dev')
    args = parser.parse_args()
    number = r'(?:0|[1-9][0-9]*)'
    if args.version != 'dev' and not re.fullmatch(rf'[vV]{number}\.{number}\.{number}(?:-beta\.{number})?', args.version):
        parser.error('expected vX.Y.Z or vX.Y.Z-beta.N')
    check_web()
    OUT.mkdir(exist_ok=True)
    WEB.mkdir(parents=True)
    try:
        shutil.copytree(PORTAL, WEB, dirs_exist_ok=True)
        shutil.copytree(ADMIN, WEB/'admin')
        for platform in PLATFORMS:
            files = master_files()
            if platform.startswith('linux-'):
                files.update({'start.sh': ROOT/'Deploy/master/start.sh',
                              'openqz.service': ROOT/'Deploy/master/openqz.service'})
            else:
                files['start.cmd'] = ROOT/'Deploy/master/start.cmd'
            bundle('Master', 'openqz-master', 'openqz', files, platform, args.version)
    finally:
        shutil.rmtree(WEB)
    bundle('Legacy','openqz-legacy','openqz-import',{
        'migrate-qz.py':ROOT/'Deploy/legacy/migrate-qz.py','export-qz.py':ROOT/'Deploy/export-qz.py',
        'verify-qz.py':ROOT/'Deploy/verify-qz.py','legacy-import.md':ROOT/'docs/legacy-import.md'},
        'linux-amd64', args.version)


if __name__=='__main__':
    main()
