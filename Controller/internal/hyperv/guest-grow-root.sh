set -eu
export LC_ALL=C PATH=/usr/sbin:/usr/bin:/sbin:/bin
fail() { echo "$*" >&2; exit 1; }
bytes() { df -B1 --output=size / | tail -1 | tr -d ' '; }
before=$(bytes)
root=$(findmnt -nro SOURCE /)
fs=$(findmnt -nro FSTYPE /)
case "$fs" in
  ext4|ext3) command -v resize2fs >/dev/null ;;
  xfs) command -v xfs_growfs >/dev/null ;;
  *) fail "Unsupported system filesystem: $fs" ;;
esac
part=$(readlink -f "$root")
lvm=no
if [ "$(lsblk -dnro TYPE "$root")" = lvm ]; then
  lvm=yes
  vg=$(lvs --noheadings -o vg_name "$root" | xargs)
  # A previous extension may have added a second linear segment after swap.
  [ -n "$vg" ] && [ "$(lvs --noheadings -o segtype "$root" | sort -u | xargs)" = linear ] || fail "Expected a linear root LV"
  part=$(pvs --noheadings -o pv_name,vg_name | awk -v vg="$vg" '$2==vg {print $1}')
  [ "$(echo "$part" | wc -w)" -eq 1 ] || fail "Expected one root PV"
  command -v pvresize >/dev/null && command -v lvextend >/dev/null || fail "LVM tools missing"
fi
echo "$part" | grep -Eq '^/dev/sd[a-z][1-9][0-9]*$' || fail "Expected a Hyper-V SCSI root partition"
disk=$(echo "$part" | sed 's/[0-9]*$//')
num=${part#"$disk"}
dev=${disk#/dev/}
start=$(cat "/sys/class/block/${part#/dev/}/start")
end=$((start + $(blockdev --getsz "$part")))
total=$(blockdev --getsz "$disk")
if [ $((total - end)) -gt 32768 ]; then
  for sibling in /sys/class/block/"$dev"/"$dev"*/start; do
    [ "$(cat "$sibling")" -le "$start" ] || fail "Another partition follows the system volume"
  done
  table=$(sfdisk -d "$disk")
  grow() {
    printf ',+\n' | sfdisk --no-reread --no-tell-kernel --backup -O "/root/openqz-$$-$1" -N "$1" "$disk" >&2
    partx -u -n "$1" "$disk" >&2
  }
  case "$table" in
    "label: dos"*)
      [ "$total" -lt 4294967296 ] && [ "$(blockdev --getss "$disk")" = 512 ] || fail "Unsupported MBR disk size"
      if [ "$num" -ge 5 ]; then
        # Debian template: an extended container followed by one logical PV.
        [ "$num" = 5 ] && echo "$table" | grep -Eq "^${disk}2 .*type=(5|f|0f)$" || fail "Unsupported extended partition layout"
        grow 2
      fi
      grow "$num" ;;
    "label: gpt"*)
      command -v growpart >/dev/null || fail "GPT expansion requires growpart"
      growpart "$disk" "$num" >&2 ;;
    *) fail "Unsupported partition table" ;;
  esac
  [ "$(cat "/sys/class/block/${part#/dev/}/start")" = "$start" ] && [ $((start + $(blockdev --getsz "$part"))) -gt "$end" ] || fail "Partition verification failed"
fi
if [ "$lvm" = yes ]; then
  pvresize "$part" >&2
  free=$(vgs --noheadings -o vg_free_count "$vg" | xargs)
  if [ "$free" -gt 0 ]; then
    lvextend -l "+$free" "$root" "$part" >&2
  fi
fi
case "$fs" in
  ext*) resize2fs "$root" >&2 ;;
  xfs) xfs_growfs / >&2 ;;
esac
after=$(bytes)
[ "$after" -ge "$before" ] || fail "Filesystem verification failed"
printf '{"beforeBytes":%s,"afterBytes":%s}\n' "$before" "$after"
