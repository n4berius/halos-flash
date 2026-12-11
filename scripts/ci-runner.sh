#!/bin/bash
# The parts of CI that differ between GitHub's runners and the owner's self-hosted one. GitHub's
# give each job a fresh machine, so a job may install and delete. A self-hosted runner keeps its
# machine, so jobs there only check the one-time setup (runner-setup.sh) and clean up after
# themselves: no image, container, login or root-owned file passes to the next run (#122).
#
# Usage: scripts/ci-runner.sh free-disk   delete preinstalled SDKs (GitHub's runners only)
#       scripts/ci-runner.sh vm-tools    the install test's tools: install them, or check them
#       scripts/ci-runner.sh cleanup     after a job on a self-hosted runner (no-op on GitHub's)
#       scripts/ci-runner.sh start       before a job on a self-hosted runner: cleanup, then the
#                                        job's environment for podman and skopeo
set -euo pipefail

# Only a runner that says it is GitHub's installs or deletes anything; unset counts as self-hosted.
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
      # Ubuntu's swtpm AppArmor profile allows only libvirt's paths.
      if [ -e /etc/apparmor.d/usr.bin.swtpm ]; then sudo apparmor_parser -R /etc/apparmor.d/usr.bin.swtpm || true; fi
      sudo chmod 666 /dev/kvm
      exit 0
    fi
    # Package names differ per system, so check the programs.
    missing=()
    for c in qemu-system-x86_64 qemu-img tesseract genisoimage swtpm swtpm_setup mksquashfs jose script skopeo podman; do
      command -v "$c" > /dev/null || missing+=("$c")
    done
    [ -x /usr/libexec/tangd ] || [ -x /usr/lib/x86_64-linux-gnu/tangd ] || command -v tangd > /dev/null || missing+=(tangd)
    # shellcheck source=tests/ovmf.sh
    ( . "$(dirname "$0")/../tests/ovmf.sh"; ovmf_setup /dev/null ) > /dev/null 2>&1 || missing+=("UEFI firmware (ovmf or edk2-ovmf)")
    # Fedora ships QEMU's display devices as separate modules. Read whole first: grep -q under
    # pipefail can kill qemu with SIGPIPE and read as missing.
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
    # Rootless podman records the folder its storage was made in. If the runner user's home moves
    # (odin's did, December 2026), every podman call fails with "database configuration mismatch"
    # deep inside a build. Say so here, with the fix (docs/RUNNER.md).
    if [ -z "${XDG_RUNTIME_DIR:-}" ] && [ -d "$rt" ]; then export XDG_RUNTIME_DIR="$rt"; fi
    if ! out="$(podman info --format '{{.Store.GraphRoot}}' 2>&1)"; then
      echo "::error::rootless podman doesn't work for $(id -un): $(tail -n 1 <<< "$out")"
      if grep -q 'database configuration mismatch' <<< "$out"; then
        echo "::error::its storage was made in another folder (the runner's home moved): reset it once on the runner, docs/RUNNER.md, \"Move the runner\""
      fi
      exit 1
    fi
    # The runner user's large temporary files go to $TMPDIR, else /var/tmp, which may be small
    # (odin's was 8 GB): point it at this job's own temporary folder, which the runner deletes.
    # Root's steps still use /var/tmp: glibc drops TMPDIR when sudo starts.
    if [ -n "${RUNNER_TEMP:-}" ] && [ -n "${GITHUB_ENV:-}" ] && mkdir -p "$RUNNER_TEMP/tmp"; then
      echo "TMPDIR=$RUNNER_TEMP/tmp" >> "$GITHUB_ENV"
    fi
    # The runner is a service with no login session, so podman and skopeo would look for logins in
    # /run/containers/<uid>, which they can't read. Give later steps the user's runtime folder when
    # there is one, and a login file of this job's own, so no login outlives the job.
    if [ -n "${GITHUB_ENV:-}" ]; then
      if [ -d "$rt" ] && [ -w "$rt" ]; then
        echo "XDG_RUNTIME_DIR=$rt" >> "$GITHUB_ENV"
      fi
      echo "REGISTRY_AUTH_FILE=${RUNNER_TEMP:?}/registry-auth.json" >> "$GITHUB_ENV"
    fi
    ;;
  cleanup)
    hosted && { echo "GitHub's runner: nothing to clean"; exit 0; }
    # Tidiness, not a security boundary: a job with root could change anything (docs/RUNNER.md).
    warn() { echo "::warning::runner cleanup: $*"; }
    # Background steps of a failed or cancelled job: stop their whole session, sudo'd children too.
    for f in "${RUNNER_TEMP:-/nonexistent}"/background/*.sid; do
      [ -f "$f" ] || continue
      sid="$(cat "$f")"
      if [[ "$sid" =~ ^[0-9]+$ ]] && [ "$sid" -gt 1 ]; then
        sudo -n pkill -KILL -s "$sid" 2> /dev/null || true
      fi
      rm -f "$f"
    done
    # So no registry token outlives the job.
    podman logout --all > /dev/null 2>&1 || true
    sudo -n podman logout --all > /dev/null 2>&1 || true
    # Everything the job left in the runner user's and root's podman storage: buildah's working
    # containers (prune skips them), images, containers, volumes, then build caches.
    for as in "" "sudo -n"; do
      $as buildah rm --all > /dev/null 2>&1 || warn "buildah rm failed${as:+ (root)}"
      $as podman system prune --all --force --volumes > /dev/null 2>&1 || warn "podman prune failed${as:+ (root)}"
      $as podman image prune --build-cache --force > /dev/null 2>&1 || true
    done
    sudo -n rm -rf /var/tmp/buildah-cache-* 2> /dev/null || warn "couldn't remove buildah's cache mounts"
    # Give files root made in the workspace or temp folder back to the runner's user (and make Go's
    # module cache writable), or the next checkout can't delete them.
    me="$(id -u):$(id -g)"
    for d in "${GITHUB_WORKSPACE:-}" "${RUNNER_TEMP:-}"; do
      if [ -z "$d" ] || [ ! -d "$d" ]; then continue; fi
      sudo -n chown -R "$me" "$d" 2> /dev/null || warn "couldn't take back $d"
      chmod -R u+rwX "$d" 2> /dev/null || true
    done
    # The image, ISO and VM disks, which would otherwise wait for the next checkout's git clean.
    if [ -n "${GITHUB_WORKSPACE:-}" ]; then
      rm -rf "$GITHUB_WORKSPACE"/{output,install-test,boot-test,package-test,size-report.txt}
    fi
    # No cache crosses runs (#122), including setup-go's tool cache.
    [ -z "${RUNNER_TOOL_CACHE:-}" ] || rm -rf "$RUNNER_TOOL_CACHE/go"
    df -h / | tail -1
    ;;
  *) echo "usage: $0 free-disk|vm-tools|start|cleanup" >&2; exit 2 ;;
esac
