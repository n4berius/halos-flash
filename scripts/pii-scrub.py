#!/usr/bin/env python3
"""Strip personally identifiable information from text, for the halOS escalation gate.

The escalation gate scores a task on the local model and, when the task is complex enough to move
up the chain to a frontier model, scrubs PII first so personal data never leaves the machine. This
script is the deterministic backstop of that gate: it
redacts the PII it can recognise with confidence. The local triage model reviews the result for
what a pattern cannot catch (names, addresses, context) and contains anything it is not sure
about. It is not a complete PII detector on its own; it is the hard, testable floor.

Reads text from a file argument, or from standard input when given none. The scrubbed text goes
to standard output. A report of what was redacted -- categories and counts, never the values --
goes to standard error, so the PII itself is never printed.

Usage:
  pii-scrub.py [file]           scrub: write the cleaned text to standard output
  pii-scrub.py --check [file]   gate: write nothing to stdout; exit 0 when the text holds no PII,
                                exit 1 when it does (the caller then contains or scrubs)
  --json                        print the report to standard error as one JSON object

Exit codes: 0 clean or scrubbed, 1 (--check) PII found, 2 a usage or I/O error.
"""
import argparse
import json
import re
import sys

# A redaction marker keeps the shape of what was there, so a model reading the cleaned text knows
# a value was removed without learning it. The category is not itself personal data.
MARK = "[REDACTED:{}]"


def luhn_ok(digits):
    """True when a digit string satisfies the Luhn checksum, as card numbers do. Filtering on it
    keeps ordinary digit runs (timestamps, ids, versions) from being redacted as cards."""
    total, double = 0, False
    for ch in reversed(digits):
        d = ord(ch) - 48
        if double:
            d += d
            if d > 9:
                d -= 9
        total += d
        double = not double
    return total % 10 == 0


class Regex:
    """One pattern: redact every match, count it under a category. `replacement` may be a template
    that keeps some captured groups (as the SECRET rule keeps the credential's name)."""

    def __init__(self, category, pattern, replacement=None):
        self.category = category
        self.rx = re.compile(pattern)
        self.replacement = replacement if replacement is not None else MARK.format(category)

    def scrub(self, text):
        return self.rx.subn(self.replacement, text)


class Cards:
    """Card numbers: 13 to 19 digits, spaces or dashes allowed, kept only when Luhn-valid."""

    category = "CREDIT_CARD"
    rx = re.compile(r"(?<![\dA-Za-z])(?:\d[ -]?){12,18}\d(?![\dA-Za-z])")

    def scrub(self, text):
        found = 0

        def repl(m):
            nonlocal found
            digits = m.group(0).replace(" ", "").replace("-", "")
            if 13 <= len(digits) <= 19 and luhn_ok(digits):
                found += 1
                return MARK.format(self.category)
            return m.group(0)

        return self.rx.sub(repl, text), found


# Ordered so the specific shapes come first. Keep these high precision: the local model covers the
# rest, and a false redaction is noise a human has to read past. Extend here; tests/pii-scrub.sh
# checks each category.
RULES = [
    # Keyed tokens first, so a generic secret assignment does not swallow the value.
    Regex("API_KEY", r"\bsk-ant-[A-Za-z0-9_-]{20,}\b"),                      # Anthropic
    Regex("API_KEY", r"\bgh[pousr]_[A-Za-z0-9]{30,}\b"),                     # GitHub tokens
    Regex("API_KEY", r"\bgithub_pat_[A-Za-z0-9_]{20,}\b"),                   # GitHub fine-grained
    Regex("API_KEY", r"\bsk-[A-Za-z0-9_-]{20,}\b"),                          # OpenAI and look-alikes
    Regex("API_KEY", r"\bxox[baprs]-[A-Za-z0-9-]{10,}\b"),                   # Slack
    Regex("API_KEY", r"\bAIza[0-9A-Za-z_-]{35}\b"),                          # Google
    Regex("API_KEY", r"\bA[KS]IA[0-9A-Z]{16}\b"),                            # AWS access key id (AKIA) or temporary (ASIA)
    Regex("API_KEY", r"\bhf_[A-Za-z0-9]{34,}\b"),                            # Hugging Face
    Regex("API_KEY", r"\bsk_(?:live|test)_[A-Za-z0-9]{20,}\b"),              # Stripe
    # A credential assigned in a config or env line: the name is not secret, the value is, so the
    # replacement keeps the first two groups (name and the = or :) and redacts the value.
    Regex("SECRET", r"(?i)(?<![A-Za-z])(api[_-]?key|apikey|auth[_-]?token|access[_-]?token|secret[_-]?key|"
                    r"client[_-]?secret|private[_-]?key|access[_-]?key|session[_-]?token|"
                    r"password|passwd|pwd|token|secret)\b(\s*[:=]\s*)((?!\[REDACTED:)\S{8,})",
          replacement=r"\1\2" + MARK.format("SECRET")),
    Cards(),
    Regex("SSN", r"(?<!\d)(?!000|666|9\d\d)\d{3}-(?!00)\d{2}-(?!00)\d{4}(?!\d)"),
    Regex("EMAIL", r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b"),
    # North American phone with at least one separator, so a bare digit run is left alone.
    Regex("PHONE", r"(?<!\d)(?:\+?1[ .-])?\(?\d{3}\)?[ .-]\d{3}[ .-]\d{4}(?!\d)"),
    Regex("MAC", r"(?<![0-9A-Fa-f])(?:[0-9A-Fa-f]{2}[:|-]){5}[0-9A-Fa-f]{2}(?![0-9A-Fa-f])"),
]


def scrub(text):
    """Return (cleaned text, {category: count}). The counts name what was removed, never its value."""
    counts = {}
    for rule in RULES:
        text, n = rule.scrub(text)
        if n:
            counts[rule.category] = counts.get(rule.category, 0) + n
    return text, counts


def main(argv):
    ap = argparse.ArgumentParser(description="Redact PII from text for the escalation gate. "
                                              "The scrubbed text goes to stdout; the report to stderr.")
    ap.add_argument("file", nargs="?", help="text to scrub (default: standard input)")
    ap.add_argument("--check", action="store_true",
                    help="write nothing; exit 0 when clean, 1 when PII is found")
    ap.add_argument("--json", action="store_true", help="print the report to stderr as JSON")
    args = ap.parse_args(argv)

    try:
        if args.file:
            with open(args.file, encoding="utf-8", errors="replace") as fh:
                text = fh.read()
        else:
            text = sys.stdin.buffer.read().decode("utf-8", errors="replace")
    except OSError as exc:
        print(f"pii-scrub: cannot read {args.file or 'stdin'}: {exc.strerror}", file=sys.stderr)
        return 2

    cleaned, counts = scrub(text)
    total = sum(counts.values())
    verb = "found" if args.check else "redacted"

    if args.json:
        print(json.dumps({"clean": total == 0, "pii_found": total,
                           "by_category": dict(sorted(counts.items()))}),
              file=sys.stderr)
    elif total == 0:
        print("pii-scrub: no PII found", file=sys.stderr)
    else:
        detail = ", ".join(f"{c.lower()} x{n}" for c, n in sorted(counts.items()))
        print(f"pii-scrub: {verb} {total}: {detail}", file=sys.stderr)

    if args.check:
        return 1 if total else 0
    sys.stdout.write(cleaned)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))