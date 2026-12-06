#!/bin/bash
# Move the third parties' pins in halOS's list of Flash checkpoints
# (files/usr/share/halogen/flash-catalog) to each repository's newest commit, and say which new
# Halogen checkpoints the same authors published. A pin moves only when the newest commit still has
# the listed checkpoint file; a repository that is gone or lost its file keeps its pin and is named
# in the description. Whether a repository is gated is updated too. Peonist's lines are pinned
# elsewhere (versions.env) and stay as they are. New repositories are only named: adding one is a
# person's choice (its licence, its family, a name).
# Writes a pull request description to the given file. Exit 0 with nothing changed when every pin
# is already the newest.
# Usage: scripts/flash-catalog-update.sh pr-body.md
# FLASH_CATALOG_API replaces https://huggingface.co/api (for tests).
set -euo pipefail
body="$1"
cd "$(dirname "$0")/.."
catalog=files/usr/share/halogen/flash-catalog
api="${FLASH_CATALOG_API:-https://huggingface.co/api}"
fetch() { curl -fsSL --proto =https --proto-redir =https --retry 3 "$@"; }
hex40='^[0-9a-f]{40}$'
plain='^[A-Za-z0-9][A-Za-z0-9._-]*$'

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
# Each third party's repositories, in one listing per author: id, newest commit, gated, and the
# top-level files.
authors="$(awk -F '\t' '!/^#/ && NF == 10 && $3 != "Peonist" && $4 ~ /\// { split($4, a, "/"); print a[1] }' "$catalog" | sort -u)"
for a in $authors; do
  [[ "$a" =~ $plain ]] || { echo "odd author in the list: $a" >&2; exit 1; }
  fetch "$api/models?author=$a&limit=1000&full=true" \
    | jq -r '.[] | [.id, (.sha // ""), ((.gated // false) | tostring), ([.siblings[]?.rfilename] | join(" "))] | @tsv' \
    | awk -F '\t' -v a="$a" '$1 ~ /^[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9][A-Za-z0-9._-]*$/ && index($1, a "/") == 1' \
    >> "$work/repos"
done
touch "$work/repos"

moved=(); stuck=(); gating=()
while IFS= read -r line; do
  IFS=$'\t' read -r name fam by repo rev file lic access gib about <<< "$line"
  if [[ "$line" == '#'* ]] || [ -z "$line" ] || [ "$by" = Peonist ] || [[ "$repo" != */* ]] || ! [[ "$rev" =~ $hex40 ]]; then
    printf '%s\n' "$line"; continue
  fi
  found="$(awk -F '\t' -v r="$repo" '$1 == r { print; exit }' "$work/repos")"
  if [ -z "$found" ]; then
    stuck+=("| $name | $repo | the author's listing no longer has it |")
    printf '%s\n' "$line"; continue
  fi
  IFS=$'\t' read -r _ sha gated files <<< "$found"
  new_access=open; [ "$gated" = false ] || new_access=gated
  [ "$new_access" = "$access" ] || gating+=("| $name | $repo | $access → $new_access |")
  if ! [[ "$sha" =~ $hex40 ]]; then
    stuck+=("| $name | $repo | Hugging Face gave no commit |"); new_rev="$rev"
  elif ! grep -qxF -- "$file" <<< "${files// /$'\n'}"; then
    stuck+=("| $name | $repo | its newest commit ${sha:0:12} has no $file |"); new_rev="$rev"
  else
    new_rev="$sha"
    [ "$sha" = "$rev" ] || moved+=("| $name | [$repo](https://huggingface.co/$repo/commits/main) | ${rev:0:12} → ${sha:0:12} |")
  fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$fam" "$by" "$repo" "$new_rev" "$file" "$lic" "$new_access" "$gib" "$about"
done < "$catalog" > "$work/catalog"

# Repositories of the same authors with a Halogen checkpoint (.hgn at the top, not a companion
# file) that the list doesn't have.
new=()
while IFS=$'\t' read -r id _ gated files; do
  awk -F '\t' -v r="$id" '!/^#/ && $4 == r { f = 1 } END { exit !f }' "$catalog" && continue
  hgn="$(tr ' ' '\n' <<< "$files" | grep -E '^[A-Za-z0-9._-]+\.hgn$' | grep -vE 'ngram|vision|mtp|overlay|drafter' | tr '\n' ' ' || true)"
  [ -n "$hgn" ] || continue
  new+=("| [$id](https://huggingface.co/$id) | ${hgn% } | $([ "$gated" = false ] && echo open || echo gated) |")
done < "$work/repos"

if cmp -s "$work/catalog" "$catalog"; then
  echo "Every listed checkpoint is pinned at its repository's newest commit."
  [ "${#new[@]}" = 0 ] || { echo "Halogen checkpoints by the same authors that the list doesn't have:"; printf '%s\n' "${new[@]}"; }
  exit 0
fi
cp "$work/catalog" "$catalog"
{
  echo "Moves the pins in halOS's list of Flash checkpoints (\`files/usr/share/halogen/flash-catalog\`) to each repository's newest commit."
  echo
  echo "A pull of a listed checkpoint (\`sudo halogenctl flash pull <name>\`, the settings screen) takes exactly the pinned commit, so a new commit reaches machines only through this list. Look at what changed in each repository before merging. A checkpoint already downloaded stays as it is; pulling it again takes the new commit."
  if [ "${#moved[@]}" -gt 0 ]; then
    echo; echo "| Checkpoint | Repository | Commit |"; echo "|---|---|---|"; printf '%s\n' "${moved[@]}"
  fi
  if [ "${#gating[@]}" -gt 0 ]; then
    echo; echo "Access changed:"; echo; echo "| Checkpoint | Repository | Access |"; echo "|---|---|---|"; printf '%s\n' "${gating[@]}"
  fi
  if [ "${#stuck[@]}" -gt 0 ]; then
    echo; echo "Kept at their pin:"; echo; echo "| Checkpoint | Repository | Why |"; echo "|---|---|---|"; printf '%s\n' "${stuck[@]}"
  fi
  if [ "${#new[@]}" -gt 0 ]; then
    echo; echo "New Halogen checkpoints by the same authors, not in the list (adding one is a separate change: check its licence and family first):"
    echo; echo "| Repository | Checkpoint files | Access |"; echo "|---|---|---|"; printf '%s\n' "${new[@]}"
  fi
} > "$body"
echo "Moved ${#moved[@]} pin(s); see $body"
