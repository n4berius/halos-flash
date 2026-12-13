#!/usr/bin/env python3
"""Build each edition's option list and commented config from Halogen's docs/FLAGS.md.

Usage: scripts/gen-options.py path/to/FLAGS.md
Run it when moving to a new Halogen version, and review the new options.
"""
import pathlib, re, sys

# Offered to nobody: they need a path, mount, port or check this OS controls.
BLOCKED = set("""API API_KEY API_KEY_FILE API_LOG API_PORT BIND CACHE_DIR CACHE_FILE
CHAT_TEMPLATE CHECKPOINT DOWNLOAD ENGINE GGUF_CACHE GGUF_THREADS
MATMUL_TUNING_FILE MTP_HEAD NPU_VERIFY NPU_WITH_GPU PORT RECORD_DIR
TEMPLATE_CHECK TEMPLATE_UNCHECKED TOKENIZER WEB_SEARCH_URL""".split())
# WEB_SEARCH_URL (0.21.0): Halogen's container has no outbound network (halogen-internal.network,
# #120), so only halOS's own search address can work: sudo halos web-search (render-config sets it).
# Where halOS's default differs from Halogen's. Recording itself is turned on with
# sudo halos records on (render-config sets HALOGEN_RECORD_DIR); the owner chose counts only.
DEFAULTS = {"RECORD_TEXT": "none on halOS (counts only; recording is off until: sudo halos records on)",
            "CACHE_PRUNE_OLD": "1 on halOS (an upgrade removes the previous version's cache files; 0 keeps them for a rollback)",
            # Halogen takes a path here; halOS (render-config) accepts only none, the way back to the
            # checkpoint's own draft head (0.20.6). A path would reach files halOS doesn't check.
            # render-config sets it from the checkpoint served (#194); a value here keeps one name.
            "MODEL_ID": "follows the checkpoint served on halOS (halogen-qwen3.8-flash-next for the official one, Halogen's own name for Peonist's Qwen4-35B-A3B and Qwen3.8-27B, the checkpoint's name for a third party's; sudo halos status shows it). Set it to keep one name whatever is served",
            "CONC_MODE": "unset (the concurrency mode wherever it can run); 0 starts the previous default mode",
            "CK_OVERLAY": "unset (the draft head beside the checkpoint). On halOS only none is accepted: the checkpoint's own head; with a checkpoint that uses a quality sidecar (.overlay.hgn), none also runs it without the sidecar (lower quality). halOS gives your own Flash checkpoints the official draft head itself; choose per checkpoint with: sudo halos flash drafter <name>"}
# Options Halogen documents outside FLAGS.md that halOS passes on: Loom programs (docs/loom.md,
# Halogen 0.23.0), served when you choose a pulled Loom package (sudo halos flash use <name>).
# render-config checks their values and drops them while a Halogen checkpoint is served.
EXTRA = {"Loom programs (docs/loom.md)": [
    ("HALOGEN_LOOM_PRESET", "", "One of the Loom package's presets (its model.json lists them; halOS: only plain names)."),
    ("HALOGEN_LOOM_MODE", "", "How a Loom program handles the conversation: native (the package's own chat path) or token (Halogen's template and tokenizer)."),
    ("HALOGEN_LOOM_SAMPLER", "", "1 builds Halogen's sampler overlay for penalties, logit_bias, min_p and JSON schema output; 0 serves the package as shipped."),
]}
NPU_ONLY = re.compile(r"^(NPU_|GUARD_|AGENT_GUARD$)")
ACTIVE = {
    "npu": {
        "HALOGEN_NPU_MODELS": "decider-0.8b,qwen3-embedding-0.6b,qwen3-reranker-0.6b,qwen3guard-gen-0.6b,qwen3.5-2b",
        "HALOGEN_KV_POOL_POSITIONS": "262144",
    },
    "no-npu": {},
}
HEADER = """# Halogen settings for this machine. Copied once to /srv/configs/halogen.env, then it is yours.
# After an update, sudo halos options --new lists options your file doesn't mention yet.
#
# Uncomment a line and set its value, then run: sudo halos restart
# Check what is in effect with: sudo halos config
# Only the options listed here are used. Anything else is ignored and logged.
# Locked settings are in /usr/share/halogen/locked.env.
# The full reference is docs/FLAGS.md in Halogen's repository.
"""


def clean(text):
    text = re.sub(r"\[([^\]]+)\]\([^)]*\)", r"\1", text)
    return re.sub(r"[`*]", "", text).strip()


def summary(text):
    text = clean(text)
    parts = re.split(r"(?<=[.:;])\s", text, maxsplit=2)
    # A lead-in as short as "A preview:" says too little alone, so keep the next clause.
    first = (" ".join(parts[:2]) if len(parts) > 1 and len(parts[0]) < 25 else parts[0]).rstrip(":;.")
    return first + "." if len(first) <= 110 else first[:107].rsplit(" ", 1)[0] + "..."


sections, section = {}, ""
for line in pathlib.Path(sys.argv[1]).read_text().splitlines():
    if line.startswith("## "):
        section = line[3:].strip()
    match = re.match(r"\| `(HALOGEN_[A-Z0-9_]+)`[^|]*\| ([^|]*)\| (.*)", line)
    if match:
        name, default, text = match.groups()
        sections.setdefault(section, []).append((name, clean(default), summary(text)))

for title, rows in EXTRA.items():
    sections.setdefault(title, []).extend(rows)
DEFAULTS.update({"LOOM_PRESET": "unset (the package's default preset)",
                 "LOOM_MODE": "unset (native for a generated package, token for one without a generator config)",
                 "LOOM_SAMPLER": "1"})

root = pathlib.Path(__file__).resolve().parent.parent
for edition, active in ACTIVE.items():
    allowed, out = [], [HEADER]
    for title, rows in sections.items():
        if title == "Benchmark tooling":
            continue
        kept = []
        for name, default, text in rows:
            short = name.removeprefix("HALOGEN_")
            if short in BLOCKED or (edition == "no-npu" and NPU_ONLY.match(short)):
                continue
            allowed.append(name)
            default = DEFAULTS.get(short, default)
            kept.append(f"# {text} Default: {default or 'unset'}\n"
                        + (f"{name}={active[name]}\n" if name in active else f"#{name}=\n"))
        if kept:
            out.append(f"\n## {title}\n\n" + "\n".join(kept))
    dest = root / "variants" / edition / "usr/share/halogen"
    (dest / "options.allowed").write_text("\n".join(sorted(allowed)) + "\n")
    (dest / "halogen.env.default").write_text("".join(out))
    print(edition, len(allowed), "options")
