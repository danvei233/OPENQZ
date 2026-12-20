#!/bin/bash
# Usage: inject-debian.sh SOURCE.qcow2 PAYLOAD_DIR OUTPUT-guest.qcow2 DISPLAY_NAME SYSTEM_ID
# Only the Debian MBR / one ext4 partition layout validated on GMK is supported.
set -euo pipefail
umask 077
[[ $# == 5 && $EUID == 0 ]] || { echo '用法：bash inject-debian.sh 源.qcow2 payload 目标-guest.qcow2 显示名称 系统指纹' >&2; exit 2; }
[[ $4 =~ [^[:space:]] && ! $4 =~ [[:cntrl:]] && $5 =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || { echo '显示名称或系统指纹无效' >&2; exit 2; }
src=$(realpath -e -- "$1")
payload=$(realpath -e -- "$2")
out=$(realpath -m -- "$3")
[[ -f $src && $out == *-guest.qcow2 && ! -e $out && ! -e $out.meta.json ]]
for f in linux-agent linux-supervisor guest.toml; do test -f "$payload/$f"; done
work=$(mktemp -d -- "$(dirname -- "$out")/.inject.XXXXXXXX")
loop=''
cleanup() {
  if [[ -n $loop ]]; then losetup -d "$loop" || return; fi
  rm -f -- "$work"/{base.raw,guest.toml,service,inject,linux-agent,linux-supervisor,output.qcow2,output.meta.json}
  rmdir -- "$work"
}
trap cleanup EXIT
cd "$work"
qemu-img convert -f qcow2 -O raw "$src" base.raw
read -r start size < <(sfdisk -J base.raw | python3 -c '
import json,sys
p=json.load(sys.stdin)["partitiontable"]
assert p["label"]=="dos" and len(p["partitions"])==1
v=p["partitions"][0]; assert v["type"]=="83"
print(v["start"]*p["sectorsize"],v["size"]*p["sectorsize"])')
loop=$(losetup --find --show --offset "$start" --sizelimit "$size" base.raw)
[[ $(blkid -s TYPE -o value "$loop") == ext4 ]]
debugfs -R 'cat /etc/debian_version' "$loop" | grep -q '^13[.]'
if debugfs -R 'stat /opt/openqz' "$loop" 2>/dev/null | grep -q 'Inode:'; then echo '模板已有 OpenQZ 目录' >&2; exit 1; fi
install -m 700 "$payload/linux-agent" "$payload/linux-supervisor" .
cp "$payload/guest.toml" guest.toml
if ! grep -q '^file_port' guest.toml; then
  printf '\nfile_root = "/var/lib/openqz-guest/files"\nfile_port = 48125\n' >> guest.toml
fi
cat > service <<'EOF'
[Unit]
Description=OpenQZ Guest Supervisor
After=local-fs.target
[Service]
ExecStart=/opt/openqz/guest-supervisor -agent /opt/openqz/guest-agent -config /opt/openqz/guest.toml
Restart=always
RestartSec=5
[Install]
WantedBy=multi-user.target
EOF
cat > inject <<'EOF'
rm /etc/systemd/system/multi-user.target.wants/qzcloud.service
rm /etc/systemd/system/qzcloud.service
rm /usr/local/bin/qzcloud
mkdir /opt/openqz
mkdir /var/lib/openqz-guest
mkdir /var/lib/openqz-guest/files
write linux-agent /opt/openqz/guest-agent
write linux-supervisor /opt/openqz/guest-supervisor
set_inode_field /opt/openqz/guest-agent mode 0100700
set_inode_field /opt/openqz/guest-supervisor mode 0100700
write guest.toml /opt/openqz/guest.toml
write service /etc/systemd/system/openqz-guest-supervisor.service
symlink /etc/systemd/system/multi-user.target.wants/openqz-guest-supervisor.service /etc/systemd/system/openqz-guest-supervisor.service
EOF
debugfs -w -f inject "$loop"
for pair in 'linux-agent guest-agent' 'linux-supervisor guest-supervisor' 'guest.toml guest.toml'; do
  debugfs -R "cat /opt/openqz/${pair#* }" "$loop" | cmp - "${pair% *}"
done
debugfs -R 'cat /etc/systemd/system/openqz-guest-supervisor.service' "$loop" | cmp - service
debugfs -R 'stat /etc/systemd/system/multi-user.target.wants/openqz-guest-supervisor.service' "$loop" | grep -q 'symlink'
e2fsck -fn "$loop"
losetup -d "$loop"
loop=''
qemu-img convert -f raw -O qcow2 base.raw output.qcow2
qemu-img check output.qcow2
python3 -c '
import json,os,sys
print(json.dumps(dict(guestOs="linux",displayName=sys.argv[1].strip(),systemId=sys.argv[2],
                      generation=1,virtualSize=os.stat("base.raw").st_size)))' "$4" "$5" > output.meta.json
ln output.meta.json "$out.meta.json"
ln output.qcow2 "$out"
