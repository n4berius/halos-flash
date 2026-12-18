# Roadmap

This page shows where halOS goes next, and in which order. The
[open issues](https://github.com/n4berius/halos-flash/issues) hold the details and are the source
of truth. This page gives the order. Items that this page does not list wait until after the
stable release.

How halOS uses each release channel:

| Channel | Used for |
|---|---|
| edge | every change on `main`; the test machine follows it |
| alpha | a new Halogen release or a milestone, not yet proven on hardware |
| stable | the recommended release; the owner cuts it from `main` |

`beta` and `rc` are older channel names. They still move with each stable release, so a machine
that follows one of them keeps getting the stable releases. There is no separate promotion step
any more (#207): the owner cuts a release from `main`, and the install test and the signature
checks gate it.

## Now: v0.23.4-3-stable is the recommended release

`v0.23.4-3-stable` is the current stable release, on Halogen 0.23.4. `main` publishes `edge` and
pins Halogen 0.23.4, with the Flash-Next, Qwen3.8-27B and Qwen4-35B-A3B checkpoints. What `main`
has gained recently:

- The `linux-next` work merged into `main` (#268): the `halos` console (a full-screen dashboard,
  recovery boot and lockdown), accounts (an admin and read-only accounts), first-boot setup on
  the display, and the one-question installer. Only parts of this have run on the test machine so
  far.
- `halosctl` and `halogenctl` rewritten in Go inside `halos`, then removed. Host settings (name,
  time zone, wired network) live in `halos` and the console.
- Halogen 0.23.2 to 0.23.4 (#282, #285): Qwen4-35B-A3B serves more requests at once and faster,
  and new settings (CORS, prompt prewarm, schema options, tool deferral), all off by default.
- Loom programs (#287): `flash pull` downloads and checks a Loom program, and the console can
  serve one.
- Preview models (#288): `halos preview pull|use|off` serves Inkling-2-Mini and Flint from
  Peonist's preview images, pinned by digest.
- More Qwen4-35B-A3B checkpoints in the Flash list (#286, #291, #295), and safer Flash downloads
  (#297): a download that stops never leaves a record that says "checked", and the Hugging Face
  token is only sent to downloads that need it.
- First-boot setup asks which model Halogen serves (#294), and the last setup screen explains how
  to connect from your own computer.

The test machine (freyja) is being reinstalled, so the hardware checks for the newest work are
pending.

## Next

1. Reinstall halOS on the test machine (freyja), then run the hardware checklist on the newest
   `main`: the console and its Settings, accounts, first-boot setup, the one-question installer,
   recovery boot and lockdown, Loom programs, the preview models, web search, and disk unlock from
   a tang server.
2. Keep `kernel-next` on the newest plain Linux build. A weekly workflow proposes each one, and a
   standing pull request merges `main` into it. When Fedora 45 ships that kernel itself, end the
   channel.
3. Finish the open work: the Halogen 0.23.5 and 0.23.6 updates, the console dependency bumps, and
   the project subagents for OpenCode.
4. Toward the long-term goal, a Talos-style appliance: no login shell and no package manager in the
   end, changes only through a signed-in admin, a read-only API and a built-in MCP server, mTLS,
   SELinux and trusted boot. SELinux for halOS's services, a metrics endpoint for Grafana, saved
   console settings and trusted boot are the next steps on this path.

## From the December 2026 review: deferred items

A review of the open pull requests (December 2026) found five must-fix items, now fixed on the
`claude/review-fixes` branch, and the deferred items listed here. The security and hardening items
each go in their own pull request, once the owner agrees. The version staleness in this file, in
`README.md` and in `AGENTS.md` (review items S12, S14 and N1) is fixed with this review.

Security and hardening (no performance cost):

- S1. The flash cleanup trap removes the checkpoint's record before the download container is
  removed, so a container that lingers could rewrite it. Swap the order.
- S2. `model pull` still sends the Hugging Face token to every repository. Give it the same
  gated-or-private rule the flash downloads now use.
- S3. A TPM-unlocked disk with an optional boot-menu password lets anyone at the keyboard reach a
  root shell. Make the boot-menu password required on TPM-only encrypted disks.
- S4. There is no scheduled update check, so a machine can quietly fall behind. Add a daily
  `bootc upgrade --check` timer and surface it in the console.
- S5. More zero-cost sandboxing for `halosd` and `halos-kiosk` (but not the options that would
  break rootless Podman and bootc).

Code quality:

- S6. Request and response size caps are inconsistent. Pick one documented set.
- S7. A stalled audit acknowledgement can stall every `halosd` change.
- S8. An HTTPS revert can fail silently while printing "the previous setting is back".
- S9. A malformed certificate request burns the one-time invite before it is validated.
- S10. The kiosk brute-force lockout counter can silently reset if its write fails.
- S11. The safer-download rule from #297 has three untested parts. Add the tests.

Docs and bookkeeping:

- S13. `CHANGELOG.md` has had no release heading since `v0.20.1-alpha.2`; the unreleased lines
  need to be sorted under their releases.
- S15. `RELEASING.md` describes the pre-#206 pipeline; update it to the single `build and test`
  job.
- S16. `GUIDE.md` says "seven" 35B checkpoints; the catalog has nine.
- S17. `THIRD-PARTY-NOTICES.md` is missing the console's Go dependencies, SearXNG, and a pointer
  to the checkpoint catalog licences.
- S18. `INSTALL.md`'s tested-hardware range ends at `v0.20.6`.
- S19. The subagents doc references an "NPU agent" and NPU tools that are not defined in the
  repo. Either add the agent or note it lives in the owner's local config.

Smaller fixes:

- N2. The flash-catalog enumeration misses the three newest checkpoints.
- N3. `GUIDE.md` still reads some `halosctl` references as live instructions; recast them as
  historical.
- N4. The `halos` recovery usage line omits `clear`.
- N5. The #297 docs still imply a token speeds up every download; a failed re-pull shows as
  "incomplete pull" with no source.

Also pending, and it needs the test machine: confirm that `halogen.service` starts again by itself
after a reboot. The repository does not show where it is enabled, so this could not be checked
from the source alone.

## Always

- Each new Halogen release gets a pull request from the daily check. When its checks pass, it
  ships as an alpha.
- Before the owner cuts a stable release, a soak test runs on the test machine.