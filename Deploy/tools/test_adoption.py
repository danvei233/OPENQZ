import json
from pathlib import Path
import sys
import unittest

TOOL = Path(__file__).resolve().parents[2] / 'Controller/tools/adoption'
sys.path.insert(0, str(TOOL))
import adopt


class ExampleMaster:
    origin = 'https://admin.example.org'

    def __init__(self, row):
        self.current = dict(id=row['masterId'], nodeId=row['nodeId'], name=row['name'],
                            ipAddresses=row['ips'], state='running', customerId=90)
        self.observed = dict(id=row['instanceId'], name=row['name'], guid=row['guid'],
                             state='Running', generation=2,
                             nics=[dict(id=104, mac='00:15:5D:00:00:01')],
                             disks=[dict(id=100, role='system', location=0)])
        self.writes = []

    def __call__(self, method, path, body=None):
        if (method, path) == ('GET', 'instances'):
            return [self.current]
        if (method, path) == ('POST', 'managed-hosts/7/query') and body == {'action': 'get', 'instanceId': 3201}:
            return {'state': 'succeeded', 'result': self.observed}
        if (method, path) == ('PUT', 'instances/2101/controller'):
            self.writes.append(body)
            self.current.update(controllerHostId=body['hostId'], controllerInstanceId=body['instanceId'])
            return self.current
        raise AssertionError((method, path))


class TestAdoption(unittest.TestCase):
    def setUp(self):
        self.row = json.loads((TOOL / 'mapping.example.json').read_text())
        self.api = ExampleMaster(self.row)

    def test_preflight_then_confirm_and_repeat(self):
        preview = adopt.execute(self.api, self.row)
        self.assertEqual(self.api.writes, [])
        result = adopt.execute(self.api, self.row, preview['sha256'])
        self.assertEqual(result['status'], 'verified')
        repeat = adopt.execute(self.api, self.row, preview['sha256'])
        self.assertEqual(repeat['status'], 'bound')
        self.assertEqual(self.api.writes, [{'hostId': 7, 'instanceId': 3201}])

    def test_changed_inventory_and_conflicts(self):
        for key, value in [('customerId', 91), ('controllerHostId', 12), ('nodeId', 43),
                           ('expiryStatus', 'applied'), ('ipAddresses', ['192.0.2.11'])]:
            with self.subTest(key=key):
                api = ExampleMaster(self.row)
                preview = adopt.execute(api, self.row)
                api.current[key] = value
                with self.assertRaises(ValueError):
                    adopt.execute(api, self.row, preview['sha256'])
                self.assertEqual(api.writes, [])

    def test_mismatched_hardware(self):
        for key, value in [('guid', 'bad'), ('nics', []), ('disks', []), ('state', 'Off')]:
            with self.subTest(key=key):
                api = ExampleMaster(self.row)
                api.observed[key] = value
                with self.assertRaises(ValueError):
                    adopt.execute(api, self.row)
                self.assertEqual(api.writes, [])
