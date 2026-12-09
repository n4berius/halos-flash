#!/bin/bash
# One-time setup of a self-hosted GitHub Actions runner for halOS (docs/RUNNER.md).
# Run it once on the runner machine, as root, naming the user the runner service runs as:
#   sudo scripts/runner-setup.sh <runner-user> [<runner folder>]
# It knows Fedora (the owner's runner, Fedora 45 Server) and Ubuntu 24.04 (the system of GitHub's
# ubuntu-24.04 runners); tests/ovmf.sh finds either one's UEFI firmware. The machine should do
# nothing else: CI runs code from this repository with sudo, and cleans root's and the runner
# user's podman storage after every job.
set -euo pipefail
user="${1:-}" dir="${2:-}"
[ "$(id -u)" = 0 ] || { echo "run it as root: sudo $0 <runner-user>" >&2; exit 1; }
id "$user" > /dev/null 2>&1 || { echo "usage: sudo $0 <runner-user> (the user the runner service runs as)" >&2; exit 2; }
. /etc/os-release
# Every job: checkout, the build scripts, podman (rootless and as root), skopeo, the checks.
# The VM install test: QEMU with UEFI, Secure Boot and a TPM, OCR of the screen, tang.
case "${ID:-}" in
  fedora)
    dnf install -y git-core gh curl jq xz file openssl python3 python3-pyyaml ShellCheck golang \
      podman skopeo buildah fuse-overlayfs shadow-utils-subid util-linux util-linux-script \
      qemu-system-x86-core qemu-device-display-virtio-vga qemu-img edk2-ovmf tesseract tesseract-langpack-eng genisoimage \
      swtpm swtpm-tools squashfs-tools tang jose
    ;;
  ubuntu|debian)
    apt-get update -q
    apt-get install -yq git gh curl jq xz-utils file openssl python3 python3-yaml shellcheck golang-go \
      podman skopeo buildah uidmap fuse-overlayfs util-linux bsdutils \
      qemu-system-x86 qemu-utils ovmf tesseract-ocr genisoimage swtpm swtpm-tools squashfs-tools tang jose
    ;;
  *) echo "$PRETTY_NAME isn't known here: install the packages by hand (docs/RUNNER.md)" >&2; exit 1 ;;
esac

# The install test runs QEMU with KVM as the runner's user.
getent group kvm > /dev/null && usermod -aG kvm "$user"
# Ubuntu's AppArmor profile for swtpm only allows libvirt's paths.
if [ -e /etc/apparmor.d/usr.bin.swtpm ]; then
  ln -sf /etc/apparmor.d/usr.bin.swtpm /etc/apparmor.d/disable/usr.bin.swtpm
  apparmor_parser -R /etc/apparmor.d/usr.bin.swtpm 2> /dev/null || true
fi
# Rootless podman needs ranges of sub-IDs for the runner's user.
grep -q "^$user:" /etc/subuid || usermod --add-subuids 200000-265535 "$user"
grep -q "^$user:" /etc/subgid || usermod --add-subgids 200000-265535 "$user"
# Rootless podman and skopeo, run by a service with no login session, need the user's runtime
# folder (/run/user/<uid>): without it they look for registry logins in /run/containers/<uid>,
# which they can't read. Lingering keeps the user's systemd and that folder up; the runner reads
# its environment from the .env file in its folder.
loginctl enable-linger "$user"
uid="$(id -u "$user")"
if [ -n "$dir" ]; then
  if [ ! -f "$dir/run.sh" ] || [ ! -f "$dir/config.sh" ]; then
    echo "$dir isn't a runner folder (no run.sh and config.sh)" >&2
    exit 2
  fi
  touch "$dir/.env"
  sed -i '/^XDG_RUNTIME_DIR=/d;/^DBUS_SESSION_BUS_ADDRESS=/d' "$dir/.env"
  printf 'XDG_RUNTIME_DIR=/run/user/%s\nDBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%s/bus\n' "$uid" "$uid" >> "$dir/.env"
  chown "$user:" "$dir/.env"
else
  echo "warning: no runner folder given: add XDG_RUNTIME_DIR=/run/user/$uid to its .env file yourself" >&2
fi
# The jobs call sudo without a terminal, and keep TMPDIR through it: each job points TMPDIR at
# its own temporary folder on the runner's disk (scripts/ci-runner.sh start), so root's image
# copies don't fill /var/tmp, which may be a small volume of its own.
# (Checked before it goes in place: a bad line in /etc/sudoers.d would break sudo for everyone.)
tmp="$(mktemp)"
printf 'Defaults:%s env_keep += "TMPDIR"\n%s ALL=(ALL) NOPASSWD: ALL\n' "$user" "$user" > "$tmp"
visudo -cf "$tmp" || { rm -f "$tmp"; echo "the sudoers line didn't pass visudo" >&2; exit 1; }
install -m 0440 -o root -g root "$tmp" /etc/sudoers.d/90-halos-runner
rm -f "$tmp"

echo "Done. Restart the runner service so its user joins the kvm group, for example:"
echo "  sudo systemctl restart 'actions.runner.*'"
