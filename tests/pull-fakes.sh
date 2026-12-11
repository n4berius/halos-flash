# shellcheck shell=bash
# Fakes for halos's background downloads (src/console/pulljob.go), sourced by the tests that run
# flash pull or model pull. A download is a transient unit in halogen's service manager:
#   setpriv ... systemd-run --user --unit=halos-pull-<id> ... <helper> <args>
# then `setpriv ... systemctl --user show|stop|reset-failed halos-pull-<id>.service` and
# `journalctl -o json _SYSTEMD_USER_UNIT=halos-pull-<id>.service [--after-cursor=N]`.
#
# pull_run is a case to put first in a test's fake systemd-run: it runs the rest of the command
# line through the same fake (so the test's own helper cases answer), at once, and keeps its
# output and exit status in $FAKE/jobs. With FAKE_JOB_RUNNING set the job never ends (until a
# stop). pull_ctl is the same for a fake systemctl. pull_fakes writes setpriv and journalctl.
# shellcheck disable=SC2016,SC2034 # The fakes expand their variables when they run; the tests use them.
pull_run='case "$*" in *--unit=halos-pull-*)
  echo "systemd-run $*" >> "$FAKE/log"; u=
  for a; do case $a in --unit=*) u=${a#--unit=} ;; esac; done
  mkdir -p "$FAKE/jobs"; while [ $# -gt 0 ] && [ "${1#/}" = "$1" ]; do shift; done
  [ -z "${FAKE_JOB_START_FAILS:-}" ] || { echo "Failed to start transient service unit" >&2; exit 1; }
  [ -z "${FAKE_JOB_RUNNING:-}" ] || { echo "Downloading..." > "$FAKE/jobs/$u.out"; echo "  3.2G so far" >> "$FAKE/jobs/$u.out"; exit 0; }
  "$0" "$@" > "$FAKE/jobs/$u.out" 2>&1; echo $? > "$FAKE/jobs/$u.rc"; exit 0 ;;
esac'
# shellcheck disable=SC2016,SC2034
pull_ctl='case "$*" in *" halos-pull-"*)
  echo "systemctl $*" >> "$FAKE/log"
  u="$(printf "%s\n" "$@" | sed -n "s/^\(halos-pull-[0-9a-f]*\)\(\.service\)\{0,1\}$/\1/p" | head -n 1)"; j="$FAKE/jobs/$u"
  case "$*" in
    *" stop "*) [ -e "$j.rc" ] || echo 143 > "$j.rc"; : > "$j.gone" ;;
    *" reset-failed "*) : > "$j.gone" ;;
    *" show "*) if [ -e "$j.gone" ] || { [ ! -e "$j.out" ] && [ ! -e "$j.rc" ]; }; then echo LoadState=not-found; echo ActiveState=inactive
      elif [ ! -e "$j.rc" ]; then printf "LoadState=loaded\nActiveState=active\nSubState=running\nResult=success\nExecMainStatus=0\n"
      elif [ "$(cat "$j.rc")" = 0 ]; then printf "LoadState=loaded\nActiveState=active\nSubState=exited\nResult=success\nExecMainStatus=0\n"
      else printf "LoadState=loaded\nActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainStatus=%s\n" "$(cat "$j.rc")"; fi ;;
  esac
  exit 0 ;;
esac'
pull_fakes() {
  # shellcheck disable=SC2154 # work is the sourcing test's folder.
  # setpriv ... env -C / XDG_RUNTIME_DIR=... setsid -w systemctl --user ...: run what comes after env.
  # env -i and its PATH would hide the fakes and their FAKE variables: both are dropped here.
  printf '#!/bin/bash\n%s\n' 'while [ $# -gt 0 ] && [ "$1" != env ]; do shift; done; [ $# -gt 0 ] && shift; a=(); for x in "$@"; do case "$x" in -i|PATH=*) ;; *) a+=("$x") ;; esac; done; exec env "${a[@]}"' > "$work/bin/setpriv"
  # journalctl -o json _SYSTEMD_USER_UNIT=<unit> [--after-cursor=N]: one JSON line per output line.
  cat > "$work/bin/journalctl" <<'EOF'
#!/usr/bin/python3 -I
import json, os, sys
unit, after = "", 0
for a in sys.argv[1:]:
    if a.startswith("_SYSTEMD_USER_UNIT="):
        unit = a.split("=", 1)[1].removesuffix(".service")
    elif a.startswith("--after-cursor="):
        after = int(a.split("=", 1)[1])
try:
    lines = open(os.path.join(os.environ["FAKE"], "jobs", unit + ".out"), errors="replace").read().splitlines()
except OSError:
    lines = []
for i, l in enumerate(lines, 1):
    if i > after:
        print(json.dumps({"__CURSOR": str(i), "MESSAGE": l}))
EOF
  chmod +x "$work/bin/setpriv" "$work/bin/journalctl"
}
