#!/bin/bash
# The parts of CI that differ between GitHub's own runners and the owner's self-hosted runner.
# On GitHub's runners (RUNNER_ENVIRONMENT=github-hosted) each job gets a fresh machine, so a job
# may install packages and delete what it doesn't need. A self-hosted runner keeps its machine
# between jobs, so jobs there install and delete nothing on it: they check that the one-time
# setup (scripts/runner-setup.sh, docs/RUNNER.md) was done, and clean up after themselves, so no
# image, container, login or root-owned file passes to the next run (no cross-run caches, #122).
#
# Usage: scripts/ci-runner.sh free-disk   delete preinstalled SDKs (GitHub's runners only)
#        scripts/ci-runner.sh vm-tools    the install test's tools: install them, or check them
#        scripts/ci-runner.sh cleanup     after a job on a self-hosted runner (no-op on GitHub's)
#        scripts/ci-runner.sh start       before a job on a self-hosted runner: cleanup, then the
#                                         job's environment for podman and skopeo
set -euo pipefail

# Only a runner that says it is GitHub's own installs or deletes anything; unset counts as self-hosted.
hosted() { [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ]; }

# Ubuntu packages the VM install test needs (tests/iso-install.sh, tests/iso-boot.sh).
VM_PACKAGES=(qemu-system-x86 qemu-utils ovmf tesseract-ocr genisoimage swtpm swtpm-tools squashfs-tools tang jose)

case "${1:-}" in
  free-disk)
    if hosted; then sudo rm -rf /usr/local/lib/android /usr/share/dotnet /opt/ghc
    else echo "self-hosted runner: nothing deleted"; fi
    ;;
  vm-tools)
    if hosted; then
      sudo apt-get update -q
      sudo apt-get install -yq "${VM_PACKAGES[@]}"
      # The AppArmor profile Ubuntu ships for swtpm only allows the paths libvirt uses.
      if [ -e /etc/apparmor.d/usr.bin.swtpm ]; then sudo apparmor_parser -R /etc/apparmor.d/usr.bin.swtpm || true; fi
      sudo chmod 666 /dev/kvm
      exit 0
    fi
    # Packages are named differently per system (scripts/runner-setup.sh), so check the programs.
    missing=()
    for c in qemu-system-x86_64 qemu-img tesseract genisoimage swtpm swtpm_setup mksquashfs jose script skopeo podman; do
      command -v "$c" > /dev/null || missing+=("$c")
    done
    [ -x /usr/libexec/tangd ] || [ -x /usr/lib/x86_64-linux-gnu/tangd ] || command -v tangd > /dev/null || missing+=(tangd)
    # shellcheck source=tests/ovmf.sh
    ( . "$(dirname "$0")/../tests/ovmf.sh"; ovmf_setup /dev/null ) > /dev/null 2>&1 || missing+=("UEFI firmware (ovmf or edk2-ovmf)")
    # Fedora ships QEMU's display devices as modules of their own (qemu-device-display-virtio-vga).
    # (Read whole first: grep -q under pipefail can kill qemu with SIGPIPE and read as missing.)
    if command -v qemu-system-x86_64 > /dev/null; then
      devs="$(qemu-system-x86_64 -device help 2> /dev/null || true)"
      grep -q '"virtio-vga"' <<< "$devs" || missing+=("QEMU's virtio-vga device (Fedora: qemu-device-display-virtio-vga)")
    fi
    bad=0
    if [ "${#missing[@]}" -gt 0 ]; then
      echo "::error::the runner lacks: ${missing[*]}"; bad=1
    fi
    if [ ! -r /dev/kvm ] || [ ! -w /dev/kvm ]; then
      echo "::error::the runner's user ($(id -un)) can't use /dev/kvm (add it to the kvm group, then restart the runner)"; bad=1
    fi
    if ! sudo -n true 2> /dev/null; then
      echo "::error::the runner's user ($(id -un)) needs sudo without a password"; bad=1
    fi
    if [ -e /etc/apparmor.d/usr.bin.swtpm ] && [ ! -e /etc/apparmor.d/disable/usr.bin.swtpm ]; then
      echo "::warning::AppArmor's swtpm profile is on; if the VM test can't start swtpm, run scripts/runner-setup.sh"
    fi
    [ "$bad" = 0 ] || { echo "Run scripts/runner-setup.sh on the runner once (docs/RUNNER.md)." >&2; exit 1; }
    echo "self-hosted runner: the install test's tools are there"
    ;;
  start)
    hosted && { echo "GitHub's runner: nothing to do"; exit 0; }
    REGISTRY_AUTH_FILE="${RUNNER_TEMP:-/tmp}/registry-auth.json" "$0" cleanup
    rt="/run/user/$(id -u)"
    # Rootless podman records the folder its storage was made in. When the runner user's home
    # moves (odin's runner moved from /srv/runner to /srv/runners/github, December 2026), every
    # podman call then fails with "database configuration mismatch", deep inside a build. Say so
    # here, with the fix: the runner user's storage must be made again, once, by the owner.
    if [ -z "${XDG_RUNTIME_DIR:-}" ] && [ -d "$rt" ]; then export XDG_RUNTIME_DIR="$rt"; fi
    if ! out="$(podman info --format '{{.Store.GraphRoot}}' 2>&1)"; then
      echo "::error::rootless podman doesn't work for $(id -un): $(tail -n 1 <<< "$out")"
      if grep -q 'database configuration mismatch' <<< "$out"; then
        echo "::error::its storage was made in another folder (the runner's home moved): reset it once on the runner, docs/RUNNER.md, \"Move the runner\""
      fi
      exit 1
    fi
    # Large temporary files (Podman's and skopeo's image copies, buildah's cache mounts) go to
    # $TMPDIR, else /var/tmp, which may be a small volume of its own (odin: 8 GB, too small for
    # several builds at once). Give them a folder in this job's own temporary folder, on the
    # runner's disk, which the runner deletes after the job. runner-setup.sh lets sudo keep
    # TMPDIR, so root's builds use it too.
    tmp="${RUNNER_TEMP:-}/tmp"
    if [ -n "${RUNNER_TEMP:-}" ] && mkdir -p "$tmp"; then
      kept="$(TMPDIR="$tmp" sudo -n sh -c 'echo "${TMPDIR:-}"' 2> /dev/null || true)"
      if [ "$kept" != "$tmp" ]; then
        echo "::error::sudo doesn't keep TMPDIR, so root's image copies would fill /var/tmp: run scripts/runner-setup.sh on the runner again (docs/RUNNER.md)"
        exit 1
      fi
      [ -z "${GITHUB_ENV:-}" ] || echo "TMPDIR=$tmp" >> "$GITHUB_ENV"
    fi
    # The runner is a service with no login session, so XDG_RUNTIME_DIR is unset and podman and
    # skopeo look for registry logins in /run/containers/<uid>, which they can't read. Give the
    # job's later steps the user's runtime folder when it has one (runner-setup.sh turns on
    # lingering), and a login file of this job's own either way, so no login outlives the job.
    if [ -n "${GITHUB_ENV:-}" ]; then
      if [ -d "$rt" ] && [ -w "$rt" ]; then
        echo "XDG_RUNTIME_DIR=$rt" >> "$GITHUB_ENV"
      fi
      echo "REGISTRY_AUTH_FILE=${RUNNER_TEMP:?}/registry-auth.json" >> "$GITHUB_ENV"
    fi
    ;;
  cleanup)
    hosted && { echo "GitHub's runner: nothing to clean"; exit 0; }
    # This is tidiness, not a security boundary: a job with root could change anything on the
    # machine (docs/RUNNER.md). It runs at the start of the build jobs and at the end of every job.
    warn() { echo "::warning::runner cleanup: $*"; }
    # Background steps (scripts/ci-background.sh) of a job that failed or was cancelled: stop
    # their whole session, also what they started through sudo.
    for f in "${RUNNER_TEMP:-/nonexistent}"/background/*.sid; do
      [ -f "$f" ] || continue
      sid="$(cat "$f")"
      if [[ "$sid" =~ ^[0-9]+$ ]] && [ "$sid" -gt 1 ]; then
        sudo -n pkill -KILL -s "$sid" 2> /dev/null || true
      fi
      rm -f "$f"
    done
    # Logins, so no registry token outlives the job.
    podman logout --all > /dev/null 2>&1 || true
    sudo -n podman logout --all > /dev/null 2>&1 || true
    # Everything the job left in podman's storage, the runner user's and root's: buildah's
    # working containers (a stopped build leaves them, and podman's prune skips them), then
    # images, containers and volumes, then build caches (RUN --mount=type=cache).
    for as in "" "sudo -n"; do
      $as buildah rm --all > /dev/null 2>&1 || warn "buildah rm failed${as:+ (root)}"
      $as podman system prune --all --force --volumes > /dev/null 2>&1 || warn "podman prune failed${as:+ (root)}"
      $as podman image prune --build-cache --force > /dev/null 2>&1 || true
    done
    sudo -n rm -rf /var/tmp/buildah-cache-* 2> /dev/null || warn "couldn't remove buildah's cache mounts"
    # Files root made in the workspace or the job's temporary folder: give them back to the
    # runner's user (and make Go's read-only module cache writable), or the next job's checkout
    # and the runner itself can't delete them.
    me="$(id -u):$(id -g)"
    for d in "${GITHUB_WORKSPACE:-}" "${RUNNER_TEMP:-}"; do
      if [ -z "$d" ] || [ ! -d "$d" ]; then continue; fi
      sudo -n chown -R "$me" "$d" 2> /dev/null || warn "couldn't take back $d"
      chmod -R u+rwX "$d" 2> /dev/null || true
    done
    # The image, ISO and the install test's VM disks (sparse, but whole installs), which would
    # otherwise wait for the next checkout's git clean.
    if [ -n "${GITHUB_WORKSPACE:-}" ]; then
      rm -rf "$GITHUB_WORKSPACE"/{output,install-test,boot-test,package-test,size-report.txt}
    fi
    # setup-go keeps its Go in the runner's tool cache; no cache crosses runs (#122).
    [ -z "${RUNNER_TOOL_CACHE:-}" ] || rm -rf "$RUNNER_TOOL_CACHE/go"
    df -h / | tail -1
    ;;
  *) echo "usage: $0 free-disk|vm-tools|start|cleanup" >&2; exit 2 ;;
esac
