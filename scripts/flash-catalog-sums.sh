#!/bin/bash
# Writes files/usr/share/halogen/flash-catalog.sums: for each checkpoint in halOS's list of Flash
# checkpoints (files/usr/share/halogen/flash-catalog) that a pull takes from a repository at a
# listed commit, the hash of every file that pull can take, as Hugging Face gave it when the line
# was written: its LFS sha256 for a large file, its git blob id for a small one. A pull by the
# listed name then checks every file against these instead of the hashes Hugging Face gives on the
# day (a changed answer stops it before the download).
# The files: the listed checkpoint, its own <checkpoint>.overlay.hgn, the top folder's companion
# files (lookup table, vision tower, draft heads) and the plain files in tokenizer/ (what the pull
# can take; any other name it never takes is left out). Peonist's
# 27B and 35B-A3B are pinned in versions.env instead, and the official checkpoint by
# weights.sha256.
# Format: name, path, sha256 or -, git blob id or -, tab-separated; and per name one line
# name, @commit, the commit hashed, - (tests/static.sh checks it is the list's commit). Hugging Face's listing gives
# both for gated repositories too, without a token.
# Usage: scripts/flash-catalog-sums.sh [<name>...]   (default: every line; other names' lines are
#        kept as they are, lines of names no longer listed are dropped)
# FLASH_CATALOG_API replaces https://huggingface.co/api (for tests).
set -euo pipefail
cd "$(dirname "$0")/.."
catalog=files/usr/share/halogen/flash-catalog
sums=files/usr/share/halogen/flash-catalog.sums
api="${FLASH_CATALOG_API:-https://huggingface.co/api}"
fetch() { curl -fsSL -m 120 --proto =https --proto-redir =https --retry 3 "$@"; }
# shellcheck source=/dev/null
[ ! -f versions.env ] || . ./versions.env
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
touch "$sums"

# The lines a pull takes by commit: a repository and a 40-hex commit (or weights, Halogen's own).
awk -F '\t' '!/^#/ && NF == 10 && $4 ~ /\// { print $1 "\t" $4 "\t" $5 "\t" $6 }' "$catalog" > "$work/pulled"
if [ "$#" -gt 0 ]; then
  for n in "$@"; do
    awk -F '\t' -v n="$n" '$1 == n { f = 1 } END { exit !f }' "$work/pulled" || { echo "$n isn't a pulled line of the list" >&2; exit 1; }
  done
  printf '%s\n' "$@" > "$work/want"
else
  cut -f1 "$work/pulled" > "$work/want"
fi

# Kept: the lines of listed names not asked for. Header comments are written afresh.
{
  echo "# The hash of every file a pull of a listed Flash checkpoint takes (scripts/flash-catalog-sums.sh)."
  echo "# name, path, sha256 (LFS) or -, git blob id or -"
} > "$work/out"
awk -F '\t' 'FILENAME == ARGV[1] { listed[$1] = 1; next } FILENAME == ARGV[2] { want[$1] = 1; next }
  !/^#/ && NF == 4 && ($1 in listed) && !($1 in want)' "$work/pulled" "$work/want" "$sums" > "$work/kept"

while IFS=$'\t' read -r name repo rev file; do
  grep -qxF -- "$name" "$work/want" || continue
  [ "$rev" != weights ] || rev="${HALOGEN_WEIGHTS_REVISION:-}"
  [[ "$rev" =~ ^[0-9a-f]{40}$ ]] || { echo "$name: no exact commit" >&2; exit 1; }
  fetch "$api/models/$repo/revision/$rev?blobs=true" > "$work/info.json" || { echo "$name: no answer for $repo at $rev" >&2; exit 1; }
  python3 -I - "$work/info.json" "$name" "$rev" "$file" >> "$work/new" <<'PY'
import json, re, sys
path, name, rev, ckpt = sys.argv[1:5]
d = json.load(open(path))
if d.get("sha") != rev:
    sys.exit(f"{name}: Hugging Face answered with commit {d.get('sha')!r}, not {rev}")
plain = re.compile(r"[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)?")
companion = re.compile(r"[A-Za-z0-9._-]*(ngram|vision|drafter)[A-Za-z0-9._-]*\.hgn")
overlay = ckpt[:-4] + ".overlay.hgn"
rows = []
for s in d.get("siblings") or []:
    p = s.get("rfilename", "")
    if not (p == ckpt or p == overlay or companion.fullmatch(p) or p.startswith("tokenizer/")):
        continue
    if not plain.fullmatch(p):
        continue  # the pull never takes it (a folder inside tokenizer/, a space)
    lfs = (s.get("lfs") or {}).get("sha256") or "-"
    blob = s.get("blobId") or "-"
    if lfs != "-" and not re.fullmatch(r"[0-9a-f]{64}", lfs):
        sys.exit(f"{name}: odd LFS hash for {p}")
    if lfs == "-" and not re.fullmatch(r"[0-9a-f]{40}", blob):
        sys.exit(f"{name}: no hash for {p}")
    rows.append((p, lfs, blob if lfs == "-" else "-"))
if not any(r[0] == ckpt for r in rows):
    sys.exit(f"{name}: {ckpt} isn't in the repository at {rev}")
print(f"{name}\t@commit\t{rev}\t-")
for p, lfs, blob in sorted(rows):
    print(f"{name}\t{p}\t{lfs}\t{blob}")
PY
done < "$work/pulled"
touch "$work/new"

# In the list's order, so a diff reads like the list.
cat "$work/kept" "$work/new" > "$work/all"
while IFS=$'\t' read -r name _; do
  awk -F '\t' -v n="$name" '$1 == n' "$work/all"
done < "$work/pulled" >> "$work/out"
cp "$work/out" "$sums"
echo "wrote $(grep -v "^#" "$sums" | grep -vc "	@commit	") file hashes for $(cut -f1 "$work/pulled" | wc -l) checkpoints"
