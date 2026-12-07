#!/bin/bash
# One-time setup of a self-hosted GitHub Actions runner for halOS (docs/RUNNER.md).
# Run it once on the runner machine, as root, naming the user the runner service runs as:
#   sudo scripts/runner-setup.sh <runner-user>
# It expects Ubuntu 24.04 (the same system as GitHub's ubuntu-24.04 runners, which the tests
# assume: Debian package names, /usr/share/OVMF, dpkg). The machine should do nothing else:
# CI runs code from this repository with sudo, and cleans root's and the runner user's podman
# storage after every job.
set -euo pipefail
user="${1:-}"
[ "$(id -u)" = 0 ] || { echo "run it as root: sudo $0 <runner-user>" >&2; exit 1; }
id "$user" > /dev/null 2>&1 || { echo "usage: sudo $0 <runner-user> (the user the runner service runs as)" >&2; exit 2; }
. /etc/os-release
[ "${ID:-}" = ubuntu ] || echo "warning: this is $PRETTY_NAME, not Ubuntu; the package names below may differ" >&2

apt-get update -q
# Every job: checkout, the build scripts, podman (rootless and as root), skopeo, the checks.
# The VM install test: QEMU with UEFI, Secure Boot and a TPM, OCR of the screen, tang.
apt-get install -yq git gh curl jq xz-utils python3 python3-yaml shellcheck golang-go \
  podman skopeo buildah uidmap fuse-overlayfs util-linux bsdutils \
  qemu-system-x86 qemu-utils ovmf tesseract-ocr genisoimage swtpm swtpm-tools squashfs-tools tang jose

# The install test runs QEMU with KVM as the runner's user.
usermod -aG kvm "$user"
# Ubuntu's AppArmor profile for swtpm only allows libvirt's paths.
if [ -e /etc/apparmor.d/usr.bin.swtpm ]; then
  ln -sf /etc/apparmor.d/usr.bin.swtpm /etc/apparmor.d/disable/usr.bin.swtpm
  apparmor_parser -R /etc/apparmor.d/usr.bin.swtpm 2> /dev/null || true
fi
# Rootless podman needs ranges of sub-IDs for the runner's user.
grep -q "^$user:" /etc/subuid || usermod --add-subuids 200000-265535 "$user"
grep -q "^$user:" /etc/subgid || usermod --add-subgids 200000-265535 "$user"
# The jobs call sudo without a terminal.
printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$user" > /etc/sudoers.d/90-halos-runner
chmod 0440 /etc/sudoers.d/90-halos-runner
visudo -cf /etc/sudoers.d/90-halos-runner

echo "Done. Restart the runner service so its user joins the kvm group, for example:"
echo "  sudo systemctl restart 'actions.runner.*'"
