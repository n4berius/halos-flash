#!/bin/bash
# Work out the next release tag, so nobody types one.
# Usage: scripts/next-tag.sh alpha|stable [tags-file]
# tags-file lists every tag (default: git tags), used for numbering.
# Prints "tag=<tag>".
#
# Tags are v<Halogen version>-<halOS number>-<stage> (v0.20.7-1-stable, v0.20.7-2-alpha; owner's
# decision, November 2026). Every release builds main under the next halOS number: one more than
# the highest any tag of that Halogen version has, in any stage, published or not. It starts at 1
# for each new Halogen version.
# Releases are cut from main, never promoted (owner's decision, December 2026, #207): alpha and
# stable only. There is no rc or beta step any more: old rc and beta tags stay, and the rc and
# beta channels follow stable (scripts/channels.sh).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
cd "$here/.."
release="${1:?usage: next-tag.sh alpha|stable [tags-file]}"
if [ -n "${2:-}" ]; then tags="$(cat "$2")"; else tags="$(git tag -l 'v*')"; fi
case "$release" in
  alpha|stable) ;;
  rc|beta) echo "$release releases are no longer made: release an alpha or a stable from main" >&2; exit 1 ;;
  *) echo "unknown release: $release (alpha or stable)" >&2; exit 1 ;;
esac

# shellcheck source=versions.env
version="$(. ./versions.env; echo "$HALOGEN_VERSION")"
# Highest halOS number of this Halogen version in any tag so far, then one more.
n="$(printf '%s\n' "$tags" | sed -nE "s/^v${version//./\\.}-([1-9][0-9]{0,3})-(alpha|rc|stable)$/\\1/p" | sort -n | tail -n 1)"
number=$(( ${n:-0} + 1 ))
[ "$number" -le 9999 ] || { echo "the halOS number for Halogen $version is used up (9999)" >&2; exit 1; }
echo "tag=v$version-$number-$release"
