#!/bin/bash
# Builds `halos` for a laptop or desktop: the client-only build of the machine's console
# (`-tags halosclient`, src/console/client_main.go), which has only `halos remote ...` (enroll,
# machines, <machine> <action>; mTLS to port 8733) and `halos version`, none of the machine's
# root commands. It needs no root and no other file: copy it to ~/.local/bin or /usr/local/bin.
#
#   scripts/build-client.sh <out-dir> [<version>]
#
# Writes, for Linux on x86-64 and ARM64:
#   halos-client-<version>-linux-<arch>.tar.gz   halos, README, LICENSE and the licences of
#                                                every Go module linked in
#   halos-client-<version>.sha256                one sha256sum line per archive
# <version> defaults to the short commit. Static binaries (CGO off), built with the Go module pins
# in src/console/go.sum and never changing go.mod or go.sum. macOS and Windows aren't built: the
# machine-side code (netlink audit, Linux system calls) doesn't compile there yet.
set -euo pipefail
if [ $# -lt 1 ] || [ $# -gt 2 ]; then echo "usage: $0 <out-dir> [<version>]" >&2; exit 2; fi
root="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$1"
out="$(cd "$1" && pwd)"
version="${2:-$(git -C "$root" rev-parse --short=12 HEAD 2> /dev/null || echo unknown)}"
[[ "$version" =~ ^[A-Za-z0-9._+-]+$ ]] || { echo "version: letters, digits and . _ + - only" >&2; exit 2; }
command -v go > /dev/null || { echo "go isn't installed" >&2; exit 1; }
src="$root/src/console"
[ -f "$src/go.mod" ] || { echo "no src/console here: this branch has no halos console" >&2; exit 1; }

export CGO_ENABLED=0 GOFLAGS=-mod=readonly
work="$(mktemp -d)"
trap 'chmod -R u+w "$work" 2> /dev/null; rm -rf "$work"' EXIT
sums="$out/halos-client-$version.sha256"
: > "$sums"
for arch in amd64 arm64; do
  name="halos-client-$version-linux-$arch"
  d="$work/$name"
  mkdir -p "$d/licenses/modules"
  (cd "$src" && GOOS=linux GOARCH="$arch" go build -tags halosclient -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.clientVersion=$version" -o "$d/halos" .)
  # Statically linked, so it runs on any Linux of that architecture.
  if command -v file > /dev/null; then
    file "$d/halos" > "$work/file.txt"
    grep -q 'statically linked' "$work/file.txt" || { cat "$work/file.txt" >&2; echo "$name: not a static binary" >&2; exit 1; }
  fi
  # On a machine of the same architecture, run it as the user it is meant for: no root, no files.
  if [ "$(go env GOHOSTARCH)" = "$arch" ] && [ "$(go env GOHOSTOS)" = linux ]; then
    rc=0
    env -i PATH=/usr/bin:/bin HOME="$work/home" "$d/halos" remote > "$work/usage.txt" 2>&1 || rc=$?
    if [ "$rc" != 2 ] || ! grep -q 'halos remote enroll' "$work/usage.txt"; then
      cat "$work/usage.txt" >&2; echo "$name: halos remote doesn't answer with its usage (exit $rc)" >&2; exit 1
    fi
    # The client build: the machine's commands aren't there, and it knows its version.
    rc=0
    env -i PATH=/usr/bin:/bin HOME="$work/home" "$d/halos" status > "$work/usage.txt" 2>&1 || rc=$?
    if [ "$rc" != 2 ] || ! grep -q 'not in this build' "$work/usage.txt"; then
      cat "$work/usage.txt" >&2; echo "$name: not the client-only build (halos status: exit $rc)" >&2; exit 1
    fi
    # And the linker left out the machine's entry points (a build with symbols, checked only).
    (cd "$src" && go build -tags halosclient -trimpath -buildvcs=false -o "$work/halos-syms" .)
    go tool nm "$work/halos-syms" > "$work/syms.txt"
    if grep -E ' T main\.(asLoginMain|bootMain|daemonMain|readStep|writeStep|osMain|engineMain|newModel|recoveryMain|doMain|apiMain|mcpServe)$' "$work/syms.txt"; then
      echo "$name: the client build links machine entry points" >&2; exit 1
    fi
    grep -q ' T main\.remoteMain$' "$work/syms.txt" || { echo "$name: no remoteMain in the symbol table: the check above proves nothing" >&2; exit 1; }
    if [ "$(env -i PATH=/usr/bin:/bin "$d/halos" version)" != "halos laptop client $version" ]; then
      echo "$name: halos version doesn't say $version" >&2; exit 1
    fi
  fi
  # Licences: halOS's own, and every module the binary links, as the console stage records them.
  cp "$root/LICENSE" "$d/LICENSE"
  cp "$src/licenses/halogen-dashboard-LICENSE-MIT" "$d/licenses/"
  { echo "Go modules linked into halos (path, version), from src/console/go.sum."
    echo "Each module's licence file, where it has one, is under modules/<path>/."; echo; } > "$d/licenses/modules.txt"
  (cd "$src" && GOOS=linux GOARCH="$arch" go list -tags halosclient -deps -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' .) \
    | sort -u > "$work/mods.txt"
  while read -r m v dir; do
    echo "$m $v" >> "$d/licenses/modules.txt"
    find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \) | sort > "$work/lic.txt"
    if [ -s "$work/lic.txt" ]; then
      mkdir -p "$d/licenses/modules/$m"
      while read -r f; do cp "$f" "$d/licenses/modules/$m/"; done < "$work/lic.txt"
    fi
  done < "$work/mods.txt"
  # The Go that built it (src/console's go.mod may have made go download a newer one).
  gover="$(go version "$d/halos" | awk '{print $2}')"
  echo "go $gover (the standard library): go-LICENSE" >> "$d/licenses/modules.txt"
  cp "$(cd "$src" && go env GOROOT)/LICENSE" "$d/licenses/go-LICENSE"
  for m in charm.land/bubbletea/v2 charm.land/lipgloss/v2; do
    ls "$d/licenses/modules/$m/"* > /dev/null || { echo "no licence file for $m" >&2; exit 1; }
  done
  cat > "$d/README.txt" << EOF
halos $version, the laptop client of halOS (Linux, $arch)

Only the files attached to a release on https://github.com/n4berius/halos-flash/releases are
official. A file from a CI run of a pull request is not checked by anyone: don't use it.

It runs as yourself and needs no root. Install it for your user:

  install -D -m 0755 halos ~/.local/bin/halos

(~/.local/bin must be on your PATH; most Linux desktops add it when the folder exists.)

or for every user of this computer:

  sudo install -m 0755 halos /usr/local/bin/halos

Then, with a one-time code from the machine's console (Settings, "Remote access (devices)", "Invite a device"):

  halos remote enroll <machine's address>     (type the code when it asks)
  halos remote <machine> status
  halos version          (the release this client came from)

Your key and certificates stay in ~/.config/halos/hosts/<machine>/. Keep the key private.
docs/CLI.md ("Remote access from your laptop") says more.
EOF
  chmod -R a+rX,go-w "$d"
  tar -C "$work" --sort=name --owner=0 --group=0 --numeric-owner --mtime='2000-01-01 00:00Z' -cf - "$name" \
    | gzip -n -9 > "$out/$name.tar.gz"
  (cd "$out" && sha256sum "$name.tar.gz") >> "$sums"
  echo "built $out/$name.tar.gz"
done
cat "$sums"
