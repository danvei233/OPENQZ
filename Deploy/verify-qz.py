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
    if not __debug__:
        raise RuntimeError("Run verification with Python assertions enabled")
    src = json.loads(Path(source).read_text(encoding="utf-8"))
    result = json.loads(Path(report).read_text(encoding="utf-8"))
    imported = result["imported"]
    with sqlite3.connect(Path(database).resolve().as_uri() + "?mode=ro", uri=True) as db:
        assert db.execute("PRAGMA quick_check").fetchall() == [("ok",)], "SQLite integrity"
        aliases = {(kind, old): new for kind, old, new in db.execute(
            "SELECT kind, legacy, id FROM openqz_identity_aliases"
        )}

        def resolved(kind, old):
            return aliases.get((kind, stable_id(kind, old)))

        assert not db.execute(
            "SELECT 1 FROM openqz_instances WHERE controller_host_id<>0 OR controller_instance_id<>0 "
            "OR controller_binding_key IS NOT NULL OR COALESCE(controller_vm_id,'')<>'' LIMIT 1"
        ).fetchone(), "Unexpected managed instance binding"
        rows = db.execute(
            "SELECT id,name,node_id,state,network_disabled,network_json,panel_hash,busy_task,customer_id "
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
            iid = resolved("instance", old_id)
            state = states.get(row.get("state"))
            if not state or row.get("from_type") != "1" or row.get("is_delete", "") not in ("", "0") or iid is None:
                assert iid not in found, f"Unexpected imported instance {old_id}"
                excluded.append(old_id)
                continue
            expected_ids.add(iid)
            assert iid in found, f"Missing instance {old_id}"
            name, node, actual_state, disabled, network_json, password_hash, busy, owner = found[iid]
            assert name == row["host_name"], f"Name mismatch for instance {old_id}"
            assert node == resolved("node", row["node_id"]), f"Node mismatch for instance {old_id}"
            assert owner == (resolved("customer", row.get("user_id", "")) or 0), f"Owner mismatch for instance {old_id}"
            assert state == actual_state and bool(disabled) == (row.get("close_network") == "2"), (
                f"State mismatch for instance {old_id}"
            )
            assert busy == 0, f"Unexpected execution queue for instance {old_id}"
            if 0 < len(row.get("panel_password", "").encode()) <= 72:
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
                        expected_claims.add((ip, iid, 0))
                        inventory_ips[kind].add(ip)
            platforms[(row["virtual_type"], state)] += 1
        assert found.keys() == expected_ids and len(found) == imported["instances"], "Instance totals"
        assert set(db.execute("SELECT address,instance_id,task_id FROM openqz_ip_claims")) == expected_claims, (
            "Instance address claims"
        )

        expected_nodes = {
            (resolved("node", row["id"]), row["node_name"].strip(),
             "kvm" if row["virtual_type"].strip().lower() == "kvm" else "hyperv")
            for row in src["servers_node"] if resolved("node", row["id"]) is not None
        }
        assert set(db.execute("SELECT id,name,type FROM openqz_nodes")) == expected_nodes and len(expected_nodes) == imported["nodes"], "Node mapping"
        assert all("controllerHostId" not in json.loads(raw) for raw, in db.execute(
            "SELECT options_json FROM openqz_nodes"
        )), "Unexpected managed node binding"
        admins = dict(db.execute("SELECT username,disabled FROM openqz_admins"))
        if result.get("mode") == "apply":
            assert len(admins) == 1 and not any(admins.values()), "Installed administrator"
            roles = []
        else:
            assert admins == {x["username"].strip(): int(x["status"] != "1") for x in src["admin_admin"]}, "Admin accounts"
            roles = src["admin_role"]
        assert set(db.execute("SELECT id,name FROM openqz_roles")) == {
            (resolved("role", r["id"]), r["name"].strip()) for r in roles
        }, "Role mapping"
        assert db.execute("SELECT COUNT(*) FROM openqz_customers").fetchone()[0] == len(src["user"]), "Customers"

        for table, kind in (("servers_ipv4", "public-ips"), ("servers_ipv4_private", "private-ips"),
                            ("servers_ipv4_nat", "nat-ips")):
            resources = dict(db.execute("SELECT identity,data_json FROM openqz_resources WHERE kind=?", (kind,)))
            source_inventory = {}
            for row in src.get(table, []):
                if ip := valid_ipv4(row["ip"]):
                    if kind == "nat-ips" and not ip.startswith("192.168.9."):
                        continue
                    source_inventory[ip] = source_inventory.get(ip, False) or (
                        row.get("state") == "2" or bool(row.get("v_name", "").strip()) or ip in inventory_ips[kind]
                    )
            actual = {ip: json.loads(value)["used"] for ip, value in resources.items()}
            assert actual == source_inventory and len(actual) == imported.get(kind, 0), f"{kind} inventory"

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
        tasks = [("create", "succeeded", imported["opening_records"])] if imported["opening_records"] else []
        assert db.execute("SELECT action,state,COUNT(*) FROM openqz_tasks GROUP BY action,state").fetchall() == tasks, "Unexpected imported task"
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
