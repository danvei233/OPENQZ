"""Run this from the unpacked R620 online deployment kit."""
import argparse
import getpass
import json
import sys
from urllib.parse import urlsplit
from pathlib import Path

import paramiko
import requests

from rollout import ROOT, digest, run


class Master:
    def __init__(self, origin, username):
        url = urlsplit(origin)
        if url.scheme != "https" or not url.hostname or url.username or url.query or url.fragment:
            raise ValueError("请输入主控 HTTPS 地址")
        self.base = origin.rstrip("/") + "/api/v1/admin/"
        self.session = requests.Session()
        token = self.api("POST", "login", {"username": username, "password": getpass.getpass("主控密码: ")})
        self.session.headers.update({"Authorization": "Bearer " + token["token"]})

    def api(self, method, path, data=None):
        response = self.session.request(method, self.base + path, json=data, timeout=60, allow_redirects=False)
        if response.status_code != 200:
            raise RuntimeError(f"主控请求失败 HTTP {response.status_code}")
        return response.json()

    def q(self, action, i=None, p=None):
        op = {"action": action}
        if i:
            op["instanceId"] = i
        if p:
            op["params"] = p
        return self.api("POST", "managed-hosts/1/query", op)


def main():
    parser = argparse.ArgumentParser(description="R620 在线部署 GuestAgent（仅清单指定实例）")
    parser.add_argument("--master", required=True)
    parser.add_argument("--admin", default="admin")
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=22)
    parser.add_argument("--user", required=True)
    parser.add_argument("--ids", type=int, nargs="+", required=True)
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--workers", type=int, choices=(1,2,3), default=2)
    parser.add_argument("--report", type=Path, default=Path("result.json"))
    args = parser.parse_args()
    files = json.loads((ROOT / "sha256.json").read_text())
    for name, expected in files.items():
        if digest(ROOT / name) != expected:
            raise ValueError("文件校验失败: " + name)
    bindings = json.loads((ROOT / "bindings.json").read_text())
    selected = [x for x in bindings if x["mid"] in args.ids]
    if len(selected) != len(args.ids):
        raise ValueError("实例编号重复或超出 R620 接管清单")
    master = Master(args.master, args.admin)
    secret = getpass.getpass("R620 宿主机 SSH 密码: ")
    folder = "C:/ProgramData/OpenQZControllerR620"

    def connect():
        client = paramiko.SSHClient()
        name = args.host if args.port == 22 else f"[{args.host}]:{args.port}"
        entry = paramiko.hostkeys.HostKeyEntry.from_line(name + " " + (ROOT / "r620-host.pub").read_text().strip())
        client.get_host_keys().add(name, entry.key.get_name(), entry.key)
        client.connect(args.host, args.port, username=args.user, password=secret,
                       look_for_keys=False, allow_agent=False, timeout=10)
        return client

    if args.apply:
        with connect() as host, host.open_sftp() as s:
            archive = ROOT / "windows-online.zip"
            for local, remote in [(archive, "windows-online-"+digest(archive)[:12]+".zip"),
                                  (ROOT / "Install-GuestDirect.ps1", "Install-GuestDirect.ps1")]:
                path = folder + "/" + remote
                try:
                    s.stat(path)
                except FileNotFoundError:
                    s.put(str(local), path)
    result = run(master, connect, folder, ROOT, selected, args.apply, args.workers)
    args.report.write_text(json.dumps(result, indent=2), encoding="utf-8")
    accepted = {"off", "online", "enrolled"}
    if not args.apply:
        accepted.add("ready")
    return int(any(x["state"] not in accepted for x in result))


if __name__ == "__main__":
    sys.exit(main())
