#!/bin/bash
# Tab completion for halos and halogen-enroll-tpm: every command the tools take
# is offered, and the arguments after it; a folder name never runs as a command.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
dir="$repo/files/usr/share/bash-completion/completions"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
fail() { echo "$*" >&2; exit 1; }
# Complete the line as typed (the last word may be partial) and print the offers, one per line.
offers() {
  local fn="$1"; shift
  COMP_WORDS=("$@"); COMP_CWORD=$(( $# - 1 )); COMPREPLY=()
  "$fn"
  [ "${#COMPREPLY[@]}" = 0 ] || printf '%s\n' "${COMPREPLY[@]}" | sort
}
expect() { local want="$1"; shift; [ "$(offers "$@" | tr '\n' ' ')" = "${want:+$want }" ] || fail "'${*:2}' offered '$(offers "$@" | tr '\n' ' ')', not '$want'"; }
# A halos command's subcommands (the cases of flashCmd in flashcmd.go, modelCmd
# in modelcmd.go).
sub_labels() {
  sed -n "/^func (r \\*osRun) $1Cmd(/,/^}/s/^\\tcase \\(.*\\):\$/\\1/p" "$repo/src/console/$1cmd.go" | tr -d '" ' | tr ',' '\n' | sort -u
}
check_offered() {
  local what="$1" min="$2" got="$3" n=0 c
  while IFS= read -r c; do
    [ -n "$c" ] || continue; n=$((n + 1))
    grep -qx -- "$c" <<< "$got" || fail "$what $c is not offered"
  done
  [ "$n" -ge "$min" ] || fail "only $n commands of $what were found; did the test stop reading the tool?"
}

# shellcheck source=/dev/null
. "$dir/halos"
# The top-level commands are checked against halos's own list by the Go test
# TestCompletionTopLevel; here each subcommand list read from the Go source.
for sub in flash model preview; do
  check_offered "halos $sub" 3 "$(offers _halos halos "$sub" '')" < <(sub_labels "$sub")
done
# And the other way: every word offered is a subcommand it takes.
for sub in flash model preview; do
  sub_labels "$sub" > "$work/real"
  while IFS= read -r w; do
    grep -qx -- "$w" "$work/real" || fail "halos $sub completion offers '$w', which it doesn't take"
  done < <(offers _halos halos "$sub" '')
done
echo "ok: every subcommand of halos flash, model and preview is offered, and nothing else"

expect "flash" _halos halos fl
expect "--quick tools" _halos halos bench ''
expect "--quick" _halos halos bench tools ''
sed "s|local models=/srv/models names=/run/halos/model-names|local models=$work names=$work/none|" "$dir/halos" > "$work/c"
grep -q "local models=$work names=" "$work/c" || fail "the test couldn't point completion at its folder"
# Names a container could create: run in $work, they would leave pwned files there.
mkdir -p "$work/flash/mine" "$work/flash/.check" "$work/LFM/LFM3-1.7B" "$work/flash/\$(touch\${IFS}pwned)" \
  "$work/LFM/\`touch pwned2\`" "$work/flash/a b" "$work/flash/"$'a\nofficial'
[ -d "$work/flash/\$(touch\${IFS}pwned)" ] || fail "the test couldn't make its crafted folder"
# shellcheck source=/dev/null
. "$work/c"
cd "$work"
offers _halos halos flash use '' > /dev/null; offers _halos halos model remove '' > /dev/null
if [ -e "$work/pwned" ] || [ -e "$work/pwned2" ]; then fail "a folder name ran as a command during completion"; fi
expect "27b 35b-a3b auto flash-next halogen-qwen3.8-flash-next mine official" _halos halos flash use ''
expect "mine" _halos halos flash check ''
expect "mine" _halos halos flash remove m
expect "LFM3-1.7B" _halos halos model remove ''
expect "--yes" _halos halos flash check mine ''
expect "" _halos halos flash pull x --revision ''
mkdir -p "$work/custom/OvisOCR3"; : > "$work/flash/mine/their-drafter.hgn"; : > "$work/flash/mine/model.hgn"
expect "LFM3-1.7B OvisOCR3" _halos halos model pull x --as ''
expect "mine" _halos halos flash pull x --as m
expect "off official official-r2 their-drafter.hgn" _halos halos flash drafter mine ''
echo "ok: halos offers options and the plain names of your own checkpoints; a crafted folder name never runs"
# halOS's list of Flash checkpoints completes for flash pull and flash use; only plain names.
cp "$repo/files/usr/share/halogen/flash-catalog" "$work/catalog"
# shellcheck disable=SC2016 # meant literally
printf '%s\t%s\n' '$(touch${IFS}pwned3)' x 'Signal-3.8-Fake' x >> "$work/catalog"
sed "s|catalog=/usr/share/halogen/flash-catalog|catalog=$work/catalog|" "$work/c" > "$work/c3"
# shellcheck source=/dev/null
. "$work/c3"
expect "Signal-3.8-Fake Signal-3.8-Flash-Next-HGN-v2 Signal-3.8-Flash-Next-HGN-v2-abliterated" _halos halos flash pull Sig
expect "qwen3.8-27b qwen3.8-flash-next-ht43" _halos halos flash use qwen3.8
expect "27b" _halos halos flash pull 27
[ ! -e "$work/pwned3" ] || fail "a name in the list ran as a command during completion"
# shellcheck source=/dev/null
. "$work/c"
echo "ok: flash pull and flash use offer the names in halOS's list of checkpoints"

# Under sudo, completion runs as you and can't read /srv/models: the names come from the list
# root's model-names writes, built here from the same folders (setpriv stands in as a pass-through).
mkdir -p "$work/bin" "$work/LFM/"$'LFM3\nflash evil' "$work/flash/.convert/bigone" "$work/flash/.check"
# shellcheck disable=SC2016 # expanded when the fake runs
printf '#!/bin/bash\n[ "$1 $2 $3 $4" = "--reuid=970 --regid=970 --clear-groups --" ] || exit 9\nshift 4; exec "$@"\n' > "$work/bin/setpriv"
chmod +x "$work/bin/setpriv"
PATH="$work/bin:$PATH" HALOGEN_MODELS_DIR="$work" HALOS_NAMES_GROUP="$(id -gn)" "$repo/files/usr/libexec/halogen/model-names" "$work/names"
for l in "flash mine" "drafter mine their-drafter.hgn" "convert bigone" "own LFM LFM3-1.7B" "own custom OvisOCR3"; do
  grep -qxF -- "$l" "$work/names" || { cat "$work/names" >&2; fail "model-names didn't list '$l'"; }
done
if grep -vE '^(flash|convert) [A-Za-z0-9][A-Za-z0-9._-]*$|^(own [A-Za-z]+|drafter [A-Za-z0-9][A-Za-z0-9._-]*) [A-Za-z0-9][A-Za-z0-9._-]*$' "$work/names"; then
  fail "model-names wrote a line that isn't a plain name"
fi
if grep -qx 'own LFM LFM3' "$work/names"; then fail "a folder name with a line break became a name"; fi
[ "$(stat -c %a "$work/names")" = 640 ] || fail "the names list isn't 0640"
cp -p "$work/names" "$work/names.before"; sleep 1
PATH="$work/bin:$PATH" HALOGEN_MODELS_DIR="$work" HALOS_NAMES_GROUP="$(id -gn)" "$repo/files/usr/libexec/halogen/model-names" "$work/names"
[ "$work/names" -ot "$work/names.before" ] || [ ! "$work/names" -nt "$work/names.before" ] || fail "model-names rewrote an unchanged list"
# A flooded folder is cut before root's loop, and a link at flash is never followed to .convert.
mkdir -p "$work/flood/flash/.convert" "$work/flood/elsewhere/.convert/secret" "$work/flood/custom" "$work/flood/decider/keep"
(cd "$work/flood/custom" && mkdir $(seq -f 'm%g' 1 6000))
mv "$work/flood/flash" "$work/flood/flash.real"; ln -s elsewhere "$work/flood/flash"
PATH="$work/bin:$PATH" HALOGEN_MODELS_DIR="$work/flood" HALOS_NAMES_GROUP="$(id -gn)" "$repo/files/usr/libexec/halogen/model-names" "$work/flood.names"
if grep -q secret "$work/flood.names"; then fail "model-names followed a link at flash"; fi
n="$(grep -c '^own custom ' "$work/flood.names")"; [ "$n" -le 1000 ] || fail "model-names kept $n names from one folder"
grep -qx 'own decider keep' "$work/flood.names" || fail "a flood in one folder pushed out another's names"
sed "s|local models=/srv/models names=/run/halos/model-names|local models=$work/unreadable names=$work/names|" "$dir/halos" > "$work/c2"
# A crafted line in the list (the folders are halogen's) still never runs.
# shellcheck disable=SC2016 # meant literally
printf '%s\n' 'flash $(touch${IFS}pwned4)' 'own custom `touch pwned5`' >> "$work/names"
# shellcheck source=/dev/null
. "$work/c2"
expect "27b 35b-a3b auto flash-next halogen-qwen3.8-flash-next mine official" _halos halos flash use ''
expect "bigone" _halos halos flash convert-stop ''
expect "LFM3-1.7B OvisOCR3" _halos halos model remove ''
expect "OvisOCR3" _halos halos model pull x --as O
expect "off official official-r2 their-drafter.hgn" _halos halos flash drafter mine ''
expect "off official official-r2" _halos halos flash drafter other ''
if [ -e "$work/pwned4" ] || [ -e "$work/pwned5" ]; then fail "a listed name ran as a command during completion"; fi
echo "ok: under sudo the names come from root's list, which keeps only plain names"

expect "alpha edge kernel-next stable" _halos halos switch ''
expect "--reboot --to --yes" _halos halos rollback ''
expect "" _halos halos rollback --to ''
expect "--check --reboot --yes" _halos halos upgrade ''
expect "balanced low-power performance" _halos halos power ''
expect "" _halos halos power balanced ''
echo "ok: halos offers channels and each command's options"
# shellcheck source=/dev/null
. "$dir/halogen-enroll-tpm"
# shellcheck disable=SC2016 # the $(...) is the crafted name, meant literally
lsblk() { printf '%s\n' '/dev/nvme0n1p3 crypto_LUKS' '/dev/nvme0n1p2 xfs' '/dev/$(touch${IFS}pwned3) crypto_LUKS'; }
expect "/dev/nvme0n1p3" _halogen_enroll_tpm halogen-enroll-tpm ''
expect "" _halogen_enroll_tpm halogen-enroll-tpm /dev/sd
if [ -e "$work/pwned3" ]; then fail "a device name ran as a command during completion"; fi
echo "ok: halogen-enroll-tpm offers LUKS devices only, matched by hand"
