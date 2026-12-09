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

# The firmware every module names (MODULE_FIRMWARE), before and after.
fw_of() { find . -name '*.ko*' -print0 | xargs -0 -r modinfo -F firmware 2> /dev/null | sort -u; }
fw_before="$(mktemp)"
fw_of > "$fw_before"

cec="$(mktemp -d)"
cp -a drivers/media/cec "$cec/"
for d in drivers/net/wireless net/wireless net/mac80211 drivers/bluetooth net/bluetooth sound drivers/media \
         drivers/soundwire drivers/infiniband drivers/gpu/drm/nouveau drivers/gpu/drm/i915 drivers/gpu/drm/xe \
         drivers/gpu/drm/radeon drivers/gpu/drm/vmwgfx drivers/gpu/drm/gma500 drivers/net/wwan drivers/net/can \
         net/can drivers/net/ieee802154 net/ieee802154 net/mac802154 drivers/staging drivers/nfc net/nfc; do
  [ -e "$d" ] || { echo "trim-modules: $d is not in kernel $kver; check the list" >&2; exit 1; }
  rm -rf "$d"
done
mkdir -p drivers/media
cp -a "$cec/cec" drivers/media/
rm -rf "$cec"

# A module that needs a deleted one can never load: delete it too, until none is left.
orphans=""
for _ in 1 2 3 4 5; do
  orphans="$(depmod -n -e -F "$m/System.map" "$kver" 2>&1 > /dev/null \
    | sed -nE 's|.* ([^ ]+\.ko[^ ]*) needs unknown symbol .*|\1|p' | sort -u)"
  [ -n "$orphans" ] || break
  printf '%s\n' "$orphans" | sed "s|^/lib/modules/$kver/kernel/|trim-modules: also removed |"
  printf '%s\n' "$orphans" | sed 's|^/lib/|/usr/lib/|' | xargs rm -f
done
[ -z "$orphans" ] || { echo "trim-modules: modules still need deleted ones" >&2; exit 1; }
depmod -a "$kver"

# Firmware only the deleted drivers named goes with them; firmware a remaining driver names stays.
gone=0
while IFS= read -r f; do
  [ -n "$f" ] || continue
  for c in "/usr/lib/firmware/$f" "/usr/lib/firmware/$f.xz" "/usr/lib/firmware/$f.zst"; do
    if [ -f "$c" ] || [ -L "$c" ]; then rm -f "$c"; gone=$((gone + 1)); fi
  done
done < <(fw_of | comm -23 "$fw_before" -)
rm -f "$fw_before"
find /usr/lib/firmware -xtype l -delete
find /usr/lib/firmware -mindepth 1 -type d -empty -delete
echo "trim-modules: $gone firmware files went with their drivers"

for want in amdgpu amdxdna amd_pmf r8169 igc virtio_net virtio_blk virtio_gpu nvme xfs dm_crypt tpm_crb cec; do
  modprobe -S "$kver" --show-depends "$want" > /dev/null || { echo "trim-modules: $want can't load" >&2; exit 1; }
done
for f in amdgpu amdnpu amd-ucode rtl_nic; do
  [ -d "/usr/lib/firmware/$f" ] || { echo "trim-modules: /usr/lib/firmware/$f is gone" >&2; exit 1; }
done
echo "trim-modules: kernel $kver now has $(find "$m/kernel" -name '*.ko*' | wc -l) modules"
