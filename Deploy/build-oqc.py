"""Build the downloadable oqc clients before the portal Vite build."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import hashlib, os, subprocess

root = Path(__file__).resolve().parents[1]
public = root / 'Frontend/portal/public/downloads/oqc'

def build(target):
    system, arch = target.split('-')
    out = public / target / ('oqc.exe' if system == 'windows' else 'oqc')
    out.parent.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED='0')
    subprocess.run(['go','build','-trimpath','-ldflags=-s -w','-o',str(out),'./cmd/oqc'], cwd=root/'Backend', env=env, check=True)
    print(target, out.stat().st_size, flush=True)
    return hashlib.sha256(out.read_bytes()).hexdigest() + '  ' + out.relative_to(public).as_posix() + '\n'

if __name__ == '__main__':
    targets = [s+'-'+a for s in ('windows','linux') for a in ('amd64','arm64','386')]
    with ThreadPoolExecutor(max_workers=3) as pool:
        checksums = ''.join(pool.map(build, targets))
    (public / 'SHA256SUMS').write_text(checksums, encoding='ascii', newline='\n')
