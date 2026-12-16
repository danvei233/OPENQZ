"""Package the approved R620 inventory, public host key and offline binaries."""
import hashlib
import json
import sys
import zipfile
from pathlib import Path

root = Path(__file__).resolve().parent
build = Path(sys.argv[1])
out = Path(sys.argv[2])
manifest = json.loads((build / "r620-check.json").read_text())
bindings = [{k: x[k] for k in ("mid", "cid", "guid", "name", "mac", "ip")} for x in manifest["bindings"]]
files = {name: (root / name).read_bytes() for name in
         ("README.md", "r620.py", "rollout.py", "Install-GuestDirect.ps1")}
files["bindings.json"] = json.dumps(bindings, indent=2).encode()
files["r620-host.pub"] = (build / "r620-host.pub").read_bytes()
if not files["r620-host.pub"].startswith(b"ssh-ed25519 ") or len(files["r620-host.pub"].split()) != 2:
    raise ValueError("invalid host public key")
for part in ("guest-agent", "guest-supervisor", "guest.toml"):
    name = "livepayload/linux-" + part
    files[name] = (build / name).read_bytes()
files["windows-online.zip"] = (build / "windows-online.zip").read_bytes()
with zipfile.ZipFile(build / "windows-online.zip") as payload:
    if sorted(payload.namelist()) != ["guest-agent.exe","guest-supervisor.exe","guest.toml"]:
        raise ValueError("unexpected Windows package contents")
    for name in payload.namelist():
        if payload.read(name) != (build / "livepayload" / ("windows-" + name)).read_bytes():
            raise ValueError("unexpected Windows payload")
files["sha256.json"] = json.dumps({k: hashlib.sha256(v).hexdigest() for k, v in files.items()}, indent=2).encode()
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED, compresslevel=3) as archive:
    for name, data in files.items():
        archive.writestr(name, data)
print(out, out.stat().st_size)
