#!/bin/bash
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
# halos selftest against fake hardware and fake system tools.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
# /var/tmp, not /tmp: the selftest checks the prompt cache is not on tmpfs, and Fedora's /tmp is.
work="$(mktemp -d -p /var/tmp)"; trap 'rm -rf "$work"' EXIT
fake="$work/fake"; sysbin="$work/sysbin"
mkdir -p "$fake" "$sysbin" "$work/sys/class/dmi/id" "$work/sys/class/net/enp1s0/device" \
  "$work/dev/dri" "$work/dev/accel" "$work/models/npu/qwen3.5-2b" "$work/configs" "$work/logs/halogen"
export FAKE="$work"

# Only basic tools, so a tool missing from the image really is missing here.
for t in bash sh cat head tail sed awk grep find df date paste wc sort uname basename readlink \
  mktemp chmod rm stat tr cut printf python3 timeout id ls env mkdir jq cmp du findmnt setsid; do
  p="$(command -v "$t")" && ln -sf "$p" "$sysbin/$t"
done
ln -sf /usr/bin/test "$sysbin/test"   # as_owner test -e runs the program, not the shell builtin

echo "ASUS" > "$work/sys/class/dmi/id/board_vendor"; echo "board" > "$work/sys/class/dmi/id/board_name"
echo "1.02" > "$work/sys/class/dmi/id/bios_version"
echo up > "$work/sys/class/net/enp1s0/operstate"; echo 5000 > "$work/sys/class/net/enp1s0/speed"
touch "$work/dev/kfd" "$work/dev/dri/renderD128" "$work/dev/accel/accel0" "$work/dev/tpmrm0"
mkdir -p "$work/sys/class/drm/card1/device"; echo 0x1002 > "$work/sys/class/drm/card1/device/vendor"
echo 7 > "$work/sys/class/drm/card1/device/gpu_busy_percent"
mkdir -p "$work/models/flash" "$work/models/decider" "$work/models/LFM" "$work/models/custom"; mkdir -p "$work/hstate"; touch "$work/hstate/fetch-stamp"
echo 'SECRET-KEY-MARKER' > "$work/configs/api-key"; echo 'hf_SECRET-TOKEN-MARKER' > "$work/configs/hf-token"
printf 'MemTotal: 130000000 kB\n' > "$work/meminfo"
echo 'BOOT_IMAGE=x amdgpu.gttsize=126976 ttm.pages_limit=32505856 iommu=pt' > "$work/cmdline"
printf 'HALOGEN_VARIANT=npu\nHALOGEN_VERSION=9.9.9\nHALOGEN_WEIGHTS_REVISION=abc\n' > "$work/release.env"

f() { printf '#!/bin/bash\n%s\n' "$2" > "$fake/$1"; chmod +x "$fake/$1"; }
# prlimit: run what follows --.
f prlimit 'case "$*" in *--memlock=unlimited*) export FAKE_MEMLOCK=1 ;; esac; while [ $# -gt 0 ] && [ "$1" != -- ]; do shift; done; shift; exec "$@"'
# setpriv as halogen: run what follows env (the fake systemctl, or podman).
f setpriv 'while [ $# -gt 0 ] && [ "$1" != env ]; do shift; done; [ $# -gt 0 ] && shift; a=(); for x in "$@"; do case "$x" in -i|PATH=*) ;; *) a+=("$x") ;; esac; done; exec env "${a[@]}"'
f podman 'case "$*" in *"exec halogen "*) [ "$PWD" = / ] || { echo "cannot chdir to $PWD: Permission denied"; exit 125; }
    [ -n "${FAKE_MEMLOCK:-}" ] || { echo "crun: setrlimit RLIMIT_MEMLOCK: Operation not permitted"; exit 126; } ;; esac; case "$*" in *"exec halogen stat"*) printf "/tmp xfs\n/var/tmp %s\n/root xfs\n" "${FAKE_VARTMP:-xfs}" ;;
    *"exec halogen python3 -I -c import socket"*) echo "${FAKE_NETOUT-ENETUNREACH ENETUNREACH EPERM}" ;;
    *"inspect halogen --format"*) echo "${FAKE_NETS-halogen-internal }" ;; *"network inspect halogen-internal"*) echo "${FAKE_NETCFG-true false false 0 gw:<nil>}" ;;
    *"network inspect halos-search-out"*) echo "${FAKE_SISO-strict}" ;; *"network inspect halos-search"*) echo "${FAKE_SNETCFG-true false false 0 gw:<nil>}" ;; *"exec halogen python3 -I -c import urllib"*) echo "${FAKE_SINSIDE-200}" ;; *"exec halos-search cat"*) echo ${FAKE_SV6-1 1} ;; *) exit 1 ;; esac'
f mokutil 'echo "SecureBoot ${FAKE_SB:-enabled}"'
f getenforce 'echo "${FAKE_SELINUX:-Enforcing}"'
# fail2ban: both jails loaded and two addresses shut out, unless FAKE_F2B says otherwise.
f fail2ban-client 'case "$1" in status) printf "Status\n|- Number of jail:\t2\n\`- Jail list:\t%s\n" "${FAKE_F2B:-halos-api, sshd}" ;;
  banned) echo "[{\"sshd\": [\"203.0.113.9\", \"2001:db8::7\"]}, {\"halos-api\": []}]" ;; esac'
f journalctl 'case "$*" in *irqbalance*) echo "journalctl $*" >> "$FAKE/journalctl.log"; [ -z "${FAKE_IRQ_J:-}" ] || echo "$FAKE_IRQ_J" ;; *nut-monitor*) echo "journalctl $*" >> "$FAKE/journalctl.log"; [ -z "${FAKE_UPS_J:-}" ] || echo "$FAKE_UPS_J" ;; *--grep*) echo "journalctl $*" >> "$FAKE/journalctl.log"; printf "%s\n" "${FAKE_DRAFT-halogen: draft head qwen38-flash-next-drafter-r2-ht4.hgn (HALOGEN_CK_OVERLAY=none keeps the built-in head)}" ;; *--disk-usage*) echo "Archived and active journals take up 1.2G in the file system." ;; *) cat "$FAKE/kernel.log" 2>/dev/null ;; esac; true'
# firewalld's running rules: strict about DNAT'd ports unless FAKE_FW_LAX is set.
f nft '[ -n "${FAKE_FW_LAX:-}" ] || { [ "$*" = "list chain inet firewalld filter_INPUT_dnat" ] && echo "    reject with icmpx admin-prohibited"; }; true'
# auditd's loaded rules: halOS's watches unless FAKE_AUDIT says otherwise.
f auditctl 'if [ "$1" = -s ]; then echo "enabled ${FAKE_AUDIT_ENABLED:-2}"; echo "lost ${FAKE_AUDIT_LOST:-0}"; exit 0; fi
ex="-a never,task -F uid=970 -F auid=970"; w="-w /etc/passwd -p wa -k accounts"; x="-a always,exit -S all -F path=/usr/bin/env -F perm=x -F auid!=-1 -F key=halos"
case "${FAKE_AUDIT:-halos}" in
  halos) printf "%s\n" "$ex" "$w" "$x" ;;
  wide) printf "%s\n" "$ex" "-a never,task -F uid=0" "$w" "$x" ;;
  exclude) printf "%s\n" "$ex" "-a always,exclude -F msgtype=USER_CMD" "$w" "$x" ;;
  noexempt) printf "%s\n" "-a never,task -F uid=970" "$w" "$x" ;;
  fedora) echo "-a never,task" ;;
  few) printf "%s\n" "$ex" "$w" ;; esac'
f firewall-cmd 'case "$1" in --state) echo "${FAKE_FIREWALL:-running}" ;; --get-default-zone) echo FedoraServer ;; *) cat "$FAKE/services" ;; esac'
f lsblk 'echo "${FAKE_LSBLK-/dev/nvme0n1p3 crypto_LUKS}"'
export FAKE_LUKS_DEFAULT='{"keyslots":{"0":{},"1":{}},"tokens":{"0":{"type":"systemd-tpm2","keyslots":["1"],"tpm2-pcrs":[7]}}}'
f cryptsetup 'case "$*" in *--dump-json-metadata*) printf "%s\n" "${FAKE_LUKS_JSON:-$FAKE_LUKS_DEFAULT}"; exit ;; esac; [ -n "${FAKE_NO_TPM:-}" ] || printf "Tokens:\n  0: systemd-tpm2\n"'
# Unlock from a tang server (#44): FAKE_TANG is its short state; a server named down... doesn't answer.
f tang-unlock 'case "$1" in status) echo "${FAKE_TANG:-off}" ;; thumbprints) case "$2" in *down*) echo "tang-unlock: no answer" >&2; exit 1 ;; esac; echo abc ;; bound) [ -z "${FAKE_TANG_BOUND:-}" ] || echo "$FAKE_TANG_BOUND" ;; *) exit 1 ;; esac'
f systemd-run 'case "$*" in *"render-config --preview"*) printf "%s\n" "${FAKE_PREVIEW:-off}"; exit "${FAKE_PREVIEW_RC:-0}" ;; *render-config*) printf "%s\n" "${FAKE_RENDER:-HALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn}" ;; *) echo "preflight: ok" ;; esac'
f bootc 'case "$*" in *json*) echo "{\"spec\":{\"image\":{\"image\":\"${FAKE_FOLLOWS:-ghcr.io/n4berius/halos-flash:stable}\",\"signature\":\"${FAKE_SIG:-containerPolicy}\"}},\"status\":{\"booted\":{\"image\":{\"timestamp\":\"${FAKE_BUILT:-}\"}}}}" ;; *) echo "Booted image: ghcr.io/n4berius/halos-flash:9.9.9" ;; esac'
f systemctl 'case "$*" in *--failed*) cat "$FAKE/failed" 2>/dev/null ;; *"show -p Job"*) echo "${FAKE_JOB:-}" ;;
  *"is-active irqbalance"*) echo "${FAKE_IRQ_ST:-active}" ;; *"ActiveEnterTimestamp irqbalance"*) echo "@1700000600" ;;
  *"is-active firewalld"*) echo active ;; *"is-active fail2ban"*) echo "${FAKE_F2B_STATE:-active}" ;; *"is-enabled fail2ban"*) echo "${FAKE_F2B_ENABLED:-enabled}" ;;
  *"is-active halos-search"*) echo "${FAKE_SSTATE:-active}" ;;
  *"IPIngressBytes --value nut-monitor"*) echo "${FAKE_UPS_IPIN-512}" ;; *"IPAddressDeny --value nut-monitor"*) echo "0.0.0.0/0 ::/0" ;;
  *"IPAddressAllow --value nut-monitor"*) echo "127.0.0.0/8 10.0.0.0/8" ;; *"ActiveEnterTimestamp nut-monitor"*) echo "@1700000500" ;; *"NRestarts nut-monitor"*) echo "${FAKE_UPS_NR-0}" ;;
  *"is-enabled nut-monitor"*) echo "${FAKE_UPS_EN:-disabled}" ;; *"is-enabled nut.target"*) echo "${FAKE_UPS_TGT:-${FAKE_UPS_EN:-disabled}}" ;; *"is-active nut-monitor"*) echo "${FAKE_UPS_ST:-inactive}" ;;
  *"is-active halos-history"*) echo "${FAKE_HIST:-active}" ;;
  *"is-active halosd.socket"*) echo "${FAKE_HALOSD:-active}" ;;
  *"is-active halosd-remote.socket"*) echo "${FAKE_RSOCK:-active}" ;;
  *"is-active halos-kiosk"*) echo "${FAKE_KIOSK:-active}" ;; *"is-active sshd.service"*) echo "${FAKE_SSHD:-inactive}" ;;
  *"is-active debug-shell"*) echo "${FAKE_DEBUG:-inactive}" ;; *"is-enabled debug-shell"*) echo "${FAKE_DEBUG_EN:-disabled}" ;;
  *"is-active halos-engine"*) echo "${FAKE_ENG:-active}" ;; *"is-active halos-proxy"*) echo "${FAKE_PROXY:-active}" ;;
  *"IPIngressBytes --value halos-engine"*) echo "${FAKE_ENG_IPIN-1234}" ;; *"IPAddressDeny --value halos-engine"*) echo "${FAKE_ENG_DENY-0.0.0.0/0 ::/0}" ;;
  *"MainPID --value halos-engine"*) echo "${FAKE_ENG_PID-4242}" ;; *"MainPID --value user@"*) echo "${FAKE_MGR_PID-0}" ;;
  *"--machine"*"cat halogen.service"*) exit 1 ;;  # that route failed on freyja: the selftest must not use it
  *"cat halogen.service"*) echo "${FAKE_UNIT-ExecStart=podman run -v /srv/logs/halogen:/records x}" ;;
  *ExecMainStartTimestamp*) echo "${FAKE_SINCE-@1700000000}" ;;
  *halogen-fetch*) echo "${FAKE_FETCH:-inactive}" ;; *) echo "${FAKE_STATE:-active}" ;; esac'
f fabric-clock 'exit 0'
# UPS (halos ups): upsmon is there; the helper's target and status come from FAKE_UPS_*.
f upsmon 'exit 0'
f ups 'case "$1" in target) echo "${FAKE_UPS_T-}" ;; login) echo "${FAKE_UPS_L-in}" ;; status) printf "%b" "${FAKE_UPS_F-status OL CHRG\nwords on mains, charging\ncharge 97\nruntime 41\n}" ;; esac'
f ssh-unlock 'case "$1" in verify) exit "${FAKE_VERIFY:-0}" ;; *) echo "${FAKE_SSHU:-on 2}" ;; esac'
# Group, owner and label as the real image sets them.
f stat 'case "$2" in %G|%U) echo halogen ;; %u) case "$3" in /proc/4242/environ) echo "${FAKE_ENG_DUMP_UID:-0}" ;; *) exec /usr/bin/stat "$@" ;; esac ;; %C) case "$3" in *accel*) echo system_u:object_r:dri_device_t:s0 ;; *) echo system_u:object_r:container_file_t:s0 ;; esac ;; *) exec /usr/bin/stat "$@" ;; esac'
f curl 'echo "curl $*" >> "$FAKE/curl.log"; case "$*" in *18730/*healthz*) [ -n "${FAKE_SDOWN:-}" ] || echo OK; exit 0 ;; *-H*) ;; *-w*18731/v1/models*) printf "${FAKE_NOKEY_CODE:-401}"; exit 0 ;; esac; case "$*" in *-w*) ;; *18731/health*) h="${FAKE_HEALTH:-}"; [ -n "$h" ] || h="{\"status\":\"ok\"}"; echo "$h"; exit 0 ;; esac; case "$*" in *models*) echo "{\"data\":[{\"id\":\"halogen-qwen3.8-flash-next\"},{\"id\":\"qwen3.5-2b\"}]}" ;; *::1*) [ -n "${FAKE_NOIPV6:-}" ] && printf 000 || printf 200 ;; *) printf 200 ;; esac'
echo "halogen" > "$work/services"
# Files halogen owns are read through runuser (security audit P2/P7); log it, then run the command.
f runuser 'echo "runuser $*" >> "$FAKE/runuser.log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3; exec "$@"'
mkdir -p "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download"
printf '8ef7ad828f7fa715cba0721a8ef9f9ab20d44e50\n' > "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download/qwen38-flash-next-v2.hgn.metadata"

mkdir -p "$work/models/.prompt-cache"; /usr/bin/chmod 700 "$work/models/.prompt-cache"
mkdir -p "$work/audit"
mkdir -p "$work/audit" "$work/proc/4711" "$work/home/.config"
# The rules halOS ships, as the selftest reads them: two paths that exist, one that doesn't.
printf '%s\n' '-w /etc/passwd -p wa -k accounts' '-w /nonexistent/preload -p wa -k preload' \
  '-a always,exit -F path=/usr/bin/env -F perm=x -F auid!=unset -k halos' > "$work/halos.rules"
# A container set up like Halogen's starts, unless FAKE_CC says it doesn't (1) or can't be checked (2).
f container-check '[ "$PWD" = / ] || exit 9; case "${FAKE_CC:-0}" in 0) echo "container-check: starts" ;; 1) echo "Error: crun: open /run/secrets/x: No such file or directory" >&2; exit 1 ;; 3) echo "container-check: the port published from an internal network does not answer" >&2; exit 3 ;; *) exit 2 ;; esac'
export HALOS_CONTAINER_CHECK="$fake/container-check"
python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1])' "$work/api.sock"; chmod 600 "$work/api.sock"
python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1])' "$work/api-open.sock"; chmod 666 "$work/api-open.sock"
export HALOS_API_SOCK="$work/api.sock" HALOS_BOOT="$work/boot" HALOS_LOCKDOWN_FLAG="$work/lockdown"
f irqbalance 'true'
for n in 24 25 88; do mkdir -p "$work/procirq/$n"; : > "$work/procirq/$n/smp_affinity"; done
chmod 0644 "$work/procirq/24/smp_affinity" "$work/procirq/25/smp_affinity"; chmod 0444 "$work/procirq/88/smp_affinity"
export HALOS_PROC_IRQ="$work/procirq"
export HALOS_ENGINE_SNAPSHOT="$work/snapshot.json"; echo '{}' > "$HALOS_ENGINE_SNAPSHOT"
export HALOS_HISTORY_DIR="$work/history"; mkdir -p "$HALOS_HISTORY_DIR" "$work/history-empty" "$work/history-link"
: > "$HALOS_HISTORY_DIR/raw-$(date -u +%F).csv"; ln -s "$HALOS_HISTORY_DIR/raw-$(date -u +%F).csv" "$work/history-link/raw-$(date -u +%F).csv"
export HALOGEN_STATE_DIR="$work/hstate" PATH="$fake:$sysbin" HALOGEN_RELEASE_FILE="$work/release.env" HALOGEN_SYSFS="$work/sys" \
  HALOGEN_DEV="$work/dev" HALOGEN_CMDLINE="$work/cmdline" HALOGEN_MEMINFO="$work/meminfo" \
  HALOGEN_MODELS_DIR="$work/models" HALOGEN_CONFIGS_DIR="$work/configs" HALOGEN_CLOCK="$fake/fabric-clock" \
  HALOGEN_LOGS_DIR="$work/logs" HALOGEN_RECORDS_DROPIN="$work/20-records.conf" HALOS_LOG_DIR="$work" \
  HALOGEN_SEARCH_DROPIN="$work/30-web-search.conf" HALOS_SEARCH_CONF="$work/web-search.env" \
  HALOS_AUDIT_RULES="$work/halos.rules" HALOGEN_PROC="$work/proc" HALOGEN_HOME="$work/home" HALOGEN_RUNTIME_DIR="$work/run-user" \
  HALOS_POLICY="$repo/files/etc/containers/policy.json" HALOS_SSH_UNLOCK="$fake/ssh-unlock" HALOS_TANG_UNLOCK="$fake/tang-unlock" \
  HALOS_ETC="$work/etc" HALOS_USR_ETC="$work/usretc" HALOS_ROOT_POLICY="$work/root-policy.json" \
  HALOS_HTTPS_HELPER="$fake/https" HALOS_HTTPS_RUN="$work/run-halos" HALOS_API_KEY_OFF_FILE="$work/api-key-off" \
  HALOS_UPS_HELPER="$fake/ups"
# The https helper: off unless FAKE_HTTPS says otherwise.
f https 'case "$1" in
  describe) case "${FAKE_HTTPS:-off}" in
      self-signed) echo "mode self-signed"; echo "ca ${FAKE_CA-AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89}"; echo "ca_until Jan 1 2036" ;;
      invalid) echo "mode invalid" ;;
      custom) echo "mode custom"; echo "subject CN=box.example"; echo "until Jan 1 2027"; echo "expires ${FAKE_EXPIRES:-later}" ;;
      letsencrypt) echo "mode letsencrypt"; echo "provider cloudflare"; echo "public halos.example.com"; echo "staging ${FAKE_STAGING:-no}"
        echo "names localhost 127.0.0.1"; echo "until ${FAKE_UNTIL:-Feb 1 2027}"; echo "issuer CN=R12,O=Let'"'"'s Encrypt"; echo "expires ${FAKE_EXPIRES:-later}" ;;
      *) echo "mode off" ;; esac ;;
  ca) [ "${FAKE_CA-x}" != none ] && echo "-----BEGIN CERTIFICATE-----" ;;
  uncovered) [ -z "${FAKE_UNCOVERED:-}" ] || echo "$FAKE_UNCOVERED" ;;
  *) exit 1 ;; esac'
f hostname 'echo "192.168.1.20 "'
mkdir -p "$work/run-halos"; printf 'HALOS_API_SITES="https://localhost:8731, https://192.168.1.20:8731"\n' > "$work/run-halos/proxy.env"
# /etc and the image's /usr/etc copy, alike to start with.
for d in etc usretc; do
  mkdir -p "$work/$d/containers/registries.d" "$work/$d/pki/containers"
  /usr/bin/cp "$repo/files/etc/containers/policy.json" "$work/$d/containers/"
  /usr/bin/cp "$repo/files/etc/containers/registries.d/halos-flash.yaml" "$work/$d/containers/registries.d/"
  /usr/bin/cp "$repo/files/etc/pki/containers/halos-flash.pub" "$work/$d/pki/containers/"
done
selftest="$repo/files/usr/libexec/halogen/selftest"
ok() { echo "ok: $*"; }
expect() { grep -qE "$1" "$work/out" || { echo "expected '$1' in:" >&2; cat "$work/out" >&2; exit 1; }; }
refuse() { if grep -qE "$1" "$work/out"; then echo "did not expect '$1' in:" >&2; cat "$work/out" >&2; exit 1; fi; }

"$selftest" > "$work/out" 2>&1 || { cat "$work/out" >&2; echo "a healthy machine failed" >&2; exit 1; }
# --json: a header, one object per check and a summary that agrees with the text; nothing else.
"$selftest" --json > "$work/json" 2> /dev/null || { cat "$work/json" >&2; echo "the JSON run failed" >&2; exit 1; }
jq -se --argjson n "$(grep -cE '^(PASS|WARN|FAIL|SKIP|INFO) ' "$work/out")" \
  '(.[0].type == "header") and (.[0].edition | type == "string") and (.[-1].type == "summary") and (.[-1].failed == 0)
   and ([.[] | select(.type == "check")] | length == $n) and all(.[1:-1][]; .type == "check" and (.status | test("^(PASS|WARN|FAIL|SKIP|INFO)$")))' \
  "$work/json" > /dev/null || { head -n 5 "$work/json" >&2; echo "selftest --json is wrong" >&2; exit 1; }
if "$selftest" --bogus > /dev/null 2>&1; then echo "the selftest took an unknown option" >&2; exit 1; fi
grep -q "runuser -u halogen -- test -f $work/hstate/fetch-stamp" "$work/runuser.log" || { echo "the stamp wasn't checked as halogen, in halogen's own folder" >&2; exit 1; }
for id in secure-boot image-signatures signature-files ssh-unlock kernel-iommu memory selinux-denials firewall luks-tpm gpu-kfd gpu-sysfs npu-device npu-label \
  fabric-clock server preflight container-start api-ipv4 api-ipv6 proxy api-models api-key engine engine-filter engine-nodump npu-folder folder-LFM folder-flash folder-logs; do
  expect "^PASS $id:"
done
expect '^Summary: [0-9]+ passed, 0 warnings, 0 failed'
expect 'serving: halogen-qwen3.8-flash-next qwen3.5-2b'
expect '^INFO records: off'
# irqbalance: interrupts it may move (owner-writable smp_affinity) and the kernel's own (read-only).
expect '^PASS irqbalance: balances 2 interrupt\(s\); 1 the kernel places itself'
grep -q 'journalctl -u irqbalance.service --since @1700000600 --no-pager -o cat --grep Cannot change IRQ' "$work/journalctl.log" \
  || { echo "irqbalance's log wasn't read from its start only" >&2; exit 1; }
FAKE_IRQ_J='Cannot change IRQ 24 affinity: Permission denied' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN irqbalance: running, but it failed to move an interrupt \(Cannot change IRQ 24'
FAKE_IRQ_ST=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN irqbalance: failed: interrupts stay'
# fail2ban: on with both jails; a missing jail, a service that is on but down, and off.
expect '^PASS fail2ban: on for SSH logins and API keys; 2 address\(es\) shut out now'
if grep -q '203.0.113.9' "$work/out"; then echo "the selftest printed a shut-out address" >&2; exit 1; fi
FAKE_F2B=sshd "$selftest" > "$work/out" 2>&1 || true; expect '^WARN fail2ban: running, but without its jail\(s\): halos-api'
FAKE_F2B_STATE=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN fail2ban: turned on, but failed'
FAKE_F2B_STATE=inactive FAKE_F2B_ENABLED=disabled "$selftest" > "$work/out" 2>&1 || true; expect '^INFO fail2ban: off'
# UPS: off by default; on and answering; on battery; no answer; turned on but down.
expect '^INFO ups: off'
export FAKE_UPS_EN=enabled FAKE_UPS_ST=active FAKE_UPS_T='ups@nas.lan:3493'
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS ups: watching ups@nas.lan:3493: on mains, charging \(OL CHRG, battery 97%\)'
FAKE_UPS_F='status OB DISCHRG\nwords on battery\ncharge 40\n' "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ups: watching ups@nas.lan:3493: on battery \(OB DISCHRG, battery 40%\)'
FAKE_UPS_F='unreachable\n' "$selftest" > "$work/out" 2>&1 || true; expect "^WARN ups: watching ups@nas.lan:3493, but the NUT server doesn't answer"
FAKE_UPS_ST=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ups: turned on, but upsmon is failed'
FAKE_UPS_TGT=disabled "$selftest" > "$work/out" 2>&1 || true; expect "^WARN ups: upsmon runs now, but won't start at the next boot"
# Logged in (the helper's login: in); a failed login; no connection; a server that doesn't list
# logins; connected but not listed; couldn't ask. The filter: on, not attached (no bytes counted),
# or nothing to tell without a connection. A restart since upsmon started WARNs.
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS ups-login: upsmon is logged in on the NUT server$'
expect '^PASS ups-filter: upsmon may reach only: 127.0.0.0/8 10.0.0.0/8'; refuse 'ups-restarts'
grep -q 'journalctl -u nut-monitor.service --since @1700000500 ' "$work/journalctl.log" || { echo "upsmon's log wasn't read from its start only" >&2; exit 1; }
FAKE_UPS_L='connected notlisted' FAKE_UPS_J='Login on UPS [ups@nas.lan:3493] failed - got [ERR ACCESS-DENIED]' \
  "$selftest" > "$work/out" 2>&1 || true; expect "^WARN ups-login: upsmon can't log in \\(Login on UPS \\[ups@nas.lan:3493\\] failed - got \\[ERR ACCESS-DENIED\\]\\)"
FAKE_UPS_L=none "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ups-login: upsmon has no connection to the NUT server now; it may reach private addresses only'
expect "^INFO ups-filter: can't tell"
FAKE_UPS_L='connected nolist' "$selftest" > "$work/out" 2>&1 || true; expect "^PASS ups-login: upsmon is connected, with no failed login since it started \\(the server doesn't list its logins\\)"
FAKE_UPS_L='connected notlisted' "$selftest" > "$work/out" 2>&1 || true; expect "^WARN ups-login: upsmon is connected, but the NUT server doesn't list it as logged in"
FAKE_UPS_L='' "$selftest" > "$work/out" 2>&1 || true; expect "^INFO ups-login: upsmon is connected, but the NUT server couldn't be asked"
FAKE_UPS_IPIN=0 "$selftest" > "$work/out" 2>&1 || true; expect "^WARN ups-filter: upsmon's address filter isn't active"
FAKE_UPS_NR=2 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ups-restarts: upsmon stopped and was restarted 2 time'
unset FAKE_UPS_EN FAKE_UPS_ST FAKE_UPS_T
# A container set up like Halogen's: starts, doesn't (crun 1.31), or couldn't be checked.
"$selftest" > "$work/out" 2>&1 || true; expect "^PASS container-start: a container set up like Halogen's starts"
FAKE_CC=1 "$selftest" > "$work/out" 2>&1 || true; expect "^FAIL container-start: .*Halogen won't either: Error: crun: open /run/secrets/x"
FAKE_CC=2 "$selftest" > "$work/out" 2>&1 || true; expect "^WARN container-start: couldn't check"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS firewall-ports: only the ports firewalld opens'
FAKE_FW_LAX=1 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN firewall-ports: ports a container with sudo publishes'
# The prompt cache on disk: on by default, off on request, and a missing folder is a warning.
expect '^PASS prompt-cache: on, '
# Off is two halves: the choice file, and root's drop-in that mounts the folder read-only.
pcoff="$work/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf"
echo off > "$work/configs/prompt-cache"; "$selftest" > "$work/out" 2>&1 || true; expect '^WARN prompt-cache: off, but only half'
mkdir -p "${pcoff%/*}"; printf '%s\n' '# Written by sudo halos cache off; removed by cache on.' '[Container]' \
  'Volume=/srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev' > "$pcoff"
FAKE_UNIT='ExecStart=podman run -v /srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev x' "$selftest" > "$work/out" 2>&1 || true
expect '^INFO prompt-cache: off, and Halogen can only read'
/usr/bin/rm "$pcoff"
# Two cache mounts in Halogen's unit (podman refuses them), and a read-only drop-in the unit doesn't follow.
two='ExecStart=podman run -v /srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec -v /srv/models/.prompt-cache:/models/.prompt-cache:noexec x'
FAKE_UNIT="$two" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL prompt-cache: .* has 2 mounts'
echo off > "$work/configs/prompt-cache"; mkdir -p "${pcoff%/*}"; printf '%s\n' '# Written by sudo halos cache off; removed by cache on.' '[Container]' \
  'Volume=/srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev' > "$pcoff"
FAKE_UNIT='ExecStart=podman run -v /srv/models/.prompt-cache:/models/.prompt-cache:noexec,nosuid,nodev x' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN prompt-cache: off, but Halogen's service doesn't mount the cache folder read-only"; /usr/bin/rm "$pcoff"
# With the off drop-in there, a mount without options or from another source isn't "can only read".
printf '%s\n' '# Written by sudo halos cache off; removed by cache on.' '[Container]' 'Volume=/srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev' > "$pcoff"
for u in 'ExecStart=podman run -v /srv/models/.prompt-cache:/models/.prompt-cache x' 'ExecStart=podman run -v /srv/configs:/models/.prompt-cache:noexec x'; do
  FAKE_UNIT="$u" "$selftest" > "$work/out" 2>&1 || true; expect "^WARN prompt-cache: off, but Halogen's service doesn't mount the cache folder read-only"
done
FAKE_UNIT='Failed to connect to bus' "$selftest" > "$work/out" 2>&1 || true; expect '^INFO prompt-cache: off, and Halogen can only read'
/usr/bin/rm "$pcoff"
# A --mount form landing on the cache folder is counted like -v.
FAKE_UNIT='ExecStart=podman run -v /srv/models/.prompt-cache:/models/.prompt-cache:noexec --mount type=bind,src=/srv/configs,dst=/models/.prompt-cache x' "$selftest" > "$work/out" 2>&1 || true
expect '^FAIL prompt-cache: .* has 2 mounts'
# A file in place of the NPU models folder.
/usr/bin/mv "$work/models/npu" "$work/models/npu.x"; : > "$work/models/npu"
"$selftest" > "$work/out" 2>&1 || true; expect "^FAIL npu-folder: .* isn't a folder of halogen's"
/usr/bin/rm "$work/models/npu"; /usr/bin/mv "$work/models/npu.x" "$work/models/npu"
# A link in place of the NPU models folder.
/usr/bin/mv "$work/models/npu" "$work/models/npu.x"; /usr/bin/ln -s "$work/configs" "$work/models/npu"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL npu-folder: .* is a link'
/usr/bin/rm "$work/models/npu"; /usr/bin/mv "$work/models/npu.x" "$work/models/npu"
# A link in place of an own-checkpoint folder, and a file in halogen's own runtime Quadlet folder.
/usr/bin/mv "$work/models/custom" "$work/models/custom.x"; /usr/bin/ln -s "$work/configs" "$work/models/custom"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL folder-custom: .* is a link'
/usr/bin/rm "$work/models/custom"; /usr/bin/mv "$work/models/custom.x" "$work/models/custom"
# A link in place of the folder, or a folder others can read.
/usr/bin/mv "$work/models/.prompt-cache" "$work/models/.pc"; /usr/bin/ln -s "$work/configs" "$work/models/.prompt-cache"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL prompt-cache: .* is a link'
/usr/bin/rm "$work/models/.prompt-cache"; /usr/bin/mv "$work/models/.pc" "$work/models/.prompt-cache"; /usr/bin/chmod 755 "$work/models/.prompt-cache"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN prompt-cache: .* has mode 755'; /usr/bin/chmod 700 "$work/models/.prompt-cache"
rm "$work/configs/prompt-cache"; /usr/bin/mv "$work/models/.prompt-cache" "$work/models/.pc"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN prompt-cache: .* is missing'; /usr/bin/mv "$work/models/.pc" "$work/models/.prompt-cache"
# Logs (#107): auditd with halOS's watches, the journal's size and room on /var/log.
expect '^PASS audit: auditd keeps .* 2 rules loaded and locked'
expect '^PASS halogen-autostart:'
expect '^INFO logs: journal 1.2G, at most 4 GB'
FAKE_AUDIT=fedora "$selftest" > "$work/out" 2>&1 || true; expect "^WARN audit: .*Fedora's rule"
FAKE_AUDIT=few "$selftest" > "$work/out" 2>&1 || true; expect "^WARN audit: .*aren't loaded: /usr/bin/env \\("
FAKE_AUDIT_ENABLED=0 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN audit: .*switched off in the kernel'
FAKE_AUDIT_ENABLED=1 "$selftest" > "$work/out" 2>&1 || true; expect "^WARN audit: .*aren't locked"
FAKE_AUDIT_LOST=7 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN audit: the kernel dropped 7 audit records since boot'
FAKE_AUDIT=exclude "$selftest" > "$work/out" 2>&1 || true; expect '^WARN audit: a rule keeps some kinds of record out'
FAKE_AUDIT=wide "$selftest" > "$work/out" 2>&1 || true; expect "^WARN audit: more than Halogen's own"
FAKE_AUDIT=noexempt "$selftest" > "$work/out" 2>&1 || true; expect "^WARN audit: .*leaves Halogen's own processes out"
# Halogen's service manager without Halogen's own login uid: the exemption wouldn't match it.
echo 4294967295 > "$work/proc/4711/loginuid"
FAKE_MGR_PID=4711 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN audit: .*login uid 4294967295, not 970'
echo 970 > "$work/proc/4711/loginuid"
FAKE_MGR_PID=4711 "$selftest" > "$work/out" 2>&1 || true; expect '^PASS audit:'
mkdir -p "$work/home/.config/systemd/user"; : > "$work/home/.config/systemd/user/evil.service"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN halogen-autostart: .*evil.service'; rm -r "$work/home/.config/systemd"
mkdir -p "$work/run-user/containers/systemd/halogen.container.d"; : > "$work/run-user/containers/systemd/halogen.container.d/15-prompt-cache.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN halogen-autostart: .*run-user/containers/systemd/halogen.container.d/15-prompt-cache.conf'; rm -r "$work/run-user/containers"
mkdir -p "$work/home/.ssh"; : > "$work/home/.ssh/authorized_keys"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN halogen-autostart: .*home/.ssh/authorized_keys'; rm -r "$work/home/.ssh"
for f in .config/containers/mounts.conf .config/containers/policy.json .config/containers/storage.conf .config/containers/registries.conf \
    .config/containers/registries.conf.d/x.conf .config/user-tmpfiles.d/x.conf .local/share/user-tmpfiles.d/x.conf .local/share/dbus-1/services/x.service; do
  mkdir -p "$work/home/${f%/*}"; : > "$work/home/$f"
  "$selftest" > "$work/out" 2>&1 || true; expect "^WARN halogen-autostart: .*home/$f"; rm -r "$work/home/.config/containers" "$work/home/.config/user-tmpfiles.d" "$work/home/.local" 2>/dev/null || true
done
: > "$work/run-user-tmp"; mkdir -p "$work/run-user/user-tmpfiles.d"; : > "$work/run-user/user-tmpfiles.d/x.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN halogen-autostart: .*run-user/user-tmpfiles.d/x.conf'; rm -r "$work/run-user/user-tmpfiles.d" "$work/run-user-tmp"
mkdir -p "$work/run-user/systemd/user.control"; : > "$work/run-user/systemd/user.control/x.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN halogen-autostart: .*run-user/systemd/user.control/x.conf'; rm -r "$work/run-user/systemd"
# The audit rules and Halogen's container definition compared with the image's copies.
expect '^SKIP config-files:'
for d in etc usretc; do mkdir -p "$work/$d/audit/rules.d" "$work/$d/containers/systemd/users/970/halogen.container.d"
  echo rules > "$work/$d/audit/rules.d/50-halos.rules"; echo unit > "$work/$d/containers/systemd/users/970/halogen.container"; done
printf '%s\n' '# Written by sudo halos records on; removed by records off.' '[Container]' 'Volume=/srv/logs/halogen:/records:noexec,nosuid,nodev' \
  > "$work/etc/containers/systemd/users/970/halogen.container.d/20-records.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS config-files:'
echo Privileged > "$work/etc/containers/systemd/users/970/halogen.container"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN config-files: changed .*/etc/containers/systemd/users/970/halogen.container '
echo unit > "$work/etc/containers/systemd/users/970/halogen.container"; : > "$work/etc/audit/rules.d/99-off.rules"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: files halOS didn't put there .*99-off.rules"
/usr/bin/rm "$work/etc/audit/rules.d/99-off.rules"; echo 'Volume=/:/host' >> "$work/etc/containers/systemd/users/970/halogen.container.d/20-records.conf"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: .*20-records.conf \\(not what halos records on writes now"
# The drop-in cache off writes is excused with exactly its content, and flagged with any other.
mkdir -p "$work/etc/containers/systemd/users/halogen.container.d"
printf '%s\n' '# Written by sudo halos cache off; removed by cache on.' '[Container]' 'Volume=/srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev' \
  > "$work/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf"
echo off > "$work/configs/prompt-cache"
/usr/bin/rm -f "$work/etc/containers/systemd/users/970/halogen.container.d/20-records.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS config-files:'
echo 'Volume=/srv/configs:/models/.prompt-cache' > "$work/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: .*15-prompt-cache.conf \\(not what halos cache off writes\\)"
/usr/bin/rm "$work/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf" "$work/configs/prompt-cache"
# The drop-in web-search writes, bundled or external: exactly its content, else flagged.
wsd="$work/etc/containers/systemd/users/970/halogen.container.d/30-web-search.conf"
for u in halos-search.service halos-search-relay.service; do
  printf '%s\n' '# Written by sudo halos web-search; removed by web-search off.' '[Unit]' "Wants=$u" "After=$u" '[Container]' \
    'Network=halos-search.network:ip=10.89.250.3' 'Sysctl=net.ipv6.conf.eth1.disable_ipv6=1' > "$wsd"
  "$selftest" > "$work/out" 2>&1 || true; expect '^PASS config-files:'
done
echo 'Volume=/:/host' >> "$wsd"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: .*30-web-search.conf \\(not what halos web-search writes"
/usr/bin/rm "$wsd"
# A file is excused by its full path only: the same name elsewhere, and auditd plugins, are flagged.
/usr/bin/rm -f "$work/etc/containers/systemd/users/970/halogen.container.d/20-records.conf"
mkdir -p "$work/etc/containers/systemd/users/halogen.container.d" "$work/etc/audit/plugins.d"
echo 'Volume=/:/host' > "$work/etc/containers/systemd/users/halogen.container.d/20-records.conf"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: files halOS didn't put there .*/etc/containers/systemd/users/halogen.container.d/20-records.conf"
/usr/bin/rm "$work/etc/containers/systemd/users/halogen.container.d/20-records.conf"; echo 'path = /tmp/x' > "$work/etc/audit/plugins.d/x.conf"
"$selftest" > "$work/out" 2>&1 || true; expect "^WARN config-files: files halOS didn't put there .*/etc/audit/plugins.d/x.conf"
rm -r "$work/etc/audit" "$work/usretc/audit" "$work/etc/containers/systemd" "$work/usretc/containers/systemd"
HALOS_AUDIT_MIN_FREE_MB=99999999 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN audit: only [0-9]+ MB free'
HALOS_LOG_MIN_FREE_MB=999999999 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN logs: only'
"$selftest" > "$work/out" 2>&1 || true
expect '^PASS scratch: '
FAKE_VARTMP=tmpfs "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL scratch: .*in memory'
FAKE_STATE=inactive "$selftest" > "$work/out" 2>&1 || true; refuse '^(PASS|FAIL|WARN) scratch:'
# Halogen's network has no route out (#120): a connection from its container fails at once.
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-out: .*no route out'
FAKE_NETOUT="ENETUNREACH EAFNOSUPPORT EAFNOSUPPORT" "$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-out: '
FAKE_NETOUT="ECONNREFUSED ENETUNREACH EPERM" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-out: .*route out'
FAKE_NETOUT="ENETUNREACH timeout EPERM" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-out: '
FAKE_NETOUT="ENETUNREACH open vsock" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-out: '
FAKE_NETOUT="ENETUNREACH ENETUNREACH vsock" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN network-out: .*vsock'
FAKE_NETOUT="ENETUNREACH ENETUNREACH" "$selftest" > "$work/out" 2>&1 || true; expect "^WARN network-out: couldn't check"
FAKE_NETOUT="" "$selftest" > "$work/out" 2>&1 || true; expect "^WARN network-out: couldn't check"
FAKE_NETOUT="EHOSTUNREACH EHOSTUNREACH EPERM" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-out: '
FAKE_NETOUT="ENETUNREACH EADDRNOTAVAIL EACCES" "$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-out: '
# The container check also starts one on an internal network with a published port.
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-port: '
FAKE_CC=3 "$selftest" > "$work/out" 2>&1 || true; expect '^PASS container-start: '; expect "^FAIL network-port: .*doesn't work"
FAKE_CC=1 "$selftest" > "$work/out" 2>&1 || true; refuse '^PASS network-port: '
# The same from outside: the container's networks and the network's definition.
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-config: '
FAKE_NETCFG="true false false 0 gw:" "$selftest" > "$work/out" 2>&1 || true; expect '^PASS network-config: '
FAKE_NETS="halogen-internal podman " "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-config: '
FAKE_NETCFG="false false false 0 gw:10.89.0.1" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-config: '
FAKE_NETCFG="true false false 1 gw:<nil>" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-config: '
FAKE_NETCFG="" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-config: '
FAKE_STATE=inactive "$selftest" > "$work/out" 2>&1 || true; refuse '^(PASS|FAIL|WARN) network-(out|config):'
# Request records on (#107): Halogen's own counts from /health, or a warning when it has none.
: > "$work/20-records.conf"
FAKE_HEALTH='{"request_records":{"written":3,"dropped_cap":0}}' "$selftest" > "$work/out" 2>&1 || true
expect '^PASS records: on, .* Halogen reports \{"written":3,"dropped_cap":0\}'
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN records: on, but Halogen.s /health'
FAKE_UNIT='ExecStart=podman run x' FAKE_HEALTH='{"request_records":{"written":3}}' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN records: on, but Halogen's service doesn't mount"
rm "$work/20-records.conf"
# Off, but Halogen still records (an off cut short before the restart).
FAKE_HEALTH='{"request_records":{"written":3}}' "$selftest" > "$work/out" 2>&1 || true; expect '^WARN records: off, but Halogen still keeps records'
ok "request records: off, on with Halogen's counts, and a mount or state that doesn't match"

# Web search (halos web-search): off; on, with the search answering here and from Halogen's
# container, and Halogen's networks as made; then each half missing.
"$selftest" > "$work/out" 2>&1 || true; expect '^INFO web-search: off'
su='ExecStart=podman run --network halogen-internal --network halos-search:ip=10.89.250.3 x'
: > "$work/30-web-search.conf"; printf 'HALOS_WEB_SEARCH=bundled\n' > "$work/web-search.env"
FAKE_UNIT="$su" FAKE_NETS="halogen-internal halos-search " "$selftest" > "$work/out" 2>&1 || true
expect '^PASS web-search: on \(SearXNG on this machine\): it answers, also from Halogen.s container'
expect '^PASS network-config: .*halos-search'
FAKE_UNIT="$su" "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL network-config: '
FAKE_UNIT="$su" FAKE_NETS="halogen-internal halos-search " FAKE_SNETCFG="false true false 0 gw:10.89.250.1" "$selftest" > "$work/out" 2>&1 || true
expect '^FAIL network-config: '
FAKE_NETS="halogen-internal halos-search " "$selftest" > "$work/out" 2>&1 || true; expect "^WARN web-search: .*isn't on the search network"
FAKE_UNIT="$su" FAKE_SISO=true "$selftest" > "$work/out" 2>&1 || true; expect "^WARN web-search: .*isn't isolate=strict \\(true\\)"
FAKE_UNIT="$su" FAKE_SV6='1 0' "$selftest" > "$work/out" 2>&1 || true; expect "^WARN web-search: .*keeps IPv6 on a network link \\(10\\)"
FAKE_UNIT="$su" FAKE_SV6='' "$selftest" > "$work/out" 2>&1 || true; expect '^PASS web-search: on \(SearXNG'
FAKE_UNIT="$su" FAKE_SSTATE=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN web-search: .*halos-search.service is failed'
FAKE_UNIT="$su" FAKE_SDOWN=1 "$selftest" > "$work/out" 2>&1 || true; expect "^WARN web-search: .*doesn't answer"
FAKE_UNIT="$su" FAKE_SINSIDE=URLError "$selftest" > "$work/out" 2>&1 || true; expect "^WARN web-search: .*not from Halogen.s container \\(URLError\\)"
FAKE_UNIT="$su" FAKE_STATE=inactive "$selftest" > "$work/out" 2>&1 || true; expect "^INFO web-search: on .*Halogen isn't running"
printf 'HALOS_WEB_SEARCH=external\nHALOS_SEARCH_UPSTREAM=https://search.example.com\nHALOS_SEARCH_PATH=/searx\n' > "$work/web-search.env"
: > "$work/curl.log"; FAKE_UNIT="$su" "$selftest" > "$work/out" 2>&1 || true; expect '^PASS web-search: on \(your own SearXNG, through the relay\)'
grep -q '127.0.0.1:18730/searx/healthz' "$work/curl.log" || { echo "the relay's health was asked without the path" >&2; exit 1; }
refuse 'search.example.com'
printf 'HALOS_WEB_SEARCH=\n' > "$work/web-search.env"
FAKE_UNIT="$su" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN web-search: .*names no mode'
/usr/bin/rm -f "$work/30-web-search.conf" "$work/web-search.env"
ok "web search: off, on with the search answering here and in Halogen's container, and each half missing"
FAKE_ENG=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine: .*journalctl -u halos-engine'
refuse '^(PASS|WARN|INFO) engine-(filter|nodump)'
/usr/bin/touch -d "1 minute ago" "$HALOS_ENGINE_SNAPSHOT"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine: running, but its snapshot isn.t fresh'
/usr/bin/touch "$HALOS_ENGINE_SNAPSHOT"
HALOS_ENGINE_SNAPSHOT="$work/nonexistent" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine: running, but'
FAKE_ENG_IPIN=0 "$selftest" > "$work/out" 2>&1 || true; expect '^INFO engine-filter: no answer'
for ipin in '' '[not set]' 18446744073709551615; do
  FAKE_ENG_IPIN="$ipin" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine-filter: .*isn.t active'
done
FAKE_ENG_DENY='' "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine-filter: .*isn.t active'
FAKE_ENG_DUMP_UID=61234 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine-nodump: .*dumpable.*restart halos-engine'
FAKE_ENG_PID=0 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN engine-nodump:'
ok "the selftest checks the engine collector writes, its address filter is on and that it isn't dumpable"

# The day's file is made again just before: a run that crosses midnight UTC would look for the new day's.
hist_today() { local d; d="$(/usr/bin/date -u +%F)"; : > "$HALOS_HISTORY_DIR/raw-$d.csv"; /usr/bin/ln -sfn "$HALOS_HISTORY_DIR/raw-$d.csv" "$work/history-link/raw-$d.csv"; }
hist_today; "$selftest" > "$work/out" 2>&1 || true; expect '^PASS history: .*30 days'
FAKE_HIST=inactive "$selftest" > "$work/out" 2>&1 || true; expect '^WARN history: halos-history.service is inactive'
HALOS_HISTORY_DIR="$work/history-empty" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN history: .*saved nothing today'
hist_today; HALOS_HISTORY_DIR="$work/history-link" "$selftest" > "$work/out" 2>&1 || true; expect '^WARN history: .*saved nothing today'
ok "the selftest says whether the console's history is saved"

HALOS_API_SOCK=/nonexistent "$selftest" > "$work/out" 2>&1 || true; expect "^WARN halosd: halosd.socket is active but"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS halosd: '
HALOS_API_SOCK="$work/api-open.sock" "$selftest" > "$work/out" 2>&1 || true; expect "^WARN halosd: .*isn't a socket only root"
FAKE_HALOSD=inactive "$selftest" > "$work/out" 2>&1 || true; expect '^WARN halosd: halosd.socket is inactive'
ok "the selftest says whether halosd's socket is there for root only"
HALOS_REMOTE_FLAG="$work/remote-access" "$selftest" > "$work/out" 2>&1 || true; expect '^INFO remote-access: off'
: > "$work/remote-access"; export HALOS_REMOTE_FLAG="$work/remote-access"
FAKE_RSOCK=inactive "$selftest" > "$work/out" 2>&1 || true; expect '^WARN remote-access: on, but halosd-remote.socket is inactive'
HALOS_API_DIR="$work/api-none" "$selftest" > "$work/out" 2>&1 || true; expect '^INFO remote-access: on .*first laptop'
/usr/bin/mkdir -p "$work/api"; /usr/bin/chmod 700 "$work/api"; printf '[{"name": "mac"}, {"name": "pc"}]\n' > "$work/api/clients.json"
HALOS_API_DIR="$work/api" "$selftest" > "$work/out" 2>&1 || true; expect '^PASS remote-access: on .*2 laptop'
/usr/bin/chmod 755 "$work/api"
HALOS_API_DIR="$work/api" "$selftest" > "$work/out" 2>&1 || true; expect "^WARN remote-access: on, but .*0700"
unset HALOS_REMOTE_FLAG
ok "the selftest says whether remote access is on and its folder root's alone"

"$selftest" > "$work/out" 2>&1 || true; expect '^PASS kiosk: the display shows the console'
FAKE_KIOSK=failed "$selftest" > "$work/out" 2>&1 || true; expect '^WARN kiosk: halos-kiosk.service is failed'
/usr/bin/cp "$work/cmdline" "$work/cmdline.keep"; echo "BOOT_IMAGE=x halos.recovery" >> "$work/cmdline"
FAKE_KIOSK=inactive "$selftest" > "$work/out" 2>&1 || true; expect '^INFO kiosk: a recovery boot'
/usr/bin/cp "$work/cmdline.keep" "$work/cmdline"
ok "the selftest says whether the display shows the console"

# The recovery boot and lockdown (phase 5).
"$selftest" > "$work/out" 2>&1 || true; expect '^INFO recovery: off'; expect '^INFO lockdown: off'
: > "$work/lockdown"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL lockdown: on, but the recovery boot'
/usr/bin/mkdir -p "$work/boot/grub2" "$work/boot/loader/entries"
echo 'GRUB2_PASSWORD=grub.pbkdf2.sha512.100000.AB.CD' > "$work/boot/grub2/user.cfg"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN recovery: a boot menu password, but no recovery entry'
/usr/bin/cp "$repo/files/usr/share/halos/grub/custom.cfg" "$work/boot/grub2/custom.cfg"
printf 'title x\noptions root=UUID=1 rw ostree=/ostree/boot.1/x\n' > "$work/boot/loader/entries/ostree-2.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN recovery: password and entry set, but no boot entry'
printf 'title y\noptions root=UUID=1 rw $halos_recovery ostree=/ostree/boot.1/y\n' > "$work/boot/loader/entries/ostree-1.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS recovery: .*1 of 2 boot entries'; expect '^PASS lockdown: on'
FAKE_SSHD=active "$selftest" > "$work/out" 2>&1 || true; expect '^WARN lockdown: on, but sshd still runs'
/usr/bin/rm "$work/lockdown"
/usr/bin/mkdir -p "$work/boot/grub2"; printf '# GRUB Environment Block\n' > "$work/boot/grub2/grubenv"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS recovery-switch: not set'
printf '# GRUB Environment Block\nhalos_recovery=halos.recovery systemd.setenv=SYSTEMD_SULOGIN_FORCE=1\n' > "$work/boot/grub2/grubenv"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN recovery-switch: set: the next boot is a recovery boot'
printf '# GRUB Environment Block\nhalos_recovery=halos.recovery init=/bin/sh\n' > "$work/boot/grub2/grubenv"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL recovery-switch: .*other kernel arguments'
printf '# GRUB Environment Block\nhalos_recovery=\nhalos_recovery=init=/bin/sh\n' > "$work/boot/grub2/grubenv"
"$selftest" > "$work/out" 2>&1 || true; expect '^FAIL recovery-switch: .*more than once'
/usr/bin/rm "$work/boot/grub2/grubenv"
ok "the selftest says whether the recovery boot is set up and lockdown on, and checks GRUB's saved switch"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS debug-shell: off'
FAKE_DEBUG_EN=enabled "$selftest" > "$work/out" 2>&1 || true; expect '^WARN debug-shell: enabled for the next boot'
FAKE_DEBUG=active "$selftest" > "$work/out" 2>&1 || true; expect '^WARN debug-shell: .* is on'
echo "BOOT_IMAGE=x systemd.debug_shell=/dev/tty9" >> "$work/cmdline"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN debug-shell: .* is on'
/usr/bin/cp "$work/cmdline.keep" "$work/cmdline"; echo "BOOT_IMAGE=x systemd.debug_shell=off" >> "$work/cmdline"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS debug-shell: off'
/usr/bin/cp "$work/cmdline.keep" "$work/cmdline"
ok "the selftest warns about systemd's debug shell"
FAKE_PROXY=failed "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL proxy: .*nothing answers on 8731'
ok "the selftest fails when Caddy (halos-proxy) isn't running"
"$selftest" > "$work/out" 2>&1 || true; expect '^INFO https: off'
FAKE_HTTPS=self-signed "$selftest" > "$work/out" 2>&1 || true; expect '^PASS https: on, self-signed; authority.s fingerprint AB:CD:EF'
refuse 'https-names'
FAKE_HTTPS=self-signed FAKE_CA=none "$selftest" > "$work/out" 2>&1 || true; expect '^WARN https: .*hasn.t made its authority'
FAKE_HTTPS=self-signed FAKE_UNCOVERED=192.168.1.20 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN https-names: not covered by the certificate yet: 192.168.1.20'
FAKE_HTTPS=custom "$selftest" > "$work/out" 2>&1 || true; expect '^PASS https: on, with your certificate for CN=box.example'
FAKE_HTTPS=custom FAKE_EXPIRES=soon "$selftest" > "$work/out" 2>&1 || true; expect '^WARN https: your certificate .* within 14 days'
FAKE_HTTPS=custom FAKE_EXPIRES=ended "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL https: your certificate .* ended'
FAKE_HTTPS=invalid "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL https: .*isn.t off, self-signed, custom or letsencrypt'
# Let's Encrypt: checked by name, against the system's trust store (no -k, no --cacert).
: > "$work/curl.log"
FAKE_HTTPS=letsencrypt "$selftest" > "$work/out" 2>&1 || true; expect '^PASS https: on, Let.s Encrypt for halos.example.com \(DNS: cloudflare\)'
grep -q -- '--resolve halos.example.com:8731:127.0.0.1 .*https://halos.example.com:8731/health' "$work/curl.log" || { echo "the Let's Encrypt check didn't ask by name" >&2; exit 1; }
if grep 'https://halos.example.com:8731/health' "$work/curl.log" | grep -q -e ' -k ' -e cacert; then echo "the Let's Encrypt check didn't use the system's trust store" >&2; exit 1; fi
FAKE_HTTPS=letsencrypt FAKE_STAGING=yes "$selftest" > "$work/out" 2>&1 || true; expect '^WARN https: .*staging'
FAKE_HTTPS=letsencrypt FAKE_UNTIL=none "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL https: .*serves no certificate'
FAKE_HTTPS=letsencrypt FAKE_EXPIRES=soon "$selftest" > "$work/out" 2>&1 || true; expect '^WARN https: .*renewing is failing'
FAKE_HTTPS=letsencrypt FAKE_EXPIRES=ended "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL https: .*renewing failed'
ok "the selftest names the HTTPS mode, checks Caddy answers in it, and warns of a missing authority, an uncovered address or an ending certificate"
"$selftest" > "$work/out" 2>&1 || true
expect '^INFO weights: last downloaded from weights commit 8ef7ad828f7f'
# An upgraded machine (Halogen 0.20.6) has the draft head from the new pin beside v2 from the old:
# the newest record is the one shown; after 0.20.7 the -ht4 draft head's.
printf 'bd9765dfc69d2ae86eea8f00a5bd93a405c2ad7a\n' > "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download/qwen38-flash-next-drafter-r2.hgn.metadata"
"$selftest" > "$work/out" 2>&1 || true
expect '^INFO weights: last downloaded from weights commit bd9765dfc69d'
printf '05ec74b75cd68c4d6486d15825f2fc73b2ffe304\n' > "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download/qwen38-flash-next-drafter-r2-ht4.hgn.metadata"
"$selftest" > "$work/out" 2>&1 || true
expect '^INFO weights: last downloaded from weights commit 05ec74b75cd6'
rm "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download/qwen38-flash-next-drafter-r2.hgn.metadata" "$work/models/flash/qwen3.8-flash-next/.cache/huggingface/download/qwen38-flash-next-drafter-r2-ht4.hgn.metadata"
if ! { grep -q "runuser -u halogen -- cat $work/configs/api-key" "$work/runuser.log" &&
       grep -q "runuser -u halogen -- head -n 1 $work/models/flash/qwen3.8-flash-next/.cache" "$work/runuser.log"; }; then
  echo "the API key or weights record was read as root" >&2; exit 1
fi
ok "a healthy NPU machine passes every check, reading the halogen user's files as halogen"

# The API key switch (sudo halos api-key on|off): on and refused without the key passes; on
# and answered without it fails; off warns, and says so when Halogen didn't restart yet.
FAKE_NOKEY_CODE=200 "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL api-key: on, but Halogen answers without the key'
/usr/bin/touch "$work/api-key-off"
FAKE_NOKEY_CODE=200 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN api-key: off: anyone who can reach port 8731'
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN api-key: off, but Halogen still asks for the key'
FAKE_STATE=inactive "$selftest" > "$work/out" 2>&1 || true; expect '^WARN api-key: off: .*once Halogen runs'
# Off beside web search: render-config keeps the key, so a 401 warns and a 200 fails.
: > "$work/30-web-search.conf"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN api-key: off was asked, but web search is on'
FAKE_NOKEY_CODE=200 "$selftest" > "$work/out" 2>&1 || true; expect '^FAIL api-key: off while web search is on'
/usr/bin/rm -f "$work/30-web-search.conf"
rm "$work/api-key-off"
FAKE_STATE=inactive "$selftest" > "$work/out" 2>&1 || true; refuse 'api-key:'
ok "the selftest checks that Halogen asks for the key as chosen"

refuse 'SECRET-KEY-MARKER|SECRET-TOKEN-MARKER'
if grep -q 'SECRET-KEY-MARKER' "$work/curl.log"; then echo "the API key was on a command line" >&2; exit 1; fi
ok "the API key and HF token never appear in the report or on a command line"

FAKE_BUILT=2020-01-01T00:00:00Z "$selftest" > "$work/out" 2>&1 || true
expect '^WARN image-age: this image was built [0-9]+ days ago; .*sudo halos upgrade'
FAKE_BUILT="$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$selftest" > "$work/out" 2>&1 || true
expect '^PASS image-age: this image was built 0 days ago'
FAKE_BUILT=2020-01-01T00:00:00Z FAKE_FOLLOWS=ghcr.io/n4berius/halos-flash:v0.22.2-2-alpha "$selftest" > "$work/out" 2>&1 || true
expect '^INFO image-age: .*pinned to it; .*sudo halos switch stable'
FAKE_FOLLOWS=ghcr.io/n4berius/halos-flash:linux-next "$selftest" > "$work/out" 2>&1 || true
expect '^WARN channel: linux-next has merged'
FAKE_SIG=insecure "$selftest" > "$work/out" 2>&1 || true
expect "^WARN image-signatures: updates aren't checked.*halos upgrade"
FAKE_FOLLOWS=ghcr.io/someone/halos-flash:stable "$selftest" > "$work/out" 2>&1 || true
expect "^WARN image-signatures: this machine follows an image that isn't halOS's"
echo '{"default":[{"type":"insecureAcceptAnything"}]}' > "$work/policy.json"
HALOS_POLICY="$work/policy.json" "$selftest" > "$work/out" 2>&1 || true
expect '^WARN image-signatures:.*/usr/etc/containers/policy.json'
echo '# changed' >> "$work/etc/pki/containers/halos-flash.pub"
"$selftest" > "$work/out" 2>&1 || true
expect '^WARN signature-files: changed .*/etc/pki/containers/halos-flash.pub'
/usr/bin/cp "$work/usretc/pki/containers/halos-flash.pub" "$work/etc/pki/containers/"; echo '{}' > "$work/root-policy.json"
"$selftest" > "$work/out" 2>&1 || true
expect '^WARN signature-files: .*root-policy.json replaces'; rm "$work/root-policy.json"
HALOS_USR_ETC="$work/none" "$selftest" > "$work/out" 2>&1 || true; expect '^SKIP signature-files:'
FAKE_VERIFY=124 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ssh-unlock: reading the EFI partition took too long'
ok "an install that doesn't check signatures yet, follows another image, has a changed policy, key or registry file, or a root policy is a warning"
FAKE_SSHU=off "$selftest" > "$work/out" 2>&1 || true
expect '^INFO ssh-unlock: not set up.*halos ssh-unlock on'; refuse '^(WARN|FAIL) ssh-unlock'
FAKE_SSHU='ssh-unlock: no EFI system partition found' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN ssh-unlock:.*no EFI system partition'
FAKE_VERIFY=1 "$selftest" > "$work/out" 2>&1 || true; expect '^WARN ssh-unlock:.*differ from the record'
FAKE_VERIFY=2 "$selftest" > "$work/out" 2>&1 || true; expect '^INFO ssh-unlock:.*ssh-unlock record'
expect '^INFO luks-tang: not set up.*tang-unlock on'
refuse '^WARN luks-(tpm-pcrs|passphrase)'
FAKE_LUKS_JSON='{"keyslots":{"1":{}},"tokens":{"0":{"type":"systemd-tpm2","keyslots":["1"],"tpm2-pcrs":[]}}}' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN luks-tpm-pcrs: .* checks nothing at boot'; expect '^WARN luks-passphrase: .*sudo halos disk-passphrase set'
ok "a TPM key with no PCRs, or a disk with no passphrase (the one-question install before setup), is a warning"
FAKE_NO_TPM=1 FAKE_TANG='on and http://10.0.0.5:7500' "$selftest" > "$work/out" 2>&1 || true
expect '^PASS luks-tang: unlocks at boot when the TPM agrees and a tang server answers \(http://10.0.0.5:7500\); every server answers now'
expect '^INFO luks-tpm: .* no TPM-only unlock: it unlocks from a tang server'; refuse 'halogen-enroll-tpm'
FAKE_TANG='on or http://10.0.0.5:7500 http://down.lan' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN luks-tang: unlocks at boot with the TPM, or else from a tang server; not answering now: http://down.lan$'
FAKE_TANG='on off http://down.lan' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN luks-tang: unlocks at boot when a tang server answers, but no tang server answers now \(http://down.lan\), so the next boot'
FAKE_TANG='on or http://down.lan' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN luks-tang: unlocks at boot with the TPM, or else from a tang server, but no tang server answers now \(http://down.lan\): only the TPM would unlock'
FAKE_TANG='tang-unlock: broken' "$selftest" > "$work/out" 2>&1 || true; expect "^WARN luks-tang: its state couldn't be read"
# The bound key is still the one the server signs with; a server that changed keys can't unlock.
FAKE_TANG='on off http://10.0.0.5:7500' FAKE_TANG_BOUND='http://10.0.0.5:7500 abc' "$selftest" > "$work/out" 2>&1 || true
expect '^PASS luks-tang: unlocks at boot'
FAKE_TANG='on off http://10.0.0.5:7500' FAKE_TANG_BOUND='http://10.0.0.5:7500 xyz' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN luks-tang: .*http://10.0.0.5:7500 no longer signs with the key bound to it'
ok "unlocking from a tang server is shown with whether its servers answer now and still sign with the bound key, offered when not, and a warning when unreadable"
# Without encryption: no ssh-unlock line, unless keys were left on the EFI partition.
FAKE_LSBLK='/dev/nvme0n1p2 xfs' FAKE_SSHU=off "$selftest" > "$work/out" 2>&1 || true
expect '^INFO luks: no encrypted volume'; refuse '^[A-Z]+ ssh-unlock:'
FAKE_LSBLK='/dev/nvme0n1p2 xfs' FAKE_SSHU='on 1' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN ssh-unlock: the disk isn't encrypted, yet SSH unlock keys"
ok "unlocking over SSH is shown when set up, offered when not, and a warning when unreadable"

rm "$fake/mokutil"
"$selftest" > "$work/out" 2>&1 || true
expect '^SKIP secure-boot:'; expect '^Summary:'
ok "a missing tool is skipped, and the rest still runs"

echo "public" > "$work/services"
cat > "$work/kernel.log" <<'L'
audit: type=1400 audit(1.2:3): avc:  denied  { map } for  pid=9 comm="halogen" path="/dev/kfd" dev="devtmpfs" scontext=system_u:system_r:container_t:s0 tcontext=system_u:object_r:kfd_device_t:s0 tclass=chr_file
audit: type=1400 audit(1.2:4): avc:  denied  { map } for  pid=9 comm="halogen" path="/dev/kfd" dev="devtmpfs" scontext=system_u:system_r:container_t:s0 tcontext=system_u:object_r:kfd_device_t:s0 tclass=chr_file
audit: type=1400 audit(1.2:5): avc:  denied  { recv } for  saddr=192.168.1.50 src=51234 daddr=192.168.1.10 dest=8731 netif=enp1s0 scontext=system_u:system_r:container_t:s0 tcontext=system_u:object_r:unlabeled_t:s0 tclass=packet
L
if "$selftest" > "$work/out" 2>&1; then echo "failures still exited 0" >&2; exit 1; fi
expect '^FAIL firewall:'; expect '^FAIL selinux-denials: 2 different'; expect 'kfd_device_t'; expect 'tclass=packet'
refuse '192\.168|saddr|path=|pid='
ok "a closed port and SELinux denials fail, each denial once, with no paths or addresses"
echo "halogen" > "$work/services"
# bootc's own SELinux check, as freyja logs it (both transports), is not a denial to report.
cat > "$work/kernel.log" <<'L'
AVC avc:  denied  { mac_admin } for  pid=7684 comm="chcon" capability=33  scontext=system_u:system_r:unconfined_service_t:s0 tcontext=system_u:system_r:unconfined_service_t:s0 tclass=capability2 permissive=0
SELINUX_ERR op=setxattr invalid_context="system_u:object_r:invalid_bootcinstall_testlabel_t:s0"
SYSCALL arch=c000003e syscall=188 success=no exit=-22 comm="chcon" exe="/usr/bin/chcon"
audit: type=1400 audit(1794150732.406:355): avc:  denied  { mac_admin } for  pid=7684 comm="chcon" capability=33  scontext=system_u:system_r:unconfined_service_t:s0 tcontext=system_u:system_r:unconfined_service_t:s0 tclass=capability2 permissive=0
audit: type=1401 audit(1794150732.406:355): op=setxattr invalid_context="system_u:object_r:invalid_bootcinstall_testlabel_t:s0"
L
"$selftest" > "$work/out" 2>&1 || { cat "$work/out" >&2; echo "bootc's SELinux check failed the selftest" >&2; exit 1; }
expect '^PASS selinux-denials'
# The same denial with any other label, or none, still counts.
cat > "$work/kernel.log" <<'L'
AVC avc:  denied  { mac_admin } for  pid=7684 comm="chcon" capability=33  scontext=system_u:system_r:unconfined_service_t:s0 tcontext=system_u:system_r:unconfined_service_t:s0 tclass=capability2 permissive=0
SELINUX_ERR op=setxattr invalid_context="system_u:object_r:something_else_t:s0"
SYSCALL arch=c000003e syscall=188 success=no exit=-22 comm="chcon" exe="/usr/bin/chcon"
PROCTITLE proctitle=x
audit: type=1400 audit(1.2:9): avc:  denied  { mac_admin } for  pid=9 comm="chcon" capability=33  scontext=system_u:system_r:unconfined_service_t:s0 tcontext=system_u:system_r:unconfined_service_t:s0 tclass=capability2 permissive=0
L
if "$selftest" > "$work/out" 2>&1; then echo "a chcon denial without bootc's label passed" >&2; exit 1; fi
expect '^FAIL selinux-denials: 1 different'
# Another chcon denial is still reported when bootc's check follows it, right away or later on.
real='AVC avc:  denied  { mac_admin } for  pid=5 comm="chcon" capability=33  scontext=unconfined_u:unconfined_r:unconfined_t:s0 tcontext=unconfined_u:unconfined_r:unconfined_t:s0 tclass=capability2 permissive=0'
probe='AVC avc:  denied  { mac_admin } for  pid=7684 comm="chcon" capability=33  scontext=system_u:system_r:unconfined_service_t:s0 tcontext=system_u:system_r:unconfined_service_t:s0 tclass=capability2 permissive=0'
err='SELINUX_ERR op=setxattr invalid_context="system_u:object_r:invalid_bootcinstall_testlabel_t:s0"'
printf '%s\n' "$real" 'SYSCALL x' "$probe" "$err" > "$work/kernel.log"
if "$selftest" > "$work/out" 2>&1; then echo "a chcon denial right before bootc's check was hidden" >&2; exit 1; fi
expect '^FAIL selinux-denials: 1 different'; expect 'unconfined_t'
# Past 4 records it is reported, even when a second copy of bootc's error line (the kernel's) follows.
printf '%s\n' "$real" 'SYSCALL x' 'PROCTITLE x' 'BPF x' 'BPF y' 'BPF z' "$probe" "$err" "audit: type=1401 audit(1.2:9): $err" > "$work/kernel.log"
if "$selftest" > "$work/out" 2>&1; then echo "a chcon denial before bootc's check was hidden" >&2; exit 1; fi
expect '^FAIL selinux-denials: 1 different'; expect 'unconfined_t'
ok "bootc's own SELinux check is not reported, other chcon denials are"
rm "$work/kernel.log"

echo 'ath11k_pci: Direct firmware load for ath11k/WCN6855 failed with error -2' > "$work/kernel.log"
"$selftest" > "$work/out" 2>&1 || true
expect '^WARN firmware:'; expect '^ +ath11k/WCN6855$'
ok "missing firmware is reported"
rm "$work/kernel.log"

printf 'HALOGEN_VARIANT=no-npu\n' > "$work/release.env"
echo 'BOOT_IMAGE=x amdgpu.gttsize=126976 ttm.pages_limit=32505856 amd_iommu=off' > "$work/cmdline"
rm "$work/dev/accel/accel0"
"$selftest" > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
expect '^PASS kernel-iommu:.*amd_iommu=off'
refuse 'npu-device|fabric-clock|folder-LFM'
ok "the no-NPU edition expects amd_iommu=off and skips the NPU checks"
refuse 'kernel-next'
# kernel-next's test kernel: a WARN once it is more than three weeks old, INFO before.
printf 'HALOGEN_VARIANT=no-npu\nHALOS_KERNEL=next\nHALOS_KERNEL_BUILT=%s\n' "$(( $(date +%s) - 30 * 86400 ))" > "$work/release.env"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN kernel-next: the test kernel was built 30 days ago'
printf 'HALOGEN_VARIANT=no-npu\nHALOS_KERNEL=next\nHALOS_KERNEL_BUILT=%s\n' "$(( $(date +%s) - 5 * 86400 ))" > "$work/release.env"
"$selftest" > "$work/out" 2>&1 || true; expect '^INFO kernel-next: the test kernel was built 5 days ago'
printf 'HALOGEN_VARIANT=no-npu\nHALOS_KERNEL=next\n' > "$work/release.env"
"$selftest" > "$work/out" 2>&1 || true; expect "^INFO kernel-next: this image doesn't record"
printf 'HALOGEN_VARIANT=no-npu\n' > "$work/release.env"
ok "kernel-next's test kernel is reported, with a warning once it is three weeks old"

f mokutil 'echo "SecureBoot ${FAKE_SB:-enabled}"'
rm "$work/sys/class/drm/card1/device/gpu_busy_percent"
printf 'HALOGEN_VARIANT=npu\n' > "$work/release.env"
echo 'BOOT_IMAGE=x ttm.pages_limit=32505856 iommu=pt amd_iommu=off' > "$work/cmdline"
printf 'MemTotal: 60000000 kB\n' > "$work/meminfo"
echo 'halogen-fabric-clock.service loaded failed failed Hold the clock' > "$work/failed"
if FAKE_SB=disabled FAKE_SELINUX=Permissive FAKE_STATE=inactive FAKE_NOIPV6=1 FAKE_FIREWALL=not-running \
    "$selftest" > "$work/out" 2>&1; then echo "an unhealthy machine passed" >&2; exit 1; fi
for line in 'WARN secure-boot' 'FAIL kernel-amdgpu.gttsize' 'FAIL kernel-iommu-off' 'WARN memory: .*serves Qwen3.8-27B' \
  'FAIL failed-units:.*halogen-fabric-clock' 'WARN selinux' 'FAIL firewall: firewalld is not running' \
  'WARN gpu-sysfs' 'FAIL npu-device' 'FAIL prepare' 'FAIL server' 'WARN api-ipv6'; do
  expect "^$line"
done
ok "an unhealthy machine gets a FAIL or WARN for each problem"
echo 7 > "$work/sys/class/drm/card1/device/gpu_busy_percent"

rm "$work/failed"
for wait in FAKE_JOB=42 FAKE_FETCH=activating; do
  env FAKE_STATE=inactive "$wait" "$selftest" > "$work/out" 2>&1 || true
  expect '^WARN server:.*waiting.*fetch-logs'; refuse '^FAIL (server|api-)'
done
FAKE_STATE=inactive FAKE_JOB='Failed to connect to bus' "$selftest" > "$work/out" 2>&1 || true
expect '^FAIL server:.*halos start'
FAKE_STATE=inactive FAKE_FETCH=failed "$selftest" > "$work/out" 2>&1 || true
expect '^FAIL server:.*download and check step failed.*fetch-logs'
FAKE_STATE=deactivating "$selftest" > "$work/out" 2>&1 || true
expect '^WARN server:.*deactivating'
ok "Halogen waiting for the fetch, or stopping, is a warning; a failed fetch or a stopped Halogen says what to do"

# The Flash checkpoint: named when it is your own, with the way back when Halogen isn't running.
"$selftest" > "$work/out" 2>&1 || true
expect '^INFO flash: serving the official Flash checkpoint'
# No choice on a small machine: memory chose the 27B, or wanted it and it isn't there yet.
FAKE_RENDER=$'halogen-config: the OS sees 62 GiB, less than the 100 GiB the Flash model needs, so Halogen serves qwen3.8-27b (x)\nHALOGEN_CHECKPOINT=/models/flash/qwen3.8-27b/model.hgn' "$selftest" > "$work/out" 2>&1 || true
expect '^INFO flash: chosen by memory: serving qwen3.8-27b \(the OS sees 62 GiB'
FAKE_RENDER=$'halogen-config: the OS sees 62 GiB, less than the 100 GiB the Flash model needs, but qwen3.8-27b isn\'t downloaded yet (sudo halos flash pull 27b); using the official one\nHALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN flash: chosen by memory, but Halogen serves the official one: the OS sees 62 GiB.*isn't downloaded yet"
FAKE_RENDER=$'halogen-config: the OS sees 62 GiB, less than the 100 GiB the Flash model needs, so Halogen serves qwen3.8-27b (x)\nhalogen-config: qwen3.8-27b has not passed Halogen\'s verify; using the official one\nHALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN flash: chosen by memory, but Halogen serves the official one: qwen3.8-27b has not passed"
# Preview models: off, on without its weights, a choice that doesn't fit the drop-in, and on
# while Halogen's service names another image.
expect '^INFO preview: off: Halogen serves its regular models'
FAKE_PREVIEW='flint-int4 flint missing' "$selftest" > "$work/out" 2>&1 || true
expect "^FAIL preview: the preview flint-int4 is on but its weights aren't downloaded and checked.*sudo halos preview pull flint-int4"
FAKE_PREVIEW='' FAKE_PREVIEW_RC=1 "$selftest" > "$work/out" 2>&1 || true
expect "^FAIL preview: the preview choice and Halogen's container don't fit together"
FAKE_PREVIEW='flint-int4 flint ready' "$selftest" > "$work/out" 2>&1 || true
expect "^WARN preview: the preview flint-int4 is on, but Halogen's service doesn't name its image"
expect "^INFO flash: a preview serves"
# The draft head, as Halogen's start since the container's own start names it.
expect '^PASS draft-head: Halogen drafts with the official draft head'
grep -q -- '--since @1700000000 ' "$work/journalctl.log" || { echo "the draft head line wasn't read from this start only" >&2; exit 1; }
FAKE_DRAFT='halogen: overlay /models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn' "$selftest" > "$work/out" 2>&1 || true
expect '^PASS draft-head: '
FAKE_DRAFT='halogen: overlay /models/flash/mine/thirdparty-drafter.hgn' "$selftest" > "$work/out" 2>&1 || true
expect '^INFO draft-head: Halogen drafts with mine/thirdparty-drafter.hgn, a draft head shipped with your checkpoint'
FAKE_DRAFT="halogen: draft head: the checkpoint's own (qwen38-flash-next-drafter-r2-ht4.hgn is not in /models; HALOGEN_DOWNLOAD fetches it)" "$selftest" > "$work/out" 2>&1 || true
expect "^WARN draft-head: Halogen didn't find the official draft head"
FAKE_DRAFT='' "$selftest" > "$work/out" 2>&1 || true
expect "^INFO draft-head: the checkpoint's built-in draft head"
FAKE_SINCE='' "$selftest" > "$work/out" 2>&1 || true
expect "^INFO draft-head: the checkpoint's built-in draft head"
FAKE_DRAFT=$'halogen: draft head \033]0;x\007odd' "$selftest" > "$work/out" 2>&1 || true
if grep -q $'\033' "$work/out"; then echo "the draft head line printed a control character" >&2; exit 1; fi
FAKE_STATE=failed "$selftest" > "$work/out" 2>&1 || true
if grep -q 'draft-head' "$work/out"; then echo "a draft head line while Halogen doesn't run" >&2; exit 1; fi
ok "the draft head line reads Halogen's start, and warns when the official one is missing"
mkdir -p "$work/models/flash/mine"; printf 'repo=someone/Mine-HGN\n' > "$work/models/flash/mine/halos.info"
echo mine > "$work/configs/flash-checkpoint"
export FAKE_RENDER=HALOGEN_CHECKPOINT=/models/flash/mine/model.hgn
"$selftest" > "$work/out" 2>&1 || true
expect '^INFO flash: serving your own Flash checkpoint mine \(someone/Mine-HGN\)'
FAKE_STATE=failed "$selftest" > "$work/out" 2>&1 || true
expect '^WARN flash: .*mine.*sudo halos flash use official'
FAKE_RENDER=$'halogen-config: mine has not passed the check; using the official one\nHALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn' "$selftest" > "$work/out" 2>&1 || true
expect '^WARN flash: you chose your own Flash checkpoint mine, but Halogen serves the official one: mine has not passed'
grep -q "runuser -u halogen -- head -n 1 $work/configs/flash-checkpoint" "$work/runuser.log" || { echo "the choice was read as root" >&2; exit 1; }
rm -r "$work/models/flash" "$work/configs/flash-checkpoint"
"$selftest" > "$work/out" 2>&1 || true
expect '^FAIL folder-flash: '
ok "the Flash folder is checked, and the served checkpoint is named, with the way back when Halogen is down"

# A new install waiting for first-boot setup says so, instead of "waiting for the download".
mkdir -p "$work/state"; : > "$work/state/setup-pending"; : > "$work/state/fetch-stamp"
FAKE_STATE=inactive HALOGEN_STATE_DIR="$work/state" "$selftest" > "$work/out" 2>&1 || true
expect '^WARN server: Halogen waits for first-boot setup: sudo halos setup'
ok "a new install waiting for setup is named in the selftest"

# The firmware power profile: skipped without one, a warning when it differs from the choice.
"$selftest" > "$work/out" 2>&1 || true; expect '^SKIP power-profile'
mkdir -p "$work/sys/firmware/acpi"; echo balanced > "$work/sys/firmware/acpi/platform_profile"
export HALOS_PROFILE_FILE="$work/platform-profile"
"$selftest" > "$work/out" 2>&1 || true; expect '^WARN power-profile: .*balanced, not performance'
echo balanced > "$HALOS_PROFILE_FILE"
"$selftest" > "$work/out" 2>&1 || true; expect '^PASS power-profile'
ok "the power profile is checked against the choice, and skipped where the firmware has none"
