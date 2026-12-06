#!/bin/bash
# The endpoint helper: the name or address other machines reach Halogen by (port 8731), against
# fake hostname, ip, nmcli and https.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/run"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
ok() { echo "ok: $*"; }
fail() { echo "$*" >&2; exit 1; }
f hostname 'case "${1:-}" in -I) echo "${FAKE_ADDRS-192.0.2.7 fd00::7 }" ;; -f) echo "${FAKE_FQDN:-freyja}" ;; *) echo "${FAKE_HOST:-freyja}" ;; esac'
f ip 'case "$*" in "-4 route show default") [ -z "${FAKE_NODEV:-}" ] && echo "default via 192.0.2.1 dev enp1s0 proto dhcp src 192.0.2.7 metric 100" ;; esac; exit 0'
# nmcli -t -g ...: multiple values joined with " | ", as nmcli prints them.
f nmcli 'echo "nmcli $*" >> "$FAKE/log"; case "$*" in
  *DHCP4.OPTION*enp1s0*) [ -n "${FAKE_DHCP_DOMAIN:-}" ] && echo "dhcp_server_identifier = 192.0.2.1 | domain_name = $FAKE_DHCP_DOMAIN | expiry = 1"; [ -n "${FAKE_DHCP_DOMAIN:-}" ] || echo "dhcp_server_identifier = 192.0.2.1" ;;
  *IP4.DOMAIN*enp1s0*) echo "${FAKE_SEARCH:-}" ;; esac'
# getent ahostsv4: names in FAKE_DNS resolve to this machine, FAKE_ELSEWHERE to another one.
f getent 'case " ${FAKE_DNS-freyja.lan.example freyja.home.example freyja.corp.example} " in *" $2 "*) echo "192.0.2.7 STREAM $2"; echo "192.0.2.7 DGRAM"; exit 0 ;; esac
  case " ${FAKE_ELSEWHERE:-} " in *" $2 "*) echo "198.51.100.9 STREAM $2"; exit 0 ;; esac; exit 2'
f https 'case "$1" in public) echo "${FAKE_PUBLIC:-}" ;; mode) echo "${FAKE_MODE:-off}" ;; esac'
f chown 'exit 0'
export FAKE="$work" PATH="$work/bin:$PATH" HALOS_HTTPS_HELPER="$work/bin/https"
ep="$repo/files/usr/libexec/halogen/endpoint"
is() { local got; got="$("$ep" "${@:2}")"; [ "$got" = "$1" ] || fail "expected '$1' from endpoint ${*:2}, got '$got'"; }

: > "$work/log"
is 192.0.2.7
is http://192.0.2.7:8731 url
is '' fqdn
ok "with no domain anywhere, the first IPv4 address, never Halogen's own 127.0.0.1:18731"

export FAKE_DHCP_DOMAIN=lan.example
is freyja.lan.example
is freyja.lan.example fqdn
grep -q 'nmcli -t -g DHCP4.OPTION device show enp1s0' "$work/log" || fail "the default route's link wasn't asked: $(cat "$work/log")"
FAKE_MODE=self-signed is https://freyja.lan.example:8731 url
FAKE_DHCP_DOMAIN='Home.Example. other.example' is freyja.home.example
ok "the host name plus the domain DHCP gave (option 15), with https when HTTPS is on"

FAKE_DNS='' is 192.0.2.7
FAKE_DNS='' FAKE_ELSEWHERE=freyja.lan.example is 192.0.2.7
ok "only when the network's DNS resolves that name to this machine; else the address"

unset FAKE_DHCP_DOMAIN
FAKE_SEARCH='corp.example | ts.example' is freyja.corp.example
FAKE_SEARCH='~. | ~lan | corp.example' is freyja.corp.example
grep -q 'IP6.DOMAIN' "$work/log" && fail "IPv6 search domains (router advertisements) were asked"
ok "without option 15, the link's first plain IPv4 search domain"

FAKE_HOST=freyja.static.example FAKE_DHCP_DOMAIN=lan.example is freyja.static.example
FAKE_FQDN=freyja.hosts.example is freyja.hosts.example
FAKE_DHCP_DOMAIN=localdomain is 192.0.2.7
FAKE_DHCP_DOMAIN=local is 192.0.2.7
FAKE_FQDN=freyja.localdomain is 192.0.2.7
FAKE_NODEV=1 FAKE_DHCP_DOMAIN=lan.example is 192.0.2.7
FAKE_DHCP_DOMAIN='lan;rm -rf' is 192.0.2.7
FAKE_DHCP_DOMAIN='$(id)' is 192.0.2.7
FAKE_DHCP_DOMAIN='a..b' is 192.0.2.7
FAKE_DHCP_DOMAIN='lan.123' is 192.0.2.7
FAKE_DHCP_DOMAIN="$(printf 'x%.0s' {1..64}).example" is 192.0.2.7
ok "a host name with a domain wins; local-only or malformed domains fall back to the address"

FAKE_PUBLIC=halos.example.com FAKE_MODE=letsencrypt FAKE_DHCP_DOMAIN=lan.example is https://halos.example.com:8731 url
FAKE_ADDRS='fd00::7' is freyja
FAKE_ADDRS='fd00::7' FAKE_HOST='bad name' is '<this machine>'
ok "Let's Encrypt's public name comes first; IPv6-only falls back to the host name; nothing but host-name characters"

FAKE_DHCP_DOMAIN=lan.example RUNTIME_DIRECTORY="$work/run" "$ep" dashboard
[ "$(cat "$work/run/halogen-url")" = http://freyja.lan.example:8731 ] || fail "the dashboard got $(cat "$work/run/halogen-url")"
[ "$(stat -c %a "$work/run/halogen-url")" = 600 ] || fail "the dashboard's file isn't private"
FAKE_ADDRS='' FAKE_HOST='bad name' RUNTIME_DIRECTORY="$work/run" "$ep" dashboard
[ ! -s "$work/run/halogen-url" ] || fail "a name that isn't one reached the dashboard: $(cat "$work/run/halogen-url")"
ok "the dashboard's runtime folder gets the url, or nothing"
