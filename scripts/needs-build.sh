#!/bin/bash
# Exit 0 if the changed files, read from stdin, can affect an image. Docs, repository settings,
# tests (always run anyway) and Claude's own files don't, so CI can skip the build.
# --iso: exit 0 if they can affect the USB installer or its VM install test.
set -uo pipefail
iso=0; [ "${1:-}" != --iso ] || iso=1
while IFS= read -r file; do
  if [ "$iso" = 1 ]; then
    case "$file" in
      versions.env|Containerfile*|installer/*|files/*|scripts/*|src/*|variants/*) exit 0 ;;
      tests/iso-*.sh|tests/guided.sh|tests/vm-login.py|tests/grub-pick.py|.github/workflows/build.yml) exit 0 ;;
    esac
    continue
  fi
  case "$file" in
    ''|*.md|docs/images/*|LICENSE|.github/ISSUE_TEMPLATE/*|.github/rulesets/*|.github/CODEOWNERS|.github/dependabot.yml|tests/*|.claude/*) ;;
    *) exit 0 ;;
  esac
done
exit 1
