# AGENTS.md: where halOS stands and how to work on it

This is the short, current guide for any coding agent (Claude Code, Codex and others) working
in this repository. `CLAUDE.md` imports it and then holds the long reference: every design
decision, every subsystem and every lesson learned. When the two differ, this file describes
the newer state; fix `CLAUDE.md` in the same pull request.

## What halOS is

halOS (formerly halogen-bootc) is a Fedora 45 bootc OS image, plus a USB installer, for one job:
running [Halogen](https://github.com/peonist-ai/halogen-flash-server) on a dedicated AMD Strix
Halo 128 GB server. It configures and deploys Halogen and never modifies it (closed source,
Peonist's EULA). Halogen's [docs](https://github.com/peonist-ai/halogen-flash-server/tree/main/docs)
are the authority on its settings: read them, don't guess.

The owner, n4berius, is not a programmer. Explain changes in plain language, keep pull requests
focused, and always say what was and wasn't tested, and whether real hardware ("freyja", the
owner's NPU-edition machine) was involved.

Long-term goal (owner, December 2026): a Talos-style appliance built on Fedora. Immutable and
API-driven, with no login shell, no SSH and no package manager in the end; the display shows only
the console; changes need a signed-in admin; a read-only API and a built-in MCP server; mTLS,
SELinux and trusted boot. It merged into `main` with `linux-next` (#268) and goes on there.

## Where it stands (December 2026)

- `main` pins Halogen 0.23.4 (Flash-Next, Qwen3.8-27B and Qwen4-35B-A3B checkpoints). Newest
  release: `v0.22.2-2-alpha`.
- The staged CI pipeline (#206) and releases from `main` without promotion (#207) are merged.
- `linux-next` merged into `main` on 2026-12-11 (#268): the console (`halos`, phases 1 to 5:
  recovery boot and lockdown included), accounts, first-boot setup on the display and the
  one-question installer are all on `main`. Only parts of it have run on freyja so far.
- The old bash tools `halosctl` and `halogenctl` are rewritten in Go inside `halos` and removed.
  Host settings (name, time zone, wired network) are in `halos` and the
  console. First-boot setup on the display makes the admin account when none exists (#245).
  The guided installer asks only which disk to erase and, with a TPM, if it encrypts it
  (optional; a TPM key), and first-boot setup adds the recovery passphrase. Accounts (admins with a password, read-only
  accounts whose devices only read, devices tied to an account) are done too.
- Open issues (labels `priority: high/medium/low`) and `ROADMAP.md` hold the order of the work.

## Branches and releases (owner's decisions, #206 and #207)

- **Trunk-based.** `main` is protected. Work on a short-lived branch and open a pull request
  into `main`. Never push to `main`, force-push it, or move release tags.
- **`main` publishes `:edge`**, and only after the VM install test and the signature checks
  pass for that exact image digest.
- **One long-lived branch**, `kernel-next`: `main` plus Fedora's newer test kernel. It merges
  `main` regularly and publishes `:kernel-next[-no-npu]`; `kernel-next-update` pull requests
  target it. `linux-next` merged into `main` (#268); its branch and channel are gone (`halos
  switch linux-next` is refused). Larger work goes in stacked `claude/*` pull requests into
  `main`, one each.
- **Releases** are cut by the owner from `main` only: Actions > Release > Run workflow (alpha or
  stable), or a new-style tag pushed by hand on a `main` commit. Tags look like
  `v0.22.2-1-stable` (`v<Halogen version>-<halOS number>-<stage>`; `scripts/next-tag.sh` numbers
  them). No promotion and no rc step any more. **Never create tags or releases yourself.**

## Standing rules

- **Keep open pull requests current.** After any pull request merges, update every other open
  pull request from its base branch (merge, never rebase or force-push) and fix its conflicts
  right away, without being asked. `CHANGELOG.md` (Unreleased) and `CLAUDE.md` are the usual
  conflicts. The long-lived branches follow the same rule: merge `main` into
  `kernel-next` after `main` moves. The `merge-conflict-resolver` subagent does this.
- **Never commit secrets.** The API key and the HF token live only on the machine, under
  `/srv/configs`. Never open or print them, also not on a test machine.
- **Stop on a refusal.** If GitHub or a registry refuses an action (403 from the session proxy),
  stop and tell the owner. Don't work around it.
- **No cross-run CI caches** (owner's decision, #122, reaffirmed #206). Artifacts pass only
  between jobs of the same run.
- **Merging is the owner's.** GitHub's auto-merge is on for the repository: the owner turns it on
  for a pull request, and it merges itself once the required checks pass. No agent merges a pull
  request, approves one, or turns auto-merge on or off.
- **Before asking the owner to merge:** run the `code-reviewer` subagent and fix or answer what it
  finds; also `security-auditor` when the change touches services, permissions, the firewall,
  containers, secrets, the installer, LUKS/TPM or network exposure. Hardening it suggests goes in
  its own pull request, once the owner agrees.
- **Every user-visible change** adds a plain-language line under **Unreleased** in
  `CHANGELOG.md` with its PR number, and keeps `ROADMAP.md` in step.
- **Naming:** **halOS** in prose, `halos-flash` where a name must be lowercase. Names that refer to
  Halogen the server stay (`halogen` user, `/srv/models`, `HALOGEN_*`). Peonist's trademark
  policy doesn't allow "halogen" in our product's name.

## The CI pipeline (`.github/workflows/build.yml`)

One job, **`build and test`** (`main`'s only required check), for pushes to `main`
and `kernel-next`, pull requests into those two (not stacked pull requests into
other branches; the update bots start their own run), and a weekly run. Its steps run in the
owner's order (December 2026):

1. See what changed: the line (`edge` or `kernel-next`) from the branch or the pull
   request's target, and what to build (`scripts/needs-build.sh`).
2. Checks: `tests/run.sh` (with shellcheck) and the Go tests.
3. The helpers: the whole of `Containerfile.helpers` in one build, on the Fedora base resolved
   once by digest.
4. Both editions' images (one kernel per line), saved as `oci-archive` files with their digests
   as job outputs.
5. A check of each image: its edition and kernel labels and the kernel arguments that turn the
   NPU on or off. Each image is tested once.
6. The USB installer of the NPU edition.
7. Its VM install test with Secure Boot: the one-question install (LUKS held by the TPM),
   first-boot setup on the display, TPM unlock, the tang server, and the UPS's forced shutdown. About 15 to 20 minutes. The no-NPU image gets no VM install (owner's choice).
   A new push cancels the previous run: don't push mid-run unless you mean to.

Then, on `main` and the long-lived branches only, on GitHub's runners: `push` (to a `-pending`
tag no machine follows), `sign` (cosign, keyless and halOS's key; the NPU image only with the
digest the install test passed) and `publish` (copies the signed digest to the channel). They take
the channel and kernel from the branch, and only the digests from the job.

`build and test` runs on the owner's self-hosted runner (`vars.HALOS_RUNNER`, default labels
`self-hosted`, `linux`, `x64`; Dependabot's and forks' pull requests on GitHub's), except the runs
that publish (`main`, `kernel-next`): those build on `vars.HALOS_PUBLISH_RUNNER`
(default `ubuntu-24.04`), so a signed image is never built where pull request code ran as root.
`publish` itself checks the NPU digest is the tested one, and the job checks the installed image
is the archive's (config digest). Every job that
holds a secret or a write token (`push`, `sign`, `publish`, release, refresh, the update bots)
runs on GitHub's runners (`vars.HALOS_TRUSTED_RUNNER`, default `ubuntu-24.04`), so pull request
code never shares a machine with the signing key (security audit of #216). Jobs clean the runner
after checkout and at their end, and never install or delete anything on that machine themselves:
`scripts/ci-runner.sh` does it only on GitHub's runners. `tests/static.sh` checks the split and
the order. Setup: `docs/RUNNER.md`.

Other workflows: `release.yml`, `refresh.yml` (weekly stable rebuild), and the update bots
`halogen-update.yml` (daily: a PR for a new Halogen release), `kernel-next-update.yml`,
`searxng-update.yml`, `flash-catalog-update.yml`.

Read a failed job's log with `gh api repos/n4berius/halos-flash/actions/jobs/<job id>/logs`
(only `gh api` works in cloud sessions). The `ci-triage` subagent does this for you.

## The console: `halos`

`src/console` (Go, Bubble Tea v2 and Lip Gloss v2, built and tested in `Containerfile.helpers`)
is one binary, `halos`, that is to become the only interface:

- `sudo halos console`: full-screen dashboard (Overview, Engine, Health with 30 days of history
  from `halos collect`, Storage, Logs, Settings). On the display it runs as a kiosk on tty1
  (`halos-kiosk.service`); changes need an admin's sign-in (PAM through `halos-auth`).
- `halosd` (`halos daemon`): root service on `/run/halosd/api.sock`. It runs only a fixed list of
  checked actions, one at a time. The console's Settings screen sends changes through it.
- `sudo halos settings` opens the console's Settings screen (the old curses screen is gone).
  Downloads (`flash pull`, `model pull`, the Settings screen's download rows) run as background
  jobs in halogen's service manager; `sudo halos pulls` lists, follows and stops them.
- Laptop client: the same `halos`, run as yourself. `scripts/build-client.sh` builds it for
  Linux (x86-64, ARM64); every `build and test` run keeps it as the `halos-client` artifact and
  releases attach it. Install to `~/.local/bin` or `/usr/local/bin`.
- Remote access: `halosd-remote.socket` on TCP 8733 with mTLS that halosd ends itself. Laptops
  enrol with a one-time invitation code (`halos remote enroll`), roles `admin` and `read`.
- `halos api …` (read-only JSON) and `halos mcp` (stdio MCP server, read-only tools).
- Recovery boot (password-protected GRUB entry) and lockdown (off by default for now) are
  phase 5 (#209, hardening #211).

**`halos` is the only command** (owner's decision, 2026-12-07). The two bash tools `halosctl` and
`halogenctl` were rewritten in Go inside `halos`, a group per pull request, then deleted with every
reference to them. Their commands kept their names: `sudo halos upgrade`, `sudo halos status`,
`sudo halos flash use`. New commands go into `halos` (`src/console`); halosd's actions run
`/usr/bin/halos`, and the console's screens run only `halos selftest --json`.

## Testing

- **Run `tests/run.sh` before every push.** CI also runs shellcheck: install it (`apt-get install
  shellcheck` in a cloud session) and run `shellcheck -x` on changed scripts.
- If `tests/run.sh` stops with "rm: command not found", the cloud sandbox's `rm` guard is on: don't
  get around it. Run `tests/static.sh` and the single tests you need, rely on CI's `build and test` job,
  and say which ran.
- Run only what failed while you fix it; run the whole suite again before you push.
- Go: `scripts/go-test.sh` (Caddy, needs network); `go test ./...` in `src/console`.
- Podman 6, systemd units, SELinux and Halogen itself can't run in a cloud session (cgroups v1).
  Rootless Podman 4.9.3 works for network experiments. Everything else is checked by CI's VM
  install test and, for hardware, on freyja. Say plainly which of these ran.
- `cmd | grep -q` under `set -o pipefail` fails at random on long output (SIGPIPE): write to a
  file and grep that.
- `tests/vm-login.py` types through QEMU `sendkey`: add long checks as `SCRIPTS` on the probe
  disk, not as typed lines; every new typed character needs a key mapping.

## Concurrency and resource management

When using the Freyja inference provider:

- Limit concurrent GPU-backed agents to 6, including the parent.
- Launch no more than 5 GPU-backed subagents simultaneously.
- Execute independent tasks in parallel when beneficial.
- Queue additional work until an existing agent completes.
- Avoid nested parallel delegation.
- Reuse existing agents when practical.
- Prefer the NPU agent for short summaries and text transformations.
- Use NPU classification, embedding, and reranking tools when appropriate.
- Avoid sending complete repository contents to individual subagents.

The NPU agent and the NPU classification, embedding, and reranking tools are not defined in
this repository; they live in the owner's local OpenCode configuration. Use them only where
that configuration is set up.

## Subagents (`.opencode/agents/`)

Defined for OpenCode as `.opencode/agents/<name>.md` (each file pins its model). Older Claude
Code copies live in `.claude/agents/` and lag behind; the OpenCode ones are the source of
truth. All are narrow and have the fewest tools they need. Reviewers and debuggers only read
and report; the session that called them makes fixes.

What the permission rules enforce, honestly. Hard rules OpenCode applies itself: the edit tool
(except where an agent is meant to write), the `subagent` tool, GitHub's write tools (every
`github_*` action except `get`/`list`/`search`/read ones), and reads of `/srv/configs` and
`/var/srv/configs`. Best effort, matching command text and evadable: the `gh` write calls
(`-X`, `pr`, `release`, `-f`/`-F` fields) and the `git` force-push, tag, rebase and push-to-`main`
denials, plus the `git credential` and `gh auth token` denies. Prompt rules only, with no
enforcement behind them: starting other sessions or automations, running fork code, and
anything cleverer — so "stop on a refusal", "never push to `main` or tags" and "never run fork
code" carry real weight. On halOS the operating system itself guards `/var/srv/configs`
(0750, `halogen:halogen`).

Model split, all on subscriptions and the local server — no API tokens or credit balances
(owner's decision, December 2026): Claude's Anthropic models ride the Claude subscription
(`claude-agent/sonnet`, `claude-agent/opus`) for judgment work, freyja's local Qwen4
(free, no limits) for volume work, and OpenAI's GPT models for cross-checks a different family
is better at. Respect "Concurrency and resource management" above: at most five GPU-backed
subagents at once, and the NPU agent for short summaries.

| Agent | Model | Use it for | Changes files? |
|---|---|---|---|
| `code-reviewer` | Claude Sonnet (sub) | QA review of a PR or branch before the owner merges | No |
| `security-auditor` | Claude Opus (sub) | Security audit and no-cost hardening ideas | No |
| `ci-triage` | Local Qwen4 | A failed or slow GitHub Actions run: reads job logs, names the cause and the fix | No |
| `install-test-debugger` | Local Qwen4 | A failed VM install test: serial log, probe output, `vm-login.py` markers | No |
| `merge-conflict-resolver` | Local Qwen4 | After a merge, or when a PR shows conflicts: merge the base into open PRs (and `main` into `kernel-next`), fix conflicts, run tests, push | Yes (branch pushes only) |
| `halogen-bump` | OpenAI GPT | Finish a Halogen version update PR: FLAGS.md, the image's entrypoint and `models.txt`, option lists, docs | Yes (on that PR's branch) |
| `researcher` | Local Qwen4 | Upstream questions: what a pinned Halogen version supports, Fedora/bootc changes, with links | No |
| `second-opinion` | OpenAI GPT | Adversarial pass on a high-risk diff (installer, LUKS/TPM, network, secrets), a different model family from the reviewers; on the owner's decision only | No |
| `release-prep` | Local Qwen4 | Changelog/ROADMAP hygiene before a release, and the predicted next tag | Yes (`CHANGELOG.md`, `ROADMAP.md` only) |

## Where to find things

`CLAUDE.md` has the full layout table and how each subsystem works; `.claude/HISTORY.md` holds the
history moved out of it. In short: `Containerfile`
(the OS image), `Containerfile.helpers` (helpers built from source), `Containerfile.installer`
and `installer/` (USB installer), `files/` (everything copied into the image), `variants/`
(per-edition settings), `scripts/` (build, release and update scripts), `src/` (halOS's own
source), `tests/`, `docs/` (user guide `GUIDE.md`, `CLI.md`, `CLIENTS.md`; user docs follow the
`ste100` skill), `versions.env` (every pinned input).
