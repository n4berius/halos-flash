#!/bin/bash
# The guided installer's questions and disk choice, against fake disk tools. Each run's kickstart
# lines are also parsed with pykickstart, the installer's own parser, when it is installed. The
# ISO workflow runs this again inside the installer image, with its own tools and parser.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
# lsblk: the disk list as JSON, a disk's filesystems and partitions from files, and a parent.
f lsblk 'case "$*" in
  "-J -b -d -o NAME,TYPE,TRAN,RM,RO,SIZE,MODEL") cat "$FAKE/disks.json" ;;
  "-nro FSTYPE "*) cat "$FAKE/fs.${3#/dev/}" 2>/dev/null || true ;;
  "-nro TYPE "*) echo disk; cat "$FAKE/parts.${3#/dev/}" 2>/dev/null || true ;;
  "-ndo PKNAME "*) case "$3" in /dev/sdb1) echo sdb ;; /dev/nvme1n1p3) echo nvme1n1 ;; esac ;;
  *) echo "lsblk $*" >&2; exit 9 ;;
esac'
f wipefs 'cat "$FAKE/pt.${5#/dev/}" 2>/dev/null || true'
f blkid '[ -n "${FAKE_ANSWERS_DEV:-}" ] && [ "$2" = HALOS_ANSWERS ] && echo "$FAKE_ANSWERS_DEV" || exit 2'
f findmnt '[ "$3" = /run/install/repo ] && echo /dev/sdb1 || exit 1'
f mount 'echo "mount $*" >> "$FAKE/log"; cp "$FAKE/answers" "$4/answers"'
f umount 'true'
f systemctl 'echo "systemctl $*" >> "$FAKE/log"'
f getent '[ "$2" = sssd ]'
f pvs 'cat "$FAKE/pvs" 2>/dev/null || true'
# The key helper (files/usr/libexec/halogen/ssh-unlock, tested in tests/ssh-unlock.sh): keys are
# lines starting "ssh-ed25519 "; codeberg user alice has one. nm-online says whether there's network.
f ssh-unlock 'case "$1" in
  check) grep "^ssh-ed25519 " || exit 1 ;;
  fetch) [ "$3" = alice ] && echo "ssh-ed25519 AAAAalice alice@laptop" || { echo "ssh-unlock: $3 has no public keys on $2" >&2; exit 1; } ;;
  describe) sed "s/^/  KEY /" ;;
esac'
f nm-online '[ -z "${FAKE_OFFLINE:-}" ]'
export PATH="$work/bin:$PATH" HALOS_KEYS_TOOL="$work/bin/ssh-unlock" HALOS_UNLOCK_DIR="$work"
# The unlock choice and keys plan-install hands on, in its own %post (#13): "choice" alone, then
# the keys, one per line; nothing at all without encryption.
handoff() {
  sed -n "/^\/usr\/libexec\/halos\/save-unlock /,/^HALOS_KEYS\$/p" "$ks" | sed "s|^/usr/libexec/halos/save-unlock \([a-z]*\) [a-z0-9]* <<'HALOS_KEYS'\$|\1|; /^HALOS_KEYS\$/d"
}
plan="$repo/installer/guided/plan-install"
ks="$work/plan.ks"
ok() { echo "ok: $*"; }
expect() { grep -qF -- "$2" "$1" || { echo "expected '$2' in $1:" >&2; cat "$1" >&2; exit 1; }; }
disk() { # name size tran model
  printf '{"name":"%s","type":"disk","tran":%s,"rm":false,"ro":false,"size":%s,"model":"%s"}' \
    "$1" "$([ -n "$3" ] && echo "\"$3\"" || echo null)" "$2" "$4"
}
disks() { local IFS=,; printf '{"blockdevices":[%s]}\n' "$*" > "$work/disks.json"; }
run() { # stdin: what is typed
  rm -f "$ks"; : > "$work/log"
  if "$plan" "$ks" > "$work/out" 2>&1; then rc=0; else rc=$?; fi
}
# A stop: exit 1 and no kickstart lines written.
stopped() { [ "$rc" = 1 ] && [ ! -e "$ks" ]; }
typed() { printf '%s\n' "$@" > "$work/in"; run < "$work/in"; }
# The kickstart as Anaconda reads it: the guided file with these lines in place of %include.
parse() {
  if ! python3 -c 'import pykickstart' 2>/dev/null; then
    # The ISO workflow runs this inside the installer image, where it must be there.
    [ -z "${HALOS_REQUIRE_PYKICKSTART:-}" ] || { echo "pykickstart is missing" >&2; exit 1; }
    return 0
  fi
  sed -e "s|^%include .*|cat $ks|e" "$repo/installer/guided/halos-guided.ks" > "$work/full.ks"
  python3 - "$work/full.ks" "$@" <<'PY'
import subprocess, sys
from pykickstart.parser import KickstartParser
from pykickstart.version import makeVersion
h = makeVersion()
KickstartParser(h).readKickstart(sys.argv[1])
# A SHA-512 crypt hash, compared by hashing the expected password with the same salt.
def plain(h, crypted):
  if not crypted or not h.startswith("$6$"): return ("NOT HASHED", h)
  return h
def matches(h, pw):
  salt = h.split("$")[2]
  out = subprocess.run(["openssl", "passwd", "-6", "-salt", salt, "-stdin"], input=pw,
                       capture_output=True, text=True, check=True).stdout.strip()
  return out == h
got = {
  "luks": [p.passphrase for p in h.partition.partitions if p.encrypted],
  "root": plain(h.rootpw.password, h.rootpw.isCrypted) if not h.rootpw.lock else None,
  "allow_ssh": h.rootpw.allow_ssh,
  "admin": [(u.name, plain(u.password, u.isCrypted), u.groups) for u in h.user.userList],
  "disk": h.ignoredisk.onlyuse,
  "lvs": sorted((l.name, l.mountpoint, l.grow) for l in h.logvol.lvList),
  "vg": [v.vgname for v in h.volgroup.vgList],
  "sshkey": [(k.username, k.key) for k in h.sshkey.sshUserList],
}
want = eval(sys.argv[2])
for k, v in want.items():
  g = got[k]
  if k == "root" and v is not None and isinstance(g, str): g = v if matches(g, v) else g
  if k == "admin": g = [(n, v[i][1] if i < len(v) and isinstance(p, str) and matches(p, v[i][1]) else p, gr)
                        for i, (n, p, gr) in enumerate(g)]
  if g != v: sys.exit(f"pykickstart read {k} = {got[k]!r}, expected {v!r}")
PY
}
TB=2000398934016; SMALL=256060514304; STICK=32017047552

# One empty internal disk and a TPM: the disk's yes and Enter at "Encrypt the disk?", nothing else
# (owner's choice: one question; encryption optional, Enter encrypts).
# The USB stick (the installer) and a small disk are never offered. The disk is encrypted with a
# random key that save-tpm hands to the TPM; no account is made, and root's marker opens setup.
mkdir -p "$work/tpm"; echo 2 > "$work/tpm/tpm_version_major"
export HALOS_TPM_SYS="$work/tpm"
disks "$(disk nvme0n1 $TB nvme 'WD_BLACK SN850X')" "$(disk sdb $STICK usb 'Cruzer')" "$(disk sda $SMALL sata 'Old SSD')"
typed yes ''
[ "$rc" = 0 ] || { cat "$work/out" >&2; echo "guided install failed" >&2; exit 1; }
expect "$work/out" '2TB  WD_BLACK SN850X  (empty)'
expect "$work/out" 'Remove the USB drive when it restarts'
if grep -q sdb "$work/out"; then echo "the USB stick was offered" >&2; exit 1; fi
expect "$work/out" 'Too small, not used:'
expect "$work/out" 'This asks which disk to erase, and whether to encrypt it'
expect "$work/out" 'Encrypt the disk? [Y/n]'
expect "$work/out" "Its TPM unlocks the disk at each boot"
expect "$ks" 'network --hostname=halos'
expect "$ks" 'ignoredisk --only-use=nvme0n1'
expect "$ks" 'clearpart --all --initlabel --disklabel=gpt --drives=nvme0n1'
expect "$ks" 'rootpw --lock'
expect "$ks" 'volgroup halos pv.halos'
expect "$ks" 'part /boot/efi --fstype=efi --ondisk=nvme0n1 --size=1024'
expect "$ks" 'part /boot     --fstype=xfs --ondisk=nvme0n1 --size=2048'
if grep -q reqpart "$ks"; then echo "the boot partitions are left to Anaconda" >&2; exit 1; fi
if grep -q '^user ' "$ks"; then echo "an account was made" >&2; exit 1; fi
expect "$ks" 'reboot'
expect "$ks" '--size=4096 --fsoptions=nodev,nosuid,noexec'
[ "$(stat -c %a "$ks")" = 600 ] || { echo "the kickstart lines are readable by others" >&2; exit 1; }
key="$(sed -n "/^\/usr\/libexec\/halos\/save-tpm nvme0n1 <<'HALOS_KEY'\$/{n;p}" "$ks")"
[[ "$key" =~ ^[0-9a-f]{64}$ ]] || { cat "$ks" >&2; echo "no random key handed to save-tpm" >&2; exit 1; }
grep -q -- "--passphrase='$key'" "$ks" || { echo "the disk isn't encrypted with the key save-tpm gets" >&2; exit 1; }
grep -q '^%post --nochroot --erroronfail --interpreter=/usr/bin/bash$' "$ks" || { echo "a failed TPM binding wouldn't stop the install" >&2; exit 1; }
[ "$(grep -c '^/usr/libexec/halos/save-first-admin$' "$ks")" = 1 ] || { echo "no first-boot setup marker" >&2; exit 1; }
if grep -q "$key" "$work/out" || grep -q 'save-unlock\|save-recovery' "$ks"; then echo "the key was shown, or an unlock choice or boot password handed on" >&2; exit 1; fi
parse "{'luks': ['$key'], 'root': None, 'admin': [], 'disk': ['nvme0n1'],
  'vg': ['halos'], 'lvs': [('audit', '/var/log/audit', False), ('configs', '/var/srv/configs', False),
  ('home', '/home', False), ('log', '/var/log', False), ('logs', '/var/srv/logs', False), ('models', '/var/srv/models', True),
  ('root', '/', False), ('var', '/var', False)]}"
key2="$(typed yes y; sed -n "/^\/usr\/libexec\/halos\/save-tpm nvme0n1 <<'HALOS_KEY'\$/{n;p}" "$ks")"
[ "$key2" != "$key" ] || { echo "the same key twice" >&2; exit 1; }
ok "one empty disk: one yes, a TPM-held encrypted disk with a random key, no account, the setup marker"

# Encryption is optional: n (after an answer that is neither) installs a plain disk, no key.
typed yes maybe n
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" 'Please answer yes or no.'
if grep -q 'save-tpm\|--encrypted\|--passphrase' "$ks"; then cat "$ks" >&2; echo "encrypted after a no" >&2; exit 1; fi
expect "$ks" '/usr/libexec/halos/save-first-admin'
parse "{'luks': [], 'admin': []}"
ok "a no at the encryption question installs a plain disk"

# No TPM 2.0: the question is still asked, Enter means no; yes asks for a passphrase twice.
echo 1 > "$work/tpm/tpm_version_major"
typed yes ''
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" 'This machine has no TPM 2.0'
expect "$work/out" 'Encrypt the disk? [y/N]'
if grep -q 'encrypted\|save-tpm' "$ks"; then echo "encrypted without a TPM after Enter" >&2; exit 1; fi
expect "$ks" '/usr/libexec/halos/save-first-admin'
parse "{'luks': [], 'admin': []}"
typed yes y 'short' 'short' 'long enough pass' 'other pass 123' 'long enough pass' 'long enough pass'
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" "That passphrase can't be used: it is shorter than 8 characters."
expect "$work/out" 'The two passphrases differ.'
if grep -q 'long enough pass' "$work/out" || grep -q 'save-tpm' "$ks"; then cat "$work/out" "$ks" >&2; echo "the passphrase was shown, or save-tpm run without a TPM" >&2; exit 1; fi
grep -q -- "--passphrase='long enough pass'" "$ks" || { cat "$ks" >&2; echo "not encrypted with the typed passphrase" >&2; exit 1; }
expect "$ks" '/usr/libexec/halos/save-first-admin'
parse "{'luks': ['long enough pass'], 'admin': []}"
echo 2 > "$work/tpm/tpm_version_major"
ok "without a TPM 2.0 encryption is still asked (Enter: no), and yes asks for the passphrase twice"

# save-tpm, run by that %post: the TPM gets a key with no PCRs, the key must open the disk by
# itself, then the random key is wiped; any failure stops the install.
f cryptenroll 'echo "cryptenroll $* key=$(cat "${1#--unlock-key-file=}")" >> "$FAKE/tpm.log"; [ -z "${FAKE_ENROLL_FAILS:-}" ] || exit 1; case "$*" in *--wipe-slot*) [ -z "${FAKE_WIPE_FAILS:-}" ] ;; esac'
f cryptsetup 'echo "cryptsetup $*" >> "$FAKE/tpm.log"; [ -z "${FAKE_TOKEN_FAILS:-}" ]'
cp "$work/bin/lsblk" "$work/lsblk.orig"
f lsblk 'case "$*" in "-rnpo PATH,FSTYPE /dev/nvme0n1") printf "/dev/nvme0n1 \n/dev/nvme0n1p1 vfat\n/dev/nvme0n1p3 crypto_LUKS\n" ;; *) exit 9 ;; esac'
mkdir -p "$work/keydir"
tpm() { : > "$work/tpm.log"; printf '%s\n' "$key" | HALOS_KEY_DIR="$work/keydir" HALOS_CRYPTENROLL="$work/bin/cryptenroll" HALOS_CRYPTSETUP="$work/bin/cryptsetup" \
  "$repo/installer/guided/save-tpm" "$@" > "$work/out" 2>&1; }
tpm nvme0n1 || { cat "$work/out" >&2; exit 1; }
sed -n 1p "$work/tpm.log" | grep -q "^cryptenroll --unlock-key-file=$work/keydir/halos-key\.[A-Za-z0-9]* --tpm2-device=auto --tpm2-pcrs= /dev/nvme0n1p3 key=$key\$" || { cat "$work/tpm.log" >&2; exit 1; }
sed -n 2p "$work/tpm.log" | grep -qx "cryptsetup open --test-passphrase --token-only --token-type systemd-tpm2 /dev/nvme0n1p3" || { cat "$work/tpm.log" >&2; exit 1; }
sed -n 3p "$work/tpm.log" | grep -q "^cryptenroll --unlock-key-file=.* --wipe-slot=password /dev/nvme0n1p3 key=$key\$" || { cat "$work/tpm.log" >&2; exit 1; }
if ls "$work"/keydir/halos-key.* > /dev/null 2>&1; then echo "the key file was left" >&2; exit 1; fi
FAKE_TOKEN_FAILS=1 tpm nvme0n1 && { echo "a TPM key that doesn't open the disk passed" >&2; exit 1; }
grep -q 'wipe-slot' "$work/tpm.log" && { echo "the random key was wiped though the TPM can't open the disk" >&2; exit 1; }
expect "$work/out" 'the install stops'
FAKE_ENROLL_FAILS=1 tpm nvme0n1 && { echo "a failed enroll passed" >&2; exit 1; }
FAKE_WIPE_FAILS=1 tpm nvme0n1 && { echo "a failed wipe of the random key passed" >&2; exit 1; }
expect "$work/out" "random key couldn't be wiped"
printf 'not a key\n' | HALOS_KEY_DIR="$work/keydir" HALOS_CRYPTENROLL="$work/bin/cryptenroll" "$repo/installer/guided/save-tpm" nvme0n1 > "$work/out" 2>&1 && { echo "a bad key passed" >&2; exit 1; }
tpm 'nvme0n1;x' && { echo "a bad disk name passed" >&2; exit 1; }
cp "$work/lsblk.orig" "$work/bin/lsblk"
# save-first-admin: root's marker in the new /var, 0600 in a 0750 folder; a link refuses.
mkdir -p "$work/newvar/lib"
HALOS_SAVE_VAR="$work/newvar" "$repo/installer/guided/save-first-admin" > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
if ! { [ -f "$work/newvar/lib/halos/first-admin" ] && [ "$(stat -c %a "$work/newvar/lib/halos/first-admin")" = 600 ] \
  && [ "$(stat -c %a "$work/newvar/lib/halos")" = 750 ]; }; then
  echo "the marker is wrong" >&2; exit 1
fi
mkdir -p "$work/var2/lib"; ln -s "$work/elsewhere" "$work/var2/lib/halos"
HALOS_SAVE_VAR="$work/var2" "$repo/installer/guided/save-first-admin" > "$work/out" 2>&1 && { echo "a link was followed" >&2; exit 1; }
ok "save-tpm binds the TPM, checks its key opens the disk, then wipes the random key; save-first-admin leaves the marker"

# A disk that holds data, or two disks: the disk's name must be typed. A wrong name asks again.
echo crypto_LUKS > "$work/fs.nvme0n1"; echo part > "$work/parts.nvme0n1"
disks "$(disk nvme0n1 $TB nvme 'WD_BLACK SN850X')" "$(disk sdb $STICK usb 'Cruzer')"
typed yes
stopped || { echo "a disk with data was taken on a yes" >&2; exit 1; }
expect "$work/out" '(has data: crypto_LUKS)'
typed nvme1n1 nvme0n1 ''
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" "'nvme1n1' isn't one of the disks above"
rm -f "$work/fs.nvme0n1" "$work/parts.nvme0n1"
disks "$(disk nvme0n1 $TB nvme A)" "$(disk nvme1n1 $TB nvme B)"
typed nvme1n1 ''
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$ks" 'ignoredisk --only-use=nvme1n1'
# An earlier install's halos volume group on the other disk stops it; on the chosen disk it doesn't.
echo '  /dev/nvme1n1p3 halos' > "$work/pvs"
typed nvme0n1 ''
stopped || { echo "a second halos volume group was allowed" >&2; exit 1; }
expect "$work/out" 'Disk nvme1n1 already has a halOS volume group'
typed nvme1n1 ''
[ "$rc" = 0 ] || { cat "$work/out" >&2; echo "reinstalling over halos was refused" >&2; exit 1; }
rm "$work/pvs"
ok "a disk with data, or a choice of two, needs its name typed; one halos volume group only"

# Stopping: a no, an empty name, or no disk big enough. Nothing is written, and the machine
# powers off.
disks "$(disk nvme0n1 $TB nvme A)"
typed no ''
stopped || { echo "a no did not stop" >&2; exit 1; }
expect "$work/log" 'systemctl poweroff'
disks "$(disk nvme0n1 $TB nvme A)" "$(disk nvme1n1 $TB nvme B)"
typed '' ''
stopped || { echo "an empty disk name did not stop" >&2; exit 1; }
disks "$(disk sda $SMALL sata 'Old SSD')"
typed ''
stopped || { echo "a small disk was used" >&2; exit 1; }
expect "$work/out" 'needs an internal disk of at least 480GB'
ok "a no, an empty name or a small disk stops with nothing written"

# An answers volume alone changes nothing: without the unattended entry, the questions are asked.
export FAKE_ANSWERS_DEV=/dev/vdb
disks "$(disk vda $TB '' QEMU)" "$(disk vdb 376832 '' QEMU)"
echo disk=vda > "$work/answers"
typed no ''
stopped || { echo "the answers volume was used without the unattended entry" >&2; exit 1; }
expect "$work/out" 'Only the unattended menu'
expect "$work/out" 'Erase it and install halOS?'
if grep -q '^mount' "$work/log"; then echo "the answers volume was mounted" >&2; exit 1; fi
ok "an answers volume is ignored outside the unattended entry"

# Unattended (the VM test): answers from a labelled volume, never run as code, never offered as
# a disk. A disk with data needs confirm=<disk>.
export HALOS_UNATTENDED=1
cat > "$work/answers" <<'A'
disk=vda
hostname=halostest
luks_passphrase=halogentest
root_password=$(touch $FAKE/pwned)
admin_user=admin
admin_password=adminsecret
boot_password=Boot-pass2
allow_root_ssh=yes
unlock=both
ssh_key=ssh-ed25519 AAAAtest halostest
admin_ssh=yes
A
run < /dev/null
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
[ ! -e "$work/pwned" ] || { echo "an answer ran as a command" >&2; exit 1; }
expect "$work/log" 'mount -o ro,nosuid,nodev,noexec /dev/vdb'
expect "$ks" 'poweroff'
expect "$ks" ' --allow-ssh'
expect "$ks" "sshkey --username=admin 'ssh-ed25519 AAAAtest halostest'"
if [ "$(handoff)" != "both
ssh-ed25519 AAAAtest halostest" ]; then
  echo "the unattended unlock answers weren't kept" >&2; exit 1
fi
parse "{'luks': ['halogentest'], 'root': '\$(touch \$FAKE/pwned)', 'disk': ['vda'], 'sshkey': [('admin', 'ssh-ed25519 AAAAtest halostest')]}"
grep -q "^/usr/libexec/halos/save-recovery vda <<'HALOS_HASH'\$" "$ks" || { echo "the unattended boot menu password wasn't handed on" >&2; exit 1; }
if grep -q 'save-first-admin\|save-tpm' "$ks"; then echo "an install with an admin left the setup marker or a TPM key" >&2; exit 1; fi
# The boot menu password (phase 5): only its GRUB hash reaches the kickstart.
if grep -q Boot-pass2 "$ks" "$work/out"; then echo "the boot menu password is in the clear" >&2; exit 1; fi
hash="$(sed -n "/^\/usr\/libexec\/halos\/save-recovery vda <<'HALOS_HASH'\$/{n;p}" "$ks")"
python3 -I - "$hash" Boot-pass2 <<'PY' || { cat "$ks" >&2; echo "the boot menu password's hash doesn't match" >&2; exit 1; }
import hashlib, sys
_, _, alg, n, salt, h = sys.argv[1].split(".")
assert alg == "sha512" and n == "100000", sys.argv[1]
assert hashlib.pbkdf2_hmac("sha512", sys.argv[2].encode(), bytes.fromhex(salt), int(n), 64).hex().upper() == h
PY
# save-recovery, run by that %post: the hash and halOS's entry go into /boot/grub2, a grubenv
# block is made; someone else's custom.cfg is left alone.
mkdir -p "$work/bootfs/grub2"
printf '%s\n' "$hash" | HALOS_SAVE_BOOT="$work/bootfs" HALOS_RECOVERY_CFG="$repo/files/usr/share/halos/grub/custom.cfg" \
  "$repo/installer/guided/save-recovery" vda > "$work/rec.out"
expect "$work/rec.out" 'boot menu password and recovery entry saved'
[ "$(cat "$work/bootfs/grub2/user.cfg")" = "GRUB2_PASSWORD=$hash" ] || { echo "user.cfg is wrong" >&2; exit 1; }
[ "$(stat -c %a "$work/bootfs/grub2/user.cfg")" = 600 ] || { echo "user.cfg is readable by others" >&2; exit 1; }
cmp -s "$work/bootfs/grub2/custom.cfg" "$repo/files/usr/share/halos/grub/custom.cfg" || { echo "custom.cfg differs" >&2; exit 1; }
if [ "$(stat -c %s "$work/bootfs/grub2/grubenv")" != 1024 ] || ! head -1 "$work/bootfs/grub2/grubenv" | grep -qx '# GRUB Environment Block'; then echo "no grubenv block" >&2; exit 1; fi
rm "$work/bootfs/grub2/user.cfg"; echo 'menuentry mine {}' > "$work/bootfs/grub2/custom.cfg"
printf '%s\n' "$hash" | HALOS_SAVE_BOOT="$work/bootfs" "$repo/installer/guided/save-recovery" vda > "$work/rec.out"
expect "$work/rec.out" "someone else's"; [ ! -e "$work/bootfs/grub2/user.cfg" ] || { echo "a password without the entry" >&2; exit 1; }
echo 'not a hash' | HALOS_SAVE_BOOT="$work/bootfs" "$repo/installer/guided/save-recovery" vda > "$work/rec.out"
expect "$work/rec.out" 'no boot menu password hash'
# save-unlock, run by the unlock %post: the choice and the keys reach the helper, which finds the ESP.
f helper 'echo "esp=$HALOS_ESP choice=$HALOS_UNLOCK_CHOICE $1" > "$FAKE/saved"; cat >> "$FAKE/saved"'
printf 'ssh-ed25519 AAAAx me\n' | HALOS_SAVE_ESP="$work/esp" HALOS_KEYS_TOOL="$work/bin/helper" ANA_INSTALL_PATH="$work/none" \
  "$repo/installer/guided/save-unlock" both vda > "$work/rec.out"
if ! grep -qx "esp=$work/esp choice=both install-choice" "$work/saved" || ! grep -qx 'ssh-ed25519 AAAAx me' "$work/saved"; then cat "$work/saved" >&2; exit 1; fi
grep -q 'unlock choice saved' "$work/rec.out" || { cat "$work/rec.out" >&2; exit 1; }
grep -q "^/usr/libexec/halos/save-unlock both vda <<'HALOS_KEYS'\$" "$ks" || { cat "$ks" >&2; exit 1; }
for same in adminsecret halogentest; do
  sed -i "s/^boot_password=.*/boot_password=$same/" "$work/answers"
  run < /dev/null
  if ! stopped || ! grep -q 'equals another password or the disk passphrase' "$work/out"; then
    echo "a boot menu password equal to $same was taken" >&2; exit 1
  fi
done
sed -i 's/^boot_password=.*/boot_password=Boot-pass2/' "$work/answers"
echo xfs > "$work/fs.vda"
run < /dev/null
stopped || { echo "a disk with data was erased without confirm" >&2; exit 1; }
echo confirm=vda >> "$work/answers"
run < /dev/null
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
# Only an exact name: not two names, not the answers volume.
disks "$(disk vda $TB '' QEMU)" "$(disk vdc $TB '' QEMU)" "$(disk vdb 376832 '' QEMU)"
sed -i 's/^disk=vda/disk=vda vdc/' "$work/answers"
run < /dev/null
stopped || { echo "two disk names were accepted" >&2; exit 1; }
sed -i 's/^disk=vda vdc/disk=vdb/' "$work/answers"
run < /dev/null
[ "$rc" = 1 ] || { echo "the answers volume was accepted as the disk" >&2; exit 1; }
echo 'evil=1' >> "$work/answers"
run < /dev/null
stopped || { echo "an unknown answer was accepted" >&2; exit 1; }
if grep -q 'systemctl poweroff' "$work/log"; then echo "unattended stop powered off" >&2; exit 1; fi
# Unlock answers: SSH needs a key, and unlocking needs encryption.
sed -i 's/^ssh_key=.*/ssh_key=nonsense/' "$work/answers"; run < /dev/null
stopped || { echo "a bad ssh_key was taken" >&2; exit 1; }
sed -i 's/^ssh_key=.*/ssh_key=ssh-ed25519 AAAAtest halostest/; s/^luks_passphrase=.*/luks_passphrase=/' "$work/answers"; run < /dev/null
stopped || { echo "unlock without encryption was taken" >&2; exit 1; }
ok "unattended answers are read as data, and a disk with data needs confirm"

# Unattended without an admin: the one-question install (no account, the TPM holds the key).
printf 'disk=vda\nconfirm=vda\nfinish=reboot\n' > "$work/answers"
run < /dev/null
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$ks" 'reboot'; expect "$ks" '/usr/libexec/halos/save-first-admin'
grep -q "^/usr/libexec/halos/save-tpm vda <<'HALOS_KEY'\$" "$ks" || { cat "$ks" >&2; exit 1; }
if grep -q '^user ' "$ks"; then echo "an account was made" >&2; exit 1; fi
printf 'disk=vda\nconfirm=vda\nencrypt=no\n' > "$work/answers"
run < /dev/null
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
if grep -q 'save-tpm' "$ks"; then echo "encrypt=no encrypted" >&2; exit 1; fi
printf 'disk=vda\nconfirm=vda\nencrypt=maybe\n' > "$work/answers"
run < /dev/null
stopped || { echo "a bad encrypt answer was taken" >&2; exit 1; }
echo 1 > "$work/tpm/tpm_version_major"
printf 'disk=vda\nconfirm=vda\nencrypt=yes\n' > "$work/answers"
run < /dev/null
stopped || { echo "encrypt=yes without a TPM or a passphrase was taken" >&2; exit 1; }
printf 'disk=vda\nconfirm=vda\nencrypt=yes\nluks_passphrase=a good passphrase\n' > "$work/answers"
run < /dev/null
{ [ "$rc" = 0 ] && grep -q -- "--passphrase='a good passphrase'" "$ks" && ! grep -q save-tpm "$ks"; } || { cat "$work/out" "$ks" >&2; echo "encrypt=yes without a TPM" >&2; exit 1; }
echo 2 > "$work/tpm/tpm_version_major"
ok "unattended answers with no admin install as the one question does (encrypt=no for a plain disk)"
