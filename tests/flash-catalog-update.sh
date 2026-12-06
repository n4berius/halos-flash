#!/bin/bash
# scripts/flash-catalog-update.sh against a made-up Hugging Face: which pins move, which stay, what
# the description says.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/repo/scripts" "$work/repo/files/usr/share/halogen" "$work/bin"
cp "$repo/scripts/flash-catalog-update.sh" "$work/repo/scripts/"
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
 {"id":"alice/Some-GGUF","sha":"$b","gated":false,"siblings":[{"rfilename":"x.gguf"}]}]
J
cat > "$work/bob.json" <<J
[{"id":"bob/Gated-HGN","sha":"$b","gated":"auto","siblings":[{"rfilename":"model.hgn"}]}]
J
cat > "$work/bin/curl" <<'S'
#!/bin/bash
for x in "$@"; do case "$x" in *author=alice*) cat "$FAKE/alice.json"; exit 0 ;; *author=bob*) cat "$FAKE/bob.json"; exit 0 ;; esac; done
exit 22
S
chmod +x "$work/bin/curl"
export PATH="$work/bin:$PATH" FAKE="$work" FLASH_CATALOG_API=https://hf.test/api
cat_file="$work/repo/files/usr/share/halogen/flash-catalog"
cp "$work/catalog" "$cat_file"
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
[ "$(grep -vc '^#' "$cat_file")" = 6 ] || fail "lines were added or lost"
for t in 'Moves.*aaaaaaaaaaaa → bbbbbbbbbbbb' 'Lost-File.*has no model.hgn' 'Gone.*no longer has it' 'Gated-Now.*open → gated' 'alice/Brand-New-HGN.*model.hgn.*gated'; do
  grep -qE -- "$t" "$work/body.md" || { cat "$work/body.md" >&2; fail "the description doesn't say: $t"; }
done
if grep -q 'Some-GGUF\|Same-HGN' "$work/body.md"; then cat "$work/body.md" >&2; fail "the description lists a GGUF repository or an unchanged pin"; fi
echo "ok: pins move to the newest commit that still has the file, a gone repository or file keeps its pin, gating is updated, and new checkpoints are named"
# Run again: nothing changes, and no description is written.
rm -f "$work/body.md"; cp "$cat_file" "$work/after"
(cd "$work/repo" && scripts/flash-catalog-update.sh "$work/body.md") > "$work/out" 2>&1 || fail "the second run failed"
{ cmp -s "$cat_file" "$work/after" && [ ! -e "$work/body.md" ]; } || fail "a second run changed something"
grep -q 'Brand-New-HGN' "$work/out" || fail "a second run didn't name the new checkpoint"
# An unreachable Hugging Face stops it with nothing changed.
sed -i 's/exit 22/exit 22/; s/author=alice\*) cat/author=alice*) exit 22; cat/' "$work/bin/curl"
if (cd "$work/repo" && scripts/flash-catalog-update.sh "$work/body.md") > "$work/out" 2>&1; then fail "an unreachable Hugging Face passed"; fi
cmp -s "$cat_file" "$work/after" || fail "a failed run changed the list"
echo "ok: a second run changes nothing, and a failed lookup changes nothing"
