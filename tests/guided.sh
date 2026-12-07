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

# One empty internal disk: one yes/no, then the questions. The USB stick (the installer) and a
# small disk are never offered. The passphrase has a quote and spaces, which must survive.
disks "$(disk nvme0n1 $TB nvme 'WD_BLACK SN850X')" "$(disk sdb $STICK usb 'Cruzer')" "$(disk sda $SMALL sata 'Old SSD')"
typed yes '' yes "it's a secret" "it's a secret" no nab hunter2hunter2 hunter2hunter2 Boot-pass1 Boot-pass1 4 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; echo "guided install failed" >&2; exit 1; }
expect "$work/out" '2TB  WD_BLACK SN850X  (empty)'
if grep -q sdb "$work/out"; then echo "the USB stick was offered" >&2; exit 1; fi
expect "$work/out" '(Too small, not used:)'
expect "$ks" 'network --hostname=halos'
expect "$ks" 'ignoredisk --only-use=nvme0n1'
expect "$ks" 'clearpart --all --initlabel --disklabel=gpt --drives=nvme0n1'
expect "$ks" 'rootpw --lock'
expect "$ks" 'volgroup halos pv.halos'
expect "$ks" 'part /boot/efi --fstype=efi --ondisk=nvme0n1 --size=1024'
expect "$ks" 'part /boot     --fstype=xfs --ondisk=nvme0n1 --size=2048'
if grep -q reqpart "$ks"; then echo "the boot partitions are left to Anaconda" >&2; exit 1; fi
expect "$ks" 'reboot'
expect "$ks" '--size=4096 --fsoptions=nodev,nosuid,noexec'
[ "$(stat -c %a "$ks")" = 600 ] || { echo "the kickstart lines are readable by others" >&2; exit 1; }
if grep -q "secret\|hunter2" "$work/out"; then echo "a password was shown" >&2; exit 1; fi
# Only hashes of the passwords: Anaconda copies these lines to the installed system.
if grep -q hunter2 "$ks"; then echo "the admin password is in the kickstart unhashed" >&2; exit 1; fi
parse "{'luks': [\"it's a secret\"], 'root': None, 'admin': [('nab', 'hunter2hunter2', ['wheel'])], 'disk': ['nvme0n1'],
  'vg': ['halos'], 'lvs': [('audit', '/var/log/audit', False), ('configs', '/var/srv/configs', False),
  ('home', '/home', False), ('log', '/var/log', False), ('logs', '/var/srv/logs', False), ('models', '/var/srv/models', True),
  ('root', '/', False), ('var', '/var', False)]}"
[ "$(handoff)" = none ] || { handoff >&2; echo "unlock: neither was not handed on" >&2; exit 1; }
ok "one empty disk: a yes, the questions, fixed halos-* volumes, and the passphrase survives quoting"
# The boot menu password (phase 5): only its GRUB hash reaches the kickstart, in a %post of its
# own; one with a space is asked again (GRUB reads the keyboard as US English, no spaces).
if grep -q Boot-pass1 "$ks" "$work/out"; then echo "the boot menu password is in the clear" >&2; exit 1; fi
hash="$(sed -n "/^\/usr\/libexec\/halos\/save-recovery nvme0n1 <<'HALOS_HASH'\$/{n;p}" "$ks")"
python3 -I - "$hash" Boot-pass1 <<'PY' || { cat "$ks" >&2; echo "the boot menu password's hash doesn't match" >&2; exit 1; }
import hashlib, sys
_, _, alg, n, salt, h = sys.argv[1].split(".")
assert alg == "sha512" and n == "100000", sys.argv[1]
assert hashlib.pbkdf2_hmac("sha512", sys.argv[2].encode(), bytes.fromhex(salt), int(n), 64).hex().upper() == h
PY
typed yes '' no no nab hunter2hunter2 hunter2hunter2 'has space1' 'has space1' hunter2hunter2 hunter2hunter2 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" 'Use 8 to 64 letters, digits and US keyboard symbols, no spaces.'
expect "$work/out" "Use a password of its own: not the admin's"

expect "$work/out" 'Recovery:     boot menu entry'
# save-recovery, run by that %post: the hash and halOS's entry go into /boot/grub2, a grubenv
# block is made; someone else's custom.cfg is left alone.
mkdir -p "$work/bootfs/grub2"
printf '%s\n' "$hash" | HALOS_SAVE_BOOT="$work/bootfs" HALOS_RECOVERY_CFG="$repo/files/usr/share/halos/grub/custom.cfg" \
  "$repo/installer/guided/save-recovery" nvme0n1 > "$work/out"
expect "$work/out" 'boot menu password and recovery entry saved'
[ "$(cat "$work/bootfs/grub2/user.cfg")" = "GRUB2_PASSWORD=$hash" ] || { echo "user.cfg is wrong" >&2; exit 1; }
[ "$(stat -c %a "$work/bootfs/grub2/user.cfg")" = 600 ] || { echo "user.cfg is readable by others" >&2; exit 1; }
cmp -s "$work/bootfs/grub2/custom.cfg" "$repo/files/usr/share/halos/grub/custom.cfg" || { echo "custom.cfg differs" >&2; exit 1; }
if [ "$(stat -c %s "$work/bootfs/grub2/grubenv")" != 1024 ] || ! head -1 "$work/bootfs/grub2/grubenv" | grep -qx '# GRUB Environment Block'; then echo "no grubenv block" >&2; exit 1; fi
rm "$work/bootfs/grub2/user.cfg"; echo 'menuentry mine {}' > "$work/bootfs/grub2/custom.cfg"
printf '%s\n' "$hash" | HALOS_SAVE_BOOT="$work/bootfs" "$repo/installer/guided/save-recovery" nvme0n1 > "$work/out"
expect "$work/out" "someone else's"; [ ! -e "$work/bootfs/grub2/user.cfg" ] || { echo "a password without the entry" >&2; exit 1; }
echo 'not a hash' | HALOS_SAVE_BOOT="$work/bootfs" "$repo/installer/guided/save-recovery" nvme0n1 > "$work/out"
expect "$work/out" 'no boot menu password hash'
ok "the boot menu password is asked, hashed for GRUB and saved by save-recovery with halOS's entry"
# No encryption: nothing to unlock, so no choice is handed on.
typed yes '' no no nab hunter2hunter2 hunter2hunter2 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
if grep -q save-unlock "$ks"; then echo "an unencrypted install handed on an unlock choice" >&2; exit 1; fi

# How an encrypted disk unlocks (#13). TPM only: no keys. "back" from the keys returns to the choice.
crypt=(yes '' yes secretpass secretpass no nab hunter2hunter2 hunter2hunter2 Boot-pass1 Boot-pass1)
typed "${crypt[@]}" 7 1 5 2 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
[ "$(handoff)" = tpm ] || { cat "$work/out" >&2; echo "TPM only was not handed on" >&2; exit 1; }
expect "$work/out" '1) TPM and SSH (recommended)'; expect "$work/out" 'Unlock:       TPM'
if grep -q sshkey "$ks"; then echo "an admin key without SSH" >&2; exit 1; fi
# SSH only, a pasted key: a bad one asks again; the key also logs the admin in.
typed "${crypt[@]}" 3 4 'not a key' 4 'ssh-ed25519 AAAApasted me@pc' '' maybe y yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" "That isn't a public key this can use"
[ "$(handoff)" = "ssh
ssh-ed25519 AAAApasted me@pc" ] || { handoff >&2; echo "the pasted key wasn't handed on" >&2; exit 1; }
expect "$ks" "sshkey --username=nab 'ssh-ed25519 AAAApasted me@pc'"
expect "$work/out" '  KEY ssh-ed25519 AAAApasted me@pc'; expect "$work/out" 'Please answer yes or no.'
# Enter at the admin question is no: the keys only unlock.
typed "${crypt[@]}" 3 4 'ssh-ed25519 AAAApasted me@pc' '' '' yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
if grep -q sshkey "$ks"; then echo "Enter gave the admin the keys" >&2; exit 1; fi
# TPM and SSH (the default), keys from Codeberg: no network, then a user with none, then alice; not for the admin.
FAKE_OFFLINE=1 typed "${crypt[@]}" '' 3 alice 5 4
stopped || exit 1; expect "$work/out" 'There is no network'
typed "${crypt[@]}" '' 3 bob 3 alice y n yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" 'bob has no public keys on codeberg'; expect "$work/out" 'Keys of codeberg user alice:'
[ "$(handoff)" = "both
ssh-ed25519 AAAAalice alice@laptop" ] || { handoff >&2; exit 1; }
if grep -q sshkey "$ks"; then echo "the admin got keys after a no" >&2; exit 1; fi
expect "$work/out" "Unlock:       TPM, and SSH when it can't"
parse "{'luks': ['secretpass'], 'admin': [('nab', 'hunter2hunter2', ['wheel'])]}"
# save-unlock, run by that %post: the choice and the keys reach the helper, which finds the ESP.
f helper 'echo "esp=$HALOS_ESP choice=$HALOS_UNLOCK_CHOICE $1" > "$FAKE/saved"; cat >> "$FAKE/saved"'
printf 'ssh-ed25519 AAAAx me\n' | HALOS_SAVE_ESP="$work/esp" HALOS_KEYS_TOOL="$work/bin/helper" ANA_INSTALL_PATH="$work/none" \
  "$repo/installer/guided/save-unlock" both vda > "$work/out"
if ! grep -qx "esp=$work/esp choice=both install-choice" "$work/saved" || ! grep -qx 'ssh-ed25519 AAAAx me' "$work/saved"; then cat "$work/saved" >&2; exit 1; fi
grep -q 'unlock choice saved' "$work/out" || { cat "$work/out" >&2; exit 1; }
# The disk it installs to is named in the handed-on line, so save-unlock can find its ESP.
grep -q "^/usr/libexec/halos/save-unlock both nvme0n1 <<'HALOS_KEYS'\$" "$ks" || { cat "$ks" >&2; exit 1; }
ok "an encrypted disk asks how it unlocks: TPM only, SSH with a pasted or fetched key, back, and the admin's keys; save-unlock hands them on"

# Bad answers are asked again; root is enabled; no encryption.
typed yes 'Bad_Name' freyja maybe no yes short --allow-ssh --allow-ssh root halogen sssd nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" 'Please answer yes or no.'
expect "$work/out" 'It needs at least 8 characters.'
expect "$work/out" 'not a system name such as root or halogen'
expect "$ks" 'network --hostname=freyja'
if grep -q 'encrypted' "$ks"; then echo "encrypted without being asked to" >&2; exit 1; fi
# A password that looks like an option is still the password (rootpw ... -- '<password>').
parse "{'luks': [], 'root': '--allow-ssh', 'allow_ssh': False, 'admin': [('nab', 'pw12345678', ['wheel'])]}"
ok "bad answers and existing account names are asked again; root on, encryption off"

# A disk that holds data, or two disks: the disk's name must be typed. A wrong name asks again.
echo crypto_LUKS > "$work/fs.nvme0n1"; echo part > "$work/parts.nvme0n1"
disks "$(disk nvme0n1 $TB nvme 'WD_BLACK SN850X')" "$(disk sdb $STICK usb 'Cruzer')"
typed yes
stopped || { echo "a disk with data was taken on a yes" >&2; exit 1; }
expect "$work/out" '(has data: crypto_LUKS)'
typed nvme1n1 nvme0n1 '' no no nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$work/out" "'nvme1n1' isn't one of the disks above"
rm -f "$work/fs.nvme0n1" "$work/parts.nvme0n1"
disks "$(disk nvme0n1 $TB nvme A)" "$(disk nvme1n1 $TB nvme B)"
typed nvme1n1 '' no no nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; exit 1; }
expect "$ks" 'ignoredisk --only-use=nvme1n1'
# An earlier install's halos volume group on the other disk stops it; on the chosen disk it doesn't.
echo '  /dev/nvme1n1p3 halos' > "$work/pvs"
typed nvme0n1 '' no no nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 yes ''
stopped || { echo "a second halos volume group was allowed" >&2; exit 1; }
expect "$work/out" 'Disk nvme1n1 already has a halOS volume group'
typed nvme1n1 '' no no nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 yes
[ "$rc" = 0 ] || { cat "$work/out" >&2; echo "reinstalling over halos was refused" >&2; exit 1; }
rm "$work/pvs"
ok "a disk with data, or a choice of two, needs its name typed; one halos volume group only"

# Stopping: at the final question, with an empty name, or when no disk is big enough. Nothing is
# written, and the machine powers off.
disks "$(disk nvme0n1 $TB nvme A)"
typed yes '' no no nab pw12345678 pw12345678 Boot-pass1 Boot-pass1 no ''
stopped || { echo "the last no did not stop" >&2; exit 1; }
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
