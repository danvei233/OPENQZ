# Build a BIOS Alpine helper ISO from the operator's installation media. No guest keys are copied.
from pathlib import Path
import sys,io,tarfile,pycdlib
base,out,dist,apks=map(Path,sys.argv[1:5]);iso=pycdlib.PyCdlib();iso.open(str(base));archive=io.BytesIO();streams=[]
for component in ('guest-agent', 'guest-supervisor'):
 if b'enrollment_port' not in (dist/('linux-'+component)).read_bytes():raise SystemExit(f'{component} lacks first enrollment; rebuild the pair from guest/cmd')
with tarfile.open(fileobj=archive,mode='w:gz') as t:
 def item(path,data,mode=0o644,link=None):
  f=tarfile.TarInfo(path);f.mode=mode;f.size=len(data)
  if link:f.type=tarfile.SYMTYPE;f.linkname=link
  t.addfile(f,io.BytesIO(data))
 for apk in apks.glob('*.apk'):item('opt/apks/'+apk.name,apk.read_bytes())
 for name in ['guest-agent','guest-supervisor']:item('opt/seed/'+name,(dist/('linux-'+name)).read_bytes(),0o755)
 item('opt/seed/guest.toml',b'transport = "vsock"\ncontrol_port = 47123\nenrollment_port = 47126\nrescue_port = 47124\nrescue_ports = [22, 80, 443]\nallow_exec = true\nallow_terminal = true\n')
 item('opt/seed/unit',b'[Unit]\nDescription=OpenQZ Guest Supervisor\nAfter=local-fs.target\n[Service]\nExecStart=/opt/openqz-guest/guest-supervisor\nRestart=always\nRestartSec=5\n[Install]\nWantedBy=multi-user.target\n');item('etc/local.d/build.start',Path(__file__).with_name('install-linux-copy.sh').read_bytes().replace(b'\r\n',b'\n'),0o755);item('etc/runlevels/default/local',b'',0o777,'/etc/init.d/local')
archive.seek(0);iso.add_fp(archive,len(archive.getbuffer()),iso_path='/SEED.GZ;1',rr_name='openqz.apkovl.tar.gz');iso.write(str(out));iso.close()
