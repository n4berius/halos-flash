#!/bin/bash
# Build the helper programs the OS image carries (Containerfile.helpers: bf16-to-hgn,
# halogen-dashboard with dashboard-nodump, Caddy, tool-eval-bench) into <dir>/tree, for scripts/build.sh (#122).
# A local build.sh without HALOS_HELPERS runs this itself, so nothing changes for it. CI builds
# each helper in a job of its own (--part) and merges the parts (--merge) before the image jobs.
# <dir>/inputs records what the tree was built from: the base image by digest and its version label (the OS image is
# built on that same base, so the helpers' libstdc++, libgomp and glibc are the image's), the
# pinned upstream commits and a hash of halOS's own sources for them. build.sh refuses a folder
# whose inputs differ from its checkout's.
# Usage: scripts/build-helpers.sh <dir>          build into <dir> (missing or empty)
#        scripts/build-helpers.sh --part <name> <dir>   build one helper (--parts lists them)
#        scripts/build-helpers.sh --merge <dir> <part dir>...   put every part together into <dir>
#        scripts/build-helpers.sh --parts        print the helpers' names, one per line
#        scripts/build-helpers.sh --check <dir>  exit 1 unless <dir> matches this checkout
#        scripts/build-helpers.sh --resolve      print the base by digest and its version label
# HALOS_BASE=<repository@sha256:...>: build on that base, as --resolve printed it, instead of
# resolving the tag again (CI resolves it once per run, so every part, image and installer share it).
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source=versions.env
. ./versions.env

# The files every helper must have (paths in the tree, as the Containerfile copies them).
TREE_FILES="bf16-to-hgn/bf16-to-hgn bf16-to-hgn/licenses/LICENSE-MIT bf16-to-hgn/licenses/LICENSE-APACHE
bf16-to-hgn/licenses/native/LICENSE bf16-to-hgn/licenses/native/NOTICE dashboard/halogen-dashboard
dashboard/dashboard-nodump.so dashboard/licenses/crates.txt caddy/caddy caddy/licenses/modules.txt
caddy/licenses/go-LICENSE bf16-to-hgn/toolchain.txt dashboard/toolchain.txt caddy/toolchain.txt
tool-eval-bench/tool_eval_bench/cli/bench.py tool-eval-bench/tool_eval_bench/_version.py
tool-eval-bench/licenses/LICENSE tool-eval-bench/toolchain.txt console/halos console/halos-auth console/licenses/modules.txt
console/licenses/go-LICENSE console/toolchain.txt"
# The helpers, each a stage out-<name> of Containerfile.helpers whose files are all under <name>/.
PARTS="bf16-to-hgn dashboard caddy tool-eval-bench console"

inputs() { # $1: the base image by digest, $2: its version label
  local sums
  sums="$(find Containerfile.helpers src/caddy src/console src/dashboard-nodump.c -type f -print0 | LC_ALL=C sort -z \
    | xargs -0 sha256sum | sha256sum)"
  echo "image=$FEDORA_BOOTC_IMAGE"
  echo "base=$1"
  echo "base_version=$2"
  echo "bf16_to_hgn=$BF16_TO_HGN_COMMIT"
  echo "halogen_dashboard=$HALOGEN_DASHBOARD_COMMIT"
  echo "tool_eval_bench=$TOOL_EVAL_BENCH_COMMIT $TOOL_EVAL_BENCH_VERSION"
  echo "sources=${sums%% *}"
}

# The base's repository without tag or digest (a registry's :port stays). containers/image
# refuses a reference with both a tag and a digest, so a pinned digest is asked for as
# repository@digest (#121).
BASE_REPO="${FEDORA_BOOTC_IMAGE%@*}"
case "${BASE_REPO##*/}" in *:*) BASE_REPO="${BASE_REPO%:*}" ;; esac
BASE_ASK="$FEDORA_BOOTC_IMAGE"
case "$FEDORA_BOOTC_IMAGE" in *@*) BASE_ASK="$BASE_REPO@${FEDORA_BOOTC_IMAGE##*@}" ;; esac

check_inputs() { # $1: dir
  local dir="$1" base version
  [ -f "$dir/inputs" ] || { echo "$dir has no inputs file: build it with scripts/build-helpers.sh" >&2; return 1; }
  base="$(sed -n 's/^base=//p' "$dir/inputs")"
  version="$(sed -n 's/^base_version=//p' "$dir/inputs")"
  if ! [[ "$base" =~ ^.+@sha256:[0-9a-f]{64}$ ]] || [ "${base%@*}" != "$BASE_REPO" ]; then
    echo "$dir/inputs names an unexpected base: $base" >&2; return 1
  fi
  case "$BASE_ASK" in
    *@*) [ "$base" = "$BASE_ASK" ] || { echo "$dir was built on $base, not the pinned $BASE_ASK" >&2; return 1; } ;;
  esac
  [[ "$version" =~ ^[A-Za-z0-9._+-]+$ ]] || { echo "$dir/inputs has a bad base_version: $version" >&2; return 1; }
  if ! diff <(inputs "$base" "$version") "$dir/inputs" >&2; then
    echo "$dir was built from other inputs than this checkout's (above: < this checkout, > the folder)" >&2
    return 1
  fi
}

check_files() { # $1: dir, $2: only the files under this folder (a part), else every file
  local dir="$1" f
  for f in $TREE_FILES; do
    [ -z "${2:-}" ] || [ "${f%%/*}" = "$2" ] || continue
    if [ -L "$dir/tree/$f" ] || [ ! -f "$dir/tree/$f" ] || [ ! -s "$dir/tree/$f" ]; then
      echo "$dir/tree/$f is missing" >&2; return 1
    fi
  done
}

check() { # $1: dir
  check_inputs "$1" && check_files "$1"
}

is_part() { # $1: name
  local p
  for p in $PARTS; do [ "$p" != "$1" ] || return 0; done
  return 1
}

# --merge: every part from the same inputs (so the same base), each only its own folder, all there.
merge() { # $1: dir, then the part folders
  local dir="$1" part name seen=" " first=""
  shift
  [ "$#" -gt 0 ] || { echo "usage: $0 --merge <dir> <part dir>..." >&2; exit 2; }
  mkdir -p "$dir"
  [ -z "$(ls -A "$dir")" ] || { echo "$dir is not empty" >&2; exit 1; }
  mkdir "$dir/tree"
  for part in "$@"; do
    check_inputs "$part" || exit 1
    if [ -z "$first" ]; then first="$part"
    elif ! cmp -s "$first/inputs" "$part/inputs"; then
      echo "$part was built from other inputs than $first" >&2; diff "$first/inputs" "$part/inputs" >&2 || true; exit 1
    fi
    # Exactly one top folder, a helper's name, not seen before, and nothing but plain files and folders.
    name="$(ls -A "$part/tree")"
    is_part "$name" || { echo "$part/tree holds ${name:-nothing}, not one helper's folder" >&2; exit 1; }
    case "$seen" in *" $name "*) echo "$name is given twice" >&2; exit 1 ;; esac
    seen="$seen$name "
    if [ -n "$(find "$part/tree" ! -type f ! -type d -print -quit)" ]; then
      echo "$part/tree holds something that is neither a file nor a folder" >&2; exit 1
    fi
    # No setuid, setgid or sticky bits, nothing group- or world-writable, no hard links: the OS
    # image copies these modes as they are (security audit of #206).
    if [ -n "$(find "$part/tree" \( -perm /7022 -o \( -type f -links +1 \) \) -print -quit)" ]; then
      echo "$part/tree holds a file with a special or writable mode, or a hard link" >&2; exit 1
    fi
    check_files "$part" "$name" || exit 1
    cp -a "$part/tree/$name" "$dir/tree/$name"
  done
  for name in $PARTS; do
    case "$seen" in *" $name "*) ;; *) echo "no part for $name" >&2; exit 1 ;; esac
  done
  cp "$first/inputs" "$dir/inputs"
  check "$dir"
  echo "Merged the helpers into $dir"
  cat "$dir/inputs"
}

# Fedora's base is a moving tag (#121): it is resolved once to the digest the helpers and every
# image built from them use, so they share one base even if the tag moves during the run.
# A digest in versions.env (repository@sha256:...) rebuilds on that exact base.
resolve() { # $1: what to ask for; sets base and version
  local ask="$1" digest=""
  version=""
  read -r digest version < <(skopeo inspect --retry-times 3 \
    --format '{{.Digest}} {{index .Labels "org.opencontainers.image.version"}}' "docker://$ask") || true
  [[ "${digest:-}" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no digest for $ask: ${digest:-}" >&2; exit 1; }
  case "$ask" in
    *@*) [ "${ask##*@}" = "$digest" ] || { echo "$ask answered with $digest" >&2; exit 1; } ;;
  esac
  [[ "${version:-}" =~ ^[A-Za-z0-9._+-]+$ ]] || version=unknown
  base="$BASE_REPO@$digest"
}

TARGET=helpers
case "${1:-}" in
  --check)
    [ "$#" = 2 ] || { echo "usage: $0 --check <dir>" >&2; exit 2; }
    check "$2"
    exit ;;
  --resolve)
    [ "$#" = 1 ] || { echo "usage: $0 --resolve" >&2; exit 2; }
    resolve "$BASE_ASK"
    echo "$base $version"
    exit ;;
  --parts)
    [ "$#" = 1 ] || { echo "usage: $0 --parts" >&2; exit 2; }
    # shellcheck disable=SC2086 # one name per line
    printf '%s\n' $PARTS
    exit ;;
  --merge)
    shift
    merge "$@"
    exit ;;
  --part)
    [ "$#" = 3 ] || { echo "usage: $0 --part <name> <dir>" >&2; exit 2; }
    is_part "$2" || { echo "unknown helper: $2 (one of: $PARTS)" >&2; exit 2; }
    PART="$2"; TARGET="out-$2"
    shift 2 ;;
esac
[ "$#" = 1 ] || { echo "usage: $0 <dir> | --part <name> <dir> | --merge <dir> <part dir>... | --parts | --check <dir> | --resolve" >&2; exit 2; }
DIR="$1"
mkdir -p "$DIR"
[ -z "$(ls -A "$DIR")" ] || { echo "$DIR is not empty" >&2; exit 1; }

if [ -n "${HALOS_BASE:-}" ]; then
  # Already resolved (--resolve): only the same repository by digest, and a pinned digest only as itself.
  if ! [[ "$HALOS_BASE" =~ ^.+@sha256:[0-9a-f]{64}$ ]] || [ "${HALOS_BASE%@*}" != "$BASE_REPO" ]; then
    echo "HALOS_BASE names an unexpected base: $HALOS_BASE" >&2; exit 1
  fi
  case "$BASE_ASK" in
    *@*) [ "$HALOS_BASE" = "$BASE_ASK" ] || { echo "HALOS_BASE $HALOS_BASE isn't the pinned $BASE_ASK" >&2; exit 1; } ;;
  esac
  resolve "$HALOS_BASE"
else
  resolve "$BASE_ASK"
fi
echo "Building ${PART:-the helpers} on $FEDORA_BOOTC_IMAGE ($base, version $version)"

# --jobs 4: the four helper stages don't depend on each other, so they build side by side. With
# --target out-<name>, only that helper's stage is built (buildah skips the stages it doesn't use).
podman build --pull=newer --jobs 4 -f Containerfile.helpers --target "$TARGET" \
  --build-arg "FEDORA_BOOTC_IMAGE=$base" \
  --build-arg "BF16_TO_HGN_COMMIT=$BF16_TO_HGN_COMMIT" \
  --build-arg "HALOGEN_DASHBOARD_COMMIT=$HALOGEN_DASHBOARD_COMMIT" \
  --build-arg "TOOL_EVAL_BENCH_COMMIT=$TOOL_EVAL_BENCH_COMMIT" \
  --build-arg "TOOL_EVAL_BENCH_VERSION=$TOOL_EVAL_BENCH_VERSION" \
  --output "type=local,dest=$DIR/tree" \
  .
inputs "$base" "$version" > "$DIR/inputs"
if [ -n "${PART:-}" ]; then
  check_inputs "$DIR"
  [ "$(ls -A "$DIR/tree")" = "$PART" ] || { echo "$DIR/tree holds more than $PART/" >&2; exit 1; }
  check_files "$DIR" "$PART"
else
  check "$DIR"
fi
echo "Built ${PART:-the helpers} into $DIR"
cat "$DIR/inputs"
