"""Build the standalone template and adoption ZIPs from this checkout."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[2]
TOOLS = ROOT / 'Controller/tools'
IMAGES = TOOLS / 'guest-images'
ALPINE = 'https://dl-cdn.alpinelinux.org/alpine/v3.22/'
ISO = 'alpine-virt-3.22.2-x86_64.iso'
MEDIA = {
    ISO: 'b6c45d69829b1b0416ada798353805099d57b8bef9093b85a8319fe5373595d5',
    'lvm2-2.03.32-r0.apk': 'b92175a795acbbd8888b660d728adcf70a144063fa1c8fbd113519253d7bde6b',
    'lvm2-libs-2.03.32-r0.apk': '1af66af7fcf6224989897ab5219fbc1da828c2d61a9ca1b4b687e3db9da08482',
    'device-mapper-event-libs-2.03.32-r0.apk': '184d4c0c9f3b1c5dcfbf16a6a6ae934ff120fe15d80b68382e03d073407307c3',
    'device-mapper-libs-2.03.32-r0.apk': '2b1e8bbf13cc79d1909b31e505f06ce149c9855971f398695d63b100d250a000',
    'libaio-0.3.113-r2.apk': '134e1f267675f26fb7ea69010fd482b39f43fa002e11af5b60444acc00da6d32',
}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def build_helper(guest, tmp, cache):
    import pycdlib

    sources = []
    for name, checksum in MEDIA.items():
        url = ALPINE + ('releases' if name == ISO else 'main') + '/x86_64/' + name
        path = tmp / name
        if cache:
            path.write_bytes((cache / name).read_bytes())
        else:
            subprocess.run(['curl', '-fsSL', '--retry', '3', '--max-time', '180',
                            '-o', str(path), url], check=True)
        if digest(path.read_bytes()) != checksum:
            raise ValueError('Invalid Alpine download: ' + name)
        sources.append(f'{checksum}  {url}')
    helper = tmp / 'helper.iso'
    subprocess.run([sys.executable, IMAGES / 'build-linux-helper.py', tmp / ISO, helper, guest, tmp],
                   check=True)
    iso = pycdlib.PyCdlib()
    iso.open(str(helper))
    try:
        if not iso.eltorito_boot_catalog:
            raise ValueError('Missing helper boot catalog')
        seed = io.BytesIO()
        iso.get_file_from_iso_fp(seed, rr_path='/openqz.apkovl.tar.gz')
        seed.seek(0)
        with tarfile.open(fileobj=seed, mode='r:gz') as tar:
            for name in ('guest-agent', 'guest-supervisor', 'guest.toml'):
                expected = (guest / ('linux-' + name)).read_bytes()
                if name == 'guest.toml':
                    expected = expected.replace(b'\r\n', b'\n')
                if tar.extractfile('opt/seed/' + name).read() != expected:
                    raise ValueError('Mismatched helper payload: ' + name)
            for name, checksum in MEDIA.items():
                if name.endswith('.apk') and digest(tar.extractfile('opt/apks/' + name).read()) != checksum:
                    raise ValueError(name)
    finally:
        iso.close()
    return helper.read_bytes(), ('\n'.join(sources) + '\n').encode()


def templates(guest, tmp, cache):
    files = {'README.md': (ROOT / 'docs/templates.md').read_bytes()}
    for script in ('Inject-Guest.ps1', 'New-LinuxGuestTemplate.ps1', 'New-WindowsGuestTemplate.ps1'):
        files[script] = (IMAGES / script).read_bytes()
    helper, sources = build_helper(guest, tmp, cache)
    files['ALPINE-SOURCES.txt'] = sources
    artifacts = {'helper.iso': helper}
    for name in ('guest-agent.exe', 'guest-supervisor.exe', 'guest.toml'):
        artifacts['windows/' + name] = (guest / ('windows-' + name)).read_bytes()
    files['artifacts/hashes.json'] = json.dumps({n: digest(b) for n, b in artifacts.items()}).encode()
    files.update({'artifacts/' + n: b for n, b in artifacts.items()})
    for name in ('inject-linux.sh', 'linux-init.sh', 'inject-windows.py', 'guest.toml'):
        key = 'payload/guest.toml' if name == 'guest.toml' else name
        files['pve/' + key] = (TOOLS / 'pve' / name).read_bytes().replace(b'\r\n', b'\n')
    for os_name, suffix in [('windows', '.exe'), ('linux', '')]:
        for program in ('agent', 'supervisor'):
            data = (guest / f'{os_name}-guest-{program}{suffix}').read_bytes()
            if b'enrollment_port' not in data:
                raise ValueError(f'Invalid payload: {os_name}-{program}')
            files[f'pve/payload/{os_name}-{program}{suffix}'] = data
    return files


def publish(path, files):
    files = {**files, 'LICENSE': (ROOT / 'LICENSE').read_bytes()}
    sums = {key: digest(value) for key, value in files.items()}
    manifest = ''.join(f'{value}  {key}\n' for key, value in sums.items()).encode()
    with tempfile.TemporaryDirectory(dir=path.parent) as temp:
        stage = Path(temp) / path.name
        with zipfile.ZipFile(stage, 'w', zipfile.ZIP_DEFLATED) as archive:
            for name, data in files.items():
                archive.writestr(name, data)
            archive.writestr('SHA256SUMS', manifest)
        with zipfile.ZipFile(stage) as archive:
            for name, checksum in sums.items():
                if digest(archive.read(name)) != checksum:
                    raise ValueError(name)
        stage.replace(path)
    print(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--guest', type=Path, required=True)
    parser.add_argument('--alpine-cache', type=Path, help='Offline directory with verified ISO and APKs')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as work:
        publish(args.output / 'OpenQZ-GuestInjector-amd64.zip',
                templates(args.guest, Path(work), args.alpine_cache))
    files = {'README.md': (ROOT / 'docs/adoption.md').read_bytes()}
    for name in ('adopt.py', 'Export-HyperV.ps1', 'mapping.example.json'):
        files[name] = (TOOLS / 'adoption' / name).read_bytes()
    publish(args.output / 'OpenQZ-Adoption.zip', files)


if __name__ == '__main__':
    main()
