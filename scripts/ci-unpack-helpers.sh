#!/bin/bash
# Unpack the helper jobs' artifacts (build.yml: helper-<name>.tar, each holding <name>/) and merge
# them with scripts/build-helpers.sh --merge into <dir>.
# Each tar is unpacked into a folder of its own, and only when every member is under <name>/, so
# one part can't write another's files.
# Usage: scripts/ci-unpack-helpers.sh <folder with helper-*.tar> <dir>
set -euo pipefail
[ "$#" = 2 ] || { echo "usage: $0 <folder with helper-*.tar> <dir>" >&2; exit 2; }
src="$1"; out="$2"
work="$(mktemp -d)"
parts=()
shopt -s nullglob
for f in "$src"/helper-*.tar; do
  name="${f##*/helper-}"; name="${name%.tar}"
  [[ "$name" =~ ^[a-z0-9][a-z0-9-]*$ ]] || { echo "unexpected helper artifact: $f" >&2; exit 1; }
  tar -tf "$f" > "$work/members"
  if grep -v -e "^$name/" -e "^$name\$" "$work/members" > "$work/stray"; then
    echo "$f holds files outside $name/:" >&2; head -n 5 "$work/stray" >&2; exit 1
  fi
  mkdir "$work/$name"
  tar -C "$work/$name" --no-same-owner -xf "$f"
  parts+=("$work/$name/$name")
done
[ "${#parts[@]}" -gt 0 ] || { echo "no helper-*.tar in $src" >&2; exit 1; }
scripts/build-helpers.sh --merge "$out" "${parts[@]}"
