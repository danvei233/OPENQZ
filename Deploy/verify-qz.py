#!/usr/bin/env python3
"""Reconcile an OpenQZ import against its private source snapshot."""
import collections
import hashlib
import ipaddress
import json
from pathlib import Path
import sqlite3
import sys


def stable_id(kind, old):
    return hashlib.sha256(f"openqz/legacy/v1/{kind}/{old}".encode()).hexdigest()[:32]


def valid_ipv4(value):
    try:
        ip = ipaddress.IPv4Address(value.strip())
        return str(ip) if int(ip) else ""
    except ValueError:
        return ""


def verify(source, database, report):
    src = json.loads(Path(source).read_text())
    imported = json.loads(Path(report).read_text())["imported"]
    with sqlite3.connect(Path(database).resolve().as_uri() + "?mode=ro", uri=True) as db:
        assert db.execute("PRAGMA quick_check").fetchall() == [("ok",)], "SQLite integrity"
        rows = db.execute(
            "SELECT id,name,node_id,state,network_disabled,network_json,panel_hash,busy_task "
            "FROM openqz_instances"
        )
        found = {row[0]: row[1:] for row in rows}
        states = {"2": "running", "3": "stopped", "10": "locked"}
        platforms = collections.Counter()
        inventory_ips = collections.defaultdict(set)
        expected_claims = set()
        expected_ids = set()
        excluded = []
        compatible_credentials = 0
        for row in src["host_vps"]:
            old_id = row["id"]
            iid = stable_id("instance", old_id)
            state = states.get(row["state"])
            if not state or row["from_type"] != "1" or row["is_delete"] not in ("", "0"):
                assert iid not in found, f"Unexpected imported instance {old_id}"
                excluded.append(old_id)
                continue
            expected_ids.add(iid)
            assert iid in found, f"Missing instance {old_id}"
            name, node, actual_state, disabled, network_json, password_hash, busy = found[iid]
            assert name == row["host_name"], f"Name mismatch for instance {old_id}"
            assert node == stable_id("node", row["node_id"]), f"Node mismatch for instance {old_id}"
            assert state == actual_state and bool(disabled) == (row["close_network"] == "2"), (
                f"State mismatch for instance {old_id}"
            )
            assert busy == "", f"Unexpected execution queue for instance {old_id}"
            if 0 < len(row["panel_password"].encode()) <= 72:
                assert password_hash.startswith("$2") and len(password_hash) == 60, (
                    f"Missing panel credential for instance {old_id}"
                )
                compatible_credentials += 1
            network = json.loads(network_json)
            for nic, kind in (("eth1", "nat-ips" if network.get("is_nat") else "public-ips"),
                              ("eth2", "private-ips")):
                interface = network.get(nic) or {}
                for config in (interface, *(interface.get("attachip") or [])):
                    if ip := config.get("ip"):
                        expected_claims.add((ip, iid, ""))
                        inventory_ips[kind].add(ip)
            platforms[(row["virtual_type"], state)] += 1
        assert found.keys() == expected_ids and len(found) == imported["instances"], "Instance totals"
        assert set(db.execute("SELECT address,instance_id,task_id FROM openqz_ip_claims")) == expected_claims, (
            "Instance address claims"
        )

        expected_nodes = {
            (stable_id("node", row["id"]), row["node_name"].strip(),
             "kvm" if row["virtual_type"].lower() == "kvm" else "hyperv")
            for row in src["servers_node"]
        }
        assert set(db.execute("SELECT id,name,type FROM openqz_nodes")) == expected_nodes, "Node mapping"
        admins = dict(db.execute("SELECT username,disabled FROM openqz_admins"))
        assert admins == {x["username"].strip(): int(x["status"] != "1") for x in src["admin_admin"]}, "Admin accounts"
        assert set(db.execute("SELECT id,name FROM openqz_roles")) == {
            (stable_id("role", r["id"]), r["name"].strip()) for r in src["admin_role"]
        }, "Role mapping"
        assert db.execute("SELECT COUNT(*) FROM openqz_customers").fetchone()[0] == len(src["user"]), "Customers"

        for table, kind in (("servers_ipv4", "public-ips"), ("servers_ipv4_private", "private-ips"),
                            ("servers_ipv4_nat", "nat-ips")):
            resources = dict(db.execute("SELECT identity,data_json FROM openqz_resources WHERE kind=?", (kind,)))
            source_inventory = {}
            for row in src[table]:
                if ip := valid_ipv4(row["ip"]):
                    source_inventory[ip] = source_inventory.get(ip, False) or (
                        row["state"] == "2" or bool(row["v_name"].strip()) or ip in inventory_ips[kind]
                    )
            actual = {ip: json.loads(value)["used"] for ip, value in resources.items()}
            assert actual == source_inventory and len(actual) == imported[kind], f"{kind} inventory"

        rule_summary = list(db.execute(
            "SELECT kind,state,COUNT(*) FROM openqz_network_rules GROUP BY kind,state ORDER BY kind,state"
        ))
        assert sum(row[2] for row in rule_summary) == imported["network_rules"], "Network rule count"
        assert not db.execute(
            "SELECT 1 FROM openqz_network_rules AS r "
            "LEFT JOIN openqz_instances AS i ON i.id=r.instance_id "
            "LEFT JOIN openqz_network_rule_claims AS c ON c.rule_id=r.id AND c.claim_key=r.claim_key "
            "WHERE i.id IS NULL OR r.node_id<>i.node_id OR c.rule_id IS NULL LIMIT 1"
        ).fetchone(), "Broken network rule mapping"
        assert db.execute("SELECT COUNT(*) FROM openqz_recovery_points").fetchone()[0] == imported["recovery_points"]
        assert db.execute("SELECT action,state,COUNT(*) FROM openqz_tasks GROUP BY action,state").fetchall() == [
            ("create", "succeeded", imported["opening_records"])
        ], "Unexpected imported task"
        expiry = json.loads(db.execute("SELECT value_json FROM openqz_settings WHERE key='expiry'").fetchone()[0])
        assert expiry["enabled"] is False and expiry["rules"] == [], "Expiry policy must remain inactive"
        print(json.dumps({
            "integrity": "ok", "imported": imported, "excluded_instance_ids": excluded,
            "instance_states": [[virtual, state, count] for (virtual, state), count in sorted(platforms.items())],
            "compatible_panel_credentials": compatible_credentials, "address_claims": len(expected_claims),
            "network_rules": rule_summary, "expiry_enabled": False,
        }, sort_keys=True))


if __name__ == "__main__":
    verify(*sys.argv[1:])
