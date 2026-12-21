"""Build one host-controller release from the checked-out tree."""

import argparse
import gzip
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
CONTROLLER = HERE.parents[1] / "Controller"
WIX = "4.0.6"


def version(value):
    value = value.removeprefix("v")
    if not re.fullmatch(r"\d{1,3}\.\d{1,3}\.\d{1,5}", value, re.ASCII):
        raise argparse.ArgumentTypeError("expected X.Y.Z or vX.Y.Z")
    parts = list(map(int, value.split(".")))
    if any(n > limit for n, limit in zip(parts, (255, 255, 65535))):
        raise argparse.ArgumentTypeError("MSI version exceeds 255.255.65535")
    return ".".join(map(str, parts))


def build_payload(work, windows):
    shutil.copyfile(CONTROLLER.parent / "LICENSE", work / "LICENSE")
    panel = CONTROLLER / "panelweb"
    npm = "npm.cmd" if os.name == "nt" else "npm"
    subprocess.run([npm, "ci", "--no-audit", "--no-fund", "--replace-registry-host=always"],
                   cwd=panel, check=True)
    subprocess.run([npm, "run", "build"], cwd=panel, check=True,
                   env=dict(os.environ, OPENICE_DEV_DEBUG="0"))
    env = dict(os.environ, CGO_ENABLED="0", GOARCH="amd64", GOOS="windows" if windows else "linux")
    for name, package in (("openqz-controller", "./cmd/openqz-controller"),
                          ("openqz-pki", "./tools/guest-images/pki")):
        binary = work / (name + (".exe" if windows else ""))
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
                        "-o", binary, package], cwd=CONTROLLER, env=env, check=True)
    if windows:
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-tags=production",
                        "-ldflags=-s -w -H windowsgui", "-o", work / "openqz-desktop.exe",
                        "./cmd/openqz-desktop"], cwd=CONTROLLER, env=env, check=True)
    port = 47123 if windows else 48123
    guest = {
        "control_port": port, "rescue_port": port + 1,
        "file_port": port + 2, "enrollment_port": port + 3,
        "peer_ca": "pki/ca.pem", "certificate": "pki/server.pem",
        "private_key": "pki/server-key.pem", "signing_ca": "pki/ca.pem",
        "signing_key": "pki/signing-key.pem", "guests": [],
    }
    (work / "guest-service.json").write_text(json.dumps(guest, indent=2) + "\n",
                                             encoding="ascii", newline="\n")


def build_pve(work, output, release):
    (work / "VERSION").write_text(release + "\n", encoding="ascii", newline="\n")
    payload = [work / name for name in ("openqz-controller", "openqz-pki", "guest-service.json", "VERSION")]
    payload += [HERE / "install.sh", HERE / "openqz-pve.service", work / "LICENSE"]
    with output.open("wb") as raw, gzip.GzipFile(filename="", fileobj=raw, mode="wb", mtime=0) as gz:
        with tarfile.open(fileobj=gz, mode="w|") as archive:
            for path in payload:
                info = tarfile.TarInfo(f"openqz-pve/{path.name}")
                info.size = path.stat().st_size
                info.mode = 0o755 if path.name in ("openqz-controller", "openqz-pki", "install.sh") else 0o644
                with path.open("rb") as src:
                    archive.addfile(info, src)


def build_msi(work, output, release):
    tools = work / "tools"
    subprocess.run(["dotnet", "tool", "install", "wix", "--tool-path", tools, "--version", WIX],
                   check=True)
    subprocess.run([tools / "wix.exe", "build", "-arch", "x64", "-d", f"Version={release}",
                    "-d", f"Payload={work}", "-d", f"Source={HERE}", "-pdbtype", "none",
                    "-o", output, HERE / "hyperv.wxs"], cwd=work, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=["pve", "hyperv"])
    parser.add_argument("--version", type=version, default="0.0.1")
    parser.add_argument("--out", type=Path, default=CONTROLLER / "dist")
    args = parser.parse_args()
    windows = args.target == "hyperv"
    if windows and os.name != "nt":
        parser.error("Hyper-V MSI builds require Windows with the .NET SDK")
    suffix = "HyperV-windows-amd64.msi" if windows else "PVE-linux-amd64.tar.gz"
    target = args.out.resolve() / f"OpenQZ-Controller-{suffix}"
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="openqz-build-") as temp:
        work = Path(temp)
        build_payload(work, windows)
        builder = build_msi if windows else build_pve
        builder(work, work / target.name, args.version)
        shutil.copyfile(work / target.name, target)
    print(target)


if __name__ == "__main__":
    main()
