"""Run extracted Linux releases against a fresh local database and trusted test TLS endpoint."""
import gzip
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import socket
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.request
import zipfile


def check_packages(dist):
    for system, magic in (('linux', b'\x7fELF'), ('windows', b'MZ')):
        for arch in ('amd64', 'arm64'):
            base = f'OpenQZ-Master-{system}-{arch}'
            executable = b'openqz.exe' if system == 'windows' else b'openqz'
            with (dist/(base + '.gz')).open('rb') as raw:
                # RFC 1952: fixed 10-byte header, FNAME only, NUL-terminated member name.
                assert raw.read(10)[3] == 0x08, base
                assert raw.read(len(executable)+1) == executable + b'\0', base
            with gzip.open(dist/(base + '.gz'), 'rb') as update:
                assert update.peek(4).startswith(magic), base
                expected = hashlib.file_digest(update, 'sha256').digest()
            if system == 'linux':
                with tarfile.open(dist/(base + '.tar.gz')) as archive:
                    with archive.extractfile('openqz-master/openqz') as installed:
                        actual = hashlib.file_digest(installed, 'sha256').digest()
            else:
                with zipfile.ZipFile(dist/(base + '.zip')) as archive:
                    with archive.open('openqz-master/openqz.exe') as installed:
                        actual = hashlib.file_digest(installed, 'sha256').digest()
            assert actual == expected, f'{base} update differs from full installer'


def smoke(master, controller, temp):
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        port = s.getsockname()[1]
    root = f'http://127.0.0.1:{port}'
    env = dict(os.environ, OPENQZ_ADDR=f'127.0.0.1:{port}', GIN_MODE='release')
    if any(k in env for k in ('OPENQZ_CONFIG', 'OPENQZ_STORAGE_KEY', 'OPENQZ_DB_DSN')):
        raise RuntimeError('Use a clean test environment')
    def request(path, data=None, token=None):
        headers = {'Content-Type': 'application/json'}
        if token:
            headers['Authorization'] = 'Bearer ' + token
        req = urllib.request.Request(root+path, json.dumps(data).encode() if data else None, headers)
        for _ in range(100):
            try:
                with urllib.request.urlopen(req, timeout=15) as res:
                    return res.read()
            except urllib.error.HTTPError:
                raise
            except (urllib.error.URLError, ConnectionError):
                time.sleep(.1)
        raise TimeoutError(path)
    class Proxy(http.server.BaseHTTPRequestHandler):
        def do_POST(self):
            c = http.client.HTTPConnection('127.0.0.1', port, timeout=15)
            c.request('POST', self.path, self.rfile.read(int(self.headers['Content-Length'])), {'Content-Type':'application/json'})
            response = c.getresponse()
            self.send_response(response.status)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(response.read())
            c.close()
        def log_message(self,*args): pass
    cert, key = temp/'test.crt', temp/'test.key'
    subprocess.run(['openssl','req','-x509','-nodes','-newkey','rsa:2048','-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1','-out',cert,'-keyout',key],check=True,stderr=subprocess.DEVNULL)
    with http.server.ThreadingHTTPServer(('127.0.0.1',0),Proxy) as proxy:
        ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(cert,key)
        proxy.socket=ctx.wrap_socket(proxy.socket,server_side=True)
        threading.Thread(target=proxy.serve_forever,daemon=True).start()
        origin=f'https://127.0.0.1:{proxy.server_port}'
        credentials={'username':'releaseadmin','password':os.urandom(16).hex()}
        for first in (True,False):
            if not first:
                # An upgraded installation may still have an old external web directory.
                (master/'web').mkdir(exist_ok=True)
                (master/'web/index.html').write_text('obsolete')
                env['OPENQZ_STATIC_DIR'] = str(master/'web')
            proc=subprocess.Popen([master/'start.sh'],cwd=master,env=env,stderr=subprocess.PIPE,text=True)
            try:
                if first:
                    match=re.search('安装码：(\\S+)',proc.stderr.readline())
                    assert match and b'<form' in request('/install')
                    request('/install', dict(credentials,token=match[1],publicURL=origin,dbDriver='sqlite'))
                    time.sleep(.6)
                assert b'<html' in request('/admin/') and b'<html' in request('/')
                assert request('/downloads/oqc/OpenQZC?arch=amd64')[:4]==b'\x7fELF'
                token=json.loads(request('/api/v1/admin/login',credentials))['token']
                if first:
                    for platform in ('pve','hyperv'):
                        home=temp/platform
                        home.mkdir(mode=0o700)
                        pair=subprocess.Popen([controller,'managed','-platform',platform,'-home',home,'-master',origin,'pair'],cwd=temp,env=dict(env,SSL_CERT_FILE=str(cert)),stdout=subprocess.PIPE,text=True)
                        try:
                            code=re.search('配对码：(.+?)（',pair.stdout.readline())
                            assert code, 'pairing failed'
                            request('/api/v1/admin/managed-hosts/pair',{'code':code[1]},token)
                            assert pair.wait(timeout=20)==0 and (home/'identity.json').is_file()
                        finally:
                            if pair.poll() is None:
                                pair.kill();pair.wait()
                hosts=json.loads(request('/api/v1/admin/managed-hosts',token=token))
                assert len(hosts)==2
                print('install + login + both pairing identities' if first else 'restart + login + persistent hosts', 'OK',flush=True)
            finally:
                proc.terminate();proc.wait(timeout=15)
        proxy.shutdown()

if __name__=='__main__':
    dist=Path(sys.argv[1]).resolve()
    check_packages(dist)
    with tempfile.TemporaryDirectory() as work:
        tmp=Path(work)
        for name in ['Master','Controller-PVE','Legacy']:
            with tarfile.open(dist/f'OpenQZ-{name}-linux-amd64.tar.gz') as archive:
                archive.extractall(tmp,filter='data')
        subprocess.run([sys.executable,tmp/'openqz-legacy/migrate-qz.py','--help'],check=True,stdout=subprocess.DEVNULL)
        smoke(tmp/'openqz-master',tmp/'openqz-pve/openqz-controller',tmp)
