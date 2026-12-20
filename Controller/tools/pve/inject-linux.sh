#!/bin/bash
# PVE amd64: build an isolated initramfs locally. Never activate template LVM on the host.
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 5 ]] || { echo '用法：bash inject-linux.sh 源.qcow2 payload 目标-guest.qcow2 显示名称 系统指纹'; exit 2; }
[[ $4 =~ [^[:space:]] && ! $4 =~ [[:cntrl:]] && $5 =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || { echo '显示名称或系统指纹无效' >&2; exit 2; }
src=$(realpath -e -- "$1")
payload=$(realpath -e -- "$2")
out=$(realpath -m -- "$3")
here=$(dirname "$(realpath -e -- "$0")")
[[ -f $src && $out == *-guest.qcow2 && ! -e $out && ! -e $out.meta.json ]]
qemu-img info -f qcow2 --output=json "$src" | python3 -c '
import json,sys
d=json.load(sys.stdin)
if "backing-filename" in d or "data-file" in d or d["format-specific"]["data"].get("data-file"):
    sys.exit("请使用独立模板")'
work=$(mktemp -d -- "$(dirname "$out")/.prep.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
cd "$work"
mkdir -p root/{bin,proc,sys,dev,modules,etc/lvm,run,tmp,target,seed}
install -m 755 "$here/linux-init.sh" root/init
for prog in busybox lvm; do
    bin=$(command -v "$prog")
    install -m 755 "$bin" root/bin/
    ldd "$bin" | awk '{for(i=1;i<=NF;i++) if($i ~ "^/")print $i}' | xargs -r cp -L --parents -t root
done
modprobe --show-depends -a virtio_pci virtio_blk ext4 dm_mod xfs > deps
awk '$1=="insmod" && !seen[$2]++ {print $2}' deps | while read -r m; do
    ((n=${n:-0}+1))
    dest=$(printf 'root/modules/%04d.ko' "$n")
    case "$m" in
        *.ko) cp "$m" "$dest";;
        *.ko.zst) zstd -dc "$m" > "$dest";;
        *.ko.xz) xz -dc "$m" > "$dest";;
        *) exit 1;;
    esac
done
for f in agent supervisor; do install -m 700 "$payload/linux-$f" "root/seed/guest-$f"; done
cp "$payload/guest.toml" root/seed/
if ! grep -q '^file_port' root/seed/guest.toml; then
    printf '\nfile_root = "/var/lib/openqz-guest/files"\nfile_port = 48125\n' >>root/seed/guest.toml
fi
cat > root/seed/service <<'EOF'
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
chmod 644 root/seed/service
(cd root && find . -print0 | cpio --null --quiet -o -H newc) >initrd
qemu-img convert -f qcow2 -O qcow2 "$src" disk.qcow2
timeout 100 qemu-system-x86_64 -nodefaults -no-reboot -display none -nic none \
    -enable-kvm -cpu host -m 768 -kernel "/boot/vmlinuz-$(uname -r)" -initrd initrd \
    -append 'console=ttyS0 quiet panic=1' -serial stdio \
    -drive file=disk.qcow2,format=qcow2,if=virtio | tee log
grep -qx $'OPENQZ_IMAGE_VERIFIED\r\\?' log
qemu-img check -f qcow2 disk.qcow2
qemu-img info --output=json disk.qcow2 | python3 -c '
import json,sys
print(json.dumps(dict(guestOs="linux",displayName=sys.argv[1].strip(),systemId=sys.argv[2],
                      generation=1,virtualSize=json.load(sys.stdin)["virtual-size"])))' "$4" "$5" >meta
ln -T meta "$out.meta.json"
ln -T disk.qcow2 "$out"
