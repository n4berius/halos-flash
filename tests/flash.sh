#!/bin/bash
# halos flash pull and verify's helper against fake podman (hf, Python, Halogen's tools).
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/models/flash/qwen3.8-flash-next/tokenizer" "$work/repo/tokenizer"
export FAKE="$work"
echo '{"official": true}' > "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json"
echo '{"official vocab": 1}' > "$work/models/flash/qwen3.8-flash-next/tokenizer/vocab.json"; echo '#official merges' > "$work/models/flash/qwen3.8-flash-next/tokenizer/merges.txt"

# The fake repository: its files, and the listing Hugging Face would give for them.
commit=0123456789abcdef0123456789abcdef01234567
put() { mkdir -p "$(dirname "$work/repo/$1")"; printf '%s' "$2" > "$work/repo/$1"; }
listing() {
  echo "commit $commit"
  (cd "$work/repo" && find . -type f | sed 's|^\./||' | sort) | while read -r f; do
    size="$(stat -c %s "$work/repo/$f")"
    blob="$({ printf 'blob %d\0' "$size"; cat "$work/repo/$f"; } | sha1sum | cut -d' ' -f1)"
    case "$f" in *.hgn|*.safetensors|*.gguf) sha="$(sha256sum "$work/repo/$f" | cut -d' ' -f1)" ;; *) sha=- ;; esac
    printf 'file\t%s\t%s\t%s\t%s\n' "$f" "$size" "$sha" "$blob"
  done
}
# release.env pins flash pull 27b (or 35b-a3b) to the fake repository as it is now (every .hgn at
# the top and tokenizer/ file), at $commit, as scripts/pin-model.sh would.
pin_model() {
  local key="$1" sums=() f
  sed -i "/^HALOGEN_${key}_/d" "$work/release.env"
  while read -r f; do sums+=("$f:$(sha256sum "$work/repo/$f" | cut -d' ' -f1)"); done \
    < <(cd "$work/repo" && find . -type f | sed 's|^\./||' | grep -E '^([^/]+\.hgn|tokenizer/[^/]+)$' | sort)
  printf 'HALOGEN_%s_REPO=%s\nHALOGEN_%s_REVISION=%s\nHALOGEN_%s_SHA256="%s"\n' "$key" "$2" "$key" "${3:-$commit}" "$key" "${sums[*]}" >> "$work/release.env"
}
pin27() { pin_model 27B "$@"; }
pin35() { pin_model 35B "$@"; }
reset_repo() {
  rm -rf "$work/repo"; mkdir -p "$work/repo"
  put model.hgn checkpoint; put qwen38-flash-next-ngram.hgn table; put qwen38-flash-next-vision.hgn eyes
  put qwen38-flash-next-drafter-r2.hgn drafter   # Peonist's layout since Halogen 0.20.6: not a checkpoint
  put tokenizer/tokenizer.json '{"custom": true}'; put tokenizer/chat_template.jinja '{{ x }}'
  put tokenizer/evil.py 'import os'; put README.md hello; put model.safetensors.bin pickle
}

cat > "$work/bin/podman" <<'S'
#!/bin/bash
# Plays the pinned image: /models is the test's folder, and the entrypoint picks the tool.
echo "podman $*" >> "$FAKE/podman.log"
# The pull lock (fd 9) must not reach podman: its conmon would hold it after a hard kill.
[ ! -e /proc/self/fd/9 ] || echo "podman $*" >> "$FAKE/fd9.log"
# Removing the container ends a "container" that ignores SIGTERM (FAKE_HANG below).
if [ "$1" = rm ] && [ -s "$FAKE/hang.pid" ]; then kill -9 "$(cat "$FAKE/hang.pid")" 2> /dev/null; fi
[ "$1" = run ] || exit 0
shift; entry=""; vols=()
while [ $# -gt 0 ]; do
  case "$1" in
    --entrypoint) entry="$2"; shift 2 ;;
    -v) vols+=("$2"); shift 2 ;;
    -e) case "$2" in HALOGEN_MTP_HEAD=*) HALOGEN_MTP_HEAD_SEEN="${2#*=}" ;; esac; shift 2 ;;
    --tmpfs|--security-opt|--cap-drop|--device|--group-add|--ulimit|--name) shift 2 ;;
    -*) shift ;;
    *) shift; break ;;
  esac
done
tok=0; for v in "${vols[@]}"; do case "$v" in *hf-token*) tok=1 ;; esac; done
# FAKE_HANG=<entrypoint>: that step's "container" ignores SIGTERM until it is removed.
if [ -n "${FAKE_HANG:-}" ] && [ "$FAKE_HANG" = "$entry" ]; then trap '' TERM INT HUP; sleep 30 & echo "$!" > "$FAKE/hang.pid"; wait; exit 1; fi
case "$entry" in
  python3) cat > /dev/null
           if [ -n "${FAKE_HUB_ERROR:-}" ]; then echo "error $FAKE_HUB_ERROR"
           # FAKE_PRIVATE: without the token the repository answers as missing.
           elif [ -n "${FAKE_PRIVATE:-}" ] && [ "$tok" = 0 ]; then echo "error 401 Client Error. Repository Not Found"
           elif [ -f "$FAKE/listing-${2//\//_}" ]; then cat "$FAKE/listing-${2//\//_}"; else cat "$FAKE/listing"; fi
           # FAKE_ACCESS_<repo>: what Hugging Face says of the repository (open when unset).
           a="FAKE_ACCESS_${2//[^A-Za-z0-9]/_}"; echo "access ${!a:-open}"
           # Whether this run held the token, per repository.
           [ "$tok" = 0 ] || echo "list $2" >> "$FAKE/token.log" ;;
  hf) shift; from="$FAKE/repo"; [ "$1" != weights/repo ] || from="$FAKE/weights"
      [ "$1" != peonist-ai/halogen-qwen4-35b-a3b-ht4 ] || [ ! -d "$FAKE/peonist35" ] || from="$FAKE/peonist35"
      echo "hf-repo $1" >> "$FAKE/hf.log"; [ "$tok" = 0 ] || echo "download $1" >> "$FAKE/token.log"; shift; files=(); dir=""; rev=""
      while [ $# -gt 0 ]; do case "$1" in
        --local-dir) dir="${2/\/models/$FAKE/models}"; shift 2 ;; --revision) rev="$2"; shift 2 ;;
        *) files+=("$1"); shift ;; esac; done
      echo "hf $rev ${files[*]}" >> "$FAKE/hf.log"
      # FAKE_PLANT_INFO: a hostile download writes its own "checked" record into the folder.
      [ -z "${FAKE_PLANT_INFO:-}" ] || printf 'repo=x\nverified=pass\n' > "$dir/halos.info"
      echo "Hint: update hf"
      # Like hf, a file already at its path with the same content isn't downloaded again.
      for f in "${files[@]}"; do
        if [ -f "$dir/$f" ] && cmp -s "$from/$f" "$dir/$f"; then continue; fi
        mkdir -p "$(dirname "$dir/$f")"; rm -rf "${dir:?}/$f"; cp "$from/$f" "$dir/$f"; echo "hf-copied $f" >> "$FAKE/hf.log"
      done
      [ -z "${FAKE_CORRUPT:-}" ] || printf 'x' >> "$dir/$FAKE_CORRUPT"
      # What a hostile download could leave behind it (a test plants it here).
      [ ! -f "$FAKE/plant" ] || { bash "$FAKE/plant" "$dir"; rm -f "$FAKE/plant"; } ;;
  /usr/local/bin/flash_serve) echo "loading"; echo "${FAKE_FACTS-61.2 0 1}" ;;
  "") if [ "$1" = convert ]; then
        echo "convert $2 $3" >> "$FAKE/convert.log"
        # Container paths through its mounts, the longest destination first (as the kernel sees them).
        host() { local v best="" bl=0 src dst; for v in "${vols[@]}"; do src="${v%%:*}"; dst="${v#*:}"; dst="${dst%%:*}"
                   if [[ "$1" == "$dst"/* ]] && [ "${#dst}" -gt "$bl" ]; then best="$src${1#"$dst"}"; bl="${#dst}"; fi; done; echo "$best"; }
        [ -f "$(host "$2")" ] || exit 1
        [ -f "$(host "$HALOGEN_MTP_HEAD_SEEN")" ] || exit 1
        [ -z "${FAKE_CONVERT_RC:-}" ] || exit "$FAKE_CONVERT_RC"
        o="$(host "$3")"; printf 'HGN1converted' > "$o"; echo junk > "$(dirname "$o")/stray.txt"
        exit 0
      fi
      if [ "$1" = ppl ]; then
        echo "ppl ${*:2}" >> "$FAKE/ppl.log"; echo "halogen ppl: prose" >&2
        [ "$2" != "${FAKE_PPL_FAIL:-none}" ] || exit 1
        out=""; prev=""; for a in "$@"; do [ "$prev" != --ref-out ] || out="$a"; prev="$a"; done
        if [ -n "$out" ]; then echo ref > "${out/\/models/$FAKE/models}"; echo '{"file":"o","tokens":297052,"ppl":3.8522}'
        else echo '{"file":"m","tokens":297052,"ppl":3.8109,"ref":{"topk":128,"kl":{"mean":0.136478,"median":0.045499,"p90":0.3,"p99":1.444613,"max":11.7},"top1_agreement":0.86463}}'; fi
        exit 0
      fi
      [ "$1" = verify ] || exit 9; echo "verify $2" >> "$FAKE/verify.log"
      case "$2" in *"${FAKE_BAD:-none}"*) echo "FAIL $2"; exit 1 ;; *) echo "PASS $2" ;; esac ;;
  *) exit 9 ;;
esac
S
cat > "$work/bin/df" <<'S'
#!/bin/bash
printf 'Avail\n%s\n' "${FAKE_FREE:-999999999999}"
S
chmod +x "$work/bin/podman" "$work/bin/df"
printf 'HALOGEN_IMAGE=img@sha256:1\nHALOGEN_VERSION=9.9.9\nHALOGEN_VARIANT=no-npu\nHALOGEN_WEIGHTS_REPO=weights/repo\nHALOGEN_WEIGHTS_REVISION=wrev\n' > "$work/release.env"
export HALOGEN_FLASH_FILE="$work/flash-checkpoint"
mkdir -p "$work/state"
export HALOGEN_STATE_DIR="$work/state" PATH="$work/bin:$PATH" HALOGEN_RELEASE_FILE="$work/release.env" HALOGEN_MODELS_DIR="$work/models" \
  HALOGEN_HF_TOKEN_FILE="$work/none" HALOGEN_PROGRESS_S=0
tool="$repo/files/usr/libexec/halogen/flash-checkpoint"
ok() { echo "ok: $*"; }
fail() { echo "$*" >&2; [ ! -f "$work/out" ] || cat "$work/out" >&2; exit 1; }
info() { sed -n "s/^$2=//p" "$work/models/flash/$1/halos.info"; }
pull() { listing > "$work/listing"; : > "$work/hf.log"; : > "$work/verify.log"; "$tool" pull "$@" > "$work/out" 2>&1; }

reset_repo
pull someone/My-Flash-HGN --as mine || fail "a good pull failed"
d="$work/models/flash/mine"
{ [ "$(cat "$d/model.hgn")" = checkpoint ] && [ "$(cat "$d/qwen38-flash-next-ngram.hgn")" = table ]; } || fail "files missing"
{ [ -f "$d/qwen38-flash-next-vision.hgn" ] && grep -q custom "$d/tokenizer/tokenizer.json"; } || fail "vision or tokenizer missing"
{ [ ! -e "$d/README.md" ] && [ ! -e "$d/model.safetensors.bin" ] && [ ! -e "$d/tokenizer/evil.py" ]; } || fail "files Halogen doesn't load were downloaded"
grep -qx "hf $commit model.hgn qwen38-flash-next-vision.hgn tokenizer/chat_template.jinja tokenizer/tokenizer.json" "$work/hf.log" || fail "not fetched at the exact commit: $(cat "$work/hf.log")"
# A draft head file the repository ships comes too (checked by its hash, not given to verify), and
# is listed for flash drafter; the official one drafts until it is chosen.
grep -qx "hf $commit qwen38-flash-next-drafter-r2.hgn" "$work/hf.log" || fail "the repository's draft head wasn't fetched: $(cat "$work/hf.log")"
{ [ "$(cat "$d/qwen38-flash-next-drafter-r2.hgn")" = drafter ] && [ "$(info mine drafter)" = qwen38-flash-next-drafter-r2.hgn ]; } || fail "the draft head wasn't kept and listed"
if grep -q drafter "$work/verify.log"; then fail "verify was given a draft head file"; fi
[ "$(info mine own_precision)" = 1 ] || fail "whether it carries its own precision wasn't recorded"
# A draft head hard-linked to another file (the official one, say) goes before the container gets
# the folder; a FIFO at its name is removed, never hashed (which would hang).
printf 'official' > "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn"
rm "$d/qwen38-flash-next-drafter-r2.hgn"; ln "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn" "$d/qwen38-flash-next-drafter-r2.hgn"
mkfifo "$d/old-drafter.hgn"
timeout 60 "$tool" pull someone/My-Flash-HGN --as mine > "$work/out" 2>&1 || fail "the pull with a hard-linked draft head failed"
{ [ "$(stat -c %h "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn")" = 1 ] && [ "$(cat "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn")" = official ] &&
  [ ! -e "$d/old-drafter.hgn" ] && [ "$(cat "$d/qwen38-flash-next-drafter-r2.hgn")" = drafter ]; } || fail "a hard link or FIFO at a draft head's name survived"
rm "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn"
grep -q 'sudo halos flash drafter mine qwen38-flash-next-drafter-r2.hgn' "$work/out" || fail "the pull doesn't say how to use its draft head"
# A copy of the official draft head is copied (its own file, no link), not downloaded.
printf 'drafter' > "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn"
pull someone/My-Flash-HGN --as mine2 || fail "a pull with the official draft head failed"
if grep -q 'drafter' "$work/hf.log"; then fail "a copy of the official draft head was downloaded"; fi
{ [ "$(cat "$work/models/flash/mine2/qwen38-flash-next-drafter-r2.hgn")" = drafter ] && [ ! -L "$work/models/flash/mine2/qwen38-flash-next-drafter-r2.hgn" ] &&
  [ "$(stat -c %h "$work/models/flash/mine2/qwen38-flash-next-drafter-r2.hgn")" = 1 ]; } || fail "the official draft head wasn't copied as a file of its own"
rm -rf "$work/models/flash/mine2" "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-drafter-r2-ht4.hgn"
: > "$work/podman.log"; pull someone/My-Flash-HGN --as mine || fail "the pull again failed"   # the checks below read its logs
{ [ "$(info mine repo)" = someone/My-Flash-HGN ] && [ "$(info mine commit)" = "$commit" ] && [ "$(info mine checkpoint)" = model.hgn ]; } || fail "info wrong"
{ [ "$(info mine verified)" = pass ] && [ "$(info mine verified_with)" = 9.9.9 ]; } || fail "verify not recorded"
grep -qx "verify /models/flash/mine/model.hgn" "$work/verify.log" || fail "the checkpoint was not verified"
if grep -q ngram "$work/verify.log"; then fail "verify was given the lookup table, which it doesn't take"; fi
grep -qx 'name=mine' "$work/out" || fail "no name line"
if grep -q '^Hint' "$work/out"; then fail "hf noise reached the output"; fi
grep 'podman run' "$work/podman.log" | grep ' verify ' | grep -q -- '--network=none --cap-drop=all' || fail "verify was not offline and without capabilities"
grep 'podman run' "$work/podman.log" | grep -- '--entrypoint hf' > "$work/runs"
grep -q -- '--cap-drop=all' "$work/runs" || fail "the download kept capabilities"
# The online containers have the pull's name (a leftover one is replaced); one left by an
# interrupted pull goes first, and the last one when the pull ends.
grep -q -- '--name halogen-pull-flash-mine --replace ' "$work/runs" || fail "the download container wasn't named"
grep -qx 'podman rm -f -i -t 0 halogen-pull-flash-mine' "$work/podman.log" || fail "a leftover pull container isn't removed"
tail -n 1 "$work/podman.log" | grep -qx 'podman rm -f -i -t 0 halogen-pull-flash-mine' || fail "the pull's container isn't removed at the end"
if grep -v -- "-v $work/models/flash/mine:/models/flash/mine " "$work/runs" | grep -q .; then fail "the download saw more than its own folder"; fi
grep 'podman run' "$work/podman.log" | grep -- '--entrypoint python3' > "$work/runs"
if grep -q -- ' -v ' "$work/runs"; then fail "the listing had a folder mounted"; fi
grep 'podman run' "$work/podman.log" | grep -e ' verify ' -e flash_serve > "$work/runs"
if grep -q -- '--network=none --cap-drop=all' "$work/runs"; then :; else fail "a check tool had network or capabilities"; fi
if grep -v -- "-v $work/models:/models:ro " "$work/runs" | grep -q .; then fail "a check tool could write the models"; fi
ok "a pull fetches only what Halogen loads, at the exact commit, checks it and records it"

# A checkpoint that carries its own lookup table doesn't need the 48 GB file.
FAKE_FACTS='61.2 1 1' pull someone/My-Flash-HGN --as own-table || fail "pull failed"
[ ! -e "$work/models/flash/own-table/qwen38-flash-next-ngram.hgn" ] || fail "the table was downloaded though the checkpoint carries one"
rm "$work/repo/qwen38-flash-next-ngram.hgn"
if FAKE_FACTS='61.2 0 1' pull someone/No-Table --as no-table; then fail "a checkpoint with no table anywhere was accepted"; fi
grep -q 'needs a lookup table' "$work/out" || fail "no explanation"
ok "the lookup table is fetched only when the checkpoint needs it, and a missing one is refused"

reset_repo; rm -r "$work/repo/tokenizer"
pull someone/No-Tokenizer --as no-tok || fail "pull failed"
{ grep -q official "$work/models/flash/no-tok/tokenizer/tokenizer.json" && [ ! -L "$work/models/flash/no-tok/tokenizer" ]; } || fail "official tokenizer not copied"
# The official tokenizer is copied only as plain files: a link in it (or in its place) stops the pull.
ln -s /etc/hostname "$work/models/flash/qwen3.8-flash-next/tokenizer/extra.json"
reset_repo; rm -r "$work/repo/tokenizer"
if pull someone/No-Tokenizer --as no-tok2; then fail "a pull copied an official tokenizer holding a link"; fi
grep -q "official tokenizer folder holds a link" "$work/out" || fail "the link in the official tokenizer wasn't named"
[ ! -L "$work/models/flash/no-tok2/tokenizer/extra.json" ] || fail "a link was copied into the checkpoint"
rm -f "$work/models/flash/qwen3.8-flash-next/tokenizer/extra.json"; rm -rf "$work/models/flash/no-tok2"
ok "a repository without a tokenizer gets a copy of the official one"
# A tokenizer/ with only a chat template and settings (Signal-3.8-Flash-Next-HGN-v2) gets the
# official vocabulary; its own chat template stays. A checkpoint pulled before the fix is filled
# in by verify.
reset_repo; rm "$work/repo/tokenizer/tokenizer.json"; put tokenizer/tokenizer_config.json '{"own": 1}'
pull someone/Half-Tokenizer --as half > "$work/out" 2>&1 || { cat "$work/out" >&2; fail "pull failed"; }
d="$work/models/flash/half/tokenizer"
{ grep -q official "$d/tokenizer.json" && grep -q official "$d/vocab.json" && grep -q official "$d/merges.txt" && grep -q own "$d/tokenizer_config.json" && [ -f "$d/chat_template.jinja" ]; } || fail "the vocabulary wasn't added, or the repository's own files were replaced"
grep -q 'official vocabulary was added (tokenizer.json vocab.json merges.txt)' "$work/out" || fail "the pull didn't say what it added"
# A pull again drops the added files with everything the repository lacks, and puts them back.
pull someone/Half-Tokenizer --as half > "$work/out" 2>&1 || { cat "$work/out" >&2; fail "the second pull failed"; }
grep -q official "$d/tokenizer.json" || fail "a pull again lost the added vocabulary"
[ "$(info half verified)" = pass ] || fail "a filled-in tokenizer didn't pass"
rm "$d/tokenizer.json"; "$tool" verify half > "$work/out" 2>&1 || { cat "$work/out" >&2; fail "verify didn't fill in the tokenizer"; }
grep -q official "$d/tokenizer.json" || fail "verify didn't add the vocabulary"
mv "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json" "$work/tok.bak"; rm "$d/tokenizer.json"
if "$tool" verify half > "$work/out" 2>&1; then fail "a checkpoint with no tokenizer.json passed"; fi
[ "$(info half verified)" = fail ] || fail "it wasn't recorded as failed, so flash use would switch to it"
mv "$work/tok.bak" "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json"
# A repository with a vocabulary of its own but no tokenizer.json is not mixed with the official one.
reset_repo; rm "$work/repo/tokenizer/tokenizer.json"; put tokenizer/vocab.json '{"own vocab": 1}'
if pull someone/Own-Vocab --as ownvocab > "$work/out" 2>&1; then fail "a vocabulary of its own was mixed with the official tokenizer"; fi
grep -q 'vocabulary of its own (vocab.json)' "$work/out" || { cat "$work/out" >&2; fail "no explanation"; }
[ ! -e "$work/models/flash/ownvocab/tokenizer/tokenizer.json" ] || fail "the official tokenizer.json was added beside its own vocabulary"
[ "$(info ownvocab verified)" = fail ] || fail "it wasn't recorded as failed"
ok "a tokenizer without tokenizer.json gets the official vocabulary, and one still without it, or with its own vocabulary, fails verify"

reset_repo
if FAKE_CORRUPT=model.hgn pull someone/Corrupt --as corrupt; then fail "a file with the wrong hash was accepted"; fi
{ grep -q "does not match" "$work/out" && [ ! -f "$work/models/flash/corrupt/halos.info" ]; } || fail "a bad file was recorded"
if FAKE_BAD=model.hgn pull someone/Bad --as bad; then fail "a file that fails verify was accepted"; fi
[ "$(info bad verified)" = fail ] || fail "the failed verify was not recorded"
ok "a file that differs from the repository or fails Halogen's verify can't be used"

put other.hgn second
if pull someone/Two; then fail "an ambiguous repository was accepted"; fi
grep -q 'several checkpoints.*model.hgn.*other.hgn' "$work/out" || fail "the choices were not listed"
pull someone/Two --file other.hgn --as two || fail "--file was refused"
{ [ "$(info two checkpoint)" = other.hgn ] && [ ! -e "$work/models/flash/two/model.hgn" ]; } || fail "the wrong checkpoint was fetched"
rm -rf "$work/repo"; mkdir -p "$work/repo"; put Model-Q4-00001-of-00002.gguf g
if pull someone/Gguf; then fail "an incomplete GGUF build was accepted"; fi
grep -q "no complete model build" "$work/out" || fail "no GGUF explanation"
ok "several checkpoints need --file, and an incomplete GGUF build is explained"

# GGUF repositories (#61): the shards at the exact commit, the official draft head from the
# weights repository, Halogen's convert offline into model.hgn, then verify.
wcommit=fedcba9876543210fedcba9876543210fedcba98
mkdir -p "$work/weights"; printf 'mtphead' > "$work/weights/qwen38-flash-next-mtp.hgn"
{ echo "commit $wcommit"; printf 'file\tqwen38-flash-next-mtp.hgn\t7\t%s\t-\n' "$(printf mtphead | sha256sum | cut -d' ' -f1)"; } > "$work/listing-weights_repo"
gguf_repo() {
  rm -rf "$work/repo"; mkdir -p "$work/repo"
  put UD-IQ4_XS/Flash-UD-IQ4_XS-00001-of-00002.gguf shard1; put UD-IQ4_XS/Flash-UD-IQ4_XS-00002-of-00002.gguf shard2
  put mmproj-F16.gguf proj; put Flash-MTP-draft.gguf draft; put README.md hello
}
gguf_repo; : > "$work/podman.log"; : > "$work/convert.log"
pull someone/Flash-GGUF --as gg || fail "a GGUF pull failed"
g="$work/models/flash/gg"
{ [ "$(cat "$g/model.hgn")" = HGN1converted ] && [ "$(info gg checkpoint)" = model.hgn ] && [ "$(info gg gguf)" = UD-IQ4_XS/Flash-UD-IQ4_XS ] \
  && [ "$(info gg verified)" = pass ] && [ "$(info gg commit)" = "$commit" ]; } || fail "the converted checkpoint isn't in place and recorded"
grep -qx "hf $commit UD-IQ4_XS/Flash-UD-IQ4_XS-00001-of-00002.gguf UD-IQ4_XS/Flash-UD-IQ4_XS-00002-of-00002.gguf" "$work/hf.log" || fail "the shards weren't fetched at the commit: $(cat "$work/hf.log")"
grep -qx "hf $wcommit qwen38-flash-next-mtp.hgn" "$work/hf.log" || fail "the draft head wasn't fetched from the weights repository: $(cat "$work/hf.log")"
if grep -qE 'mmproj|MTP-draft' "$work/hf.log"; then fail "a projector or llama.cpp draft head was downloaded"; fi
grep -qx "convert /models/gguf/UD-IQ4_XS/Flash-UD-IQ4_XS-00001-of-00002.gguf /models/out/gg/model.hgn" "$work/convert.log" || fail "convert wasn't given the first shard: $(cat "$work/convert.log")"
grep ' convert ' "$work/podman.log" > "$work/conv.line"
{ grep -q -- '--network=none' "$work/conv.line" && grep -q -- '--cap-drop=all' "$work/conv.line" && grep -q -- '--oom-score-adj=1000' "$work/conv.line" \
  && grep -q -- '-e HALOGEN_MTP_HEAD=/models/head/qwen38-flash-next-mtp.hgn' "$work/conv.line" \
  && grep -q -- '--read-only --read-only-tmpfs=false --tmpfs /run -v /tmp -v /var/tmp -v /root -v /dev/shm:/dev/shm ' "$work/conv.line" \
  && grep -q -- "-v $work/models/flash/.convert/gg:/models:ro,noexec,nosuid,nodev -v $work/models/flash/.convert/gg/out/gg:/models/out/gg:noexec,nosuid,nodev " "$work/conv.line" \
  && [ "$(grep -o -- ' -v ' "$work/conv.line" | wc -l)" = 6 ] && [ "$(stat -c %a "$g/model.hgn")" = 640 ]; } || fail "convert didn't run offline, unprivileged, read-only, seeing only its own work folder, with the head: $(cat "$work/conv.line")"
{ [ ! -e "$g/stray.txt" ] && [ ! -e "$work/models/flash/.convert/gg" ] && grep -q official "$g/tokenizer/tokenizer.json"; } || fail "strays, the download or a missing tokenizer"
grep -qx "verify /models/flash/gg/model.hgn" "$work/verify.log" || fail "verify didn't check the result"
grep -qx 'name=gg' "$work/out" || fail "no name= line for halos"
ok "a GGUF repository is downloaded, converted with the official draft head, verified, and the download removed"

if pull someone/Flash-GGUF --as gg; then fail "a pull over an existing checkpoint was accepted"; fi
put Q8_0/Flash-Q8_0.gguf q8
if pull someone/Flash-GGUF --as g2; then fail "several builds were accepted without --file"; fi
grep -q 'several GGUF builds.*Q8_0/Flash-Q8_0.*UD-IQ4_XS/Flash-UD-IQ4_XS' "$work/out" || fail "the builds weren't listed: $(cat "$work/out")"
pull someone/Flash-GGUF --as g2 --file Q8_0/Flash-Q8_0.gguf --keep-gguf || fail "--file of a GGUF build failed"
{ [ "$(info g2 gguf)" = Q8_0/Flash-Q8_0 ] && [ -f "$work/models/flash/.convert/g2/gguf/Q8_0/Flash-Q8_0.gguf" ] \
  && [ ! -e "$work/models/flash/.convert/g2/head" ] && [ ! -e "$work/models/flash/.convert/g2/out" ]; } || fail "--keep-gguf didn't keep only the GGUF"
if grep -q UD-IQ4_XS "$work/hf.log"; then fail "another build was downloaded"; fi
pull someone/Flash-GGUF --as g2b --file UD-IQ4_XS/Flash-UD-IQ4_XS-00002-of-00002.gguf || fail "--file naming the second shard failed"
[ "$(info g2b gguf)" = UD-IQ4_XS/Flash-UD-IQ4_XS ] || fail "a shard name didn't pick its build"
ok "several builds need --file (a build's name or any of its files), and --keep-gguf keeps the download"

put Q3_K_M/Flash-Q3_K_M.gguf q3
if pull someone/Flash-GGUF --as g3 --file Q3_K_M/Flash-Q3_K_M.gguf; then fail "a quantization Halogen refuses was pulled"; fi
{ grep -q "can't read" "$work/out" && [ ! -s "$work/hf.log" ]; } || fail "the refusal came after a download"
ok "quantizations Halogen refuses are refused before downloading"

# A conversion that fails keeps the download; the next pull doesn't download the shards again.
gguf_repo
if FAKE_CONVERT_RC=1 pull someone/Flash-GGUF --as g4; then fail "a failed conversion was accepted"; fi
{ grep -q 'convert-stop g4' "$work/out" && [ -f "$work/models/flash/.convert/g4/gguf/UD-IQ4_XS/Flash-UD-IQ4_XS-00001-of-00002.gguf" ] \
  && [ ! -e "$work/models/flash/g4" ]; } || fail "a failed conversion lost the download or left a checkpoint"
if FAKE_CONVERT_RC=137 pull someone/Flash-GGUF --as g4; then fail "a conversion out of memory was accepted"; fi
grep -q 'ran out of memory' "$work/out" || fail "running out of memory wasn't explained"
if [ -s "$work/hf.log" ]; then fail "the retry downloaded again: $(cat "$work/hf.log")"; fi
pull someone/Flash-GGUF --as g4 || fail "the retry failed"
ok "a failed conversion keeps the download for the retry"

# What a hostile download could leave: a link to the keys among the shards, a stray file.
gguf_repo; mkdir -p "$work/configs"; echo secret > "$work/configs/api-key"
printf 'ln -s %q "$1/UD-IQ4_XS/evil.gguf"; echo x > "$1/stray.bin"\n' "$work/configs/api-key" > "$work/plant"
pull someone/Flash-GGUF --as g5 --keep-gguf || fail "a pull with a planted link failed"
{ [ ! -L "$work/models/flash/.convert/g5/gguf/UD-IQ4_XS/evil.gguf" ] && [ ! -e "$work/models/flash/.convert/g5/gguf/stray.bin" ] \
  && [ "$(cat "$work/configs/api-key")" = secret ]; } || fail "a planted link or stray file survived"
if FAKE_CORRUPT=UD-IQ4_XS/Flash-UD-IQ4_XS-00002-of-00002.gguf pull someone/Flash-GGUF --as g6; then fail "a shard that differs from its hash was converted"; fi
grep -q 'does not match' "$work/out" || fail "the hash mismatch wasn't said"
if FAKE_FREE=1000 pull someone/Flash-GGUF --as g7; then fail "a GGUF pull without room was accepted"; fi
grep -q 'free' "$work/out" || fail "no space message"
# A work folder from another pull (or an old flash convert's download, with no gguf.info) goes
# before the download; a link in its place is refused and its target left alone.
mkdir -p "$work/models/flash/.convert/g8"; echo repo=x > "$work/models/flash/.convert/g8/convert.info"; echo old > "$work/models/flash/.convert/g8/old.bin"
pull someone/Flash-GGUF --as g8 || fail "a pull over an old work folder failed"
if [ -e "$work/models/flash/.convert/g8/old.bin" ] || [ -e "$work/models/flash/.convert/g8/convert.info" ]; then fail "the old work folder was kept"; fi
[ -f "$work/models/flash/g8/model.hgn" ] || fail "the pull over an old work folder made no checkpoint"
mkdir -p "$work/outside"; echo keep > "$work/outside/keep.bin"; ln -s "$work/outside" "$work/models/flash/.convert/g9"
if pull someone/Flash-GGUF --as g9; then fail "a pull went through a link at its work folder"; fi
[ "$(cat "$work/outside/keep.bin")" = keep ] || fail "a link's target at the work folder was changed"
rm "$work/models/flash/.convert/g9"
ok "a GGUF pull removes planted links, checks hashes and space", and clears an old work folder

# A shard tampered with at its right size is deleted when its hash fails, so the next pull fetches
# it again; a folder the download container made unwritable is opened up, not left stuck.
gguf_repo
printf 'ln -s x "$1/UD-IQ4_XS/l"; chmod 0555 "$1/UD-IQ4_XS" "$1"\n' > "$work/plant"
pull someone/Flash-GGUF --as g10 --keep-gguf || fail "a pull whose download folder was made read-only failed"
s2="$work/models/flash/.convert/g10/gguf/UD-IQ4_XS/Flash-UD-IQ4_XS-00002-of-00002.gguf"
rm -rf "$work/models/flash/g10"; printf 'shardX' > "$s2"
if pull someone/Flash-GGUF --as g10; then fail "a same-size tampered shard was converted"; fi
[ ! -e "$s2" ] || fail "the tampered shard was kept"
pull someone/Flash-GGUF --as g10 || fail "the pull after a tampered shard failed"
grep -q 'Flash-UD-IQ4_XS-00002-of-00002.gguf' "$work/hf.log" || fail "the tampered shard wasn't fetched again"
# flash convert-stop <name> deletes under the name's lock.
mkdir -p "$work/models/flash/.convert/g11/gguf/sub"; chmod 0555 "$work/models/flash/.convert/g11/gguf"
( exec 9>> "$work/state/pull-flash-g11.lock"; flock 9; sleep 5 ) & held=$!; sleep 1
if "$tool" convert-clear g11 > "$work/out" 2>&1; then fail "convert-clear ran under a held lock"; fi
wait "$held"
"$tool" convert-clear g11 > "$work/out" 2>&1 || fail "convert-clear failed"
[ ! -e "$work/models/flash/.convert/g11" ] || fail "convert-clear left the folder"
ok "a tampered shard is fetched again, read-only folders are opened up, and convert-clear takes the lock"
# A verify that fails keeps the download; full-precision builds are refused before downloading.
gguf_repo
if FAKE_BAD=model.hgn pull someone/Flash-GGUF --as g12; then fail "a result failing verify was accepted"; fi
[ -f "$work/models/flash/.convert/g12/gguf/UD-IQ4_XS/Flash-UD-IQ4_XS-00001-of-00002.gguf" ] || fail "a failed verify deleted the download"
put BF16/Flash-BF16-00001-of-00001.gguf b
if pull someone/Flash-GGUF --as g13 --file BF16/Flash-BF16; then fail "a full-precision build was pulled"; fi
[ ! -s "$work/hf.log" ] || fail "the full-precision refusal came after a download"
ok "a failed verify keeps the download, and full precision is refused"

reset_repo
for bad in '--as ../x' '--as official' '--as qwen3.8-flash-next' '--as halogen-qwen3.8-flash-next' '--as .hidden' '--revision -x' "--as a;b"; do
  # shellcheck disable=SC2086 # split on purpose: option and value
  if pull someone/Good $bad; then fail "accepted: $bad"; fi
done
if pull 'some one/x'; then fail "a bad repository name was accepted"; fi
if pull someone/Other --as mine; then fail "a name holding another repository was reused"; fi
grep -q 'already holds someone/My-Flash-HGN' "$work/out" || fail "no explanation"
{ [ ! -e "$work/models/flash/x" ] && [ ! -e "$work/models/x" ]; } || fail "something was created outside"
ok "names and revisions are checked, and a name holding another repository isn't overwritten"

if FAKE_FREE=1000 pull someone/Big --as big; then fail "a pull with no room was started"; fi
{ grep -q 'more and .* free' "$work/out" && [ ! -s "$work/hf.log" ]; } || fail "it downloaded before checking the room"
if FAKE_HUB_ERROR='401 Client Error' pull someone/Private --as private; then fail "a hub error was ignored"; fi
grep -q 'hf-token' "$work/out" || fail "no hint about a token"
ok "the free space is checked before the first byte, and hub errors are explained"

: > "$work/verify.log"
FAKE_BAD=model.hgn "$tool" verify bad > "$work/out" 2>&1 && fail "verify of a bad file passed"
# verify starts no named container and removes none: a pull of the same name may be running.
: > "$work/podman.log"; "$tool" verify mine > /dev/null 2>&1 || true
if grep -q -e 'podman rm' -e '--name' "$work/podman.log"; then fail "verify touched a pull's container"; fi
[ "$(info bad verified)" = fail ]
"$tool" verify mine > "$work/out" 2>&1 || fail "verify of a good file failed"
{ [ "$(info mine verified)" = pass ] && [ "$(grep -c . "$work/verify.log")" -ge 3 ]; } || fail "verify again did not check every file"
"$tool" verify ../mine > "$work/out" 2>&1 && fail "verify took a path"
ok "verify checks a pulled checkpoint again and records the answer"

# Qwen3.8-27B (Halogen 0.21.0's second engine): Halogen picks the engine by the model the header
# names; the pull guesses by a qwen38-27b-*.hgn name until the file is there. Its vision tower is
# its own, and it takes no lookup table or draft head file; flash check and flash drafter don't apply.
hdr() { printf 'HGN1'; head -c 36 /dev/zero; printf '%s' "$1"; head -c $((64 - ${#1})) /dev/zero; printf 'rest'; }
reset_repo; rm "$work/repo/model.hgn"; hdr qwen3.8-27b-ht4 > "$work/repo/qwen38-27b-ht4.hgn"; put qwen38-27b-vision.hgn eyes27
: > "$work/podman.log"
# flash pull 27b is Peonist's own 27B repository, named qwen3.8-27b.
pin27 peonist-ai/halogen-qwen3.8-27b-ht4
pull 27b || fail "a 27B checkpoint wasn't pulled"
{ grep -q 'from peonist-ai/halogen-qwen3.8-27b-ht4' "$work/out" && grep -qx 'name=qwen3.8-27b' "$work/out"; } || fail "27b didn't name Peonist's 27B repository"
mv "$work/models/flash/qwen3.8-27b" "$work/models/flash/q27"
d27="$work/models/flash/q27"
{ [ "$(cat "$d27/qwen38-27b-vision.hgn")" = eyes27 ] && [ ! -e "$d27/qwen38-flash-next-vision.hgn" ] && [ ! -e "$d27/qwen38-flash-next-ngram.hgn" ] \
  && [ ! -e "$d27/qwen38-flash-next-drafter-r2.hgn" ] && [ -z "$(info q27 drafter)" ]; } || fail "the 27B got Flash-Next's companions, or not its own vision tower: $(ls "$d27")"
{ [ "$(info q27 model)" = qwen3.8-27b ] && [ "$(info q27 verified)" = pass ] && grep -q 'halogen-qwen3.8-27b' "$work/out"; } || fail "the 27B wasn't recorded or explained"
if grep -q flash_serve "$work/podman.log"; then fail "Flash-Next's server binary was asked about the 27B"; fi
if "$tool" drafter q27 off > "$work/out" 2>&1; then fail "a draft head choice was taken for the 27B"; fi
grep -q 'no draft head' "$work/out" || fail "the drafter refusal wasn't explained"
HALOGEN_DRAFTER_CHOICE_FILE="$work/flash-drafter" "$tool" drafter q27 official > "$work/out" 2>&1 || fail "drafter official (no line) was refused for the 27B"
if "$tool" check-prepare q27 > "$work/out" 2>&1; then fail "flash check took the 27B"; fi
grep -q 'Qwen3.8-27B' "$work/out" || fail "the check refusal wasn't explained"
# By the header: a file of any name that declares the 27B gets the 27B's vision tower, not Flash-Next's.
reset_repo; hdr qwen3.8-27b-ht4 > "$work/repo/model.hgn"; put qwen38-27b-vision.hgn eyes27
pull someone/Renamed-27B --as r27 || fail "a 27B by its header wasn't pulled"
d27="$work/models/flash/r27"
{ [ -f "$d27/qwen38-27b-vision.hgn" ] && [ ! -e "$d27/qwen38-flash-next-vision.hgn" ] && [ ! -e "$d27/qwen38-flash-next-ngram.hgn" ] \
  && [ "$(info r27 model)" = qwen3.8-27b ]; } || fail "a 27B by header kept Flash-Next's companions: $(ls "$d27")"
# And a qwen38-27b-*.hgn name whose header says Flash-Next is Flash-Next, as Halogen reads it.
reset_repo; rm "$work/repo/model.hgn"; hdr qwen3.8-flash-next-v2 > "$work/repo/qwen38-27b-odd.hgn"
pull someone/Odd --as odd || fail "a Flash-Next checkpoint with a 27B name wasn't pulled"
{ [ "$(info odd model)" = qwen3.8-flash-next ] && [ -f "$work/models/flash/odd/qwen38-flash-next-vision.hgn" ] \
  && [ -f "$work/models/flash/odd/qwen38-flash-next-ngram.hgn" ]; } || fail "the header didn't win over the name"
# A 27B repository without a tokenizer gets no Flash-Next one; a checkpoint whose header names a
# companion file (verify passes those, a start refuses them) fails.
reset_repo; rm -r "$work/repo/model.hgn" "$work/repo/tokenizer"; hdr qwen3.8-27b-ht4 > "$work/repo/qwen38-27b-ht4.hgn"
if pull someone/No-Tok-27B --as nt27; then fail "a 27B was given Flash-Next's tokenizer"; fi
grep -q "not Qwen3.8-27B's" "$work/out" || fail "the missing 27B tokenizer wasn't explained"
reset_repo; hdr qwen3.8-27b-vision > "$work/repo/model.hgn"
if pull someone/Companion --as comp; then fail "a companion file passed as a checkpoint"; fi
{ grep -q 'companion file' "$work/out" && [ "$(info comp verified)" = fail ]; } || fail "the companion file wasn't named or recorded"
# Where the Flash model was never downloaded (served by memory), a 27B still pulls: it brings its
# own tokenizer. A Flash-Next one still needs the official.
reset_repo; rm "$work/repo/model.hgn"; hdr qwen3.8-27b-ht4 > "$work/repo/qwen38-27b-ht4.hgn"
mv "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json" "$work/tok.bak"
pull someone/Small-27B --as s27 || { cat "$work/out" >&2; fail "a 27B didn't pull without the official tokenizer"; }
# flash pull 27b by its alias, whatever Peonist calls the file.
reset_repo; hdr qwen3.8-27b-ht4 > "$work/repo/model.hgn"
pin27 someone/Plain-27B
pull 27b --as p27 || { cat "$work/out" >&2; fail "flash pull 27b of a model.hgn didn't pull without the official tokenizer"; }
grep -qx "hf $commit model.hgn tokenizer/chat_template.jinja tokenizer/tokenizer.json" "$work/hf.log" \
  || fail "flash pull 27b didn't fetch the pinned files at the pinned commit: $(cat "$work/hf.log")"
rm -rf "$work/models/flash/p27"
# flash pull 27b takes only what this release pins: the commit, each file's sha256 (small files
# too, which Hugging Face lists only by git blob id), and no file the pin doesn't name.
# A second checkpoint the pin doesn't list (Peonist adds one after the pin) is never seen.
pin27 someone/Plain-27B; put qwen38-27b-other.hgn other
pull 27b --as p27 || { cat "$work/out" >&2; fail "flash pull 27b saw a checkpoint the pin doesn't list"; }
{ ! grep -q qwen38-27b-other "$work/hf.log" && [ ! -e "$work/models/flash/p27/qwen38-27b-other.hgn" ]; } || fail "a file the pin doesn't list was downloaded"
rm "$work/repo/qwen38-27b-other.hgn"; rm -rf "$work/models/flash/p27"
pin27 someone/Plain-27B; hdr qwen3.8-27b-ht5 > "$work/repo/model.hgn"
if pull 27b --as p27; then fail "a 27B whose LFS hash differs from the pin was pulled"; fi
{ grep -q "doesn't match the hash this release pins" "$work/out" && [ ! -s "$work/hf.log" ]; } || fail "a changed 27B wasn't refused before the download"
pin27 someone/Plain-27B; put tokenizer/chat_template.jinja '{{ changed }}'
if pull 27b --as p27; then fail "a 27B whose small file differs from the pin was pulled"; fi
grep -q "chat_template.jinja does not match" "$work/out" || fail "a changed small file wasn't refused by its pinned hash"
[ "$(info p27 verified 2>/dev/null)" != pass ] || fail "a 27B that failed the pinned hashes was recorded as passed"
rm -rf "$work/models/flash/p27"
pin27 someone/Plain-27B fedcba9876543210fedcba9876543210fedcba98
if pull 27b --as p27; then fail "a 27B at another commit than the pinned one was pulled"; fi
grep -q 'not the pinned fedcba98' "$work/out" || fail "the commit mismatch wasn't explained"
pin27 someone/Plain-27B
if pull 27b --as p27 --revision main; then fail "flash pull 27b took --revision"; fi
grep -q 'sudo halos flash pull someone/Plain-27B --revision <rev>' "$work/out" || fail "the --revision refusal didn't name the way"
sed -i '/^HALOGEN_27B_/d' "$work/release.env"
if pull 27b --as p27; then fail "flash pull 27b ran without a pin"; fi
grep -q 'pins no Qwen3.8-27B' "$work/out" || fail "the missing pin wasn't explained"
rm -rf "$work/models/flash/p27"
reset_repo
if pull someone/My-Flash-HGN --as nf; then fail "a Flash-Next checkpoint pulled without the official tokenizer"; fi
grep -q "official model isn't downloaded yet" "$work/out" || fail "the missing official tokenizer wasn't explained"
mv "$work/tok.bak" "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json"
# The one memory chose (render-config serves it under auto) is never pulled over or removed.
printf '#!/bin/bash\necho HALOGEN_CHECKPOINT=/models/flash/s27/qwen38-27b-ht4.hgn\n' > "$work/render-show"; chmod +x "$work/render-show"
rm -f "$work/flash-checkpoint"; reset_repo; rm "$work/repo/model.hgn"; hdr qwen3.8-27b-ht4 > "$work/repo/qwen38-27b-ht4.hgn"
if HALOGEN_RENDER="$work/render-show" pull someone/Small-27B --as s27; then fail "the checkpoint memory chose was pulled over"; fi
grep -q 'Switch first' "$work/out" || fail "no explanation for the served 27B"
if HALOGEN_RENDER="$work/render-show" "$tool" remove s27 > "$work/out" 2>&1 || [ ! -d "$work/models/flash/s27" ]; then fail "the checkpoint memory chose was removed"; fi
echo official > "$work/flash-checkpoint"
rm -rf "$work/models/flash/q27" "$work/models/flash/r27" "$work/models/flash/odd" "$work/models/flash/nt27" "$work/models/flash/comp" "$work/models/flash/s27" "$work/models/flash/nf"; reset_repo
ok "Qwen3.8-27B checkpoints pull with their own vision tower, no table or draft head, by header or name"

# Qwen4-35B-A3B (Halogen 0.22.0's third engine), by its header: its lookup table and draft head
# beside it under the names the entrypoint looks for, its own tokenizer, its own vision tower
# (Halogen 0.22.2) and none of Flash-Next's companions. flash pull 35b-a3b is Peonist's, named qwen4-35b-a3b.
q4_repo() {
  rm -rf "$work/repo"; mkdir -p "$work/repo"
  hdr qwen4-35b-a3b-ht4 > "$work/repo/qwen4-35b-a3b-ht4.hgn"; put qwen4-35b-a3b-ht4-ngram.hgn table4
  put qwen4-35b-a3b-drafter-v2.hgn drafter4; put qwen4-35b-a3b-drafter-v1.hgn drafter4old; put qwen38-flash-next-vision.hgn eyes; put qwen4-35b-a3b-vision.hgn eyes4
  put tokenizer/tokenizer.json '{"qwen4": true}'; put tokenizer/chat_template.jinja '<|im_start|>tool'
  put tokenizer/generation_config.json '{"eos_token_id": [248046, 248044]}'
}
q4_repo; pin35 peonist-ai/halogen-qwen4-35b-a3b-ht4; : > "$work/podman.log"
pull 35b-a3b || fail "Peonist's 35B-A3B wasn't pulled"
{ grep -q 'from peonist-ai/halogen-qwen4-35b-a3b-ht4' "$work/out" && grep -qx 'name=qwen4-35b-a3b' "$work/out"; } || fail "35b-a3b didn't name Peonist's repository"
d4="$work/models/flash/qwen4-35b-a3b"
{ [ "$(cat "$d4/qwen4-35b-a3b-ht4-ngram.hgn")" = table4 ] && [ "$(cat "$d4/qwen4-35b-a3b-drafter-v2.hgn")" = drafter4 ] \
  && [ ! -e "$d4/qwen4-35b-a3b-drafter-v1.hgn" ] \
  && [ "$(cat "$d4/qwen4-35b-a3b-vision.hgn")" = eyes4 ] \
  && [ ! -e "$d4/qwen38-flash-next-vision.hgn" ] && [ ! -e "$d4/qwen38-flash-next-ngram.hgn" ] \
  && [ "$(cat "$d4/tokenizer/tokenizer.json")" = '{"qwen4": true}' ]; } || fail "the 35B-A3B didn't get its own companions and tokenizer: $(ls "$d4")"
{ [ "$(info qwen4-35b-a3b model)" = qwen4-35b-a3b ] && [ "$(info qwen4-35b-a3b verified)" = pass ] && [ "$(info qwen4-35b-a3b checkpoint)" = qwen4-35b-a3b-ht4.hgn ]; } \
  || fail "the 35B-A3B wasn't recorded"
if grep -q 'text only' "$work/out"; then fail "the pull said a 35B-A3B with its vision tower answers text only"; fi
if grep -q flash_serve "$work/podman.log"; then fail "Flash-Next's server binary was asked about the 35B-A3B"; fi
# Halogen's verify checks the checkpoint, served beside itself, not the table or the draft head.
if grep -q -e 'verify /models/flash/qwen4-35b-a3b/qwen4-35b-a3b-ht4-ngram' -e 'verify /models/flash/qwen4-35b-a3b/qwen4-35b-a3b-drafter' "$work/podman.log"; then fail "verify was run on the 35B-A3B's table or draft head"; fi
grep -q 'HALOGEN_CHECKPOINT=/models/flash/qwen4-35b-a3b/qwen4-35b-a3b-ht4.hgn .*verify /models/flash/qwen4-35b-a3b/qwen4-35b-a3b-ht4.hgn' "$work/podman.log" \
  || fail "verify didn't name the checkpoint it serves beside"
if "$tool" drafter qwen4-35b-a3b off > "$work/out" 2>&1; then fail "a draft head choice was taken for the 35B-A3B"; fi
if "$tool" check-prepare qwen4-35b-a3b > "$work/out" 2>&1; then fail "flash check took the 35B-A3B"; fi
grep -q 'Qwen4-35B-A3B' "$work/out" || fail "the check refusal wasn't explained"
# A third party's build that ships Peonist's lookup table gets a copy of qwen4-35b-a3b's, not a download.
q4_repo; rm "$work/repo/qwen4-35b-a3b-drafter-v1.hgn" "$work/repo/qwen4-35b-a3b-drafter-v2.hgn"; hdr qwen4-35b-a3b-ht4-tuned > "$work/repo/qwen4-35b-a3b-ht4.hgn"
pull someone/Q4-Tuned --as q4t || fail "a third party's 35B-A3B wasn't pulled"
{ grep -q 'copied rather than downloaded' "$work/out" && ! grep -q ngram "$work/hf.log" && [ "$(cat "$work/models/flash/q4t/qwen4-35b-a3b-ht4-ngram.hgn")" = table4 ]; } \
  || fail "the shared table was downloaded again: $(cat "$work/hf.log")"
[ "$(info q4t model)" = qwen4-35b-a3b ] || fail "a 35B-A3B by header wasn't recorded as one"
[ "$(cat "$work/models/flash/q4t/qwen4-35b-a3b-vision.hgn")" = eyes4 ] || fail "a third party's 35B-A3B didn't get its vision tower"
# A 35B-A3B pulled with -v1 (before Halogen 0.22.4) and pulled again from a repository with -v2
# gets -v2 and keeps -v1 for a rollback; both are listed as draft heads, so verify skips them.
q4_repo; rm "$work/repo/qwen4-35b-a3b-drafter-v2.hgn"; hdr qwen4-35b-a3b-ht4-up > "$work/repo/qwen4-35b-a3b-ht4.hgn"
pull someone/Q4-Up --as q4up || fail "a 35B-A3B with only the -v1 draft head wasn't pulled"
put qwen4-35b-a3b-drafter-v2.hgn drafter4
pull someone/Q4-Up --as q4up || fail "a 35B-A3B wasn't pulled again with the -v2 draft head"
dup="$work/models/flash/q4up"
{ [ "$(cat "$dup/qwen4-35b-a3b-drafter-v2.hgn" 2>/dev/null)" = drafter4 ] && [ "$(cat "$dup/qwen4-35b-a3b-drafter-v1.hgn" 2>/dev/null)" = drafter4old ] \
  && grep -qx 'drafter=qwen4-35b-a3b-drafter-v2.hgn' "$dup/halos.info" && grep -qx 'drafter=qwen4-35b-a3b-drafter-v1.hgn' "$dup/halos.info" \
  && [ "$(info q4up verified)" = pass ]; } || fail "a pull again didn't add -v2 and keep -v1: $(ls "$dup"; cat "$dup/halos.info")"
rm -rf "$dup"
# A repository that ships only Halogen 0.22.0's -v1 draft head gets it: the entrypoint drafts with
# -v1 when -v2 isn't there.
q4_repo; rm "$work/repo/qwen4-35b-a3b-drafter-v2.hgn"; hdr qwen4-35b-a3b-ht4-old > "$work/repo/qwen4-35b-a3b-ht4.hgn"
pull someone/Q4-Old --as q4v1 || fail "a 35B-A3B with the -v1 draft head wasn't pulled"
{ [ "$(cat "$work/models/flash/q4v1/qwen4-35b-a3b-drafter-v1.hgn" 2>/dev/null)" = drafter4old ] && [ ! -e "$work/models/flash/q4v1/qwen4-35b-a3b-drafter-v2.hgn" ]; } \
  || fail "a 35B-A3B shipping only the -v1 draft head didn't get it: $(ls "$work/models/flash/q4v1")"
rm -rf "$work/models/flash/q4v1"
# A checkpoint one folder down (Quat3rnion's Swift-Qwen4-35B-A3B-abliterated: halogen/ beside the
# BF16 weights, tokenizer-compat/ for its tokenizer): the folder's files land where Halogen looks,
# its only lookup table under the 35B's table name, and nothing else of the repository comes.
sub_repo() {
  rm -rf "$work/repo"; mkdir -p "$work/repo/halogen"
  hdr qwen4-35b-a3b-ht4-abliterated > "$work/repo/halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn"
  put halogen/qwen4-35b-a3b-iq4nl-ngram.hgn iq4table; put halogen/qwen4-35b-a3b-vision.hgn eyes4
  put tokenizer-compat/tokenizer.json '{"swift": true}'; put tokenizer-compat/generation_config.json '{"eos_token_id": [1, 2]}'
  put model-00001-of-00002.safetensors weights; put config.json '{}'
}
sub_repo
pull someone/Swift-Sub --file halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn --as swift || fail "a checkpoint in a subfolder wasn't pulled"
ds="$work/models/flash/swift"
{ [ "$(cat "$ds/qwen4-35b-a3b-ht4-ngram.hgn" 2>/dev/null)" = iq4table ] && [ "$(cat "$ds/qwen4-35b-a3b-vision.hgn" 2>/dev/null)" = eyes4 ] \
  && [ -f "$ds/swift-qwen4-35b-a3b-ht4-abliterated.hgn" ] && [ "$(cat "$ds/tokenizer/tokenizer.json" 2>/dev/null)" = '{"swift": true}' ] \
  && [ -f "$ds/tokenizer/generation_config.json" ]; } || fail "a subfolder pull didn't put its files where Halogen looks: $(find "$ds" | sort)"
{ [ ! -e "$ds/halogen" ] && [ ! -e "$ds/tokenizer-compat" ] && [ ! -e "$ds/model-00001-of-00002.safetensors" ] && [ ! -e "$ds/config.json" ]; } \
  || fail "a subfolder pull left the download folders or took other files: $(find "$ds" | sort)"
{ [ "$(info swift checkpoint)" = swift-qwen4-35b-a3b-ht4-abliterated.hgn ] && [ "$(info swift model)" = qwen4-35b-a3b ] && [ "$(info swift verified)" = pass ]; } \
  || fail "a subfolder pull wasn't recorded"
grep -q "hf $commit halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn halogen/qwen4-35b-a3b-vision.hgn tokenizer-compat/" "$work/hf.log" \
  || fail "a subfolder pull didn't download from the folder: $(cat "$work/hf.log")"
if grep -q -e 'verify /models/flash/swift/qwen4-35b-a3b-ht4-ngram' "$work/podman.log"; then fail "verify was run on the moved table"; fi
# Again: what is there goes back to its download path, so nothing is downloaded twice.
: > "$work/hf.log"
pull someone/Swift-Sub --file halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn --as swift || fail "a subfolder pull didn't run again"
{ [ "$(cat "$ds/qwen4-35b-a3b-ht4-ngram.hgn")" = iq4table ] && [ ! -e "$ds/halogen" ]; } || fail "a second subfolder pull left the folder wrong: $(find "$ds" | sort)"
if grep -q '^hf-copied' "$work/hf.log"; then fail "a second subfolder pull downloaded again: $(cat "$work/hf.log")"; fi
# A folder the download left at a file's final name, a closed subfolder, and a stray folder: the
# pull still completes, and none of them stays.
printf 'mkdir -p "$1/qwen4-35b-a3b-vision.hgn/x" "$1/stray/y"; chmod 0 "$1/halogen"\n' > "$work/plant"
pull someone/Swift-Sub --file halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn --as swift || fail "a folder at a final name or a closed subfolder broke the pull"
{ [ "$(cat "$ds/qwen4-35b-a3b-vision.hgn")" = eyes4 ] && [ ! -e "$ds/stray" ] && [ ! -e "$ds/halogen" ]; } || fail "a planted folder stayed: $(find "$ds" | sort)"
# Without --file, the pull names the checkpoint one folder down.
if pull someone/Swift-Sub --as swift3; then fail "a repository with only a subfolder checkpoint pulled without --file"; fi
grep -q "one folder down: halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn" "$work/out" || fail "the subfolder checkpoint wasn't named: $(cat "$work/out")"
# A link the download left at the folder's name: nothing is moved through it.
mkdir -p "$work/elsewhere"; printf 'secret' > "$work/elsewhere/qwen4-35b-a3b-vision.hgn"
printf 'rm -rf "$1/halogen.x"; mv "$1/halogen" "$1/halogen.x"; ln -s %q "$1/halogen"\n' "$work/elsewhere" > "$work/plant"
if pull someone/Swift-Sub --file halogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn --as swift; then fail "a link at the subfolder's name was followed"; fi
grep -q "isn't a plain folder" "$work/out" || fail "the link wasn't named"
[ "$(cat "$work/elsewhere/qwen4-35b-a3b-vision.hgn")" = secret ] || fail "a file was moved through the link"
# Deeper paths and the tokenizer folders aren't checkpoints.
if pull someone/Swift-Sub --file a/b/c.hgn --as swift2; then fail "a checkpoint two folders down was taken"; fi
if pull someone/Swift-Sub --file tokenizer-compat/x.hgn --as swift2; then fail "tokenizer-compat/ was taken as a checkpoint folder"; fi
if pull someone/Swift-Sub --file x.hgn/y.hgn --as swift2; then fail "a folder named like a checkpoint file was taken"; fi
rm -rf "$ds" "$work/elsewhere" "$work/models/flash/swift2"
ok "a checkpoint one folder down pulls with its table, tower and tokenizer moved where Halogen reads them, and refuses links"

# A 35B-A3B under a name that guesses Flash-Next gets its own tower once the header decides, never
# Flash-Next's; one with no tower of its own says it answers text only.
q4_repo; mv "$work/repo/qwen4-35b-a3b-ht4.hgn" "$work/repo/model.hgn"
pull someone/Q4-Named --as q4m || fail "a 35B-A3B named model.hgn wasn't pulled"
{ [ "$(cat "$work/models/flash/q4m/qwen4-35b-a3b-vision.hgn" 2>/dev/null)" = eyes4 ] && [ ! -e "$work/models/flash/q4m/qwen38-flash-next-vision.hgn" ]; } \
  || fail "a 35B-A3B found by its header didn't swap to its own tower: $(ls "$work/models/flash/q4m")"
# A checkpoint whose name holds "mtp" (Quat3rnion's ...-mtp1207.hgn: Qwen's newer built-in draft
# layer) is still a checkpoint; only a separate head file named *mtp.hgn (Flash-Next's) isn't one.
q4_repo; mv "$work/repo/qwen4-35b-a3b-ht4.hgn" "$work/repo/qwen4-35b-a3b-ht4-abl-mtp1207.hgn"
pull someone/Q4-Mtp --as q4mtp || fail "a 35B-A3B checkpoint with mtp in its name wasn't pulled: $(cat "$work/out")"
[ "$(info q4mtp checkpoint)" = qwen4-35b-a3b-ht4-abl-mtp1207.hgn ] || fail "the mtp-named checkpoint wasn't recorded"
q4_repo; mv "$work/repo/qwen4-35b-a3b-ht4.hgn" "$work/repo/qwen4-35b-a3b-mtp.hgn"
if pull someone/Q4-Head-Only --as q4ho; then fail "a file named *mtp.hgn was taken as a checkpoint"; fi
q4_repo; rm "$work/repo/qwen4-35b-a3b-vision.hgn"
pull someone/Q4-No-Eyes --as q4ne || fail "a 35B-A3B without a tower wasn't pulled"
{ grep -q 'has no vision tower' "$work/out" && [ ! -e "$work/models/flash/q4ne/qwen38-flash-next-vision.hgn" ]; } || fail "a 35B-A3B without its tower didn't say it answers text only"
# A third party's 35B-A3B with Peonist's tokenizer but no generation_config.json gets Peonist's:
# copied from qwen4-35b-a3b when it is there, else downloaded from the pinned repository and commit.
gen='{"eos_token_id": [248046, 248044]}'
q4_repo; rm "$work/repo/qwen4-35b-a3b-drafter-v1.hgn" "$work/repo/qwen4-35b-a3b-drafter-v2.hgn" "$work/repo/tokenizer/generation_config.json"; hdr qwen4-35b-a3b-ht4-abl > "$work/repo/qwen4-35b-a3b-ht4.hgn"
pull someone/Q4-Abl --as q4g || fail "a 35B-A3B without generation_config.json wasn't pulled"
{ [ "$(cat "$work/models/flash/q4g/tokenizer/generation_config.json")" = "$gen" ] && grep -q 'was copied in' "$work/out" \
  && ! grep -q generation_config "$work/hf.log" && [ "$(info q4g generation_config)" = peonist ]; } || fail "Peonist's generation_config.json wasn't copied in: $(cat "$work/out")"
mv "$work/models/flash/qwen4-35b-a3b" "$work/q4-aside"; mkdir -p "$work/peonist35/tokenizer"; printf '%s' "$gen" > "$work/peonist35/tokenizer/generation_config.json"
pull someone/Q4-Abl --as q4g || fail "a 35B-A3B without generation_config.json wasn't pulled again"
p35rev="$(sed -n 's/^HALOGEN_35B_REVISION=//p' "$work/release.env")"
{ [ "$(cat "$work/models/flash/q4g/tokenizer/generation_config.json")" = "$gen" ] && grep -q 'downloaded and added' "$work/out" \
  && grep -qx 'hf-repo peonist-ai/halogen-qwen4-35b-a3b-ht4' "$work/hf.log" && grep -qx "hf $p35rev tokenizer/generation_config.json" "$work/hf.log" \
  && [ ! -e "$work/models/flash/q4g/.gen35" ]; } || fail "Peonist's generation_config.json wasn't downloaded at the pin: $(cat "$work/hf.log")"
# That container gets only its own staging folder (the checkpoint's files are already checked), and no token.
grep 'tokenizer/generation_config.json' "$work/podman.log" | tail -n 1 > "$work/genrun"
{ grep -q -- "-v $work/models/flash/q4g/.gen35:/models/flash/q4g/.gen35 " "$work/genrun" && ! grep -q -- "-v $work/models/flash/q4g:" "$work/genrun" \
  && ! grep -q hf-token "$work/genrun"; } || fail "the generation_config.json download saw more than its own folder: $(cat "$work/genrun")"
printf '{"eos_token_id": 1}' > "$work/peonist35/tokenizer/generation_config.json"
if pull someone/Q4-Abl --as q4h; then fail "a generation_config.json that differs from the pin was taken"; fi
{ grep -q "doesn't match the hash this release pins, so it wasn't added" "$work/out" && [ ! -e "$work/models/flash/q4h/tokenizer/generation_config.json" ]; } || fail "the differing generation_config.json wasn't refused"
put tokenizer/tokenizer.json '{"qwen4": "own"}'
pull someone/Q4-Own-Tok --as q4o || fail "a 35B-A3B with its own tokenizer wasn't pulled"
{ [ ! -e "$work/models/flash/q4o/tokenizer/generation_config.json" ] && grep -q "tokenizer isn't Peonist's" "$work/out"; } || fail "Peonist's generation_config.json was added beside another tokenizer"
# A repository's own generation_config.json stays, and a staging folder a stopped pull left goes.
q4_repo; rm "$work/repo/qwen4-35b-a3b-drafter-v1.hgn" "$work/repo/qwen4-35b-a3b-drafter-v2.hgn"; put tokenizer/generation_config.json '{"own": 1}'
mkdir -p "$work/models/flash/q4s/.gen35"
pull someone/Q4-Own-Gen --as q4s || fail "a 35B-A3B with its own generation_config.json wasn't pulled"
{ [ "$(cat "$work/models/flash/q4s/tokenizer/generation_config.json")" = '{"own": 1}' ] && [ -z "$(info q4s generation_config)" ] \
  && [ ! -e "$work/models/flash/q4s/.gen35" ]; } || fail "the repository's own generation_config.json wasn't kept, or a leftover staging folder stayed"
rm -rf "$work/peonist35" "$work/models/flash/q4g" "$work/models/flash/q4h" "$work/models/flash/q4o" "$work/models/flash/q4s"; mv "$work/q4-aside" "$work/models/flash/qwen4-35b-a3b"
# No table, or no tokenizer of its own: it can't run, so it is refused.
q4_repo; rm "$work/repo/qwen4-35b-a3b-ht4-ngram.hgn"
if pull someone/Q4-No-Table --as q4nt; then fail "a 35B-A3B without its lookup table was pulled"; fi
grep -q 'needs its lookup table' "$work/out" || fail "the missing table wasn't explained"
q4_repo; rm -r "$work/repo/tokenizer"
if pull someone/Q4-No-Tok --as q4nk; then fail "a 35B-A3B was given Flash-Next's tokenizer"; fi
grep -q "not Qwen4-35B-A3B's" "$work/out" || fail "the missing 35B-A3B tokenizer wasn't explained"
# The family names are flash use's words, never checkpoint names.
if pull someone/X --as 35b-a3b; then fail "a checkpoint was named after a family"; fi
sed -i '/^HALOGEN_35B_/d' "$work/release.env"
if pull 35b-a3b --as p4; then fail "flash pull 35b-a3b ran without a pin"; fi
grep -q 'pins no Qwen4-35B-A3B' "$work/out" || fail "the missing pin wasn't explained"
rm -rf "$work/models/flash/qwen4-35b-a3b" "$work/models/flash/q4t" "$work/models/flash/q4nt" "$work/models/flash/q4nk" "$work/models/flash/p4" "$work/models/flash/q4m" "$work/models/flash/q4ne" "$work/models/flash/q4mtp"; reset_repo
ok "Qwen4-35B-A3B checkpoints pull with their own table, draft head, vision tower and tokenizer, Peonist's pinned; Peonist's generation_config.json fills in beside its tokenizer"

# Pulling again: never the one Halogen serves, and unchecked from the first byte until it passes.
echo mine > "$work/flash-checkpoint"
if pull someone/My-Flash-HGN --as mine; then fail "the served checkpoint was replaced"; fi
grep -q 'Switch first' "$work/out" || fail "no explanation"
# --chosen (fetch-models, a checkpoint chosen ahead of its download): the choice file doesn't
# refuse it (what render-config says Halogen serves still does).
echo fresh > "$work/flash-checkpoint"
if pull someone/My-Flash-HGN --as fresh; then fail "the chosen checkpoint was pulled without --chosen"; fi
pull someone/My-Flash-HGN --as fresh --chosen || fail "fetch-models' pull of a checkpoint chosen ahead of its download was refused"
[ "$(info fresh verified)" = pass ] || fail "the chosen checkpoint wasn't checked"
rm -rf "$work/models/flash/fresh"; echo mine > "$work/flash-checkpoint"
echo official > "$work/flash-checkpoint"
# The download container plants a record saying "checked": a pull that stops leaves none at all
# (halos.info goes before the first container and comes back only from the pull's own checks).
if FAKE_PLANT_INFO=1 FAKE_CORRUPT=model.hgn pull someone/My-Flash-HGN --as mine; then fail "a corrupt update was accepted"; fi
[ ! -e "$work/models/flash/mine/halos.info" ] || fail "a failed update left a record: $(cat "$work/models/flash/mine/halos.info")"
pull someone/My-Flash-HGN --as mine || fail "a clean update failed"
[ "$(info mine verified)" = pass ] || fail "a clean update was not marked verified"
if FAKE_CORRUPT=tokenizer/tokenizer.json pull someone/My-Flash-HGN --as mine; then fail "a changed tokenizer file was accepted"; fi
pull someone/My-Flash-HGN --as mine || fail "a clean pull after a failed one failed"
ok "pulling again never replaces the served checkpoint, and an update is unchecked until it passes"

# Links are never checked or served, and an empty folder never passes.
pull someone/My-Flash-HGN --as linked > /dev/null || fail "pull failed"
rm "$work/models/flash/linked/model.hgn"; ln -s /etc/hostname "$work/models/flash/linked/model.hgn"
if "$tool" verify linked > "$work/out" 2>&1; then fail "a link passed verify"; fi
mkdir -p "$work/models/flash/empty"; printf 'repo=a/b\nverified=pass\n' > "$work/models/flash/empty/halos.info"
if "$tool" verify empty > "$work/out" 2>&1; then fail "a folder with no checkpoint passed verify"; fi
[ "$(info empty verified)" = fail ] || fail "the empty folder was not marked failed"
for bad in -x _x; do if "$tool" pull someone/X --as "$bad" > "$work/out" 2>&1; then fail "the name $bad was accepted"; fi; done
ok "links and empty folders fail verify, and names start with a letter or digit"

# A new commit without a file an older pull had: the old file goes, so it can't be loaded.
reset_repo; put model.overlay.hgn sidecar
pull someone/Sidecar --as side || fail "pull failed"
[ -f "$work/models/flash/side/model.overlay.hgn" ] || fail "the overlay was not fetched"
grep -q 'model.overlay.hgn' "$work/hf.log" || fail "the overlay was not requested"
rm "$work/repo/model.overlay.hgn" "$work/repo/tokenizer/chat_template.jinja"
pull someone/Sidecar --as side || fail "the second pull failed"
if [ -e "$work/models/flash/side/model.overlay.hgn" ] || [ -e "$work/models/flash/side/tokenizer/chat_template.jinja" ]; then
  fail "files from the older commit were left beside the new checkpoint"
fi
ok "files an older pull left behind are removed"

# One pull or conversion of a name at a time: a second stops before it touches a container.
exec 8>> "$work/state/pull-flash-busy.lock"; flock -n 8
: > "$work/podman.log"
if pull someone/My-Flash-HGN --as busy; then fail "two pulls of one name ran at once"; fi
grep -q "Another pull, check or other command on busy is running" "$work/out" || fail "the lock wasn't named"
if grep -q "halogen-pull-flash-busy" "$work/podman.log"; then fail "the second pull touched the first one's container"; fi
exec 8>&-
ok "a second pull of the same name stops before it touches the first one's container"
# verify, check-prepare and check take the same lock (#119): a pull writing the checkpoint is a
# busy answer (75), not a verify of half-written files or a measurement of them.
exec 8>> "$work/state/pull-flash-mine.lock"; flock -n 8
for c in verify check-prepare check; do
  rc=0; "$tool" "$c" mine > "$work/out" 2>&1 || rc=$?
  if [ "$rc" != 75 ] || ! grep -q "Another pull, check or other command on mine is running" "$work/out"; then
    cat "$work/out" >&2; fail "$c ran beside a pull of the same checkpoint (rc $rc)"
  fi
done
exec 8>&-
ok "verify and check wait their turn behind a pull of the same checkpoint"
# A GGUF conversion and a flash check share the GPU: a check refuses while a conversion holds the
# GPU lock, and a conversion waits for a check to finish.
exec 8>> "$work/state/gpu-work.lock"; flock -n 8
for c in check-prepare check; do
  rc=0; "$tool" "$c" mine > "$work/out" 2>&1 || rc=$?
  if [ "$rc" != 75 ] || ! grep -q "A GGUF conversion is using the GPU" "$work/out"; then
    cat "$work/out" >&2; fail "$c ran beside a GGUF conversion (rc $rc)"
  fi
done
gguf_repo; : > "$work/convert.log"
( sleep 2; flock -u 8 ) &
pull someone/Flash-GGUF --as gwait || fail "a GGUF pull waiting for a flash check failed"
wait
grep -q "Waiting for a flash check to finish using the GPU" "$work/out" || fail "the conversion didn't wait for the GPU"
[ -s "$work/convert.log" ] || fail "the conversion didn't run after the wait"
exec 8>&-
ok "a flash check and a GGUF conversion never use the GPU at once"
# The busy message says how to stop the holder only when it is a live process group of this user's,
# never for 1 or one that is gone.
exec 8>> "$work/state/pull-flash-busy.lock"; flock -n 8
ps -o pgid= -p "$$" | tr -cd 0-9 > "$work/state/pull-flash-busy.lock"
pull someone/My-Flash-HGN --as busy || true
grep -q "(else: sudo kill -- -$(ps -o pgid= -p "$$" | tr -cd 0-9)" "$work/out" || fail "the busy message didn't say how to stop the pull"
for g in 999999999 1; do
  echo "$g" > "$work/state/pull-flash-busy.lock"
  pull someone/My-Flash-HGN --as busy || true
  if grep -q "sudo kill" "$work/out"; then fail "the busy message offered to kill $g"; fi
done
exec 8>&-
ok "the busy message says how to stop a live pull, and never offers kill -- -1"

# No podman call gets the lock's descriptor (conmon would keep the name locked after a hard kill),
# and the progress loop lets go of the lock with the command: right after it, the name is free.
rm -f "$work/fd9.log"
reset_repo; HALOGEN_PROGRESS_S=5 pull someone/My-Flash-HGN --as prog || { cat "$work/out" >&2; fail "a pull with progress failed"; }
[ ! -s "$work/fd9.log" ] || fail "podman got the pull lock's descriptor: $(cat "$work/fd9.log")"
flock -n "$work/state/pull-flash-prog.lock" true || fail "the lock outlived the pull (its progress loop held it)"
ok "the pull lock reaches no podman call and is free as soon as the pull ends"

# A stop (TERM to the whole unit) removes the download's container at once, though it ignores
# the signal.
: > "$work/podman.log"; rm -f "$work/hang.pid"; listing > "$work/listing"
FAKE_HANG=hf setsid "$tool" pull someone/My-Flash-HGN --as hang > "$work/out" 2>&1 &
p=$!
for _ in $(seq 100); do [ -s "$work/hang.pid" ] && break; sleep 0.1; done
[ -s "$work/hang.pid" ] || { cat "$work/out" >&2; fail "the fake download never started"; }
kill -TERM -- "-$p"
for _ in $(seq 50); do kill -0 "$p" 2> /dev/null || break; sleep 0.1; done
if kill -0 "$p" 2> /dev/null; then kill -9 -- "-$p"; fail "the pull kept waiting on a container that ignores TERM"; fi
wait "$p" || true
if kill -0 "$(cat "$work/hang.pid")" 2> /dev/null; then fail "the container outlived the stop"; fi
grep -q -x 'podman rm -f -i -t 0 halogen-pull-flash-hang' "$work/podman.log" || fail "the container wasn't removed: $(cat "$work/podman.log")"
rm -f "$work/hang.pid"; rm -rf "$work/models/flash/hang"
ok "a stop during a flash pull removes its container at once"
# The same while the repository is being listed (a container run inside $(...), where only the
# function's own trap can act at once).
: > "$work/podman.log"; rm -f "$work/hang.pid"; listing > "$work/listing"
FAKE_HANG=python3 setsid "$tool" pull someone/My-Flash-HGN --as hang > "$work/out" 2>&1 &
p=$!
for _ in $(seq 100); do [ -s "$work/hang.pid" ] && break; sleep 0.1; done
[ -s "$work/hang.pid" ] || { cat "$work/out" >&2; fail "the fake listing never started"; }
kill -TERM -- "-$p"
for _ in $(seq 50); do kill -0 "$p" 2> /dev/null || break; sleep 0.1; done
if kill -0 "$p" 2> /dev/null; then kill -9 -- "-$p"; fail "the pull kept waiting on a listing that ignores TERM"; fi
wait "$p" || true
if kill -0 "$(cat "$work/hang.pid")" 2> /dev/null; then fail "the listing outlived the stop"; fi
rm -f "$work/hang.pid"; rm -rf "$work/models/flash/hang"
ok "a stop while a flash pull lists its repository ends it at once"

# The pull's container could leave tokenizer/ as a link to a folder holding the right files: the
# hashes pass through it, but nothing is then removed through it.
mkdir -p "$work/victim3"; echo keep > "$work/victim3/keepme"
printf 'cp -r "$1/tokenizer/." "%s/victim3/"; rm -rf "$1/tokenizer"; ln -s "%s/victim3" "$1/tokenizer"\n' "$work" "$work" > "$work/plant"
if pull someone/My-Flash-HGN --as linked-tok; then fail "a pull went on with tokenizer/ a link"; fi
[ "$(cat "$work/victim3/keepme" 2>/dev/null)" = keep ] || fail "a pull removed files through a link at tokenizer/"
grep -qF "sudo rm $work/models/flash/linked-tok/tokenizer" "$work/out" || fail "the refusal didn't give the command that removes the link"
rm -rf "$work/models/flash/linked-tok" "$work/victim3"
ok "a link in place of a pulled checkpoint's tokenizer/ stops the pull, and nothing is removed through it"

# A lookup table identical to the official one is shared, not downloaded again.
reset_repo; cp "$work/repo/qwen38-flash-next-ngram.hgn" "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn"
pull someone/Same-Table --as same || fail "pull failed"
cmp -s "$work/models/flash/same/qwen38-flash-next-ngram.hgn" "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn" || fail "the table was not shared"
if grep -q ngram "$work/hf.log"; then fail "the shared table was downloaded"; fi
# The checkpoint gets a file of its own, also when an earlier pull had hard-linked it: the
# download container could otherwise write the official table through the link.
if [ "$work/models/flash/same/qwen38-flash-next-ngram.hgn" -ef "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn" ]; then fail "the table is a hard link to the official one"; fi
rm -f "$work/models/flash/same/qwen38-flash-next-ngram.hgn"; ln "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn" "$work/models/flash/same/qwen38-flash-next-ngram.hgn"
pull someone/Same-Table --as same || fail "pull failed"
if [ "$work/models/flash/same/qwen38-flash-next-ngram.hgn" -ef "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn" ]; then fail "an old hard link to the official table was kept"; fi
cmp -s "$work/models/flash/same/qwen38-flash-next-ngram.hgn" "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn" || fail "the table's copy differs"
# A link where the checkpoint's folder belongs is refused, and nothing is made through it.
mkdir -p "$work/aside"; ln -s "$work/aside" "$work/models/flash/vialink"
if pull someone/Same-Table --as vialink > "$work/out" 2>&1; then fail "a pull went through a link"; fi
[ -z "$(ls -A "$work/aside")" ] || fail "a pull wrote through a link"
rm "$work/models/flash/vialink"
printf 'other' > "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn"
pull someone/Same-Table --as differs || fail "pull failed"
grep -q ngram "$work/hf.log" || fail "a different table was not downloaded"
ok "a lookup table identical to the official one is shared rather than downloaded"

# A new commit with a different lookup table replaces the old one, never writing through a link.
reset_repo; cp "$work/repo/qwen38-flash-next-ngram.hgn" "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn"
pull someone/Moving-Table --as moving || fail "pull failed"
put qwen38-flash-next-ngram.hgn newtab
pull someone/Moving-Table --as moving || fail "a new table was not taken"
[ "$(cat "$work/models/flash/moving/qwen38-flash-next-ngram.hgn")" = newtab ] || fail "the old table stayed"
[ "$(cat "$work/models/flash/qwen3.8-flash-next/qwen38-flash-next-ngram.hgn")" = table ] || fail "the official table was changed"
ok "a new commit's lookup table replaces the old one, and the official table is never changed"


# flash check: Halogen's ppl against a reference dump of the official checkpoint, on wikitext-2.
cat > "$work/bin/curl" <<'S'
#!/bin/bash
echo "curl $*" >> "$FAKE/curl.log"
[ -z "${FAKE_CURL_FAIL:-}" ] || exit 22
case "$*" in
  *offset=0\&*) echo '{"num_rows_total":200,"rows":[{"row":{"text":""}},{"row":{"text":" = A = \n"}}]}' ;;
  *) echo '{"num_rows_total":200,"rows":[{"row":{"text":" b \n"}}]}' ;;
esac
S
chmod +x "$work/bin/curl"
corpus=$' = A = \n b \n'
HALOGEN_CORPUS_SHA="$(printf '%s' "$corpus" | sha256sum | cut -d' ' -f1)"
export HALOGEN_CORPUS_SHA HALOGEN_CORPUS_URL="https://x/rows?d=1"
sed -i 's/^verified=.*/verified=pass/' "$work/models/flash/mine/halos.info"
: > "$work/ppl.log"
"$tool" check mine > "$work/out" 2>&1 || fail "a check failed"
[ "$(cat "$work/models/flash/.check/wikitext-2-raw-test.txt")" = "$(printf '%s' "$corpus")" ] || fail "the text was not joined from its pages"
[ -f "$work/models/flash/.check/official-9.9.9.ref" ] || fail "no reference dump"
grep -q '^ppl /models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn --corpus /models/flash/.check/wikitext-2-raw-test.txt --ref-out /models/flash/.check/official-9.9.9.ref.new --json$' "$work/ppl.log" || fail "the official run was wrong: $(cat "$work/ppl.log")"
grep -q '^ppl /models/flash/mine/model.hgn --corpus .* --ref /models/flash/.check/official-9.9.9.ref --worst 5 --json$' "$work/ppl.log" || fail "the checkpoint run was wrong"
{ [ "$(info mine checked_ppl)" = 3.8109 ] && [ "$(info mine checked_official_ppl)" = 3.8522 ] && [ "$(info mine checked_kl_median)" = 0.045499 ] && [ "$(info mine checked_with)" = 9.9.9 ]; } || fail "the result was not recorded"
grep -qE 'perplexity +3\.81 +official 3\.85 ' "$work/out" || fail "no perplexity line"
grep -qE 'same next token +86\.5%' "$work/out" || fail "no agreement line"
grep -q 'median 0.045, mean 0.136, p99 1.44' "$work/out" || fail "no KL line"
grep 'podman run' "$work/podman.log" | grep ' ppl ' > "$work/runs"
grep ' --ref-out ' "$work/runs" | grep -q -- "-v $work/models:/models:ro --tmpfs /models/.prompt-cache:ro,size=4k,notmpcopyup -v $work/models/flash/.check:/models/flash/.check:rw -v $work/models/flash/qwen3.8-flash-next/tokenizer:/tokenizer:ro -e HALOGEN_TOKENIZER=/tokenizer --network=none --cap-drop=all" \
  || fail "the official run had more than the GPU, read-only models with the prompt cache hidden, its own folder and the official tokenizer: $(head -n 1 "$work/runs")"
grep ' --ref ' "$work/runs" | grep -q -- "-v $work/models/flash/.check:/models/flash/.check:ro -v $work/models/flash/qwen3.8-flash-next/tokenizer:/tokenizer:ro " \
  || fail "the checkpoint's run could write the reference, or read another tokenizer"
ok "flash check measures against the official checkpoint offline, with the official tokenizer, and records the result"

: > "$work/ppl.log"; : > "$work/curl.log"
"$tool" check mine > "$work/out" 2>&1 || fail "a second check failed"
if grep -q -- '--ref-out' "$work/ppl.log"; then fail "the official checkpoint was measured again"; fi
[ ! -s "$work/curl.log" ] || fail "the text was downloaded again"
rm "$work/models/flash/.check/wikitext-2-raw-test.txt"
if HALOGEN_CORPUS_SHA=0000 "$tool" check mine > "$work/out" 2>&1; then fail "a text with the wrong hash was used"; fi
grep -q "didn't match its known hash" "$work/out" || fail "no hash message"
[ ! -e "$work/models/flash/.check/wikitext-2-raw-test.txt" ] || fail "a bad text was kept"
if FAKE_CURL_FAIL=1 "$tool" check mine > "$work/out" 2>&1; then fail "a failed download passed"; fi
sed -i 's/^verified=.*/verified=fail/' "$work/models/flash/mine/halos.info"
if "$tool" check mine > "$work/out" 2>&1; then fail "checked an unverified checkpoint"; fi
sed -i 's/^verified=.*/verified=pass/' "$work/models/flash/mine/halos.info"
for bad in ../x official .hidden; do
  if "$tool" check "$bad" > "$work/out" 2>&1; then fail "took the name $bad"; fi
done
rm -f "$work/models/flash/.check/official-9.9.9.ref" "$work/models/flash/.check/official-9.9.9.json"
if FAKE_PPL_FAIL=/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn "$tool" check mine > "$work/out" 2>&1; then fail "a failed reference run passed"; fi
[ ! -e "$work/models/flash/.check/official-9.9.9.ref" ] || fail "a failed reference run left a dump"
ok "flash check reuses the reference and text, refuses a wrong text, an unverified checkpoint and bad names, and keeps no half results"



# halOS's list (flash-catalog): a listed name pulls its repository at the listed commit and file,
# into a folder of that name, and nothing else; a gated one needs a token first.
cat > "$work/catalog" <<C
# name family by repo revision file licence access GiB about
official	flash-next	Peonist	-	-	qwen38-flash-next-v2.hgn	apache-2.0	open	62.1	the default
Listed-One	flash-next	someone	someone/Listed-HGN	$commit	model.hgn	apache-2.0	open	1.0	a test
Listed-Gated	flash-next	someone	someone/Gated-HGN	$commit	model.hgn	apache-2.0	gated	1.0	a test
Listed-Moved	flash-next	someone	someone/Moved-HGN	1111111111111111111111111111111111111111	model.hgn	apache-2.0	open	1.0	a test
C
export HALOGEN_FLASH_CATALOG="$work/catalog"
reset_repo
# flash-catalog.sums: the hashes of the files a listed pull takes, from the listing as it is now
# (as scripts/flash-catalog-sums.sh writes them).
sums_for() {
  printf '%s\t@commit\t%s\t-\n' "$1" "$commit"
  listing | awk -F '\t' -v n="$1" '$1 == "file" && ($2 == "model.hgn" || $2 ~ /^[^\/]*(ngram|vision|drafter)[^\/]*\.hgn$/ || $2 ~ /^tokenizer\//) {
    if ($4 != "-") print n "\t" $2 "\t" $4 "\t-"; else print n "\t" $2 "\t-\t" $5 }'
}
{ echo "# a comment"; sums_for Listed-One; sums_for Listed-Gated; sums_for Listed-Moved; } > "$work/catalog.sums"
pull Listed-One || fail "a listed pull failed"
grep -q "against the hashes in halOS's list" "$work/out" || fail "a listed pull didn't check against the list's hashes: $(cat "$work/out")"
# A file the list has no hash for is never taken, even one the pull would otherwise want.
rm -rf "$work/models/flash/Listed-One"; put qwen38-flash-next-drafter-x.hgn other-drafter; put tokenizer/extra.json '{}'
pull Listed-One || fail "a listed pull failed beside files the list doesn't name: $(cat "$work/out")"
if grep -qE 'drafter-x|extra.json' "$work/hf.log" || [ -e "$work/models/flash/Listed-One/qwen38-flash-next-drafter-x.hgn" ] \
  || [ -e "$work/models/flash/Listed-One/tokenizer/extra.json" ] || grep -q 'drafter-x' "$work/models/flash/Listed-One/halos.info"; then
  fail "a listed pull took a file the list has no hash for"
fi
reset_repo
{ [ "$(info Listed-One repo)" = someone/Listed-HGN ] && [ "$(info Listed-One commit)" = "$commit" ] && [ "$(info Listed-One checkpoint)" = model.hgn ]; } || fail "a listed pull didn't take the listed repository, commit and file"
grep -q "^hf $commit model.hgn" "$work/hf.log" || fail "a listed pull didn't fetch at the listed commit: $(cat "$work/hf.log")"
for extra in "--revision main" "--as other" "--file model.hgn"; do
  # shellcheck disable=SC2086 # two words each
  if pull Listed-One $extra; then fail "a listed pull took $extra"; fi
  grep -q 'is pulled as halOS lists it' "$work/out" || fail "a listed pull with $extra wasn't explained"
done
if pull Listed-Gated || [ -s "$work/hf.log" ]; then fail "a gated listed pull went ahead without a token"; fi
grep -q 'sudo halos hf-token' "$work/out" || fail "a gated pull didn't say how to give a token"
if pull Listed-Moved || [ -d "$work/models/flash/Listed-Moved" ]; then fail "a pull took another commit than the listed one"; fi
grep -q "not 1111111111111111111111111111111111111111, which halOS's list names" "$work/out" || fail "the commit mismatch wasn't said"
if pull official; then fail "pull official went ahead"; fi
grep -q 'Nothing to pull' "$work/out" || fail "pull official wasn't explained"
if pull No-Such-One; then fail "an unknown name was pulled"; fi
grep -q 'halOS knows no checkpoint called No-Such-One' "$work/out" || fail "an unknown name wasn't explained"
rm -rf "$work/models/flash/Listed-One"
# No hashes for the name: nothing is pulled.
grep -v '^Listed-One' "$work/catalog.sums" > "$work/s" && cp "$work/catalog.sums" "$work/sums.keep" && mv "$work/s" "$work/catalog.sums"
if pull Listed-One || [ -s "$work/hf.log" ]; then fail "a listed pull without hashes went ahead"; fi
grep -q "has no file hashes for Listed-One" "$work/out" || fail "missing hashes weren't said: $(cat "$work/out")"
cp "$work/sums.keep" "$work/catalog.sums"
# Hugging Face lists another hash than halOS's list: stopped before any download.
put model.hgn changed-checkpoint
if pull Listed-One || [ -s "$work/hf.log" ]; then fail "a listed pull went ahead with a hash that differs from the list"; fi
grep -q "model.hgn in someone/Listed-HGN at $commit doesn't match the hash in halOS's list" "$work/out" || fail "the differing hash wasn't said: $(cat "$work/out")"
# A small file whose git blob id Hugging Face lists differently: stopped before any download too.
reset_repo; put tokenizer/chat_template.jinja '{{ z }}'
if pull Listed-One || [ -s "$work/hf.log" ]; then fail "a listed pull went ahead with a small file's blob id that differs from the list"; fi
grep -q "chat_template.jinja in someone/Listed-HGN at $commit doesn't match the hash in halOS's list" "$work/out" || fail "the small file's differing blob id wasn't said: $(cat "$work/out")"
# Hugging Face lists the reviewed hash but sends other bytes: the check after the download stops it.
reset_repo; listing > "$work/listing.old"; put model.hgn changed-checkpoint
cp "$work/listing.old" "$work/listing"; : > "$work/hf.log"; : > "$work/verify.log"
if "$tool" pull Listed-One > "$work/out" 2>&1; then fail "a listed pull kept a file that differs from the list's hash"; fi
grep -q "model.hgn does not match the hash in halOS's list" "$work/out" || fail "the downloaded file's mismatch wasn't said: $(cat "$work/out")"
# A small file is checked by its git blob id from the list.
reset_repo; listing > "$work/listing.old"; put tokenizer/chat_template.jinja '{{ y }}'
cp "$work/listing.old" "$work/listing"; : > "$work/hf.log"; : > "$work/verify.log"
if "$tool" pull Listed-One > "$work/out" 2>&1; then fail "a listed pull kept a small file that differs from the list's blob id"; fi
grep -q "chat_template.jinja does not match the hash in halOS's list" "$work/out" || fail "the small file's mismatch wasn't said: $(cat "$work/out")"
# A listed checkpoint one folder down: the list's paths are the repository's, the folder Halogen's.
sub_repo
printf 'Listed-Sub\t35b-a3b\tsomeone\tsomeone/Swift-Sub\t%s\thalogen/swift-qwen4-35b-a3b-ht4-abliterated.hgn\tapache-2.0\topen\t1.0\ta test\n' "$commit" >> "$work/catalog"
{ printf 'Listed-Sub\t@commit\t%s\t-\n' "$commit"
  listing | awk -F '\t' '$1 == "file" && ($2 ~ /^halogen\/[^\/]+\.hgn$/ || $2 ~ /^tokenizer-compat\//) {
    if ($4 != "-") print "Listed-Sub\t" $2 "\t" $4 "\t-"; else print "Listed-Sub\t" $2 "\t-\t" $5 }'; } >> "$work/catalog.sums"
pull Listed-Sub || fail "a listed checkpoint in a subfolder wasn't pulled"
{ [ "$(cat "$work/models/flash/Listed-Sub/qwen4-35b-a3b-ht4-ngram.hgn" 2>/dev/null)" = iq4table ] && [ "$(info Listed-Sub checkpoint)" = swift-qwen4-35b-a3b-ht4-abliterated.hgn ] \
  && [ "$(info Listed-Sub verified)" = pass ] && [ ! -e "$work/models/flash/Listed-Sub/halogen" ]; } || fail "a listed subfolder pull went wrong: $(find "$work/models/flash/Listed-Sub" | sort)"
grep -q "against the hashes in halOS's list" "$work/out" || fail "a listed subfolder pull didn't check the list's hashes"
FAKE_CORRUPT=halogen/qwen4-35b-a3b-vision.hgn pull Listed-Sub && fail "a changed file one folder down passed the list's hash"
rm -rf "$work/models/flash/Listed-Sub"
ok "a listed checkpoint one folder down pulls by the list's repository paths and hashes"
reset_repo; rm -rf "$work/models/flash/Listed-One"; unset HALOGEN_FLASH_CATALOG
ok "flash pull <listed name> takes the listed repository, commit and file, checks every file against the list's hashes, refuses changes to them, a gated one without a token, and another commit"

# The Hugging Face token goes only to a repository that needs it: none for an open one, the
# download for a gated one (Hugging Face's anonymous listing says so, or halOS's list), and a
# second listing with it when a private one answers as missing without it.
echo secret > "$work/hf-token"
rm -rf "$work/models/flash/open1"; : > "$work/token.log"
HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/My-Flash-HGN --as open1 || fail "an open pull with a token set failed"
[ ! -s "$work/token.log" ] || fail "an open repository's pull held the token: $(cat "$work/token.log")"
: > "$work/token.log"
FAKE_ACCESS_someone_My_Flash_HGN=gated HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/My-Flash-HGN --as gated1 || fail "a gated pull with a token failed"
grep -qx 'download someone/My-Flash-HGN' "$work/token.log" || fail "a gated pull didn't hold the token for its download: $(cat "$work/token.log")"
if FAKE_ACCESS_someone_My_Flash_HGN=gated pull someone/My-Flash-HGN --as gated2; then fail "a gated pull went ahead without a token"; fi
grep -q 'is gated: its files need a Hugging Face token' "$work/out" || fail "a gated pull without a token wasn't explained"
[ ! -e "$work/models/flash/gated2" ] || fail "a gated pull without a token made its folder"
: > "$work/token.log"
FAKE_PRIVATE=1 FAKE_ACCESS_someone_My_Flash_HGN=private HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/My-Flash-HGN --as priv1 || fail "a private pull with a token failed"
grep -qx 'download someone/My-Flash-HGN' "$work/token.log" || fail "a private pull didn't hold the token: $(cat "$work/token.log")"
# A first listing that fails for another reason (a rate limit), then lists as open with the token:
# the download still goes without it.
: > "$work/token.log"
FAKE_PRIVATE=1 HALOGEN_HF_TOKEN_FILE="$work/hf-token" pull someone/My-Flash-HGN --as open2 || fail "an open pull after a failed first listing failed"
if grep -q '^download' "$work/token.log"; then fail "an open repository kept the token after a retried listing: $(cat "$work/token.log")"; fi
rm -rf "$work/models/flash/open2"
if FAKE_PRIVATE=1 pull someone/My-Flash-HGN --as priv2; then fail "a private pull went ahead without a token"; fi
grep -q 'A private repository needs a token' "$work/out" || fail "a private pull without a token wasn't explained"
rm -rf "$work/models/flash/open1" "$work/models/flash/gated1" "$work/models/flash/priv1"
ok "the Hugging Face token goes only to gated or private repositories"
