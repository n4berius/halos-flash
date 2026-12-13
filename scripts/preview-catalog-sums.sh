#!/bin/bash
# Writes files/usr/share/halogen/preview-catalog.sums: for each preview checkpoint in preview-catalog,
# the hash and size of every file a pull takes at the listed commit, from Hugging Face's listing: the
# LFS sha256 for large files, git's blob id for small ones (as flash-catalog.sums). The listing gives
# both for gated repositories too, without a token. The files a pull takes:
#   inkling: inkling2-mini*.hgn and inkling2-mini*.bin at the top, and the plain files in tokenizer/
#   flint:   the top-level files the Flint image's own record lists (config, tokenizer, weights) and
#            LICENSE; nothing in subfolders
# Format: name, path, sha256 or -, git blob id or -, size, tab-separated; and per name one line
# name, @commit, the commit, -, -.
# Usage: scripts/preview-catalog-sums.sh   (every line)
# PREVIEW_CATALOG_API replaces https://huggingface.co/api (for tests).
set -euo pipefail
cd "$(dirname "$0")/.."
catalog=files/usr/share/halogen/preview-catalog
sums=files/usr/share/halogen/preview-catalog.sums
api="${PREVIEW_CATALOG_API:-https://huggingface.co/api}"
fetch() { curl -fsSL -m 120 --proto =https --proto-redir =https --retry 3 "$@"; }
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
{
  echo "# The hash and size of every file a pull of a preview checkpoint takes (scripts/preview-catalog-sums.sh)."
  echo "# name, path, sha256 (LFS) or -, git blob id or -, size"
} > "$work/out"
while IFS=$'\t' read -r name model _ repo rev _; do
  [[ "$name" == '#'* ]] && continue
  [[ "$rev" =~ ^[0-9a-f]{40}$ ]] || { echo "$name: no exact commit" >&2; exit 1; }
  fetch "$api/models/$repo/revision/$rev?blobs=true" > "$work/info.json" || { echo "$name: no answer for $repo at $rev" >&2; exit 1; }
  python3 -I - "$work/info.json" "$model" > "$work/files" <<'PY'
import json, re, sys
d = json.load(open(sys.argv[1])); model = sys.argv[2]
flint = {"chat_template.jinja", "config.json", "flint-int4.json", "generation_config.json",
         "special_tokens_map.json", "tokenizer.json", "tokenizer_config.json", "LICENSE"}
for s in d.get("siblings", []):
    f = s["rfilename"]
    if model == "inkling":
        ok = re.fullmatch(r"inkling2-mini[A-Za-z0-9._-]*\.(hgn|bin)", f) or re.fullmatch(r"tokenizer/[A-Za-z0-9][A-Za-z0-9._-]*", f)
    elif model == "flint":
        ok = f in flint or re.fullmatch(r"model-[0-9]{5}\.safetensors", f)
    else:
        sys.exit("unknown model " + model)
    if not ok:
        continue
    lfs = s.get("lfs") or {}
    sha, blob, size = lfs.get("sha256") or "-", s.get("blobId") or "-", s.get("size")
    if (sha == "-" and blob == "-") or not isinstance(size, int):
        sys.exit("no hash or size for " + f)
    print("\t".join([f, sha, blob, str(size)]))
PY
  [ -s "$work/files" ] || { echo "$name: $repo at $rev has none of the files a pull takes" >&2; exit 1; }
  printf '%s\t@commit\t%s\t-\t-\n' "$name" "$rev" >> "$work/out"
  sed "s/^/$name\t/" "$work/files" >> "$work/out"
done < "$catalog"
mv "$work/out" "$sums"
echo "wrote $(grep -vc '^#' "$sums") lines to $sums"
