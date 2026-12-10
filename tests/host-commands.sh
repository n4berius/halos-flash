#!/bin/bash
# shellcheck disable=SC2016,SC2015 # The fakes expand their variables when they run; fail exits, so A && B || fail is fine.
# halos hostname, timezone and network (src/console/hostcmd.go), against fake hostnamectl,
# timedatectl and nmcli, and a /proc/net of the test's own (route and arp). It needs a halos
# binary: HALOS_BIN (the console's Go test sets it), else one built here with go, else it is
# skipped.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
# shellcheck source=tests/halos-bin.sh
. "$repo/tests/halos-bin.sh"
halos_bin || exit 0
ctl="$HALOS_BIN"
mkdir -p "$work/bin" "$work/net" "$work/zoneinfo/Europe" "$work/etc"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
fail() { echo "FAIL: $*"; [ ! -f "$work/out" ] || cat "$work/out"; exit 1; }
ok() { echo "ok: $*"; }

f hostnamectl 'echo "hostnamectl $*" >> "$FAKE/log"
[ -z "${FAKE_HOSTNAMECTL_FAILS:-}" ] || { echo "Could not set static hostname: $FAKE_HOSTNAMECTL_FAILS" >&2; exit 1; }
[ "$1" = hostname ] && echo "$2" > "$FAKE/hostname"'
f timedatectl 'echo "timedatectl $*" >> "$FAKE/log"
[ -z "${FAKE_TIMEDATECTL_FAILS:-}" ] || [ "$1" != set-timezone ] || { echo "Failed to set time zone: $FAKE_TIMEDATECTL_FAILS" >&2; exit 1; }
case "$1" in
  show) case "$3" in Timezone) cat "$FAKE/tz" ;; NTPSynchronized) echo yes ;; esac ;;
  list-timezones) printf "Europe/Berlin\nEurope/London\nUTC\n" ;;
  set-timezone) echo "$2" > "$FAKE/tz" ;;
esac'
f restorecon 'echo "restorecon $*" >> "$FAKE/log"'
# NetworkManager: one connection on enp1s0, its settings in $FAKE/nm (key=value). connection up
# makes the gateway answer (a complete ARP entry) unless FAKE_NO_GW is set, and writes the route.
f nmcli 'echo "nmcli $*" >> "$FAKE/log"
shift 3  # --terse --wait 30
get() { sed -n "s/^$1=//p" "$FAKE/nm"; }
case "$*" in
  "-f DEVICE,UUID connection show --active") echo "lo:00000000-0000-0000-0000-000000000000"; echo "enp1s0:1b2c3d4e-0000-4000-8000-123456789abc" ;;
  "-f DEVICE,TYPE device") echo "enp1s0:ethernet"; echo "lo:loopback" ;;
  "-g IP4.ADDRESS device show enp1s0") get addr_now ;;
  "-g IP4.GATEWAY device show enp1s0") get gw_now ;;
  "-g IP4.DNS device show enp1s0") get dns_now | sed "s/,/ | /g" ;;
  "-g connection.type,ipv4.method,ipv4.addresses,ipv4.gateway,ipv4.dns,ipv4.ignore-auto-dns,ipv4.dad-timeout connection show 1b2c3d4e-0000-4000-8000-123456789abc")
    [ -z "${FAKE_READ_FAILS:-}" ] || exit 8
    echo "${FAKE_TYPE:-802-3-ethernet}"; for k in method addresses gateway dns ignore-auto-dns dad-timeout; do get "$k"; done ;;
  "connection modify "*)
    [ -z "${FAKE_MODIFY_FAILS:-}" ] || { echo "Error: invalid IPv4 address" >&2; exit 1; }
    shift 2; temp=; [ "$1" != --temporary ] || { temp=1; shift; }
    [ "$1" = 1b2c3d4e-0000-4000-8000-123456789abc ] || exit 9
    shift
    case "$*" in *ipv4.dns*:*) echo "Error: invalid IPv4 address" >&2; exit 1 ;; esac
    while [ $# -ge 2 ]; do k="${1#ipv4.}"; grep -v "^$k=" "$FAKE/nm" > "$FAKE/nm.t" || true; echo "$k=$2" >> "$FAKE/nm.t"; mv "$FAKE/nm.t" "$FAKE/nm"; shift 2; done
    [ -n "$temp" ] || cp "$FAKE/nm" "$FAKE/nm.saved" ;;
  "connection up 1b2c3d4e-0000-4000-8000-123456789abc")
    m="$(get method)"
    if [ -n "${FAKE_UP_FAILS:-}" ] && [ "$m" = manual ] && [ "$(get addresses)" = "$FAKE_UP_FAILS" ]; then echo "Error: activation failed" >&2; exit 4; fi
    if [ "$m" = manual ]; then g="$(get gateway)"; a="$(get addresses)"; else g=192.0.2.1; a=192.0.2.50/24; fi
    if [ "$m" = auto ] && [ -n "${FAKE_NO_DHCP:-}" ]; then printf "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" > "$FAKE/net/route"; exit 0; fi
    grep -v "^addr_now=\|^gw_now=" "$FAKE/nm" > "$FAKE/nm.t" || true; printf "addr_now=%s\ngw_now=%s\n" "$a" "$g" >> "$FAKE/nm.t"; mv "$FAKE/nm.t" "$FAKE/nm"
    hex="$(printf "%02X" $(echo "$g" | tr . " " | awk "{print \$4, \$3, \$2, \$1}"))"
    printf "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\nenp1s0\t00000000\t%s\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" "$hex" > "$FAKE/net/route"
    flags=0x2; [ -z "${FAKE_NO_GW:-}" ] || { [ "$m" = manual ] && flags=0x0; }
    printf "IP address       HW type     Flags       HW address            Mask     Device\n%s 0x1 %s 52:54:00:12:34:56 * enp1s0\n" "$g" "$flags" > "$FAKE/net/arp" ;;
  *) echo "nmcli fake: unexpected $*" >&2; exit 9 ;;
esac'
# ip -4 neigh flush to <gateway> dev <dev>: drops the gateway's entry, and the next ARP answer
# fills it again unless FAKE_STALE says the entry was only left from before (nobody answers now).
f ip 'echo "ip $*" >> "$FAKE/log"
[ -z "${FAKE_IP_FAILS:-}" ] || { echo "Cannot send dump request" >&2; exit 1; }
[ "$1 $2 $3 $4 $6 $7" = "-4 neigh flush to dev enp1s0" ] || exit 9
[ -z "${FAKE_STALE:-}" ] || sed -i "s/ 0x2 / 0x0 /" "$FAKE/net/arp"'
reset_nm() {
  printf 'method=auto\naddresses=\ngateway=\ndns=\nignore-auto-dns=no\ndad-timeout=-1\naddr_now=192.0.2.50/24\ngw_now=192.0.2.1\ndns_now=192.0.2.1\n' > "$work/nm"
  printf 'Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\nenp1s0\t00000000\t010200C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n' > "$work/net/route"
  : > "$work/net/arp"; : > "$work/log"
}
echo old-name > "$work/hostname"; echo UTC > "$work/tz"; printf 'TZif2' > "$work/zoneinfo/Europe/Berlin"; printf 'TZif2' > "$work/zoneinfo/UTC"; echo '# leap seconds' > "$work/zoneinfo/leapseconds"
export PATH="$work/bin:$PATH" HALOS_HISTORY="$work/history" SUDO_USER=owner \
  HALOS_HOSTNAME_FILE="$work/hostname" HALOS_ZONEINFO="$work/zoneinfo" HALOS_LOCALTIME="$work/etc/localtime" HALOS_PROC_NET="$work/net" HALOS_NET_WAIT_MS=300
reset_nm

# --- hostname ---
"$ctl" hostname > "$work/out" && grep -q '^Host name: old-name' "$work/out" || fail "hostname shows the name"
"$ctl" hostname AI-Box > "$work/out" && [ "$(cat "$work/hostname")" = ai-box ] || fail "hostname sets a lower-case name"
grep -q 'hostname  old-name -> ai-box  (by owner)' "$work/history" || fail "hostname is in the history"
"$ctl" hostname ai-box > "$work/out" && grep -q 'Already ai-box' "$work/out" || fail "the same name changes nothing"
for bad in -ai ai- 'a b' 'a_b' 10.0.0.5 localhost "$(printf 'a%.0s' {1..64})" 'ai..lan' '$(id)'; do
  if "$ctl" hostname "$bad" > "$work/out" 2>&1; then fail "hostname took $bad"; fi
done
[ "$(cat "$work/hostname")" = ai-box ] || fail "a refused name changed nothing"
# Names of the servers halOS talks to, and names other machines look up on their own.
printf '# halOS: written by sudo halos ups on (halOS).\nMONITOR ups@nas.lan.example:3493 1 upsmon "x" secondary\n' > "$work/upsmon.conf"
printf 'http://tang1.lan.example:7500 abc\nhttp://192.0.2.9 def\n' > "$work/tang.keys"
printf 'HALOS_SEARCH_UPSTREAM=https://Search.Lan.Example\n' > "$work/search.env"
export HALOS_UPS_CONF="$work/upsmon.conf" HALOS_TANG_RECORD="$work/tang.keys" HALOS_SEARCH_CONF="$work/search.env"
for bad in nas nas.lan.example nas.other.example tang1 search wpad wpad.lan.example isatap; do
  if "$ctl" hostname "$bad" > "$work/out" 2>&1; then fail "hostname took $bad"; fi
done
"$ctl" hostname nas > "$work/out" 2>&1 || true; grep -q "the UPS's NUT server (nas.lan.example)" "$work/out" || fail "it names the server"
"$ctl" hostname wpad > "$work/out" 2>&1 || true; grep -q "proxy settings" "$work/out" || fail "it says why wpad is refused"
"$ctl" hostname 192 > "$work/out" 2>&1 && fail "a digits-only name passes"
"$ctl" hostname nas2 > "$work/out" 2>&1 && [ "$(cat "$work/hostname")" = nas2 ] || fail "a name near a server's passes"
"$ctl" hostname ai-box > "$work/out" 2>&1 || fail "back to ai-box"
unset HALOS_UPS_CONF HALOS_TANG_RECORD HALOS_SEARCH_CONF
ok "hostname"
# hostnamed refuses (a real machine: "Not allowed to update /etc/hostname"): halos writes the file
# itself, labels it again and still says why.
: > "$work/log"
FAKE_HOSTNAMECTL_FAILS="Access denied" "$ctl" hostname other > "$work/out" 2>&1 || fail "a hostnamectl refusal falls back to writing the file"
[ "$(cat "$work/hostname")" = other ] || fail "the file has the new name"
grep -q 'Access denied' "$work/out" || fail "hostnamectl's reason is shown"
grep -q "^restorecon $work/hostname\$" "$work/log" || fail "the file is labelled again"
grep -q 'hostnamectl --transient hostname other' "$work/log" || fail "the running name is set too"
grep -q 'hostname  ai-box -> other' "$work/history" || fail "the fallback is in the history"
# A refusal of the name itself (not of the rights) stands: nothing is written.
FAKE_HOSTNAMECTL_FAILS="Invalid static hostname" "$ctl" hostname fourth > "$work/out" 2>&1 && fail "hostnamed's own refusal is kept"
[ "$(cat "$work/hostname")" = other ] || fail "nothing was written after hostnamed's own refusal"
# Neither works: nothing changes, and both reasons are said.
mkdir "$work/ro"; echo other > "$work/ro/hostname"; chmod 555 "$work/ro"
if [ "$(id -u)" != 0 ]; then
  FAKE_HOSTNAMECTL_FAILS="Access denied" HALOS_HOSTNAME_FILE="$work/ro/hostname" "$ctl" hostname third > "$work/out" 2>&1 && fail "both failing fails"
  grep -q 'nothing changed' "$work/out" && grep -q 'Access denied' "$work/out" || fail "both reasons are said"
fi
chmod 755 "$work/ro"
"$ctl" hostname ai-box > "$work/out" 2>&1 || fail "back to ai-box"

# --- timezone ---
"$ctl" timezone > "$work/out" && grep -q '^Time zone: UTC' "$work/out" && grep -q 'synchronised' "$work/out" || fail "timezone shows the zone"
"$ctl" timezone Europe/Berlin > "$work/out" && [ "$(cat "$work/tz")" = Europe/Berlin ] || fail "timezone sets it"
"$ctl" timezone list europe > "$work/out" && [ "$(wc -l < "$work/out")" = 2 ] || fail "timezone list filters by its start"
for bad in Europe/Nowhere ../etc/passwd 'Europe/../../x' 'Europe Berlin' -UTC leapseconds; do
  if "$ctl" timezone "$bad" > "$work/out" 2>&1; then fail "timezone took $bad"; fi
done
# timedated refuses (a real machine: "Access denied"): halos points the link at the zone itself.
: > "$work/log"
FAKE_TIMEDATECTL_FAILS="Access denied" "$ctl" timezone UTC > "$work/out" 2>&1 || fail "a timedatectl refusal falls back to the link"
[ "$(readlink "$work/etc/localtime")" = ../zoneinfo/UTC ] || fail "the link points at the zone: $(readlink "$work/etc/localtime")"
grep -q 'Access denied' "$work/out" || fail "timedatectl's reason is shown"
grep -q "^restorecon $work/etc/localtime\$" "$work/log" || fail "the link is labelled again"
[ -z "$(find "$work/etc" -name '.#*')" ] || fail "no temporary link is left"
"$ctl" timezone > "$work/out" && grep -q '^Time zone: UTC' "$work/out" || fail "the zone shown is the link's"
FAKE_TIMEDATECTL_FAILS="Invalid or not installed time zone" "$ctl" timezone Europe/Berlin > "$work/out" 2>&1 && fail "timedated's own refusal is kept"
[ "$(readlink "$work/etc/localtime")" = ../zoneinfo/UTC ] || fail "the link didn't move after timedated's own refusal"
ok "timezone"

# --- network ---
"$ctl" network > "$work/out" && grep -q 'DHCP' "$work/out" && grep -q '192.0.2.50/24' "$work/out" || fail "network shows the link"
"$ctl" network static 192.0.2.20/24 192.0.2.1 > "$work/out" 2>&1 && fail "network without a terminal needs --yes"
grep -q -- '--yes' "$work/out" || fail "it says to add --yes"
"$ctl" network static 192.0.2.20/24 192.0.2.1 --yes > "$work/out" 2>&1 || fail "network static"
grep -q '^method=manual' "$work/nm" && grep -q '^addresses=192.0.2.20/24' "$work/nm" && grep -q '^dns=192.0.2.1$' "$work/nm" \
  && grep -q '^ignore-auto-dns=yes' "$work/nm" || fail "static keeps the link's name servers when none are given"
grep -q 'network   dhcp -> 192.0.2.20/24 via 192.0.2.1' "$work/history" || fail "network is in the history"
grep -q '^dad-timeout=3000$' "$work/nm" || fail "a fixed address is checked for another device using it first"
grep -q '^ip -4 neigh flush to 192.0.2.1 dev enp1s0$' "$work/log" || fail "the gateway's old neighbour entry is dropped before the check"
"$ctl" network static 192.0.2.20/24 192.0.2.1 --yes > "$work/out" 2>&1 && grep -q 'Already' "$work/out" || fail "the same address changes nothing"
grep -q '^method=manual' "$work/nm.saved" || fail "the new settings are saved once the gateway answers"
"$ctl" network static 192.0.2.21/24 192.0.2.1 9.9.9.9,1.1.1.1 --yes > "$work/out" 2>&1 || fail "network static with name servers"
grep -q '^dns=9.9.9.9,1.1.1.1$' "$work/nm" || fail "the name servers given are set"
"$ctl" network static 192.0.2.22/24 192.0.2.1 2620:fe::fe --yes > "$work/out" 2>&1 && fail "an IPv6 name server is refused (ipv4.dns takes none)"
grep -q 'IPv4 name server' "$work/out" || fail "it says IPv4 name servers"
# A fixed address set before the conflict check (dad-timeout -1): the same address again doesn't
# drop the link just to add the check.
sed -i 's/^dad-timeout=.*/dad-timeout=-1/' "$work/nm"; : > "$work/log"
"$ctl" network static 192.0.2.21/24 192.0.2.1 9.9.9.9,1.1.1.1 --yes > "$work/out" 2>&1 && grep -q 'Already' "$work/out" || fail "the conflict check alone is no change"
grep -q 'connection up' "$work/log" && fail "the link went down for the conflict check alone"
cp "$work/nm.saved" "$work/saved.before"
# The gateway doesn't answer: the settings from before come back.
FAKE_NO_GW=1 "$ctl" network static 192.0.2.30/24 192.0.2.254 --yes > "$work/out" 2>&1 && fail "an unanswering gateway fails"
grep -q "didn't answer" "$work/out" || fail "it says the gateway didn't answer"
grep -q '^addresses=192.0.2.21/24' "$work/nm" && grep -q '^gateway=192.0.2.1$' "$work/nm" || fail "the old settings are back"
cmp -s "$work/nm.saved" "$work/saved.before" || fail "a change that didn't work is never saved"
# The gateway's entry was only left from before (STALE reads as complete): it doesn't count.
FAKE_STALE=1 "$ctl" network static 192.0.2.33/24 192.0.2.1 --yes > "$work/out" 2>&1 && fail "a gateway known only from before passes"
grep -q "didn't answer" "$work/out" && grep -q '^addresses=192.0.2.21/24' "$work/nm" || fail "an old neighbour entry puts the old settings back"
FAKE_IP_FAILS=1 "$ctl" network static 192.0.2.34/24 192.0.2.1 --yes > "$work/out" 2>&1 && fail "a failed neighbour flush passes"
grep -q "neighbour entry" "$work/out" && grep -q '^addresses=192.0.2.21/24' "$work/nm" || fail "a failed neighbour flush puts the old settings back"
# The connection doesn't come up with the new address: the old one is back, with nmcli's reason.
FAKE_UP_FAILS=192.0.2.31/24 "$ctl" network static 192.0.2.31/24 192.0.2.1 --yes > "$work/out" 2>&1 && fail "a failed activation fails"
grep -q 'activation failed' "$work/out" && grep -q '^addresses=192.0.2.21/24' "$work/nm" || fail "a failed activation puts the old settings back and says why"
grep -q 'another device may already use 192.0.2.31/24' "$work/out" || fail "a failed activation names an address conflict as a cause"
# A signal while it waits for the gateway puts the old settings back; 128+15 for TERM.
FAKE_NO_GW=1 HALOS_NET_WAIT_MS=5000 "$ctl" network static 192.0.2.32/24 192.0.2.254 --yes > "$work/out" 2>&1 & pid=$!
for _ in $(seq 50); do grep -q '192.0.2.32' "$work/nm" && break; sleep 0.1; done
sleep 0.3; kill -TERM "$pid"; rc=0; wait "$pid" || rc=$?
grep -q 'stopped' "$work/out" && grep -q '^addresses=192.0.2.21/24' "$work/nm" || fail "TERM during the wait puts the old settings back"
[ "$rc" = 1 ] || fail "TERM during the wait ends with 1 after putting back (got $rc)"
# NetworkManager's settings can't be read: nothing changes.
FAKE_READ_FAILS=1 "$ctl" network dhcp --yes > "$work/out" 2>&1 && fail "an unreadable connection fails"
grep -q "nothing changed" "$work/out" && grep -q '^method=manual' "$work/nm" || fail "nothing changes when the settings can't be read"
FAKE_TYPE=wireguard "$ctl" network dhcp --yes > "$work/out" 2>&1 && fail "a connection that isn't wired is refused"
# DHCP gives no gateway: back to the fixed address.
FAKE_NO_DHCP=1 "$ctl" network dhcp --yes > "$work/out" 2>&1 && fail "DHCP with no gateway fails"
grep -q 'no gateway' "$work/out" && grep -q '^method=manual' "$work/nm" || fail "DHCP with no gateway puts the fixed address back"
FAKE_MODIFY_FAILS=1 "$ctl" network dhcp --yes > "$work/out" 2>&1 && fail "a refused modify fails"
grep -q 'invalid IPv4 address' "$work/out" || fail "nmcli's reason is shown"
"$ctl" network dhcp --yes > "$work/out" 2>&1 || fail "network dhcp"
grep -q '^method=auto' "$work/nm" && grep -q '^addresses=$' "$work/nm" || fail "dhcp clears the fixed address"
"$ctl" network dhcp --yes > "$work/out" 2>&1 && grep -q 'Already DHCP' "$work/out" || fail "dhcp again changes nothing"
for bad in '192.0.2.20 192.0.2.1' '192.0.2.20/24 198.51.100.1' '192.0.2.0/24 192.0.2.1' '192.0.2.255/24 192.0.2.1' \
  '192.0.2.20/31 192.0.2.21' '192.0.2.20/24 192.0.2.20' '192.0.2.20/24 192.0.2.1 a,b' '2001:db8::5/64 2001:db8::1' \
  '192.0.2.20/24 192.0.2.1 1.1.1.1,8.8.8.8,9.9.9.9,8.8.4.4'; do
  # shellcheck disable=SC2086 # the words split on purpose
  if "$ctl" network static $bad --yes > "$work/out" 2>&1; then fail "network took static $bad"; fi
done
"$ctl" network --device eth9 dhcp --yes > "$work/out" 2>&1 && fail "a device with no connection fails"
grep -q 'no active connection' "$work/out" || fail "it says the device has no connection"
"$ctl" hostname x --device enp1s0 > "$work/out" 2>&1 && fail "--device only goes with network"
ok "network"
echo "host-commands: all passed"
