#!/bin/bash
# sudo halos settings: the console's Settings screen (halos console --settings) on a terminal,
# --editor (halogen.env through a private copy, written back as halogen), --state and --apply (the
# console's reads and saves, through halosd's settings-save), and --check-kinds (option-kinds
# against both editions). Fake runuser, systemctl, systemd-run, the editor and the console.
# shellcheck disable=SC2016 # The fake commands expand their variables when they run.
set -euo pipefail
# script(1) runs its command through $SHELL, else the user's login shell, which a service
# account such as a CI runner's may not have (nologin: "This account is currently not available").
export SHELL=/bin/bash
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
tmpl="$repo/variants/npu/usr/share/halogen/halogen.env.default"
allowed="$repo/variants/npu/usr/share/halogen/options.allowed"
catalog="$repo/files/usr/share/halogen/npu-models.list"
kinds="$repo/files/usr/share/halogen/option-kinds"
ok() { echo "ok: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
d="$work/t"; mkdir -p "$d"

# The checklist knows every NPU model the template turns on.
for id in $(sed -n 's/^HALOGEN_NPU_MODELS=//p' "$tmpl" | tr ',' ' '); do
  grep -q "^$id	" "$catalog" || fail "$id (in the template's NPU list) is missing from npu-models.list"
done
ok "npu-models.list has every model the template turns on"

# --- what each option takes (option-kinds, from Halogen's FLAGS.md)
# No line for an option neither edition allows (one left from an older Halogen).
cut -f1 "$repo"/variants/*/usr/share/halogen/options.allowed | sort -u > "$d/allowed-all"
grep -v '^#' "$kinds" | cut -f1 | sort > "$d/kinds-names"
[ -z "$(comm -23 "$d/kinds-names" "$d/allowed-all")" ] || fail "option-kinds names options no edition allows: $(comm -23 "$d/kinds-names" "$d/allowed-all" | tr '\n' ' ')"
[ -z "$(uniq -d "$d/kinds-names")" ] || fail "option-kinds names an option twice"

# shellcheck source=tests/halos-bin.sh
. "$repo/tests/halos-bin.sh"
halos_bin || exit 0
ctl="$HALOS_BIN"
for e in npu no-npu; do
  rc=0
  HALOGEN_ENV_TEMPLATE="$repo/variants/$e/usr/share/halogen/halogen.env.default" HALOGEN_ALLOWED_FILE="$repo/variants/$e/usr/share/halogen/options.allowed" \
    HALOGEN_OPTION_KINDS="$kinds" "$ctl" settings --check-kinds > "$d/out" 2>&1 || rc=$?
  [ "$rc" = 0 ] || { cat "$d/out" >&2; fail "option-kinds doesn't fit the $e edition"; }
done
# A broken file is found: a missing option, a preset outside its range, a form that doesn't
# compile, a line that can't be read.
grep -v '^HALOGEN_KV8	' "$kinds" > "$d/k1"
{ printf 'HALOGEN_KV_SLOTS\tint\t1..64\t1|128\tx\n'
  printf 'HALOGEN_PLD\tform\t([0-9]\t0\tx\n'
  printf 'HALOGEN_CTX\tint\t1-64\t\tx\n'; } >> "$d/k1"
rc=0
HALOGEN_ENV_TEMPLATE="$tmpl" HALOGEN_ALLOWED_FILE="$allowed" HALOGEN_OPTION_KINDS="$d/k1" "$ctl" settings --check-kinds > "$d/out" 2>&1 || rc=$?
if [ "$rc" != 1 ] || ! grep -q 'HALOGEN_KV8: no line' "$d/out" || ! grep -q 'preset 128 is above 64' "$d/out" \
  || ! grep -q '(HALOGEN_PLD)' "$d/out" || ! grep -q '(HALOGEN_CTX): a range is min..max' "$d/out"; then cat "$d/out" >&2; fail "--check-kinds missed a broken option-kinds"; fi
ok "option-kinds has a line for every option of both editions, its presets and halOS's values pass, and a broken file is found"

# --- sudo halos settings
mkdir -p "$work/bin" "$work/configs" "$work/models/flash/mine" "$work/locks" "$work/hstate"
export FAKE="$work"
f() { printf '#!/bin/bash\n%s\n' "$2" > "$work/bin/$1"; chmod +x "$work/bin/$1"; }
f id 'if [ "$1" = -u ] && [ $# = 1 ]; then echo 0; else exec /usr/bin/id "$@"; fi'
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3; exec "$@"'
f setpriv 'while [ $# -gt 0 ] && [ "$1" != env ]; do shift; done; [ $# -gt 0 ] && shift; a=(); for x in "$@"; do case "$x" in -i|PATH=*) ;; *) a+=("$x") ;; esac; done; exec env "${a[@]}"'
f systemctl 'echo "systemctl $*" >> "$FAKE/log"; case "$*" in *"is-active --quiet halogen.service"*) [ -z "${FAKE_INACTIVE:-}" ] ;; esac'
f systemd-run 'echo "systemd-run $*" >> "$FAKE/log"; case "$*" in *"flash-checkpoint use bad"*) exit 1 ;; *"render-config --preview"*) echo "flint-int4 flint ready" ;; *render-config*) echo "halogen-config: note from render" ;; esac'
# The editor; FAKE_MEANWHILE stands for another admin saving the file while it is open.
f nano 'echo "nano $*" >> "$FAKE/log"; echo "HALOGEN_KV_SLOTS=2" >> "$1"; [ -z "${FAKE_MEANWHILE:-}" ] || echo "# changed" >> "$FAKE/configs/halogen.env"'
f console 'echo "console $* SUDO_USER=${SUDO_USER:-}" >> "$FAKE/log"'
printf 'verified=pass\ndrafter=mine-drafter.hgn\nrepo=x\n' > "$work/models/flash/mine/halos.info"
mkdir -p "$work/models/preview/flint-int4" "$work/models/preview/half"
printf 'verified=pass\nmodel=flint\ncommit=3b93f9053b530488405ae9fca51d4900d6ce21f0\n' > "$work/models/preview/flint-int4/halos.info"
printf 'verified=pass\nmodel=inkling\ncommit=0000000000000000000000000000000000000000\n' > "$work/models/preview/half/halos.info"
export PATH="$work/bin:$PATH" HALOGEN_CONFIGS_DIR="$work/configs" HALOGEN_MODELS_DIR="$work/models" \
  HALOS_LOCK_DIR="$work/locks" HALOGEN_STATE_DIR="$work/hstate" HALOS_CONSOLE="$work/bin/console" \
  HALOGEN_ENV_TEMPLATE="$tmpl" HALOGEN_ALLOWED_FILE="$allowed" HALOGEN_NPU_CATALOG="$catalog" HALOGEN_OPTION_KINDS="$kinds" \
  HALOGEN_FLASH_CATALOG="$repo/files/usr/share/halogen/flash-catalog" HALOS_PREVIEW_CATALOG="$repo/files/usr/share/halogen/preview-catalog"
cp "$tmpl" "$work/configs/halogen.env"; chmod 0640 "$work/configs/halogen.env"
# halos's private copies go under TMPDIR, which must be empty again after every run.
mkdir -p "$work/tmp"
run() {
  : > "$work/log"; rc=0; TMPDIR="$work/tmp" script -qec "$ctl settings $*" /dev/null > "$work/out" 2>&1 || rc=$?
  [ -z "$(ls -A "$work/tmp")" ] || { ls -lR "$work/tmp" >&2; fail "the private copies were left behind (exit $rc)"; }
}

# On a terminal, the console opens on its Settings screen in halos's place; nothing else.
run
{ [ "$rc" = 0 ] && grep -qx 'console console --settings SUDO_USER=.*' "$work/log" && ! grep -q 'runuser\|systemd-run' "$work/log"; } \
  || { cat "$work/out" "$work/log" >&2; fail "settings didn't open the console's Settings screen (exit $rc)"; }
rc=0; "$ctl" settings < /dev/null > "$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q 'needs a terminal' "$work/out"; } || fail "it ran without a terminal"
: > "$work/log"; rc=0; HALOS_FAKE_UID=1000 script -qec "$HALOS_BIN settings" /dev/null > "$work/out" 2>&1 || rc=$?
if [ "$rc" != 1 ] || ! grep -q 'Run it with sudo' "$work/out" || grep -q '^console ' "$work/log"; then cat "$work/out" >&2; fail "halos settings ran without root"; fi
for bad in --bogus --no-restart "--editor --no-restart"; do
  rc=0; script -qec "$HALOS_BIN settings $bad" /dev/null > "$work/out" 2>&1 || rc=$?
  [ "$rc" = 2 ] || fail "settings $bad passed (exit $rc)"
done
ok "settings opens the console's Settings screen on a terminal, as root, and takes no other option"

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
assert st["preview"] == "flint-int4" and st["preview_ready"] is True and not st.get("preview_bad"), st
pulled = {p["name"]: p["there"] for p in st["previews"]}
assert pulled.get("flint-int4") is True and pulled.get("inkling-2-mini") is False, pulled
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
# During first-boot setup a restart would wait for setup and the first download: none then.
mkdir -p "$work/hstate"; : > "$work/hstate/setup-pending"
apply '{"env_sha256":"'"$(envsum)"'","set":{"HALOGEN_CTX":"8192"},"restart":true}'
rm -f "$work/hstate/setup-pending"
if [ "$rc" != 0 ] || grep -q 'restart halogen.service' "$work/log" || ! grep -q 'when setup ends' "$work/out"; then
  cat "$work/out" "$work/log" >&2; fail "--apply restarted Halogen during first-boot setup"
fi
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


# Saved settings through --apply: written and deleted as halogen, never through a link.
mkdir -p "$work/configs/profiles"; printf 'HALOGEN_CTX=1024\n' > "$work/configs/profiles/old.env"
apply '{"env_sha256":"'"$(envsum)"'","profile_save":["new-one"],"profile_delete":["old"]}'
{ [ "$rc" = 0 ] && [ ! -e "$work/configs/profiles/old.env" ] && [ -f "$work/configs/profiles/new-one.env" ] \
  && [ "$(stat -c %a "$work/configs/profiles/new-one.env")" = 640 ] && ! grep -q 'restart halogen.service' "$work/log"; } \
  || { cat "$work/out" >&2; ls -l "$work/configs/profiles" >&2; fail "--apply didn't save and delete saved settings (exit $rc)"; }
grep -q 'runuser -u halogen -- env -C / sh -c umask 027; t="$(mktemp "$1.XXXXXX").*profiles/new-one.env' "$work/log" \
  || { cat "$work/log" >&2; fail "saved settings weren't written as halogen"; }
rm -rf "$work/configs/profiles"; ln -s /tmp "$work/configs/profiles"
apply '{"env_sha256":"'"$(envsum)"'","profile_save":["x"]}'
{ [ "$rc" = 1 ] && [ ! -e /tmp/x.env ] && grep -q "isn't a folder" "$work/out"; } || { cat "$work/out" >&2; fail "saved settings went through a link (exit $rc)"; }
rm -f "$work/configs/profiles"
ok "--apply writes and deletes saved settings as halogen, never through a link"

# --editor: root edits a private copy; the result goes back as halogen.
run --editor
if ! grep -qE "^nano $work/tmp/halos-settings\.[^/]*/env$" "$work/log"; then cat "$work/log" >&2; fail "the editor didn't open a private copy"; fi
if grep -q "nano $work/configs" "$work/log"; then fail "the editor opened halogen's file directly"; fi
grep -qx 'HALOGEN_KV_SLOTS=2' "$work/configs/halogen.env" || fail "the editor's change wasn't saved"
grep -q 'runuser -u halogen -- env -C / sh -c umask 027; t="$(mktemp' "$work/log" || fail "halogen.env wasn't written as halogen"
[ "$(stat -c %a "$work/configs/halogen.env")" = 640 ] || fail "halogen.env lost its 0640 mode"
cp "$work/configs/halogen.env" "$work/keep"
FAKE_MEANWHILE=1 run --editor
if [ "$rc" != 1 ] || ! grep -q 'changed while you were editing' "$work/out"; then cat "$work/out" >&2; fail "a file changed meanwhile was overwritten"; fi
[ "$(grep -c 'HALOGEN_KV_SLOTS=2' "$work/configs/halogen.env")" = 1 ] || fail "the edit replaced another's change"
cp "$work/keep" "$work/configs/halogen.env"
# Not a plain file, or too large: refused before the editor opens.
mv "$work/configs/halogen.env" "$work/real.env"; ln -s /dev/zero "$work/configs/halogen.env"
run --editor
if [ "$rc" != 1 ] || grep -q '^nano ' "$work/log"; then cat "$work/out" >&2; fail "a link to /dev/zero was read"; fi
rm "$work/configs/halogen.env"; head -c 1100000 /dev/zero | tr '\0' '#' > "$work/configs/halogen.env"; run --editor
if [ "$rc" != 1 ] || ! grep -q 'larger than 1 MiB' "$work/out"; then cat "$work/out" >&2; fail "a huge halogen.env was taken"; fi
mv -f "$work/real.env" "$work/configs/halogen.env"
rc=0; "$ctl" settings --editor < /dev/null > "$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q 'needs a terminal' "$work/out"; } || fail "--editor ran without a terminal"
ok "--editor edits a private copy and writes it back as halogen, never over another's change, a link or a huge file"

# TERM or HUP while halogen.env is read for the editor: halos ends there, 128+n, and its private
# copies go (bash's EXIT trap did the same).
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3
  case "$*" in *"head -c"*) echo "$PPID" > "$FAKE/halos.pid"; sleep 5 ;; esac; exec "$@"'
for sig in TERM HUP; do
  rm -f "$work/halos.pid"; : > "$work/log"; rc=0
  TMPDIR="$work/tmp" script -qec "$ctl settings --editor" /dev/null > "$work/out" 2>&1 & sp=$!
  for _ in $(seq 50); do [ -s "$work/halos.pid" ] && break; sleep 0.1; done
  [ -s "$work/halos.pid" ] || fail "the slow read never started"
  # timeout (the read's own limit) is the runuser's parent: halos is its parent.
  hp="$(ps -o ppid= "$(cat "$work/halos.pid")" | tr -d ' ')"
  kill -"$sig" "$hp"; wait "$sp" || rc=$?
  { [ "$rc" = "$((128 + $(kill -l "$sig")))" ] && ! grep -q '^nano ' "$work/log"; } || { cat "$work/out" "$work/log" >&2; fail "$sig while reading didn't end halos (exit $rc)"; }
  [ -z "$(ls -A "$work/tmp")" ] || { ls -lR "$work/tmp" >&2; fail "$sig left the private copies behind"; }
done
f runuser 'echo "runuser $*" >> "$FAKE/log"; [ "$1 $2 $3" = "-u halogen --" ] || exit 9; shift 3; exec "$@"'
ok "TERM or HUP while halogen.env is read ends halos and removes its private copy"
