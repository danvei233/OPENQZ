#!/usr/bin/env python3
"""Build both Guest executables for both platforms and publish a matched PVE bundle."""
import argparse
import hashlib
import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

controller = Path(__file__).resolve().parents[2]


def compile_go(directory, package, system, output):
    subprocess.run(['go', 'build', '-trimpath', '-ldflags=-s -w', '-o', str(output), package],
                   cwd=directory, check=True, env={**os.environ, 'GOOS': system, 'GOARCH': 'amd64', 'CGO_ENABLED': '0'})


def package(output):
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        work = Path(tmp)
        files = {'controller': work / 'controller'}
        compile_go(controller, './cmd/openqz-controller', 'linux', files['controller'])
        for system, suffix in [('linux', ''), ('windows', '.exe')]:
            for tool in ['agent', 'supervisor']:
                name = f'{system}-{tool}{suffix}'
                compile_go(controller / 'guest', './cmd/guest-' + tool, system, work / name)
                files['payload/' + name] = work / name
        for name in ['inject-debian.sh', 'inject-linux.sh', 'linux-init.sh', 'inject-windows.py', 'guest.toml']:
            path = work / name
            path.write_bytes(Path(__file__).with_name(name).read_bytes().replace(b'\r\n', b'\n'))
            files['payload/guest.toml' if name.endswith('toml') else name] = path
        for name in ['PVE.md', 'GUEST_AGENT.md']:
            files[name] = controller / 'docs' / name
        for path in (controller / 'docs').glob('PVE-GMK-*.png'):
            files[path.name] = path
        sums = ''.join(hashlib.sha256(path.read_bytes()).hexdigest() + '  ' + name + '\n' for name, path in files.items())
        (work / 'SHA256SUMS').write_bytes(sums.encode())
        files['SHA256SUMS'] = work / 'SHA256SUMS'
        archive = work / 'release.tar.gz'
        with tarfile.open(archive, 'w:gz') as tar:
            for name, path in files.items():
                data = path.read_bytes()
                info = tarfile.TarInfo(name)
                info.size = len(data)
                info.mode = 0o700 if name == 'controller' or name.endswith(('.py', '.sh')) or name.startswith('payload/linux-') else 0o600
                tar.addfile(info, io.BytesIO(data))
        with tarfile.open(archive) as tar:
            for line in sums.splitlines():
                digest, name = line.split('  ', 1)
                if hashlib.sha256(tar.extractfile(name).read()).hexdigest() != digest:
                    raise ValueError(name)
        archive.replace(output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output', type=Path)
    package(parser.parse_args().output.resolve())
