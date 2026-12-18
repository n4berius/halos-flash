#!/bin/bash
# Loom programs (Halogen 0.23.0): flash pull of a Loom package against fake podman (hf, the listing),
# its weights from other repositories checked against model.json.lock, loom-plan's refusals, verify,
# and render-config serving the folder.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/models/flash" "$work/state" "$work/pkg" "$work/origin" "$work/run"
export FAKE="$work"
commit=0123456789abcdef0123456789abcdef01234567
ocommit=89abcdef0123456789abcdef0123456789abcdef

# The package repository and the weights repository it names.
put() { mkdir -p "$(dirname "$work/pkg/$1")"; printf '%s' "$2" > "$work/pkg/$1"; }
oput() { mkdir -p "$(dirname "$work/origin/$1")"; printf '%s' "$2" > "$work/origin/$1"; }
sha() { sha256sum "$1" | cut -d' ' -f1; }
card() { # card [<extra origin JSON>] writes model.json naming the weights in the origin repository
  cat > "$work/pkg/model.json" <<J
{"schema_version": 1, "model": {"id": "tester/tiny-loom"},
 "programs": {"source": {"inputs": [{"path": "program/prepare.loom", "data": ["weights.loom", "llm_config.json"]}, "program/control.loom"], "libraries": ["program/llm.loom"]}},
 "variants": {"gguf": {"services": {"chat": {"parameters": {
   "model": {"files": [{"path": "parameter/tiny-Q4.gguf", "format": "gguf", "origin": "@checkpoint/tiny-Q4.gguf"}]},
   "draft": {"files": [{"path": "parameter/draft.gguf", "format": "gguf", "origin": "@checkpoint/MTP/draft.gguf"}]}},
   "tokenizers": {"text": "tokenizer.json"}}}}},
 "presets": {"chat": {"service": "chat", "variant": "gguf"}},
 "origins": {"checkpoint": {"kind": "hf", "repository": "someone/tiny-GGUF", "revision": "$ocommit"}${1:-}}}
J
}
lock() {
  cat > "$work/pkg/model.json.lock" <<J
{"schema_version": 2, "origins": {"checkpoint": {"requested": {"kind": "hf", "repository": "someone/tiny-GGUF", "revision": "$ocommit"}, "resolved": {"revision": "$ocommit"}}},
 "files": [{"origin": "@checkpoint/tiny-Q4.gguf", "size": $(stat -c %s "$work/origin/tiny-Q4.gguf"), "sha256": "$(sha "$work/origin/tiny-Q4.gguf")"},
           {"origin": "@checkpoint/MTP/draft.gguf", "size": $(stat -c %s "$work/origin/MTP/draft.gguf"), "sha256": "$(sha "$work/origin/MTP/draft.gguf")"}]}
J
}
reset() {
  rm -rf "$work/pkg" "$work/origin"; mkdir -p "$work/pkg" "$work/origin"
  oput tiny-Q4.gguf 'GGUF weights'; oput MTP/draft.gguf 'GGUF draft'; oput unrelated.gguf 'other build'
  put program/prepare.loom prep; put program/control.loom ctl; put program/llm.loom llm; put program/kernel/deep.loom deep
  put weights.loom w; put llm_config.json '{}'; put tokenizer.json '{"tok": 1}'
  put README.md hello; put scripts/run.sh 'rm -rf /'; put REPORT.md report
  card; lock
}
listing() {
  echo "commit $commit"
  (cd "$work/pkg" && find . -type f | sed 's|^\./||' | sort) | while read -r f; do
    size="$(stat -c %s "$work/pkg/$f")"
    blob="$({ printf 'blob %d\0' "$size"; cat "$work/pkg/$f"; } | sha1sum | cut -d' ' -f1)"
    printf 'file\t%s\t%s\t-\t%s\n' "$f" "$size" "$blob"
  done
}

cat > "$work/bin/podman" <<'S'
#!/bin/bash
echo "podman $*" >> "$FAKE/podman.log"
[ "$1" = run ] || exit 0
shift; entry=""; vols=()
while [ $# -gt 0 ]; do
  case "$1" in
    --entrypoint) entry="$2"; shift 2 ;;
    -v) vols+=("$2"); shift 2 ;;
    -e|--tmpfs|--security-opt|--cap-drop|--device|--group-add|--ulimit|--name) shift 2 ;;
    -*) shift ;;
    *) shift; break ;;
  esac
done
case "$entry" in
  python3) cat > /dev/null
           # The weights repository answers with the lock's commit; FAKE_ORIGIN_ACCESS says whether
           # it is open (the package's own repository is always open here).
           if [ "$2" = someone/tiny-GGUF ]; then echo "commit 89abcdef0123456789abcdef0123456789abcdef"; echo "access ${FAKE_ORIGIN_ACCESS:-open}"
           else cat "$FAKE/listing"; echo "access open"; fi ;;
  hf) shift; r="$1"; case " ${vols[*]} " in *hf-token*) echo "token $r" >> "$FAKE/token.log" ;; esac; from="$FAKE/pkg"; [ "$r" != someone/tiny-GGUF ] || from="$FAKE/origin"; shift; files=(); dir=""; rev=""
      while [ $# -gt 0 ]; do case "$1" in
        --local-dir) dir="$2"; shift 2 ;; --revision) rev="$2"; shift 2 ;; *) files+=("$1"); shift ;; esac; done
      # The container sees only its mounts: the local dir must be inside one.
      host=""; for v in "${vols[@]}"; do src="${v%%:*}"; dst="${v#*:}"; dst="${dst%%:*}"
        if [ "$dir" = "$dst" ] || [[ "$dir" == "$dst"/* ]]; then host="$src${dir#"$dst"}"; fi; done
      [ -n "$host" ] || { echo "no mount for $dir" >&2; exit 1; }
      echo "hf $r $rev ${files[*]}" >> "$FAKE/hf.log"
      for f in "${files[@]}"; do mkdir -p "$(dirname "$host/$f")"; cp "$from/$f" "$host/$f"; done
      mkdir -p "$host/.cache/huggingface"; echo meta > "$host/.cache/huggingface/x"
      [ -z "${FAKE_CORRUPT:-}" ] || [ ! -f "$host/$FAKE_CORRUPT" ] || printf 'x' >> "$host/$FAKE_CORRUPT"
      # A plant runs only in the weights' staging download.
      if [ -f "$FAKE/plant" ] && [[ "$host" == */.loom-origins/* ]]; then bash "$FAKE/plant" "$host"; rm -f "$FAKE/plant"; fi ;;
  *) exit 9 ;;
esac
S
cat > "$work/bin/df" <<'S'
#!/bin/bash
printf 'Avail\n%s\n' "${FAKE_FREE:-999999999999}"
S
chmod +x "$work/bin/podman" "$work/bin/df"
printf 'HALOGEN_IMAGE=img@sha256:1\nHALOGEN_VERSION=9.9.9\nHALOGEN_VARIANT=no-npu\nHALOGEN_WEIGHTS_REPO=weights/repo\nHALOGEN_WEIGHTS_REVISION=wrev\n' > "$work/release.env"
export HALOGEN_STATE_DIR="$work/state" PATH="$work/bin:$PATH" HALOGEN_RELEASE_FILE="$work/release.env" HALOGEN_MODELS_DIR="$work/models" \
  HALOGEN_HF_TOKEN_FILE="$work/none" HALOGEN_PROGRESS_S=0 HALOGEN_FLASH_FILE="$work/flash-checkpoint" \
  HALOGEN_LOOM_PLAN="$repo/files/usr/libexec/halogen/loom-plan" HALOGEN_FLASH_CATALOG="$work/none" \
  HALOGEN_RENDER=/bin/true
tool="$repo/files/usr/libexec/halogen/flash-checkpoint"
ok() { echo "ok: $*"; }
fail() { echo "$*" >&2; [ ! -f "$work/out" ] || cat "$work/out" >&2; exit 1; }
info() { sed -n "s/^$2=//p" "$work/models/flash/$1/halos.info"; }
pull() { listing > "$work/listing"; : > "$work/hf.log"; "$tool" pull "$@" > "$work/out" 2>&1; }
d="$work/models/flash/tiny"

reset
pull someone/tiny-loom --as tiny || fail "a good Loom pull failed"
{ [ "$(cat "$d/parameter/tiny-Q4.gguf")" = 'GGUF weights' ] && [ "$(cat "$d/parameter/draft.gguf")" = 'GGUF draft' ]; } || fail "the weights aren't where model.json names them"
{ [ -f "$d/model.json" ] && [ -f "$d/model.json.lock" ] && [ -f "$d/program/kernel/deep.loom" ] && [ -f "$d/tokenizer.json" ] && [ -f "$d/weights.loom" ]; } || fail "package files are missing"
{ [ ! -e "$d/README.md" ] && [ ! -e "$d/REPORT.md" ] && [ ! -e "$d/scripts" ] && [ ! -e "$d/parameter/unrelated.gguf" ]; } || fail "files the program doesn't use were downloaded"
{ [ ! -e "$d/.cache" ] && [ ! -e "$d/.loom-origins" ]; } || fail "hf's records or the staging folder stayed"
grep -qx "hf someone/tiny-GGUF $ocommit tiny-Q4.gguf MTP/draft.gguf" "$work/hf.log" || grep -qx "hf someone/tiny-GGUF $ocommit MTP/draft.gguf tiny-Q4.gguf" "$work/hf.log" \
  || fail "the weights weren't fetched at the lock's commit: $(cat "$work/hf.log")"
grep -q "^hf someone/tiny-loom $commit model.json model.json.lock$" "$work/hf.log" || fail "the card wasn't fetched first at the exact commit"
grep -q -- "-v $d/.loom-origins/checkpoint:/models/flash/tiny/.loom-origins/checkpoint " "$work/podman.log" || fail "the weights download had more than its staging folder"
{ [ "$(info tiny format)" = loom ] && [ "$(info tiny checkpoint)" = model.json ] && [ "$(info tiny model)" = loom ] && [ "$(info tiny verified)" = pass ] \
  && [ "$(info tiny loom_id)" = tester/tiny-loom ] && [ "$(info tiny origin)" = "checkpoint someone/tiny-GGUF@$ocommit" ]; } || fail "halos.info is wrong: $(cat "$d/halos.info")"
if ! grep -q "  parameter/tiny-Q4.gguf$" "$d/halos.sums" || ! grep -q "  program/kernel/deep.loom$" "$d/halos.sums"; then fail "halos.sums lacks files"; fi
grep -qx 'name=tiny' "$work/out" || fail "no name line"
ok "a Loom pull takes the package and the weights its card names, at the pinned commits, into the card's paths"

# Pulled again: nothing already there at its size is downloaded again.
pull someone/tiny-loom --as tiny || fail "a second pull failed"
if grep -q tiny-GGUF "$work/hf.log"; then fail "weights already on disk were downloaded again"; fi
# A package file changed on disk at its own size is taken again, not kept to fail every pull.
printf 'LLM' > "$d/program/llm.loom"
pull someone/tiny-loom --as tiny || fail "a pull didn't mend a changed package file"
[ "$(cat "$d/program/llm.loom")" = llm ] || fail "the changed package file stayed"
ok "an interrupted or repeated pull resumes"

# The token goes only to a gated origin's download, never to the open package's.
echo secret > "$work/hf-token"; rm -rf "$d"; : > "$work/token.log"
HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/tiny-loom --as tiny || fail "a Loom pull with a token set failed"
[ ! -s "$work/token.log" ] || fail "an open Loom pull held the token: $(cat "$work/token.log")"
rm -rf "$d"; : > "$work/token.log"
FAKE_ORIGIN_ACCESS=gated HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/tiny-loom --as tiny || fail "a Loom pull with a gated origin failed"
[ "$(sort -u "$work/token.log")" = "token someone/tiny-GGUF" ] || fail "the token didn't go to the gated origin only: $(cat "$work/token.log")"
rm -rf "$d"
if FAKE_ORIGIN_ACCESS=gated pull someone/tiny-loom --as tiny; then fail "a gated origin was pulled without a token"; fi
grep -q 'someone/tiny-GGUF is gated' "$work/out" || fail "the gated origin wasn't explained"
[ ! -e "$d/halos.info" ] || fail "a stopped Loom pull left a record"
pull someone/tiny-loom --as tiny || fail "a Loom pull after a stopped one failed"
ok "the Hugging Face token goes only to a gated origin's download"

# verify checks every file's hash again, and refuses strays and links.
"$tool" verify tiny > "$work/out" 2>&1 || fail "verify of a good Loom program failed"
printf 'x' >> "$d/parameter/draft.gguf"
if "$tool" verify tiny > "$work/out" 2>&1; then fail "verify passed a changed weights file"; fi
[ "$(info tiny verified)" = fail ] || fail "a failed verify wasn't recorded"
pull someone/tiny-loom --as tiny || fail "pulling again didn't mend it"
[ "$(info tiny verified)" = pass ] || fail "the mended pull isn't verified"
echo stray > "$d/program/extra.loom"
if "$tool" verify tiny > "$work/out" 2>&1; then fail "verify passed a file the pull didn't take"; fi
grep -q "extra.loom isn't one of the files its pull took" "$work/out" || fail "the stray file wasn't named"
rm "$d/program/extra.loom"; ln -s /etc/hostname "$d/program/link.loom"
if "$tool" verify tiny > "$work/out" 2>&1; then fail "verify passed a link"; fi
rm "$d/program/link.loom"; "$tool" verify tiny > /dev/null 2>&1 || fail "verify failed after the clean-up"
ok "verify checks a Loom program's files against the hashes recorded at the pull"

# Weights that don't match the lock's hash are deleted and the pull fails.
reset; FAKE_CORRUPT=tiny-Q4.gguf pull someone/tiny-loom --as bad && fail "corrupt weights were kept"
grep -q "parameter/tiny-Q4.gguf doesn't match the hash in its model.json.lock" "$work/out" || fail "the mismatch wasn't said"
[ ! -e "$work/models/flash/bad/parameter/tiny-Q4.gguf" ] || fail "the corrupt file stayed"
rm -rf "$work/models/flash/bad"
# A package file that doesn't match Hugging Face's listing is refused too.
reset; listing > "$work/listing"; put program/llm.loom changed
: > "$work/hf.log"; if "$tool" pull someone/tiny-loom --as bad > "$work/out" 2>&1; then fail "a changed package file was kept"; fi
grep -q "program/llm.loom does not match" "$work/out" || fail "the changed package file wasn't named"
rm -rf "$work/models/flash/bad"
# A download that plants a link where weights go: never followed, never kept.
reset; printf 'rm -f "$1/tiny-Q4.gguf"; ln -s /etc/passwd "$1/tiny-Q4.gguf"\n' > "$work/plant"
if pull someone/tiny-loom --as bad; then fail "a planted link was taken as weights"; fi
[ ! -L "$work/models/flash/bad/parameter/tiny-Q4.gguf" ] || fail "the link was moved into place"
[ ! -e "$work/models/flash/bad/halos.info" ] || fail "a failed pull left a halos.info"
rm -rf "$work/models/flash/bad"
ok "weights and package files that don't match their hashes, and planted links, are refused"

# What loom-plan refuses: an origin without an exact commit, weights the lock doesn't hash, a path
# out of the folder, and weights from a web address.
plan_refuses() {
  listing | awk -F'\t' '$1 == "file" { print $2 "\t" $3 "\t" $4 "\t" $5 }' > "$work/l"
  if python3 -I "$repo/files/usr/libexec/halogen/loom-plan" "$work/pkg/model.json" "$work/pkg/model.json.lock" "$work/l" > /dev/null 2> "$work/out"; then fail "loom-plan accepted $1"; fi
  grep -q "$2" "$work/out" || fail "loom-plan's refusal of $1 says: $(cat "$work/out")"
}
reset; sed -i "s/\"resolved\": {\"revision\": \"$ocommit\"}/\"resolved\": {\"revision\": \"main\"}/; s/\"revision\": \"$ocommit\"}}/\"revision\": \"main\"}}/" "$work/pkg/model.json.lock"
plan_refuses "an origin without a commit" "pins no exact commit"
reset; python3 -I -c 'import json,sys; p=sys.argv[1]; d=json.load(open(p)); d["files"]=d["files"][1:]; json.dump(d,open(p,"w"))' "$work/pkg/model.json.lock"
plan_refuses "weights without a hash" "gives no size and sha256"
reset; sed -i 's|"parameter/tiny-Q4.gguf"|"../../configs/api-key"|' "$work/pkg/model.json"
plan_refuses "a path outside the folder" "isn't a plain path inside the folder"
reset; card ', "document": {"kind": "url", "url": "https://example.com/"}'; sed -i 's|"@checkpoint/tiny-Q4.gguf"|"@document/tiny-Q4.gguf"|' "$work/pkg/model.json"
plan_refuses "weights from a web address" "comes from a web address"
reset; sed -i 's|"tokenizer.json"}|"tokenizer.json"}, "x": {"path": "halos.info", "origin": "@checkpoint/tiny-Q4.gguf"}|' "$work/pkg/model.json"
plan_refuses "a halOS file's name" "isn't a plain path inside the folder"
reset; python3 -I -c 'import json,sys; p=sys.argv[1]; d=json.load(open(p)); d["schema_version"]=9; json.dump(d,open(p,"w"))' "$work/pkg/model.json"
plan_refuses "an unknown card schema" "halOS knows 1 and 2"
reset; sed -i 's|"parameter/tiny-Q4.gguf"|"-local-dir"|' "$work/pkg/model.json"
plan_refuses "a path hf would read as an option" "isn't a plain path inside the folder"
reset; sed -i 's|"@checkpoint/tiny-Q4.gguf"|"@che\\tck/tiny-Q4.gguf"|' "$work/pkg/model.json"
plan_refuses "an odd origin name" "isn't a plain origin name"
reset; sed -i 's|"parameter/tiny-Q4.gguf"|"adapters/tiny-Q4.gguf"|' "$work/pkg/model.json"
plan_refuses "a file in adapters/" "isn't a plain path inside the folder"
reset; sed -i 's|"parameter/draft.gguf"|"program"|' "$work/pkg/model.json"
plan_refuses "a file where a folder must be" "is a file, but"
reset; rm "$work/pkg/tokenizer.json"; sed -i 's|"tokenizers": {"text": "tokenizer.json"}|"tokenizers": {}|' "$work/pkg/model.json"
plan_refuses "a package without its own tokenizer.json" "no tokenizer.json in its top folder"
reset; python3 -I -c 'import json,sys; p=sys.argv[1]; d=json.load(open(p)); d["origins"]={"checkpoint": []}; json.dump(d,open(p,"w"))' "$work/pkg/model.json.lock"
plan_refuses "a lock with values of the wrong type" "pins no exact commit"
reset; python3 -I -c 'print("[" * 100000 + "]" * 100000)' > "$work/pkg/model.json"
plan_refuses "a card nested too deeply" "nested too deeply\|type halOS doesn't expect\|isn't JSON"
ok "loom-plan refuses cards it can't check"

# A repository with a .hgn checkpoint is never taken for a Loom program, and --file is refused.
reset; if pull someone/tiny-loom --as tiny2 --file other.gguf; then fail "--file was accepted for a Loom package"; fi
grep -q "doesn't apply to a Loom program" "$work/out" || fail "--file's refusal wasn't said"
rm -rf "$work/models/flash/tiny2"
# A repository with a model.json but no .loom program (a GGUF repository, say) isn't a Loom package.
reset; rm -r "$work/pkg/program" "$work/pkg/weights.loom"
pull someone/tiny-loom --as tiny3 || true
if grep -q "is a Loom program package" "$work/out"; then fail "a repository without .loom files was taken for a Loom package"; fi
rm -rf "$work/models/flash/tiny3"

# render-config serves the folder, names the model after it, and passes the Loom settings only then.
cat > "$work/allowed" <<'A'
HALOGEN_LOOM_PRESET
HALOGEN_LOOM_MODE
HALOGEN_LOOM_SAMPLER
HALOGEN_VISION_TOWER
HALOGEN_MODEL_ID
A
render() {
  sed -e "s|^api_key_off=.*|api_key_off=$work/none|" -e "s|^search_dropin=.*|search_dropin=$work/none|" -e "s|^search_conf=.*|search_conf=$work/none|" \
    "$repo/files/usr/libexec/halogen/render-config" > "$work/render-config"
  HALOGEN_CONFIG_FILE="$work/halogen.env" HALOGEN_ALLOWED_FILE="$work/allowed" XDG_RUNTIME_DIR="$work/run" HALOGEN_NPU_LIST="$work/none" \
    HALOGEN_CACHE_CHOICE_FILE="$work/none" HALOGEN_RECORDS_DROPIN="$work/none" HALOGEN_DRAFTER_CHOICE_FILE="$work/none" \
    bash "$work/render-config" --show 2> "$work/render.err"
}
reset; pull someone/tiny-loom --as tiny || fail "the pull for render-config failed"
printf 'HALOGEN_LOOM_MODE=native\nHALOGEN_LOOM_PRESET=chat\nHALOGEN_VISION_TOWER=1\n' > "$work/halogen.env"
echo tiny > "$work/flash-checkpoint"
render > "$work/eff"
grep -qx 'HALOGEN_CHECKPOINT=/models/flash/tiny/' "$work/eff" || fail "render-config didn't serve the Loom folder: $(cat "$work/eff" "$work/render.err")"
grep -qx 'HALOGEN_MODEL_ID=tiny' "$work/eff" || fail "the model id isn't the folder's name"
{ grep -qx 'HALOGEN_LOOM_MODE=native' "$work/eff" && grep -qx 'HALOGEN_LOOM_PRESET=chat' "$work/eff"; } || fail "the Loom settings didn't pass"
if grep -q HALOGEN_VISION_TOWER "$work/eff"; then fail "the vision tower setting reached a Loom program"; fi
printf 'HALOGEN_LOOM_MODE=weird\nHALOGEN_LOOM_PRESET=a b\n' > "$work/halogen.env"; render > "$work/eff"
if grep -q HALOGEN_LOOM "$work/eff"; then fail "odd Loom settings passed"; fi
printf 'HALOGEN_LOOM_MODE=native\n' > "$work/halogen.env"; echo official > "$work/flash-checkpoint"; render > "$work/eff"
if grep -q HALOGEN_LOOM "$work/eff"; then fail "a Loom setting reached a Halogen checkpoint"; fi
echo tiny > "$work/flash-checkpoint"; rm "$d/model.json"; render > "$work/eff"
grep -q 'HALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/' "$work/eff" || fail "a Loom folder without model.json was served"
echo official > "$work/flash-checkpoint"; reset; pull someone/tiny-loom --as tiny || fail "the second pull for render-config failed"
echo tiny > "$work/flash-checkpoint"; rm "$d/tokenizer.json"; render > "$work/eff"
grep -q 'HALOGEN_CHECKPOINT=/models/flash/qwen3.8-flash-next/' "$work/eff" || fail "a Loom folder without its tokenizer.json was served"
ok "render-config serves a checked Loom program's folder, with its own name and the Loom settings"
