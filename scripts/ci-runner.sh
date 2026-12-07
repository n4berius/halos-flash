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
set -euo pipefail

hosted() { [ "${RUNNER_ENVIRONMENT:-github-hosted}" = github-hosted ]; }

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
    missing=()
    for p in "${VM_PACKAGES[@]}"; do
      dpkg-query -W -f='${Status}' "$p" 2> /dev/null | grep -q 'install ok installed' || missing+=("$p")
    done
    bad=0
    if [ "${#missing[@]}" -gt 0 ]; then
      echo "::error::the runner lacks these packages: ${missing[*]}"; bad=1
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
  cleanup)
    hosted && { echo "GitHub's runner: nothing to clean"; exit 0; }
    # Logins first, so no registry token outlives the job.
    podman logout --all > /dev/null 2>&1 || true
    sudo -n podman logout --all > /dev/null 2>&1 || true
    # Everything the job left in podman's storage, the runner user's and root's.
    podman system prune --all --force --volumes > /dev/null 2>&1 || true
    sudo -n podman system prune --all --force --volumes > /dev/null 2>&1 || true
    # Files root made in the workspace or the job's temporary folder: give them back to the
    # runner's user, or the next job's checkout (and the runner itself) can't delete them.
    me="$(id -u):$(id -g)"
    for d in "${GITHUB_WORKSPACE:-}" "${RUNNER_TEMP:-}"; do
      [ -n "$d" ] && [ -d "$d" ] && sudo -n chown -R "$me" "$d" 2> /dev/null || true
    done
    [ -z "${GITHUB_WORKSPACE:-}" ] || rm -rf "$GITHUB_WORKSPACE/output"
    df -h / | tail -1
    ;;
  *) echo "usage: $0 free-disk|vm-tools|cleanup" >&2; exit 2 ;;
esac
