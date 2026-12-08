# shellcheck shell=bash
# shellcheck disable=SC2154 # repo and work are set by the test that sources it.
# Sourced by the tests of commands halosctl hands to halos: finds a halos binary (HALOS_BIN, which
# the console's Go tests set to their test binary, else one built here with go) and exports it
# with HALOS_FAKE_UID=0 and a lock folder of the test's own (HALOS_LOCK_DIR), so the tests run as anyone. Returns 1 when there is none; the caller
# skips the part that needs it. Needs $repo and $work.
halos_bin() {
  if [ -z "${HALOS_BIN:-}" ]; then
    if command -v go > /dev/null && (cd "$repo/src/console" && GOFLAGS=-mod=readonly CGO_ENABLED=0 go build -o "$work/halos.bin" . > "$work/go.log" 2>&1); then
      HALOS_BIN="$work/halos.bin"
    else
      echo "skip: no halos binary (set HALOS_BIN, or run scripts/go-test.sh)"; return 1
    fi
  fi
  mkdir -p "$work/locks"
  export HALOS_BIN HALOS_FAKE_UID=0 HALOS_LOCK_DIR="$work/locks"
}
