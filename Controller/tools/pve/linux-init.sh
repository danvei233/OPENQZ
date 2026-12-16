#!/bin/busybox sh
# PID 1 of a disposable VM. The only writable disk is the new QCOW2.
set -eu
export PATH=/bin
/bin/busybox --install -s /bin
mount -t devtmpfs devtmpfs /dev
exec >/dev/ttyS0 2>&1
trap 'sync; poweroff -f' EXIT
mount -t proc proc /proc
mount -t sysfs sysfs /sys
for m in /modules/*.ko; do [ ! -f "$m" ] || insmod "$m"; done
sleep 1
test -b /dev/vda
blkid
lvm vgchange --config 'global { use_lvmpolld=0 } activation { udev_sync=0 udev_rules=0 }' --sysinit -ay
for part in /dev/vda[0-9]* /dev/dm-*; do
    [ -b "$part" ] || continue
    mount -t ext4 -o ro "$part" /target 2>/dev/null || mount -t xfs -o ro "$part" /target 2>/dev/null || continue
    if [ ! -f /target/usr/lib/os-release ] || [ ! -d /target/etc/systemd/system ]; then
        umount /target
        continue
    fi
    mount -o remount,rw /target
    cd /target
    grep -E '^(ID|VERSION_ID)=' usr/lib/os-release
    test ! -e opt/openqz
    test ! -e var/lib/openqz-guest
    svc=etc/systemd/system
    test ! -e "$svc/openqz-guest-supervisor.service"
    mkdir -p opt/openqz var/lib/openqz-guest/files "$svc/multi-user.target.wants" etc/modules-load.d
    chmod 700 opt/openqz var/lib/openqz-guest
    for f in guest-agent guest-supervisor guest.toml; do
        cp /seed/"$f" opt/openqz/
        cmp /seed/"$f" opt/openqz/"$f"
    done
    chmod 700 opt/openqz/guest-*
    chmod 600 opt/openqz/guest.toml
    for old in "$svc"/*.wants/qzcloud.service "$svc"/qzcloud.service usr/lib/systemd/system/qzcloud.service; do
        if [ -e "$old" ] || [ -L "$old" ]; then echo "disable $old"; rm "$old"; fi
    done
    cp /seed/service "$svc/openqz-guest-supervisor.service"
    ln -s ../openqz-guest-supervisor.service "$svc/multi-user.target.wants/openqz-guest-supervisor.service"
    cmp /seed/service "$svc/multi-user.target.wants/openqz-guest-supervisor.service"
    echo vmw_vsock_virtio_transport > etc/modules-load.d/openqz-guest.conf
    if [ -f etc/selinux/config ]; then touch .autorelabel; fi
    cd /
    sync
    umount /target
    echo OPENQZ_IMAGE_VERIFIED
    exit 0
done
echo 'No supported systemd root filesystem'
exit 1
