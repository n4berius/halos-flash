#!/bin/bash
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
# halosctl against fake bootc, skopeo, systemctl and id.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
f id 'echo "${FAKE_UID:-0}"'
# bootc status prints $FAKE/status.json; other commands are logged, and upgrade stages $FAKE/staged.json.
f bootc 'echo "bootc $*" >> "$FAKE/log"
case "$1" in
  status) cat "$FAKE/status.json" ;;
  upgrade) if [ "${2:-}" = --check ]; then
             [ -z "${FAKE_CHECK_FAILS:-}" ] || { echo "error: 403 Forbidden"; exit 1; }
             if [ -n "${FAKE_NO_UPDATE:-}" ]; then echo "No changes in: docker://x"; else echo "Update available"; fi; exit 0; fi
           [ ! -f "$FAKE/next.json" ] || cp "$FAKE/next.json" "$FAKE/status.json" ;;
  # Stages what the registry has under that name: FAKE_PUSHED_DIGEST when it moved meanwhile.
  # Every switch must ask for the signature check (#46), and the staged spec then has it.
  switch) [ "$2" = --enforce-container-sigpolicy ] || { echo "switch without the signature check" >&2; exit 3; }
          [ -z "${FAKE_REJECT:-}" ] || { echo "error: Source image rejected: A signature was required, but no signature exists" >&2; exit 1; }
          jq --arg r "$3" --arg d "${FAKE_PUSHED_DIGEST:-sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe}" ".status.staged = {image: {image: {image: \$r},
            version: \"0.19.0-beta.1\", imageDigest: \$d, timestamp: \"${FAKE_STAGED_TS:-2026-11-06T00:00:00Z}\"}}" \
            "$FAKE/status.json" | jq ".spec.image.signature = \"containerPolicy\"" > "$FAKE/s.tmp" && mv "$FAKE/s.tmp" "$FAKE/status.json" ;;
esac'
# skopeo inspect: "<digest> <edition label> <kernel label> <release>" for a tag; for a digest (the
# staged image) just its edition label, FAKE_STAGED_EDITION, or an error when that is unset.
f skopeo 'echo "skopeo $*" >> "$FAKE/log"; ref="${*: -1}"; ed=npu; case "$ref" in *-no-npu) ed=no-npu ;; esac
kl=fedora; case "$ref" in *:kernel-next*) kl=next ;; esac
case "$ref" in
  *@sha256:*) [ -z "${FAKE_STAGED_FAILS:-}" ] || { echo "Error: network unreachable" >&2; exit 1; }
    case "$*" in *"{{.Digest}}"*) printf "%s %s %s 0.19.0-beta.1\n" "${ref#*@}" "${FAKE_STAGED_EDITION:-}" "${FAKE_STAGED_KERNEL:-}" ;; *) echo "${FAKE_STAGED_EDITION:-}" ;; esac ;;
  *:beta|*:linux-next|*:kernel-next|*:kernel-next-no-npu|*:stable-no-npu|*:0.19.0-alpha.1|*:beta-no-npu|*:0.19.0-alpha.1-no-npu|*:0.19.0-no-npu|*:0.19.0-beta.1|*:0.20.7-2-stable|*:0.20.7-2-stable-no-npu|*:0.20.7-3-alpha|*:0.20.7) printf "%s %s %s 0.19.0-beta.1%s\n" "sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe" "${FAKE_EDITION-$ed}" "${FAKE_KERNEL-$kl}" "${FAKE_LABEL_TAIL:-}" ;;
  *:edge) echo "Error: reading manifest edge: 403 Forbidden" >&2; exit 1 ;;
  *) echo "Error: manifest unknown" >&2; exit 1 ;; esac'
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; case "$*" in *is-active*) echo "${FAKE_FETCH:-inactive}" ;; esac'
dep() { printf '{"image":{"image":{"image":"%s","transport":"registry"},"version":"%s","timestamp":"2026-11-05T16:58:48Z","imageDigest":"%s"}}' "$@"; }
# The image spec's signature mode: containerPolicy once the check is on, insecure on installs from before.
host() { printf '{"spec":{"image":{"signature":"%s"}},"status":{"booted":%s,"staged":%s,"rollback":%s,"rollbackQueued":%s}}' \
  "${FAKE_SIG:-containerPolicy}" "$1" "${2:-null}" "${3:-null}" "${4:-false}"; }
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" null \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/status.json"
printf 'HALOGEN_IMAGE=img@sha256:1\nHALOGEN_VERSION=0.19.0\nHALOGEN_VARIANT=npu\n' > "$work/release.env"
export PATH="$work/bin:$PATH" HALOS_POLICY="$repo/files/etc/containers/policy.json" HALOGEN_RELEASE_FILE="$work/release.env" HALOS_HISTORY="$work/history" SUDO_USER=owner
# The release workflow sets HALOS_RELEASE for its build; halosctl must read only the image's file.
export HALOS_RELEASE=v9.9.9-from-outside HALOGEN_VARIANT=from-outside
export HALOS_ENDPOINT_HELPER="$repo/files/usr/libexec/halogen/endpoint"
f nmcli 'exit 0'  # no DHCP domain (tests/endpoint.sh covers it)
ctl="$repo/files/usr/bin/halosctl"
ok() { echo "ok: $*"; }
has() { grep -qE -- "$1" "$2" || { echo "expected '$1' in $2:" >&2; cat "$2" >&2; exit 1; }; }
hasnt() { if grep -qE -- "$1" "$2"; then echo "did not expect '$1' in $2:" >&2; cat "$2" >&2; exit 1; fi; }

# ssh-passwords (#94 audit): keys-only SSH logins, never without the admin's own key, checked by
# sshd -t before the reload.
mkdir -p "$work/home/owner/.ssh" "$work/sshd.d"
export HALOS_SSHD_DROPIN="$work/sshd.d/20-halos-keys-only.conf"
f getent 'case "$1 $2" in "passwd owner") echo "owner:x:1000:1000::$FAKE/home/owner:/bin/bash" ;; *) exit 2 ;; esac'
f sshd 'echo "sshd $*" >> "$FAKE/log"; [ -z "${FAKE_SSHD_BAD:-}" ] || exit 1
  if [ "$1" = -T ]; then if [ -e "$HALOS_SSHD_DROPIN" ] && [ -z "${FAKE_EARLIER_YES:-}" ]; then echo "passwordauthentication no"; else echo "passwordauthentication yes"; fi; fi'
f ssh-keygen 'grep -q "^ssh-ed25519 AAAA"'
f runuser '[ "$1 $2 $3" = "-u owner --" ] || exit 9; shift 3; exec "$@"'
chmod 755 "$work/home/owner" "$work/home/owner/.ssh"
: > "$work/log"
"$ctl" ssh-passwords > "$work/out"; has 'keys or passwords' "$work/out"
if "$ctl" ssh-passwords off --yes > "$work/out" 2>&1; then echo "turned passwords off without a key" >&2; exit 1; fi
has 'could lock you out' "$work/out"; [ ! -e "$HALOS_SSHD_DROPIN" ]
echo "ssh-ed25519 AAAAkey owner@laptop" > "$work/home/owner/.ssh/authorized_keys"
if FAKE_SSHD_BAD=1 "$ctl" ssh-passwords off --yes > "$work/out" 2>&1; then echo "kept a config sshd refused" >&2; exit 1; fi
[ ! -e "$HALOS_SSHD_DROPIN" ] || { echo "a refused config stayed" >&2; exit 1; }
# A setting sshd reads first wins over ours: refused, nothing kept.
if FAKE_EARLIER_YES=1 "$ctl" ssh-passwords off --yes > "$work/out" 2>&1; then echo "kept a setting sshd doesn't use" >&2; exit 1; fi
[ ! -e "$HALOS_SSHD_DROPIN" ] || exit 1
# A .ssh others can write to: sshd would ignore the key, so it counts as none.
chmod 777 "$work/home/owner/.ssh"
if "$ctl" ssh-passwords off --yes > /dev/null 2>&1; then echo "took a key sshd would ignore" >&2; exit 1; fi
chmod 755 "$work/home/owner/.ssh"
"$ctl" ssh-passwords off --yes > "$work/out"
grep -qx 'PasswordAuthentication no' "$HALOS_SSHD_DROPIN"; has 'try-reload-or-restart sshd' "$work/log"
has 'ssh-passwords +on -> off +\(by owner\)' "$work/history"
"$ctl" ssh-passwords > "$work/out"; has 'keys only' "$work/out"
"$ctl" ssh-passwords on --yes > "$work/out"; [ ! -e "$HALOS_SSHD_DROPIN" ]; has 'ssh-passwords +off -> on' "$work/history"
ok "ssh-passwords off needs the admin's key and a config sshd accepts; on undoes it; both are recorded"

# dashboard: gone (halOS's own collector replaced it).
f firewall-cmd 'echo "firewall-cmd $*" >> "$FAKE/log"; exit 252'
f hostname 'echo "192.0.2.7 fd00::7"'
if "$ctl" dashboard on > "$work/out" 2>&1; then echo "dashboard on passed" >&2; exit 1; fi
ok "dashboard is no longer a command"
# fail2ban: the service only, a state that names both jails, and unban takes nothing but an address.
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; d="$FAKE/f2b-on"
  case "$*" in *"is-enabled fail2ban"*) [ -e "$d" ] && echo enabled || echo disabled ;;
    *"is-active fail2ban"*) [ -e "$d" ] && echo active || echo inactive ;;
    *"enable --now fail2ban"*) [ -z "${FAKE_F2B_FAIL:-}" ] || exit 1; touch "$d" ;;
    *"disable --now fail2ban"*) rm -f "$d" ;; *is-active*) echo "${FAKE_FETCH:-inactive}" ;; esac'
f fail2ban-client 'echo "fail2ban-client $*" >> "$FAKE/log"; case "$*" in
  "status sshd") printf "Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t1\n|  \`- Total failed:\t9\n\`- Actions\n   |- Currently banned:\t1\n   |- Total banned:\t4\n   \`- Banned IP list:\t203.0.113.9\033]0;x\007\n" ;;
  "status halos-api") printf "|  |- Currently failed:\t0\n   |- Currently banned:\t0\n   |- Total banned:\t0\n   \`- Banned IP list:\t\n" ;;
  "unban 203.0.113.9") echo 1 ;; unban*) echo 0 ;; esac'
: > "$work/log"; "$ctl" fail2ban > "$work/out"; has '^fail2ban: off' "$work/out"
"$ctl" fail2ban on > "$work/out"; has 'shut out for 10 minutes' "$work/out"; has 'enable --now fail2ban.service' "$work/log"
has 'fail2ban +off -> on' "$work/history"
"$ctl" fail2ban > "$work/out"; has '^fail2ban: active' "$work/out"; has 'sshd +1 failed now, 1 shut out now \(4 in all\): 203.0.113.9' "$work/out"; has 'halos-api +0 failed now, 0 shut out now' "$work/out"
if grep -q $'\033' "$work/out"; then echo "fail2ban's state passed a control character through" >&2; exit 1; fi
"$ctl" fail2ban unban 203.0.113.9 > "$work/out"; has 'is let back in' "$work/out"
"$ctl" fail2ban unban 198.51.100.4 > "$work/out"; has "wasn't shut out" "$work/out"
: > "$work/log"
for bad in '--all' 'sshd; id' '$(id)' '' 'ab' 'dead.beef' '1.2.3'; do
  if "$ctl" fail2ban unban "$bad" > /dev/null 2>&1; then echo "unban accepted: $bad" >&2; exit 1; fi
done
if grep -q 'fail2ban-client unban' "$work/log"; then echo "something that isn't an address reached fail2ban-client" >&2; exit 1; fi
# A table fail2ban left behind (ended before it removed it) is deleted by off; if that fails, it says so.
f nft 'echo "nft $*" >> "$FAKE/log"; case "$1" in list) [ -n "${FAKE_LEFT:-}" ] ;; delete) [ "${FAKE_LEFT:-}" != stuck ] ;; esac'
FAKE_LEFT=1 "$ctl" fail2ban off > "$work/out"; has 'let back in' "$work/out"; has 'nft delete table inet f2b-table' "$work/log"; [ ! -e "$work/f2b-on" ]
"$ctl" fail2ban on > /dev/null
FAKE_LEFT=stuck "$ctl" fail2ban off > "$work/out"; has 'firewall table is still there' "$work/out"
"$ctl" fail2ban on > /dev/null
"$ctl" fail2ban off > "$work/out"; has 'let back in' "$work/out"; [ ! -e "$work/f2b-on" ]
"$ctl" fail2ban off > "$work/out"; has 'already off' "$work/out"
# A client that fails (a jail turned off in a local file) is said, not a silent exit.
"$ctl" fail2ban on > /dev/null
f fail2ban-client 'echo "Sorry but the jail does not exist"; exit 255'
"$ctl" fail2ban > "$work/out"; has 'sshd: not loaded' "$work/out"; has 'halos-api: not loaded' "$work/out"
if "$ctl" fail2ban unban 203.0.113.9 > "$work/out" 2>&1; then echo "a failing unban passed" >&2; exit 1; fi
has 'fail2ban said' "$work/out"
"$ctl" fail2ban off > /dev/null
if FAKE_F2B_FAIL=1 "$ctl" fail2ban on > /dev/null 2>&1; then echo "a failed start was reported as on" >&2; exit 1; fi
if "$ctl" fail2ban unban 203.0.113.9 > /dev/null 2>&1; then echo "unban passed with fail2ban off" >&2; exit 1; fi
ok "fail2ban turns the service on and off, shows both jails without control characters, and unban takes only an address"

# https: the mode is written by the https helper, Caddy restarted, and the old mode put back if
# Caddy won't start with the new one, so the API never stays down.
export HALOS_HTTPS_HELPER="$repo/files/usr/libexec/halogen/https" HALOS_HTTPS_ETC="$work/etc-https" \
  HALOS_PROXY_STATE="$work/proxy-state"
f hostname 'case "${1:-}" in -I) echo "192.0.2.7 fd00::7" ;; *) echo box ;; esac'
f ip 'echo "2: eth0    inet 192.0.2.7/24 scope global eth0\\       valid_lft forever preferred_lft forever"'
# FAKE_PROXY_FAIL=<mode>: Caddy's restart fails in that mode; FAKE_PROXY_DEAF=<name>: it starts
# but never answers with that certificate in use (what systemctl alone can't see).
f systemctl 'echo "systemctl $*" >> "$FAKE/log"
  case "$*" in *"restart halos-proxy"*) if [ -n "${FAKE_PROXY_FAIL:-}" ] && grep -q "=$FAKE_PROXY_FAIL" "$FAKE/etc-https/https.env" 2> /dev/null; then exit 1; fi ;;
    *"is-active halos-proxy"*) echo active ;; esac'
# FAKE_ACME_FAIL=1: Let's Encrypt never gives a certificate, so the public names never answer.
f curl 'echo "curl $*" >> "$FAKE/log"
  case "$*" in *--resolve*) if [ -n "${FAKE_ACME_FAIL:-}" ]; then printf 000; exit 35; fi ;; esac
  if [ -n "${FAKE_PROXY_DEAF:-}" ] && openssl x509 -in "$FAKE/etc-https/https/cert.pem" -noout -subject 2> /dev/null | grep -q "$FAKE_PROXY_DEAF"; then printf 000; exit 7; fi; printf 503'
f sleep 'exit 0'
f journalctl 'echo "{\"level\":\"error\",\"msg\":\"could not get certificate\",\"error\":\"DNS problem: NXDOMAIN looking up TXT for _acme-challenge.halos.example.com\"}"'
ca_dir="$work/proxy-state/caddy/pki/authorities/local"; mkdir -p "$ca_dir"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$work/ca.key" -out "$ca_dir/root.crt" -subj "/CN=Test Root" -days 30 2> /dev/null
: > "$work/log"; "$ctl" https > "$work/out"; has '^HTTPS: off. Apps use http://192.0.2.7:8731/v1' "$work/out"
if "$ctl" https self-signed < /dev/null > "$work/out" 2>&1; then echo "switched without --yes or a terminal" >&2; exit 1; fi
"$ctl" https self-signed laptop.example --yes > "$work/out"
has 'restart halos-proxy.service' "$work/log"; has 'https +off -> self-signed' "$work/history"; hasnt 'halos-dashboard' "$work/log"
has '^HTTPS: on, with halOS.s own authority' "$work/out"; has 'Authority.s fingerprint \(SHA-256\): ([0-9A-F]{2}:){31}[0-9A-F]{2}' "$work/out"
has 'Names and addresses covered: .*192\.0\.2\.7.*laptop\.example' "$work/out"
"$ctl" https ca > "$work/out"; has 'BEGIN CERTIFICATE' "$work/out"
ok "https self-signed switches, records, and shows the authority's fingerprint and the names it covers"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$work/my.key" -out "$work/my.crt" -subj /CN=box.example -days 60 2> /dev/null
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$work/wrong.key" -out "$work/wrong.crt" -subj /CN=x -days 60 2> /dev/null
if "$ctl" https custom "$work/my.crt" "$work/wrong.key" --yes > "$work/out" 2>&1; then echo "a wrong key was taken" >&2; exit 1; fi
has "doesn't belong" "$work/out"
: > "$work/log"
if FAKE_PROXY_FAIL=custom "$ctl" https custom "$work/my.crt" "$work/my.key" --yes > "$work/out" 2>&1; then echo "a failed start passed" >&2; exit 1; fi
has "previous setting is back" "$work/out"; grep -qx 'HALOS_HTTPS=self-signed' "$work/etc-https/https.env" || { echo "the old mode wasn't put back" >&2; exit 1; }
[ "$(grep -c 'restart halos-proxy' "$work/log")" = 2 ] || { echo "Caddy wasn't restarted with the old mode" >&2; exit 1; }
"$ctl" https custom "$work/my.crt" "$work/my.key" --yes > "$work/out"
has '^HTTPS: on, with your certificate for CN=box.example' "$work/out"; has 'https +self-signed -> custom' "$work/history"
"$ctl" https off --yes > "$work/out"; has '^HTTPS: off' "$work/out"; has 'https +custom -> off' "$work/history"
"$ctl" https off > "$work/out"; has 'already off' "$work/out"
if "$ctl" https self-signed 'a b' --yes > /dev/null 2>&1; then echo "took a name with a space" >&2; exit 1; fi
for bad in "maybe" "custom $work/my.crt" "self-signed --reboot" "off --check"; do
  # shellcheck disable=SC2086 # the words are the arguments
  if "$ctl" https $bad --yes > /dev/null 2>&1; then echo "took https $bad" >&2; exit 1; fi
done
# A Caddy that starts but never answers is caught too, and with custom the old certificate comes back.
"$ctl" https custom "$work/my.crt" "$work/my.key" --yes > /dev/null
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$work/new.key" -out "$work/new.crt" -subj /CN=new.example -days 60 2> /dev/null
if FAKE_PROXY_DEAF=new.example "$ctl" https custom "$work/new.crt" "$work/new.key" --yes > "$work/out" 2>&1; then echo "a deaf Caddy passed" >&2; exit 1; fi
has "previous setting is back" "$work/out"
openssl x509 -in "$work/etc-https/https/cert.pem" -noout -subject | grep -q box.example || { echo "the old certificate wasn't put back" >&2; exit 1; }
# No: nothing in use changes, and nothing stays staged.
if "$ctl" https custom "$work/new.crt" "$work/new.key" < /dev/null > "$work/out" 2>&1; then echo "custom passed without --yes or a terminal" >&2; exit 1; fi
openssl x509 -in "$work/etc-https/https/cert.pem" -noout -subject | grep -q box.example || { echo "a refused certificate went in use" >&2; exit 1; }
[ ! -e "$work/etc-https/https/.pending" ] || { echo "a refused certificate stayed staged" >&2; exit 1; }
"$ctl" https off --yes > /dev/null
printf 'HALOS_HTTPS=selfsigned\n' > "$work/etc-https/https.env"
"$ctl" https > "$work/out"; has "isn't off, self-signed, custom or letsencrypt" "$work/out"
"$ctl" https off --yes > /dev/null
ok "https custom checks the key, changes nothing on no, and puts the old mode and certificate back if Caddy won't start or answer"

# Let's Encrypt: the provider's credentials come from stdin (or a hidden prompt), never arguments.
if "$ctl" https letsencrypt route53 halos.example.com --yes < /dev/null > /dev/null 2>&1; then echo "took an unknown DNS provider" >&2; exit 1; fi
if "$ctl" https letsencrypt cloudflare halos.example.com --yes < /dev/null > "$work/out" 2>&1; then echo "letsencrypt passed without credentials" >&2; exit 1; fi
has 'field=value lines on stdin' "$work/out"
if "$ctl" https self-signed --staging --yes > /dev/null 2>&1; then echo "--staging was taken outside letsencrypt" >&2; exit 1; fi
: > "$work/log"
printf 'api_token=secret-cf-token-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBB\n' | "$ctl" https letsencrypt cloudflare halos.example.com --email admin@example.com --staging --yes > "$work/out"
has 'Certificate Transparency' "$work/out"; has 'https +off -> letsencrypt' "$work/history"
has '^HTTPS: on, with Let.s Encrypt certificates for halos.example.com \(DNS: cloudflare\)' "$work/out"; has 'staging' "$work/out"
has 'resolve halos.example.com:8731:127.0.0.1' "$work/log"
grep -qx 'HALOS_ACME_STAGING=1' "$work/etc-https/https.env" || { echo "--staging wasn't saved" >&2; exit 1; }
if grep -rq secret-cf-token "$work/log" "$work/history" "$work/out" "$work/etc-https/https.env"; then echo "the token leaked outside its file" >&2; exit 1; fi
# Again without --staging: the saved credentials are used when stdin gives none.
"$ctl" https letsencrypt cloudflare halos.example.com --yes < /dev/null > "$work/out"
grep -qx 'HALOS_ACME_STAGING=0' "$work/etc-https/https.env" || { echo "production wasn't saved" >&2; exit 1; }
# No certificate in time: the previous mode and credentials come back, with Let's Encrypt's reason.
if printf 'api_token=other-token-CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC\n' | FAKE_ACME_FAIL=1 HALOS_ACME_WAIT=2 "$ctl" https letsencrypt cloudflare other.example.com --yes > "$work/out" 2>&1; then
  echo "letsencrypt passed without a certificate" >&2; exit 1; fi
has 'NXDOMAIN' "$work/out"; has 'previous setting is back' "$work/out"
grep -qx 'HALOS_HTTPS_NAMES=halos.example.com' "$work/etc-https/https.env" || { echo "the old names weren't put back" >&2; exit 1; }
[ "$(cat "$work/etc-https/https/dns/api_token")" = secret-cf-token-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBB ] || { echo "the old token wasn't put back" >&2; exit 1; }
# A bad name or email is refused before any credential is read or replaced (code review, audit).
if printf 'api_token=new-token-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD\n' | "$ctl" https letsencrypt cloudflare halos.lan --yes > "$work/out" 2>&1; then echo "took halos.lan" >&2; exit 1; fi
if printf 'api_token=new-token-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD\n' | "$ctl" https letsencrypt cloudflare halos.example.com --email bad@ --yes > "$work/out" 2>&1; then echo "took a bad email" >&2; exit 1; fi
[ "$(cat "$work/etc-https/https/dns/api_token")" = secret-cf-token-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBB ] || { echo "a refused command replaced the token" >&2; exit 1; }
# Another provider that never gets a certificate: the first provider's credentials come back.
if printf 'api_key=pk1_x\napi_secret_key=sk1_y\n' | FAKE_ACME_FAIL=1 HALOS_ACME_WAIT=2 "$ctl" https letsencrypt porkbun halos.example.com --yes > "$work/out" 2>&1; then echo "porkbun passed without a certificate" >&2; exit 1; fi
[ "$(cat "$work/etc-https/https/dns/provider")" = cloudflare ] || { echo "the provider switch wasn't put back" >&2; exit 1; }
# A new credential that works replaces the old one for good (no copy kept).
printf 'api_token=new-token-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD\n' | "$ctl" https letsencrypt cloudflare halos.example.com --yes > /dev/null
[ ! -e "$work/etc-https/https/dns/.prev" ] || { echo "the replaced token was kept" >&2; exit 1; }
if "$ctl" https forget-dns --yes > /dev/null 2>&1; then echo "forget-dns ran while in use" >&2; exit 1; fi
"$ctl" https off --yes > /dev/null
"$ctl" https forget-dns --yes > /dev/null
[ -z "$(ls -A "$work/etc-https/https/dns")" ] || { echo "forget-dns left the credentials" >&2; exit 1; }
has '^systemctl try-restart halos-proxy.service$' "$work/log"   # Caddy drops the loaded copy
mkdir -p "$work/etc-https/https/dns"
"$ctl" https forget-dns --yes > "$work/out"; has 'No DNS credentials are saved' "$work/out"
ok "https letsencrypt takes credentials from stdin only, waits for the certificate by name, and puts everything back if none comes"
