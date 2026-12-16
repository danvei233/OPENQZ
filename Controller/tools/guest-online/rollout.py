"""Online R620 Guest deployment. Input is an explicit list of approved bindings."""
import hashlib
import base64
import ipaddress
import json
import re
import time
import uuid
import paramiko
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor

ROOT = Path(__file__).resolve().parent


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def windows(host, folder, vm, password, bundle, apply):
    name = "Install-GuestDirect.ps1"
    data = dict(guid=vm["guid"], name=vm["name"], mac=vm["mac"],
                password=password, digest=digest(bundle), install=apply)
    script = folder + "/" + name
    with host.open_sftp() as s:
        with s.open(script, "rb") as handle:
            if hashlib.sha256(handle.read()).hexdigest() != digest(ROOT / name):
                return "script_mismatch"
    stdin, stdout, _ = host.exec_command(
        'powershell.exe -NoProfile -NonInteractive -File "' + script + '"', timeout=100)
    try:
        stdin.write(json.dumps(data, ensure_ascii=True) + "\n")
        stdin.flush()
        stdin.channel.shutdown_write()
        lines = stdout.read().decode("utf-8", "replace").splitlines()
        if lines and lines[-1] in {"ready", "started", "existing", "driver", "architecture", "space",
                                   "direct_timeout", "direct_invalid_credentials",
                                   "failed:binding", "failed:package", "failed:direct", "failed:preflight",
                                   "failed:copy", "failed:install", "failed:request"}:
            return lines[-1]
        return "direct_error"
    finally:
        stdout.channel.close()


def status(master, vm):
    return master.q("guest.status", vm["cid"])["result"]


def host_query(host, script):
    code = "$ErrorActionPreference='Stop';" + script
    command = "powershell.exe -NoProfile -NonInteractive -EncodedCommand " + base64.b64encode(code.encode("utf-16le")).decode()
    _, out, _ = host.exec_command(command, timeout=25)
    data = out.read()
    if out.channel.recv_exit_status():
        raise ValueError("host check")
    return json.loads(data)


def linux(host, vm, credential, package, apply):
    ip = str(ipaddress.IPv4Address(vm["ip"]))
    if not ip.startswith("192.168.9.") or not re.fullmatch("[0-9A-F]{12}", vm["mac"]):
        return "address_mismatch"
    guid = str(uuid.UUID(vm["guid"]))
    known = host_query(host, r'''
$known=Join-Path $env:USERPROFILE '.ssh\known_hosts'
$keys=@()
if(Test-Path $known){$keys=@(ssh-keygen -F 'IPADDR' -f $known | Where-Object {$_ -notmatch '^#'} | ForEach-Object {
    $parts=$_ -split '\s+'
    @{type=$parts[1];key=$parts[2]}
})}
ConvertTo-Json -InputObject $keys -Compress
exit 0'''.replace("IPADDR", ip))
    # Bind the SSH endpoint to the Hyper-V NAT adapter before authentication.
    channel = host.get_transport().open_channel("direct-tcpip", (ip, 22), ("127.0.0.1", 0), timeout=10)
    channel.settimeout(15)
    with paramiko.Transport(channel) as ssh:
        if known:
            options = ssh.get_security_options()
            options.key_types = tuple(k for k in options.key_types if any(
                k == rec["type"] or (rec["type"] == "ssh-rsa" and k.startswith("rsa-sha2-")) for rec in known))
            if not options.key_types:
                return "host_key_type"
        ssh.start_client(timeout=12)
        key = ssh.get_remote_server_key()
        proof = host_query(host, r'''
$vm=Get-VM -Id 'GUID'
$nic=@($vm|Get-VMNetworkAdapter|Where-Object {$_.MacAddress -eq 'MACADDR' -and $_.SwitchName -eq 'nat'})
$local=Get-NetIPAddress -IPAddress 192.168.9.254
$peer=Get-NetNeighbor -InterfaceIndex $local.InterfaceIndex -IPAddress 'IPADDR'
$active=@(Get-CimInstance -Namespace root/virtualization/v2 -ClassName Msvm_VirtualSystemSettingData|Where-Object {$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized'})
$cfg=$active|Where-Object {$_.VirtualSystemIdentifier -eq 'GUID'}
$owners=@(Get-CimInstance -Namespace root/virtualization/v2 -ClassName Msvm_SyntheticEthernetPortSettingData |
 Where-Object {$_.Address -eq 'MACADDR' -and $_.StaticMacAddress -and $_.InstanceID -match '^Microsoft:([^\\]+)\\'} |
 ForEach-Object {$Matches[1]}|Where-Object {$_ -in $active.VirtualSystemIdentifier}|Sort-Object -Unique)
@{ok=($vm.State -eq 'Running' -and $nic.Count -eq 1 -and $peer.LinkLayerAddress.Replace('-','') -eq 'MACADDR');bios=$cfg.BIOSGUID;unique=($owners.Count -eq 1 -and $owners[0] -eq 'GUID')}|ConvertTo-Json -Compress
exit 0'''.replace("'GUID'", "'"+guid+"'").replace("MACADDR", vm["mac"]).replace("IPADDR", ip))
        if not proof["ok"]:
            return "address_mismatch"
        if known and key.get_base64() not in [k["key"] for k in known]:
            return "host_key_changed"
        if not known and ip not in vm.get("reported", []) and not proof["unique"]:
            return "host_key_required"
        ssh.auth_password("root", credential(), fallback=False)
        def command(script, timeout=30):
            with ssh.open_session(timeout=10) as ch:
                ch.settimeout(timeout)
                ch.exec_command(script)
                data = ch.makefile("rb").read(4096)
                if ch.recv_exit_status():
                    raise RuntimeError("guest operation")
                return data.decode().strip()
        bios = str(uuid.UUID(proof["bios"]))
        info = command("""set -eu
test "$(id -u)" = 0
cat /sys/class/dmi/id/product_uuid
uname -m
if test -e /opt/openqz-guest || systemctl cat openqz-guest-supervisor.service >/dev/null 2>&1; then echo existing
elif ! test -d /run/systemd/system; then echo init
elif test "$(df -Pk /opt | awk 'END{print $4}')" -lt 262144; then echo space
elif ! test -d /sys/module/hv_sock && ! modprobe -n hv_sock >/dev/null 2>&1; then echo driver
else echo ready; fi""").splitlines()
        if len(info) != 3 or info[0].lower() not in (bios, str(uuid.UUID(bytes_le=uuid.UUID(bios).bytes))):
            return "bios_mismatch"
        if info[1] != "x86_64":
            return "architecture"
        if info[2] != "ready" or not apply:
            return info[2] if info[2] in ("existing","init","space","driver","ready") else "unknown"
        folder = "/opt/.openqz-" + uuid.uuid4().hex
        checks = []
        with paramiko.SFTPClient.from_transport(ssh) as s:
            s.get_channel().settimeout(45)
            s.mkdir(folder, mode=0o700)
            for name in ["guest-agent", "guest-supervisor", "guest.toml"]:
                src = package / "livepayload" / ("linux-" + name)
                s.put(str(src), folder + "/" + name)
                checks.append(digest(src) + "  " + name)
        command("""set -eu
cd """ + folder + """
sha256sum -c <<'CHECK'
""" + "\n".join(checks) + """
CHECK
chmod 700 guest-agent guest-supervisor
chmod 600 guest.toml
test -d /sys/module/hv_sock || modprobe hv_sock
test ! -e /opt/openqz-guest
mv -T -n "$PWD" /opt/openqz-guest
cd /opt/openqz-guest
if command -v restorecon >/dev/null; then restorecon -R /opt/openqz-guest; fi
./guest-supervisor install
./guest-supervisor start
systemctl is-active --quiet openqz-guest-supervisor
""")
        return "started"


def target(master, vm, machines):
    entry = machines.get(vm["cid"])
    if not entry or entry["guid"].lower() != vm["guid"].lower() or entry["name"] != vm["name"]:
        return "binding_mismatch"
    if entry["state"] != "Running":
        return "off"
    item = status(master, vm)
    if item["state"] == "online":
        return "online"
    if (item["state"], item.get("reasonCode")) != ("not_configured", "awaiting_enrollment"):
        return "registered"
    if not any(n.get("role") == "nat" and n["mac"] == vm["mac"] for n in entry["nics"]):
        return "nic_mismatch"
    return "ready"


def run(master, connect, folder, package, selected, apply=False, workers=2):
    machines = {x["id"]: x for x in master.q("list", p={"refresh": True})["result"]}
    for key in ["mid", "cid", "guid", "ip"]:
        if len({x[key] for x in selected}) != len(selected):
            raise ValueError("重复目标 " + key)

    def process(vm):
        state = target(master, vm, machines)
        if state != "ready":
            return state
        info = master.api("GET", f"instances/{vm['mid']}")
        if (str(info["controllerHostId"]) != "1" or int(info["controllerInstanceId"]) != vm["cid"]
                or info["name"] != vm["name"] or vm["ip"] not in info["ipAddresses"]
                or info["state"] != "running" or str(info["nodeId"]) != "1396"):
            return "master_mismatch"
        with connect() as host:
            def credential():
                value = master.api("GET", f"instances/{vm['mid']}/credentials")["systemPassword"]
                if not value:
                    raise ValueError("missing")
                return value
            if info["osType"] == "windows":
                result = windows(host, folder, vm, credential(), package / "windows-online.zip", apply)
            else:
                reported = next(n["addresses"] for n in machines[vm["cid"]]["nics"] if n["mac"] == vm["mac"])
                result = linux(host, dict(vm, reported=reported), credential, package, apply)
        if result == "started":
            for _ in range(15):
                time.sleep(2)
                report = status(master, vm)
                if report["state"] == "online":
                    actual = report["environment"]["os"]
                    if actual != ("windows" if info["osType"] == "windows" else "linux"):
                        return "os_mismatch"
                    return "enrolled"
            return "pending"
        return result

    def safe(vm):
        start = time.monotonic()
        try:
            state = process(vm)
        except Exception as ex:
            state = type(ex).__name__
        record = {"id": vm["mid"], "state": state, "seconds": round(time.monotonic()-start, 1)}
        print(json.dumps(record), flush=True)
        return record

    with ThreadPoolExecutor(max_workers=max(1, min(workers, 3))) as pool:
        return list(pool.map(safe, selected))
