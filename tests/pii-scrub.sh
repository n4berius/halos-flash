#!/bin/bash
# The escalation gate's PII scrubber (scripts/pii-scrub.py), against made-up values only: no real
# personal data and no real secret appears here. It must redact every category it claims, leave
# ordinary text alone, gate with --check, and never print the PII it strips.
set -euo pipefail
cd "$(dirname "$0")/.."
P=scripts/pii-scrub.py

scrub() { printf '%s\n' "$1" | python3 "$P" 2>/dev/null; }

# redacts category input secret: the cleaned output carries the marker and never the secret value.
redacts() {
  local out
  out="$(scrub "$2")"
  [[ "$out" == *"[REDACTED:$1]"* ]] || { echo "FAIL: no $1 redaction: $2 -> $out" >&2; exit 1; }
  [[ "$out" != *"$3"* ]] || { echo "FAIL: $1 leaked into the output: $out" >&2; exit 1; }
}

# keeps input: ordinary text comes back unchanged (a false redaction is noise the owner reads past).
keeps() {
  local out
  out="$(scrub "$1")"
  [ "$out" = "$1" ] || { echo "FAIL: changed clean text: $1 -> $out" >&2; exit 1; }
}

# Every category is redacted, and its value does not survive anywhere in the output.
redacts EMAIL        "reach alice@example.com now"             "alice@example.com"
redacts SSN          "ssn 123-45-6789 here"                    "123-45-6789"
redacts CREDIT_CARD  "card 4111 1111 1111 1111 end"           "4111111111111111"
redacts API_KEY      "key sk-ant-api03-ABCDEFGH12345678901 z" "sk-ant-api03-ABCDEFGH12345678901"
redacts SECRET       "password = hunter2xyzvalue cfg"          "hunter2xyzvalue"
redacts PHONE        "call 555-010-3456 today"                 "555-010-3456"
redacts MAC          "device 00:11:22:33:44:55 seen"           "00:11:22:33:44:55"

# Ordinary text is left alone.
keeps "This sentence is completely clean."
keeps "version 1.2.3 build 20240101 token = short css #FF0000"
# A card that fails the Luhn checksum is not a card, so it stays.
keeps "card 4111 1111 1111 1112 end"

# --check is the gate: 0 when clean, 1 when PII is present, and it writes no cleaned text.
rc=0; printf 'a@b.com\n' | python3 "$P" --check >/dev/null 2>&1 || rc=$?
[ "$rc" = 1 ] || { echo "FAIL: --check on PII gave $rc, want 1" >&2; exit 1; }
rc=0; printf 'clean line\n' | python3 "$P" --check >/dev/null 2>&1 || rc=$?
[ "$rc" = 0 ] || { echo "FAIL: --check on clean text gave $rc, want 0" >&2; exit 1; }
out="$(printf 'a@b.com\n' | python3 "$P" --check 2>/dev/null || true)"
[ -z "$out" ] || { echo "FAIL: --check wrote to stdout: $out" >&2; exit 1; }

# The JSON report counts by category in a stable order and never carries a value.
rep="$(printf 'a@b.com ssn 123-45-6789\n' | python3 "$P" --json 2>&1 >/dev/null)"
[ "$rep" = '{"clean": false, "pii_found": 2, "by_category": {"EMAIL": 1, "SSN": 1}}' ] \
  || { echo "FAIL: unexpected report: $rep" >&2; exit 1; }
[[ "$rep" != *"a@b.com"* && "$rep" != *"123-45-6789"* ]] || { echo "FAIL: the report leaked a value" >&2; exit 1; }

# --- The fixes for the code review, each pinning a bug the review caught ---

# A secret under a prefixed name (this repo's HALOGEN_* convention) is caught: the leading
# lookbehind lets a non-letter sit before the keyword, so HALOGEN_API_KEY= no longer slips by.
redacts SECRET "HALOGEN_API_KEY=zzz-fake-value-9999 cfg" "zzz-fake-value-9999"
redacts SECRET "DB_PASSWORD=hunter2xyzvalue cfg" "hunter2xyzvalue"

# An AWS temporary (STS) key (ASIA...) is caught, not only a long-term (AKIA...) key.
redacts API_KEY "key ASIA0123456789ABCDEF end" "ASIA0123456789ABCDEF"

# A key assigned to a variable keeps its specific API_KEY label and is counted once: the SECRET
# rule must not re-redact the [REDACTED:API_KEY] marker the API_KEY rule already left behind.
out="$(scrub 'token = sk-ant-api03-ABCDEFGH12345678901')"
[[ "$out" == *"[REDACTED:API_KEY]"* ]] || { echo "FAIL: variable-assigned key lost its API_KEY label: $out" >&2; exit 1; }
[[ "$out" != *"[REDACTED:SECRET]"* ]] || { echo "FAIL: an already-redacted marker was re-redacted: $out" >&2; exit 1; }
rep="$(printf 'token = sk-ant-api03-ABCDEFGH12345678901\n' | python3 "$P" --json 2>&1 >/dev/null)"
[ "$rep" = '{"clean": false, "pii_found": 1, "by_category": {"API_KEY": 1}}' ] \
  || { echo "FAIL: unexpected report for a variable-assigned key: $rep" >&2; exit 1; }

# Invalid UTF-8 on stdin is decoded like a file (errors=replace): the gate must not crash into a
# false "PII found" (exit 1) or leak a byte through a traceback. Forces a strict stdin codec.
rc=0; printf 'a\xff b\n' | PYTHONUTF8=0 python3 "$P" --check >/dev/null 2>&1 || rc=$?
[ "$rc" = 0 ] || { echo "FAIL: --check on invalid UTF-8 (strict stdin) gave $rc, want 0" >&2; exit 1; }

# The file argument works like stdin, and a missing file is an I/O error (exit 2), not a crash.
tmp="${TMPDIR:-/tmp}/halos-pii-scrub-test-input"
printf 'reach alice@example.com now\n' > "$tmp"
out="$(python3 "$P" "$tmp" 2>/dev/null)"
[[ "$out" == *"[REDACTED:EMAIL]"* && "$out" != *"alice@example.com"* ]] \
  || { echo "FAIL: file-argument mode: $out" >&2; exit 1; }
rc=0; python3 "$P" --check "${TMPDIR:-/tmp}/halos-pii-scrub-no-such-file" 2>/dev/null || rc=$?
[ "$rc" = 2 ] || { echo "FAIL: missing file gave $rc, want 2" >&2; exit 1; }

# The human-readable report names the categories (lower-cased) and never carries a value.
rep="$(printf 'reach a@b.com\n' | python3 "$P" 2>&1 >/dev/null)"
[[ "$rep" == *"email"* ]] || { echo "FAIL: report did not name the category: $rep" >&2; exit 1; }
[[ "$rep" != *"a@b.com"* ]] || { echo "FAIL: the human report leaked a value: $rep" >&2; exit 1; }

echo "ok: the scrubber redacts every category, keeps ordinary text, gates with --check, and never prints the PII it strips"