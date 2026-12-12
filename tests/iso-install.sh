#!/bin/bash
# Install the ISO to a blank disk unattended, boot it with Secure Boot on, and report on it.
# Usage: tests/iso-install.sh path/to.iso os-image-reference output-dir variant
# It takes the guided installer's unattended boot entry, with its answers on a volume labelled
# HALOS_ANSWERS instead of typed. The NPU edition installs on LUKS to a 512 GB disk, no-NPU without
# LUKS to a 2 TB one, so both encrypted and plain installs and both ends of the sizing are tested.
# The VM has an emulated TPM: the one-question install gives the disk to it (save-tpm), so the
# first boot must unlock with no passphrase and open first-boot setup on the display. Later the
# disk is bound again with halogen-enroll-tpm, then rebooted to prove the TPM unlocks it; before that, the stale binding's boot
# asks for the passphrase, which this test answers over SSH (unlock over SSH, #13). Then it binds
# the disk to the TPM and a tang server (#44), proves the next boot unlocks with the server there
# and no passphrase typed, and that the one after asks for the passphrase with the server gone; that
# last boot is also a recovery boot (phase 5: a root shell on tty1, lockdown on and off).
set -euo pipefail
iso="$1"; target="$2"; out="$3"; variant="$4"; mkdir -p "$out/answers"
here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=tests/ovmf.sh
. "$(dirname "$0")/ovmf.sh"
ovmf_setup "$out/vars.fd"
# Sizes as sold: 512 GB and 2 TB, in bytes.
if [ "$variant" = npu ]; then disk_bytes=512110190592; else disk_bytes=2000398934016; fi
qemu-img create -f qcow2 "$out/disk.qcow2" "$disk_bytes" >/dev/null

# The one-question install, as a person gets it: disk, encryption (NPU run only), nothing else.
# First-boot setup on the display (vm-login.py) then makes the admin, the disk's recovery
# passphrase and the boot menu password, and sets the host name and time zone. Test-only secrets,
# each different, so a leak can be told apart.
luks=""
[ "$variant" != npu ] || luks=halogentest
# Unlock over SSH (#13): turned on after setup with this key (halos ssh-unlock on --key).
if [ -n "$luks" ]; then ssh-keygen -q -t ed25519 -N '' -C halostest -f "$out/unlock-key"; fi
cat > "$out/answers/answers" <<S
disk=vda
finish=poweroff
encrypt=$([ -n "$luks" ] && echo yes || echo no)
S
genisoimage -quiet -V HALOS_ANSWERS -o "$out/answers.iso" "$out/answers/answers"
# The tang server for the LUKS install (#44): Debian's tangd, run by QEMU for each connection the
# VM makes to 10.0.2.100:80 (guestfwd), with keys made here. Its signing key's thumbprint is what
# halos is given, as a person would read it with tang-show-keys.
tang_nic=""
if [ -n "$luks" ]; then
  # Debian and Ubuntu put the programs in tang-common (tang itself holds the systemd units).
  tangd="$(dpkg -L tang tang-common 2> /dev/null | grep -m1 '/tangd$' || true)"
  keygen="$(dpkg -L tang tang-common 2> /dev/null | grep -m1 '/tangd-keygen$' || true)"
  [ -x "$tangd" ] || tangd=/usr/libexec/tangd
  [ -x "$keygen" ] || keygen=/usr/libexec/tangd-keygen
  if [ ! -x "$tangd" ] || [ ! -x "$keygen" ]; then echo "the tang package (tangd, tangd-keygen) isn't installed" >&2; dpkg -L tang tang-common >&2 || true; exit 1; fi
  mkdir -p "$out/tang"; "$keygen" "$out/tang"
  for k in "$out/tang"/*.jwk; do
    [ "$(jose fmt -j "$k" -g alg -u-)" = ES512 ] && HALOS_TEST_TANG_THP="$(jose jwk thp -i "$k" -a S256)"
  done
  [ -n "${HALOS_TEST_TANG_THP:-}" ] || { echo "no signing key in the test tang server's keys" >&2; exit 1; }
  export HALOS_TEST_TANG_THP
  # QEMU's cmd: forward gives tangd the guest's socket as stdin, stdout and stderr, and tangd logs
  # each request to stderr before its reply, which would turn every answer into garbage: a small
  # wrapper sends the log to a file instead (printed when a tang step fails).
  printf '#!/bin/sh\nexec %q %q 2>> %q\n' "$tangd" "$out/tang" "$out/tang.log" > "$out/tangd-run"
  chmod +x "$out/tangd-run"
  tang_nic="user,restrict=on,guestfwd=tcp:10.0.2.100:80-cmd:$out/tangd-run"
fi
# The test's long command lines, as scripts on a read-only disk for every boot from the installed
# disk: vm-login.py types only "bash <script>" instead of each line key by key.
python3 "$here/vm-login.py" --scripts "$out/probe"
[ -z "$luks" ] || cp "$out/unlock-key.pub" "$out/probe/unlock-key.pub"
# SearXNG's pinned image for the web search check: the first boot has no network, so the VM copies
# it from this disk into halogen's storage (as `web-search bundled` would download it). Its image
# index is kept, so the image is found by the same digest; only the amd64 image's files are kept.
searxng="$(sed -n 's/^SEARXNG_IMAGE=//p' "$here/../versions.env")"
# --src-no-creds: the image is public, and the workflow's `sudo -E` root podman calls keep this
# runner's XDG_RUNTIME_DIR, so they can leave a root-only /run/user/<uid>/containers folder;
# skopeo, run as the runner, then stops on reading the auth.json in it (permission denied).
skopeo copy -q --all --preserve-digests --src-no-creds "docker://$searxng" "dir:$out/probe/searxng"
python3 -I - "$out/probe/searxng" <<'PY'
import json, os, sys
d = sys.argv[1]
idx = json.load(open(os.path.join(d, "manifest.json")))
keep = {"manifest.json", "version"}
for m in idx["manifests"]:
    p = m.get("platform", {})
    if p.get("os") == "linux" and p.get("architecture") == "amd64" and not p.get("variant"):
        h = m["digest"].split(":", 1)[1]
        keep.add(h + ".manifest.json")
        im = json.load(open(os.path.join(d, h + ".manifest.json")))
        keep.add(im["config"]["digest"].split(":", 1)[1])
        keep.update(l["digest"].split(":", 1)[1] for l in im["layers"])
        break
else:
    sys.exit("no linux/amd64 image in SearXNG's index")
for f in os.listdir(d):
    if f not in keep:
        os.remove(os.path.join(d, f))
PY
du -sh "$out/probe/searxng"
genisoimage -quiet -r -V HALOS_PROBE -o "$out/probe.iso" "$out/probe"
probe=(-drive "file=$out/probe.iso,format=raw,if=virtio,readonly=on")

vm() {
  # A fresh swtpm per run; its state in $out/tpm lasts across the install and every boot.
  mkdir -p "$out/tpm"
  swtpm socket --tpm2 --daemon --terminate --tpmstate "dir=$out/tpm" \
    --ctrl "type=unixio,path=$out/tpm/sock"
  qemu-system-x86_64 -enable-kvm -cpu host -m 8G -smp 4 -machine q35,smm=on \
    -global driver=cfi.pflash01,property=secure,value=on \
    -drive "if=pflash,format=$fw,unit=0,readonly=on,file=$code" \
    -drive "if=pflash,format=$fw,unit=1,file=$out/vars.fd" \
    -drive "file=$out/disk.qcow2,if=virtio" \
    -chardev "socket,id=chrtpm,path=$out/tpm/sock" -tpmdev emulator,id=tpm0,chardev=chrtpm \
    -device tpm-tis,tpmdev=tpm0 \
    -vga virtio -display none -monitor "unix:$out/monitor.sock,server,nowait" "$@"
}

echo "=== installing ==="
timeout 1500 bash -c "$(declare -f vm); code=$code fw=$fw out=$out; vm -cdrom '$iso' -boot d \
  -drive file=$out/answers.iso,format=raw,if=virtio,readonly=on -serial file:$out/install.log" &
install=$!
# Answers are used only from the unattended menu entry, which the test picks like a person would.
python3 "$here/grub-pick.py" "$out/monitor.sock" "$out/install.log" || { kill "$install"; exit 1; }
wait "$install" || { echo "the install did not finish (see install.log)" >&2; exit 1; }
echo "install finished"

# vm-login.py reads the unlock state on the first boot.
[ -z "$luks" ] || export HALOS_TEST_SSH_UNLOCK=1

# The recovery boot's report (phase 5): the plain-disk run's second boot, the NPU run's fifth.
recovery_checks() {
  cat "$out/recovery.txt"
  rec_has() { grep -qE "$1" "$out/recovery.txt" || { echo "recovery boot: expected '$1'" >&2; exit 1; }; }
  rec_has ' halos\.recovery systemd\.setenv=SYSTEMD_SULOGIN_FORCE=1'
  rec_has '^RECBOOT active inactive 0$'
  rec_has '^Recovery boot: this is a recovery boot$'
  rec_has '^RECLOGIN 0 900$' # the shell has an audit login id (root), and it ends when idle
  rec_has '^ASLOGIN 0 [1-9][0-9]* [1-9][0-9]*$' # halosd's audit record, and the action's halos run with that login id
  rec_has '^PASS recovery-switch: not set'; rec_has '^PASS debug-shell: off'
  rec_has '^LOCKON-RC=0$'; rec_has '^LOCKDOWN inactive inactive inactive inactive on$'
  rec_has '^PASS recovery: '; rec_has '^PASS lockdown: on'; rec_has '^INFO kiosk: a recovery boot'
  rec_has '^LOCKOFF-RC=0$'; rec_has '^UNLOCK active noflag$'
}

echo "=== first boot from disk ==="
# No network: the fetch must not start a 125 GB download in CI.
vm "${probe[@]}" -nic none -serial "file:$out/firstboot.log" &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
python3 "$here/vm-login.py" "$out/monitor.sock" "$out/firstboot.log" "$out" "$([ -n "$luks" ] && echo setup-luks || echo setup)"
# First-boot setup on the display: the admin, the boot menu password, host name and time zone
# took effect (also through halos hostname/timezone afterwards), with no SELinux refusal.
cat "$out/setup-check.txt"
setup_has() { grep -qxE "$1" "$out/setup-check.txt" || { echo "first-boot setup: expected '$1'" >&2; exit 1; }; }
setup_has 'SETUPHOST halostest halostest halostest'
setup_has 'SETUPZONE Europe/Berlin .*zoneinfo/Europe/Berlin'
setup_has 'SETUPMARK 1 .*wheel.*'
setup_has 'CLIZONE-RC=0 America/New_York'
setup_has 'CLIHOST-RC=0 halostest-cli'
setup_has 'CLIBACK-RC=0 halostest halostest'
setup_has 'SETUPAVC 0'
setup_has 'SETUPKS 0 [1-9][0-9]* *'
grep -q '^SETUPKSKEY 0$' "$out/setup-check.txt" || echo "note: Anaconda kept save-tpm's disk key (wiped from the disk after install) in its saved kickstart or logs"
# The disk only the TPM unlocked now has the recovery passphrase, and the TPM's one key is bound to PCR 7.
[ -z "$luks" ] || setup_has 'SETUPDISK set 0 \[\[7\]\]'
grep -q '^SETUPNOTE 0 0$' "$out/setup-check.txt" || echo "note: halos wrote the host name or time zone itself (the daemon refused; see above)"
cat "$out/report.txt"
grep -q 'amdgpu.gttsize=126976' "$out/report.txt"
if [ "$variant" = npu ]; then grep -q 'iommu=pt' "$out/report.txt"; else grep -q 'amd_iommu=off' "$out/report.txt"; fi
grep -qi 'secure boot.*enabled\|Secure Boot: enabled' "$out/report.txt"
grep -q 'Linger=yes' "$out/report.txt"
# bootc mounts the root volume at /sysroot; / itself is the read-only image.
for m in /sysroot /var /var/log /var/log/audit /var/home /var/srv/configs /var/srv/logs /var/srv/models; do
  grep -qE "^$m " "$out/report.txt" || { echo "no separate volume for $m" >&2; exit 1; }
done
# The guided install's fixed names (#42), whatever the hostname.
for v in /sysroot:root /var:var /var/log:log /var/log/audit:audit /var/home:home \
         /var/srv/configs:configs /var/srv/logs:logs /var/srv/models:models; do
  grep -qx "${v%%:*} /dev/mapper/halos-${v#*:}" "$out/report.txt" || { echo "${v%%:*} is not on halos-${v#*:}" >&2; exit 1; }
done
# The models volume takes the rest: about 304 GiB of a 512 GB disk, about 1,690 GiB of a 2 TB one.
models_gib="$(awk '$1 == "models" { printf "%d", $2 }' "$out/report.txt")"
# The prompt cache mount is noexec,nosuid,nodev on both editions; the NPU edition's four model
# mounts are too.
if [ "$variant" = npu ]; then nmnt=5; else nmnt=1; fi
grep -qx "NPUMNT $nmnt" "$out/report.txt" || { echo "expected $nmnt mounts with noexec,nosuid,nodev in Halogen's unit" >&2; grep '^NPUMNT' "$out/report.txt" >&2; exit 1; }
if [ "$variant" = npu ]; then want=290; else want=1650; fi
[ "${models_gib:-0}" -ge "$want" ] || { echo "the models volume is ${models_gib:-missing} GiB, expected $want or more" >&2; exit 1; }
grep -qF "$target" "$out/report.txt" || { echo "the installed system doesn't follow $target" >&2; exit 1; }
grep -qx halostest "$out/report.txt" || { echo "the hostname was not set" >&2; exit 1; }
# Logs (#107): auditd with halOS's watches (Fedora's default turns them off), a change in /etc/halos
# and a run of halos found by their keys, the rule that leaves Halogen out, and the journal's cap.
for l in 'AUDIT active [3-9][0-9] 1 1' 'AUDITHIT [1-9][0-9]* [1-9][0-9]*' 'STENV 0' 'HLOGIN 970' 'AUDITRAN 2' 'AUDITEX 0 [1-9][0-9]* [1-9][0-9]*' 'AUDITLOCK [1-9][0-9]* 1' 'SSHDENY 1' 'HNET 1 0 true-false-false-0-(<nil>)?' 'JOURNALCAP 1' 'F2B active 1' 'F2BDOM [1-9][0-9]*' 'F2BBAN 1 2' 'F2BRELOAD 1' 'F2BUN 0' 'F2BV6 1 1' 'F2BSSH 1 1' 'F2BUN2 0 0' 'FWSTRICT [1-9][0-9]* active' 'F2BSEC 1 1' 'HDRCAP 431 1' 'F2BRE 1' 'IRQB active [0-9]+ [0-9]+ 0'; do
  grep -qxE "$l" "$out/report.txt" || { echo "logs: expected '$l'" >&2; grep -E '^(AUDIT|JOURNAL|HLOGIN|HCONF|STENV|SSHDENY|HNET|NPUMNT|F2B|FWSTRICT|HDRCAP|IRQB|-a never)' "$out/report.txt" >&2; exit 1; }
done
# Request records (#107): on mounts /srv/logs/halogen and sends counts only; off removes the mount.
# (The generated unit names the mount twice: podman's -v and Quadlet's copy of the drop-in.)
# Hardening: nodev, nosuid and noexec on the logs volume; Halogen's container read-only.
for l in 'RECCONF 2 [1-9][0-9]*' 'RECST 0 1' 'RECOFF 0' 'RECDIR halogen 700' 'RECMNT 3 [1-9][0-9]*' 'PCDIR halogen 700' 'PCACHE 2 [1-9][0-9]*' 'PCOFF [1-9][0-9]* 0 1' 'PCON [1-9][0-9]* 1 0'; do
  grep -qxE "$l" "$out/report.txt" || { echo "request records or prompt cache: expected '$l'" >&2; grep -E '^REC|^PC|records' "$out/report.txt" >&2; exit 1; }
done
# Web search: SearXNG on this machine, joined to Halogen's unit and settings, answering JSON and
# through the front door; off takes it all away again.
for l in 'WSIMG 0 0' 'WSON 1 1 [1-9][0-9]*' 'WSJSON 1 [1-9]' 'WSOFF 0 0 inactive'; do
  grep -qxE "$l" "$out/report.txt" || { echo "web search: expected '$l'" >&2; grep -E '^WS|web-search|SearXNG|network-config' "$out/report.txt" >&2; exit 1; }
done
# The recovery boot (phase 5): first-boot setup saved the boot menu password (as GRUB's hash, 0600)
# and halOS's entry; the boot entries carry $halos_recovery, and this boot reached the login with
# no password asked (the entries stay unrestricted) and nothing of it on the kernel line.
# A plain disk may have no boot menu password (setup offers it on encrypted disks only).
if [ -n "$luks" ]; then recov='RECOV 1 1 [1-9][0-9]* 0 600'; else recov='RECOV .*'; fi
grep -qxE "$recov" "$out/report.txt" || { echo "recovery boot: expected 'RECOV 1 1 <entries> 0 600'" >&2; grep '^RECOV' "$out/report.txt" >&2; exit 1; }
grep -qE '^uid=[0-9]+\(admin\).*\(wheel\)' "$out/report.txt" || { echo "the admin user is missing or not in wheel" >&2; exit 1; }
# No password or passphrase in a file or the journal on the installed system.
if grep -q '^PWLEAK ' "$out/report.txt"; then grep '^PWLEAK ' "$out/report.txt" >&2; echo "a password was written to disk" >&2; exit 1; fi
grep -qx 'PWJOURNAL 0' "$out/report.txt" || { echo "a password is in the journal" >&2; exit 1; }
# The guided install's fixed boot sizes: /boot 2 GiB and the EFI partition 1 GiB, as filesystems
# (a little less than the partitions). How full /boot is shows the real kernel and initramfs size.
read -r _ bsize bused esize < <(grep -m1 '^BOOTSZ ' "$out/report.txt") || true
echo "/boot: $(( ${bused:-0} / 1048576 )) MiB used of $(( ${bsize:-0} / 1048576 )) MiB; EFI partition $(( ${esize:-0} / 1048576 )) MiB"
{ [ "${bsize:-0}" -gt 1800000000 ] && [ "${bsize:-0}" -lt 2200000000 ] && [ "${esize:-0}" -gt 900000000 ] && [ "${esize:-0}" -lt 1100000000 ]; } \
  || { echo "the boot partitions aren't the guided install's sizes:" >&2; grep '^BOOTSZ' "$out/report.txt" >&2; exit 1; }
# fwupd finds the EFI partition through udisks2 (#106), which starts only when asked; both editions.
grep -qE '^ESPRC 0 [1-9][0-9]* disabled' "$out/report.txt" \
  || { echo "fwupd did not find the EFI partition at /boot/efi, or udisks2 is enabled:" >&2; grep '^ESPRC' "$out/report.txt" >&2; exit 1; }
# Only root may use udisks2: the admin gets polkit's flat no (NotAuthorized:, not NotAuthorizedCanObtain,
# the default's "needs a password"), and halogen's call is refused by the bus while the same call
# from the admin gets an answer, so the refusal is halogen's own.
grep -qE '^UDLOOP [1-9]' "$out/report.txt" || { echo "the admin wasn't refused udisks2 by halOS's rule:" >&2; grep '^UDLOOP' "$out/report.txt" >&2; exit 1; }
# busctl says "Access denied"; dbus-broker's own log names the policy, so it was this refusal.
if ! grep -qE '^UDBUS [1-9]' "$out/report.txt" || ! grep -q '^UDBUSLOG .*security policy denied' "$out/report.txt"; then
  echo "the halogen user could call udisks2:" >&2; grep '^UDBUS' "$out/report.txt" >&2; exit 1
fi
grep -qE '^UDBUSADMIN [1-9]' "$out/report.txt" || { echo "the control call to udisks2 got no answer, so the halogen check proves nothing:" >&2; grep '^UDBUS' "$out/report.txt" >&2; exit 1; }
# The serial login prompt has the port check and still starts where the port answers (ttyS0).
grep -qx 'SERIALGETTY active 1' "$out/report.txt" \
  || { grep SERIALGETTY "$out/report.txt" >&2; echo "the serial getty check is wrong" >&2; exit 1; }
# The console owns the display's tty1 (halos-kiosk.service), with getty@tty1 masked.
grep -qx 'KIOSK active masked 1' "$out/report.txt" \
  || { grep KIOSK "$out/report.txt" >&2; echo "the console isn't on the display's tty1" >&2; exit 1; }
if [ -n "$luks" ]; then grep -q 'crypto_LUKS' "$out/report.txt"; fi
grep -q 'halogen-fetch:' "$out/report.txt"
# halos version reads bootc's status and the image's release file on a real install.
grep -qE "^halOS [0-9]+\.[0-9]+\.[0-9]+.*, $variant edition" "$out/report.txt" || { echo "halos version failed" >&2; exit 1; }
grep -qE '^Image: +[a-z]' "$out/report.txt" || { echo "halos version did not read bootc status" >&2; exit 1; }
# Root never logs in over SSH (files/etc/ssh/sshd_config.d/00-halos.conf), as sshd itself reports,
# also with the file Anaconda's "Allow root SSH login" writes (the report plants it for the check).
grep -qix 'permitrootlogin no' "$out/report.txt" || { echo "sshd allows root logins" >&2; exit 1; }
# Security audit P1: root's prepare must not chown or chmod a root folder through a planted link.
grep -qE '^drwxr-xr-x\.? +[0-9]+ root +root .*/var/tmp/victim' "$out/report.txt" \
  || { echo "halogen-prepare changed a root-owned folder through a link" >&2; grep victim "$out/report.txt" >&2; exit 1; }
# No-cost hardening (security audit R5, R7) is active on the installed system.
for want in 'kernel.dmesg_restrict = 1' 'kernel.kptr_restrict = 1' 'kernel.yama.ptrace_scope = 1'; do
  grep -qx "$want" "$out/report.txt" || { echo "sysctl not applied: $want" >&2; exit 1; }
done
grep -qix 'x11forwarding no' "$out/report.txt" || { echo "sshd still allows X11 forwarding" >&2; exit 1; }
echo "installed system verified"

# halos selftest, as people run it on hardware. Only what a VM can pass is required.
cat "$out/selftest.txt"
selftest_has() { grep -qE "^$1" "$out/selftest.txt" || { echo "selftest: expected '$1'" >&2; exit 1; }; }
selftest_has 'Summary: '
# kernel-next's run (build.yml's install test): the installed system runs the test kernel.
if [ -n "${HALOS_EXPECT_KERNEL:-}" ]; then
  grep -qxF "Kernel: $HALOS_EXPECT_KERNEL" "$out/selftest.txt" || { echo "the installed system doesn't run the test kernel $HALOS_EXPECT_KERNEL" >&2; exit 1; }
  grep -q '^Kernel track: kernel-next' "$out/selftest.txt" || { echo "the selftest doesn't say this is the test kernel" >&2; exit 1; }
fi
selftest_has 'PASS secure-boot:'
selftest_has 'PASS image-signatures:'   # the installer's %post turned bootc's signature check on (#46)
selftest_has 'PASS kernel-amdgpu.gttsize:'
selftest_has 'PASS kernel-iommu:'
selftest_has 'PASS firewall:'
selftest_has 'PASS proxy:'
selftest_has 'PASS folder-logs: .* on its own volume'
selftest_has 'PASS audit: auditd keeps .* loaded and locked'
selftest_has '(PASS|SKIP) config-files:'
selftest_has 'PASS halogen-autostart:'
selftest_has 'INFO logs: journal'
selftest_has 'PASS fail2ban:'
selftest_has 'PASS container-start:'
selftest_has 'PASS network-port:'
selftest_has 'PASS firewall-ports:'
selftest_has 'INFO records: off'
selftest_has 'PASS prompt-cache: on'
# The engine collector (halos-engine.service) runs sandboxed, its start found a key to hand over,
# and it writes its snapshot, though Halogen itself isn't up in the VM (so the filter may be unproven).
selftest_has 'PASS engine:'
selftest_has '(PASS|INFO) engine-filter:'
selftest_has 'PASS engine-nodump:'
selftest_has 'PASS history:'   # halos-history.service (the console's 30 days) runs sandboxed and writes
selftest_has 'PASS kiosk:'     # the console runs on the display's tty1
selftest_has 'PASS halosd:'   # halosd.socket (the console's changes) waits, root's, 0600
selftest_has 'PASS prepare:'
# HTTPS (#102): switched on with halOS's own authority, a client trusting it got an answer
# (Caddy's 503 note, since Halogen isn't up), plain http:// was redirected, the selftest passed
# it, and off went back to plain HTTP.
https_has() { grep -qE "$1" "$out/https.txt" || { echo "https: expected '$1'" >&2; cat "$out/https.txt" >&2; exit 1; }; }
https_has '^HTTPS-RC=0'; https_has '^CURL 503'; https_has '^REDIRECT 308'; https_has '^PASS https: on, self-signed'
https_has '^PASS proxy:'; https_has '^PASS engine:'; https_has '^OFF-RC=0'; https_has '^BACK 503'
# The DNS credential: loaded by systemd (root's file, read-only, Caddy's user by ACL: no "other"
# bits), none in Caddy's runtime folder, readable by Caddy's own user, gone after forget-dns (which empties the folder and restarts Caddy),
# and Caddy starts again with the folder empty (systemd 262 refuses it with the folder gone).
https_has '^CRED [0-7][0-7]0 [a-z-]+ 0$'; https_has '^CREDREAD 4$'; https_has '^CREDGONE 0 active$'
selftest_has '(PASS|SKIP) power-profile:'   # QEMU likely has no ACPI platform profile
selftest_has 'PASS folder-flash:'
# The VM has 8 GiB, so the memory rule (#185) picks qwen3.8-27b, which isn't downloaded there:
# the selftest says so and Halogen falls back to the official checkpoint.
selftest_has 'WARN memory: the OS sees [0-9]+ GiB, too little for the Flash model, so Halogen serves Qwen3.8-27B'
selftest_has "WARN flash: chosen by memory, but Halogen serves the official one: .*qwen3.8-27b isn't downloaded yet"
if [ "$variant" = npu ]; then
  selftest_has 'PASS npu-folder:'
  for f in decider LFM custom; do selftest_has "PASS folder-$f:"; done
fi
if grep -qE 'SELFTEST-LEAK|Bearer' "$out/selftest.txt"; then echo "selftest printed the API key" >&2; exit 1; fi
# The login status (halos-status.timer): the console line and the SSH message's version lines.
# A new install waits for setup; finishing it on the display (setup-done) starts the download,
# so the line no longer says setup is pending and halos setup --skip finds nothing to skip.
if grep -q 'waiting for setup' "$out/setup.txt"; then cat "$out/setup.txt" >&2; echo "the display's setup didn't release the download" >&2; exit 1; fi
# --skip's own message is saved in the VM and printed later, with the selftest: the login prompt
# on the serial console is redrawn when the status changes (agetty --reload), which can swallow
# output written at that moment.
grep -q "Setup isn't pending; nothing to skip" "$out/selftest.txt" || { echo "setup was still pending after the display's setup" >&2; exit 1; }
# The VM has no network, so the first download keeps retrying: the line must say so, which also
# proves the sandboxed service can ask the halogen user's service manager.
# Through a file, not a pipe: grep -q stops reading early, sed dies of SIGPIPE, and pipefail fails.
sed -n '/ISSUE-END/q;p' "$out/selftest.txt" > "$out/issue.txt"
grep -qE '^halOS [^ ]+ \((npu|no-npu) edition\) - downloading models [0-9]+%' "$out/issue.txt" \
  || { echo "the login status line is missing or wrong" >&2; exit 1; }
grep -qE '^  Halogen: ' "$out/selftest.txt" || { echo "no version lines in the SSH message" >&2; exit 1; }
echo "selftest verified"

# UPS (halos ups): upsmon started in its own SELinux domain, under the unit's sandbox and its
# system call filter (Seccomp 2), logged in to the stand-in NUT server inside the VM, with no
# refused call or restart, and the selftest's three lines passed.
cat "$out/ups.txt"
ups_has() { grep -qE "$1" "$out/ups.txt" || { echo "ups: expected '$1'" >&2; exit 1; }; }
ups_has '^UPSON-RC=0'; ups_has '^UPSACT active enabled enabled$'; ups_has '^UPSDOM nut_upsmon_t$'; ups_has '^UPSSEC 2$'
ups_has '^UPSLOGIN [1-9]'; ups_has '^UPSDENY .*0\.0\.0\.0/0'; ups_has '^UPSKILLED 0 0 on-failure$'
ups_has '^PASS ups: watching ups@127\.0\.0\.1:3493: on mains'
ups_has '^PASS ups-login: upsmon is logged in on the NUT server$'; ups_has '^PASS ups-filter:'
grep -q '^UPSAVC 0$' "$out/ups.txt" || echo "note: SELinux refused upsmon something (see the lines above)"
if [ -n "$luks" ]; then
  cat "$out/ups-off.txt"
  if ! grep -q '^UPSOFF-RC=0' "$out/ups-off.txt" || ! grep -qx 'UPSOFFST inactive disabled disabled 0' "$out/ups-off.txt"; then
    echo "halos ups off didn't stop upsmon and remove the password" >&2; exit 1
  fi
  echo "UPS verified"
else
  # The first boot's last step: the stand-in says "on battery, low battery", and upsmon, as a
  # secondary, runs its shutdown command. Nothing else powers this VM off.
  echo "=== the UPS runs low: upsmon must power the VM off ==="
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "upsmon did not power the VM off" >&2; tail -n 40 "$out/firstboot.log" >&2; exit 1; }
  # upsmon's own words, which UPSFSD sends to the serial console: it, not something else, did it.
  grep -a 'Executing automatic power-fail shutdown' "$out/firstboot.log" || { echo "the VM powered off, but upsmon's log doesn't say it did" >&2; exit 1; }
  echo "UPS verified: a real forced shutdown"

  # Before that, halos recovery next-boot set GRUB's switch, as the boot menu's recovery entry
  # does: this boot must give tty1 a root shell (no login), clear the switch, and turn lockdown on
  # and off.
  echo "=== second boot: a recovery boot ==="
  vm "${probe[@]}" -nic none -serial "file:$out/recoveryboot.log" &
  pid=$!
  python3 "$here/vm-login.py" "$out/monitor.sock" "$out/recoveryboot.log" "$out" recovery
  recovery_checks
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "the VM did not power off after the recovery boot" >&2; exit 1; }
  echo "recovery boot and lockdown verified"
fi

if [ -n "$luks" ]; then
  # First boot left a TPM binding for a Secure Boot state this machine no longer has.
  cat "$out/ssh-unlock.txt"
  grep -q '^SSHU-RC=0' "$out/ssh-unlock.txt" || { echo "halos ssh-unlock failed" >&2; exit 1; }
  grep -q '^on, 1 key' "$out/ssh-unlock.txt" || { echo "halos ssh-unlock on didn't set up unlocking over SSH" >&2; exit 1; }
  # The one-question install asks nothing about SSH, and save-tpm gave the disk to the TPM.
  grep -q '^CHOICE$' "$out/ssh-unlock.txt" || { echo "the installer left an unlock choice" >&2; exit 1; }
  grep -q 'halOS: the TPM unlocks the disk' "$out/ssh-unlock.txt" || { echo "save-tpm's log line is missing" >&2; exit 1; }
  # on keeps the keys' fingerprints on the encrypted disk, so the selftest passes it.
  grep -q '^PASS ssh-unlock: the disk can also be unlocked over SSH at boot (1 key' "$out/ssh-unlock.txt" || { echo "the selftest doesn't see unlocking over SSH" >&2; exit 1; }
  grep -q '^Record: the keys and host key match' "$out/ssh-unlock.txt" || { echo "status doesn't show the record" >&2; exit 1; }
  # The known_hosts line halos ssh-unlock prints, as people add it: under the unlock name (HostKeyAlias).
  sed -n 's/^ *known_hosts line: //p' "$out/ssh-unlock.txt" | tr -d '\r' | head -n 1 > "$out/known_hosts"
  grep -q '^halostest-unlock ssh-ed25519 ' "$out/known_hosts" || { echo "no known_hosts line for halostest-unlock" >&2; exit 1; }

  echo "=== second boot: stale binding, so the passphrase is asked; answered over SSH; re-enroll ==="
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "the VM did not power off after enrolling" >&2; exit 1; }
  # Network for the initramfs's SSH server only: restrict=on lets nothing out of the VM.
  vm "${probe[@]}" -nic "user,restrict=on,hostfwd=tcp:127.0.0.1:2222-:22" -serial "file:$out/secondboot.log" &
  pid=$!
  # As a person would: ssh in, type the passphrase. Until the prompt is there, the server isn't up
  # yet or has nothing to ask; it counts only once the passphrase prompt was answered.
  (
    deadline=$((SECONDS + 600))
    while [ "$SECONDS" -lt "$deadline" ]; do
      # The passphrase once the prompt is up; the session stays open until the unlock ends it.
      { sleep 3; printf 'halogentest\n'; sleep 30; } | timeout 60 ssh -tt -p 2222 -i "$out/unlock-key" -o BatchMode=yes \
        -o UserKnownHostsFile="$out/known_hosts" -o HostKeyAlias=halostest-unlock \
        -o StrictHostKeyChecking=yes -o ConnectTimeout=5 \
        root@127.0.0.1 > "$out/ssh-session.log" 2>&1 || true
      if grep -qi 'passphrase' "$out/ssh-session.log"; then touch "$out/ssh-unlocked"; exit 0; fi
      sleep 5
    done
  ) &
  sshpid=$!
  python3 "$here/vm-login.py" "$out/monitor.sock" "$out/secondboot.log" "$out" ssh-enroll
  wait "$sshpid" || true
  cat "$out/ssh-session.log" || true
  [ -e "$out/ssh-unlocked" ] || { echo "the disk was not unlocked over SSH" >&2; exit 1; }
  # The early-boot network is gone once the system runs: its own NetworkManager settings apply.
  # The system keeps its own runtime profiles there too ("Wired connection 1", lo); only the
  # generator's default_connection is the early boot's.
  grep '^NMRUN ' "$out/report.txt" || true
  if grep -q '^NMRUN .*/default_connection\.nmconnection' "$out/report.txt"; then echo "the early-boot network settings stayed" >&2; exit 1; fi
  echo "unlock over SSH verified"

  echo "=== third boot: the TPM must unlock the disk; then bind it to the TPM and a tang server ==="
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "the VM did not power off after re-enrolling" >&2; exit 1; }
  vm "${probe[@]}" -nic "$tang_nic" -serial "file:$out/thirdboot.log" &
  pid=$!
  python3 "$here/vm-login.py" "$out/monitor.sock" "$out/thirdboot.log" "$out" tpm-tang
  cat "$out/report.txt"
  tokens="$(grep -cE '^[[:space:]]*[0-9]+: systemd-tpm2' "$out/report.txt" || true)"
  # One token means the re-enroll replaced the stale binding instead of adding a second.
  [ "$tokens" = 1 ] || { echo "expected one TPM token on the LUKS volume, found $tokens" >&2; exit 1; }
  echo "TPM unlock verified"
  cat "$out/selftest.txt"
  grep -q '^PASS luks-tpm:' "$out/selftest.txt" || { echo "selftest did not see the TPM unlock" >&2; exit 1; }
  # Anaconda writes ro for / without bootc's marker, so bootc 1.17.1 creates its fstab edit unit at
  # every boot; ours must skip it (bootc-dev/bootc#2592). What counts is that fstab is never
  # rewritten: the unit skipped or never made (some base images don't make it), and no marker.
  if grep -qiE '(Finished|Started|Starting).*bootc-fstab-edit|Updated by bootc-fstab-edit' "$out/report.txt" \
    || ! grep -q '^FSTABMARK 0' "$out/report.txt"; then
    echo "bootc-fstab-edit still rewrote fstab" >&2; exit 1
  fi
  grep -qi "skipped due to 'exec-condition'" "$out/report.txt" || echo "note: bootc-fstab-edit wasn't made at this boot; fstab unchanged"

  # Unlock from a tang server (#44): bound with TPM and tang, bound again without a second binding,
  # systemd's TPM-only token gone, and halogen-enroll-tpm refusing to add it back.
  cat "$out/tang-bind.txt"
  for l in 'TANGBIND-RC=0' 'RENEW-RC=0' 'TANGSLOTS 1 1 0' 'ENROLLGUARD 1'; do
    grep -qx "$l" "$out/tang-bind.txt" || { echo "tang binding: expected '$l'" >&2; cat "$out/tang.log" >&2 || true; exit 1; }
  done
  grep -q "^On: .* when this machine's TPM agrees and a tang server answers" "$out/tang-bind.txt" || { echo "halos tang-unlock doesn't show TPM and tang" >&2; exit 1; }

  echo "=== fourth boot: the TPM and the tang server unlock the disk, no passphrase typed ==="
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "the VM did not power off after binding to tang" >&2; exit 1; }
  vm "${probe[@]}" -nic "$tang_nic" -serial "file:$out/fourthboot.log" &
  pid=$!
  python3 "$here/vm-login.py" "$out/monitor.sock" "$out/fourthboot.log" "$out" tang
  cat "$out/tang.txt"
  # The initramfs found the binding and started the network, clevis answered the prompt, the early
  # network was dropped before the system started, and the selftest reached the server.
  grep -qE '^TANGJ [1-9][0-9]* [1-9][0-9]* [1-9][0-9]*$' "$out/tang.txt" || { echo "the initramfs didn't unlock through tang as expected:" >&2; grep '^TANGJ' "$out/tang.txt" >&2; cat "$out/tang.log" >&2 || true; exit 1; }
  grep -q '^PASS luks-tang: unlocks at boot when the TPM agrees and a tang server answers' "$out/tang.txt" || { echo "the selftest doesn't see the tang unlock" >&2; exit 1; }
  if grep -q '^NMRUN .*/default_connection\.nmconnection' "$out/tang.txt"; then echo "the early-boot network settings stayed" >&2; exit 1; fi
  echo "tang unlock verified"

  # The fourth boot's last step: the stand-in NUT server says "on battery, low battery", and
  # upsmon, as a secondary, runs its shutdown command. Nothing else powers this VM off.
  echo "=== the UPS runs low: upsmon must power the VM off ==="
  if ! timeout 180 tail --pid="$pid" -f /dev/null; then
    # halos ups on's exit code and, when it failed, its words, from the serial console.
    if ! grep -aq '^UPSON-RC=0' "$out/fourthboot.log"; then
      echo "halos ups on failed, so nothing watched the UPS:" >&2; grep -a '^UPSON' "$out/fourthboot.log" >&2 || true
    else
      echo "upsmon did not power the VM off" >&2; tail -n 40 "$out/fourthboot.log" >&2
    fi
    exit 1
  fi
  # upsmon's own words, which the script sends to the serial console: it, not something else, did it.
  grep -aq 'Executing automatic power-fail shutdown' "$out/fourthboot.log" || { echo "the VM powered off, but upsmon's log doesn't say it did" >&2; exit 1; }
  echo "UPS verified: a real forced shutdown"

  # The fourth boot also ran halos recovery next-boot (as the boot menu's recovery entry does), so
  # this boot is a recovery boot too: tty1 gets a root shell (no login), the switch is cleared,
  # lockdown goes on and off. Since December 2026 CI installs only the NPU edition, so the
  # recovery boot is checked here (owner's choice), not on the plain-disk run.
  echo "=== fifth boot: the tang server is gone, so the passphrase is asked for; a recovery boot ==="
  vm "${probe[@]}" -nic "user,restrict=on" -serial "file:$out/fifthboot.log" &
  pid=$!
  python3 "$here/vm-login.py" "$out/monitor.sock" "$out/fifthboot.log" "$out" recovery-luks
  echo "without the tang server the disk asked for its passphrase"
  recovery_checks
  timeout 180 tail --pid="$pid" -f /dev/null || { echo "the VM did not power off after the recovery boot" >&2; exit 1; }
  echo "recovery boot and lockdown verified"
fi
