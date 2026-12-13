#!/bin/bash
# halos preview pull's helper against a fake podman: only listed files, each checked against
# halOS's list, Flint's check mark from the image's own record, and removal under the same rules.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/models" "$work/state" "$work/src/ink" "$work/src/fl"
export FAKE="$work"

# The "repositories": what hf would download.
printf 'inkling weights\n' > "$work/src/ink/inkling2-mini.hgn"
printf 'mtp\n' > "$work/src/ink/inkling2-mini-mtp.hgn"
mkdir -p "$work/src/ink/tokenizer"; printf '{}\n' > "$work/src/ink/tokenizer/tokenizer.json"
printf 'shard0\n' > "$work/src/fl/model-00000.safetensors"
printf '{"a":1}\n' > "$work/src/fl/config.json"
sha() { sha256sum "$1" | cut -d' ' -f1; }
blob() { { printf 'blob %d\0' "$(stat -c %s "$1")"; cat "$1"; } | sha1sum | cut -d' ' -f1; }
size() { stat -c %s "$1"; }
r1=1111111111111111111111111111111111111111; r2=2222222222222222222222222222222222222222
printf 'ink\tinkling\tPeonist\tpeonist-ai/ink\t%s\tapache-2.0\topen\t1\tx\ngated-ink\tinkling\tsomeone\tsomeone/ink\t%s\tapache-2.0\tgated\t1\tx\nflint-int4\tflint\tRecursiveSI\tRecursiveSI/flint-int4\t%s\tapache-2.0\topen\t1\tx\n' "$r1" "$r1" "$r2" > "$work/catalog"
{
  for n in ink gated-ink; do
    printf '%s\t@commit\t%s\t-\t-\n' "$n" "$r1"
    printf '%s\tinkling2-mini.hgn\t%s\t-\t%s\n' "$n" "$(sha "$work/src/ink/inkling2-mini.hgn")" "$(size "$work/src/ink/inkling2-mini.hgn")"
    printf '%s\tinkling2-mini-mtp.hgn\t%s\t-\t%s\n' "$n" "$(sha "$work/src/ink/inkling2-mini-mtp.hgn")" "$(size "$work/src/ink/inkling2-mini-mtp.hgn")"
    printf '%s\ttokenizer/tokenizer.json\t-\t%s\t%s\n' "$n" "$(blob "$work/src/ink/tokenizer/tokenizer.json")" "$(size "$work/src/ink/tokenizer/tokenizer.json")"
  done
  printf 'flint-int4\t@commit\t%s\t-\t-\n' "$r2"
  printf 'flint-int4\tmodel-00000.safetensors\t%s\t-\t%s\n' "$(sha "$work/src/fl/model-00000.safetensors")" "$(size "$work/src/fl/model-00000.safetensors")"
  printf 'flint-int4\tconfig.json\t-\t%s\t%s\n' "$(blob "$work/src/fl/config.json")" "$(size "$work/src/fl/config.json")"
} > "$work/catalog.sums"
# Flint's own record of its weights, as its image carries it.
printf '# flint\nrepo RecursiveSI/flint-int4\nrevision %s\n%s %s model-00000.safetensors\n%s 0 config.json\n' \
  "$r2" "$(sha "$work/src/fl/model-00000.safetensors")" "$(size "$work/src/fl/model-00000.safetensors")" "$(sha "$work/src/fl/config.json")" > "$work/pins"

cat > "$work/bin/podman" <<'S'
#!/bin/bash
echo "podman $*" >> "$FAKE/podman.log"
[ ! -e /proc/self/fd/9 ] || echo "podman $*" >> "$FAKE/fd9.log"
case "$1" in image) [ ! -e "$FAKE/no-image" ]; exit ;; pull|rm) exit 0 ;; run) ;; *) exit 0 ;; esac
shift; entry=""; out=""
while [ $# -gt 0 ]; do
  case "$1" in
    --entrypoint) entry="$2"; shift 2 ;;
    -v) case "$2" in *:/out:*) out="${2%%:/out:*}" ;; esac; shift 2 ;;
    -e|--tmpfs|--security-opt|--cap-drop|--name) shift 2 ;;
    -*) shift ;;
    *) shift; break ;;
  esac
done
case "$entry" in
  hf) src="$FAKE/src/$( [ "$2" = RecursiveSI/flint-int4 ] && echo fl || echo ink)"
      echo "Hint: noise"
      shift 2
      for f in "$@"; do
        [ "$f" = --revision ] && break
        mkdir -p "$(dirname "$out/$f")"; cp "$src/$f" "$out/$f"
      done
      [ -z "${FAKE_EXTRA:-}" ] || echo evil > "$out/$FAKE_EXTRA"
      [ -z "${FAKE_SPOIL:-}" ] || echo spoiled > "$out/$FAKE_SPOIL"
      # A hostile download: tokenizer/ swapped for a link to a folder of matching copies.
      if [ -n "${FAKE_TOKLINK:-}" ]; then mkdir -p "$FAKE/tokcopy"; cp -r "$out/tokenizer/." "$FAKE/tokcopy/"; rm -rf "$out/tokenizer"; ln -s "$FAKE/tokcopy" "$out/tokenizer"; fi ;;
  cat) cat "$FAKE/pins" ;;
  sha256sum) echo "$(sha256sum "$FAKE/pins" | cut -d' ' -f1)  /opt/x" ;;
esac
S
chmod +x "$work/bin/podman"
printf 'HALOGEN_IMAGE=img@sha256:1\nHALOGEN_INKLING_IMAGE=ink@sha256:2\nHALOGEN_FLINT_IMAGE=flint@sha256:3\n' > "$work/release.env"
# shellcheck disable=SC2016 # expands when the fake runs
printf '#!/bin/sh\necho "${FAKE_SERVED:-off}"\n' > "$work/bin/render-config"; chmod +x "$work/bin/render-config"
export HALOGEN_STATE_DIR="$work/state" PATH="$work/bin:$PATH" HALOGEN_RELEASE_FILE="$work/release.env" HALOGEN_MODELS_DIR="$work/models" \
  HALOGEN_HF_TOKEN_FILE="$work/none" HALOGEN_PROGRESS_S=0 HALOGEN_PREVIEW_CATALOG="$work/catalog" HALOGEN_RENDER="$work/bin/render-config"
pull="$repo/files/usr/libexec/halogen/preview-pull"
fail() { echo "$1" >&2; [ -z "${2:-}" ] || echo "$2" >&2; exit 1; }

# Inkling: the listed files, the right commit, only its folder writable, halos.info last.
out="$("$pull" ink 2>&1)" || fail "the pull failed" "$out"
grep -qx 'name=ink' <<< "$out" || fail "no name= line" "$out"
if grep -q 'Hint:' <<< "$out"; then fail "hf noise reached the user"; fi
for f in inkling2-mini.hgn inkling2-mini-mtp.hgn tokenizer/tokenizer.json halos.info; do
  [ -f "$work/models/preview/ink/$f" ] || fail "$f is missing"
done
if ! { grep -qx 'verified=pass' "$work/models/preview/ink/halos.info" && grep -qx "commit=$r1" "$work/models/preview/ink/halos.info"; }; then fail "halos.info is wrong"; fi
dl="$(grep 'entrypoint hf' "$work/podman.log")"
if ! { grep -q -- "--revision $r1" <<< "$dl" && grep -q -- "-v $work/models/preview/ink:/out:noexec,nosuid,nodev" <<< "$dl" \
  && grep -q -- '--read-only' <<< "$dl" && grep -q -- '--cap-drop=all' <<< "$dl"; }; then fail "the download container isn't confined" "$dl"; fi
[ ! -s "$work/fd9.log" ] || fail "the lock reached podman"

# A file the list doesn't name is swept; a spoiled file fails and is deleted; no halos.info then.
FAKE_EXTRA=evil.py "$pull" ink > /dev/null 2>&1 || fail "an extra file failed the pull"
[ ! -e "$work/models/preview/ink/evil.py" ] || fail "an unlisted file stayed"
if FAKE_SPOIL=inkling2-mini-mtp.hgn "$pull" ink > "$work/out" 2>&1; then fail "a spoiled file passed"; fi
grep -q 'wrong size\|does not match' "$work/out" || fail "the refusal didn't say why" "$(cat "$work/out")"
[ ! -e "$work/models/preview/ink/halos.info" ] || fail "halos.info stayed after a failed check"
[ ! -e "$work/models/preview/ink/inkling2-mini-mtp.hgn" ] || fail "the spoiled file stayed"

# A link at a wanted name is removed before the container gets the folder.
"$pull" ink > /dev/null 2>&1 || fail "a second pull failed"
rm -f "$work/models/preview/ink/inkling2-mini.hgn"; ln -s /etc/hostname "$work/models/preview/ink/inkling2-mini.hgn"
"$pull" ink > /dev/null 2>&1 || fail "a pull over a link failed"
[ ! -L "$work/models/preview/ink/inkling2-mini.hgn" ] || fail "the link stayed"

# A tokenizer link the download left fails the pull (and goes), even with matching copies behind it.
if FAKE_TOKLINK=1 "$pull" ink > "$work/out" 2>&1; then fail "a tokenizer link passed the check"; fi
if [ -L "$work/models/preview/ink/tokenizer" ] || [ -e "$work/models/preview/ink/halos.info" ]; then fail "the tokenizer link stayed"; fi
[ -f "$work/tokcopy/tokenizer.json" ] || fail "a file behind the link was deleted"
"$pull" ink > /dev/null 2>&1 || fail "the pull after a link failed"

# The preview Halogen serves isn't pulled again (its check would go while it serves).
if FAKE_SERVED='ink inkling ready' "$pull" ink > "$work/out" 2>&1; then fail "the served preview was pulled again"; fi
grep -q 'sudo halos preview off' "$work/out" || fail "the refusal didn't say what to do"
FAKE_SERVED='ink inkling missing' "$pull" ink > /dev/null 2>&1 || fail "a missing served preview couldn't be pulled"

# Names: only listed ones, never a path; a gated repository needs a token.
if "$pull" ../x > /dev/null 2>&1; then fail "a path passed as a name"; fi
if "$pull" other > /dev/null 2>&1; then fail "an unlisted name was pulled"; fi
if "$pull" gated-ink > "$work/out" 2>&1; then fail "a gated repository was pulled without a token"; fi
grep -q 'sudo halos hf-token' "$work/out" || fail "the gated refusal didn't say what to do"

# A held lock is 75, never a wait.
exec 8>> "$work/state/pull-preview-ink.lock"; flock -n 8
set +e; "$pull" ink > /dev/null 2>&1; rc=$?; set -e
exec 8>&-
[ "$rc" = 75 ] || fail "a held lock gave $rc, not 75"

# Flint: its record agrees with the list, and the mark is the record's sha256.
out="$("$pull" flint-int4 2>&1)" || fail "the Flint pull failed" "$out"
[ "$(cat "$work/models/preview/flint-int4/.halogen-flint-verified")" = "$(sha "$work/pins")" ] || fail "Flint's mark is wrong"
sed -i 's/^revision .*/revision 3333333333333333333333333333333333333333/' "$work/pins"
if "$pull" flint-int4 > "$work/out" 2>&1; then fail "a record at another commit passed"; fi
[ ! -e "$work/models/preview/flint-int4/halos.info" ] || fail "halos.info stayed after a record mismatch"

# Remove: refused for the served preview, through a link, else gone.
if FAKE_SERVED='ink inkling ready' "$pull" remove ink > /dev/null 2>&1; then fail "the served preview was removed"; fi
"$pull" remove ink > /dev/null 2>&1 || fail "remove failed"
[ ! -e "$work/models/preview/ink" ] || fail "remove left the folder"
mkdir -p "$work/elsewhere"; ln -s "$work/elsewhere" "$work/models/preview/ink"
if "$pull" remove ink > /dev/null 2>&1; then fail "remove went through a link"; fi
[ -d "$work/elsewhere" ] || fail "remove deleted a link's target"
echo "ok: preview pull takes only listed, checked files and removes only its own folder"
