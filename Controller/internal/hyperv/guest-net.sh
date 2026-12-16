set -eu
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
IFS= read -r mac
IFS= read -r cidr
IFS= read -r gateway
IFS= read -r dns
iface=
for addr in /sys/class/net/*/address; do
    [ -f "$addr" ] || continue
    actual=$(tr -d ':\n' < "$addr")
    if [ "$actual" = "$mac" ]; then
        [ -z "$iface" ] || { echo 'Guest MAC is ambiguous' >&2; exit 1; }
        iface=${addr%/address}; iface=${iface##*/}
    fi
done
[ -n "$iface" ] || { echo 'Guest MAC was not found' >&2; exit 1; }
umask 077
if command -v nmcli >/dev/null && systemctl -q is-active NetworkManager; then
uuid=$(LC_ALL=C nmcli -t -f UUID,DEVICE connection show --active | awk -F: -v i="$iface" '$2==i{print $1}')
if [ -z "$uuid" ]; then
    nmcli connection add type ethernet ifname "$iface" con-name "openqz-$iface" 1>&2
    uuid=$(nmcli -t -f UUID,NAME connection show | awk -F: -v n="openqz-$iface" '$2==n{print $1}')
fi
nmcli connection modify uuid "$uuid" ipv4.method manual ipv4.addresses "$cidr" ipv4.gateway "$gateway" ipv4.dns "$dns" 1>&2
nmcli connection up uuid "$uuid" ifname "$iface" 1>&2
elif command -v networkctl >/dev/null && systemctl -q is-active systemd-networkd; then
    install -d -m 755 /etc/systemd/network
    f="/etc/systemd/network/00-openqz-$mac.network"
    temp=$(mktemp "$f.XXXXXX")
    { printf '[Match]\nMACAddress=%s\n[Network]\nDHCP=no\nAddress=%s\n' "$(cat "/sys/class/net/$iface/address")" "$cidr"; [ -z "$gateway" ] || printf 'Gateway=%s\n' "$gateway"; for ns in $(printf %s "$dns"|tr , ' '); do printf 'DNS=%s\n' "$ns"; done; } >"$temp"
    chmod 644 "$temp"; mv "$temp" "$f"
    networkctl reload >&2
    networkctl reconfigure "$iface" >&2
elif [ -d /etc/sysconfig/network-scripts ]; then
    f="/etc/sysconfig/network-scripts/ifcfg-$iface"
    temp=$(mktemp "$f.XXXXXX")
    if [ -f "$f" ]; then
        awk -F= '$1 !~ /^(DEVICE|NAME|HWADDR|UUID|ONBOOT|BOOTPROTO|IPADDR[0-9]*|PREFIX[0-9]*|NETMASK[0-9]*|GATEWAY[0-9]*|DNS[0-9]+|DEFROUTE|PEERDNS)$/' "$f" >"$temp"
    fi
    {
        printf 'DEVICE=%s\nNAME=%s\nONBOOT=yes\nBOOTPROTO=none\nIPADDR=%s\nPREFIX=%s\n' "$iface" "$iface" "${cidr%/*}" "${cidr#*/}"
        if [ -n "$gateway" ]; then printf 'GATEWAY=%s\nDEFROUTE=yes\n' "$gateway"; else echo 'DEFROUTE=no'; fi
        n=0; for ns in $(printf %s "$dns"|tr , ' '); do n=$((n+1)); printf 'DNS%s=%s\n' "$n" "$ns"; done
    } >>"$temp"
    mv "$temp" "$f"
    if command -v restorecon >/dev/null; then restorecon "$f" >&2; fi
    if command -v ifup >/dev/null; then ifup "$iface" >&2 || :; fi
elif command -v ifup >/dev/null && command -v ifquery >/dev/null; then
    # ifupdown commonly defines the primary adapter directly in interfaces.
    install -d -m 755 /etc/network/interfaces.d
    if [ ! -f /etc/network/interfaces ]; then printf 'auto lo\niface lo inet loopback\nsource /etc/network/interfaces.d/*\n' >/etc/network/interfaces; fi
    set -- /etc/network/interfaces
    for part in /etc/network/interfaces.d/*; do [ ! -f "$part" ] || set -- "$@" "$part"; done
    f=$(awk -v i="$iface" '$1=="iface" && $2==i && $3=="inet"{print FILENAME}' "$@")
    if [ -z "$f" ]; then
        f="/etc/network/interfaces.d/openqz-$mac"
        if ! grep -Eq '^[[:space:]]*(source|source-directory)[[:space:]]+/etc/network/interfaces\.d(/\*)?([[:space:]]|$)' /etc/network/interfaces; then
            printf '\nsource /etc/network/interfaces.d/openqz-%s\n' "$mac" >> /etc/network/interfaces
        fi
        printf 'auto %s\niface %s inet manual\n' "$iface" "$iface" >"$f"
    fi
    [ -f "$f" ] || { echo 'ambiguous IPv4 interfaces stanza' >&2; exit 1; }
    tmp=$(mktemp "$f.XXXXXX")
    awk -v i="$iface" -v ip="$cidr" -v gw="$gateway" -v dns="$dns" '
    $1=="iface" && $2==i && $3=="inet"{print "iface "i" inet static";print "    address "ip;if(gw!="")print "    gateway "gw;gsub(/,/," ",dns);if(dns!="")print "    dns-nameservers "dns;own=1;next}
    $1~/^(auto|allow-|iface$|mapping$|source)/{own=0}
    own && $1~/^(address|gateway|netmask|dns-nameservers|broadcast|network)$/{next}
    {print}' "$f" > "$tmp"
    ifdown --force "$iface" >&2 || :; chmod --reference="$f" "$tmp"; mv "$tmp" "$f"; ifup "$iface" >&2
else
    echo 'No supported active network backend' >&2; exit 1
fi
has_address(){ ip -4 -o addr show dev "$iface" | awk '{print $4}' | grep -Fx "$cidr" >/dev/null; }
has_route(){ [ -z "$gateway" ] || ip -4 route show default dev "$iface" | awk '{print $3}' | grep -Fx "$gateway" >/dev/null; }
ip link set dev "$iface" up
for delay in 1 2 3 4 5; do
    has_address && has_route && break
    sleep 1
done
has_address || ip -4 addr replace "$cidr" dev "$iface"
has_route || ip -4 route replace default via "$gateway" dev "$iface"
has_address || { echo "IPv4 readback failed for $iface: $cidr" >&2; exit 1; }
has_route || { echo "Route readback failed for $iface: $gateway" >&2; exit 1; }
if [ -n "$dns" ] && [ -n "$gateway" ] && [ ! -L /etc/resolv.conf ] && ! systemctl -q is-active systemd-resolved; then
    tmp=$(mktemp)
    if [ -f /etc/resolv.conf ]; then awk '$1!="nameserver"' /etc/resolv.conf >"$tmp"; fi
    for ns in $(printf %s "$dns"|tr , ' '); do printf 'nameserver %s\n' "$ns" >>"$tmp"; done
    cat "$tmp" >/etc/resolv.conf; chmod 644 /etc/resolv.conf; rm "$tmp"
fi
printf '{"changed":true,"addressCidr":"%s"}\n' "$cidr"
