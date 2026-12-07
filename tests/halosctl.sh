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

"$ctl" version > "$work/out"
has '^halOS 0\.19\.0, npu edition' "$work/out"; has '^Channel: +none, pinned' "$work/out"
has '^Rollback: +ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 \(0.18.23\)' "$work/out"
has '^Next boot: +no change staged' "$work/out"
# --json: the same facts for the console; a control character in a label doesn't reach it.
host "$(dep 'ghcr.io/n4berius/halos-flash:0.19.0-alpha.1' '0.19.0\u001b]52;c;x\u0007' sha256:aaa)" null \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/status.json"
"$ctl" version --json > "$work/out"
jq -e '.release == "0.19.0]52;c;x" and .edition == "npu" and .channel == null and .halogen.version == "0.19.0"
  and .booted.ref == "ghcr.io/n4berius/halos-flash:0.19.0-alpha.1" and .booted.digest == "sha256:aaa"
  and .staged == null and .rollback.version == "0.18.23" and .signatures_checked == true
  and .rollback_queued == false and .kernel == "fedora"' "$work/out" > /dev/null \
  || { cat "$work/out" >&2; echo "version --json is wrong" >&2; exit 1; }
if "$ctl" upgrade --json > "$work/out" 2>&1; then echo "--json went with upgrade" >&2; exit 1; fi
has 'json goes with version' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" null \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/status.json"
ok "version --json gives the release, channel and images as JSON, printable only"
echo HALOS_RELEASE=0.19.0-alpha.1 >> "$work/release.env"
"$ctl" > "$work/out"; has '^halOS 0\.19\.0-alpha\.1,' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 '0.19.0\u001b[2J' sha256:aaa)" > "$work/s.json"
cp "$work/status.json" "$work/keep.json"; cp "$work/s.json" "$work/status.json"
sed -i '/^HALOS_RELEASE/d' "$work/release.env"; "$ctl" version > "$work/out"
if grep -q $'\e' "$work/out"; then echo "an escape code from bootc status got through" >&2; exit 1; fi
has '^halOS 0\.19\.0\[2J,' "$work/out"
echo HALOS_RELEASE=0.19.0-alpha.1 >> "$work/release.env"; cp "$work/keep.json" "$work/status.json"
ok "version shows the release, edition, channel and rollback image"

if FAKE_UID=1000 "$ctl" version > "$work/out" 2>&1; then echo "ran without root" >&2; exit 1; fi
has 'sudo' "$work/out"
: > "$work/log"
if "$ctl" switch beta < /dev/null > "$work/out" 2>&1; then echo "switched without confirming" >&2; exit 1; fi
has 'add --yes' "$work/out"; hasnt 'bootc switch' "$work/log"
if "$ctl" switch gamma --yes > "$work/out" 2>&1; then echo "took an unknown channel" >&2; exit 1; fi
if "$ctl" switch rc --yes > "$work/out" 2>&1; then echo "switched to a missing image" >&2; exit 1; fi
has 'manifest unknown' "$work/out"; has 'Is there a release for it yet' "$work/out"; hasnt 'bootc switch' "$work/log"
if "$ctl" switch edge --yes > "$work/out" 2>&1; then echo "switched past a registry error" >&2; exit 1; fi
has '403 Forbidden' "$work/out"
if "$ctl" rollback --to '0.19; reboot' --yes > "$work/out" 2>&1; then echo "took a bad version" >&2; exit 1; fi
[ ! -e "$work/history" ] || { echo "history written for refused changes" >&2; exit 1; }
FAKE_UID=1000 "$ctl" --help > "$work/out"; has '^usage: halosctl' "$work/out"
: > "$work/log"; "$ctl" version > /dev/null
[ "$(grep -c '^bootc status' "$work/log")" = 1 ] || { echo "bootc status was read more than once" >&2; exit 1; }
for extra in "rollback 0.19.0-alpha.1 --yes" "upgrade now --yes" "version beta"; do
  # shellcheck disable=SC2086
  if "$ctl" $extra > "$work/out" 2>&1; then echo "ignored the extra word in: $extra" >&2; exit 1; fi
  has 'unexpected' "$work/out"
done
: > "$work/log"
if "$ctl" upgrade --reboot < /dev/null > "$work/out" 2>&1; then echo "upgraded without confirming" >&2; exit 1; fi
hasnt '^bootc upgrade$' "$work/log"; hasnt 'systemctl reboot' "$work/log"
: > "$work/log"
FAKE_NO_UPDATE=1 "$ctl" upgrade < /dev/null > "$work/out" 2>&1 || { echo "upgrade failed with nothing new" >&2; cat "$work/out" >&2; exit 1; }
has 'Already up to date' "$work/out"; hasnt 'add --yes' "$work/out"; hasnt '^bootc upgrade$' "$work/log"
if FAKE_CHECK_FAILS=1 "$ctl" upgrade --yes > "$work/out" 2>&1; then echo "a failed check passed" >&2; exit 1; fi
has '403 Forbidden' "$work/out"; has 'could not check' "$work/out"
cp "$work/status.json" "$work/keep2.json"
host "$(dep ghcr.io/n4berius/halos-flash:alpha 0.19.0-alpha.3 sha256:aaa)" \
  "$(dep ghcr.io/n4berius/halos-flash:alpha 0.19.0-alpha.4 sha256:new4)" > "$work/status.json"
FAKE_NO_UPDATE=1 "$ctl" upgrade < /dev/null > "$work/out" 2>&1
has 'already staged: .*0.19.0-alpha.4.*reboot' "$work/out"; hasnt 'Already up to date' "$work/out"
cp "$work/keep2.json" "$work/status.json"
ok "help needs no root, bootc status is read once, extra words are refused, upgrade asks first, doesn't ask when nothing is new, names a staged update, and shows a failed check"
ok "it needs root, a confirmation, a known channel and an image that exists, and shows registry errors"

"$ctl" switch beta --yes > "$work/out"; has "beta releases are no longer made" "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta$' "$work/log"
has 'next reboot' "$work/out"; hasnt 'systemctl reboot' "$work/log"
has 'switch +ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 \(0.19.0\) -> ghcr.io/n4berius/halos-flash:beta \(0.19.0-beta.1\) +\(by owner\)' "$work/history"
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" null \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/base.json"
cp "$work/base.json" "$work/status.json"
FAKE_PUSHED_DIGEST=sha256:moved FAKE_LABEL_TAIL=$'\e[2J' "$ctl" switch beta --yes > "$work/out"
has 'changed in the registry' "$work/out"
if grep -q $'\e' "$work/out" "$work/history"; then echo "an escape code from a label got through" >&2; exit 1; fi
sed -i '$d' "$work/history"; cp "$work/base.json" "$work/status.json"
ok "switch beta stages the beta image, records it, and waits for a reboot; a moved tag is reported"

"$ctl" switch linux-next --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:linux-next$' "$work/log"
has 'development line' "$work/out"
"$ctl" version > "$work/out"; has '^Next boot: +ghcr.io/n4berius/halos-flash:linux-next' "$work/out"
sed -i '$d' "$work/history"; cp "$work/base.json" "$work/status.json"; : > "$work/log"
ok "switch linux-next stages the console's development line"

"$ctl" switch kernel-next --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:kernel-next$' "$work/log"
has 'test kernel' "$work/out"
"$ctl" version > "$work/out"; has '^Next boot: +ghcr.io/n4berius/halos-flash:kernel-next' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:kernel-next-no-npu 0.19.0 sha256:kkk)" > "$work/status.json"
"$ctl" version > "$work/out"; has '^Channel: +kernel-next$' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:kernel-next 0.19.0 sha256:kkk)" > "$work/status.json"; : > "$work/log"
"$ctl" npu off --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:kernel-next-no-npu$' "$work/log"
sed -i '$d' "$work/history"
sed -i '$d' "$work/history"; cp "$work/base.json" "$work/status.json"
ok "switch kernel-next stages the test-kernel image with a note, version names the channel, and npu off keeps it"

sed -i 's/=npu/=no-npu/' "$work/release.env"
"$ctl" switch release --yes --reboot > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:stable-no-npu$' "$work/log"; has '^systemctl reboot$' "$work/log"
: > "$work/log"
cp "$work/base.json" "$work/status.json"
FAKE_FETCH=activating "$ctl" switch release --yes --reboot > "$work/out"
has 'Not rebooting' "$work/out"; hasnt '^systemctl reboot$' "$work/log"
sed -i 's/=no-npu/=npu/' "$work/release.env"
cp "$work/base.json" "$work/status.json"
ok "release means stable, the no-NPU edition keeps its suffix, and no reboot during a download"

host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" null \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" true > "$work/status.json"
"$ctl" version > "$work/out"; has '^Next boot: +ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 \(0.18.23\) \(rollback queued\)' "$work/out"
: > "$work/log"
if "$ctl" rollback --yes > "$work/out" 2>&1; then echo "a second rollback undid the first" >&2; exit 1; fi
has 'already queued' "$work/out"; hasnt '^bootc rollback$' "$work/log"
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" \
  "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe)" \
  "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/status.json"
"$ctl" switch beta --yes > "$work/out"; has 'Already on beta' "$work/out"   # beta is staged
"$ctl" rollback --yes > "$work/out"
has 'drops the update staged for the next boot: ghcr.io/n4berius/halos-flash:beta' "$work/out"
has '^bootc rollback$' "$work/log"; has 'rollback .*-> ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2' "$work/history"
"$ctl" rollback --to 0.19.0-alpha.1 --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe$' "$work/log"; has 'pins' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" > "$work/status.json"
if "$ctl" rollback --yes > "$work/out" 2>&1; then echo "rolled back to nothing" >&2; exit 1; fi
has 'no previous image' "$work/out"
# Release names since November 2026 (<Halogen>-<halOS number>-<stage>): --to takes them, and a
# machine pinned to one keeps its exact release in the other edition. The history is put back after.
cp "$work/history" "$work/history.keep"
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.7-1-stable sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" rollback --to 0.20.7-3-alpha --yes > "$work/out"
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.20.7-3-alpha$' "$work/log"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe$' "$work/log"
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.7-1-stable sha256:aaa)" > "$work/status.json"
for bad in 0.20.7-r2 0.20.7-0-alpha 0.20.7-2-beta 0.20.7-2; do
  if "$ctl" rollback --to "$bad" --yes > "$work/out" 2>&1; then echo "took rollback --to $bad" >&2; exit 1; fi
  has 'not a release' "$work/out"
done
host "$(dep ghcr.io/n4berius/halos-flash:0.20.7-2-stable 0.20.7-2-stable sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" npu off --yes > "$work/out"
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.20.7-2-stable-no-npu' "$work/log"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe$' "$work/log"
# Pinned by digest to an exact stable (what rollback --to does): npu off keeps that exact release.
host "$(dep ghcr.io/n4berius/halos-flash@sha256:aaa 0.20.7-2-stable sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" npu off --yes > "$work/out"
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.20.7-2-stable-no-npu' "$work/log"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe$' "$work/log"
# rollback --to an exact stable warns it gets no weekly fixes; the plain version is followed, not pinned.
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.7-1-stable sha256:aaa)" > "$work/status.json"
"$ctl" rollback --to 0.20.7-2-stable --yes > "$work/out"; has 'no weekly Fedora fixes.*rollback --to 0\.20\.7$' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.7-1-stable sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" rollback --to 0.20.7 --yes > "$work/out"; has '^This follows 0\.20\.7' "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:0.20.7$' "$work/log"
mv "$work/history.keep" "$work/history"
ok "a queued rollback is shown and not undone by a second one; a dropped staged update is named"
ok "rollback goes to the previous image, --to pins an exact release by digest, and says when there is none"

host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
"$ctl" version > "$work/out"; has '^Channel: +beta' "$work/out"
"$ctl" upgrade --yes > "$work/out"; has 'No new update' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" \
  "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-rc.1 sha256:ccc)" > "$work/next.json"
"$ctl" upgrade --yes > "$work/out"; has 'next reboot' "$work/out"
has 'upgrade .*:beta \(0.19.0-beta.1\) -> ghcr.io/n4berius/halos-flash:beta \(0.19.0-rc.1\)' "$work/history"
"$ctl" version > "$work/out"; has '^Next boot: +ghcr.io/n4berius/halos-flash:beta \(0.19.0-rc.1\)' "$work/out"
"$ctl" history > "$work/out"; [ "$(wc -l < "$work/out")" = 6 ] || { cat "$work/out" >&2; exit 1; }
"$ctl" switch beta > "$work/out"; has 'Already on beta' "$work/out"
: > "$work/log"; "$ctl" upgrade --yes > "$work/out"; has 'No new update' "$work/out"
"$ctl" history > "$work/out"; [ "$(wc -l < "$work/out")" = 6 ] || { echo "an unchanged upgrade was recorded" >&2; exit 1; }
host "$(dep ghcr.io/n4berius/halogen-flash-bootc:0.18.23-alpha.2 0.18.23 sha256:old)" > "$work/status.json"
"$ctl" switch beta --yes > /dev/null; has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta$' "$work/log"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.2 sha256:new)" > "$work/status.json"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.2 sha256:new)" \
  "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb | sed 's/2026-11-05T16/2026-11-01T16/')" > "$work/next.json"
"$ctl" upgrade --yes > "$work/out"; has 'Warning: the staged image was built before' "$work/out"
ok "upgrade stages the channel's newest release and records it; history lists every change; an old-name install switches to halos-flash"
# Under sudo the test hooks are ignored: the history the test points at is never read.
echo "TESTHOOK-HISTORY" > "$work/hook-history"
HALOS_HISTORY="$work/hook-history" SUDO_COMMAND=/usr/bin/halosctl "$ctl" history > "$work/out" 2>&1 || true
if grep -q TESTHOOK-HISTORY "$work/out"; then echo "halosctl took a test hook under sudo" >&2; exit 1; fi
HALOS_HISTORY="$work/hook-history" "$ctl" history > "$work/out" 2>&1; grep -q TESTHOOK-HISTORY "$work/out" || { echo "the hook check itself didn't work" >&2; exit 1; }
ok "under sudo halosctl ignores its test hooks"

# Signatures (#46): an install from before the check has an "insecure" spec. Its first upgrade is a
# switch to the same name with the check on, which also fetches the newest image of that name.
: > "$work/log"
FAKE_SIG=insecure host "$(dep ghcr.io/n4berius/halos-flash:beta-no-npu 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
"$ctl" upgrade --check > "$work/out"; has "doesn't check halOS's signature" "$work/out"; hasnt 'bootc (switch|upgrade)' "$work/log"
if "$ctl" upgrade < /dev/null > "$work/out" 2>&1; then echo "turned the check on without confirming" >&2; exit 1; fi
hasnt 'bootc switch' "$work/log"
FAKE_STAGED_EDITION=no-npu "$ctl" upgrade --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta-no-npu$' "$work/log"; hasnt 'bootc upgrade' "$work/log"
has 'upgrade .*:beta-no-npu \(0.19.0-beta.1\) -> ghcr.io/n4berius/halos-flash:beta-no-npu' "$work/history"
: > "$work/log"; FAKE_NO_UPDATE=1 "$ctl" upgrade --yes > "$work/out"; has 'already staged' "$work/out"; hasnt 'bootc switch' "$work/log"
# With a change staged (here npu off), the check goes on for what boots next, not what runs.
: > "$work/log"
FAKE_SIG=insecure host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" \
  "$(dep ghcr.io/n4berius/halos-flash:beta-no-npu 0.19.0-beta.1 sha256:ccc)" > "$work/status.json"
"$ctl" upgrade --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta-no-npu$' "$work/log"
# Pinned by digest, here a no-NPU build: the same build, now checked, whatever its edition.
FAKE_SIG=insecure host "$(dep ghcr.io/n4berius/halos-flash@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd 0.19.0-beta.1 sha256:ddd)" > "$work/status.json"
FAKE_STAGED_EDITION=no-npu "$ctl" upgrade --yes > "$work/out" || { cat "$work/out" >&2; exit 1; }
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:d{64}$' "$work/log"
# A removed or changed policy: bootc would refuse; halosctl says how to restore it, and changes nothing.
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.0 sha256:aaa)" > "$work/status.json"
: > "$work/log"; echo '{"default":[{"type":"insecureAcceptAnything"}]}' > "$work/policy.json"
for cmd in "switch beta" "upgrade"; do
  # shellcheck disable=SC2086 # two words on purpose
  if HALOS_POLICY="$work/policy.json" "$ctl" $cmd --yes > "$work/out" 2>&1; then echo "$cmd ran without the policy" >&2; exit 1; fi
  has '/usr/etc/containers/policy.json' "$work/out"
done
hasnt 'bootc (switch|upgrade$)' "$work/log"
# An unsigned image is refused by bootc: say why, and record nothing.
lines="$(wc -l < "$work/history")"
if FAKE_REJECT=1 "$ctl" rollback --to 0.19.0-alpha.1 --yes > "$work/out" 2>&1; then echo "an unsigned image was taken" >&2; exit 1; fi
has "isn't signed with halOS's key" "$work/out"; has '0.19.1-alpha.3' "$work/out"
[ "$(wc -l < "$work/history")" = "$lines" ] || { echo "a refused switch was recorded" >&2; exit 1; }
"$ctl" version > "$work/out"; has '^Signatures: checked' "$work/out"
FAKE_SIG=insecure host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.0 sha256:aaa)" > "$work/status.json"
"$ctl" version > "$work/out"; has '^Signatures: not checked yet' "$work/out"
# A policy whose rule names another key file is refused too.
jq '.transports.docker["ghcr.io/n4berius/halos-flash"][0].keyPath = "/tmp/other.pub"' "$repo/files/etc/containers/policy.json" > "$work/policy.json"
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.0 sha256:aaa)" > "$work/status.json"
if HALOS_POLICY="$work/policy.json" "$ctl" switch beta --yes > "$work/out" 2>&1; then echo "took a policy with another key" >&2; exit 1; fi
# An older build under the same name (the first signed upgrade) is named, and --reboot waits for
# a look; another channel or rollback --to being older is normal.
FAKE_STAGED_TS=2026-10-01T00:00:00Z "$ctl" switch beta --yes > "$work/out"; hasnt 'built before' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.0 sha256:aaa)" > "$work/status.json"
FAKE_STAGED_TS=2026-10-01T00:00:00Z "$ctl" rollback --to 0.19.0-beta.1 --yes > "$work/out"; hasnt 'built before' "$work/out"
FAKE_SIG=insecure host "$(dep ghcr.io/n4berius/halos-flash:beta 0.20.0 sha256:aaa)" > "$work/status.json"; : > "$work/log"
FAKE_STAGED_TS=2026-10-01T00:00:00Z "$ctl" upgrade --yes --reboot > "$work/out"; has 'built before the one running' "$work/out"
hasnt 'systemctl reboot' "$work/log"
# A replaced public key file is refused too, when the image's copy is there to compare with.
host "$(dep ghcr.io/n4berius/halos-flash:stable 0.20.0 sha256:aaa)" > "$work/status.json"
echo other > "$work/key.pub"
if HALOS_KEY="$work/key.pub" HALOS_IMAGE_KEY="$repo/files/etc/pki/containers/halos-flash.pub" "$ctl" switch beta --yes > "$work/out" 2>&1; then
  echo "took a replaced key file" >&2; exit 1
fi
has "isn't halOS's key" "$work/out"
ok "every switch asks bootc to check signatures; the first upgrade turns the check on (by tag or digest); a missing or changed policy or an unsigned image is explained; version says whether updates are checked; an older build is named"

# npu on|off: the other edition on the same channel, or the same exact release (pinned by digest).
mkdir -p "$work/sys/bus/pci/devices/0000:c5:00.1"
export HALOGEN_SYS="$work/sys"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
: > "$work/log"
"$ctl" npu off --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta-no-npu$' "$work/log"
has 'stay in /srv/models' "$work/out"; has 'npu-off .*:beta \(0.19.0-beta.1\) -> ghcr.io/n4berius/halos-flash:beta-no-npu' "$work/history"
"$ctl" npu off --yes > "$work/out"; has 'Already the no-npu edition at the next boot' "$work/out"
# A channel switch while npu off is staged keeps the no-NPU edition.
: > "$work/log"; "$ctl" switch release --yes > /dev/null
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:stable-no-npu$' "$work/log"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
"$ctl" npu on --yes > "$work/out"; has 'Already the npu edition\.' "$work/out"
if "$ctl" npu sideways --yes > "$work/out" 2>&1; then echo "took npu sideways" >&2; exit 1; fi
if "$ctl" npu --yes > "$work/out" 2>&1; then echo "took npu with no word" >&2; exit 1; fi
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" npu off --yes > "$work/out"
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.19.0-alpha.1-no-npu' "$work/log"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:fefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefe$' "$work/log"
# On a pinned machine npu off stages a digest, whose edition can't be read back: npu on, switch
# and rollback --to must refuse rather than guess (the IOMMU could stay off against the ask).
for again in "npu on" "npu off" "switch beta" "rollback --to 0.19.0-alpha.1"; do
  : > "$work/log"
  # shellcheck disable=SC2086
  if "$ctl" $again --yes > "$work/out" 2>&1; then echo "$again guessed the edition of a staged digest" >&2; exit 1; fi
  has 'reboot to it first' "$work/out"; hasnt 'bootc switch' "$work/log"
done
# With an edition label on the staged image, its edition is read instead of guessed.
cp "$work/status.json" "$work/pinned.json"
: > "$work/log"
FAKE_STAGED_EDITION=no-npu "$ctl" npu off --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
has 'Already the no-npu edition at the next boot' "$work/out"; hasnt 'bootc switch' "$work/log"
FAKE_STAGED_EDITION=no-npu "$ctl" switch beta --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta-no-npu$' "$work/log"
cp "$work/pinned.json" "$work/status.json"; : > "$work/log"
FAKE_STAGED_EDITION=no-npu "$ctl" npu on --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
# The staged build's own release (its version label), which the fake bootc gives every switch.
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.19.0-beta.1 *$' "$work/log"; has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash@sha256:' "$work/log"
cp "$work/pinned.json" "$work/status.json"
# A staged rollback --to to another release keeps that release when the edition changes.
host "$(dep ghcr.io/n4berius/halos-flash:0.19.1-alpha.3 0.19.1-alpha.3 sha256:aaa)" \
  "$(dep ghcr.io/n4berius/halos-flash@sha256:1111111111111111111111111111111111111111111111111111111111111111 0.19.0-alpha.1 sha256:111)" > "$work/status.json"
: > "$work/log"
FAKE_STAGED_EDITION=npu "$ctl" npu off --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
has 'skopeo .*docker://ghcr.io/n4berius/halos-flash:0.19.0-alpha.1-no-npu *$' "$work/log"
hasnt 'skopeo .*0.19.1-alpha.3-no-npu' "$work/log"
# Offline, it says so rather than blaming the image.
if FAKE_STAGED_FAILS=1 "$ctl" npu off --yes > "$work/out" 2>&1; then echo "guessed the edition offline" >&2; exit 1; fi
has 'check the network' "$work/out"
cp "$work/pinned.json" "$work/status.json"
# A tag whose image says it is the other edition is refused; an image without the label is taken.
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"; : > "$work/log"
if FAKE_EDITION=npu "$ctl" npu off --yes > "$work/out" 2>&1; then echo "switched to an image labelled the wrong edition" >&2; exit 1; fi
has 'is the npu edition in the registry, not no-npu' "$work/out"; hasnt 'bootc switch' "$work/log"
FAKE_EDITION='' "$ctl" npu off --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta-no-npu$' "$work/log"; has 'After: .*\(0\.19\.0-beta\.1\)' "$work/out"
# A channel tag whose image has the test kernel (same key) is refused; kernel-next itself and an
# image without the label are taken.
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0-alpha.1 0.19.0 sha256:aaa)" > "$work/status.json"; : > "$work/log"
if FAKE_KERNEL=next "$ctl" switch beta --yes > "$work/out" 2>&1; then echo "switched a channel to a test-kernel image" >&2; exit 1; fi
has 'has the next kernel in the registry, not fedora' "$work/out"; hasnt 'bootc switch' "$work/log"
if FAKE_KERNEL=fedora "$ctl" switch kernel-next --yes > "$work/out" 2>&1; then echo "took Fedora's kernel for kernel-next" >&2; exit 1; fi
hasnt 'bootc switch' "$work/log"
if FAKE_KERNEL=next-7.5 "$ctl" switch beta --yes > "$work/out" 2>&1; then echo "took an unknown kernel label" >&2; exit 1; fi
has "kernel label halosctl doesn't know" "$work/out"; hasnt 'bootc switch' "$work/log"
FAKE_KERNEL='' "$ctl" switch beta --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; exit 1; }
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta$' "$work/log"
cp "$work/pinned.json" "$work/status.json"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.2 sha256:ccc)" > "$work/status.json"
"$ctl" npu off --yes > "$work/out"; has 'Staged for the next boot, and replaced by this: ghcr.io/n4berius/halos-flash:beta \(0.19.0-beta.2\)' "$work/out"
has 'can read all of it' "$work/out"
host "$(dep ghcr.io/n4berius/halos-flash@sha256:aaa 0.19.0 sha256:aaa)" > "$work/status.json"
sed -i 's/^HALOS_RELEASE=.*/HALOS_RELEASE=0.19.1-dev.abc1234/' "$work/release.env"
host "$(dep ghcr.io/n4berius/halos-flash@sha256:aaa 0.19.1-dev.abc1234 sha256:aaa)" > "$work/status.json"
if "$ctl" npu off --yes > "$work/out" 2>&1; then echo "guessed a tag for an untagged build" >&2; exit 1; fi
has 'Follow a channel first' "$work/out"
# A stable rebuild (0.19.0-r2) pinned by digest: its images carry the plain version's tag.
sed -i 's/^HALOS_RELEASE=.*/HALOS_RELEASE=0.19.0-r2/' "$work/release.env"
host "$(dep ghcr.io/n4berius/halos-flash@sha256:aaa 0.19.0-r2 sha256:aaa)" > "$work/status.json"; : > "$work/log"
"$ctl" npu off --yes > "$work/out" 2>&1 || { cat "$work/out" >&2; echo "a pinned -r2 stable had no tag for the other edition" >&2; exit 1; }
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:0.19.0-no-npu$' "$work/log"
sed -i 's/^HALOS_RELEASE=.*/HALOS_RELEASE=0.19.0-alpha.1/' "$work/release.env"
# npu on from the no-NPU edition warns on a machine with no NPU, not on one with it.
sed -i 's/=npu/=no-npu/' "$work/release.env"
host "$(dep ghcr.io/n4berius/halos-flash:beta-no-npu 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
: > "$work/log"; "$ctl" npu on --yes > "$work/out"
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:beta$' "$work/log"; has 'shows no AMD NPU' "$work/out"
printf '0x1022\n' > "$work/sys/bus/pci/devices/0000:c5:00.1/vendor"; printf '0x17f0\n' > "$work/sys/bus/pci/devices/0000:c5:00.1/device"
host "$(dep ghcr.io/n4berius/halos-flash:beta-no-npu 0.19.0-beta.1 sha256:bbb)" > "$work/status.json"
"$ctl" npu on --yes > "$work/out"; hasnt 'shows no AMD NPU' "$work/out"
sed -i 's/=no-npu/=npu/' "$work/release.env"
# A plain version tag keeps moving; a queued rollback must boot first.
host "$(dep ghcr.io/n4berius/halos-flash:0.19.0 0.19.0 sha256:aaa)" > "$work/status.json"
: > "$work/log"; "$ctl" npu off --yes > /dev/null
has '^bootc switch --enforce-container-sigpolicy ghcr.io/n4berius/halos-flash:0.19.0-no-npu$' "$work/log"
host "$(dep ghcr.io/n4berius/halos-flash:beta 0.19.0-beta.1 sha256:bbb)" null \
  "$(dep ghcr.io/n4berius/halos-flash:alpha 0.19.0-alpha.1 sha256:aaa)" true > "$work/status.json"
: > "$work/log"
if "$ctl" npu off --yes > "$work/out" 2>&1; then echo "npu ignored a queued rollback" >&2; exit 1; fi
has 'rollback is queued' "$work/out"; hasnt 'bootc switch' "$work/log"
ok "npu off/on switch edition on the same channel or pinned release, keep it through a later channel switch, refuse an untagged build, and warn when there is no NPU"

# power: the firmware's power profile, saved in /etc/halos and set at once by platform-profile.
acpi="$work/sys/firmware/acpi"; mkdir -p "$acpi"
export HALOS_PROFILE_FILE="$work/etc-halos/platform-profile" HALOS_PLATFORM_PROFILE="$repo/files/usr/libexec/halogen/platform-profile"
echo balanced > "$acpi/platform_profile"; echo 'low-power balanced performance' > "$acpi/platform_profile_choices"
: > "$work/log"; "$ctl" power > "$work/out"
has '^Power profile: balanced$' "$work/out"; has 'performance \(the default\)' "$work/out"; has 'They differ' "$work/out"
hasnt 'bootc' "$work/log"
"$ctl" power performance > "$work/out"
[ "$(cat "$acpi/platform_profile")" = performance ] || { echo "power did not set the profile" >&2; exit 1; }
[ "$(cat "$HALOS_PROFILE_FILE")" = performance ] || { echo "power did not save the choice" >&2; exit 1; }
has 'power +balanced -> performance' "$work/history"
"$ctl" power low-power > "$work/out"; has 'serves slower at low-power' "$work/out"
"$ctl" power low-power > "$work/out"; has '^Already low-power' "$work/out"
echo 'balanced performance' > "$acpi/platform_profile_choices"
if "$ctl" power low-power > "$work/out" 2>&1; then echo "set a profile the firmware does not offer" >&2; exit 1; fi
has 'does not offer low-power' "$work/out"
if "$ctl" power 'quiet;reboot' > "$work/out" 2>&1; then echo "took an unknown profile" >&2; exit 1; fi
if "$ctl" power balanced extra > "$work/out" 2>&1; then echo "took two profiles" >&2; exit 1; fi
if "$ctl" power balanced --reboot > "$work/out" 2>&1; then echo "took --reboot, which power ignores" >&2; exit 1; fi
[ "$(cat "$HALOS_PROFILE_FILE")" = low-power ] || { echo "a refused change was saved" >&2; exit 1; }
if FAKE_UID=1000 "$ctl" power balanced > "$work/out" 2>&1; then echo "ran without root" >&2; exit 1; fi
# At boot: the saved choice, performance when none, and a choice the firmware lacks fails loudly.
"$HALOS_PLATFORM_PROFILE" apply 2> "$work/out" && { echo "applied a profile the firmware lacks" >&2; exit 1; }
has 'not a profile this firmware offers' "$work/out"; [ "$(cat "$acpi/platform_profile")" = low-power ]
rm "$HALOS_PROFILE_FILE"; "$HALOS_PLATFORM_PROFILE" apply; [ "$(cat "$acpi/platform_profile")" = performance ]
# Firmware without performance: the default is no error, and the profile stays as it is.
echo 'low-power balanced' > "$acpi/platform_profile_choices"; echo balanced > "$acpi/platform_profile"
"$HALOS_PLATFORM_PROFILE" apply > "$work/out"; has 'no performance profile' "$work/out"; [ "$(cat "$acpi/platform_profile")" = balanced ]
rm "$acpi/platform_profile"; "$HALOS_PLATFORM_PROFILE" apply
if "$ctl" power > "$work/out" 2>&1; then echo "showed a profile on a machine without one" >&2; exit 1; fi
has 'offers no power profile' "$work/out"
ok "power shows, saves and sets the firmware profile at once, refuses one the firmware lacks, and boot applies the choice or performance"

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

# dashboard: the service only. Its port stays as the image sets it (open), so halosctl never makes
# the firewall's zone file a local change that later images couldn't update.
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; d="$FAKE/dash-on"
  case "$*" in *"is-enabled halos-dashboard"*) [ -e "$d" ] && echo enabled || echo disabled ;;
    *"is-active halos-dashboard"*) [ -e "$d" ] && echo active || echo inactive ;;
    *"enable --now halos-dashboard"*) [ -z "${FAKE_DASH_FAIL:-}" ] || exit 1; touch "$d" ;;
    *"disable --now halos-dashboard"*) rm -f "$d" ;; *is-active*) echo "${FAKE_FETCH:-inactive}" ;; esac'
f firewall-cmd 'echo "firewall-cmd $*" >> "$FAKE/log"; exit 252'
f hostname 'echo "192.0.2.7 fd00::7"'
: > "$work/log"; "$ctl" dashboard > "$work/out"; has '^Dashboard: off' "$work/out"
"$ctl" dashboard on > "$work/out"; has 'http://192.0.2.7:8732' "$work/out"; has 'no login' "$work/out"
has 'enable --now halos-dashboard.service' "$work/log"; has 'dashboard +off -> on +\(by owner\)' "$work/history"
"$ctl" dashboard > "$work/out"; has '^Dashboard: on \(active\), at http://192.0.2.7:8732' "$work/out"
"$ctl" dashboard on > "$work/out"; has 'already on' "$work/out"
[ "$(grep -cE 'dashboard +off -> on' "$work/history")" = 1 ] || { echo "a second on was recorded" >&2; exit 1; }
"$ctl" dashboard off > "$work/out"; has 'port 8732 now says so' "$work/out"; [ ! -e "$work/dash-on" ]
has 'dashboard +on -> off' "$work/history"
"$ctl" dashboard off > "$work/out"; has 'already off' "$work/out"
hasnt 'firewall-cmd' "$work/log"
if FAKE_DASH_FAIL=1 "$ctl" dashboard on > "$work/out" 2>&1; then echo "a failed start passed" >&2; exit 1; fi
has "didn't start" "$work/out"
for bad in "on off" "maybe" "on --reboot" "on --yes"; do
  # shellcheck disable=SC2086 # the words are the arguments
  if "$ctl" dashboard $bad > /dev/null 2>&1; then echo "took dashboard $bad" >&2; exit 1; fi
done
if FAKE_UID=1000 "$ctl" dashboard on > /dev/null 2>&1; then echo "ran without root" >&2; exit 1; fi
ok "dashboard on/off starts or stops it without touching the firewall, records changes, and shows the address"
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
has 'restart halos-proxy.service' "$work/log"; has 'https +off -> self-signed' "$work/history" && has 'try-restart halos-dashboard.service' "$work/log"
has '^HTTPS: on, with halOS.s own authority' "$work/out"; has 'Authority.s fingerprint \(SHA-256\): ([0-9A-F]{2}:){31}[0-9A-F]{2}' "$work/out"
has 'Names and addresses covered: .*192\.0\.2\.7.*laptop\.example' "$work/out"
"$ctl" https ca > "$work/out"; has 'BEGIN CERTIFICATE' "$work/out"
"$ctl" dashboard on > "$work/out"; has 'https://192.0.2.7:8732' "$work/out"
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
