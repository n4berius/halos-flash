#!/bin/bash
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
# halos ups (src/console/netcmd.go) and its helper (NUT's
# upsmon as a secondary) against a stand-in NUT server on 127.0.0.1, with fake systemctl, upsc
# and id. No root, network or real NUT needed. The command's part needs a halos binary:
# HALOS_BIN (the console's Go test runs it with its test binary), else one built here with go,
# else only the helper's part runs.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
srv=""
cleanup() { [ -z "$srv" ] || kill "$srv" 2> /dev/null || true; rm -rf "$work"; }
trap cleanup EXIT
mkdir -p "$work/bin" "$work/etc" "$work/usretc"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
ok() { echo "ok: $*"; }
has() { grep -qE -- "$1" "$2" || { echo "expected '$1' in $2:" >&2; cat "$2" >&2; exit 1; }; }
hasnt() { if grep -qE -- "$1" "$2"; then echo "did not expect '$1' in $2:" >&2; cat "$2" >&2; exit 1; fi; }

# A NUT server that knows one UPS, "ups", and one account, upsmon with the password below.
cat > "$work/nutd.py" <<'PY'
import socket, sys, threading
s = socket.socket(); s.bind(("127.0.0.1", 0)); s.listen(8)
open(sys.argv[1], "w").write(str(s.getsockname()[1]))
def serve(c):
    f = c.makefile("rb"); user = pw = None
    for raw in f:
        a = raw.decode().split()   # as upsd: words split at spaces (no quotes for these)
        if not a: continue
        open(sys.argv[2], "a").write(a[0] + "\n")
        if a[:2] == ["GET", "VAR"]:
            r = 'VAR ups ups.status "OL CHRG"' if a[2] == "ups" else "ERR UNKNOWN-UPS"
        elif a[0] == "USERNAME": user = a[1]; r = "OK"
        elif a[0] == "PASSWORD": pw = a[1]; r = "OK"
        elif a[0] == "LOGIN": r = "OK" if (user, pw) == ("upsmon", "s3cret.Pw!1") else "ERR ACCESS-DENIED"
        elif a[0] == "LOGOUT": c.sendall(b"OK Goodbye\n"); break
        elif a[:2] == ["LIST", "CLIENT"]:
            if a[2] != "ups": r = "ERR UNKNOWN-UPS"
            else: r = "BEGIN LIST CLIENT ups\nCLIENT ups 127.0.0.1\nCLIENT ups ::1\nCLIENT ups $(id)\nEND LIST CLIENT ups"
        else: r = "ERR UNKNOWN-COMMAND"
        c.sendall((r + "\n").encode())
    c.close()
while True:
    c, _ = s.accept(); threading.Thread(target=serve, args=(c,), daemon=True).start()
PY
python3 -I "$work/nutd.py" "$work/port" "$work/nutd.log" & srv=$!
for _ in $(seq 50); do [ -s "$work/port" ] && break; sleep 0.1; done
port="$(cat "$work/port")"

f id 'if [ "${1:-}" = -u ]; then echo "${FAKE_UID:-0}"; else exec /usr/bin/id "$@"; fi'
f upsmon 'exit 0'
# upsc: the UPS's variables while the stand-in server runs.
f upsc 'echo "upsc $*" >> "$FAKE/log"; case "$1" in ups@*) printf "battery.charge: 97\nbattery.runtime: 2460\nups.status: OL CHRG\033]0;x\007\n" ;; *) echo "Error: Unknown UPS" >&2; exit 1 ;; esac'
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; d="$FAKE/ups-on"
  case "$*" in *"is-enabled nut-monitor"*) [ -e "$d" ] && echo enabled || echo disabled ;;
    *"is-active nut-monitor"*) [ -e "$d" ] && [ -z "${FAKE_UPS_DOWN:-}" ] && echo active || echo inactive ;;
    *"is-enabled nut.target"*) [ -e "$d" ] && echo enabled || echo disabled ;;
    "enable nut-monitor.service nut.target") touch "$d" ;; "restart nut-monitor.service") [ -z "${FAKE_SLOW:-}" ] || { touch "$FAKE/restarting"; /usr/bin/sleep 2; }; [ -z "${FAKE_UPS_DOWN:-}" ] || exit 1 ;;
    "disable --now nut-monitor.service nut.target") rm -f "$d" ;; esac'
f sleep 'exit 0'
# upsmon's connection to the server, once it runs (FAKE_NOCONN: the filter stops it).
f ss '[ -e "$FAKE/ups-on" ] && [ -z "${FAKE_NOCONN:-}" ] && printf "0 0 127.0.0.1:40000 127.0.0.1:3493 users:((\"upsmon\",pid=9,fd=3))\n"; true'
printf '# the package file\nMINSUPPLIES 1\n' > "$work/usretc/upsmon.conf"
cp "$work/usretc/upsmon.conf" "$work/etc/upsmon.conf"
printf 'HALOGEN_IMAGE=img@sha256:1\nHALOGEN_VERSION=0.19.0\nHALOGEN_VARIANT=npu\n' > "$work/release.env"
export PATH="$work/bin:$PATH" HALOGEN_RELEASE_FILE="$work/release.env" HALOS_HISTORY="$work/history" SUDO_USER=owner \
  HALOS_UPS_ETC="$work/etc" HALOS_UPS_USR_ETC="$work/usretc" HALOS_UPS_CONF="$work/etc/upsmon.conf" \
  HALOS_FETCH_AS_ROOT=1
HALOS_UPS_GROUP="$(/usr/bin/id -gn)"; HALOS_UPS_OWNER="$(/usr/bin/id -un)"; export HALOS_UPS_GROUP HALOS_UPS_OWNER
ups="$repo/files/usr/libexec/halogen/ups"; export HALOS_UPS_HELPER="$ups"
pw='s3cret.Pw!1'

# The helper's shapes: names, hosts, IPv6 in brackets, ports; anything else is refused.
[ "$("$ups" check ups@nas.lan upsmon)" = ups@nas.lan:3493 ]
[ "$("$ups" check ups@192.168.1.5:3500 upsmon)" = ups@192.168.1.5:3500 ]
[ "$("$ups" check 'ups@[fd00::5]' upsmon)" = 'ups@[fd00::5]:3493' ]
for bad in 'ups' '@nas' 'u p@nas' 'ups@nas lan' 'ups@nas:0' 'ups@nas:70000' 'ups@[1.2.3.4]' 'ups@-nas' 'ups@nas;id' 'ups@$(id)' "ups@nas"$'\n'"MONITOR x"; do
  if "$ups" check "$bad" upsmon > /dev/null 2>&1; then echo "check took: $bad" >&2; exit 1; fi
done
for bad in '' 'a b' 'a"b' 'x;y'; do
  if "$ups" check ups@nas "$bad" > /dev/null 2>&1; then echo "check took the user: $bad" >&2; exit 1; fi
done
for bad in '' 'a"b' 'a\b' 'a b' 'a#b' 'a=b' "$(printf 'a\tb')" "$(head -c 129 /dev/zero | tr '\0' x)"; do
  if printf '%s\n' "$bad" | "$ups" write ups@nas upsmon > /dev/null 2>&1; then echo "write took the password: $bad" >&2; exit 1; fi
done
cmp -s "$work/usretc/upsmon.conf" "$work/etc/upsmon.conf" || { echo "a refused write changed upsmon.conf" >&2; exit 1; }
ok "the helper takes only plain UPS names, hosts, ports, users and passwords"

# The probe: the UPS is there, the login works; a wrong UPS, a wrong password, no server.
[ "$(printf '%s\n' "$pw" | "$ups" probe "ups@127.0.0.1:$port" upsmon)" = "ok OL CHRG" ]
has '^LOGOUT$' "$work/nutd.log"
printf '%s\n' "$pw" | "$ups" probe "other@127.0.0.1:$port" upsmon > "$work/out"; has '^err ups ERR UNKNOWN-UPS$' "$work/out"
printf 'wrong\n' | "$ups" probe "ups@127.0.0.1:$port" upsmon > "$work/out"; has '^err login ERR ACCESS-DENIED$' "$work/out"
printf '%s\n' "$pw" | "$ups" probe "ups@127.0.0.1:1" upsmon > "$work/out"; has '^err connect ' "$work/out"
ok "the probe asks for the UPS and logs in, and says what failed"

# The server's list of logins for the UPS (the selftest's ups-login): addresses only.
[ "$("$ups" clients "ups@127.0.0.1:$port")" = "$(printf 'client 127.0.0.1\nclient ::1\nlisted 3')" ]
[ "$("$ups" clients "other@127.0.0.1:$port")" = "err ERR UNKNOWN-UPS" ]
"$ups" clients "ups@127.0.0.1:1" | grep -q '^err ' || { echo "clients didn't say the server is unreachable" >&2; exit 1; }
ok "clients lists the server's logins for the UPS, addresses only"

# Which of the server's addresses upsmon's unit may reach (its IPAddressAllow= list).
[ "$("$ups" reach ups@127.0.0.1)" = "inside 127.0.0.1" ]
[ "$("$ups" reach ups@192.168.1.5)" = "inside 192.168.1.5" ]
[ "$("$ups" reach ups@100.100.1.2)" = "inside 100.100.1.2" ]
[ "$("$ups" reach 'ups@[fd12::5]')" = "inside fd12::5" ]
"$ups" reach 'ups@[::ffff:10.1.2.3]' | grep -qxE 'inside ::ffff:(10\.1\.2\.3|a01:203)' || { echo "reach put a mapped private address outside" >&2; exit 1; }  # Python 3.13 writes the IPv4 form
[ "$("$ups" reach ups@203.0.113.7)" = "outside 203.0.113.7" ]
[ "$("$ups" reach 'ups@[2001:db8::7]')" = "outside 2001:db8::7" ]
"$ups" reach ups@no-such-host.invalid | grep -q '^err ' || { echo "reach didn't say the name is unknown" >&2; exit 1; }
ok "reach tells which of the server's addresses upsmon may connect to"

# halos ups: off at first; on checks before it saves, and asks unless --yes.
if [ -z "${HALOS_BIN:-}" ]; then
  if command -v go > /dev/null && (cd "$repo/src/console" && GOFLAGS=-mod=readonly CGO_ENABLED=0 go build -o "$work/halos" . > "$work/go.log" 2>&1); then
    HALOS_BIN="$work/halos"
  else echo "skip: halos ups (no halos binary: set HALOS_BIN, or run scripts/go-test.sh)"; exit 0; fi
fi
export HALOS_BIN HALOS_FAKE_UID=0 HALOS_UPS_NAP_MS=0
ctl="$HALOS_BIN"
: > "$work/log"; "$ctl" ups > "$work/out"; has '^UPS: off' "$work/out"
if printf 'wrong\n' | "$ctl" ups on "ups@127.0.0.1:$port" --yes > "$work/out" 2>&1; then echo "a wrong password was saved" >&2; exit 1; fi
has "refused upsmon's login" "$work/out"; has 'Nothing changed' "$work/out"; hasnt 'wrong' "$work/out"
if printf '%s\n' "$pw" | "$ctl" ups on "nope@127.0.0.1:$port" --yes > "$work/out" 2>&1; then echo "a missing UPS was saved" >&2; exit 1; fi
has 'no UPS called nope' "$work/out"
if printf '%s\n' "$pw" | "$ctl" ups on "ups@127.0.0.1:1" --yes > "$work/out" 2>&1; then echo "an unreachable server was saved" >&2; exit 1; fi
has "couldn't reach 127.0.0.1:1" "$work/out"; has 'Remote Monitor' "$work/out"
if printf '%s\n' "$pw" | "$ctl" ups on "ups@127.0.0.1:$port" < /dev/null > "$work/out" 2>&1; then echo "took a password without --yes and no terminal" >&2; exit 1; fi
cmp -s "$work/usretc/upsmon.conf" "$work/etc/upsmon.conf" || { echo "a refused ups on changed upsmon.conf" >&2; exit 1; }
hasnt '(enable|restart) nut-monitor' "$work/log"; [ ! -e "$work/history" ] || { echo "history written for refused changes" >&2; exit 1; }
if "$ctl" ups on ups@nas --user 'a b' --yes < /dev/null > /dev/null 2>&1; then echo "took a bad user" >&2; exit 1; fi
if "$ctl" ups --user x > /dev/null 2>&1; then echo "--user went with something other than ups on" >&2; exit 1; fi
if "$ctl" ups on ups@nas --reboot --yes < /dev/null > /dev/null 2>&1; then echo "ups took --reboot" >&2; exit 1; fi
ok "ups on saves nothing when the server, the UPS or the login is wrong"

printf '%s\n' "$pw" | "$ctl" ups on "ups@127.0.0.1:$port" --yes > "$work/out"
has 'answers, now OL CHRG, and upsmon may watch it' "$work/out"; has '^UPS on: watching ups@127.0.0.1:' "$work/out"
has "MONITOR ups@127.0.0.1:$port 1 \"upsmon\" \"$pw\" secondary" "$work/etc/upsmon.conf"
has '^SHUTDOWNCMD "/sbin/shutdown -h \+0"$' "$work/etc/upsmon.conf"; hasnt 'POWERDOWNFLAG' "$work/etc/upsmon.conf"
[ "$(stat -c %a "$work/etc/upsmon.conf")" = 640 ] || { echo "upsmon.conf isn't 0640" >&2; exit 1; }
has '^systemctl enable nut-monitor.service nut.target$' "$work/log"; has '^systemctl restart nut-monitor.service$' "$work/log"
has 'ups +off -> on +\(by owner\)' "$work/history"; hasnt 's3cret' "$work/history"; hasnt 's3cret' "$work/out"
[ "$("$ups" target)" = "ups@127.0.0.1:$port" ]
# A file an older release wrote (its first line said halosctl) is still halOS's.
cp "$work/etc/upsmon.conf" "$work/upsmon.keep"
sed -i '1s/sudo halos ups on/sudo halosctl ups on/' "$work/etc/upsmon.conf"
[ "$("$ups" target)" = "ups@127.0.0.1:$port" ] || { echo "an older release's upsmon.conf isn't found" >&2; exit 1; }
cp "$work/upsmon.keep" "$work/etc/upsmon.conf"
"$ctl" ups > "$work/out"; has "^UPS: watching ups@127.0.0.1:$port, upsmon active" "$work/out"
has 'Now: on mains, charging \(OL CHRG\), battery 97%, about 41 min left' "$work/out"
if grep -q $'\033' "$work/out"; then echo "upsc's output passed a control character through" >&2; exit 1; fi
hasnt 's3cret' "$work/out"
ok "ups on writes the secondary's settings (0640, password nowhere else), starts upsmon and shows the UPS"

# A start that fails puts the previous settings back and leaves upsmon off.
cp "$work/etc/upsmon.conf" "$work/before"
if printf '%s\n' "$pw" | FAKE_UPS_DOWN=1 "$ctl" ups on "ups@localhost:$port" --user upsmon --yes > "$work/out" 2>&1; then echo "a failed start passed" >&2; exit 1; fi
has "didn't start.*the old ones are back" "$work/out"
cmp -s "$work/before" "$work/etc/upsmon.conf" || { echo "the old settings weren't put back" >&2; exit 1; }
# upsmon runs but never connects (its address filter, say): the previous settings come back too.
if printf '%s\n' "$pw" | FAKE_NOCONN=1 "$ctl" ups on "ups@localhost:$port" --user upsmon --yes > "$work/out" 2>&1; then echo "a start with no connection passed" >&2; exit 1; fi
has "didn't connect to the server within 20 s, so the settings from before are back" "$work/out"
cmp -s "$work/before" "$work/etc/upsmon.conf" || { echo "the old settings weren't put back after no connection" >&2; exit 1; }
ok "a failed start, or no connection, keeps the previous settings"

# Stopped (TERM, as halosd's time limit or a dropped SSH session) while upsmon restarts: the step
# finishes, then the previous settings come back and it fails; nothing says on.
cp "$work/history" "$work/history.before"; rm -f "$work/restarting"
printf '%s\n' "$pw" | FAKE_SLOW=1 "$ctl" ups on "ups@localhost:$port" --yes > "$work/out" 2>&1 & job=$!
for _ in $(seq 100); do [ -e "$work/restarting" ] && break; /usr/bin/sleep 0.05; done
[ -e "$work/restarting" ] || { echo "the restart never came" >&2; cat "$work/out" >&2; exit 1; }
kill -TERM "$job"; rc=0; wait "$job" || rc=$?
[ "$rc" != 0 ] || { echo "a stopped ups on passed" >&2; cat "$work/out" >&2; exit 1; }
has 'stopped: the settings from before are back' "$work/out"; hasnt 'UPS on: watching' "$work/out"
cmp -s "$work/before" "$work/etc/upsmon.conf" || { echo "a stopped ups on kept the new settings" >&2; exit 1; }
cmp -s "$work/history.before" "$work/history" || { echo "a stopped ups on was recorded" >&2; exit 1; }
[ -z "$(find "$work/etc" -name '.upsmon.conf*')" ] || { echo "a copy of upsmon.conf was left behind" >&2; exit 1; }
ok "a stopped ups on puts the previous settings back and doesn't say on"

# off: stops upsmon and puts the package's file back, so no password is left.
"$ctl" ups off > "$work/out"; has 'password is removed' "$work/out"
cmp -s "$work/usretc/upsmon.conf" "$work/etc/upsmon.conf" || { echo "off left halOS's upsmon.conf" >&2; exit 1; }
has 'ups +on -> off' "$work/history"; [ -z "$("$ups" target)" ]
"$ctl" ups off > "$work/out"; has 'already off' "$work/out"
if printf '%s\n' "$pw" | FAKE_UPS_DOWN=1 "$ctl" ups on "ups@127.0.0.1:$port" --yes > "$work/out" 2>&1; then echo "a failed start passed" >&2; exit 1; fi
has "didn't start, so the settings from before are back" "$work/out"
cmp -s "$work/usretc/upsmon.conf" "$work/etc/upsmon.conf" || { echo "a failed first start left halOS's upsmon.conf" >&2; exit 1; }
[ ! -e "$work/ups-on" ] || { echo "a failed first start left upsmon enabled" >&2; exit 1; }
[ -z "$(find "$work/etc" -name '.upsmon.conf*')" ] || { echo "a copy of upsmon.conf was left behind" >&2; exit 1; }
"$ctl" ups > "$work/out"; has '^UPS: off' "$work/out"
if HALOS_FAKE_UID=1000 "$HALOS_BIN" ups > /dev/null 2>&1; then echo "ran without root" >&2; exit 1; fi
# A link at upsmon.conf is never written through.
ln -sf "$work/elsewhere" "$work/etc/upsmon.conf"
if printf '%s\n' "$pw" | "$ups" write "ups@127.0.0.1:$port" upsmon > /dev/null 2>&1; then echo "wrote through a link" >&2; exit 1; fi
[ ! -e "$work/elsewhere" ] || { echo "the link's target was written" >&2; exit 1; }
ok "ups off removes the password and stops upsmon; a link is never written through"
