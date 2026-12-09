#!/bin/bash
# Build-time step (Containerfile, level 3 of the image-slimming report): deletes the kernel
# drivers halOS has no use for, then every module left that needs one of them, then the firmware
# only those drivers asked for, and checks that the drivers halOS needs still load.
#
#   trim-modules.sh <kernel version>
#
# Gone: Wi-Fi, Bluetooth, sound, TV and cameras (HDMI CEC stays: amdgpu's display code uses it),
# other makers' GPUs, InfiniBand, mobile modems, CAN, IEEE 802.15.4, NFC and staging drivers.
# A directory missing from the kernel stops the build, so a kernel that moved one is noticed.
set -euo pipefail
kver="${1:?usage: trim-modules.sh <kernel version>}"
m="/usr/lib/modules/$kver"
cd "$m/kernel"

die() { echo "trim-modules: $*" >&2; exit 1; }
# The firmware every module and every built-in driver names (MODULE_FIRMWARE), before and after.
# Called as a plain statement, so a failing modinfo stops the build (xargs then exits 123).
fw_of() {
  { find . -name '*.ko*' -print0 | xargs -0 -r modinfo -F firmware &&
    tr '\0' '\n' < "$m/modules.builtin.modinfo" | sed -n 's/^[^.]*\.firmware=//p'; } | sort -u
}
fw_before="$(mktemp)"; fw_after="$(mktemp)"; fw_kept="$(mktemp)"
fw_of > "$fw_before" || die "listing the modules' firmware failed"

cec="$(mktemp -d)"
cp -a drivers/media/cec "$cec/"
for d in drivers/net/wireless net/wireless net/mac80211 drivers/bluetooth net/bluetooth sound drivers/media \
         drivers/soundwire drivers/infiniband drivers/gpu/drm/nouveau drivers/gpu/drm/i915 drivers/gpu/drm/xe \
         drivers/gpu/drm/radeon drivers/gpu/drm/vmwgfx drivers/gpu/drm/gma500 drivers/net/wwan drivers/net/can \
         net/can drivers/net/ieee802154 net/ieee802154 net/mac802154 drivers/staging drivers/nfc net/nfc; do
  [ -e "$d" ] || die "$d is not in kernel $kver; check the list"
  rm -rf "$d"
done
mkdir -p drivers/media
cp -a "$cec/cec" drivers/media/
rm -rf "$cec"

# A module that needs a deleted one can never load: delete it too, until none is left.
dep_err="$(mktemp)"
orphans_now() {
  depmod -n -e -F "$m/System.map" "$kver" 2> "$dep_err" > /dev/null || { cat "$dep_err" >&2; die "depmod failed"; }
  sed -nE 's|.* ([^ ]+\.ko[^ ]*) needs unknown symbol .*|\1|p' "$dep_err" | sort -u
}
for _ in 1 2 3 4 5 6 7 8; do
  orphans="$(orphans_now)" || exit 1
  [ -n "$orphans" ] || break
  printf '%s\n' "$orphans" | sed "s|^/lib/modules/$kver/kernel/|trim-modules: also removed |"
  printf '%s\n' "$orphans" | sed 's|^/lib/|/usr/lib/|' | xargs rm -f
done
orphans="$(orphans_now)" || exit 1
[ -z "$orphans" ] || die "modules still need deleted ones: $orphans"
rm -f "$dep_err"
depmod -a "$kver"

# Firmware only the deleted drivers named goes with them; firmware a remaining driver names stays.
# Every name a remaining driver asks for that resolves now must still resolve afterwards (a link
# to a deleted file, swept below, would otherwise take a kept driver's firmware with it).
fw_of > "$fw_after" || die "listing the modules' firmware failed"
fw_there() { local c; for c in "/usr/lib/firmware/$1" "/usr/lib/firmware/$1.xz" "/usr/lib/firmware/$1.zst"; do [ -e "$c" ] && return 0; done; return 1; }
while IFS= read -r f; do if [ -n "$f" ] && fw_there "$f"; then printf '%s\n' "$f"; fi; done < "$fw_after" > "$fw_kept"
gone=0
while IFS= read -r f; do
  [ -n "$f" ] || continue
  for c in "/usr/lib/firmware/$f" "/usr/lib/firmware/$f.xz" "/usr/lib/firmware/$f.zst"; do
    if [ -f "$c" ] || [ -L "$c" ]; then rm -f "$c"; gone=$((gone + 1)); fi
  done
done < <(comm -23 "$fw_before" "$fw_after")
find /usr/lib/firmware -xtype l -delete
find /usr/lib/firmware -mindepth 1 -type d -empty -delete
lost=0
while IFS= read -r f; do fw_there "$f" || { echo "trim-modules: $f is gone, but a remaining driver needs it" >&2; lost=1; }; done < "$fw_kept"
[ "$lost" = 0 ] || exit 1
rm -f "$fw_before" "$fw_after" "$fw_kept"
echo "trim-modules: $gone firmware files went with their drivers"

for want in amdgpu amdxdna amd_pmf r8169 igc virtio_net virtio_blk virtio_gpu nvme xfs dm_crypt tpm_crb cec; do
  modprobe -S "$kver" --show-depends "$want" > /dev/null || die "$want can't load"
done
for f in amdgpu amdnpu amd-ucode rtl_nic; do
  [ -d "/usr/lib/firmware/$f" ] || die "/usr/lib/firmware/$f is gone"
done
echo "trim-modules: kernel $kver now has $(find "$m/kernel" -name '*.ko*' | wc -l) modules"
