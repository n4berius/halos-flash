#!/bin/bash
# The login screen and SSH status line, against fake systemctl, curl, du, halos and wall.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/models" "$work/run"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
f systemctl 'echo "systemctl $* as=${FAKE_AS:-root} rt=${XDG_RUNTIME_DIR:-}" >> "$FAKE/log"; [ -z "${FAKE_NOBUS:-}" ] || exit 1; echo "${FAKE_FETCH:-inactive}"; echo "${FAKE_SERVER:-inactive}"'
f curl 'echo "curl $*" >> "$FAKE/log"; printf "%s" "${FAKE_HEALTH:-000}"'
f setpriv 'echo "setpriv $*" >> "$FAKE/log"; [ "$1 $2 $3 $4" = "--reuid=970 --regid=970 --clear-groups --" ] || exit 9; shift 4; FAKE_AS=halogen exec "$@"'
f runuser 'echo "runuser $*" >> "$FAKE/log"; exit 9'
# The official files' folder under flash is counted on its own (FAKE_HAVE_OFF).
f du 'case "$*" in *flash/qwen3.8-flash-next*) printf "%s\t%s\n" "${FAKE_HAVE_OFF:-0}" "$*" ;; *flash/qwen3.8-27b*) printf "%s\t%s\n" "${FAKE_HAVE_27:-0}" "$*" ;; *) printf "%s\t%s\n" "${FAKE_HAVE:-0}" "$*" ;; esac'
f df 'printf "Avail\n 900\n"'
f halos 'echo "halos $*" >> "$FAKE/log"; printf "halOS x\nChannel:   edge\nHalogen:   0.19.1 (img)\nImage:     y\nNext boot: no change staged\nRollback:  z\nOld image: built 40 days ago; security fixes arrive only with an update (sudo halos upgrade)\n"'
f agetty 'echo "agetty $*" >> "$FAKE/log"'
f wall 'echo "wall $*" >> "$FAKE/log"'
# A bare host name (as freyja's): the address shown is the IPv4 one; FAKE_FQDN gives a full name.
f hostname 'case "${1:-}" in -I) echo "192.0.2.7 fd00::7 " ;; -f) echo "${FAKE_FQDN:-freyja}" ;; *) echo "${FAKE_HOST:-freyja}" ;; esac'
# The network's DNS knows this machine by its full name (endpoint shows a full name only then).
f resolvectl 'echo "${*: -1}: 192.0.2.7 -- link: enp1s0"'
printf 'HALOS_RELEASE=0.19.1-beta.1\nHALOGEN_VARIANT=npu\n' > "$work/release.env"
echo 'MemTotal:       131072000 kB' > "$work/meminfo"; echo 'MemTotal:       65536000 kB' > "$work/meminfo-small"
export HALOGEN_MEMINFO="$work/meminfo"
mkdir -p "$work/hstate"
export HALOGEN_STATE_DIR="$work/hstate" PATH="$work/bin:$PATH" HALOGEN_RELEASE_FILE="$work/release.env" HALOGEN_MODELS_DIR="$work/models" HALOS_RUN_DIR="$work/run"
HALOS_NAMES_GROUP="$(id -gn)"
export HALOS_MODEL_NAMES="$repo/files/usr/libexec/halogen/model-names" HALOS_NAMES_GROUP
export HALOS_ENDPOINT_HELPER="$repo/files/usr/libexec/halogen/endpoint"
f nmcli 'exit 0'  # no DHCP domain (tests/endpoint.sh covers it)
status="$repo/files/usr/libexec/halogen/login-status"
issue="$work/run/issue.d/50-halos.issue"; motd="$work/run/motd.d/50-halos"
ok() { echo "ok: $*"; }
expect() { grep -qF -- "$2" "$1" || { echo "expected '$2' in $1:" >&2; cat "$1" >&2; exit 1; }; }
run() { : > "$work/log"; "$status" || { echo "login-status failed" >&2; exit 1; }; }

mkdir -p "$work/models/flash/mine"
FAKE_FETCH=activating FAKE_HAVE=50 run
expect "$issue" 'halOS 0.19.1-beta.1 (npu edition) - downloading models 40%'
expect "$work/run/halos/model-names" 'flash mine'
grep -q 'setpriv --reuid=970 --regid=970 --clear-groups -- env -C / find' "$work/log" || { echo "the model names weren't read as halogen" >&2; exit 1; }
grep -q 'setpriv --reuid=970 --regid=970 --clear-groups -- du' "$work/log" || { echo "du ran as root" >&2; exit 1; }
grep -q 'systemctl --user is-active halogen-fetch.service halogen.service as=halogen rt=/run/user/970' "$work/log" || { echo "the service manager was not asked as halogen" >&2; exit 1; }
if grep -qE 'runuser|--machine' "$work/log"; then echo "a login session was opened" >&2; exit 1; fi
grep -q 'agetty --reload' "$work/log" || { echo "the login prompt was not redrawn" >&2; exit 1; }
# The official files' folder counts toward the download, and isn't one of your checkpoints.
mkdir -p "$work/models/flash/qwen3.8-flash-next"
FAKE_FETCH=activating FAKE_HAVE=20 FAKE_HAVE_OFF=30 run
expect "$issue" 'downloading models 40%'
if grep -q 'flash qwen3.8-flash-next' "$work/run/halos/model-names"; then echo "the official folder was offered as a checkpoint name" >&2; exit 1; fi
FAKE_FETCH=activating FAKE_HAVE=50 run
if grep -q agetty "$work/log"; then echo "redrawn though nothing changed" >&2; exit 1; fi
# A machine under 100 GiB downloads Qwen3.8-27B (about 20 GiB), not the Flash model.
HALOGEN_MEMINFO="$work/meminfo-small" FAKE_FETCH=activating FAKE_HAVE=2 FAKE_HAVE_27=8 run
expect "$issue" 'downloading models 50%'
touch "$work/hstate/fetch-stamp"; FAKE_FETCH=activating run
expect "$issue" '- checking models'
FAKE_FETCH=failed run
expect "$issue" 'download failed: sudo halos fetch-logs'
FAKE_SERVER=activating run
expect "$issue" '- starting'
FAKE_SERVER=active FAKE_HEALTH=503 run
expect "$issue" '- starting'
ok "the console line follows the download, the check and the start, and redraws only on a change"

FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$issue" '- ready: http://\4:8731/v1'
expect "$motd" 'ready: http://192.0.2.7:8731/v1'
expect "$motd" 'Channel:   edge'
expect "$motd" 'Old image: built 40 days ago'
expect "$motd" '900 GiB free'
if grep -qE 'Image:' "$motd"; then echo "the SSH message shows more than it should" >&2; exit 1; fi
if grep -q wall "$work/log"; then echo "login-status broadcast with wall (the console shows its own box)" >&2; exit 1; fi
grep -q 'curl .*http://127.0.0.1:18731/health' "$work/log" || { echo "login-status doesn't ask Halogen directly" >&2; exit 1; }
if grep -q 'curl .*:8731/health' "$work/log"; then echo "login-status asks through Caddy (an access-log line every 30 s)" >&2; exit 1; fi
FAKE_SERVER=active FAKE_HEALTH=200 run
if grep -q systemctl "$work/log"; then echo "asked the service manager though Halogen answers" >&2; exit 1; fi
if grep -q "^halos " "$work/log"; then echo "halos version ran again within 10 minutes" >&2; exit 1; fi
ok "ready shows the address on the console and the name over SSH, with no wall"
printf '#!/bin/bash\n[ "$1" = mode ] && echo self-signed\n' > "$work/https"; chmod +x "$work/https"
HALOS_HTTPS_HELPER="$work/https" FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$issue" '- ready: https://\4:8731/v1'
expect "$motd" 'ready: https://192.0.2.7:8731/v1'
ok "with HTTPS on, the address says https://"
# A full name, from the host name or the network's DNS, is shown rather than the address; with
# Let's Encrypt, its public name (the one its certificate covers).
FAKE_HOST=freyja.home.example FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$motd" 'ready: http://freyja.home.example:8731/v1'
FAKE_FQDN=freyja.lan.example FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$motd" 'ready: http://freyja.lan.example:8731/v1'
FAKE_FQDN=freyja.localdomain FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$motd" 'ready: http://192.0.2.7:8731/v1'
printf '#!/bin/bash\ncase "$1" in mode) echo letsencrypt ;; public) echo halos.example.com ;; esac\n' > "$work/https"
HALOS_HTTPS_HELPER="$work/https" FAKE_SERVER=active FAKE_HEALTH=200 run
expect "$motd" 'ready: https://halos.example.com:8731/v1'
ok "the address shown is the Let's Encrypt name, a full name, or the IPv4 address, never a bare host name"

FAKE_SERVER=failed run
expect "$issue" 'stopped: sudo halos logs'
FAKE_SERVER=inactive run
expect "$issue" 'stopped: sudo halos logs'
[ "$(grep -c '^systemctl' "$work/log")" = 1 ] || { echo "not one service-manager call per run" >&2; exit 1; }
FAKE_NOBUS=1 run
expect "$issue" '- starting up'
ok "a stopped or failed Halogen says where to look, with one service-manager call per run"

# What du prints comes from another user's process: only a number is used.
rm -f "$work/hstate/fetch-stamp"
FAKE_FETCH=activating FAKE_HAVE='a[$(touch $FAKE/pwned)]' run
[ ! -e "$work/pwned" ] || { echo "du output ran as a command" >&2; exit 1; }
expect "$issue" 'downloading models 0%'
grep -q "setpriv --reuid=970 --regid=970 --clear-groups -- test -f $work/hstate/fetch-stamp" "$work/log" || { echo "the stamp was checked as root" >&2; exit 1; }
ok "du's output is used only as a number, and the stamp is checked as halogen"

# A new install waits for first-boot setup, and the line says how to do it.
mkdir -p "$work/state"; touch "$work/state/setup-pending"
FAKE_FETCH=activating HALOGEN_STATE_DIR="$work/state" run
expect "$issue" '- waiting for setup: sudo halos setup'
ok "a new install's line says to run setup"

