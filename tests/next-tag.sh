#!/bin/bash
# The next release tag, against made-up tag lists (not this checkout's).
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source=versions.env
. ./versions.env
v="$HALOGEN_VERSION"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
check() {  # release expected-tag tags...
  printf '%s\n' "${@:3}" > "$work/tags"
  got="$(scripts/next-tag.sh "$1" "$work/tags")"
  [ "$got" = "tag=$2" ] || { echo "$1 with ${*:3}: got '$got', expected tag=$2" >&2; exit 1; }
}
# Every release: the next halOS number of versions.env's Halogen version, counted over every stage
# (old rc tags included), built from main.
check alpha "v$v-1-alpha" "v$v" "v$v-r2" "v$v-rc.1" "v$v-alpha.3"
check alpha "v$v-2-alpha" "v$v-1-stable" "v$v-1-rc" "v$v-1-alpha"
check stable "v$v-3-stable" "v$v-2-alpha" "v$v-1-stable" "v$v-1-rc"
check stable "v$v-11-stable" "v$v-10-rc" "v$v-9-alpha"
check stable "v$v-1-stable" "v0.0.1-7-alpha"
for bad in rc beta gamma; do
  : > "$work/tags"
  if scripts/next-tag.sh "$bad" "$work/tags" > /dev/null 2>&1; then echo "accepted: $bad" >&2; exit 1; fi
done
# A tag it makes is one the release workflow accepts, and moves a channel.
printf '%s\n' "v$v-4-alpha" "v$v-3-stable" > "$work/tags"
for r in alpha stable; do
  t="$(scripts/next-tag.sh "$r" "$work/tags" | sed -n 's/^tag=//p')"
  scripts/release-info.sh "$t" > /dev/null
  [ "$(scripts/channels.sh "$t" "$work/tags")" != "" ] || { echo "$t would move no channel" >&2; exit 1; }
done
echo "ok: every release takes the next halOS number from main, alpha or stable only; rc and beta are refused"
