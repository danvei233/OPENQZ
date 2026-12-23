"""Check a controller update against the PVE archive or installed Hyper-V service."""

import argparse
import gzip
import hashlib
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile


def verify(binary, update, version):
    with update.open("rb") as raw:
        # The updater requires a named gzip member, not a tar or an anonymous stream.
        header = raw.read(10)
        name = binary.name.encode("ascii") + b"\0"
        if header[:4] != b"\x1f\x8b\x08\x08" or raw.read(len(name)) != name:
            raise ValueError(f"Expected gzip member {binary.name} in {update}")
    with gzip.open(update, "rb") as src, binary.open("rb") as installed:
        if hashlib.file_digest(src, "sha256").digest() != hashlib.file_digest(installed, "sha256").digest():
            raise ValueError(f"{update} does not match {binary}")
    actual = subprocess.check_output([binary, "--version"], text=True).strip()
    if actual != version:
        raise ValueError(f"Expected {version}, got {actual!r} from {binary}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("dist", type=Path)
    parser.add_argument("version")
    parser.add_argument("--installed", type=Path, help="Hyper-V MSI installation directory")
    args = parser.parse_args()
    if args.installed:
        verify(args.installed / "openqz-controller.exe",
               args.dist / "OpenQZ-Controller-HyperV-windows-amd64.gz", args.version)
        return
    base = args.dist / "OpenQZ-Controller-PVE-linux-amd64"
    with tempfile.TemporaryDirectory() as temp:
        binary = Path(temp) / "openqz-controller"
        with tarfile.open(base.with_suffix(".tar.gz")) as archive:
            member = archive.getmember("openqz-pve/openqz-controller")
            with archive.extractfile(member) as src, binary.open("wb") as dst:
                shutil.copyfileobj(src, dst)
            binary.chmod(member.mode)
        verify(binary, base.with_suffix(".gz"), args.version)


if __name__ == "__main__":
    main()
