#!/bin/sh
# Runs inside an offline Alpine build VM with just one writable disk (an image COPY).
set -eu
exec >/dev/ttyS0 2>&1
finish(){ sync; poweroff -f; }; trap finish EXIT
mkdir -p /build-cd /build-mod /lib/modules
mount -t iso9660 -o ro /dev/sr0 /build-cd || :
if [ -f /build-cd/boot/modloop-virt ];then mount -t squashfs -o ro,loop /build-cd/boot/modloop-virt /build-mod || :;if [ -d /build-mod/modules ];then mount -o bind /build-mod/modules /lib/modules;fi;fi
ls /lib/modules; apk --no-network --force-non-repository add /opt/apks/*.apk || exit 1
for m in hv_storvsc sd_mod ext4 xfs dm_mod; do modprobe "$m" || :; done
sleep 2
set -- /sys/block/sd*; [ "$#" = 1 ] && [ -e "$1" ] || { echo 'OPENQZ FAILED: disk count'; exit 1; }
dev=/dev/${1##*/}; echo "OpenQZ disk: $dev"; blkid
if command -v vgchange >/dev/null; then vgscan --mknodes || :; vgchange -ay || :; lvs || :; fi
mkdir -p /target
for part in "$dev"[0-9]* /dev/mapper/*; do
 [ -b "$part" ] || continue; case "$part" in */control) continue;; esac
 mount -t ext4 -o ro "$part" /target 2>/dev/null || mount -t xfs -o ro "$part" /target || continue
 if { [ -f /target/usr/lib/os-release ] || [ -e /target/etc/os-release ]; } && [ -d /target/etc/systemd/system ]; then
  mount -o remount,rw /target; dst=/target/opt/openqz-guest
  [ ! -e "$dst" ] || { echo 'OPENQZ FAILED: existing workspace';exit 1; }; mkdir -p -m 700 "$dst/files"; chmod 700 "$dst"
  for f in guest-agent guest-supervisor guest.toml;do cp "/opt/seed/$f" "$dst/$f";cmp "/opt/seed/$f" "$dst/$f";done
  chmod 700 "$dst/guest-agent" "$dst/guest-supervisor";chmod 600 "$dst/guest.toml";svc=/target/etc/systemd/system/openqz-guest-supervisor.service
  [ ! -e "$svc" ] || exit 1;cp /opt/seed/unit "$svc";mkdir -p /target/etc/systemd/system/multi-user.target.wants;ln -s ../openqz-guest-supervisor.service /target/etc/systemd/system/multi-user.target.wants/openqz-guest-supervisor.service
  if [ -e /target/etc/selinux/config ];then touch /target/.autorelabel;fi
  mkdir -p /target/etc/modules-load.d;echo hv_sock > /target/etc/modules-load.d/openqz-guest.conf
  sync;umount /target;echo 'OPENQZ VERIFIED';exit 0
 fi
 umount /target
done
echo 'OPENQZ FAILED: no supported root';exit 1
