#!/bin/bash
# sudo halos settings: the settings screen (settings-tui) and how halos applies its answer
# The screen edits a private copy and keeps the file's own lines; halos writes it
# back as halogen, switches the checkpoint and draft heads through flash-checkpoint, and restarts
# Halogen once, only when asked. Fake runuser, systemctl, systemd-run and the editor.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
# script(1) runs its command through $SHELL, else the user's login shell, which a service
# account such as a CI runner's may not have (nologin: "This account is currently not available").
export SHELL=/bin/bash
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
tui="$repo/files/usr/libexec/halogen/settings-tui"
tmpl="$repo/variants/npu/usr/share/halogen/halogen.env.default"
allowed="$repo/variants/npu/usr/share/halogen/options.allowed"
catalog="$repo/files/usr/share/halogen/npu-models.list"
kinds="$repo/files/usr/share/halogen/option-kinds"
ok() { echo "ok: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# --- the screen's logic, through --batch
d="$work/t"; mkdir -p "$d"
batch() { # <env file> <state> <commands>, then: rc in $rc
  cp "$1" "$d/env"; printf '%s' "$2" > "$d/state"; rc=0
  printf '%s\n' "$3" | python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" --batch \
    > "$d/out" 2>&1 || rc=$?
}
cp "$tmpl" "$work/env"
printf 'HALOGEN_CTX=1000\nHALOGEN_CTX="2000"\nSOMETHING_ELSE=kept\n' >> "$work/env"
state=$'running yes\nflash-chosen official\nflash mine pass mine-drafter.hgn\nflash half no\nnpu-downloaded qwen3.5-2b\nown LFM/My-LFM\n'
batch "$work/env" "$state" 'set HALOGEN_CTX 131072
set HALOGEN_TEMPERATURE 0.7
npu on d3-lite
npu off qwen3.5-2b
npu on /models/LFM/My-LFM
flash mine
drafter mine mine-drafter.hgn
default HALOGEN_KV_POOL_POSITIONS'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "batch edit exit $rc"; }
diff <(diff "$work/env" "$d/env.new" | grep '^[<>]') - <<'EOF' || fail "the edit changed more or less than asked"
< #HALOGEN_TEMPERATURE=
> HALOGEN_TEMPERATURE=0.7
< HALOGEN_KV_POOL_POSITIONS=262144
> #HALOGEN_KV_POOL_POSITIONS=262144
< HALOGEN_NPU_MODELS=decider-0.8b,qwen3-embedding-0.6b,qwen3-reranker-0.6b,qwen3guard-gen-0.6b,qwen3.5-2b
> HALOGEN_NPU_MODELS=decider-0.8b,qwen3-embedding-0.6b,qwen3-reranker-0.6b,qwen3guard-gen-0.6b,d3-lite,/models/LFM/My-LFM
< HALOGEN_CTX=1000
< HALOGEN_CTX="2000"
> #HALOGEN_CTX=1000
> HALOGEN_CTX=131072
EOF
diff "$d/choices" - <<'EOF' || fail "wrong choices"
flash mine
drafter mine mine-drafter.hgn
restart yes
EOF
ok "the screen changes only the lines asked for, keeps the rest of the file, and comments out a setting's older lines (keeping their values)"

# reset goes back to halOS's own value; an option the file never mentioned is added at the end.
printf 'HALOGEN_KV_POOL_POSITIONS=1\n' > "$work/env2"
batch "$work/env2" "" 'reset HALOGEN_KV_POOL_POSITIONS
set HALOGEN_KV8 1
restart no'
[ "$rc" = 0 ] || fail "reset: exit $rc"
diff "$d/env.new" - <<'EOF' || fail "reset or append went wrong"
HALOGEN_KV_POOL_POSITIONS=262144

# Set with sudo halos settings
HALOGEN_KV8=1
EOF
grep -qx 'restart no' "$d/choices" || fail "restart no wasn't kept"
# A file an older release wrote keeps its heading: a new value goes under it, with no second one.
printf 'HALOGEN_KV8=1\n\n# Set with sudo halogenctl settings\nHALOGEN_MTP=1\n' > "$work/env3"
batch "$work/env3" "" 'set HALOGEN_KV_SLOTS 4
restart no'
[ "$rc" = 0 ] || fail "old heading: exit $rc"
if [ "$(grep -c '^# Set with sudo' "$d/env.new")" != 1 ] || [ "$(tail -n 1 "$d/env.new")" != HALOGEN_KV_SLOTS=4 ]; then
  cat "$d/env.new" >&2; fail "a value next to an older release's heading went wrong"
fi
# A name the file has that halOS's list doesn't know stays, in its place.
printf 'HALOGEN_NPU_MODELS=future-model,qwen3.5-2b\n' > "$work/env3"
batch "$work/env3" "" 'npu on decider-0.8b'
grep -qx 'HALOGEN_NPU_MODELS=future-model,qwen3.5-2b,decider-0.8b' "$d/env.new" || { cat "$d/env.new" >&2; fail "an unknown NPU name was lost"; }
batch "$work/env3" "" 'npu off future-model
npu off qwen3.5-2b'
grep -qx '#HALOGEN_NPU_MODELS=future-model,qwen3.5-2b' "$d/env.new" || { cat "$d/env.new" >&2; fail "an empty NPU list wasn't commented out, keeping the old value"; }
ok "reset takes halOS's value, new options go at the end, and the NPU list keeps names it doesn't know"
# The agent guard's spotter isn't in the checklist (HALOGEN_AGENT_GUARD adds it), but a file that
# names it keeps it.
grep -q '^halogen-spotter-0.6b' "$catalog" && fail "the spotter is in the NPU model list"
printf 'HALOGEN_NPU_MODELS=halogen-spotter-0.6b,qwen3.5-2b\n' > "$work/env4"
batch "$work/env4" "" 'npu on decider-0.8b'
grep -qx 'HALOGEN_NPU_MODELS=halogen-spotter-0.6b,qwen3.5-2b,decider-0.8b' "$d/env.new" || { cat "$d/env.new" >&2; fail "a spotter in the file was lost"; }
batch "$work/env4" "" 'npu on halogen-spotter-0.6b'
[ "$rc" != 0 ] || fail "the spotter could be ticked"
# d (the default list) keeps it too, and a file that already had the default list with it
# keeps its order: nothing to save.
dflt=$(sed -n 's/^HALOGEN_NPU_MODELS=//p' "$tmpl")
batch "$work/env4" "" 'npu default'
grep -qx "HALOGEN_NPU_MODELS=$dflt,halogen-spotter-0.6b" "$d/env.new" || { cat "$d/env.new" >&2; fail "d lost the spotter"; }
printf 'HALOGEN_NPU_MODELS=halogen-spotter-0.6b,%s\n' "$dflt" > "$work/env5"
batch "$work/env5" "" 'npu default'
[ "$rc" = 3 ] || { cat "$d/out" >&2; fail "d reordered a file that had the default list (exit $rc)"; }
ok "the agent guard's spotter isn't in the NPU checklist, and a file that names it keeps it, also through d"

# Refusals: nothing is written.
for c in "set HALOGEN_CTX $(printf 'a\033[2Jb')" 'set HALOGEN_NOT_AN_OPTION 1' 'set HALOGEN_CTX  padded ' 'flash half' \
         'flash ../../etc' 'drafter mine other.hgn' 'npu on not-a-model' 'set HALOGEN_NPU_MODELS x' \
         'set HALOGEN_MODEL_ID "open' 'set HALOGEN_MODEL_ID ""twice"'; do
  batch "$work/env" "$state" "$c"
  [ "$rc" = 2 ] || fail "'$c' was taken (exit $rc)"
  if [ -e "$d/env.new" ] || [ -e "$d/choices" ]; then fail "'$c' wrote an answer"; fi
done
batch "$work/env" "$state" ''
[ "$rc" = 3 ] || fail "no change didn't exit 3"
ok "control characters, unmatched quotes, unknown options, unusable checkpoints and unknown draft heads are refused; no change writes nothing"
# A Qwen3.8-27B checkpoint (halos's flash-27b line) offers no draft head choice but official.
state27=$'flash-chosen official\nflash q27 pass their-drafter.hgn\nflash-27b q27\n'
for c in 'drafter q27 off' 'drafter q27 their-drafter.hgn'; do
  batch "$work/env" "$state27" "$c"
  [ "$rc" = 2 ] || fail "'$c' was taken for a 27B (exit $rc)"
done
ok "a Qwen3.8-27B checkpoint is offered no draft head"

# halOS's list of Flash checkpoints: each one is offered, on disk or not; one not on disk is
# chosen for download (halos pulls it first), a name the list doesn't have is refused.
fc="$repo/files/usr/share/halogen/flash-catalog"
batchf() { cp "$1" "$d/env"; printf '%s' "$2" > "$d/state"; rc=0
  printf '%s\n' "$3" | python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" \
    --flash-catalog "$fc" --batch > "$d/out" 2>&1 || rc=$?; }
statec=$'flash-chosen official\nlisted official yes\nlisted qwen3.8-flash-next-ht43 no\nlisted Signal-3.8-Flash-Next-HGN-v2 yes\nflash Signal-3.8-Flash-Next-HGN-v2 pass\n'
for n in qwen3.8-flash-next-ht43 Signal-3.8-Flash-Next-HGN-v2 ThinkingCap-Qwen3.8-Flash-Next-ht32-HGN qwen4-35b-a3b qwen3.8-27b; do
  batchf "$work/env" "$statec" "flash $n"
  { [ "$rc" = 0 ] && grep -qx "flash $n" "$d/choices"; } || { cat "$d/out" >&2; fail "the listed checkpoint $n wasn't offered (exit $rc)"; }
done
batchf "$work/env" "$statec" 'flash Not-Listed'
[ "$rc" = 2 ] || fail "a name neither listed nor on disk was offered"
python3 -I -B - "$tui" "$fc" <<'PY' || fail "the screen's rows for halOS's list are wrong"
import importlib.machinery, importlib.util, sys
spec = importlib.util.spec_from_loader("tui", importlib.machinery.SourceFileLoader("tui", sys.argv[1]))
t = importlib.util.module_from_spec(spec); spec.loader.exec_module(t)
state = "flash-chosen official\nlisted official yes\nlisted qwen3.8-flash-next-ht43 no\nflash mine pass\nflash q4 pass\nflash-35b q4\n"
m = t.Model("", "", [], "", state, flash_catalog_text=open(sys.argv[2]).read())
fams = [label for label, _ in m.flash_rows()]
assert fams == ["Qwen3.8-Flash-Next", "Qwen4-35B-A3B", "Qwen3.8-27B"], fams
rows = {r.name: (r.disk, r.by, r.note) for _, rs in m.flash_rows() for r in rs}
assert rows["official"][0] == "on disk" and rows["official"][1] == "Peonist", rows["official"]
assert rows["qwen3.8-flash-next-ht43"][0] == "" and "downloaded when you save" in rows["qwen3.8-flash-next-ht43"][2]
assert "gated" in rows["Qwen3.8-Flash-Next-HGN"][2] and rows["Qwen3.8-Flash-Next-HGN"][1] == "johnlockejrr"
assert rows["mine"][1] == "yours" and rows["q4"][1] == "yours"
assert [r.name for _, rs in m.flash_rows() if _ == "Qwen4-35B-A3B" for r in rs] == ["qwen4-35b-a3b", "Qwen4-35B-A3B-abliterated-Halogen", "qwen4-35b-a3b-ht4-abliterated-mtp1207", "ThinkingCap-Qwen4-35B-A3B-ht4-HGN", "q4"]
assert rows["Qwen4-35B-A3B-abliterated-Halogen"][1] == "Quat3rnion", rows["Qwen4-35B-A3B-abliterated-Halogen"]
st = {r.name: r.status for _, rs in m.flash_rows() for r in rs}
assert st["official"] == "on disk" and st["qwen3.8-flash-next-ht43"] == "download" and st["mine"] == "on disk", st
m.flash_chosen = "qwen3.8-flash-next-ht43"
assert any("downloaded first" in c for c in m.changes()), m.changes()
# Before Halogen's first download nothing can be pulled; without the official tokenizer, no Flash-Next.
for extra, ht43, q35 in (("flash-pull-ready no\n", False, False), ("flash-pull-tokenizer no\n", False, True)):
    m = t.Model("", "", [], "", state.replace("listed qwen3.8-flash-next-ht43 no\n", "listed qwen3.8-flash-next-ht43 no\nlisted qwen4-35b-a3b no\n") + extra,
                flash_catalog_text=open(sys.argv[2]).read())
    sel = {n: s for n, s, _ in m.flash_choices()}
    assert sel["qwen3.8-flash-next-ht43"] is ht43 and sel["qwen4-35b-a3b"] is q35, (extra, sel["qwen3.8-flash-next-ht43"], sel["qwen4-35b-a3b"])
m = t.Model("", "", [], "", "flash half no\n")
assert ("half", False, "not verified yet: sudo halos flash verify half") in m.flash_choices(), m.flash_choices()
PY
ok "the screen lists halOS's Flash checkpoints by family, on disk or not, and offers one not on disk for download"

# Saved settings: the screen saved under a name (with its checkpoint), loaded back, deleted.
mkdir -p "$d/profiles"
printf '#halos flash=mine\nHALOGEN_CTX=8192\nHALOGEN_NPU_MODELS=qwen3.5-2b\nHALOGEN_KV8=$(id)\n' > "$d/profiles/long.env"
ln -sf /etc/passwd "$d/profiles/evil.env"
batch "$work/env" "$state" $'profile load long'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "saved settings didn't load (exit $rc)"; }
{ grep -qx 'HALOGEN_CTX=8192' "$d/env.new" && grep -qx 'HALOGEN_NPU_MODELS=qwen3.5-2b' "$d/env.new" && grep -qx 'flash mine' "$d/choices"; } \
  || { cat "$d/env.new" "$d/choices" >&2; fail "loading saved settings didn't put them on the screen"; }
if grep -qF 'KV8=$(id)' "$d/env.new"; then fail "a saved value the screen refuses was loaded"; fi
grep -q 'KV8 kept as it is' "$d/out" || fail "a refused saved value wasn't said"
rm -rf "$d/profiles-out"
# A name the machine doesn't know is kept, shown and said, so it can be unticked.
printf 'HALOGEN_NPU_MODELS=/models/custom/Gone,qwen3.5-2b\n' > "$d/profiles/gone.env"
batch "$work/env" "$state" $'profile load gone\nnpu off /models/custom/Gone'
{ [ "$rc" = 0 ] && grep -q "Gone isn't in halOS's list" "$d/out" && grep -qx 'HALOGEN_NPU_MODELS=qwen3.5-2b' "$d/env.new"; } \
  || { cat "$d/out" "$d/env.new" >&2; fail "an unknown NPU model in saved settings wasn't shown and said (exit $rc)"; }
rm -rf "$d/profiles-out" "$d/profiles/gone.env"
# Saving only saved settings changes nothing Halogen serves: no restart.
batch "$work/env" "$state" 'profile save just-this'
{ [ "$rc" = 0 ] && grep -qx 'restart no' "$d/choices" && [ ! -e "$d/env.new" ]; } || { cat "$d/choices" >&2; fail "a saved-settings change alone asked for a restart"; }
rm -rf "$d/profiles-out"
batch "$work/env" "$state" $'set HALOGEN_CTX 4096\nflash mine\nprofile save small-ctx\nprofile delete long'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "saving settings under a name: exit $rc"; }
{ grep -qx 'profile-save small-ctx' "$d/choices" && grep -qx 'profile-delete long' "$d/choices" \
  && grep -qx 'HALOGEN_CTX=4096' "$d/profiles-out/small-ctx.env" && grep -qx '#halos flash=mine' "$d/profiles-out/small-ctx.env"; } \
  || { cat "$d/choices" "$d/profiles-out/small-ctx.env" >&2; fail "the saved settings weren't handed over"; }
rm -rf "$d/profiles-out"
for c in 'profile save ../x' 'profile save evil' 'profile load evil' 'profile delete nope' 'profile load nope'; do
  batch "$work/env" "$state" "$c"
  case "$c" in 'profile save evil') [ "$rc" = 0 ] || fail "a new name over a link the screen skipped was refused" ;;
    *) [ "$rc" = 2 ] || fail "'$c' was taken (exit $rc)" ;; esac
  rm -rf "$d/profiles-out"
done
batch "$work/env" "$state" 'profile load long'
mkdir "$d/profiles-out"; batch "$work/env" "$state" 'profile load long'
[ "$rc" = 2 ] || fail "a leftover profiles-out folder was written into"
rm -rf "$d/profiles" "$d/profiles-out"
python3 -I -B - "$tui" <<'PY' || fail "the help text"
import importlib.machinery, importlib.util, sys
spec = importlib.util.spec_from_loader("tui", importlib.machinery.SourceFileLoader("tui", sys.argv[1]))
t = importlib.util.module_from_spec(spec); spec.loader.exec_module(t)
o = t.Option("HALOGEN_X", "", "d", "64", None); o.kind = t.Kind("int", "1..", "16|64|128", "GiB, e.g. 32")
assert t.Screen.example_value(o) == "16", t.Screen.example_value(o)
o.kind = t.Kind("text", "128", "", "a name, e.g. my-model."); assert t.Screen.example_value(o) == "my-model"
PY
ok "settings can be saved under a name, loaded back (refused values and links skipped) and deleted; help gives an example"

# Names from halogen's folders are taken only when plain.
evil=$'flash $(touch '"$work"$'/pwned) pass\nflash bad\033]0;x pass\nnpu-downloaded a;b\nown LFM/../../configs\nown custom/ok-one\ndrafter x=$(id)\n'
batch "$work/env" "$evil" 'npu on /models/custom/ok-one'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "plain names: exit $rc"; }
batch "$work/env" "$evil" 'npu on /models/LFM/../../configs'
[ "$rc" = 2 ] || fail "a folder name with .. was offered"
batch "$work/env" "$evil" 'flash bad'
[ "$rc" = 2 ] || fail "a checkpoint name with an escape was offered"
[ ! -e "$work/pwned" ] || fail "a name ran a command"
# The no-NPU edition has no NPU list and never touches it.
batch "$work/env" "$state" 'set HALOGEN_CTX 65536'
python3 -I "$tui" --dir "$d" --template "$repo/variants/no-npu/usr/share/halogen/halogen.env.default" \
  --allowed "$repo/variants/no-npu/usr/share/halogen/options.allowed" --catalog "$catalog" --kinds "$kinds" --batch <<< 'npu on d3-lite' > /dev/null 2>&1 \
  && fail "the no-NPU edition offered NPU models"
ok "only plain names from halogen's folders are offered, and the no-NPU edition has no NPU list"

# --- what each option takes (option-kinds, from Halogen's FLAGS.md)
for e in npu no-npu; do
  rc=0
  python3 -I "$tui" --dir "$d" --template "$repo/variants/$e/usr/share/halogen/halogen.env.default" \
    --allowed "$repo/variants/$e/usr/share/halogen/options.allowed" --catalog "$catalog" --kinds "$kinds" \
    --check-kinds > "$d/out" 2>&1 || rc=$?
  [ "$rc" = 0 ] || { cat "$d/out" >&2; fail "option-kinds doesn't fit the $e edition"; }
done
# No line for an option neither edition allows (one left from an older Halogen).
cut -f1 "$repo"/variants/*/usr/share/halogen/options.allowed | sort -u > "$d/allowed-all"
grep -v '^#' "$kinds" | cut -f1 | sort > "$d/kinds-names"
[ -z "$(comm -23 "$d/kinds-names" "$d/allowed-all")" ] || fail "option-kinds names options no edition allows: $(comm -23 "$d/kinds-names" "$d/allowed-all" | tr '\n' ' ')"
[ -z "$(uniq -d "$d/kinds-names")" ] || fail "option-kinds names an option twice"
# A broken file is found: a missing option, a preset outside its range, a regular expression that
# doesn't compile.
grep -v '^HALOGEN_KV8	' "$kinds" > "$d/k1"
printf 'HALOGEN_KV_SLOTS\tint\t1..64\t1|128\tx\n' >> "$d/k1"
printf 'HALOGEN_PLD\tform\t([0-9]\t0\tx\n' >> "$d/k1"
rc=0
python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$d/k1" --check-kinds > "$d/out" 2>&1 || rc=$?
if [ "$rc" != 1 ] || ! grep -q 'HALOGEN_KV8: no line' "$d/out" || ! grep -q 'preset 128 is above 64' "$d/out" \
  || ! grep -q '(HALOGEN_PLD)' "$d/out"; then cat "$d/out" >&2; fail "--check-kinds missed a broken option-kinds"; fi
ok "option-kinds has a line for every option of both editions, its presets and halOS's values pass, and a broken file is found"

# Typed values are checked against it: each refused one exits 2, and the accepted ones are saved.
# Each limit is FLAGS.md's (PLD's K up to 7, RETRY_GRACE_S at most 120, no chat markers in the
# thinking message: Halogen refuses to start otherwise), and decimals as render-config reads them.
long="$(printf '%02001d' 0)"
for bad in 'HALOGEN_KV8 2' 'HALOGEN_KV8 true' 'HALOGEN_CTX abc' 'HALOGEN_CTX 0' 'HALOGEN_CTX 2000000' \
  'HALOGEN_KV_SLOTS 1.5' 'HALOGEN_TEMPERATURE 0,7' 'HALOGEN_TEMPERATURE 3' 'HALOGEN_REASONING_EFFORT huge' \
  'HALOGEN_PLD 3' 'HALOGEN_PLD 3,9' 'HALOGEN_RECORD_TEXT prompt,everything' 'HALOGEN_RETRY_GRACE_S 500' \
  'HALOGEN_THINKING_BUDGET_MESSAGE Stop<|im_end|>' 'HALOGEN_THINKING_BUDGET_MESSAGE Done.</think>' \
  'HALOGEN_RECORD_GIB .5' 'HALOGEN_RECORD_GIB 2.' 'HALOGEN_RECORD_DAYS -0' 'HALOGEN_ADMIT_CHUNK -2' \
  "HALOGEN_THINKING_BUDGET_MESSAGE $long" 'HALOGEN_FREQUENCY_PENALTY -3'; do
  batch "$work/env" "$state" "set $bad"
  if [ "$rc" != 2 ] || [ -e "$d/env.new" ]; then fail "set ${bad:0:60} was taken (exit $rc)"; fi
done
batch "$work/env" "$state" 'set HALOGEN_KV8 1
set HALOGEN_CTX 1048576
set HALOGEN_TEMPERATURE 0.6
set HALOGEN_FREQUENCY_PENALTY -0.5
set HALOGEN_REASONING_EFFORT max
set HALOGEN_PLD 3,3
set HALOGEN_RECORD_TEXT prompt,reply
set HALOGEN_MODEL_ID Qwen 3.8 Flash
set HALOGEN_THINKING_BUDGET_MESSAGE Time to answer now.
set HALOGEN_ADMIT_CHUNK -1
set HALOGEN_SSE_KEEPALIVE_S 0
set HALOGEN_FRAG_WARN_STALLS -1
set HALOGEN_DMALLOC_LOG 4096
set HALOGEN_RECORD_GIB 0.5'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "accepted values were refused (exit $rc)"; }
for l in HALOGEN_KV8=1 HALOGEN_CTX=1048576 HALOGEN_TEMPERATURE=0.6 HALOGEN_FREQUENCY_PENALTY=-0.5 \
  HALOGEN_REASONING_EFFORT=max HALOGEN_PLD=3,3 HALOGEN_RECORD_TEXT=prompt,reply 'HALOGEN_MODEL_ID=Qwen 3.8 Flash' \
  'HALOGEN_THINKING_BUDGET_MESSAGE=Time to answer now.' HALOGEN_ADMIT_CHUNK=-1 HALOGEN_SSE_KEEPALIVE_S=0 \
  HALOGEN_FRAG_WARN_STALLS=-1 HALOGEN_DMALLOC_LOG=4096 HALOGEN_RECORD_GIB=0.5; do
  grep -qxF "$l" "$d/env.new" || fail "$l wasn't saved"
done
# A value in the file that the screen doesn't accept stays as it is when other settings change.
cp "$work/env" "$work/env-bad"; printf 'HALOGEN_KV8=yes\nHALOGEN_TOP_K=lots\n' >> "$work/env-bad"
batch "$work/env-bad" "$state" 'set HALOGEN_CTX 65536'
[ "$rc" = 0 ] || { cat "$d/out" >&2; fail "a file with refused values couldn't be edited (exit $rc)"; }
grep -qx 'HALOGEN_KV8=yes' "$d/env.new" || fail "a value the screen refuses was changed"
grep -qx 'HALOGEN_TOP_K=lots' "$d/env.new" || fail "a value the screen refuses was changed"
# Without option-kinds (an older image's settings-tui path, say) values are still taken as typed.
cp "$work/env" "$d/env"; printf '' > "$d/state"; rc=0
python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$d/none" --batch \
  <<< 'set HALOGEN_CTX 512' > "$d/out" 2>&1 || rc=$?
[ "$rc" = 0 ] || fail "without option-kinds a plain value was refused"
ok "values are checked: on/off, choices, number ranges, forms and text length; good ones are saved"

# --- the screen itself, in a pseudo-terminal: keys as a person types them.
if python3 -c 'import curses; curses.setupterm("xterm")' 2> /dev/null; then
  cat > "$work/drive.py" <<'EOF'
import fcntl, os, pty, select, struct, sys, termios, time
keys = sys.argv[1].split("|")
pid, fd = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm"
    os.execvp(sys.argv[2], sys.argv[2:])
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 110, 0, 0))
def drain(t):
    end = time.time() + t
    while time.time() < end:
        if select.select([fd], [], [], 0.05)[0]:
            try:
                os.read(fd, 65536)
            except OSError:
                return
drain(1.0)
for k in keys:
    try:
        os.write(fd, k.encode().decode("unicode_escape").encode("latin-1"))
    except OSError:
        break
    drain(0.2)
drain(0.5)
_, st = os.waitpid(pid, 0)
sys.exit(os.waitstatus_to_exitcode(st))
EOF
  cp "$tmpl" "$d/env"; printf '%s' "$state" > "$d/state"; rm -f "$d/env.new" "$d/choices"
  # Menu: Flash checkpoint (Enter), down to "mine", Space, back; down twice to NPU models, Space on
  # the second (decider-4b), back; Common settings, Enter on the first (CTX): its list of presets,
  # down seven to "type a value", type abc (refused, asked again), clear, type 4096; down to
  # KV_SLOTS, Enter, pick the third preset (4); down six to ENABLE_THINKING, its on/off list: 1;
  # ? opens its help box, q closes it; back; Review and save, first choice (save and restart).
  rc=0
  python3 "$work/drive.py" '\n|j|j| |q|j|j|\n|j| |q|j|\n|\n|j|j|j|j|j|j|j|\n|abc\n|\x15|4096\n|j|\n|j|j|j|\n|j|j|j|j|j|j|\n|j|j|\n|?|q|q|j|j|j|\n|\n' \
    python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" || rc=$?
  [ "$rc" = 0 ] || fail "the screen exited $rc"
  grep -qx 'HALOGEN_CTX=4096' "$d/env.new" || fail "the typed value wasn't saved"
  grep -qx 'HALOGEN_KV_SLOTS=4' "$d/env.new" || fail "the value picked from the presets wasn't saved"
  grep -qx 'HALOGEN_ENABLE_THINKING=1' "$d/env.new" || fail "the value picked from the on/off list wasn't saved"
  if grep -q '^HALOGEN_CTX=abc' "$d/env.new"; then fail "a value that isn't a number was taken"; fi
  grep -qx 'HALOGEN_NPU_MODELS=decider-0.8b,qwen3-embedding-0.6b,qwen3-reranker-0.6b,qwen3guard-gen-0.6b,qwen3.5-2b,decider-4b' "$d/env.new" \
    || { grep NPU_MODELS= "$d/env.new" >&2; fail "the ticked model wasn't added"; }
  printf 'flash mine\nrestart yes\n' | diff "$d/choices" - || fail "the screen's choices"
  # KV_POOL_POSITIONS (Common settings, third line): pick the next preset, then open it again and
  # go up to "default", halOS's 262144: nothing changes, so "Review and save" (twice) has nothing
  # to save, and q quits with exit 3.
  rm -f "$d/env.new" "$d/choices"; rc=0
  python3 "$work/drive.py" 'j|j|j|\n|j|j|\n|j|\n|\n|k|k|\n|q|j|j|j|\n|\n|q' \
    python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" || rc=$?
  if [ "$rc" != 3 ] || [ -e "$d/env.new" ]; then fail "default didn't mean halOS's default (exit $rc)"; fi
  # q on the menu with changes asks; n stays, then q y leaves without saving.
  rm -f "$d/env.new" "$d/choices"; rc=0
  python3 "$work/drive.py" 'j|j|\n| |q|q|n|q|y' \
    python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" || rc=$?
  if [ "$rc" != 3 ] || [ -e "$d/env.new" ]; then fail "quitting saved something (exit $rc)"; fi
  # A terminal that goes away (SIGHUP ignored, as under nohup) ends the screen; it doesn't spin.
  cat > "$work/hangup.py" <<'EOF2'
import os, pty, signal, sys, time
pid, fd = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm"
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    os.execvp(sys.argv[1], sys.argv[1:])
time.sleep(1.0)
os.close(fd)
end = time.time() + 8
while time.time() < end:
    p, st = os.waitpid(pid, os.WNOHANG)
    if p:
        sys.exit(0)
    time.sleep(0.1)
os.kill(pid, 9); os.waitpid(pid, 0)
sys.exit(1)
EOF2
  python3 "$work/hangup.py" python3 -I "$tui" --dir "$d" --template "$tmpl" --allowed "$allowed" --catalog "$catalog" --kinds "$kinds" \
    || fail "the screen kept running after its terminal went away"
  ok "the screen works with keys: checkpoint, NPU checklist, a typed value (checked), a preset, an on/off list, default, review and save; quitting asks and saves nothing"
else
  echo "skip: no xterm terminfo here, so the screen itself isn't driven"
fi

# The checklist knows every NPU model the template turns on.
for id in $(sed -n 's/^HALOGEN_NPU_MODELS=//p' "$tmpl" | tr ',' ' '); do
  grep -q "^$id	" "$catalog" || fail "$id (in the template's NPU list) is missing from npu-models.list"
done
ok "npu-models.list has every model the template turns on"

# --- sudo halos settings: applying the answer
# shellcheck source=tests/halos-bin.sh
. "$repo/tests/halos-bin.sh"
halos_bin || exit 0
mkdir -p "$work/bin" "$work/configs" "$work/models/flash/mine" "$work/locks" "$work/hstate"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
f id 'if [ "$1" = -u ] && [ $# = 1 ]; then echo 0; else exec /usr/bin/id "$@"; fi'
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3; exec "$@"'
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; case "$*" in *"is-active --quiet halogen.service"*) [ -z "${FAKE_INACTIVE:-}" ] ;; esac'
# A pull leaves a verified checkpoint, as a real one does (no repo= line: the screen's later
# runs still find the listed checkpoint not downloaded).
f systemd-run 'echo "systemd-run $*" >> "$FAKE/log"; case "$*" in *"flash-checkpoint use bad"*) exit 1 ;; *render-config*) echo "halogen-config: note from render" ;;
  *"flash-checkpoint pull "*) n="${!#}"; mkdir -p "$FAKE/models/flash/$n"; echo verified=pass > "$FAKE/models/flash/$n/halos.info" ;; esac'
f nano 'echo "nano $*" >> "$FAKE/log"; echo "HALOGEN_KV_SLOTS=2" >> "$1"'
# The screen, answered from a file of batch commands; FAKE_MEANWHILE stands for another admin.
f tui 'echo "tui $*" >> "$FAKE/log"; cp "$2/state" "$FAKE/state.seen"; [ -z "${FAKE_MEANWHILE:-}" ] || echo "# changed" >> "$FAKE/configs/halogen.env"
  [ -s "$FAKE/cmds" ] || exit 3; exec python3 -I "$FAKE_TUI" "$@" --batch < "$FAKE/cmds"'
printf 'verified=pass\ndrafter=mine-drafter.hgn\nrepo=x\n' > "$work/models/flash/mine/halos.info"
export PATH="$work/bin:$PATH" HALOGEN_CONFIGS_DIR="$work/configs" HALOGEN_MODELS_DIR="$work/models" FAKE_TUI="$tui" \
  HALOS_LOCK_DIR="$work/locks" HALOGEN_STATE_DIR="$work/hstate" HALOGEN_SETTINGS_TUI="$work/bin/tui" \
  HALOGEN_ENV_TEMPLATE="$tmpl" HALOGEN_ALLOWED_FILE="$allowed" HALOGEN_NPU_CATALOG="$catalog" HALOGEN_OPTION_KINDS="$kinds" \
  HALOGEN_FLASH_CATALOG="$repo/files/usr/share/halogen/flash-catalog"
ctl="$HALOS_BIN"
cp "$tmpl" "$work/configs/halogen.env"; chmod 0640 "$work/configs/halogen.env"
# halos's private copies go under TMPDIR, which must be empty again after every run.
mkdir -p "$work/tmp"
run() {
  : > "$work/log"; rc=0; TMPDIR="$work/tmp" script -qec "$ctl settings $*" /dev/null > "$work/out" 2>&1 || rc=$?
  [ -z "$(ls -A "$work/tmp")" ] || { ls -lR "$work/tmp" >&2; fail "the private copies were left behind (exit $rc)"; }
}

printf 'set HALOGEN_CTX 65536\nflash mine\ndrafter mine off\n' > "$work/cmds"
run
[ "$rc" = 0 ] || { cat "$work/out" "$work/log" >&2; fail "settings exit $rc"; }
grep -qx 'HALOGEN_CTX=65536' "$work/configs/halogen.env" || fail "the new halogen.env wasn't saved"
[ "$(stat -c %a "$work/configs/halogen.env")" = 640 ] || fail "halogen.env lost its 0640 mode"
grep -q 'runuser -u halogen -- env -C / sh -c umask 027; t="$(mktemp' "$work/log" || fail "halogen.env wasn't written as halogen"
grep -q 'runuser -u halogen -- env -C / sh -c \[ -f' "$work/log" || fail "halogen.env wasn't read as halogen"
if ! grep -q 'flash-checkpoint drafter mine off' "$work/log" || ! grep -q 'flash-checkpoint use mine' "$work/log"; then
  cat "$work/log" >&2; fail "the checkpoint or draft head wasn't set through flash-checkpoint"
fi
[ "$(grep -c 'restart halogen.service' "$work/log")" = 1 ] || { cat "$work/log" >&2; fail "not exactly one restart"; }
grep -q 'note from render' "$work/out" || fail "render-config's notes weren't shown"
ok "settings saves halogen.env as halogen, sets the checkpoint and draft head through flash-checkpoint, and restarts once"

# --- --state and --apply: the console's Settings screen (halsetup.go), through halosd's
# settings-save. --state says what is on the machine as JSON; --apply carries out its changes
# as the screen's answer: halogen.env only if it still holds what was read, then one restart.
printf 'mine\n' > "$work/configs/flash-checkpoint"
rc=0; : > "$work/log"; TMPDIR="$work/tmp" "$ctl" settings --state > "$work/state.json" 2> "$work/err" || rc=$?
[ "$rc" = 0 ] || { cat "$work/err" >&2; fail "settings --state: exit $rc"; }
python3 -I - "$work/state.json" "$work/configs/halogen.env" <<'PY' || fail "settings --state said the wrong things"
import hashlib, json, sys
st = json.load(open(sys.argv[1]))
env = open(sys.argv[2], "rb").read()
assert st["env"].encode() == env, "env"
assert st["env_sha256"] == hashlib.sha256(env).hexdigest(), "sum"
mine = [f for f in st["flash"] if f["name"] == "mine"]
assert mine and mine[0]["verified"] == "pass" and mine[0]["drafters"] == ["mine-drafter.hgn"], st["flash"]
assert st["running"] is True and st["saved"] == "mine", (st["running"], st["saved"])
PY
grep -q 'runuser -u halogen -- env -C / sh -c \[ -f' "$work/log" || fail "--state didn't read halogen.env as halogen"
[ -z "$(ls -A "$work/tmp")" ] || fail "--state left files behind"
apply() { # <changes as JSON>; rc in $rc
  : > "$work/log"; rc=0; printf '%s' "$1" | TMPDIR="$work/tmp" "$ctl" settings --apply > "$work/out" 2>&1 || rc=$?
  [ -z "$(ls -A "$work/tmp")" ] || { ls -lR "$work/tmp" >&2; fail "--apply left its private copies behind (exit $rc)"; }
}
envsum() { sha256sum "$work/configs/halogen.env" | cut -d' ' -f1; }
cp "$work/configs/halogen.env" "$work/before-apply"
apply '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"32768","HALOGEN_TEMPERATURE":null},"flash":"official","drafter":{"mine":"official"},"profile_save":["cons"],"restart":true}'
[ "$rc" = 0 ] || { cat "$work/out" "$work/log" >&2; fail "--apply: exit $rc"; }
grep -qx 'HALOGEN_CTX=32768' "$work/configs/halogen.env" || fail "--apply didn't save halogen.env"
grep -q 'runuser -u halogen -- env -C / sh -c umask 027; t="$(mktemp' "$work/log" || fail "--apply didn't write as halogen"
if ! grep -q 'flash-checkpoint use official' "$work/log" || ! grep -q 'flash-checkpoint drafter mine official' "$work/log"; then
  cat "$work/log" >&2; fail "--apply didn't set the checkpoint and draft head through flash-checkpoint"
fi
[ "$(grep -c 'restart halogen.service' "$work/log")" = 1 ] || { cat "$work/log" >&2; fail "--apply: not exactly one restart"; }
{ grep -qx '#halos flash=official' "$work/configs/profiles/cons.env" && grep -qx 'HALOGEN_CTX=32768' "$work/configs/profiles/cons.env"; } \
  || { cat "$work/configs/profiles/cons.env" >&2; fail "--apply's saved settings aren't the settings after saving"; }
ok "--state says what is on the machine as halogen reads it; --apply saves, switches through flash-checkpoint, keeps saved settings and restarts once"
cp "$work/configs/halogen.env" "$work/keep-apply"
apply '{"env_sha256":"'"$(printf '%064d' 0)"'","set":{"HALOGEN_CTX":"1"},"flash":"mine","restart":true}'
if [ "$rc" != 1 ] || ! grep -q 'changed since the screen read it' "$work/out" || grep -q 'flash-checkpoint use\|restart halogen.service\|mktemp' "$work/log"; then
  cat "$work/out" "$work/log" >&2; fail "--apply wrote over a halogen.env changed meanwhile"
fi
apply '{"env_sha256":"'"$(envsum)"'","flash":"qwen3.8-flash-next-ht43","restart":true}'
if [ "$rc" != 1 ] || ! grep -q 'Download it first: sudo halos flash pull qwen3.8-flash-next-ht43' "$work/out" || grep -q 'flash-checkpoint' "$work/log"; then
  cat "$work/out" "$work/log" >&2; fail "--apply downloaded or chose a checkpoint that isn't on disk"
fi
for bad in 'nonsense' '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_NOT_AN_OPTION":"1"}}' \
           '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"a\nHALOGEN_X=1"}}' '{"env_sha256":"'"$(envsum)"'","flash":"../../etc"}'; do
  apply "$bad"
  if [ "$rc" != 1 ] || grep -q 'mktemp\|flash-checkpoint\|restart' "$work/log"; then cat "$work/out" >&2; fail "--apply took '$bad'"; fi
done
cmp -s "$work/keep-apply" "$work/configs/halogen.env" || fail "a refused --apply changed halogen.env"
apply '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"4096"},"restart":false}'
if [ "$rc" != 0 ] || grep -q 'restart halogen.service' "$work/log" || ! grep -qx 'HALOGEN_CTX=4096' "$work/configs/halogen.env"; then
  cat "$work/out" >&2; fail "--apply without restart"
fi
apply '{"env_sha256":"'"$(envsum)"'"}'
{ [ "$rc" = 0 ] && grep -q 'Nothing to change' "$work/out"; } || fail "--apply with no change"
# Codex review: a save that can't be made whole is refused before anything changes, and one
# that fails part way (here the checkpoint switch, refused by flash-checkpoint under its lock)
# keeps what was saved, says so, and doesn't restart Halogen.
rm -rf "$work/configs/profiles"; : > "$work/configs/profiles"; cp "$work/configs/halogen.env" "$work/keep-partial"
apply '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"16384"},"profile_save":["p1"],"restart":true}'
if [ "$rc" != 1 ] || ! grep -q 'Nothing was saved' "$work/out" || grep -q 'mktemp\|restart halogen.service' "$work/log" \
  || ! cmp -s "$work/keep-partial" "$work/configs/halogen.env"; then
  cat "$work/out" "$work/log" >&2; fail "--apply saved halogen.env or restarted though saved settings couldn't be written"
fi
rm -f "$work/configs/profiles"
mkdir -p "$work/models/flash/bad"; printf 'verified=pass\nrepo=x\n' > "$work/models/flash/bad/halos.info"
apply '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"16384"},"flash":"bad","restart":true}'
if [ "$rc" != 1 ] || ! grep -q 'Partly saved' "$work/out" || grep -q 'restart halogen.service' "$work/log" \
  || ! grep -qx 'HALOGEN_CTX=16384' "$work/configs/halogen.env"; then
  cat "$work/out" "$work/log" >&2; fail "a save that failed part way restarted Halogen or didn't say what was saved"
fi
rm -rf "$work/models/flash/bad"
rm -rf "$work/configs/profiles" "$work/configs/flash-checkpoint"; cp "$work/before-apply" "$work/configs/halogen.env"
ok "--apply refuses a halogen.env changed meanwhile, a checkpoint not on disk and bad changes, writing nothing; it restarts only when asked"

# TERM or HUP while halogen's folders are read (outside the screen): halos ends there, 128+n, and
# its private copies go (bash's EXIT trap did the same).
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3
  case "$*" in *" find "*/flash" "*) echo "$PPID" > "$FAKE/halos.pid"; sleep 5 ;; esac; exec "$@"'
for sig in TERM HUP; do
  rm -f "$work/halos.pid"; : > "$work/log"; rc=0
  TMPDIR="$work/tmp" script -qec "$ctl settings" /dev/null > "$work/out" 2>&1 & sp=$!
  for _ in $(seq 50); do [ -s "$work/halos.pid" ] && break; sleep 0.1; done
  [ -s "$work/halos.pid" ] || fail "the slow listing never started"
  kill -"$sig" "$(cat "$work/halos.pid")"; wait "$sp" || rc=$?
  { [ "$rc" = "$((128 + $(kill -l "$sig")))" ] && ! grep -q '^tui ' "$work/log"; } || { cat "$work/out" "$work/log" >&2; fail "$sig while reading didn't end halos (exit $rc)"; }
  [ -z "$(ls -A "$work/tmp")" ] || { ls -lR "$work/tmp" >&2; fail "$sig left the private copies behind"; }
done
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3; exec "$@"'
ok "TERM or HUP while halogen's files are read ends halos and removes its private copies"

cp "$work/configs/halogen.env" "$work/env-before-profiles"
mkdir -p "$work/configs/profiles"; printf 'HALOGEN_CTX=1024\n' > "$work/configs/profiles/old.env"
printf 'profile load old\nprofile save new-one\nprofile delete old\nrestart no\n' > "$work/cmds"; run
[ "$rc" = 0 ] || { cat "$work/out" "$work/log" >&2; fail "saved settings: exit $rc"; }
{ [ ! -e "$work/configs/profiles/old.env" ] && grep -qx 'HALOGEN_CTX=1024' "$work/configs/profiles/new-one.env" \
  && grep -qx 'HALOGEN_CTX=1024' "$work/configs/halogen.env" && [ "$(stat -c %a "$work/configs/profiles/new-one.env")" = 640 ]; } \
  || { cat "$work/out" >&2; ls -l "$work/configs/profiles" >&2; fail "halos didn't save, delete and load saved settings"; }
grep -q 'runuser -u halogen -- env -C / sh -c umask 027; t="$(mktemp "$1.XXXXXX").*profiles/new-one.env' "$work/log" \
  || { cat "$work/log" >&2; fail "saved settings weren't written as halogen"; }
grep -q 'restart halogen.service' "$work/log" && fail "saved settings with restart no restarted"
printf 'profile save only\n' > "$work/cmds"; run
{ [ "$rc" = 0 ] && [ -f "$work/configs/profiles/only.env" ]; } || { cat "$work/out" >&2; fail "saving only saved settings failed (exit $rc)"; }
if grep -q 'restart halogen.service' "$work/log"; then fail "saving only saved settings restarted Halogen"; fi
rm -rf "$work/configs/profiles"; ln -s /tmp "$work/configs/profiles"
printf 'profile save x\nrestart no\n' > "$work/cmds"; run
{ [ "$rc" = 1 ] && [ ! -e /tmp/x.env ] && grep -q "isn't a folder" "$work/out"; } || { cat "$work/out" >&2; fail "saved settings went through a link (exit $rc)"; }
rm -f "$work/configs/profiles"; cp "$work/env-before-profiles" "$work/configs/halogen.env"
ok "settings writes and deletes saved settings as halogen, never through a link"

# A checkpoint from halOS's list that isn't on disk: the screen hears it isn't, and it can't be
# chosen before Halogen's first download; then it is downloaded first (as halogen), before the
# file is saved or the GPU lock taken, and chosen.
printf 'flash qwen3.8-flash-next-ht43\n' > "$work/cmds"; run
{ grep -qx 'listed qwen3.8-flash-next-ht43 no' "$work/state.seen" && grep -qx 'listed official no' "$work/state.seen" \
  && grep -qx 'flash-pull-ready no' "$work/state.seen" && grep -qx 'flash-pull-tokenizer no' "$work/state.seen"; } || { cat "$work/state.seen" >&2; fail "halos didn't tell the screen what is on disk and that nothing can be downloaded yet"; }
if [ "$rc" = 0 ] || grep -q 'flash-checkpoint pull\|flash-checkpoint use' "$work/log"; then cat "$work/out" "$work/log" >&2; fail "a listed checkpoint was taken before the first download"; fi
: > "$work/hstate/fetch-stamp"; mkdir -p "$work/models/flash/qwen3.8-flash-next/tokenizer"; echo '{}' > "$work/models/flash/qwen3.8-flash-next/tokenizer/tokenizer.json"
mkdir -p "$work/models/flash/Signal-3.8-Flash-Next-HGN-v2"; printf 'repo=Quat3rnion/Signal-3.8-Flash-Next-HGN-v2\nverified=pass\n' > "$work/models/flash/Signal-3.8-Flash-Next-HGN-v2/halos.info"
printf 'set HALOGEN_CTX 8192\nflash qwen3.8-flash-next-ht43\n' > "$work/cmds"; exec 8> "$work/locks/gpu.lock"; flock -n 8; run; exec 8>&-
grep -qx 'listed Signal-3.8-Flash-Next-HGN-v2 yes' "$work/state.seen" || { cat "$work/state.seen" >&2; fail "a listed checkpoint on disk wasn't marked so"; }
{ [ "$rc" = 75 ] && grep -q 'flash-checkpoint pull qwen3.8-flash-next-ht43' "$work/log"; } || { cat "$work/out" "$work/log" >&2; fail "the download didn't come before the GPU lock (exit $rc)"; }
grep -qx 'HALOGEN_CTX=8192' "$work/configs/halogen.env" && fail "the file was saved although the GPU lock was busy"
rm -rf "$work/models/flash/Signal-3.8-Flash-Next-HGN-v2"
printf 'flash qwen3.8-flash-next-ht43\n' > "$work/cmds"; run
[ "$rc" = 0 ] || { cat "$work/out" "$work/log" >&2; fail "settings with a listed checkpoint: exit $rc"; }
p="$(grep -n 'flash-checkpoint pull qwen3.8-flash-next-ht43' "$work/log" | head -n 1 | cut -d: -f1)"
u="$(grep -n 'flash-checkpoint use qwen3.8-flash-next-ht43' "$work/log" | head -n 1 | cut -d: -f1)"
{ [ -n "$p" ] && [ -n "$u" ] && [ "$p" -lt "$u" ]; } || { cat "$work/log" >&2; fail "the listed checkpoint wasn't downloaded before it was chosen"; }
f systemd-run 'echo "systemd-run $*" >> "$FAKE/log"; case "$*" in *"flash-checkpoint pull"*) exit 1 ;; *render-config*) echo "halogen-config: note from render" ;; esac'
cp "$work/configs/halogen.env" "$work/keep2"; printf 'set HALOGEN_CTX 9999\nflash qwen3.8-flash-next-ht43\n' > "$work/cmds"; run
if [ "$rc" != 1 ] || grep -q 'flash-checkpoint use qwen3.8-flash-next-ht43\|restart halogen.service' "$work/log"; then cat "$work/out" "$work/log" >&2; fail "a failed download still switched the checkpoint or restarted"; fi
cmp -s "$work/keep2" "$work/configs/halogen.env" || fail "a failed download still saved halogen.env"
f systemd-run 'echo "systemd-run $*" >> "$FAKE/log"; case "$*" in *"flash-checkpoint use bad"*) exit 1 ;; *render-config*) echo "halogen-config: note from render" ;; esac'
ok "settings downloads a listed checkpoint (only after the first download) before it saves, locks or switches, and changes nothing when the download fails"

printf 'set HALOGEN_CTX 1024\nrestart no\n' > "$work/cmds"; run
if grep -q 'restart halogen.service' "$work/log"; then fail "restart no restarted"; fi
grep -q 'next start' "$work/out" || fail "no hint to restart later"
printf 'set HALOGEN_CTX 2048\n' > "$work/cmds"; run --no-restart
if [ "$rc" != 0 ] || ! grep -q -- '--no-restart' "$work/log"; then fail "--no-restart wasn't passed to the screen"; fi
if grep -q 'restart halogen.service' "$work/log"; then fail "--no-restart restarted"; fi
grep -qx 'HALOGEN_CTX=2048' "$work/configs/halogen.env" || fail "--no-restart didn't save"
ok "it restarts only when asked, and --no-restart (setup) only saves"

cp "$work/configs/halogen.env" "$work/keep"
printf 'set HALOGEN_CTX 3000\nflash mine\n' > "$work/cmds"; FAKE_MEANWHILE=1 run
if [ "$rc" != 1 ] || ! grep -q 'changed while you were editing' "$work/out"; then cat "$work/out" >&2; fail "a file changed meanwhile was overwritten"; fi
grep -q 'HALOGEN_CTX=3000' "$work/configs/halogen.env" && fail "the edit replaced another's change"
if grep -q 'flash-checkpoint use\|restart halogen.service' "$work/log"; then cat "$work/log" >&2; fail "a refused save still switched the checkpoint or restarted"; fi
cp "$work/keep" "$work/configs/halogen.env"
: > "$work/cmds"; run
if [ "$rc" != 0 ] || ! grep -q 'Nothing changed' "$work/out"; then fail "no answer wasn't 'Nothing changed'"; fi
if grep -q 'restart halogen.service\|mktemp' "$work/log"; then fail "no answer still wrote or restarted"; fi
printf 'set HALOGEN_CTX 4000\nflash bad\n' > "$work/cmds"; run
[ "$rc" = 2 ] || [ "$rc" = 1 ] || fail "a refused command passed"
rc=0; "$ctl" settings < /dev/null > "$work/out" 2>&1 || rc=$?
if [ "$rc" != 1 ] || ! grep -q 'needs a terminal' "$work/out"; then fail "it ran without a terminal"; fi
: > "$work/log"; rc=0; HALOS_FAKE_UID=1000 script -qec "$HALOS_BIN settings" /dev/null > "$work/out" 2>&1 || rc=$?
if [ "$rc" != 1 ] || ! grep -q 'Run it with sudo' "$work/out" || grep -q '^tui ' "$work/log"; then cat "$work/out" >&2; fail "halos settings ran without root"; fi
rc=0; script -qec "$HALOS_BIN settings --bogus" /dev/null > "$work/out" 2>&1 || rc=$?
[ "$rc" = 2 ] || fail "an unknown option passed (exit $rc)"
# Not a plain file, or too large: refused before the screen opens.
mv "$work/configs/halogen.env" "$work/real.env"; ln -s /dev/zero "$work/configs/halogen.env"
printf 'set HALOGEN_CTX 1\n' > "$work/cmds"; run
if [ "$rc" != 1 ] || grep -q '^tui ' "$work/log"; then cat "$work/out" >&2; fail "a link to /dev/zero was read"; fi
rm "$work/configs/halogen.env"; head -c 1100000 /dev/zero | tr '\0' '#' > "$work/configs/halogen.env"; run
if [ "$rc" != 1 ] || ! grep -q 'larger than 1 MiB' "$work/out"; then cat "$work/out" >&2; fail "a huge halogen.env was taken"; fi
mv -f "$work/real.env" "$work/configs/halogen.env"
ok "a file changed meanwhile isn't overwritten (and nothing else changes then), a link or huge file is refused, no answer changes nothing, and it needs a terminal"

# --editor: root edits a private copy; the result goes back as halogen.
run --editor
if ! grep -qE "^nano $work/tmp/halos-settings\.[^/]*/env$" "$work/log"; then cat "$work/log" >&2; fail "the editor didn't open a private copy"; fi
if grep -q "nano $work/configs" "$work/log"; then fail "the editor opened halogen's file directly"; fi
grep -qx 'HALOGEN_KV_SLOTS=2' "$work/configs/halogen.env" || fail "the editor's change wasn't saved"
ok "--editor edits a private copy and writes it back as halogen"

