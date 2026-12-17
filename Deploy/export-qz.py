#!/usr/bin/env python3
"""Capture the old QZ database without updating its tables or configuration."""
import configparser
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys


TABLES = """
admin_admin admin_role admin_admin_role admin_admin_permission admin_role_permission
admin_permission host_vps servers_node servers_area servers_line servers_line_setting
servers_line_setting_other servers_line_price servers_image_config servers_image_line
servers_ip_pool servers_ipv4 servers_ipv4_private servers_ipv4_nat user backup_vps
snapshot_vps firewall_vps forward_domain_vps forward_port_vps config product task
""".split()


def main(source, archive):
    source, archive = Path(source), Path(archive)
    os.umask(0o077)
    php = source / "config/database.php"
    config = php.read_text(encoding="utf-8-sig") if php.is_file() else ""
    env = configparser.ConfigParser(interpolation=None, strict=False)
    dotenv = source / ".env"
    try:
        env.read_string("[root]\n" + (dotenv.read_text(encoding="utf-8-sig") if dotenv.is_file() else ""))
    except configparser.Error:
        raise ValueError("Unable to parse the Qingzhou .env file") from None
    db = next((env[section] for section in env if section.lower() == "database"), {})

    def get(key, default=""):
        value = db.get(key, env["root"].get("database." + key))
        if value is not None:
            return value.strip().strip("'\"")
        match = re.search(
            rf"""'{key}'\s*=>\s*env\(\s*['"][^'"]+['"]\s*,\s*(['"])(.*?)\1\s*\)""",
            config,
        )
        return match[2] if match else default

    prefix, database = get("prefix", "cloud_"), get("database")
    if not re.fullmatch(r"[A-Za-z0-9_]*", prefix) or not re.fullmatch(r"[A-Za-z0-9_]+", database):
        raise ValueError("Unexpected database identifier")
    if not get("username"):
        raise ValueError("Missing database username in .env or config/database.php")
    args = [
        "--default-character-set=utf8mb4", "-h", get("hostname", "localhost"),
        "-P", get("hostport", "3306"), "-u", get("username"), database,
    ]
    auth = dict(os.environ, MYSQL_PWD=get("password"))
    mysql = ["mysql", "--no-defaults", "--batch", "--skip-column-names", "--raw", *args]

    def query(sql):
        return subprocess.check_output(mysql, input=sql, env=auth, encoding="utf-8")

    non_transactional = query(
        "SELECT TABLE_NAME FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() "
        "AND TABLE_TYPE='BASE TABLE' AND ENGINE <> 'InnoDB';"
    ).splitlines()
    for table in non_transactional:
        if not re.fullmatch(r"[A-Za-z0-9_]+", table):
            raise ValueError("Unexpected source table identifier")
        if table in {prefix + tag for tag in TABLES}:
            raise ValueError("A conversion table is non-transactional; snapshot requires a coordinated freeze")
    if non_transactional:
        # Archive-only tables are copied without write locks. InnoDB conversion
        # tables have a consistent view within the separate read-only transaction.
        print(f"Archive includes {len(non_transactional)} non-transactional tables without locks.")

    statements = ["SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ;",
                  "START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY;"]
    for tag in TABLES:
        table = prefix + tag
        cols = [line.split("\t")[0] for line in query(f"SHOW COLUMNS FROM `{table}`;").splitlines()]
        if not cols or any(not re.fullmatch(r"[A-Za-z0-9_]+", col) for col in cols):
            raise ValueError("Unexpected source column identifier")
        values = ", ".join(f"'{c}', CAST(`{c}` AS CHAR CHARACTER SET utf8mb4)" for c in cols)
        order = " ORDER BY `id`" if "id" in cols else ""
        statements.append(f"SELECT JSON_ARRAY('{tag}', JSON_OBJECT({values})) FROM `{table}`{order};")
    statements.append("COMMIT;")

    dump = archive / "legacy.sql.gz"
    staging_dump = archive / "legacy.sql.gz.partial"
    dump_help = subprocess.check_output(["mysqldump", "--no-defaults", "--help"])
    options = ["--no-defaults", "--single-transaction", "--skip-lock-tables", "--hex-blob", "--triggers"]
    for option in ("--no-tablespaces", "--set-gtid-purged=OFF", "--column-statistics=0"):
        if option.split("=")[0].encode() in dump_help:
            options.append(option)
    with staging_dump.open("xb") as target, gzip.GzipFile(fileobj=target, mode="wb", compresslevel=6) as zipped:
        with subprocess.Popen(
            ["mysqldump", *options, *args],
            env=auth, stdout=subprocess.PIPE,
        ) as proc:
            shutil.copyfileobj(proc.stdout, zipped)
            if proc.wait():
                raise RuntimeError("MySQL backup failed")
    staging_dump.rename(dump)
    tables = {name: [] for name in TABLES}
    for line in query("\n".join(statements)).rstrip("\n").split("\n"):
        if not line:
            continue
        kind, row = json.loads(line)
        tables[kind].append({key: "" if value is None else value for key, value in row.items()})
    with (archive / "legacy-rows.json").open("x", encoding="utf-8") as stream:
        json.dump(tables, stream, ensure_ascii=False)
    with dump.open("rb") as stream:
        digest = hashlib.sha256()
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    (archive / "legacy.sql.gz.sha256").write_text(f"{digest.hexdigest()}  legacy.sql.gz\n", encoding="ascii")
    print(json.dumps({name: len(rows) for name, rows in tables.items()}, sort_keys=True))


if __name__ == "__main__":
    main(*sys.argv[1:])
