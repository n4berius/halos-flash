#!/bin/bash
# Move the third parties' pins in halOS's list of Flash checkpoints
# (files/usr/share/halogen/flash-catalog) to each repository's newest commit, and say which new
# Halogen checkpoints the same authors published. A pin moves only when the newest commit still has
# the listed checkpoint file; a repository that is gone or lost its file keeps its pin and is named
# in the description. Whether a repository is gated is updated too. Peonist's lines are pinned
# elsewhere (versions.env) and stay as they are. A new repository of the same authors with a
# Halogen checkpoint is added when its file's header names a family halOS knows and its model card
# names a licence (the pull request asks a person to read both before merging); any other is only
# named.
# Writes a pull request description to the given file. Exit 0 with nothing changed when every pin
# is already the newest and nothing can be added.
# Usage: scripts/flash-catalog-update.sh pr-body.md
# FLASH_CATALOG_API replaces https://huggingface.co/api (for tests).
set -euo pipefail
body="$1"
cd "$(dirname "$0")/.."
catalog=files/usr/share/halogen/flash-catalog
api="${FLASH_CATALOG_API:-https://huggingface.co/api}"
hub="${api%/api}"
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

moved=(); stuck=(); gating=(); rehash=()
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
    if [ "$sha" != "$rev" ]; then
      moved+=("| $name | [$repo](https://huggingface.co/$repo/commits/main) | ${rev:0:12} → ${sha:0:12} |")
      rehash+=("$name")
    fi
  fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$fam" "$by" "$repo" "$new_rev" "$file" "$lic" "$new_access" "$gib" "$about"
done < "$catalog" > "$work/catalog"

# Repositories of the same authors with a Halogen checkpoint (.hgn at the top, not a companion
# file) that the list doesn't have. Each checkpoint file's family comes from its header (bytes
# 40..103 name the model, as Halogen's entrypoint reads them; only those 104 bytes are fetched),
# the licence from the model card. A repository with one checkpoint is listed under its own name,
# one with several under each file's name.
family_of_id() { case "$1" in qwen3.8-27b-*) echo 27b ;; qwen4-35b-a3b*) echo 35b-a3b ;; qwen3.8-flash-next*) echo flash-next ;; esac; }
reserved='^(off|official-r2|auto|flash-next|27b|35b-a3b)$'
new=(); added=()
while IFS=$'\t' read -r id sha gated files; do
  awk -F '\t' -v r="$id" '!/^#/ && $4 == r { f = 1 } END { exit !f }' "$catalog" && continue
  hgn="$(tr ' ' '\n' <<< "$files" | grep -E '^[A-Za-z0-9._-]+\.hgn$' | grep -vE 'ngram|vision|overlay|drafter|mtp\.hgn$' | tr '\n' ' ' || true)"
  [ -n "$hgn" ] || continue
  access=open; [ "$gated" = false ] || access=gated
  why=""
  [[ "$sha" =~ $hex40 ]] || why="Hugging Face gave no commit"
  if [ -z "$why" ]; then
    fetch "$api/models/$id?blobs=true" > "$work/detail" || { echo "no details for $id" >&2; exit 1; }
    lic="$(jq -r '(.cardData.license // "") | if type == "string" then . else "" end' "$work/detail")"
    [[ "$lic" =~ ^[a-z0-9][a-z0-9.-]*$ ]] || why="its model card names no licence"
  fi
  # shellcheck disable=SC2086 # plain file names, split on purpose
  set -- $hgn
  lines=()
  for f in "$@"; do
    [ -z "$why" ] || break
    name="${id#*/}"; [ "$#" = 1 ] || name="${f%.hgn}"
    if ! [[ "$name" =~ $plain ]] || [[ "$name" =~ $reserved ]] \
      || awk -F '\t' -v n="$name" '!/^#/ && $1 == n { f = 1 } END { exit !f }' "$work/catalog"; then
      why="the name $name is taken or odd"; break
    fi
    if ! fetch -r 0-103 "$hub/$id/resolve/$sha/$f" 2>/dev/null | head -c 104 > "$work/head"; then
      why="its header can't be read without access"; [ "$access" = open ] && why="Hugging Face didn't send $f's header"
      break
    fi
    mid="$(tail -c +41 "$work/head" | tr -d '\0')"
    if [ "$(head -c 4 "$work/head")" != HGN1 ] || [ "$(wc -c < "$work/head")" != 104 ]; then
      why="$f doesn't start like a Halogen checkpoint"; break
    fi
    fam="$(family_of_id "$mid")"
    # A head, table or tower by its header (as flash-checkpoint's is_companion_id): a name with
    # "mtp" in it may be a checkpoint (Quat3rnion's ...-mtp1207.hgn) or a head, so the header decides.
    case "$mid" in
      qwen3.8-flash-next-mtp*|qwen3.8-flash-next-ngram*|qwen3.8-flash-next-vision*|qwen3.8-flash-next-drafter*|qwen3.8-27b-vision*|\
      qwen4-35b-a3b*ngram*|qwen4-35b-a3b*mtp*|qwen4-35b-a3b*vision*|qwen4-35b-a3b*drafter*)
        why="$f's header names a companion file ($mid), not a checkpoint"; break ;;
    esac
    if ! [[ "$mid" =~ ^[a-z0-9][a-z0-9._-]*$ ]] || [ -z "$fam" ]; then
      why="$f's header names a model halOS doesn't know"; break
    fi
    size="$(jq -r --arg f "$f" '[.siblings[]? | select(.rfilename == $f) | .size][0] // empty' "$work/detail")"
    [[ "$size" =~ ^[0-9]+$ ]] || { why="Hugging Face gave no size for $f"; break; }
    gib="$(awk -v b="$size" 'BEGIN { printf "%.1f", b / 1073741824 }')"
    lines+=("$(printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s' "$name" "$fam" "${id%%/*}" "$id" "$sha" "$f" "$lic" "$access" "$gib" "new in the list: read its model card")")
    added+=("| $name | [$id](https://huggingface.co/$id/tree/$sha) | $f | $mid | $lic | $access |")
  done
  if [ -n "$why" ]; then
    new+=("| [$id](https://huggingface.co/$id) | ${hgn% } | $access | $why |")
  else
    printf '%s\n' "${lines[@]}" >> "$work/catalog"
    for l in "${lines[@]}"; do rehash+=("${l%%$'\t'*}"); done
  fi
done < "$work/repos"

if cmp -s "$work/catalog" "$catalog"; then
  echo "Every listed checkpoint is pinned at its repository's newest commit."
  [ "${#new[@]}" = 0 ] || { echo "Halogen checkpoints by the same authors that the list doesn't have, and why:"; printf '%s\n' "${new[@]}"; }
  exit 0
fi
cp "$work/catalog" "$catalog"
# The file hashes of every moved or added checkpoint, from Hugging Face's listing at its new commit
# (flash-catalog.sums), and which of its files changed.
sums="$catalog.sums"
cp "$sums" "$work/sums.old" 2>/dev/null || : > "$work/sums.old"
changes=()
if [ "${#rehash[@]}" -gt 0 ]; then
  scripts/flash-catalog-sums.sh "${rehash[@]}"
  for n in "${rehash[@]}"; do
    d="$(diff <(awk -F '\t' -v n="$n" '$1 == n { print $2 "\t" ($3 == "-" ? $4 : $3) }' "$work/sums.old") \
              <(awk -F '\t' -v n="$n" '$1 == n { print $2 "\t" ($3 == "-" ? $4 : $3) }' "$sums") || true)"
    c="$(awk -F '\t' '/^[<>] / { f = substr($1, 3); s[f] = s[f] substr($0, 1, 1) } END { for (f in s) print f "\t" (s[f] == "<>" || s[f] == "><" ? "changed" : (s[f] == ">" ? "new" : "gone")) }' <<< "$d" | sort)"
    while IFS=$'\t' read -r f what; do
      [ -n "$f" ] && changes+=("| $n | $f | $what |")
    done <<< "$c"
  done
fi
{
  echo "Moves the pins in halOS's list of Flash checkpoints (\`files/usr/share/halogen/flash-catalog\`) to each repository's newest commit, adds the same authors' new Halogen checkpoints, and writes the hash of each of their files (\`flash-catalog.sums\`)."
  echo
  echo "A pull of a listed checkpoint (\`sudo halos flash pull <name>\`, the settings screen) takes exactly the pinned commit, so a new commit reaches machines only through this list. Look at what changed in each repository before merging. A checkpoint already downloaded stays as it is; pulling it again takes the new commit."
  if [ "${#moved[@]}" -gt 0 ]; then
    echo; echo "| Checkpoint | Repository | Commit |"; echo "|---|---|---|"; printf '%s\n' "${moved[@]}"
  fi
  if [ "${#changes[@]}" -gt 0 ]; then
    echo; echo "Files whose hash changed (\`flash-catalog.sums\`; a checkpoint added to the list has all its files here):"
    echo; echo "| Checkpoint | File | |"; echo "|---|---|---|"; printf '%s\n' "${changes[@]}"
  fi
  if [ "${#gating[@]}" -gt 0 ]; then
    echo; echo "Access changed:"; echo; echo "| Checkpoint | Repository | Access |"; echo "|---|---|---|"; printf '%s\n' "${gating[@]}"
  fi
  if [ "${#stuck[@]}" -gt 0 ]; then
    echo; echo "Kept at their pin:"; echo; echo "| Checkpoint | Repository | Why |"; echo "|---|---|---|"; printf '%s\n' "${stuck[@]}"
  fi
  if [ "${#added[@]}" -gt 0 ]; then
    echo; echo "Added (read each one's model card and licence before merging; the family comes from the file's header):"
    echo; echo "| Name | Repository | File | Header | Licence | Access |"; echo "|---|---|---|---|---|---|"; printf '%s\n' "${added[@]}"
  fi
  if [ "${#new[@]}" -gt 0 ]; then
    echo; echo "New Halogen checkpoints by the same authors, not added:"
    echo; echo "| Repository | Checkpoint files | Access | Why |"; echo "|---|---|---|---|"; printf '%s\n' "${new[@]}"
  fi
} > "$body"
echo "Moved ${#moved[@]} pin(s), added ${#added[@]} checkpoint(s); see $body"
