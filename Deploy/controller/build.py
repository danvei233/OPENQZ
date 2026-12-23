"""Build a controller installer and its matching single-executable update."""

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
    if value == "dev":
        return value
    # Continue accepting bare numeric versions from local packaging scripts.
    if not value.startswith(("v", "V")):
        value = "v" + value
    number = r"(?:0|[1-9][0-9]*)"
    if not re.fullmatch(rf"[vV]{number}\.{number}\.{number}(?:-beta\.{number})?", value):
        raise argparse.ArgumentTypeError("expected vX.Y.Z, vX.Y.Z-beta.N or dev")
    parts = list(map(int, msi_version(value).split(".")))
    if any(n > limit for n, limit in zip(parts, (255, 255, 65535))):
        raise argparse.ArgumentTypeError("MSI version exceeds 255.255.65535")
    return value


def msi_version(release):
    return "0.0.1" if release == "dev" else release[1:].split("-", 1)[0]


def build_payload(work, windows, release):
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
        flags = "-s -w"
        if name == "openqz-controller":
            flags += f" -X main.version={release}"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", f"-ldflags={flags}",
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
    subprocess.run([tools / "wix.exe", "build", "-arch", "x64", "-d", f"Version={msi_version(release)}",
                    "-d", f"Payload={work}", "-d", f"Source={HERE}", "-pdbtype", "none",
                    "-o", output, HERE / "hyperv.wxs"], cwd=work, check=True)


def build_update(binary, output):
    with binary.open("rb") as src, output.open("wb") as raw:
        with gzip.GzipFile(filename=binary.name, mode="wb", fileobj=raw, compresslevel=6, mtime=0) as gz:
            shutil.copyfileobj(src, gz)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=["pve", "hyperv"])
    parser.add_argument("--version", type=version, default="dev")
    parser.add_argument("--out", type=Path, default=CONTROLLER / "dist")
    args = parser.parse_args()
    windows = args.target == "hyperv"
    if windows and os.name != "nt":
        parser.error("Hyper-V MSI builds require Windows with the .NET SDK")
    platform = "HyperV-windows-amd64" if windows else "PVE-linux-amd64"
    base = args.out.resolve() / f"OpenQZ-Controller-{platform}"
    target = base.with_suffix(".msi" if windows else ".tar.gz")
    update = base.with_suffix(".gz")
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="openqz-build-") as temp:
        work = Path(temp)
        build_payload(work, windows, args.version)
        builder = build_msi if windows else build_pve
        builder(work, work / target.name, args.version)
        binary = work / ("openqz-controller.exe" if windows else "openqz-controller")
        build_update(binary, work / update.name)
        shutil.copyfile(work / target.name, target)
        shutil.copyfile(work / update.name, update)
    print(target)
    print(update)


if __name__ == "__main__":
    main()
