#!/bin/bash
# Writes files/usr/share/halogen/flash-catalog.sums: for each checkpoint in flash-catalog pulled at a
# listed commit, the hash of every file the pull can take (LFS sha256 for large files, git blob id
# for small ones). A pull by the listed name checks against these instead of the day's answer.
# The files: the checkpoint, its .overlay.hgn, top-level companions (table, tower, draft heads) and
# the plain files in tokenizer/. For a Loom program (family loom, file model.json): the package files
# its pull takes, as files/usr/libexec/halogen/loom-plan says (its weights are pinned by the
# package's own model.json.lock, which is one of them). Peonist's 27B and 35B-A3B are pinned in versions.env instead, and
# the official checkpoint in weights.sha256.
# Format: name, path, sha256 or -, git blob id or -, tab-separated; and per name one line
# name, @commit, the commit, - (tests/static.sh checks it is the list's commit). HF's listing gives
# both for gated repositories too, without a token.
# Usage: scripts/flash-catalog-sums.sh [<name>...]   (default: every line; other names' lines are
#       kept, lines of names no longer listed are dropped)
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

# The lines a pull takes by commit (or weights, Halogen's own).
awk -F '\t' '!/^#/ && NF == 10 && $4 ~ /\// { print $1 "\t" $4 "\t" $5 "\t" $6 "\t" $2 }' "$catalog" > "$work/pulled"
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

while IFS=$'\t' read -r name repo rev file fam; do
  grep -qxF -- "$name" "$work/want" || continue
  [ "$rev" != weights ] || rev="${HALOGEN_WEIGHTS_REVISION:-}"
  [[ "$rev" =~ ^[0-9a-f]{40}$ ]] || { echo "$name: no exact commit" >&2; exit 1; }
  fetch "$api/models/$repo/revision/$rev?blobs=true" > "$work/info.json" || { echo "$name: no answer for $repo at $rev" >&2; exit 1; }
  : > "$work/loom"
  if [ "$fam" = loom ]; then
    # The package files a pull takes, as the pull's own planner decides from the card at that commit.
    python3 -I -c 'import json, sys
for s in json.load(open(sys.argv[1])).get("siblings") or []:
    print("\t".join([s.get("rfilename", ""), str(s.get("size", -1)), (s.get("lfs") or {}).get("sha256") or "-", s.get("blobId") or "-"]))' \
      "$work/info.json" > "$work/listing"
    fetch "${api%/api}/$repo/resolve/$rev/model.json" > "$work/model.json" || { echo "$name: no model.json in $repo at $rev" >&2; exit 1; }
    lock=-
    if grep -q "^model.json.lock	" "$work/listing"; then
      fetch "${api%/api}/$repo/resolve/$rev/model.json.lock" > "$work/model.json.lock" || { echo "$name: no model.json.lock in $repo at $rev" >&2; exit 1; }
      lock="$work/model.json.lock"
    fi
    python3 -I files/usr/libexec/halogen/loom-plan "$work/model.json" "$lock" "$work/listing" | awk -F '\t' '$1 == "pkg" { print $2 }' > "$work/loom" \
      || { echo "$name: halOS can't pull $repo as a Loom program" >&2; exit 1; }
    [ -s "$work/loom" ] || { echo "$name: the Loom plan takes no files" >&2; exit 1; }
  fi
  python3 -I - "$work/info.json" "$name" "$rev" "$file" "$work/loom" >> "$work/new" <<'PY'
import json, re, sys
path, name, rev, ckpt, loom = sys.argv[1:6]
loom = set(open(loom).read().split())
d = json.load(open(path))
if d.get("sha") != rev:
    sys.exit(f"{name}: Hugging Face answered with commit {d.get('sha')!r}, not {rev}")
plain = re.compile(r"[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*" if loom else r"[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)?")
companion = re.compile(r"[A-Za-z0-9._-]*(ngram|vision|drafter)[A-Za-z0-9._-]*\.hgn")
overlay = ckpt[:-4] + ".overlay.hgn"
# A checkpoint one folder down (<folder>/<file>.hgn): that folder's .hgn files, and tokenizer-compat/
# besides tokenizer/ (the pull takes it when the repository has no tokenizer/).
sub = ckpt.split("/")[0] + "/" if "/" in ckpt else ""
rows = []
for s in d.get("siblings") or []:
    p = s.get("rfilename", "")
    if loom:
        if p not in loom:
            continue
    elif sub:
        if not ((p.startswith(sub) and re.fullmatch(r"[A-Za-z0-9._-]+\.hgn", p[len(sub):]))
                or re.fullmatch(r"(tokenizer|tokenizer-compat)/[A-Za-z0-9._-]+", p)):
            continue
    elif not (p == ckpt or p == overlay or companion.fullmatch(p) or p.startswith("tokenizer/")):
        continue
    if not (plain.fullmatch(p) or sub and re.fullmatch(r"[A-Za-z0-9._-]+/[A-Za-z0-9._-]+", p)):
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
