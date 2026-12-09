#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
printf 'README.md\nINSTALL.md\ndocs/images/halos-flash.png\n.github/ISSUE_TEMPLATE/bug.yml\nLICENSE\n' | { if scripts/needs-build.sh; then echo "docs triggered a build" >&2; exit 1; fi; }
printf 'tests/https-command.sh\ntests/vm-login.py\n.claude/skills/ste100/check.py\n' | { if scripts/needs-build.sh; then echo "tests triggered a build" >&2; exit 1; fi; }
printf 'tests/https-command.sh\nsrc/authenticode-check.py\n' | scripts/needs-build.sh
printf 'README.md\nContainerfile\n' | scripts/needs-build.sh
printf 'files/usr/bin/halogen-enroll-tpm\n' | scripts/needs-build.sh
printf '.github/workflows/build.yml\n' | scripts/needs-build.sh
echo "ok: docs, tests and Claude's files skip the build, and everything else runs it"
# --iso: the installer's VM test runs for the image's and installer's files and its own scripts.
for f in versions.env Containerfile.installer installer/guided/plan-install files/usr/libexec/halogen/login-status scripts/build-iso.sh \
  src/caddy/main.go variants/npu/x tests/iso-install.sh tests/guided.sh tests/vm-login.py tests/grub-pick.py .github/workflows/build.yml; do
  printf 'README.md\n%s\n' "$f" | scripts/needs-build.sh --iso || { echo "$f didn't start the install test" >&2; exit 1; }
done
printf 'README.md\ntests/https-command.sh\n.github/workflows/release.yml\ndocs/GUIDE.md\n' | { if scripts/needs-build.sh --iso; then echo "docs or unit tests started the install test" >&2; exit 1; fi; }
echo "ok: the install test runs for the image's, installer's and VM test's files only"
