#!/bin/bash
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin

die() { echo "OpenQZ: $*" >&2; exit 1; }
usage() { echo "用法：./install.sh [--master https://panel.example.com]"; }

master=
case "${1:-}" in
    -h|--help) usage; exit 0 ;;
    --master) [[ $# == 2 && -n $2 ]] || { usage; exit 2; }; master=$2 ;;
    "") ;;
    *) usage; exit 2 ;;
esac

[[ $EUID == 0 ]] || die '请使用 root 安装'
[[ $(uname -m) == x86_64 ]] || die '需要 x86_64 架构'
for path in /usr/sbin/qm /usr/bin/pvesh /usr/sbin/pvesm /usr/bin/qemu-img; do
    [[ -x $path ]] || die "缺少 PVE 工具 $path"
done
[[ -d /run/systemd/system ]] || die '需要 systemd'
node=$(hostname)
[[ $node =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || die '请检查 PVE 节点名称'
pvesh get "/nodes/$node/status" --output-format json >/dev/null || die "请检查 PVE 节点名称和权限：$node"
modprobe vhost_vsock

src=$(cd -- "$(dirname -- "$0")" && pwd -P)
state=/var/lib/openqz-pve
bin=/opt/openqz-pve
unit=/etc/systemd/system/openqz-pve.service
for dir in "$state" "$bin"; do
    [[ ! -L $dir ]] || die "请检查目录链接：$dir"
    if [[ -e $dir ]]; then
        [[ -d $dir && $(stat -c %u:%a "$dir") == 0:700 ]] || die "请先核对 $dir 的所有者 root 和权限 0700"
    else
        install -d -m 0700 "$dir"
    fi
done
exec 9>"$state/install.lock"
flock -n 9 || die '另一个安装进程正在运行'
for file in identity.json pve.json guest-service.json; do
    path=$state/$file
    [[ ! -L $path ]] || die "请检查文件链接：$path"
    if [[ -e $path ]]; then
        [[ -f $path && $(stat -c %u:%a "$path") == 0:600 ]] || die "请先核对 $path 的所有者 root 和权限 0600"
    fi
done

if [[ ! -e $state/pve.json ]]; then
    printf '{"node":"%s","machines":[]}\n' "$node" > "$state/pve.json"
fi
if [[ ! -e $state/guest-service.json ]]; then
    if [[ ! -e $state/pki ]]; then
        "$src/openqz-pki" "$state/pki" openqz-guest.local
    fi
    for name in ca.pem signing-key.pem server.pem server-key.pem; do
        [[ -s $state/pki/$name ]] || die "请检查 $state/pki/$name"
    done
    install -m 0600 "$src/guest-service.json" "$state/guest-service.json"
fi

if [[ ! -e $state/identity.json ]]; then
    if [[ -z $master ]]; then read -rp '主控 HTTPS 地址：' master; fi
    echo '在主控管理台的「宿主机 → 添加宿主机」输入下面的配对码。'
    "$src/openqz-controller" managed -platform pve -home "$state" -master "$master" pair
elif [[ -n $master ]]; then
    origin=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["origin"])' < "$state/identity.json")
    [[ ${master%/} == "$origin" ]] || die "已有配对，请核对主控地址；切换地址请使用 managed change-master"
else
    echo '沿用现有宿主机身份。'
fi

install -m 0700 "$src/openqz-controller" "$bin/controller.new"
mv -f "$bin/controller.new" "$bin/controller"
install -m 0600 "$src/VERSION" "$bin/VERSION"
install -m 0644 "$src/LICENSE" "$bin/LICENSE"
install -m 0644 "$src/openqz-pve.service" "$unit"
systemctl daemon-reload
systemctl enable openqz-pve.service
systemctl restart openqz-pve.service
sleep 3
systemctl is-active --quiet openqz-pve.service || die '启动失败，请查看 journalctl -u openqz-pve -n 50'
echo "OpenQZ PVE $(<"$bin/VERSION") 已启动，请在主控确认在线状态。"
