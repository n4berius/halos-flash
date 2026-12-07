#!/bin/bash
# Print the manifest digest of an image saved as an OCI archive (build.yml): the digest a
# `skopeo copy --preserve-digests` of it to a registry gets.
# Usage: scripts/archive-digest.sh <image.tar>
set -euo pipefail
if [ "$#" != 1 ] || [ ! -f "$1" ]; then echo "usage: $0 <oci-archive file>" >&2; exit 2; fi
manifest="$(mktemp)"; trap 'rm -f "$manifest"' EXIT
skopeo inspect --raw "oci-archive:$1" > "$manifest"
digest="$(skopeo manifest-digest "$manifest")"
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no digest for $1: $digest" >&2; exit 1; }
echo "$digest"
