"""Preflight or explicitly bind one legacy instance to a registered OpenQZ VM."""
import argparse
import getpass
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import sys
from urllib.parse import urlsplit
import uuid


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def unique(values, normalize):
    require(isinstance(values, list), 'Expected an array')
    normalized = sorted(str(normalize(v)) for v in values)
    require(len(set(normalized)) == len(normalized), 'Duplicate address in inventory')
    return normalized


def mac(value):
    value = value.replace(':', '').replace('-', '').upper()
    require(re.fullmatch('[0-9A-F]{12}', value) and value != '000000000000', 'Invalid MAC')
    return value


def validate(row):
    for key in ('masterId', 'nodeId', 'hostId', 'instanceId'):
        require(type(row[key]) is int and 0 < row[key] < 2**63, 'Invalid ' + key)
    require(isinstance(row['name'], str) and row['name'].strip(), 'Missing VM name')
    require(row['state'] in ('Running', 'Off'), 'Expected Running or Off')
    require(uuid.UUID(row['guid']).int and str(uuid.UUID(row['guid'])) == row['guid'],
            'Expected a canonical lowercase GUID')
    unique(row['macs'], mac)
    unique(row['ips'], ipaddress.ip_address)


class Master:
    def __init__(self, origin):
        parts = urlsplit(origin)
        require(parts.scheme == 'https' and parts.hostname and parts.username is None
                and not parts.query and not parts.fragment and parts.path in ('', '/'),
                'Expected HTTPS origin, e.g. https://admin.example.org')
        self.origin = origin.rstrip('/')
        self.host = parts.hostname
        self.port = parts.port
        self.token = os.environ.get('OPENQZ_ADMIN_TOKEN') or getpass.getpass('OpenQZ admin token: ')
        require(self.token, 'Missing admin token')

    def __call__(self, method, path, data=None):
        connection = http.client.HTTPSConnection(self.host, self.port, timeout=55)
        try:
            connection.request(method, '/api/v1/admin/' + path, json.dumps(data) if data else None,
                               {'Authorization': 'Bearer ' + self.token, 'Content-Type': 'application/json'})
            response = connection.getresponse()
            require(response.status == 200, f'{method} {path}: HTTP {response.status}')
            return json.load(response)
        finally:
            connection.close()


def binding(item):
    return item.get('controllerHostId', 0), item.get('controllerInstanceId', 0)


def inspect(api, row):
    validate(row)
    host, instance = row['hostId'], row['instanceId']
    records = api('GET', 'instances')
    matches = [item for item in records if item['id'] == row['masterId']]
    require(len(matches) == 1, 'Missing or ambiguous master instance')
    current = matches[0]
    require(current['nodeId'] == row['nodeId'] and current['name'] == row['name'],
            'Master node or name mismatch')
    require(not current.get('expiryStatus'), 'Instance in expiry processing')
    require(current['state'] == {'Running': 'running', 'Off': 'stopped'}[row['state']],
            'Master power state mismatch')
    require(binding(current) in ((0, 0), (host, instance)), 'Existing controller binding differs')
    require(not any(binding(item) == (host, instance) and item['id'] != current['id']
                    for item in records), 'Target already assigned to another master instance')
    require(unique(row['ips'], ipaddress.ip_address) ==
            unique(current.get('ipAddresses', []), ipaddress.ip_address), 'Master IP mismatch')
    result = api('POST', f'managed-hosts/{host}/query', {'action': 'get', 'instanceId': instance})
    require(result.get('state') == 'succeeded', 'Controller query failed')
    vm = result['result']
    require(vm['id'] == instance and vm['name'] == row['name'] and vm['guid'].lower() == row['guid'],
            'Controller VM name, ID or GUID mismatch')
    require(vm['state'] == row['state'], 'Controller power state mismatch')
    nics = vm.get('nics') or []
    require(unique([nic['mac'] for nic in nics], mac) == unique(row['macs'], mac),
            'Controller MAC mismatch')
    disks = vm.get('disks') or []
    require(sum(disk.get('role') == 'system' for disk in disks) == 1, 'Verify system disk role')
    require(all(device.get('id', 0) > 0 for device in nics + disks), 'Unregistered disk or NIC')
    return {
        'master': api.origin, 'mapping': row,
        'status': 'bound' if binding(current) == (host, instance) else 'pending',
        'before': {key: current.get(key) for key in
                   ('customerId', 'expiresAt', 'controllerHostId', 'controllerInstanceId')},
        'generation': vm['generation'],
        'disks': [{k: d.get(k) for k in ('id', 'controller', 'number', 'location', 'role', 'path')}
                  for d in disks],
        'nics': [{k: n.get(k) for k in ('id', 'mac', 'switch', 'role', 'addresses')} for n in nics],
    }


def execute(api, row, confirm=None):
    plan = inspect(api, row)
    checksum = hashlib.sha256(json.dumps(plan, sort_keys=True).encode()).hexdigest()
    if not confirm or plan['status'] == 'bound':
        return {**plan, 'sha256': checksum}
    require(confirm == checksum, 'Preflight changed; review a fresh plan')
    api('PUT', f"instances/{row['masterId']}/controller",
        {'hostId': row['hostId'], 'instanceId': row['instanceId']})
    after = inspect(api, row)
    require(after['status'] == 'bound', 'Binding readback failed; inspect before retrying')
    return {'status': 'verified', 'plan': plan, 'after': after, 'sha256': checksum}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--master', required=True, help='Trusted OpenQZ HTTPS origin')
    parser.add_argument('--mapping', type=Path, required=True)
    parser.add_argument('--report', type=Path, required=True, help='New JSON report path')
    parser.add_argument('--confirm', help='Apply this one reviewed preflight SHA-256')
    args = parser.parse_args()
    row = json.loads(args.mapping.read_text(encoding='utf-8-sig'))
    validate(row)
    if args.confirm is not None:
        require(re.fullmatch('[a-f0-9]{64}', args.confirm), 'Invalid confirmation digest')
    with args.report.open('x', encoding='utf-8') as output:
        try:
            result = execute(Master(args.master), row, args.confirm)
        except Exception:
            json.dump({'status': 'check-live-state' if args.confirm else 'preflight-failed'}, output)
            raise
        json.dump(result, output, ensure_ascii=False, indent=2)
        print(result['status'], result['sha256'])


if __name__ == '__main__':
    try:
        main()
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError, AttributeError) as error:
        sys.exit(f'Adoption stopped: {error}')
