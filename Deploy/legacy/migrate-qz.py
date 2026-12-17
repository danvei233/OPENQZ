#!/usr/bin/env python3
"""Capture Qingzhou and migrate into an offline, newly installed OpenQZ master."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", required=True, type=Path,
                        help="Qingzhou application directory or trusted legacy-rows.json")
    parser.add_argument("--config", type=Path, default=Path("openqz.json"))
    parser.add_argument("--archive", type=Path, help="new private output directory")
    parser.add_argument("--importer", type=Path, help="openqz-import executable")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--dry-run", action="store_true", help="read-only master preview (default)")
    mode.add_argument("--apply", action="store_true", help="commit into a fresh offline master")
    args = parser.parse_args()
    os.umask(0o077)
    tools = Path(__file__).resolve().parent
    if not (tools / "export-qz.py").is_file():
        tools = tools.parent
    importer = args.importer or tools / ("openqz-import.exe" if os.name == "nt" else "openqz-import")
    if not importer.is_file():
        parser.error("openqz-import missing; specify --importer")
    config = json.loads(args.config.read_text(encoding="utf-8"))
    if not all(config.get(k) for k in ("dbDriver", "dbDSN", "storageKey")):
        parser.error("complete /install first and use its openqz.json")
    if not args.source.exists():
        parser.error("source path missing")
    archive = args.archive
    if archive:
        archive.mkdir(mode=0o700)
    else:
        archive = Path(tempfile.mkdtemp(prefix="legacy-archive-", dir="."))
    print(f"Private archive: {archive.resolve()}", file=sys.stderr, flush=True)
    source = archive / "legacy-rows.json"
    if args.source.is_dir():
        subprocess.run([sys.executable, tools / "export-qz.py", args.source, archive],
                       stdout=sys.stderr, check=True)
    else:
        shutil.copyfile(args.source, source)

    def run(command, name):
        with (archive / name).open("xb") as report:
            result = subprocess.run(command, stdout=report, stderr=subprocess.PIPE)
        if result.returncode:
            (archive / "error.log").write_bytes(result.stderr)
            raise SystemExit(f"{name}: {result.stderr.decode('utf-8', errors='replace').strip()}")
        print((archive / name).read_text(encoding="utf-8"), end="",
              file=sys.stdout if name == "report.json" else sys.stderr, flush=True)

    cmd = [importer.resolve(), "-source", source, "-config", args.config]
    run([*cmd, "-apply" if args.apply else "-dry-run"], "report.json")
    if args.apply and config["dbDriver"] == "sqlite":
        print("Import committed. Verifying SQLite...", file=sys.stderr, flush=True)
        run([sys.executable, "-E", tools / "verify-qz.py", source, config["dbDSN"],
             archive / "report.json"], "verification.json")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(str(exc))
