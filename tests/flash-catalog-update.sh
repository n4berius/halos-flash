#!/bin/bash
# scripts/flash-catalog-update.sh against a made-up Hugging Face: which pins move, which stay, what
# the description says.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/repo/scripts" "$work/repo/files/usr/share/halogen" "$work/bin"
cp "$repo/scripts/flash-catalog-update.sh" "$repo/scripts/flash-catalog-sums.sh" "$work/repo/scripts/"
a=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa; b=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
cat > "$work/catalog" <<C
# a comment stays
official	flash-next	Peonist	-	-	qwen38-flash-next-v2.hgn	apache-2.0	open	62.1	the default
Moves	flash-next	alice	alice/Moves-HGN	$a	model.hgn	apache-2.0	open	62.1	moves
Same	flash-next	alice	alice/Same-HGN	$b	model.hgn	apache-2.0	open	62.1	stays
Lost-File	flash-next	alice	alice/Lost-HGN	$a	model.hgn	apache-2.0	open	62.1	its file went
Gone	flash-next	bob	bob/Gone-HGN	$a	model.hgn	apache-2.0	gated	62.1	the repository went
Gated-Now	flash-next	bob	bob/Gated-HGN	$a	model.hgn	apache-2.0	open	62.1	became gated
C
# The authors' listings, as https://huggingface.co/api/models?author=<a>&full=true answers.
cat > "$work/alice.json" <<J
[{"id":"alice/Moves-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"model.hgn"},{"rfilename":"qwen38-flash-next-ngram.hgn"}]},
 {"id":"alice/Same-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"model.hgn"}]},
 {"id":"alice/Lost-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"other.hgn"}]},
 {"id":"alice/Brand-New-HGN","sha":"$b","gated":"manual","siblings":[{"rfilename":"model.hgn"},{"rfilename":"qwen38-flash-next-vision.hgn"}]},
 {"id":"alice/Some-GGUF","sha":"$b","gated":false,"siblings":[{"rfilename":"x.gguf"}]},
 {"id":"alice/Qwen4-35B-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"q35.hgn"},{"rfilename":"qwen4-35b-a3b-drafter-v1.hgn"}]},
 {"id":"alice/Two-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"two-a.hgn"},{"rfilename":"two-b.hgn"}]},
 {"id":"alice/Odd-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"odd.hgn"}]},
 {"id":"alice/Mtp-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"q35-mtp1207.hgn"},{"rfilename":"qwen4-35b-a3b-vision.hgn"}]},
 {"id":"alice/Head-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"q35-mtp-head.hgn"}]},
 {"id":"alice/Empty-HGN","sha":"$b","gated":false,"siblings":[{"rfilename":"README.md"}]}]
J
cat > "$work/bob.json" <<J
[{"id":"bob/Gated-HGN","sha":"$b","gated":"auto","siblings":[{"rfilename":"model.hgn"}]}]
J
# Model details (licence, sizes) and the first 104 bytes of each checkpoint file.
for r in Brand-New-HGN:apache-2.0 Qwen4-35B-HGN:apache-2.0 Two-HGN:qwen-community-1.0 Odd-HGN:apache-2.0 Mtp-HGN:apache-2.0 Head-HGN:apache-2.0; do
  printf '{"cardData":{"license":"%s"},"siblings":[{"rfilename":"model.hgn","size":66571993088},{"rfilename":"q35.hgn","size":18360985190},{"rfilename":"two-a.hgn","size":1073741824},{"rfilename":"two-b.hgn","size":2147483648},{"rfilename":"odd.hgn","size":1},{"rfilename":"q35-mtp1207.hgn","size":18360985190},{"rfilename":"q35-mtp-head.hgn","size":1073741824}]}' "${r#*:}" > "$work/detail-${r%%:*}"
done
echo '{"cardData":{},"siblings":[]}' > "$work/detail-Brand-New-HGN"
hdr() { { printf 'HGN1'; head -c 36 /dev/zero; printf '%s' "$1"; head -c $((64 - ${#1})) /dev/zero; } > "$work/hdr-$2"; }
hdr qwen4-35b-a3b-ht4 q35.hgn; hdr qwen3.8-27b-ht4 two-a.hgn; hdr qwen3.8-flash-next-v2 two-b.hgn; hdr llama-9 odd.hgn; hdr qwen4-35b-a3b-ht4-abl q35-mtp1207.hgn; hdr qwen4-35b-a3b-mtp1207 q35-mtp-head.hgn
# Each repository's files at its new commit, with hashes, as .../api/models/<id>/revision/<rev>?blobs=true
# answers: Moves-HGN's checkpoint changed, its tokenizer didn't.
h() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
rev_json() { # repo, then file:lfs-or-blob pairs
  local id="$1" f v sib=(); shift
  for x in "$@"; do f="${x%%=*}"; v="${x#*=}"
    if [ "${#v}" = 64 ]; then sib+=("{\"rfilename\":\"$f\",\"blobId\":\"$(printf %040d 1)\",\"lfs\":{\"sha256\":\"$v\"}}")
    else sib+=("{\"rfilename\":\"$f\",\"blobId\":\"$v\"}"); fi
  done
  (IFS=,; printf '{"sha":"%s","siblings":[%s]}' "$b" "${sib[*]}") > "$work/rev-${id//\//_}"
}
tb=cccccccccccccccccccccccccccccccccccccccc
rev_json alice/Moves-HGN "model.hgn=$(h new)" "tokenizer/tokenizer.json=$tb" README.md=dddddddddddddddddddddddddddddddddddddddd
rev_json alice/Qwen4-35B-HGN "q35.hgn=$(h q35)" "qwen4-35b-a3b-drafter-v1.hgn=$(h d)" "tokenizer/tokenizer.json=$tb"
rev_json alice/Mtp-HGN "q35-mtp1207.hgn=$(h m)" "qwen4-35b-a3b-vision.hgn=$(h v)" "tokenizer/tokenizer.json=$tb"
rev_json bob/Gated-HGN "model.hgn=$(h gated)"
rev_json alice/Two-HGN "two-a.hgn=$(h a)" "two-b.hgn=$(h b)" "tokenizer/tokenizer.json=$tb"
# The hashes as halOS reviewed them at the old commit.
printf '# hashes\nMoves\tmodel.hgn\t%s\t-\nMoves\ttokenizer/tokenizer.json\t-\t%s\nSame\tmodel.hgn\t%s\t-\n' "$(h old)" "$tb" "$(h same)" > "$work/sums"
cat > "$work/bin/curl" <<'S'
#!/bin/bash
for x in "$@"; do case "$x" in
  */api/models/*/revision/*) r="${x#*/api/models/}"; r="${r%%/revision/*}"; cat "$FAKE/rev-${r//\//_}"; exit 0 ;;
  *author=alice*) cat "$FAKE/alice.json"; exit 0 ;; *author=bob*) cat "$FAKE/bob.json"; exit 0 ;;
  */api/models/alice/*'?blobs=true') r="${x#*/api/models/alice/}"; cat "$FAKE/detail-${r%%\?*}"; exit 0 ;;
  https://hf.test/alice/*/resolve/*) cat "$FAKE/hdr-${x##*/}"; exit 0 ;;
esac; done
exit 22
S
chmod +x "$work/bin/curl"
export PATH="$work/bin:$PATH" FAKE="$work" FLASH_CATALOG_API=https://hf.test/api
cat_file="$work/repo/files/usr/share/halogen/flash-catalog"
cp "$work/catalog" "$cat_file"; cp "$work/sums" "$cat_file.sums"
fail() { echo "$*" >&2; cat "$work/out" >&2; exit 1; }
(cd "$work/repo" && scripts/flash-catalog-update.sh "$work/body.md") > "$work/out" 2>&1 || fail "the update failed"
field() { awk -F '\t' -v n="$1" -v i="$2" '$1 == n { print $i }' "$cat_file"; }
[ "$(field Moves 5)" = "$b" ] || fail "a pin with a newer commit didn't move"
[ "$(field Same 5)" = "$b" ] || fail "a current pin changed"
[ "$(field Lost-File 5)" = "$a" ] || fail "a pin moved to a commit without its file"
[ "$(field Gone 5)" = "$a" ] || fail "a gone repository's pin changed"
{ [ "$(field Gated-Now 8)" = gated ] && [ "$(field Gated-Now 5)" = "$b" ]; } || fail "a repository that became gated wasn't marked"
grep -qx '# a comment stays' "$cat_file" || fail "a comment was lost"
grep -qxF "$(sed -n 2p "$work/catalog")" "$cat_file" || fail "Peonist's line changed"
[ "$(grep -vc '^#' "$cat_file")" = 10 ] || fail "lines were added or lost"
[ "$(field Qwen4-35B-HGN 2)/$(field Qwen4-35B-HGN 6)/$(field Qwen4-35B-HGN 9)/$(field Qwen4-35B-HGN 7)" = 35b-a3b/q35.hgn/17.1/apache-2.0 ] || fail "a new 35B checkpoint wasn't added right"
{ [ "$(field two-a 2)" = 27b ] && [ "$(field two-b 2)" = flash-next ] && [ "$(field two-b 4)" = alice/Two-HGN ] && [ "$(field two-b 5)" = "$b" ]; } || fail "a repository with two checkpoints wasn't added under each file's name"
if grep -qE 'Odd-HGN|Brand-New-HGN|Empty-HGN' "$cat_file"; then fail "a checkpoint with an unknown header, no licence or no file was added"; fi
[ "$(field Mtp-HGN 6)/$(field Mtp-HGN 2)" = q35-mtp1207.hgn/35b-a3b ] || fail "a checkpoint with mtp in its name wasn't added"
if grep -q 'Head-HGN' "$cat_file"; then fail "a file whose header names a companion was added as a checkpoint"; fi
sf="$cat_file.sums"
sum() { awk -F '\t' -v n="$1" -v p="$2" '$1 == n && $2 == p { print $3 "/" $4 }' "$sf"; }
[ "$(sum Moves model.hgn)" = "$(h new)/-" ] || fail "a moved pin's checkpoint hash wasn't rewritten: $(cat "$sf")"
[ "$(sum Moves tokenizer/tokenizer.json)" = "-/$tb" ] || fail "a moved pin's small file lost its blob id"
[ -z "$(sum Moves README.md)" ] || fail "a file the pull never takes got a hash"
[ "$(sum Same model.hgn)" = "$(h same)/-" ] || fail "an unchanged pin's hashes were touched"
{ [ "$(sum Qwen4-35B-HGN q35.hgn)" = "$(h q35)/-" ] && [ -n "$(sum Qwen4-35B-HGN qwen4-35b-a3b-drafter-v1.hgn)" ] && [ "$(sum two-a two-a.hgn)" = "$(h a)/-" ] && [ -z "$(sum two-a two-b.hgn)" ]; } \
  || fail "an added checkpoint's hashes are wrong: $(cat "$sf")"
grep -qE '^\| Moves \| model.hgn \| changed \|' "$work/body.md" || { cat "$work/body.md" >&2; fail "the description doesn't say which file changed"; }
if grep -qE '^\| Moves \| tokenizer' "$work/body.md"; then fail "the description lists a file that didn't change"; fi
grep -qE '^\| Qwen4-35B-HGN \| q35.hgn \| new \|' "$work/body.md" || fail "the description doesn't list an added checkpoint's files"
for t in 'Moves.*aaaaaaaaaaaa → bbbbbbbbbbbb' 'Lost-File.*has no model.hgn' 'Gone.*no longer has it' 'Gated-Now.*open → gated' 'alice/Brand-New-HGN.*model.hgn.*gated.*no licence' 'alice/Odd-HGN.*halOS doesn.t know' 'alice/Head-HGN.*names a companion file' 'Qwen4-35B-HGN.*q35.hgn.*qwen4-35b-a3b-ht4.*apache-2.0'; do
  grep -qE -- "$t" "$work/body.md" || { cat "$work/body.md" >&2; fail "the description doesn't say: $t"; }
done
if grep -q 'Some-GGUF\|Same-HGN\|Empty-HGN' "$work/body.md"; then cat "$work/body.md" >&2; fail "the description lists a GGUF repository or an unchanged pin"; fi
echo "ok: pins move to the newest commit that still has the file, a gone repository or file keeps its pin, gating is updated, new checkpoints with a known header and a licence are added, the rest named"
# Run again: nothing changes, and no description is written.
rm -f "$work/body.md"; cp "$cat_file" "$work/after"; cp "$sf" "$work/sums.after"
(cd "$work/repo" && scripts/flash-catalog-update.sh "$work/body.md") > "$work/out" 2>&1 || fail "the second run failed"
{ cmp -s "$cat_file" "$work/after" && cmp -s "$sf" "$work/sums.after" && [ ! -e "$work/body.md" ]; } || fail "a second run changed something"
grep -q 'Brand-New-HGN' "$work/out" || fail "a second run didn't name the new checkpoint"
# An unreachable Hugging Face stops it with nothing changed.
sed -i 's/exit 22/exit 22/; s/author=alice\*) cat/author=alice*) exit 22; cat/' "$work/bin/curl"
if (cd "$work/repo" && scripts/flash-catalog-update.sh "$work/body.md") > "$work/out" 2>&1; then fail "an unreachable Hugging Face passed"; fi
cmp -s "$cat_file" "$work/after" || fail "a failed run changed the list"
echo "ok: a second run changes nothing, and a failed lookup changes nothing"
