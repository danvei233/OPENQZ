"""Mirror one release to CNB. Authentication: CNB_TOKEN with repo-release:rw."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urljoin, urlsplit
from urllib.request import Request, urlopen


API = "https://api.cnb.cool"


def digest(source):
    with source:
        return hashlib.file_digest(source, "sha256").hexdigest()


class Releases:
    def __init__(self, repo, token):
        if not re.fullmatch(r"[\w.-]+(?:/[\w.-]+)+", repo, re.ASCII):
            raise ValueError("Expected CNB organization/repository")
        if not token:
            raise ValueError("CNB_TOKEN is required")
        self.base = f"{API}/{repo}/-/releases"
        self.token = token

    def request(self, url, data=None, *, method=None, download=False):
        url = urljoin(API, url)
        if not url.startswith(API + "/"):
            raise ValueError("Unexpected CNB API origin")
        req = Request(url, method=method)
        req.add_unredirected_header("Authorization", "Bearer " + self.token)
        if download:
            return digest(urlopen(req, timeout=300))
        req.add_header("Accept", "application/vnd.cnb.api+json")
        if data is not None:
            req.add_header("Content-Type", "application/json")
            req.data = json.dumps(data).encode()
        with urlopen(req, timeout=60) as response:
            body = response.read()
            return json.loads(body) if body.strip() else None

    def upload(self, release_url, path):
        # https://api.cnb.cool/swagger.json: PostReleaseAssetUploadURL.
        size = path.stat().st_size
        urls = self.request(release_url + "/asset-upload-url",
                            {"asset_name": path.name, "size": size, "overwrite": False, "ttl": 0})
        if urlsplit(urls["upload_url"]).scheme != "https":
            raise ValueError("Expected HTTPS upload URL")
        # The presigned PUT goes to object storage, without the CNB access token.
        with path.open("rb") as source:
            req = Request(urls["upload_url"], data=source, method="PUT",
                          headers={"Content-Type": "application/octet-stream", "Content-Length": str(size)})
            with urlopen(req, timeout=600) as response:
                response.read()
        self.request(urls["verify_url"], method="POST")

    def publish(self, tag, notes, files, target):
        if not files:
            raise ValueError("No release files")
        beta = "-beta." in tag
        metadata = {"name": f"OpenQZ {tag}", "body": notes, "prerelease": beta,
                    "make_latest": "false" if beta else "legacy"}
        try:
            release = self.request(f"{self.base}/tags/{quote(tag, safe='')}")
        except HTTPError as error:
            if error.code != 404:
                raise
            release = self.request(self.base, dict(metadata, tag_name=tag, target_commitish=target, draft=True))
        release_url = f"{self.base}/{release['id']}"
        existing = {asset["name"]: asset for asset in release.get("assets") or []}
        for path in files:
            asset = existing.get(path.name)
            if not asset:
                continue
            if (asset.get("hash_algo") or "").replace("-", "").lower() == "sha256":
                checksum = asset["hash_value"].lower()
            else:
                checksum = self.request(f"{self.base}/download/{quote(tag, safe='')}/{quote(path.name)}",
                                        download=True)
            if checksum != digest(path.open("rb")):
                raise ValueError(f"Refusing to replace existing CNB asset: {path.name}")
        for path in files:
            if path.name not in existing:
                print(f"Uploading {path.name}", flush=True)
                self.upload(release_url, path)
        if release.get("draft") or any(release.get(k) != metadata[k] for k in ("name", "body", "prerelease")):
            self.request(release_url, dict(metadata, draft=False), method="PATCH")
        print(f"Published {tag} to CNB")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", default="XiaoheiCloud/openqz")
    parser.add_argument("--target", default="main")
    parser.add_argument("--tag", required=True)
    parser.add_argument("--notes", type=Path, required=True)
    parser.add_argument("--dist", type=Path, required=True)
    args = parser.parse_args()
    files = sorted(p for p in args.dist.iterdir() if p.is_file() and not p.is_symlink())
    client = Releases(args.repo, os.environ.get("CNB_TOKEN"))
    try:
        client.publish(args.tag, args.notes.read_bytes().decode("utf-8"), files, args.target)
    except HTTPError as error:
        raise SystemExit(f"CNB request failed: HTTP {error.code} {error.reason}") from None
    except URLError as error:
        raise SystemExit(f"CNB request failed: {error.reason}") from None


if __name__ == "__main__":
    main()
