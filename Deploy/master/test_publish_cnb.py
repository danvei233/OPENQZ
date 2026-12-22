import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

from publish_cnb import Releases


class TestCNB(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "fixture.gz"
        self.path.write_bytes(b"artifact")
        self.client = Releases("example/repo", "fake-token")

    def test_stage_upload_confirm_publish(self):
        base = self.client.base
        tag = "v1.2.3-beta.4"
        storage = "https://storage.example/temporary"
        verify = base + "/42/asset-upload-confirmation/token/path"
        calls = []

        def request(req, timeout):
            calls.append((req.get_method(), req.full_url))
            if req.full_url == storage:
                self.assertIsNone(req.get_header("Authorization"))
                self.assertEqual(req.data.read(), self.path.read_bytes())
                return io.BytesIO()
            self.assertEqual(req.get_header("Authorization"), "Bearer fake-token")
            if req.get_method() == "GET":
                raise HTTPError(req.full_url, 404, "not found", {}, None)
            if req.full_url == verify:
                return io.BytesIO()
            body = json.loads(req.data)
            if req.full_url == base:
                self.assertEqual(body["tag_name"], tag)
                self.assertTrue(body["draft"])
                self.assertTrue(body["prerelease"])
                self.assertEqual(body["make_latest"], "false")
                return io.BytesIO(b'{"id":"42","draft":true}')
            if req.full_url.endswith("asset-upload-url"):
                self.assertEqual(body["size"], self.path.stat().st_size)
                self.assertFalse(body["overwrite"])
                return io.BytesIO(json.dumps({"upload_url": storage, "verify_url": verify}).encode())
            self.assertFalse(body["draft"])
            self.assertEqual(body["body"], "same notes")
            return io.BytesIO()

        with patch("publish_cnb.urlopen", request):
            self.client.publish(tag, "same notes", [self.path], "main")
        self.assertEqual(calls, [
            ("GET", base + "/tags/" + tag), ("POST", base),
            ("POST", base + "/42/asset-upload-url"), ("PUT", storage),
            ("POST", verify), ("PATCH", base + "/42"),
        ])

    def test_existing_assets_are_immutable(self):
        asset = {"name": self.path.name, "hash_algo": "SHA-256",
                 "hash_value": hashlib.sha256(self.path.read_bytes()).hexdigest()}
        release = {"id": "42", "name": "OpenQZ v1.2.3", "body": "stable",
                   "assets": [asset], "prerelease": False}
        with patch.object(self.client, "request", return_value=release) as request:
            self.client.publish("v1.2.3", "stable", [self.path], "main")
            request.assert_called_once()
            asset["hash_value"] = "0" * 64
            with self.assertRaisesRegex(ValueError, "Refusing to replace"):
                self.client.publish("v1.2.3", "stable", [self.path], "main")
            self.assertEqual(request.call_count, 2)

    def test_verify_url_must_be_cnb(self):
        with self.assertRaisesRegex(ValueError, "origin"):
            self.client.request("https://api.cnb.cool.example/confirmation", method="POST")
