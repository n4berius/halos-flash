#!/bin/bash
# Work out the next release tag, so nobody types one.
# Usage: scripts/next-tag.sh alpha|stable [tags-file]
# tags-file lists every tag (default: git tags). Prints "tag=<tag>".
#
# Tags are v<Halogen version>-<halOS number>-<stage> (v0.20.7-1-stable). Every release builds main
# under the next number: one more than the highest of that Halogen version, in any stage, published
# or not; 1 for a new Halogen version. No promotion (#207): alpha and stable only; the rc and beta
# channels follow stable (scripts/channels.sh).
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
# The highest halOS number of this Halogen version so far, plus one.
n="$(printf '%s\n' "$tags" | sed -nE "s/^v${version//./\\.}-([1-9][0-9]{0,3})-(alpha|rc|stable)$/\\1/p" | sort -n | tail -n 1)"
number=$(( ${n:-0} + 1 ))
[ "$number" -le 9999 ] || { echo "the halOS number for Halogen $version is used up (9999)" >&2; exit 1; }
echo "tag=v$version-$number-$release"
