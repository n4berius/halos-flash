# Notes for Claude Code

@AGENTS.md

`AGENTS.md` (imported above) is the short, current guide: where the work stands, branches,
the pipeline, the console and the subagents. This file is the long reference.

halOS (formerly halogen-bootc) is a Fedora 45 bootc OS image, plus an Anaconda USB installer, for one job:
running [halogen-flash-server](https://github.com/peonist-ai/halogen-flash-server) ("Halogen")
on a dedicated AMD Strix Halo 128 GB server. It configures and deploys Halogen. It never
modifies Halogen itself, which is closed source under Peonist's EULA.

The owner, n4berius, is not a programmer. Explain changes in plain language, keep pull
requests focused, and say what was and wasn't tested. Halogen's
[official docs](https://github.com/peonist-ai/halogen-flash-server/tree/main/docs) are the
authority on its settings and behaviour. Read them instead of guessing, and link to them in
our docs.

Naming: the project is **halOS** in prose and the installer, and `halos-flash` where a name
must be lowercase (the image `ghcr.io/n4berius/halos-flash`, ISO and asset names). Names that
refer to Halogen the server stay: the `halogen` user, `/srv/models`, the
`HALOGEN_*` settings. Peonist's trademark policy doesn't allow "halogen" in our product's
name, but allows saying halOS runs Halogen.

## Ground rules

- `main` is protected. Work on a branch and open a PR. Never push to `main`, force-push it,
  or move release tags.
- Never commit secrets. The API key and the HF token live only on the machine, under
  `/srv/configs`.
- Releases are cut by the owner from main (Actions > Release > Run workflow, picking alpha or
  stable, or a tag pushed by hand on a main commit; `scripts/next-tag.sh` numbers it). No
  promotion since December 2026 (owner's decision, #207): every release builds main under the next
  number; no rc step (old rc and beta tags stay; the `rc` and `beta` channel tags move with every
  stable, so `halos switch rc|beta` still works with a note but isn't offered).
  Tags are `v<Halogen version>-<halOS number>-<stage>` (`v0.20.7-1-stable`, `v0.20.7-2-alpha`;
  owner's decision, #168): every release takes the next halOS number of versions.env's Halogen
  version (over every stage, published or not; restarts at 1 per Halogen version). Order
  (`channels.sh`, also `--sort [stage]`, which refresh.yml uses): version, number, stage; old-style
  tags (`-alpha.N`, `-rc.N`, bare, `-rN`) count as number 0, so the first new-style tag passes
  them. A hand-pushed tag (alpha or stable only) is built as it is; run again after a failure it
  reuses the signed image it pushed. New-style stables push their own exact tag; the plain version
  tag (`0.20.7`) moves in the channels job only with the stable channel, and is what refresh.yml
  rebuilds. A hand-pushed tag must be new-style. Nothing on a machine compares versions: bootc
  follows tags by digest, and halos only checks the shape (`rollback --to`, `npu`).
  `rollback --to <X.Y.Z>` follows the plain tag (no digest pin), like `npu` does; every other `--to`
  pins by digest, and `npu on|off` keeps that exact release. Don't create tags or releases yourself.
- After any pull request merges, update every other open pull request from its base (merge, never
  rebase) and fix its conflicts, without being asked (owner's standing rule; `merge-conflict-resolver` subagent).
  GitHub auto-merge is on; only the owner turns it on for a PR. No agent merges a PR itself.
- Branches (owner's decision, #206/#207): short-lived branches with pull requests into `main`.
  Two long-lived branches merge `main` regularly and publish their own channel: `linux-next`
  (larger work such as the console, before `main`) and `kernel-next` (main with the test kernel).
- If GitHub or a registry refuses an action (403 from the session proxy), stop and tell the
  owner. Don't work around it.
- Run `tests/run.sh` before every push. CI also runs shellcheck, which may not be installed
  locally.

## Layout

| Path | What it is |
|---|---|
| `versions.env` | Every pinned input: Fedora base, kernel-next's test kernel, Halogen version, digest and source commit, upstream file hashes, weights repo and revision, the 27B's repo, commit and file hashes, ISO builder and tool-eval-bench commits |
| `Containerfile` | The OS image. XRT is not in it: Halogen's image carries its own since 0.19.1 |
| `Containerfile.helpers` | Caddy, tool-eval-bench and the console (halogen-dashboard until linux-next dropped it), built from source (#122). `scripts/build-helpers.sh <dir>` builds it on the base by digest into `<dir>/tree` and records `<dir>/inputs` (the versions.env base, its digest and version label, both commits, a hash of its sources); each stage's `toolchain.txt` (#121) travels in the tree; `build.sh` takes `HALOS_HELPERS=<dir>` (else builds it first), refuses a folder whose inputs differ (`--check`), passes it as `--build-context helpers=` and builds the OS image on that same digest, so the libraries match. Each helper is a stage `out-<name>` holding only `<name>/` (the `helpers` stage copies all of them): `build-helpers.sh --part <name> <dir>` builds one (`--target out-<name>`), `--merge <dir> <parts>...` puts them together (same inputs, one known folder each, no links, all of `PARTS`), `--parts` lists them; `build.yml`'s `build and test` job builds the whole helpers stage once and hands the folder to both image builds; no cache crosses runs (`--part`/`--merge` and `ci-unpack-helpers.sh` remain for local use, no longer for CI). A new helper: a stage, its `out-` stage, `PARTS`, `TREE_FILES`. Locally, the caddy stage reuses its Go and module layers after a source-only change (`go.mod`/`go.sum` copied first, the source built with `GOPROXY=off`) and keeps Go's compile cache in a podman cache mount (`halos-caddy-go-build`; the tests are compiled with `go test -c` and the binary run directly, so they always run: plain `go test` reused a cached pass after a comment-only change); the caddy step runs the test binary and Caddy as nobody, who can't write to that cache (Go trusts an entry by its key). `release.yml` and `refresh.yml` still build it inside each job (they rebuild old tags, whose scripts lack `--part`) |
| `Containerfile.installer`, `installer/` | The live installer image, Anaconda defaults (storage layout for custom partitioning), branding and boot menu. One ISO (owner's choice, December 2026, #234): releases ship only the NPU edition's ISO, `halos-flash-<tag>.iso` (`release.yml`'s `iso` job has no edition matrix; its install test gates both editions' channels), and the edition is a setting after install (`halos npu off` or the console's Settings; `halos npu off` hands over); the boot menu names an edition only in a no-NPU ISO built by hand. `installer/guided/`: the guided install's kickstart and `plan-install` (#42) |
| `files/` | Copied into both editions: systemd units, `halogen-enroll-tpm`, `/usr/libexec/halogen/ups` (bash completion for all three in `usr/share/bash-completion/completions/`; `tests/completion.sh` fails when a tool gains a top-level command, or a `flash`/`model` subcommand, its completion doesn't offer; checkpoint folder names are written by halogen and its containers, so they are never passed to `compgen -W`, which expands `$(...)`: only plain names, matched by hand; under sudo completion runs as the admin, who can't read `/srv/models` (0750), so the names come from `/run/halos/model-names` (`model-names`, root, run by login-status every 30 s and by halos's `names_now` after a pull or removal: `find` as halogen with setpriv, folder and `*drafter*.hgn` names only, never file contents; plain names, no line breaks; each `find` under root's `timeout -k` and cut at 1000 entries, one per folder; start points are the folders, so a link at `flash` is never followed; 0640 group wheel), while a root shell reads the folders directly), `/usr/libexec/halogen/*` (`flash-checkpoint` and `model-pull` download your own checkpoints) |
| `variants/npu`, `variants/no-npu` | Per-edition kernel arguments, Quadlet drop-ins, the allowed-options list and default `halogen.env` |
| `scripts/` | `build.sh`, `build-helpers.sh`, `build-info.sh` (an image's build record, #121), `build-iso.sh` (`installer` or `iso` builds one half: `build and test` builds the installer image in the background on the base it resolved once (`HALOS_BASE`), beside the image builds while it loads the OS image), `ci-background.sh` (runs a slow CI step in the background and waits for it later: the install test's disk cleanup, VM tools, ISO builder pull and installer image), `package-iso.sh` (single-file release ISO), `release-info.sh`, `gen-options.py` (options from upstream `FLAGS.md`), `halogen-update.sh` (pins a new Halogen release), `size-report.sh`, `channels.sh` (which channel tags a release moves), `next-tag.sh` (the next release tag), `push-image.sh`, `sign-image.sh` (cosign signing), `kernel-next-update.sh` (moves kernel-next's pin to Fedora's newest plain build), `searxng-update.sh` (moves the bundled web search's SearXNG pin to its newest dated release), `archive-digest.sh` and `ci-unpack-helpers.sh` (build.yml; the second only for local use now), `ci-runner.sh` (free-disk, vm-tools and cleanup: installs and deletes only on GitHub's runners, checks and cleans on the self-hosted one; build and test runs on the owner's runner, `vars.HALOS_RUNNER` (the runs that publish on `vars.HALOS_PUBLISH_RUNNER`, GitHub's by default, security audit of #224), while push, sign, publish, release, refresh and the update bots stay on GitHub's, `vars.HALOS_TRUSTED_RUNNER`, owner's decision, #216) and `runner-setup.sh` (the runner machine's one-time setup, `docs/RUNNER.md`), `trim-modules.sh` (level 3 of the image-slimming report, run by the Containerfile after the kernel step: deletes the kernel's Wi-Fi, Bluetooth, sound, media (CEC kept for amdgpu), other GPUs', InfiniBand, CAN, WWAN, NFC and staging drivers, every module that then needs a missing symbol (`depmod -e`), and the firmware only those drivers named (`modinfo -F firmware` before and after); then checks amdgpu, amdxdna, the NIC, NVMe, XFS, dm-crypt and TPM drivers still resolve; the same step removes dnf5 with `rpm -e`, so no later step can install a package; `dracut.conf.d/20-halos-slim.conf` leaves network-disk, RAID and FC/iSCSI parts out of the initramfs and compresses it with zstd -19), `build-client.sh` (the laptop client `halos` for Linux x86-64/ARM64, see the console's phase 4), `go-test.sh` (the Go tests of `src/caddy` without an image build; needs network; `build.yml`'s `build and test` job runs it and `tests/run.sh` once, before the builds) |
| `files/usr/share/halogen/flash-catalog` | halOS's list of Flash checkpoints (name, family, by, repository, commit, file, licence, open/gated, GiB, about): Peonist's four (`official`, `qwen3.8-flash-next-ht43` at `HALOGEN_WEIGHTS_REVISION` (`weights`), and `27b`/`35b-a3b` pins) and Quat3rnion's and johnlockejrr's `.hgn` repositories (Flash-Next, plus Qwen4-35B-A3B: Quat3rnion's `Qwen4-35B-A3B-abliterated-Halogen` and `qwen4-35b-a3b-ht4-abliterated-mtp1207` (one repository, two checkpoints; their retired `qwen4-35b-a3b-abliterated-drafter-v1.hgn` is never taken, as a 35B pull takes only Peonist's draft-head names) and johnlockejrr's `ThinkingCap-Qwen4-35B-A3B-ht4-HGN`; a checkpoint file may have `mtp` in its name, only `*mtp.hgn` counts as a companion (pull and the update script); no 27B `.hgn` from them yet). `flash-checkpoint pull <name>` takes the listed repo, commit and file into `flash/<name>` (refuses `--revision`/`--as`/`--file`, a gated one without a token, another commit); `halos flash list [--all]`, `flash use <name>` (pulls first, one question) and the settings screen (`listed <name> yes|no` state lines, `--flash-catalog`; a chosen one not on disk is pulled before `use` when saving) read it; completion offers its names. `flash-catalog.sums` (name, path, LFS sha256 or `-`, git blob id or `-`, plus one `<name> @commit <40-hex> -` line, which `tests/static.sh` needs to equal the list's commit, `weights` read from versions.env, so ht43's need `flash-catalog-sums.sh qwen3.8-flash-next-ht43` after a weights pin; `scripts/flash-catalog-sums.sh [<name>...]` from HF's `revision/<commit>?blobs=true`, anonymous also for gated repos, skipping paths the pull never takes) holds every file a pull by listed name can take (the checkpoint, its own `.overlay.hgn`, top-level ngram/vision/drafter `.hgn`, plain `tokenizer/*`): the pull refuses a name without lines, sees only those files, refuses a listing that differs before downloading and checks each download against them (`pin=list`). `tests/static.sh` checks both files' format; `scripts/flash-catalog-update.sh` (`flash-catalog-update.yml`, Mondays 07:17 UTC) moves third parties' commits when the file is still there, updates open/gated, and adds new `.hgn` repos of the same authors when the file's header (a 104-byte range request; gated ones can't be read) names a known family and the card a licence (name: the repo's, or each file's when several), naming the rest with a reason; it rewrites the sums of moved and added names and lists the files whose hash changed |
| `files/usr/share/halos/search/`, `files/usr/libexec/halogen/search-*` | Web search (`halos web-search`): SearXNG's settings template, the relay's Caddyfile, and the helpers that make the settings file and the relay's image |
| `files/usr/share/halogen/npu-models.list`, `files/usr/share/halogen/option-kinds` | The console's Settings screen (`halos settings`): its list of Halogen's NPU models, and what each option takes (from FLAGS.md; check it with every Halogen pin: `halos settings --check-kinds`). The old curses screen `settings-tui` is gone |
| `docs/` | `GUIDE.md` (using the machine: settings, updates, each feature and its reasons; INSTALL.md holds only the installation, first boot and disk unlock), `CLI.md` (every command; update it with a command or option), `CLIENTS.md` (connecting apps and coding agents, and trusting the certificate per agent, from each project's docs and source) |
| `CHANGELOG.md`, `ROADMAP.md` | What each release changed (PRs add to Unreleased), and the order of the work ahead |
| `src/` | halOS's own source: `authenticode-check.py` (kernel-next's Secure Boot check at build time) and `caddy/` (`main.go`, `go.mod`, `go.sum`: Caddy with the DNS providers, built in the caddy stage; Dependabot `gomod`), and `console/` (`halos`, the console: Go, Bubble Tea v2 and Lip Gloss v2, built and tested in `Containerfile.helpers`' console stage into `/usr/bin/halos`; `scripts/go-test.sh` runs its tests; Dependabot `gomod`) |
| `tests/` | `run.sh` (fast checks, no GPU or network), `iso-install.sh` + `vm-login.py` (QEMU install test) |
| `.claude/skills/ste100/` | Write or rewrite user documentation in ASD-STE100 Simplified Technical English (#152): the rules, what never changes, and `check.py` (code, inline code, links and numbers as on main; every `#anchor` link resolves). Not for CLAUDE.md or `.claude/agents` |
| `.claude/agents/` | Subagents (table in `AGENTS.md`): `code-reviewer` (QA review before merge), `security-auditor` (audit, zero-cost hardening ideas), `ci-triage` (a failed run's cause from its job logs) and `install-test-debugger` (the VM install test) only read and report; `merge-conflict-resolver` (merges the base into open PRs and main into the long-lived branches, fixes conflicts; never rebases or merges a PR) and `halogen-bump` (finishes a Halogen update PR) change files on a branch |
| `.github/workflows/` | `build.yml` (also weekly, Thursday 05:37 UTC; pushes to main, `linux-next` and `kernel-next` and pull requests into them only, owner's choice; the update bots start a run on their branch): one job, `build and test` (main's only required check; owner's choice, December 2026, replacing #206's staged jobs), whose steps run in order: what changed (the line from the branch or a pull request's target: `edge`, `linux-next` (images tagged `linux-next`), `kernel-next` (also `kernel-next-update/*`: only the test kernel); `needs-build.sh` and `--iso`; publish only from main and the long-lived branches, never a pull request, and then always with the install test), `tests/run.sh` and the Go tests, the whole helpers stage in one build on the base resolved once by digest, both editions' images (saved as gzip `oci-archive` files when installed or published, their digests as the job outputs `digest-<edition>-<kernel>`, which no other job can change), a check of each image (edition and kernel labels, the NPU kernel arguments), the NPU edition's USB installer and its VM install test (LUKS, TPM, tang, the UPS's forced shutdown at the fourth boot, a recovery boot with lockdown at the fifth (linux-next); the no-NPU image gets no VM install, owner's choice), then `tested-npu-<kernel>` = the digest it installed. On main and the long-lived branches, on GitHub's runners: `push` (`skopeo copy --preserve-digests` of the archive to `<channel>-pending[-no-npu]`), `sign` (only after the job passed; the NPU leg only when `tested-` equals its digest; the only job with the signing environment and `id-token`), `publish` (refuses unless the branch's head is still `GITHUB_SHA`, verifies both signatures and the edition/kernel labels, then copies the digest to `edge`, `linux-next` or `kernel-next` `[-no-npu]`); all three take the channel and kernel from `github.ref`, never from the job (security audit of #216). `build-helpers.sh --part`/`--merge` and `ci-unpack-helpers.sh` are no longer used by CI. iso.yml was folded in (#206), `release.yml`, `refresh.yml` (weekly rebuild of stable), `halogen-update.yml` (daily: opens a PR for a new Halogen release), `kernel-next-update.yml` (weekly: a PR for a newer test kernel), `searxng-update.yml` (weekly, Wednesday 06:41 UTC: a PR for a newer SearXNG) |

## How the running system works

- Halogen runs as the rootless `halogen` user (UID 970) through a Quadlet in
  `/etc/containers/systemd/users/970/`, with linger on. `halos` wraps it, so run it with
  `sudo`. `halos model pull|list|remove` manages your own NPU checkpoints. `halos selftest`
  (`/usr/libexec/halogen/selftest`, root) runs the hardware checklist read-only; the VM
  install test runs it too and checks what a VM can pass.
- First boot: `halogen-prepare` (root) creates `/srv/models`, `/srv/configs`, `halogen.env`
  and the API key. `halogen-fetch` (user) pulls the pinned image, downloads models with `hf`
  inside that image, and runs Halogen's `verify`. Then `halogen.service` starts with the models
  read-only and never downloads (its container is on `halogen-internal`, see "Outbound network" below; before #120 it had network, audit F). Each restart of `halogen.service` reruns the fetch, which only downloads what's
  missing or changed.
- `halos-status.timer` runs `login-status` (root, sandboxed, writes only under `/run`) every 30 s:
  one line in `/run/issue.d/50-halos.issue` for the console login screen (agetty's `\4` fills
  in the IPv4 address; `agetty --reload` redraws on a change), the same with the hostname plus
  `halos version`'s channel/staged/rollback lines (cached 10 min) in `/run/motd.d/50-halos`
  for SSH (no `wall` since #256: it printed over the console; the console shows a 20 s "Halogen is ready" box, `readyBox`). It reads as halogen with
  `setpriv` and `systemctl --user` on `/run/user/970`, not `runuser` or `--machine=halogen@.host`:
  both of those open a full PAM login (logind session, lastlog write, journal lines), far too much
  every 30 s. When `/health` answers it asks the service manager nothing else. Every run it also runs
  `model-names` (a few `find`s as halogen, each cut at 1000 entries) for tab completion under sudo. Before setup it says "waiting for setup".
- First-boot setup (#43): `prepare` touches `/var/lib/halogen/setup-pending` only when
  `halogen.env` doesn't exist yet (a new install, never an upgrade). `fetch-models` waits while it
  exists, up to `HALOGEN_SETUP_WAIT_S` (1800 s, counted with `$SECONDS`, not the marker's mtime:
  the wall clock jumps at first boot), then removes it and starts with the defaults. `sudo halos
  setup` asks TPM unlock (`halogen-enroll-tpm`), HF token (`halos hf-token`), and editing
  `halogen.env` the sudoedit way (root edits a private copy, written back as halogen; never an
  editor as halogen on root's tty), then removes the marker; `--skip` removes it at once. Step 4 (#145, #102's last step) offers HTTPS:
  it reads `https mode`; when `off` it asks, Enter = yes only while root's own
  `/var/lib/halos/new-install` is there (a regular file owned by the running user, `-O`; prepare
  writes it as root beside `setup-pending`, `ReadWritePaths` gained `/var/lib/halos`; halogen's
  `setup-pending` was the first version's signal, but it goes after 30 minutes or `--skip` and
  halogen can make or remove it: code review and security audit), removed once step 4 has run, so an
  upgrade or a later run defaults to no. Then it runs `"$0" https self-signed --yes` (no test hook:
  `tests/setup.sh` drives the real switch through fake `https`, `systemctl`, `curl`; the whole
  switch with its revert if Caddy doesn't come up; only the front door restarts), and a failure
  doesn't stop setup: it reads the mode again and says off, on-but-something-failed, or other;
  `invalid` gets its own line; any other mode is left alone; `--skip` never touches HTTPS. `show`
  now says to trust the authority per app, not in the system store (the guide's advice).
  `tests/setup.sh` pads every answer list with two closing `n` lines: `script` never passes the
  end of input on, so a question a test doesn't name would wait forever. The VM test still skips
  setup and turns self-signed on with its own step. The VM
  test checks the pending line, then skips. On the serial console, `agetty --reload` can swallow
  output written while the status changes, so the VM test saves such output to a file and prints
  it later.
- Settings screen (`halos settings`, owner's choice, December 2026: one screen, the old
  `settings-tui` (Python curses) and its tests are gone): on a terminal, as root, halos `exec`s
  itself as `halos console --settings` (`HALOS_CONSOLE` test hook), which opens the console on its
  Settings screen (`Init` then reads the model rows and the downloads too). `--editor` stays
  (root edits a private copy in `$TMPDIR/halos-settings.*`, written back as halogen through its own
  `mktemp` + `mv -fT` only if the file still matches, `envSaver`; INT/TERM/HUP noted, `checkSig`
  between steps, so the folder goes); `--no-restart` is gone (setup's step 3 runs plain `halos
  settings`; `n` in the console's review saves without a restart). `--state`/`--apply` are the
  console's (see the console paragraph). `--check-kinds` (`kindcheck.go`, `tests/settings.sh` for
  both editions, the halogen-bump agent): every option-kinds line readable (`kindProblems`: name,
  kind, a range `min..max` of numbers, on/off naming 0 and 1, a text length), every form one RE2
  compiles or the one look-ahead form `parseKinds` handles (Python's re is gone, so any other form
  would go unchecked), a line for every template option the allowed list has (not
  `HALOGEN_NPU_MODELS`), presets and halOS's template values that `Kind.check` accepts.
  The NPU checklist comes from `files/usr/share/halogen/npu-models.list` (from Halogen's NPU.md:
  update it with a Halogen pin that adds models) plus own checkpoints and any name the file already
  has; `halogen-spotter-0.6b` is left out (`guardOnly`). What each option takes:
  `files/usr/share/halogen/option-kinds` (tab-separated: name, kind
  `onoff|choice|int|dec|form|text`, accepted values/range/regex/length, presets, hint), read by hand
  from FLAGS.md and passed through `HALOGEN_OPTION_KINDS`; a Halogen pin that adds an option fails
  the tests until option-kinds has its line. The marker line `# Set with sudo halos settings`
  (and the old `halogenctl` wording) is how halosd's `editEnv` finds its block in existing files.
  Saved settings stay `/srv/configs/profiles/<name>.env` (halogen.env's text plus `#halos
  flash=<name>`), written by `--apply` as halogen, refused when `profiles` is a link.
- Background downloads (`pulljob.go`, owner asked with the settings change): `flash pull`, `model
  pull` and the console's downloads run as a transient unit in halogen's service manager,
  `setpriv … systemd-run --user --unit=halos-pull-<8 hex> --property=RemainAfterExit=yes
  --property=TimeoutStopSec=90 --property=RuntimeMaxSec=1d <helper> <args>` (the helpers, their
  locks, pins, hashes and verify are unchanged; `RemainAfterExit` keeps the exit status readable).
  Root's record `/run/halos-locks/pulls/<id>.json` (0700 folder; kind, args, by, started, stopped,
  ended); state from `systemctl --user show` through `r.manager` (setpriv + setsid), output from
  `journalctl -o json _UID=<halogen> _SYSTEMD_USER_UNIT=<unit>`, each line `cleanText`ed and cut;
  `name=`/`path=`/`fast=1` lines are for halos (not printed). Attached (the default) halos follows
  the job (`HALOS_PULL_POLL_MS`); Ctrl-C/TERM/HUP stop only the following (exit 130, the job goes
  on), `--detach` returns at once with `job=<id>`; after a followed success the old follow-ups run
  (namesNow, "To serve it", model pull's offer to edit `HALOGEN_NPU_MODELS` and restart under the
  GPU lock). A running job for the same kind and target is refused (75). `halos pulls [--json] |
  follow <id> | stop <id> [--yes]` (stop marks the record, then `systemctl --user stop`); ended jobs
  are forgotten after a day (unit `reset-failed`, record removed); a reboot loses both. halosd:
  `pull flash|npu <name|repo>` (`flash pull … --detach` / `model pull … --detach`, 2 min limit, so
  the 45-minute action limit never meets a download; a repository `owner/name` or, for flash, a
  plain name), `pull-stop <id>`, and the data action `pulls`. The console (`pullview.go`): the
  Flash list's `download` rows start one (Enter, asked first), show `pulling` with the size so far,
  `x` stops; NPU models' last line takes a repository; the "Downloads" row lists jobs; while one
  runs on the Settings screen, `halos pulls --json` is read every 3 s, and an end seen there says so
  and rereads `--state`. `tests/pull-fakes.sh` fakes systemd-run/systemctl/journalctl/setpriv for
  jobs. Not run on freyja: a real transient user unit, its journal lines, a reboot mid-download.
- Settings: users edit `/srv/configs/halogen.env` (or use the settings screen above). `render-config` keeps only the names in
  `options.allowed`, and `locked.env` wins over it. `halos config` shows the result.
  `halogen.env` is copied once and never changed by halOS. `prepare` rewrites
  `/srv/configs/halogen.env.example` (the edition's template) at every boot, `halos options
  [--new]` lists every option as set, commented or new, and each release attaches both editions'
  templates as `halos-flash-<tag>-<edition>-halogen.env.example`.
- API key switch: `HALOGEN_API_KEY_FILE=/run/secrets/halogen-api-key` left `locked.env`; `render-config`
  sets it unless root's `/etc/halos/api-key-off` is a regular file (anything else keeps the key; halogen
  can't write `/etc/halos`; a fixed path, no variable: render-config runs under halogen's manager, whose
  environment halogen can set, security audit; `tests/config.sh` runs a `sed` copy), and drops `HALOGEN_API_KEY`/`_FILE` from `halogen.env` (also blocked in
  gen-options). `halos api-key [status|on|off [--yes]]` (bare still prints the key; on/off need root,
  ask `is-active` over halogen's own socket, take the GPU lock before writing when Halogen runs, and
  restart only a running Halogen; `mv -T`, then a check, so a folder at the name never reads as "off"). The key file and its mount stay, so the engine collector, bench and the
  selftest keep sending it (Halogen's docs say it then checks no key; unconfirmed on freyja that a key sent anyway is accepted). Selftest `api-key`: a request with no key to 18731
  must get 401 while on (200 FAILs); off WARNs, and says "still asks" on a 401. A rollback to an image
  from before the switch has the key in `locked.env` again, so it is on. Halogen's docs: no key is
  required unless one of the two is set (FLAGS.md, configuration.md). Left for the owner (audit): Caddy
  accepting 8731 only from private ranges while off, `/metrics` blocked on 8731, a login-screen note.
- NPU models live in `/srv/models/npu/<model>`, with no version folder. Their files are
  checked against the hashes in the pinned image's `/opt/halogen/npu/models.txt`, so an
  upgrade downloads only what changed. Old `npu/<version>/` folders are moved across by
  `fetch-models`.
- Own NPU checkpoints live in `/srv/models/{decider,LFM,custom}/<name>`, put there by
  `halos model pull` (`model-pull`, which uses Halogen's `halogen-npu probe` to pick the
  folder; each of its containers mounts only that checkpoint's folder, the probe read-only). The
  fetch probes each path in `HALOGEN_NPU_MODELS` first in an offline container (`FETCH_MODE=probe`,
  models read-only, no token) and passes the answers to the download container as `OWN_BASES`,
  which never probes; then it fetches their NPU programs.
  These folders are mounted writable, because Halogen keeps a conversion beside the
  checkpoint only on a writable folder (on a read-only one it converts into /tmp at every start).
- Own Flash checkpoints (#56) live in `/srv/models/flash/<name>/`, put there by `halos flash
  pull` (`flash-checkpoint`). It lists the repo with the image's Python `huggingface_hub` at an
  exact commit, and downloads only the checkpoint `.hgn`, its overlay, the vision tower and
  `tokenizer/`. The lookup table (`qwen38-flash-next-ngram.hgn`) comes only when
  `flash_serve --resident-gib` says the checkpoint doesn't carry one. Then it checks the
  files against HF's hashes (LFS sha256, or the git blob id for small files), runs Halogen's
  `verify` on the `.hgn` files except the table (verify doesn't list the table as a file it
  takes), removes files an older pull left, and records everything in `halos.info`. A table
  identical to the official one is copied (a reflink, #131), not downloaded. `fetch-models` re-verifies the
  chosen checkpoint when `verified_with` differs from `HALOGEN_VERSION`, and renders with
  `HALOGEN_FLASH_FILE=/dev/null` so the choice never changes what is fetched.
  `status`, `flash list` and the selftest read `render-config --show` to say what is served.
  `flash use` writes `/srv/configs/flash-checkpoint`; `render-config` turns it into
  `HALOGEN_CHECKPOINT` (no longer in `locked.env`), falling back to the official file for
  anything unexpected, and drops `HALOGEN_VISION_TOWER` when the custom folder has no tower. The
  official checkpoint is always kept and fetched (owner decision). `flash check <name>` (#56):
  halos runs `flash-checkpoint check-prepare` (name, verify, corpus) while Halogen still
  serves, arms an EXIT trap (with `set +e`; it stops the named unit `halogen-flash-check` first,
  then starts Halogen only if it was running, before printing, since a dead terminal fails echo),
  stops Halogen (ppl needs the GPU), then `flash-checkpoint check` (that unit, `RuntimeMaxSec=3h`,
  output through a pipe with control characters removed; `--pipe` doesn't stop the unit on
  Ctrl-C, hence the named unit) runs Halogen's `ppl --json` with the official tokenizer on wikitext-2's test split
  (`/srv/models/flash/.check/`, fetched from HF's dataset viewer rows API and checked against the
  sha256 of the text Halogen's docs build from the parquet file, `bbf94c53…`), first `--ref-out`
  for the official checkpoint once per Halogen version, then `--ref --worst 5` for the custom one;
  results go to `halos.info` (`checked_*`) and `check.json`.
- GGUF repositories (#61): `flash pull` turns to `gguf_pull` when the repository has no `.hgn`
  candidate and has `*.gguf`, or `--file` names a non-`.hgn`. `gguf_builds` groups files (any
  folder depth) into builds, a split `<base>-NNNNN-of-MMMMM.gguf` only when complete, skipping
  `mmproj`/`draft`/`imatrix`; `--file` takes a build name or any of its files. Names matching
  `gguf_refused_re` (Q4_1, plain Q5_0 and Q6_K, Q2_K, Q3_K, IQ1, IQ2, TQ, BF16/F16/F32: Halogen's
  gguf.md, or larger than RAM) are refused before any download; `.gguf` is matched case-sensitively. Work folder `flash/.convert/<name>` (`convert-stop <name>` deletes it; a
  pull refuses a `convert.info` an old flash convert left there):
  `gguf/` (shards at the exact commit, only those not already there at their size), `head/`
  (`qwen38-flash-next-mtp.hgn` from `HALOGEN_WEIGHTS_REPO` at the pinned revision, sha256 from
  the same HfApi listing; halOS's fetch doesn't otherwise download it), each a mount of its own
  for the download container, then links, FIFOs, hard links and strays swept, each shard hashed
  (a mismatch is deleted). Space: download + GGUF size + 32 GiB. Convert: Halogen's
  `convert IN OUT` through `offline` in `gguf_convert` (named `halogen-pull-flash-<name>`, `--replace`,
  client in the background with traps that remove it, as `online`; GPU devices as Halogen's docs run it, no network, models
  read-only) with `--oom-score-adj=1000` (Halogen keeps serving; 137 says stop Halogen and pull
  again), `HALOGEN_MTP_HEAD` set, writing `out/<name>/model.hgn` (the only writable mount; anything
  else it leaves is removed, `HGN1` checked), `mv -T -n` to `flash/<name>` (refused if it exists),
  `halos.info` with `gguf=` and `converted_with=`, then `verify_dir` (which copies the official
  tokenizer). No vision tower. Only after verify passes is the GGUF deleted (unless `--keep-gguf`);
  a failed convert or verify keeps it. Folders a container owned are opened up (`open_up`, `chmod -R
  u+rwX`) before a sweep or `rm -rf`. `halos flash convert-stop <name>` deletes through
  `flash-checkpoint convert-clear` under the name's lock (it used to `rm -rf` as halogen unlocked).
  Not run on freyja yet: the conversion's memory and GPU use beside a serving Halogen, its time.
  Narrower convert container (owner agreed, merged only after a freyja try): `gguf_convert` runs
  its own `podman run` (not `offline`): the work folder `flash/.convert/<name>` read-only at
  `/models` (Halogen's image has `/models`, so nothing is made under `--read-only`'s root),
  `out/<name>` writable at `/models/out/<name>` (its mount point stands in the work folder),
  scratch as in `halogen.container` (`--read-only --read-only-tmpfs=false --tmpfs /run`, anonymous
  volumes `/tmp`, `/var/tmp`, `/root` on disk, `-v /dev/shm:/dev/shm`), both mounts
  `noexec,nosuid,nodev`, `model.hgn` chmod 0640 after the HGN1 check, paths `/models/gguf/…` and
  `HALOGEN_MTP_HEAD=/models/head/…`; GPU devices and `--ipc=host` stay (whether repack needs them:
  freyja). `tests/static.sh` exempts that
  one line from the prompt-cache mount rule. Left for the owner (security audit of #160): the draft
  head's sha256 in `weights.sha256` (needs huggingface.co, which the review session couldn't reach).
  GPU: `flash-checkpoint`'s `gpu_work` (halogen's
  `$HALOGEN_STATE_DIR/gpu-work.lock`, fd 6, closed for podman like fd 9): a conversion waits for
  it, `check-prepare` and `check` refuse with 75 while a conversion holds it (halos's
  `gpu_lock` is root's and covers only its own commands).
- Draft heads for own Flash checkpoints (owner's choice: official by default, a third party's when
  chosen): Halogen 0.20.7's entrypoint (`drafter_head`) uses `qwen38-flash-next-drafter-r2-ht4.hgn`
  beside the checkpoint only when `HALOGEN_CK_OVERLAY` is unset and the checkpoint's basename is
  `qwen38-flash-next-*.hgn`, and then also sets `HALOGEN_MTP_GATE_RULE=cost` and
  `HALOGEN_SAMPLED_GATE=cost`; own checkpoints (`model.hgn` etc.) got nothing. `render-config` now
  names `/models/<that file>` in `HALOGEN_CK_OVERLAY` for an own checkpoint, with both rules
  (`SAMPLED_GATE` only if halogen.env doesn't set it), unless `/srv/configs/flash-drafter` has
  `<name>=off` (built-in head) or `<name>=<file>`: a draft head file the pull listed as `drafter=` in
  `halos.info` (repo files matching `*drafter*.hgn`, hash-checked, not given to verify; a copy of an
  official draft head is reflink-copied, not downloaded), a plain file starting `HGN1`, else the
  official one. Skipped (built-in head) with a quality sidecar `<ckpt>.overlay.hgn` (`CK_OVERLAY`
  holds one file), a converted GGUF (header bytes 40..103 say gguf, as `check_sidecar` reads), a
  missing/linked official file, or `HALOGEN_CK_OVERLAY=none` in halogen.env (wins). `flash drafter
  <name> [official|off|<file>]` writes the line through `flash-checkpoint drafter` (name lock plus
  `flash-drafter.lock` for the shared list; `official` drops the line); `flash remove` drops it.
  #170: the name is optional (one argument that isn't a checkpoint is the choice for the served
  one); `official-r2` (stored as is) names 0.20.6's `qwen38-flash-next-drafter-r2.hgn` left in
  `/srv/models` (render-config: plain file, `HGN1`, else the official one); halos maps file
  names and paths (`/srv/models/<official name>`, `/srv/models/flash/<name>/<listed file>`, `/var`
  prefix too) to choices, a bare official name preferring the checkpoint's own listed file, and
  refuses anything else with the choices; `valid_name` refuses `off` and `official-r2` as names.
  With an explicit `CK_OVERLAY` path the entrypoint prints `overlay <path>`, not `draft head`; the
  selftest's `draft-head` reads Halogen's journal since `ExecMainStartTimestamp` (`--timestamp=unix`).
  Also skipped unless `halos.info` has `own_precision=1` (`verify_dir` records `flash_serve
  --resident-gib`'s third field: with a w4b-style checkpoint `CK_OVERLAY` selects the precision
  sidecar; pulls from before need `flash verify` once). `verify_dir` skips only `*drafter*.hgn`
  names listed as `drafter=` and never the `checkpoint=` file. For a checkpoint named
  `qwen38-flash-next-*.hgn` with a drafter under Halogen's names beside it (Peonist's layout),
  render-config says `none` (or the sidecar's path) outright where it names no draft head, since
  the entrypoint's `drafter_head` would pick the folder's file over off or a sidecar (code
  review). Pull removes links, hard links and non-files at `*drafter*.hgn` before its container
  gets the folder and before hashing (security audit). Left for the owner (audit P1, from before
  this): a failed pull leaves `halos.info` that its container could have forged.
  Whether the official head speeds up a fine-tune is unmeasured (bench on freyja).
- Unlock from a tang server (#44, clevis): owner's default is "TPM and tang" on a machine with a TPM
  (`halos tang-unlock on <url>... [--tpm and|or|off] [--thp <S256|S1>]...`; tang alone without a
  TPM). `/usr/libexec/halogen/tang-unlock` (helper) makes one clevis binding per server on
  crypttab's first volume: `and` = `sss {"t":2, pins: {tpm2: PCR 7 sha256, tang: [...]}}`, `off`/`or`
  = plain `tang`; any server unlocks alone. It checks the passphrase first (`PASSWORD` or a prompt,
  piped to `clevis luks bind -f -k -`; never `-y`, which skips clevis's thumbprint check), binds the
  new ones, then unbinds the old clevis tang slots (a failure unbinds what this run made); `and`/`off`
  then remove systemd's TPM token (`luksKillSlot -q` + `token remove`, no passphrase needed), `or`
  enrolls it when missing. The mode is read back from the header: `sss` with tpm2 = and, else a
  systemd-tpm2 token = or, else off. halos fetches `<url>/adv` (curl, `--proto =http,https`) and
  refuses `.local` names (no mDNS at boot) and shows the S256 thumbprints to compare with `tang-show-keys`, or takes `--thp` (S256 or S1); `--yes`
  needs `--thp`. `renew` rebinds the same servers and mode (after a PCR 7 change in `and`).
  `halogen-enroll-tpm` refuses beside `and`/`off`; setup's step 1 then skips the TPM offer and
  offers tang (default no) before SSH. Selftest `luks-tang` (PASS when every server answers `/adv`
  now, WARN otherwise; `luks-tpm` says "no TPM-only unlock" then). Initramfs: dracut modules
  `90halos-initrd-net` (network up/teardown, mask of `nm-wait-online-initrd`, shared with SSH
  unlock) and `90halos-tang-unlock` (depends on clevis, clevis-pin-tang/-sss/-tpm2; removes clevis's
  `cryptsetup.target.wants/clevis-luks-askpass.path`, so other machines boot as before;
  `halos-tang-unlock.service` waits up to 60 s for a crypto_LUKS device, greps `clevis luks list`
  for `tang`, then `halos-initrd-net up` and starts `clevis-luks-askpass.path`, whose agent retries
  every 0.5 s while the prompt waits; `SuccessExitStatus=SIGTERM`: switch-root stops it, often within a second
  on freyja's TPM unlock, and a oneshot killed by SIGTERM is otherwise "failed", listed at every login;
  `tests/static.sh` checks every initramfs oneshot that conflicts with switch-root). No kernel arguments. The Containerfile installs clevis,
  clevis-luks, clevis-dracut, clevis-systemd and tpm2-tools and checks the initramfs. VM test
  (NPU, LUKS): Debian's tangd as QEMU `guestfwd=tcp:10.0.2.100:80-cmd:tangd <keys>`, keys made by
  `tangd-keygen` on the runner, through a wrapper that sends tangd's stderr to `tang.log` (QEMU's `cmd:`
  gives the child the guest's socket as stderr too, and tangd logs each request before replying); third boot binds (and renews), fourth unlocks with no passphrase
  typed (`TANGJ`), fifth (no guestfwd) must ask. Not run on freyja yet. Security audit fixes: with
  several signing keys the person pastes the one `tang-show-keys` prints (never the first listed);
  any systemd-tpm2 token beside a tang binding reads `or`; `mode` exits 3 (`unknown`) on clevis tokens
  it can't read and halogen-enroll-tpm then refuses (fails closed); `PASSWORD` is unset after reading
  and not documented for users (sudo argv); the initramfs counts only non-removable, non-USB LUKS
  devices (USB asked with `lsblk -rsno TRAN`, the device and every device under it: lsblk reads TRAN
  through a `device` link a partition lacks, so a partition's own was always empty and USB
  partitions passed; whole-image audit, #165; SSH unlock's module and helper the same). Hardening
  (owner agreed, after #165's audit): `bind` with `and`/`or` and `halogen-enroll-tpm` refuse while
  Secure Boot is off (`tang-unlock secure-boot` reads the `SecureBoot-8be4df61-…` efivar's byte 5,
  `HALOS_EFIVARS` hook); only S256 thumbprints (43 base64url characters; `thumbprints` prints S256
  only); `bind` writes `/var/lib/halos/tang-unlock.keys` (`<url> <thp>` per line, root, 0600)
  after success, since `clevis luks list` shows only the url; `tang-unlock bound` prints it only
  while its url set equals the bound one; `renew` takes those keys without asking and refuses a
  server whose `/adv` no longer lists one (hint: `on` with the new key); the selftest's
  `luks-tang` WARNs on such a server; `/adv` is fetched and read by curl and jose as nobody
  (`setpriv --reuid=65534 … --no-new-privs`, skipped with `HALOS_FETCH_AS_ROOT=1` for the tests);
  an INT/TERM/HUP during `bind` unbinds what this run made (`undo_new`, plus a TPM token an `or`
  bind added) and keeps the old; after the new bindings are made, signals are ignored until the
  old slots and the TPM-only unlock are gone. Review fixes: every pair is checked before the first
  bind; `bind`/`remove` take `flock -n` on `<record>.lock` (two admins at once would remove each
  other's slots); the nobody fetch runs under `setsid -w` with no terminal on any fd (a hijacked
  curl/jose could otherwise take root's tty and read the passphrase typed next); clevis itself
  still fetches `/adv` as root at bind; a failed record write deletes the record; setup skips the
  TPM offer and binds tang alone while Secure Boot is off; every "key changed" hint names the
  current `--tpm` mode.
  Test hooks under sudo: `tang-unlock` and `halogen-enroll-tpm` unset theirs, and `halos` and
  `halos` unset every `HALOS_*`/`HALOGEN_*` variable, when `SUDO_COMMAND` is set (sudo's
  env_reset already drops them; this covers a sudoers `env_keep`); `halos` and
  `halogen-enroll-tpm` are `#!/bin/bash -p` like halos.
- `halos power [low-power|balanced|performance]` (#83) saves the firmware's ACPI platform profile in
  `/etc/halos/platform-profile` and sets it at once; `halos-platform-profile.service` (root, oneshot,
  at boot and after resume, skipped without `/sys/firmware/acpi/platform_profile`) runs
  `/usr/libexec/halogen/platform-profile apply`, `performance` when nothing is saved (Halogen's
  troubleshooting.md: its numbers at about 85 W; one owner's machine about 70 W at balanced against
  127 W at performance). `70-halos-platform-profile.rules` starts it again when the kernel's
  `platform-profile` class device appears, in case the driver (likely `amd_pmf`) loads after the
  unit ran (its condition then skips it; freyja has `platform-profile-0`). The unit may write only
  that file (`ProtectKernelTunables` + `ReadWritePaths`, no capabilities; checked on freyja). Only the three names,
  and only those the firmware lists in `platform_profile_choices`. The image has no
  power-profiles-daemon or tuned to fight it. freyja ships at `balanced`; `performance` read
  prompts about 22% faster (pp2048 1876 against about 1530 tok/s).
- `halos bench [--quick]` (#15, `/usr/libexec/halogen/bench`, as halogen) runs Halogen's own
  `sweep` (`/halogen/tools/halogen-bench.py --json`, an HTTP client) in the pinned image against the
  running server: `--network=host` only, read-only, no mounts, devices or capabilities, the API key
  through the environment. Halogen's `bench`/`sweep` image modes start their own engine, which
  would need Halogen stopped, so they aren't used. Reports (text + JSON, with versions, BIOS, kargs,
  fabric clock, platform profile, checkpoint and settings minus keys) go to `/srv/configs/bench/`.
  The tool's prompts are the same every run (`lead_line(i)`), so the prompt cache on disk answered
  every prefill from the second run on (freyja: 0.2 s at every length, 165,593 tok/s at 32K). It now
  runs through `/usr/share/halogen/bench-cold.py` (passed with `python3 -I -c`, so still no mount),
  which loads the tool as a module, prefixes `lead_line` with a per-run `Run <12 hex>. ` and wraps
  `ask` to record `timings.cache_n` of each prefill pass (one token, 256+ prompt tokens) into the
  JSON's `halos_cold.passes`; the report warns when a pass is over half cached, and only reports
  with `halos_cold` are compared. It refuses a tool without `lead_line`/`ask`/`main` (check at each
  Halogen pin). Checked against upstream's real `halogen-bench.py` and a stand-in prefix-cache server.
- `halos bench tools [--quick]` (`/usr/libexec/halogen/bench-tools`, as halogen): tool-eval-bench
  (SeraphimSerapis, MIT; `TOOL_EVAL_BENCH_COMMIT`/`_VERSION`, v3.1.0) against 18731 with the key in
  `TOOL_EVAL_API_KEY`. Its Python source comes from `Containerfile.helpers`' `tool-eval-bench` stage
  (no web page; `_version.py` written there) into `/usr/lib/halos/tool-eval-bench`, run by the
  `-I` launcher `/usr/libexec/halogen/tool-eval-bench`; its libraries are Fedora's (python3-httpx,
  -pyyaml, -rich, -dotenv); the build compiles it and runs `--dry-run --short` and `--version`.
  Full = `--trials 3 --temperature 1.0 --seed 42` (johnlockejrr's leaderboard space: no licence,
  so only its settings are matched), quick = `--short`. It runs in `/srv/configs/bench/tools`
  (its own `runs/` and `data/benchmarks.sqlite` land there; it reads a `.env` there or above).
  Progress from its stderr JSON events; categories over three runs from `per_scenario` means and
  the events' scenario→category map. Earlier results are compared like `bench`'s (shape-checked,
  stamp names only). Accuracy benchmarks are next (BenchKit Apache-2.0 ships GPQA in plain text
  and runs HumanEval code on the host; lm-evaluation-harness MIT).
- `/srv` is `/var/srv` on bootc. The installer makes LVM volumes for `/`, `/var`, `/var/log`,
  `/var/log/audit`, `/var/home`, `/var/srv/configs`, `/var/srv/logs` (4 GiB, #107) and `/var/srv/models`. The guided install
  names them `halos-root`, `-var`, `-log`, `-audit`, `-home`, `-configs`, `-logs`, `-models` (VG `halos`);
  older installs keep Anaconda's `<product>_<hostname>` names (freyja: `halogen_freyja`).
- Console (phase 1 and 2 of the owner's console plan, Claude Doc "halOS console: one TUI and a remote
  client"): `sudo halos console` (`src/console`) is root-only (phases 1 and 2 were read-only; changes go through halosd since phase 3). The owner means to
  retire the old bash tools, so it reads the machine itself (`native.go`): bootc's `status
  --format=json` and `release.env` (at start and on `r` only: bootc is under the os-update audit
  key), systemctl (`--user is-active` as halogen: uid 970, `XDG_RUNTIME_DIR`, its own session),
  root's files under `/etc` and `/var/lib/halos`, and Halogen's files (`/srv/configs`,
  `/srv/models/flash/*/halos.info`) only as halogen, by running itself (`halos _read <file>`:
  `O_NOFOLLOW|O_NONBLOCK`, no link in any folder on the way, plain files only, 1 MiB or a given
  count, 5 s), every 30 s. It mirrors render-config's checkpoint choice (auto by memory; a name
  without `halos.info`, `verified=pass`, a `checkpoint=*.hgn` or that file = official), its API
  key rule (the web-search drop-in keeps the key) and its quote stripping, but doesn't run it. Only
  `halos selftest --json` is still called (one JSON object per line: header, checks as
  they run, summary; on fd 3, everything else to /dev/null; `as_owner`/`run`/`run_alone` close fd 3
  so nothing run as halogen can write to or hold the report). halos-engine.service's
  `/run/halos-engine/snapshot.json` (never Halogen's `/metrics`: one reader only, the collector; the
  Engine screen draws all of it: info, `/cache`, the latest sample, NPU models loaded, events
  (newest first); its `recent` sparklines for spans up to 4 min, the collector's history files for
  the Health history, see "Engine collector" below), Halogen's `/health`
  when the collector is stopped, `journalctl -o json -f`, `/proc` and AMD's DRM/hwmon sysfs. Storage lists every mount from `/proc/self/mountinfo`
  whose source is under `/dev` (no network file system, whose statfs could hang), once per
  major:minor (the device's own top folder wins, so bootc's bind mounts of `/sysroot` don't show). Every
  string drawn goes through `clean` (an allow-list: graphic characters and space; format characters
  go). Commands run in their own process group, killed whole at their limit or on quit, with
  `WaitDelay`; HTTP follows no redirect and no proxy; journal lines over 1 MiB are skipped; user
  units show as `<uid>/<unit>`, self-given names in brackets. Settings screen (`settings.go`,
  `settingsview.go`; owner asked for a "fake edit" to make real later): halOS's switches read
  where the halos commands keep them (the UPS line's target only, never its password), and
  every option of the installed `halogen.env.default` with `halogen.env`'s value, `option-kinds`
  (the checks the old settings-tui had, `value_ok` and `Kind.check`, lengths in characters; RE2 has
  no look-ahead, so `(?!.*(X)).{a,b}` is checked as "no X, a to b characters", and
  `halos settings --check-kinds` fails on any other form it can't compile), `locked.env`, and halogen.env names that are ignored. Enter opens a pick list or a
  typed value; an accepted value goes into `m.preview` only. The model group (`halsetup.go`,
  `halsetupview.go`; owner asked it to act like the old settings-tui, which it replaced): Flash checkpoint by family and
  author, draft heads, NPU checklist, saved settings, `?` help, from `halos settings --state`
  (`setupstate.go`: JSON of the checkpoints' state plus halogen.env, its sha256 and up to 50
  profiles, read as halogen; the flash catalogue and npu-models.list from /usr). Option edits and
  model changes wait (`m.preview`, `m.hs`); `S` reviews them and sends halosd's `settings-save`
  (the change set as one JSON argument, `changesOK` checks it, stdin to `halos settings
  --apply`, which refuses a stale env sha and a checkpoint not on disk and then runs
  `applyChoices`: one restart; the journal/audit line names settings, never values). The
  30 s refresh rereads only the list; Settings entry, `r` and a save reread the state too.
  History (`history.go`,
  `healthview.go`): `halos collect` is `halos-history.service` (DynamicUser, its StateDirectory
  `/var/lib/private/halos-history` only, no network, `ProtectProc=invisible` but not
  `ProcSubset=pid`, which hides /proc/stat, nor `PrivateNetwork`, which would hide the host's
  `/proc/net/dev`); every 10 s a row of CPU, memory, swap, disk B/s (whole disks with a
  `/sys/block/*/device`), network B/s (interfaces with a device link), GPU, GTT, temperatures,
  power, load into `raw-<UTC day>.csv` (kept 2 days) and minute averages into `min-<day>.csv`
  (30 days); it refuses root or no `STATE_DIRECTORY`. The console reads them as root with
  `O_NOFOLLOW|O_NONBLOCK`, plain files, 16 MiB, numbers 0..1e15 only; spans over a day read the
  minute files. Selftest `history`.
  Phase 3 (owner: all phases, on the `linux-next` branch): `halos daemon` (`daemon.go`) is
  `halosd.service`, root, started by `halosd.socket` (`/run/halosd/api.sock`, 0600, enabled) and
  gone after 10 minutes idle (exits only when no action holds its lock). JSON lines; callers must
  be uid 0 (SO_PEERCRED); the journal names the caller's pid and login uid (it runs from systemd,
  so the halos audit rule, which needs an auid, doesn't record what it runs; `set`
  logs the name only). A fixed action list (`actions()`), each argument a listed choice or a
  checked word: `halos power|fail2ban …` (no `--yes`: they refuse it),
  `halos https off|self-signed|switch|npu|upgrade … --yes` (the command first: halos takes
  `$1` as the command), `halos api-key|records|cache|web-search off/bundled|flash use … --yes`
  (flash use only for a checkpoint with `halos.info`: halos would download a listed one first,
  past the 45 min limit), `restart`, and
  `set|unset` of a Halogen option (in `options.allowed`, not in `locked.env`, the kind's check)
  done natively: `editEnv` is settings-tui's `EnvFile` (`\s`/lstrip as unicode space), read as
  halogen (`_read`) and written as halogen by `halos _write <file> <sha256 before>` (no linked
  folder, `O_NOFOLLOW`, plain file, 1 MiB, refuses when the hash changed, `CreateTemp`+0640+
  rename). One action at a time (`TryLock`, else "busy"); each command in its own session,
  plain env (plus `SUDO_USER` from the caller's login uid, for halos's history), 256 KiB of
  cleaned output, 45 min limit (SIGTERM to the group so the scripts' traps put things back,
  SIGKILL 30 s later). Clients idle a minute, or not reading an answer for a minute, are
  dropped. The socket has its own folder (`/run/halos` is halos-status's RuntimeDirectory).
  `tests/static.sh` exempts halosd.service from `ProtectSystem=strict`/`NoNewPrivileges=yes`
  (it runs bootc, systemctl, firewalld; NNP would stop SELinux domain changes) but needs its
  `UMask=0077`, `LimitCORE=0` and the root-only socket. The ask screen repeats the scripts'
  own warnings (`api-key off`, `npu off`, `web-search bundled`), which `--yes` skips. The
  Settings screen (`apply.go`): after `try` accepts a value, `Setting.request` maps it to an
  action (SSH, unlock, UPS, HTTPS custom/Let's Encrypt and external search stay previews with
  their command), the editor asks (`e.ask`, what it runs and does), Enter/y sends it, and the
  answer's last lines become the notice, then the settings are read again; `R` restarts Halogen
  after asking. Selftest `halosd` (socket active, root's, 0600; `HALOS_API_SOCK` hook). The Go
  tests' `TestMain` makes the test binary stand in for `halos _read`/`_write`. `halos switch
  linux-next` is a channel (images from the linux-next branch, CI thread's work).
  Display (owner's end goal: no login shell; `halos console --kiosk`, `kiosk.go`):
  `halos-kiosk.service` (root, tty1, `Restart=always`, exempt from the sandbox rule like halosd,
  since the selftest's podman as halogen needs newuidmap) with `getty@tty1`/`autovt@tty1`/`kmsconvt@tty1`
  masked (Fedora's kmscon draws the ttys' prompts: its preset enables kmsconvt@tty1, alias autovt@, which took tty1 from the recovery shell in the VM test); tty2-6 keep agetty as the way back in for now, and the VM test (OCR) presses
  Ctrl-Alt-F2 when it sees the console. q/Ctrl-C do nothing; the journal (Logs, Overview's log)
  shows only after a sign-in; `apply` opens the sign-in first and sends `for:<name>`, which halosd
  logs and uses as `SUDO_USER` when the caller has no login uid. `L` signs in or out, 5 minutes
  without a key or 15 in all sign out. A change chosen before a sign-in is asked about again
  after it (`m.pending`: a passer-by could queue one for the next admin), a sign-in box idle a
  minute closes and drops it, wrong and non-admin answers read the same, and from the third wrong
  try the console waits (2 s doubling, at most a minute; no faillock, which a passer-by could use
  to lock the admin out of SSH). Ctrl-C in the editor acts as Esc, the selftest's `r` needs a
  sign-in, and the unit has `StartLimitIntervalSec=0`. The check is `/usr/libexec/halos/halos-auth` (C, `src/console/auth`,
  built with gcc and pam-devel in the console stage, 0700): stdin `<user>\0<password>\0`, PAM
  service `halos-console` (`/etc/pam.d`, system-auth), then wheel membership; exit 0 ok, 1 wrong,
  2 not wheel, 3 error. Selftest `kiosk`.
  The real display (#256, freyja's first boot with setup): kernel notices and systemd's status
  lines were drawn over setup and the boxes stacked. `sysctl.d/60-halos.conf` has `kernel.printk
  = 3 4 1 3` (only critical and worse on the console), `system.conf.d/60-halos.conf`
  `ShowStatus=error` (status lines only for failed units; the serial logs of the VM test lost
  them too), `udev/rules.d/70-halos-usb-power.rules` keeps AMD xHCI controllers (class 0c0330) at
  `power/control=on` at add and bind (freyja's c4:00.3 logged "Refused to change power state from
  D0 to D3hot" every second; that it is xHCI and the rule stops it: freyja), and the kiosk sends
  `tea.ClearScreen` when the setup step changes and on the first system tick 30 s after the last
  redraw (`Update` wraps `update`, `repaint`). On `TERM=linux` (`vt` in view.go, the kiosk's unit
  sets it) the selected tab is reverse video (bold black on the accent was dark grey on blue),
  a bar's empty part `─` in the dim colour (`░` is a dot pattern in the console font, the border
  grey is black in 16 colours), corners square and the pointer `>`; tests force `vt = false`.
  irqbalance stays (owner): on freyja it failed on 32 IRQs at start ("Permission denied", then
  "now unmanaged"): kernel-managed interrupts (one per CPU thread), whose `smp_affinity` the
  kernel creates 0444 (`irq_can_set_affinity_usr`), and Fedora's unit (`CapabilityBoundingSet=
  CAP_SETPCAP`, `PrivateUsers`) has no DAC override; not halOS's hardening, stock Fedora 1.9.5 does
  the same (upstream 2804ba1, unreleased, made it a debug line). `irqbalance.service.d/10-halos.conf`:
  `ExecStartPre=-+/usr/libexec/halos/irqbalance-bans` (root) writes `/run/irqbalance/halos-bans.env`,
  `HALOS_IRQ_BANS="--banirq=<n> ..."` for every IRQ whose file has no owner-write bit (the mode, not
  `access()`), read by `EnvironmentFile=-` and put on ExecStart (Fedora's `irqbalance.env` empties
  `IRQBALANCE_ARGS`); not `--policyscript`: Fedora's policy lets `irqbalance_t` run no shell and only
  scripts under `/usr/libexec/irqbalance` (`irqbalance_unconfined_script_exec_t`). A managed IRQ that
  appears after irqbalance started isn't banned (the selftest WARNs then). `tests/irqbalance-bans.sh`; the VM test's `IRQB` needs irqbalance active and no `Cannot change IRQ` since boot. Selftest `irqbalance` (counts both kinds, WARNs on a
  `Cannot change IRQ` since it started). Logs: a container's stderr (`CONTAINER_NAME`, or a `970/` unit) reaches the
  journal at priority 3 whatever it says, so `stderrLevel` takes the line's own level word
  (INFO/DEBUG 6, WARN 4, ERROR/Traceback/failed 3, else 6) and Warnings drops what it lowered. `isPoll` (sources.go) leaves the collector's own polls out of the console's log views and `halos api logs` (a `970/` unit, `GET|HEAD /cache|/metrics|/health` answered 2xx: every client comes from the same bridge address, so only the path tells them apart; `/v1/models` stays, real clients ask it; a second `/metrics` reader answered 2xx is hidden too). Since the collector polls about twice a second, `journalTail` asks journalctl for 20 times the lines wanted (at most 10,000), keeps the last N shown, and `followJournal` follows from its last `__CURSOR` (`-f --no-tail --after-cursor`; without a cursor, the old `-n N -f`); `halos api logs` uses it too.
  `halos remote`/`halos do` run `checkArgs` before asking (a bare `api-key` crashed `effect`).
  Read-only API and MCP (`readapi.go`, owner's end goal): `halos api status|engine|settings
  [filter]|history <span> [points]|logs <source> [lines]|selftest` (root, JSON) and `halos mcp`
  (stdio JSON-RPC 2.0, protocol versions 2025-11-25 back to 2024-11-05, the client's if known;
  tools/list, tools/call, ping; six read-only tools with `readOnlyHint`, arguments decoded with
  `DisallowUnknownFields`, structuredContent only for objects). No halosd action is reachable
  from either.
  Phase 4 (owner chose an mTLS API; SSH stays, keys only, until it works on freyja):
  `halosd-remote.socket` (TCP 8733, `FileDescriptorName=remote`, `IPAddressAllow` the private
  ranges, enabled; firewalld service `halos-api`, open) hands halosd a second listener; remote
  access is off until the first invitation: without root's `/etc/halos/remote-access` halosd
  closes each connection before TLS, and checks it again at each request (systemd refuses to
  start a socket while its service runs, `socket_test_startable` EBUSY, so an action inside
  halosd can't open the port: code review) (`listeners()` reads `LISTEN_FDNAMES`; halosd.socket is `local`). halosd ends
  the TLS itself (`remote.go`, TLS 1.3, `VerifyClientCertIfGiven`, keys reread at each
  handshake), so nothing stands between a certificate and what it may do; `privateAddr` checks
  the address again; at most 16 handshakes and 8 connections without a certificate (one
  request, 10 s each), the 1 s pause after a wrong enrolment outside `enrollMu`, temporary
  `Accept` errors waited out. PKI (`pki.go`) in `/var/lib/halos/api` (0700, files 0600, no links): a
  P-256 authority (20 years, never replaced: laptops pin it), a server certificate for the
  fixed name `halos-api` (2 years, renewed within 30 days), `clients.json`, `invites.json`.
  Enrolment: `client-invite <name> admin|read` (local only) gives a 24-character base32 code
  (4 = invitation id, 20 = secret, 15 minutes, once, 3 wrong tries end it); the laptop sends a
  CSR with HMAC(secret, tag‖CSR), the answer carries HMAC(secret, tag‖CA‖cert‖name‖0‖role), and the laptop
  also checks the server's certificate chains to that CA. Each request rereads the role
  (`clientRole`: serial, name, date), so `client-remove` cuts at once. `may`: a laptop never
  runs `local` actions (invite, remove, `remote on|off`); `read` runs only the `data` actions
  (`status`, `engine`, `settings`, `history`, `logs`, `selftest`, `clients`: `Response.Data`,
  no lock; `selftest` one at a time). The console takes an invitation code off the screen after 2
  minutes or at the display's sign-out (`expire`, at every key and system tick; security
  audit). Laptop: `halos remote enroll|machines|<machine> <action>` (enroll reads the code from a prompt or stdin's first line, never argv; the old `<code>` argument is refused with exit 2)
  (`~/.config/halos/hosts/<machine>`, written as a new folder renamed into place, refused when
  there unless `--replace`, checked before the code is used; `termSafe` on printed JSON); `sudo halos do` is the same
  against the local socket. Settings group "Remote access (devices)". Selftest
  `remote-access` (`HALOS_REMOTE_FLAG`, `HALOS_API_DIR` hooks). Left for the owner (audit):
  the read role sees `logs everything` and every setting; the inviter isn't recorded in
  clients.json (the journal has it); a `remote-filter` selftest line; shorter admin certificates. Laptop builds (#247; provenance: release.yml's `client-attest` job, the only one with `id-token`/`attestations: write` for it, no checkout, `sha256sum -c` against the client job's `sums` output (not the artifact's own list: any job of the run can overwrite the artifact; security audit) then `actions/attest` on the archives; publish checks the same output and publishes it as the `.sha256`; channels and publish need it; verify with `--signer-workflow …/release.yml`; a workflow_dispatch release records refs/heads/main, the tag's commit): `scripts/build-client.sh <dir> [<version>]` builds the client-only `halos` (`-tags halosclient`: `client_main.go` replaces `main.go`'s dispatcher with `remote`, `version` (`-X main.clientVersion`) and help; the script checks `halos status` answers "not in this build" with exit 2) static for
  linux/amd64 and arm64 (CGO off, `-trimpath -buildvcs=false -s -w`, reproducible tar.gz with
  README, LICENSE and module licences, plus a `.sha256` list; runs `halos remote` as a plain user
  when the host matches); build.yml's `build and test` keeps it as the `halos-client` artifact
  (30 days; `halos-client-unreviewed-pr<N>` on a pull request), release.yml's `client` job (no
  write token or secret, refuses a self-hosted runner, build and test's Go from `src/caddy/go.mod`
  with `GOTOOLCHAIN=local`, skipped for a tag without `src/console`) builds it from the tag;
  `channels` waits for it and `publish` attaches it when its `built` output says so. Left for the
  owner (audit of #247): build provenance for the archives, a client-only binary without the
  machine's root commands, the invitation code from stdin instead of the command line. Not yet: a macOS/Windows build of
  the client (the package is Linux-only), the TUI against a remote machine, SSH off.
  Phase 5 (#209; owner chose a password-protected recovery boot; lockdown off by default until the
  laptop client works on freyja): `recovery.go`. Recovery boot: GRUB's `user.cfg` (the boot menu
  password, `GRUB2_PASSWORD=grub.pbkdf2.sha512.100000.…`, PBKDF2 in Go's stdlib or the installer's
  `python3 -I`) and `custom.cfg` (`files/usr/share/halos/grub/custom.cfg`, first line `# halOS
  recovery boot`), which bootupd's static `01_users.cfg`/`41_custom.cfg` read (the Containerfile
  checks both, `blscfg` and `load_env`). The entry, shown only with `superusers` set and not
  `--unrestricted`, saves `halos_recovery` in `/boot/grub2/grubenv` and reboots; every boot
  entry carries the GRUB variable `$halos_recovery` (`kargs.d/20-halos-recovery.toml`), which
  Fedora's blscfg expands when it builds the menu (unset: nothing; a second `blscfg` in the same
  GRUB run makes no entries, `visible` flag, hence the reboot). `halos-recovery.service`
  (`ConditionKernelCommandLine=halos.recovery`; kiosk has the negation; exempt from the sandbox
  rule) clears it (`ExecStartPre`) and runs `halos recovery shell` (a banner, then `bash -l` as
  root) on tty1; `systemd.setenv=SYSTEMD_SULOGIN_FORCE=1` makes emergency mode usable too. BLS
  entries stay unrestricted (blscfg passes no users), so a normal boot never asks. `/boot` is
  changed only by `halos _boot <password|off|next|clear>` under `unshare --mount --propagation
  private`, which remounts `/boot` rw only when its mount namespace isn't PID 1's.
  `halos recovery status|password|off|next-boot` (root; password twice without echo, or one
  line on stdin). The guided installer asks for it (`boot_password` unattended) and its own
  `%post` runs `save-recovery <disk>` with the hash. Lockdown: halosd action `lockdown on|off`
  (local only, never a laptop: a stolen certificate must not reopen SSH; `on` refuses without the recovery boot) writes root's `/etc/halos/lockdown`;
  drop-ins `50-halos-lockdown.conf` give sshd.service/.socket, sshd@, getty@, kmsconvt@ (autovt@; lockdown's idle-prompt stop reads kmscon's children: only login/agetty with nothing under them) and
  serial-getty@ `ConditionPathExists=!/etc/halos/lockdown`; on stops them, off starts sshd when
  enabled and restarts getty.target. Selftest `recovery` and `lockdown` (`HALOS_BOOT`,
  `HALOS_LOCKDOWN_FLAG`). The VM test installs with a boot password (normal boots reach login,
  `RECOV`), then the no-NPU run's second boot is a recovery boot (`halos recovery next-boot`
  before upsmon's shutdown): root shell on tty1, switch cleared, lockdown on and off.
  Not done: lockdown by default, the TUI setting the password, macOS/Windows client.
  Hardening (owner agreed all ten audit ideas of phases 3 and 5): halosd's `needLogin` (on in
  `daemonMain`, off in tests; for the record, not a wall: a root process with no login uid may
  set its own): a change on the local socket needs the caller's login uid, or
  `for:<name>` sent from a process whose cgroup is `/system.slice/halos-kiosk.service`
  (`inUnit`); reads need none. Each change writes an `AUDIT_USER_CMD` record (`audit.go`,
  netlink; acct and cmd hex-encoded) and runs as `halos _as-login <uid> <argv>` (writes
  `/proc/self/loginuid` from the main thread, `init` locks it; refuses to run without it), so the halos exit rule records
  the admin. halosd.service adds ProtectKernelLogs, RestrictRealtime, native syscalls,
  `RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK` (not ProtectClock: its device
  list; not ProtectHome: /root). render-config ignores a value that, after one matching pair of
  quotes comes off, starts with a quote (podman's env file); settings-tui's `value_ok` and the
  console's `Kind.check` refuse it (`unmatchedQuote`). `lockdown` is a `local` action. Drop-ins
  for systemd-ssh-generator's `sshd-unix-local|vsock|unix-export.socket` (they start the packaged
  `sshd@.service`, which the build checks exists); lockdown stops them and off starts the
  `generated` ones. the recovery shell writes its own login uid 0 (no `PAMName`: a broken PAM stack
  must not take the last way in) and runs `bash --rcfile /usr/share/halos/recovery.bashrc -i`
  (`TMOUT=900`, not exported); VM `RECLOGIN 0 900`. cryptsetup `--test-passphrase` needs
  `--disable-external-tokens --token-type=halos-none`: else a TPM token unlocks and any
  passphrase "matches" (also fixed in tang-unlock). Boot menu
  password: the installer's `same_secret` (admin, root, LUKS), `halos recovery password`'s
  `sameAsOther` (cryptsetup `--test-passphrase` per crypttab volume, halos-auth for SUDO_USER).
  Selftest `recovery-switch` (grubenv's `halos_recovery`: none PASS, halOS's value WARN, else
  FAIL) and `debug-shell`.
- Go rewrite of halosctl/halogenctl (owner's choice, December 2026, linux-next: one `halos`, then
  both scripts and every reference go; one group per PR): group 1 (#218) is the release commands,
  `halos version|upgrade|switch|rollback|npu|power|history` (`src/console/oscmd.go`, a line-by-line
  port; the paragraph below describes their behaviour). halosctl `exec`s `${HALOS_BIN:-/usr/bin/halos}`
  for them (its test-hook loop drops `HALOS_BIN` under sudo); halos takes the same `HALOS_*`/
  `HALOGEN_*` path hooks, ignored when `SUDO_COMMAND` is set, plus `HALOS_FAKE_UID`.
  `tests/os-commands.sh` (halosctl's old tests for them) needs a halos binary: `HALOS_BIN`, else
  `go build`, else it skips; the Go test `TestOSCommandsScript` runs it with the test binary as halos
  (`HALOS_TEST_AS_HALOS=1` in `TestMain`). `tests/static.sh` checks every `"bootc", "switch"` in
  `src/console` passes `sigFlag`. halosd's actions and login-status still call halosctl (which hands
  over), so the halosctl audit key still records them. Direct runs: the exec rule
  `-F path=/usr/bin/halos -F perm=x -F auid!=unset -F euid=0 -k halos` (owner agreed, December 2026;
  `euid=0` leaves out the console's `halos _read`/`_write` copies started as halogen every 30 s;
  the VM's `AUDITHIT` third count).
  Group 2 (#220): `halos fail2ban|ups` (`src/console/netcmd.go`, same pattern; `--user` only with
  `ups on`). Under sudo, halos also drops every `HALOS_*`/`HALOGEN_*` variable from its own
  environment (`scrubHooks`), so the helpers it runs (`ups`, `platform-profile`) take none.
  `ups on` notes INT/TERM/HUP and puts the old settings back between steps on the main goroutine
  (`putBack`; a goroutine calling `os.Exit` raced the success path); the waits take
  `HALOS_UPS_NAP_MS`. The
  fail2ban tests moved to `tests/os-commands.sh`; `tests/ups.sh`'s command part needs a halos
  binary like it (`TestUPSScript`). The marker line `# halOS: written by sudo halosctl ups on`
  stays as it is: the helper's `target`, the selftest and the console find halOS's file by it.
  Group 3 (#221): `halos setup|ssh-unlock|tang-unlock|ssh-passwords` (`src/console/unlockcmd.go`;
  extra hooks `HALOS_SSH_UNLOCK`, `HALOS_TANG_UNLOCK`, `HALOGEN_DEV`, `HALOS_SSHD_DROPIN`,
  `HALOGEN_STATE_DIR`, `HALOGEN_CONFIGS_DIR`, `HALOS_HTTPS_HELPER`, and `HALOS_CTL` for setup's
  HTTPS step, which ran `halosctl https self-signed --yes` until group 4 moved HTTPS). halos reads
  stdin a byte at a time (`oneByte`, like bash `read`), so a helper it runs after an answer gets
  the rest of a piped stdin (a terminal already gives one line per read). `wait` runs root's
  helpers as bash ran a foreground command: on Ctrl-C/TERM/HUP halos waits for the helper (its
  traps undo a half-made tang binding or an HTTPS switch), then TERM/HUP end halos and Ctrl-C
  only when the helper died of it; `ups on` keeps its own handling (`r.trapping`). `tests/halos-bin.sh` finds or builds the binary
  for `tests/ssh-unlock.sh`, `tang-unlock.sh` and `setup.sh`, which still drive halosctl (which
  hands over); Go tests `TestSSHUnlockScript`, `TestTangUnlockScript`, `TestSetupScript`. The
  ssh-passwords tests moved to `tests/os-commands.sh`. Messages on the machine (helpers, selftest,
  login-status, installer) now name `sudo halos <command>` for these.
  Group 4 (#222): `halos https` (`src/console/httpscmd.go`; hooks `HALOS_HTTPS_ETC`,
  `HALOS_ENDPOINT_HELPER`, `HALOS_ACME_WAIT`, `HALOS_HTTPS_NAP_MS` (pause between tries; 0 in the
  tests, which then count the pauses' time instead of waiting)). The switch's INT/TERM/HUP revert
  is checked between steps (`r.trapping` while it runs; `tests/halosctl.sh` stops one). Caddy's
  last errors are read from the journal in Go (`caddyErrors`, no jq; each line through `clean`,
  cut by characters; `TestCaddyErrors`); a signal ends a pause at once.
  Hardening (#226, the audit of #222, owner agreed): letsencrypt sets `PR_SET_DUMPABLE 0`;
  `confirmOr(q, undo)` runs the helper's `discard`/`dns-discard` on INT/TERM/HUP at the question
  too (`readGuard`, also behind `readSecret`: the signal goroutine and `end()` share a lock, and a
  late signal is raised again with its default action); `httpsLock` flocks
  `$HALOS_LOCK_DIR/https.lock` (`/run/halos-locks`, halogenctl's GPU lock folder; tests' own via
  `tests/halos-bin.sh`) for every change; `httpsApply` notes signals from `commit` on;
  `httpCode` runs `curl -q --noproxy '*'`. halosctl is now only a shim that `exec`s
  halos for every command (unknown ones get the usage, exit 2); setup's HTTPS step runs
  `HALOS_CTL`, default `/usr/bin/halos`. halosd's actions still name halosctl (its audit rule),
  until the final removal.
  Group 5 (#229, owner chose flat names, the same as halogenctl's): `halos status|start|restart|
  stop|logs|fetch-logs|doctor|config|options|selftest|api-key|hf-token` (`src/console/enginecmd.go`;
  `engineEnv` hooks as halogenctl's: `HALOGEN_CONFIGS_DIR`, `_MODELS_DIR`, `_STATE_DIR`,
  `_MEMINFO`, `_ALLOWED_FILE`, `_LOCKED_FILE`, `_ENV_TEMPLATE`, `_SEARCH_DROPIN`,
  `HALOS_API_KEY_OFF_FILE`; never one for the selftest's path). Every one needs root (halogenctl's
  bare `status` half-worked without). Halogen's files are read as halogen (`readAsOwner`: `runuser -u
  halogen -- env -C / timeout -k 1 5 head -c <limit>`, 4 KiB or 1 MiB, so a link to /dev/zero or
  a FIFO neither fills root's memory nor hangs it: security audit; halogen.env once a run), scripts run through `halogenRun` (systemd-run in
  halogen's manager, stdin /dev/null, output cleaned line by line: `cleanText` keeps tab and line
  breaks, a CR becomes a line break), `wait` takes an already started command; `status --json` is
  built in Go (no jq), same keys; `logs` takes only journalctl's `-n` forms (`all`, `[+]N`); `gpuLock` flocks the same
  `gpu.lock` as halogenctl's `gpu_lock` (75 when held). halogenctl's top `case` execs halos for
  them (root check with `id -u` first); `tests/halogenctl.sh` sources `tests/halos-bin.sh` (skips
  without a binary) and fakes `id`; Go test `TestHalogenctlScript`. Machine messages name `sudo
  halos <command>` for these; setup and halosd still run `halogenctl hf-token|restart|api-key`
  (which hands over) until the final removal.
  Group 6 (#231): `halos records|cache|web-search|bench` (`src/console/featurecmd.go`, added to
  `engineCommands` in `init`; `featureEnv` hooks as halogenctl's: `HALOGEN_RECORDS_DROPIN`,
  `HALOGEN_LOGS_DIR`, `HALOS_API_LOCAL_PORT`, `HALOGEN_CACHE_OFF_DROPIN`, `HALOS_SEARCH_CONF`,
  `HALOS_SEARCH_LOCAL_PORT`, `HALOS_SEARCH_WAIT`, `HALOS_FETCH_AS_ROOT`). `manager` is halogen's
  own service manager over its socket (`setpriv … setsid -w systemctl --user`), `managerActive`
  fails on any answer but running or stopped, `generated` reads `systemctl cat halogen.service`
  whole; root's drop-ins and `web-search.env` go through `writeDropin` (`.new`, 0644, rename);
  their comment lines now say `sudo halos …` (the selftest ignores comments). `cache clear`
  notes INT/TERM/HUP and acts on them between steps (exit 130), and a deferred start brings a
  stopped Halogen back whatever happens. `web-search edit` reads the settings as halogen with
  `timeout -k 1 5 head` (a FIFO can't hang it), edits root's private copy, and writes back only
  if the file didn't change. Every one needs root (halogenctl's `records` status and `stats` didn't).
  halosd's actions still run `halogenctl records|cache|web-search` (which hands over).
  Group 7 (#238): `halos settings [--editor] [--no-restart]` (`src/console/settingscmd.go`; the
  screen itself stayed `settings-tui` until the console's Settings screen replaced it; hooks as
  halogenctl's: `HALOGEN_SETTINGS_TUI` (gone with it),
  `HALOGEN_NPU_CATALOG`, `HALOGEN_OPTION_KINDS`, `HALOGEN_FLASH_CATALOG`). The flash catalog's
  readers (`listed`, `listedRepo`, `listedNames`, `listedThere`, `firstFetchDone`, `pullBlocked`,
  `pullListed`, `flashFamily`, `isPeonist`, `namesNow`) are in `src/console/flashcat.go` for the
  flash group to reuse. Halogen's files are read as halogen with the same `sh -c '[ -f ] && [ ! -L ]
  && head -c'` check, now under `timeout -k 1 5` for halogen.env too (only the saved settings had
  it); writes go through halogen's own `mktemp` + `mv -fT`. The private folder is
  `$TMPDIR/halos-settings.*` (0700), removed when halos ends (`tests/settings.sh` checks none is
  left; INT/TERM/HUP are noted for the whole command (`noteSigs`) and end it between steps
  (`checkSig` after each `asOwner`/read, 128+n), so the folder goes as bash's EXIT trap removed
  it; `wait` drains what came while a child ran). The marker line `# Set with sudo halogenctl settings` stays as it is: settings-tui and
  halosd's `editEnv` find their block in existing files by it. setup still runs `halogenctl
  settings --no-restart` (which hands over) until the final removal.
  Group 8 (#239): `halos flash pull|verify|check|list|use|drafter|convert-stop|remove`
  (`src/console/flashcmd.go`, on `flashcat.go`'s readers; `flash-checkpoint` still runs as halogen
  through `halogenRun`). `flash check` notes INT/TERM/HUP on a channel of its own with
  `r.trapping` set (so `wait` leaves them to it) and ends with 130 after the running step, as
  bash's `trap 'exit 130'` did, also when systemd-run handles a Ctrl-C itself; SIGPIPE is caught
  too (Go otherwise dies of a write to a closed stdout and runs no defer). The deferred clean-up
  stops `halogen-flash-check` and starts a Halogen that was running, with no terminal.
  `tests/completion.sh` reads flash's subcommands from `flashCmd`'s cases. halosd's `flash-use`
  still runs `halogenctl flash use` (which hands over) until the final removal.
  Group 9 (#240): `halos model pull|list|remove` (`src/console/modelcmd.go`; `model-pull` still runs
  as halogen through `halogenRun`; the `HALOGEN_NPU_MODELS` edit after a pull is halogenctl's awk
  script, run as halogen with `NEW` in its environment; `own-bases` is read with `readAsOwner`,
  folders listed as halogen with `ownerNames`). halogenctl is now only a shim that execs halos for
  every command (unknown ones get the usage, exit 2), like halosctl since group 4.
  Final step (#241, stacked on #240): `files/usr/bin/halosctl` and
  `halogenctl` and their completions are deleted; `completions/halos` completes every command
  (`TestCompletionTopLevel` checks its top-level list against `osCommands`, `engineCommands`
  and the console's own; `tests/completion.sh` the subcommands). halosd's actions run
  `/usr/bin/halos` (`Config.Halos`, which the console's selftest call uses too); setup's token,
  settings and restart steps run `HALOS_CTL` like its HTTPS step; login-status runs `halos
  version`. The audit exec rules on the two scripts are gone; the `halos` rule records direct runs
  and halosd's (run as `_as-login <uid>`: the VM's `ASLOGIN` third count reads `a1=fail2ban` from
  that key, `AUDITHIT` has two counts now). Markers: new files say `# Set with sudo halos
  settings` and `# halOS: written by sudo halos ups on`; the old wording is still recognised
  (an upgraded machine's files). `tests/halosctl.sh` became `tests/https-command.sh`,
  `tests/halogenctl.sh` `tests/engine-commands.sh`; every test drives `$HALOS_BIN`
  (`tests/halos-bin.sh`). Docs name `sudo halos <command>`; CLI.md says once what the old names were.
- Host settings (owner's end state: everything from the console; linux-next): `halos hostname
  [<name>]` (`hostnamectl hostname`, lower-cased; labels of a-z0-9 and dashes, 63 characters, not
  digits only, not localhost), `halos timezone [<Area/City>|list [<start>]]` (`timedatectl
  set-timezone`, the name must be a file under `/usr/share/zoneinfo` starting `TZif`; shown from
  the `/etc/localtime` link first). Both run `restorecon` on `/etc/hostname`/`/etc/localtime`
  first, and when the daemon is refused for rights (`refusedByRights`: access denied, not allowed,
  permission denied, read-only; any other refusal stands) halos writes `/etc/hostname`
  (`writeReplace`, which now fsyncs the file and folder) plus `hostnamectl --transient hostname`,
  or links `/etc/localtime` (`../usr/share/zoneinfo/<zone>`, a temporary name of its own renamed
  over it), relabels and says why (#256: on freyja after Anaconda's bootc install hostnamed said
  "Not allowed to update /etc/hostname" and timedated "Access denied"; cause not established,
  the AVC check is the owner's). Hooks `HALOS_LOCALTIME`, `HALOS_RESTORECON`. And `halos network
  [dhcp|static <addr>/<prefix> <gateway> [<dns>,...]] [--device <dev>] [--yes]`
  (`src/console/hostcmd.go`; hooks `HALOS_HOSTNAMECTL`, `_TIMEDATECTL`, `_NMCLI`, `_HOSTNAME_FILE`,
  `_ZONEINFO`, `_PROC_NET`, `_NET_WAIT_MS`). network changes the IPv4 settings of the active
  NetworkManager connection on the default route's device (else the only ethernet one, else
  `--device`), `802-3-ethernet`, DHCP or fixed only, under `$HALOS_LOCK_DIR/network.lock`; the
  type and the five `ipv4.*` values are read in one `nmcli -g` call (fewer lines or an error:
  nothing changes); static checks the gateway is another host address of the prefix (8 to 30),
  takes IPv4 name servers only (NetworkManager's `ipv4.dns` refuses IPv6), keeps the link's
  when none are given, sets `ipv4.ignore-auto-dns yes`. It applies with `connection modify
  --temporary` + `up`, needs the gateway's ARP entry complete in `/proc/net/arp` within 30 s (a
  UDP byte to port 9 makes the kernel ask: no ping needed; DHCP's gateway is the default route on
  that device), and only then saves (`modify` without `--temporary`), so a halos killed midway
  leaves the old settings on disk; a failure puts the old values back (temporary) and brings the
  connection up again, with nmcli's stderr in the message; INT/TERM/HUP are noted and acted on
  between steps (`netStop`), as `ups on`; one before the first change ends with 128+n, nothing
  changed. IPv6 is left alone. halosd actions `hostname`, `timezone`, `network-dhcp`,
  `network-static <addr> <gw> <dns|->` (`hostname` and both network ones `local`: halOS shows a
  dotted name as the API's address, so a laptop could point apps and their key elsewhere,
  security audit; a laptop could cut itself off); Settings group "This machine" (Host name, Time
  zone, Network (IPv4): `dhcp` or `static <addr>/<prefix> <gw> [<dns>,...]`). Tests:
  `tests/host-commands.sh` (fake hostnamectl/timedatectl/nmcli and `/proc/net`),
  `TestHostCommandsScript`, `TestHostRequests`, `hostcmd_test.go`. Hardening (security audit of
  #244, owner agreed all six, #248): `endpoint` uses a full name (set, DHCP's, `hostname -f`)
  only when `resolvectl query -4 --protocol=dns --synthesize=no --cache=no` gives one of
  `hostname -I`'s addresses (resolved and nss-myhostname always answer the machine's own name;
  no resolvectl = no name); `hostNameTaken` refuses `wpad`/`isatap` as the first label and the
  name or first label of the UPS's NUT server (`upsTarget`), tang servers (root's
  `tang-unlock.keys`, `HALOS_TANG_RECORD`) and external SearXNG (`web-search.env`'s upstream),
  addresses skipped (nss-myhostname would make the machine its own server; tang servers bound
  before the record existed aren't known; the reverse, a server named after this machine, fails
  each command's own probe); static sets
  `ipv4.dad-timeout 3000` (NetworkManager's default asks nobody; dhcp keeps the old value; the
  "Already" check ignores it; readConn reads seven fields); before the gateway check `ip -4 neigh
  flush to <gw> dev <dev>` (`HALOS_IP`; a failure reverts), since a STALE entry left from before
  has flags 0x2 in `/proc/net/arp`; audit watches `host-settings` on `/etc/hostname`,
  `/etc/localtime` (the link itself; timedated replaces it) and `/etc/NetworkManager`;
  `resolved.conf.d/60-halos.conf` `LLMNR=no`, `MulticastDNS=no` (Fedora's defaults are
  `resolve`/`no`: what closes is the outgoing side, a link device answering a one-part server
  name; the build checks the last value with `systemd-analyze cat-config`). A DAD conflict
  usually shows as the gateway check failing (`ipv4.may-fail` yes), which the flush makes
  reliable. resolvectl's later answer lines end in `-- link:` (strip it before the name prefix). Not run on a real NetworkManager, systemd or freyja yet: the VM test doesn't
  change them.
- First-boot setup on the display (owner's end state: the installer asks one question; linux-next,
  #245, stacked on #244): while root's marker `/var/lib/halos/first-admin` is a plain file
  (`armed`; written by the installer only when it makes no admin, from the one-question
  installer on: `save-first-admin`; `firstAdmin` swaps it for root's `/var/lib/halos/setup-resume`
  before the account joins wheel, so removing every admin later never reopens first-admin:
  security audit; while `setup-resume` and an admin exist the kiosk resumes setup at step 2 after
  a sign-in (a power cut mid-setup, Fable review H1); setup's last Enter sends `setup-done`
  (local, signed in), which removes both) and `admins()` (`src/console/accounts.go`: `getent group wheel`
  members plus `getent passwd` entries whose group is wheel's gid, root left out; an error counts
  as "an admin may exist") finds none, the kiosk (`setup.go`, `checkSetup` at start) shows five
  steps instead of the console: admin account (halosd `first-admin <name> <password>`, the only
  action that runs with no sign-in: `setup` actions pass the login rule from the kiosk's unit or a
  login uid, never a laptop; `firstAdmin` checks again under halosd's lock, `useradd
  --create-home --home-dir /var/home/<name> --user-group --shell /sbin/nologin` (an existing home
  folder is refused), `chpasswd` on stdin, then `usermod --append --groups wheel --shell
  /bin/bash` (so a cut in between leaves no admin without a password), `userdel --remove` on a fresh context if either fails after
  the account exists; reserved names and `halos-*` refused; "an admin exists already" closes
  setup and opens the sign-in), after which the new admin counts as signed in; boot menu
  password (`boot-password`, local: `halos recovery password` with the password on stdin through
  `runActionIn`, so `sameAsOther` checks it against SUDO_USER's); host name, time zone, network
  (#244's actions, through `m.apply`, so an ended sign-in opens the box). Esc skips steps 2-5,
  unchanged values aren't sent. Actions with `secret` never log or audit their last argument,
  `describe` shows it as `(password)` (footer, sign-in box, notices), and `runRequest` (`halos
  do`, `halos remote`) refuses them. A step's answer counts only for its own step (`stepSends`);
  after a sign-in mid-setup the panel asks the pending question.
  `Config.Getent/Useradd/Chpasswd/Userdel` are test hooks (`fakeAccounts` in `setup_test.go`).
  Not yet in setup: SSH/tang unlock, HF token, HTTPS. Not run on freyja. The VM test (H5) drives it
  on the display (below).
- Accounts (end-state step 4, owner asked 2026-12-07; `src/console/accountmgmt.go`, `accountcli.go`;
  linux-next): an account is a user of the machine. `admin` = wheel (home folder, password, signs in
  on the display and over SSH while it's on); `read` = group `halos-read` (`sysusers.d/halos-accounts.conf`;
  `useradd --no-create-home --home-dir / --shell /usr/sbin/nologin --gid halos-read`, password
  locked: never signs in). halOS manages only uid 1000-59999 users of those groups with a name
  `adminNameOK` takes (`accountRoles`, getent; admin wins over read). halosd actions, all `local`:
  `account-add <name> admin|read` (a new admin has no password yet), `account-password <name> <pw>`
  (`secret`, admins only, chpasswd stdin), `account-role <name> read` (only down: `gpasswd -a
  halos-read`, `gpasswd -d wheel`, `usermod --lock --shell nologin`; refused when wheel is the
  account's own group; up is refused, a read account has no home), `account-remove <name>` (its
  devices and invitations first, `removeAccountDevices`; `userdel --remove` only for an admin whose
  home is `/var/home/<name>`), `device-invite <account> <device>` (`newInviteFor`: the invitation
  and then `clients.json` carry `account`). Removing or demoting an admin needs another admin
  with a password (`otherAdmin`). `accounts` and `clients` are data actions with `admin: true`: a
  read device can't list them (`may`). Devices follow their account at every request
  (`remoteRole` in halosd's loop: the account's role caps the enrolled one, no account = no role;
  `who.user` and `loginUID` become the account's, so `_as-login` and the audit name the person);
  a device without `account` (enrolled before, or by `client-invite`) keeps its own role. Owner's
  choice 2026-12-10: dashboards such as Grafana sign in with a client certificate of a read
  account (not a token). CLI `sudo halos accounts [list|add|password|read-only|remove|invite|devices]`
  sends through halosd's socket (password asked twice without echo, or stdin's first line).
  Console: Settings group "Accounts" (Add an admin, Add a read-only account, Set a password, Make
  an admin read-only, Remove an account) and "Remote access (devices)" (Invite a device, Remove a
  device; the old "Invite a laptop" rows are gone). Rows with two values use `Kind.Then` (the
  editor's second step; the value is `first\x00second`); `Kind.Secret` types without echo, twice,
  checked with `adminPasswordOK`, and never goes into the preview or onto the screen. Review and
  audit fixes: demotion is `usermod --lock --expiredate 1970-01-02 --shell nologin` (sshd with PAM
  lets a key past a locked password, never past an expired account; read accounts are made
  expired too), then `loginctl terminate-user` (sessions keep wheel; also before `userdel`, which
  refuses an account with processes; `Config.Loginctl`, "" in tests); the home goes by path alone
  (an admin made read-only keeps `/var/home/<name>` until removed); halosd takes the kiosk's
  `for:<name>` only while `accountRole` says admin; the kiosk never offers an `account-*` or
  `device-invite` change chosen before a sign-in; `apiSettings` blanks "Remove an account" and
  "Remove a device" (read devices). Left for the owner (audit): `AllowGroups wheel` in sshd,
  the account's uid stored with each device, `By` recorded, `client-invite` retired or tied to the
  caller, refusing names that are already groups, a 1-2 s getent cache in `remoteRole`. Tests:
  `accountmgmt_test.go` (`fakeUsers`), `TestInviteScreen`. Not run on freyja or in the VM test.
- One-question installer (owner's choice, December 2026: the installer asks only which disk to
  erase; encryption: "TPM key now, passphrase at setup", and optional (owner, 2026-12-09)):
  `plan-install` without unattended answers (or unattended without `admin_user`) asks the disk,
  then "Encrypt the disk?": with a TPM 2.0 (`tpm_version_major` = 2, `HALOS_TPM_SYS` hook) "[Y/n]"
  (Enter = yes; unattended `encrypt=yes|no`, default yes), without one "[y/N]" (owner asked, #264:
  yes reads a passphrase typed twice with `read -rs`, put in `--passphrase=`, asked at every boot;
  unattended `encrypt=yes` then needs `luks_passphrase`), installs host name `halos`, root
  locked, no user, `finish=reboot`; when encrypting, Anaconda encrypts with a random 64-hex key (`od` of urandom), and a
  `%post --nochroot --erroronfail` runs `save-tpm <disk>` with the key in a here-document:
  `systemd-cryptenroll --unlock-key-file --tpm2-device=auto --tpm2-pcrs=` (no PCRs: the
  installer can't know the installed system's PCR 7), a check that the TPM token alone opens it
  (`cryptsetup open --test-passphrase --token-only --token-type systemd-tpm2`), then
  `--wipe-slot=password` (a failed wipe stops the install: a leftover slot reads as "set"). A second `%post` runs `save-first-admin`, which mounts `halos-var` and writes
  root's empty `/var/lib/halos/first-admin` (0600, folder 0750). The display's setup gains step
  3, "Disk recovery passphrase", only while `diskPassState` says `needed` (a LUKS volume of
  crypttab's first UUID line with a systemd-tpm2 token and no keyslot outside a token, from
  `luksDump --dump-json-metadata`), before the boot menu password (so `halos recovery password`'s
  cryptsetup check refuses the same secret); the passphrase can't be skipped; the boot menu
  password is offered only when `diskPassState` isn't `none` and is skippable, marked recommended
  (owner's choice, #264, over the security audit's: GRUB without `superusers` lets anyone edit a
  boot entry into a root shell while the TPM unlocks the disk): halosd action `disk-passphrase` (local, secret, sign-in needed)
  runs `halos disk-passphrase set` with it on stdin, which adds it with
  `systemd-cryptenroll --unlock-tpm2-device=auto --password` (`NEWPASSWORD` in its env), then,
  with Secure Boot on, rebinds the TPM to PCR 7 (`--wipe-slot=tpm2 --tpm2-pcrs=7`, `PASSWORD`);
  off: the no-PCR key stays and it says so. `sameAsOther` refuses SUDO_USER's password.
  `Config.Cryptenroll` hook. Selftest `luks-tpm-pcrs` (a systemd-tpm2 token with no PCRs) and
  `luks-passphrase` (no keyslot outside a token) WARN. The installer image adds `tpm2-tss`;
  `save-first-admin` labels what it makes `var_lib_t`. The unattended path with `admin_user` is
  unchanged (`tests/guided.sh` only). Untested on freyja: the TPM path, the marker, the setup step.
  VM test (review finding H5): `iso-install.sh`'s answers are `disk`, `finish`, `encrypt` only, so it
  takes this path; the first boot must unlock with no passphrase (save-tpm), then `vm-login.py`
  (`setup`/`setup-luks`) drives setup on tty1 by sendkey, waiting for each step's words by OCR
  (letters and digits only, `SETUP`; screenshots `setup-<n>.png`): admin `admin`, recovery
  passphrase `halogentest`, boot password, host name `halostest`, time zone `Europe/Berlin`,
  network kept. Every boot then signs in on tty2 as `admin` and runs `sudo -i` (root is locked).
  `SETUPCHK` checks the results (host name, zone, marker gone, `disk-passphrase status` = set, the
  passphrase opens the disk, one TPM token with PCRs `[7]`), then `halos timezone`/`hostname`
  from the shell, and no SELinux refusal naming them (`SETUPAVC 0`; `SETUPNOTE` says if halos's
  own fallback ran). SSH unlock comes from `halos ssh-unlock on --key` (probe disk's key) before
  `SSHU`.
- Updates are manual, since a reboot stops inference. `halos` (`src/console/oscmd.go`)
  handles the OS: `version`, `switch <channel>`, `upgrade`, `rollback [--to]`, `history`
  (`/var/lib/halos/history`), `npu on|off` (the other edition's tag on the same channel, or the
  same exact release pinned by digest; switch and `rollback --to` take the edition from what boots
  next, so a staged edition change survives; a staged digest's edition is read from the image label
  `io.github.n4berius.halos.edition` (set by `build.sh`), and they refuse when it has none, as
  images built before the label; `switch_to` refuses a tag whose image's label names the other
  edition, or the other kernel (`io.github.n4berius.halos.kernel`: `next` only for the kernel-next
  tags; the same key signs both, #165); NPU presence is read from PCI, 1022:1502/17f0, since
  the no-NPU edition's `amd_iommu=off` hides `/dev/accel`; bootc applies the kargs.d difference,
  to confirm on freyja). `halos` handles the engine and models. Exact release tags
  never move. Channel tags (`alpha`, `beta`, `rc`, `stable`, `edge`) do, and each one points to
  the newest release at least that stable (`scripts/channels.sh`), so a channel never moves
  backwards. The Halogen version tag (such as `0.19.1`) moves with stable releases and weekly rebuilds. The
  image's release name is `HALOS_RELEASE` in `release.env` and its version label (#40).
- Root never works inside halogen's folders: `prepare`, `halos` and `selftest` read and write
  there through `runuser -u halogen` (security audit P1/P2/P7). halos runs halOS's scripts as
  halogen only through `halogen_run` (`systemd-run --pipe` with stdin `/dev/null`, output piped
  through `sed` that drops control characters but tab), so they never hold root's terminal, and
  `dev.tty.legacy_tiocsti = 0` keeps keystroke injection off (Fedora's kernel already ships it
  off). `clean` also filters `status` (halogen's service manager writes its descriptions and
  status lines), and selftest's `say` drops control characters from every message. journalctl
  escapes control characters itself unless given `-a` or `-o cat`, which halos never uses. The two root boot units are
  sandboxed (`ProtectSystem=strict`, no network); verify and the model probe run with no network
  or capabilities; `sysctl.d/60-halos.conf` and `sshd_config.d/00-halos.conf` hold the no-cost
  hardening (after #165's audit, merged only after a freyja try: `dev.tty.ldisc_autoload=0`,
  `fs.protected_fifos=2`, `fs.protected_regular=2`, `kernel.kexec_load_disabled=1`; and more sandbox
  on `halogen-prepare` (Protect*, `PrivateDevices`, `RestrictNamespaces`, a capability set of
  CHOWN, DAC_OVERRIDE, DAC_READ_SEARCH, FOWNER, FSETID, SETUID, SETGID, AUDIT_WRITE, SYS_RESOURCE
  for its chown/chcon and runuser), `halogen-fabric-clock` (no `ProtectKernelTunables`,
  `PrivateDevices`: it writes the clock in /sys; `CapabilityBoundingSet=`, as root owns those
  files) and `halos-https-refresh`
  (`CapabilityBoundingSet=`)). The ISO builder is pinned by digest (`IMAGE_BUILDER` in `versions.env`).
- Every pushed image is signed with cosign by `scripts/sign-image.sh` (from main's copy, also when
  promoting old code), twice: keyless (public audit) and with halOS's key (`COSIGN_PRIVATE_KEY`
  and `COSIGN_PASSWORD` in the `signing` environment, open only to `main` and `v*` tags; only a
  job with `environment: signing` and only its step named Sign get them; public half in `files/etc/pki/containers/halos-flash.pub`
  and embedded in the script, `tests/static.sh` checks they match). containers/image can match a
  keyless signer only by email, not GitHub's workflow URI, so machines will check the key. Both
  are checked in the same job, including the classic `.sig` tag. Machines enforce it (#46 phase 2b):
  `/etc/containers/policy.json` defaults to reject (bootc refuses `--enforce-container-sigpolicy`
  when the global default is `insecureAcceptAnything`; it checks only that default), requires the
  key for `ghcr.io/n4berius/halos-flash` (`matchRepository`, so tags and digests both pass), and
  accepts every other registry and local storage through the transports' `""` scopes, as before.
  `registries.d/halos-flash.yaml` turns on `use-sigstore-attachments`, without which no signature
  is found. Every `bootc switch` in halos passes the flag; the installers' `%post --nochroot` binds the
  disk's top level (`/mnt/sysimage`) onto the new system's `/sysroot` (Anaconda's bootc install,
  unlike its OSTree one, doesn't) and runs `bootc switch --mutate-in-place
  --enforce-container-sigpolicy` chrooted there; an install whose spec is still
  `insecure` turns it on at its next `halos upgrade` (a switch to the same name, which also
  fetches the newest image). Oldest key-signed release: `0.19.1-alpha.3`.

- Unlock over SSH (#13): `files/usr/lib/dracut/modules.d/90halos-ssh-unlock` (added in
  `dracut.conf.d/10-halogen-tpm2.conf`) puts sshd (with `sshd-session`/`sshd-auth`, its privsep
  user and `/usr/share/empty.sshd`), `halos-ssh-unlock.service` (wanted by `initrd.target`,
  conflicts with `initrd-switch-root.target`) and (since #44, from the shared module
  `90halos-initrd-net`: `halos-initrd-net up|teardown`) `halos-initrd-net-teardown.service` in every
  initramfs. dracut's `network-manager`, `dbus` and network modules were already there. The image is
  the same for every machine, so keys can't be built in: at boot the service looks for an EFI
  system partition (type c12a7328-…) on a non-removable, non-USB disk (`{1..30}`, not `seq`, which
  the initramfs lacks), mounts it read-only and copies `/halos/ssh-unlock/{authorized_keys,
  ssh_host_ed25519_key}` to `/run`. Without them it exits: no network, no server. With them it runs
  `nm-initrd-generator -- ip=dhcp rd.neednet=1`, writes `/run/NetworkManager/initrd/neednet` itself
  (the generator doesn't; dracut's `nm-lib.sh` does only for kernel arguments, and
  `nm-initrd.service` needs it), starts `nm-initrd.service` and execs sshd on port 22
  (`/etc/ssh/halos-unlock.conf`: root only, `AuthenticationMethods publickey`, `UsePAM no`,
  `DisableForwarding`, `PerSourceMaxStartups 2`, `ForceCommand systemd-tty-ask-password-agent
  --watch`, which waits for the prompt and asks again after a wrong passphrase). Root needs a
  shadow line (`root:*`): without one nss-systemd reports `!*` and sshd refuses a locked account.
  `nm-wait-online-initrd.service` is masked, so boot never waits for a cable; the Containerfile
  checks the mask, the binaries and the shadow line. Before switch-root the teardown unit stops
  `nm-initrd`, deletes the generated connection, carrier-timeout and `neednet` files from `/run`
  and flushes the links, so the system's own profiles (static address, firewall zone) apply; the
  VM test checks the generator's `default_connection.nmconnection` is gone afterwards (the
  system's NetworkManager keeps its own runtime "Wired connection 1" and `lo` profiles there too).
  `/usr/libexec/halogen/ssh-unlock` (`LC_ALL=C`; fetch `<user>.keys` from github.com, gitlab.com or
  codeberg.org with curl run as nobody; check with ssh-keygen: plain keys, no options, RSA at least
  2048 bits, each once, comments cut to plain characters; install with `restrict,pty`, the host key
  kept across key changes, a remount back to read-only, a warning if the private key's mode isn't
  private; status reads the ESP read-only and drops control characters) is driven by `halos
  ssh-unlock on|off` and `setup` (where a failure doesn't stop setup). The early-boot host key is
  trusted under its own name: `halos` prints an ssh config entry with `HostKeyAlias
  <host>-unlock` and a known_hosts line for that name. A second key under the system's own name
  would be deleted by OpenSSH's default `UpdateHostKeys` at the next normal login, and would let
  the early-boot key pass for the running system.

  The guided installer (part 2): after the admin user, with encryption, `plan-install` asks
  both/tpm/ssh/none (Enter: both) and, for SSH, GitHub/GitLab/Codeberg (`nm-online` first) or a
  pasted key, through the same helper copied into the installer image as
  `/usr/libexec/halos/ssh-unlock`; "back" returns to the choice; the keys can go on the admin user
  too (`sshkey --username=`). With encryption it writes a `%post --nochroot` into its own kickstart
  lines, with the choice and keys in a here-document, running `/usr/libexec/halos/save-unlock`
  (`installer/guided/save-unlock`); a static `%post` reading files `%pre` left in `/tmp` saved
  nothing in the VM test. save-unlock (`save-unlock <choice> <disk>`) runs the helper's `install-choice` with `HALOS_ESP`
  set to the new system's ESP: at that point of Anaconda's bootc install neither
  `$ANA_INSTALL_PATH/boot/efi` nor `/mnt/sysimage/boot/efi` is a mount point (VM test), so it finds
  the EFI partition on the disk installed to (lsblk PARTTYPE, else `blkid -p`, since udev's database
  may lag) and mounts it itself. The helper installs the keys and writes `/halos/unlock-choice`; its output is in
  the installed system's `/var/log/anaconda/ks-script-*.log`, which the VM test prints. `halos setup` reads it (`ssh-unlock choice`) for its defaults.
  Unattended answers: `unlock`, `ssh_key`, `admin_ssh` (only with `admin_user`; `tests/guided.sh`).
  The VM test installs the one-question way and turns SSH unlock on after setup instead.

- Hardening (#96): `need_policy` also requires the rule's `keyPath`; `halos version` prints
  `Signatures:` (login-status shows only the "not checked" line in the motd); `need_policy` also
  `cmp`s the public key with `/usr/etc`'s copy when there; `switch_to` warns about an older staged
  build only for `upgrade` (the first signed upgrade, same name; build times of other channels and
  of the other edition, built in a parallel job, differ normally) and then drops `--reboot`; the
  selftest's `signature-files` (SKIP without `/usr/etc` copies)
  compares `/etc/{containers/policy.json,containers/registries.d/halos-flash.yaml,
  pki/containers/halos-flash.pub}` with `/usr/etc` and warns about
  `/root/.config/containers/policy.json`. SSH unlock: `ssh-unlock record` keeps sha256 of the ESP's
  `authorized_keys` and the host key, private (what boot serves) and public, in
  `/var/lib/halos/ssh-unlock.sums`; `record` only makes a first record (`on` replaces it with
  `HALOS_RECORD_REPLACE=1`, after `install` made a new host key if the ESP had changed since the
  record); `setup` records an installer's keys and says so; `remove` drops it; `verify` returns
  0/1/2 (match, differ, none) for the selftest. `halos ssh-passwords on|off` writes or removes
  `/etc/ssh/sshd_config.d/20-halos-keys-only.conf` (`PasswordAuthentication no`,
  `KbdInteractiveAuthentication no`; sshd takes the first value, so 20 beats Fedora's 50), only when
  `$SUDO_USER` has a key sshd accepts (read as that user, checked with ssh-keygen; home and .ssh not
  group/world-writable), checked with `sshd -t` and `sshd -T` (the setting sshd will use); in
  setup a failure doesn't stop setup. A second signing key isn't shipped: it needs a
  key pair the owner makes offline (RELEASING.md).

- Converting full-precision weights (`halos flash convert`, #97) is gone (owner's choice,
  December 2026, linux-next): bf16-to-hgn, its build stage, pin, sandbox (`sandboxed`,
  `sandbox-check`, the VM's `CONVSB`) and `halogen-flash-convert.service`. GGUF pulls still use
  `flash/.convert/<name>` and `flash convert-stop`/`convert-clear`; a leftover `convert.info` there
  (an old conversion's download) still keeps a GGUF pull off that name, and convert-stop still
  removes old `.bf16-to-hgn-*` staging folders. The paragraphs below that describe the convert
  sandbox are history.

- Engine collector (owner's choice, December 2026, linux-next): halogen-dashboard, its web page,
  port 8732, `halos dashboard`, `dashboard-run`, `dashboard-nodump.so`, its pin and build stage
  are gone. `halos collect-engine` (`src/console/engine_collect.go`, a Go port of the dashboard's
  `crates/collector` rules: counters, restart detection by a counter going down, exact seconds from
  the windowed gauges, 30 s rates that never bridge outages) is `halos-engine.service` (DynamicUser,
  `IPAddressAllow=localhost`, `SocketBindDeny=any`, `ExecStartPre=+engine-key` (the old
  dashboard-key), prctl non-dumpable in Go, MemoryMax 64M): Halogen's only `/metrics` reader. It
  writes `/run/halos-engine/snapshot.json` every second (snapshot, 120 × 2 s `recent` points,
  `written`) and in its state folder `raw-*.csv` (10 s, 2 days), `min-*.csv` (30 days),
  `events.jsonl`, `tracker.json`. The console reads them as root (O_NOFOLLOW, plain files; a
  snapshot over 15 s old says the collector stopped). Selftest `engine`, `engine-filter`,
  `engine-nodump` (`HALOS_ENGINE_SNAPSHOT` hook). The firewalld service file `halos-dashboard.xml`
  stays so a hand-edited zone that names it still loads; `HALOS_DASHBOARD_ALLOW` keeps its name and
  now widens only web search's 8730. The paragraphs below about the dashboard are history.

- Dashboard (#98): Quaternion's [halogen-dashboard](https://github.com/Quat3rnion/halogen-dashboard)
  (MIT/Apache-2.0; Rust collector + Svelte page embedded with rust-embed), built in the
  `Containerfile.helpers`' `dashboard` stage from `HALOGEN_DASHBOARD_COMMIT` with Fedora's rust (1.99), nodejs
  22 and pnpm 10 (reads its v9 lockfile; upstream says pnpm 11), `--bin halogen-dashboard` only (not
  `fake-halogen`), into `/usr/libexec/halogen/halogen-dashboard`. Licences in
  `/usr/share/licenses/halogen-dashboard/`: its own, `web/` (IBM Plex Sans OFL 1.1, uPlot, Svelte, the
  bundled parts) and `crates.txt` (`cargo metadata`). `halos-dashboard.service` (enabled, firewalld
  service `halos-dashboard`, 8732/tcp open by default (8790 in v0.20.1-alpha.1 and alpha.2, until #103; the firewalld service file
  moves the port on upgrade, since zones name the service), no login, GET routes only): `DynamicUser`,
  `StateDirectory=halos-dashboard` (SQLite: raw samples 48 h, one-minute rollups and events 30 d; about 430 MB full, from upstream's `seed --days 30`),
  `MemoryMax=256M` (measured 12 MB RSS against the simulator), `HALOGEN_URL=http://127.0.0.1:8731`
  (the binary's defaults are upstream's LAN address and 0.0.0.0). `/metrics`, `/cache` and
  `/v1/models` need the API key, so `ExecStartPre=+dashboard-key` reads `/srv/configs/api-key` as
  halogen with `setpriv` (never `LoadCredential`/`EnvironmentFile`, which PID 1 would read as root
  through a link halogen could plant), keeps the first key's printable characters in the runtime
  folder (0600, the dynamic user's), and `dashboard-run` exports it as `HALOGEN_API_KEY`. Its ADR
  0001: it must be Halogen's only `/metrics` reader (two gauges reset per read); nothing in halOS reads
  `/metrics` (`halogen-bench.py` doesn't). `halos dashboard [on|off]` enables/disables the unit
  only: the firewalld service stays as the image sets it (open), since `firewall-cmd --permanent`
  would make the zone file a local change later images couldn't update; off means nothing listens.
  `dashboard-key` writes through `mktemp` and `chown -h` (the runtime folder is the dynamic user's).
  Upstream's `/api/series` keeps every row in range in memory: the page's 30-day view peaks at about
  104 MB, a crafted 1-second-step request at about 590 MB, which `MemoryMax=256M` turns into an OOM
  restart (Halogen unaffected). The selftest says PASS when `/healthz` answers, INFO when off.
  Hardening (#99, the audit's zero-cost ideas, agreed by the owner): `CPUQuota=100%`, `IPAddressDeny=any`
  with `IPAddressAllow=localhost link-local 10/8 172.16/12 192.168/16 100.64/10 fc00::/7` (outgoing
  traffic too, to the same ranges; it needs only Halogen on localhost; `fc00::/7` is moot while it
  listens on 0.0.0.0), `LimitCORE=0` (no core file; systemd-coredump still journals the environment,
  key included),
  `PrivateUsers=yes`, and `pnpm install --ignore-scripts` in the build stage (the page builds
  without them, checked on Fedora 45).
  Then (#101): `dashboard-run` preloads `/usr/lib64/halos/dashboard-nodump.so` (`src/dashboard-nodump.c`,
  built with gcc in the dashboard stage: a constructor calling `prctl(PR_SET_DUMPABLE, 0)`, exit 70 if
  it fails; a wrapper can't, since execve makes a process dumpable again), so the kernel never hands
  a crash to systemd-coredump (which journals `COREDUMP_ENVIRON`, the key) and gives its `/proc` files
  to root; dashboard-run refuses to start unless the library loads (ld.so skips a broken one with a
  warning), and the dashboard stage checks a nobody process with it can't read its own environ.
  `SocketBindAllow=tcp:8732` + `SocketBindDeny=any` (skipped quietly without systemd's BPF framework
  or libbpf; not checked by the selftest). `IPAccounting=yes` uses the same cgroup BPF program as
  `IPAddressDeny`, which systemd skips quietly when it can't load or attach it: the selftest's
  `dashboard-filter` passes only when `IPIngressBytes` is above 0 after its own curl and
  `IPAddressDeny` holds `0.0.0.0/0`, and prints the allow list; `dashboard-nodump` passes when
  `/proc/<MainPID>/environ` belongs to uid 0. The install test also runs for `src/**`.

- Front door (#102 step 2, #104): `halos-proxy.service` runs Caddy (`/usr/libexec/halogen/caddy`, built
  in `Containerfile.helpers`' `caddy` stage from `src/caddy` with Fedora's Go, `GOTOOLCHAIN=local`,
  `-mod=readonly`, `CGO_ENABLED=0`; Fedora's caddy package has no DNS providers). DNS providers: caddy-dns
  cloudflare and porkbun; DuckDNS and Namecheap through halOS's own modules in `src/caddy/dnsproviders`
  on the MIT libdns libraries, because caddy-dns/duckdns and /namecheap carry no licence (owner's call;
  `tests/static.sh` keeps them out). Their values take placeholders (`{file.…}` for credentials). It is the only
  listener on 8731 and 8732, on HTTP or (later) HTTPS: Halogen is published on `127.0.0.1:18731`
  only (Quadlet), the dashboard listens on `127.0.0.1:18732` with `IPAddressAllow=localhost` and
  reads Halogen at 18731. Caddyfile `/usr/share/halos/proxy/Caddyfile` (`caddy validate` at build):
  `admin off`, `persist_config off`, `auto_https off`, `protocols h1 h2`, `grace_period 10s`,
  `flush_interval -1` (SSE, checked unbuffered), 503 notes from `handle_errors` when an upstream
  is down, an access log for 8731 only (journal; `format filter` deletes request headers and the query,
  since Caddy redacts only `Authorization` and `x-api-key`/`?api_key=` would be kept: security audit;
  fail2ban #92 will read it), `bind 0.0.0.0` on 8732 (IPv4 only as before), and the dashboard's private-ranges rule (`remote_ip` + `abort`, plus `{$HALOS_DASHBOARD_ALLOW}`
  from root's optional `/etc/halos/proxy.env`). The unit: `DynamicUser`, `StateDirectory=halos-proxy`
  (HOME/XDG there), `GOMEMLIMIT=192MiB` under `MemoryMax=256M` (no `MemoryHigh`: Caddy's automemlimit
  would aim above it), no capabilities (ports above 1024), the dashboard's sandbox, `SocketBindAllow`
  8731 and 8732. Prototype (Fedora 45 container, as nobody): only TCP 8731/8732 listen (no 2019,
  no :80, no UDP). `login-status`, `bench` and the selftest's `api-ipv4`/`api-models` ask Halogen at
  18731 directly (Halogen's own numbers, no access-log lines, no TLS later); the selftest's `proxy`
  curls 8731 (any HTTP code: Caddy answers) and `api-ipv6` goes through Caddy on `[::1]:8731`.
  `ExecStartPre` runs `caddy validate`, so a bad `proxy.env` range fails once with a reason.
  The 8731 503 note is JSON with `Retry-After`. Licences:
  `/usr/share/licenses/halos-caddy/` (`modules.txt` from `go list -deps`, each module's licence and
  NOTICE files, and Go's own `go-LICENSE` for the standard library).

- HTTPS (#102 step 3, #105): `/usr/libexec/halogen/https` (root, `set -f`) reads `/etc/halos/https.env`
  as data (`HALOS_HTTPS=off|self-signed|custom`, `HALOS_HTTPS_NAMES`; no file or empty = off, also on
  upgrades; any other value = `invalid`, which stops Caddy's start, never plain HTTP) and is
  halos-proxy's `ExecStartPre=+`: it writes `/run/halos-https/proxy.env` (a folder only root writes,
  since PID 1 reads `EnvironmentFile`s as root and Caddy's runtime folder is Caddy's; the unit's own
  default `HALOS_PROXY_CONFIG` is a missing file, so no env file fails closed) with
  `HALOS_PROXY_CONFIG` (`Caddyfile` or `Caddyfile.https`), `HALOS_TLS` (`internal|custom`, imported
  as `tls_<mode>` from `sites.caddy`) and quoted `HALOS_API_SITES`/`HALOS_DASH_SITES` (self-signed:
  `https://<name>:port` for localhost, 127.0.0.1, ::1, the host name, short name, `.local`, every
  global address (`ip -o addr show scope global`, minus temporary/deprecated/tentative IPv6, else
  `hostname -I`) and the extra names (`set self-signed` alone keeps them), IPv6 bracketed, the
  dashboard IPv4 only; custom:
  `https://:port`). systemd re-reads `EnvironmentFile` for each command, so `caddy validate --config
  ${HALOS_PROXY_CONFIG}` and `run` see it. Custom: `stage <cert> <key>` reads each file once (1 MiB
  at most) into `/etc/halos/https/.pending/`, checks the copies (key matches, not expired, no
  passphrase) and re-encodes them (`crl2pkcs7 | pkcs7 -print_certs`, `pkey`); `commit` moves them in,
  keeping `.prev-*`; `discard`, `restore`. `env` copies them into `$RUNTIME_DIRECTORY` (`mktemp` +
  `chown -h --reference`) and fails closed without them. Names are validated (host-name characters or
  an IP) before reaching the Caddyfile. `Caddyfile.https`: `auto_https disable_redirects`,
  `skip_install_trust`, `listener_wrappers { http_redirect tls }` (308 on the same port, no :80).
  Caddy's authority (`/var/lib/private/halos-proxy/caddy/pki/authorities/local/root.crt`, key beside
  it in Caddy's state) is checked by root to lie inside Caddy's state (realpath, a regular file), then read from inside that folder as Caddy's own user with `setpriv` (relative path, so a link swapped in later is followed only with Caddy's rights), `timeout 5` and `head -c 64K`,
  then re-encoded by openssl (a link, FIFO or endless file can't make root print or hang). Checked in
  a container as nobody: certs per name and address, unknown SNI refused, custom cert for any SNI,
  the redirect. `halos https [self-signed [<name>...]|custom <cert> <key>|off|ca]`: custom stages,
  shows the subject, asks (no: `discard`, nothing in use changes), commits; every switch restarts the
  proxy and then needs `is-active` plus an HTTP answer on 8731 within 10 s (systemd counts the start
  as done before Caddy binds), else puts back `https.env` and with custom the previous certificate.
  The selftest's `https` (INFO off; FAIL invalid; PASS when `--cacert` the authority, or `-k` for
  custom, gets an answer; WARN within 14 days of a custom certificate's end) and `https-names` (an
  address not in the sites: `https uncovered`); `halos-https-refresh.timer` (every minute, root,
  sandboxed) runs `https refresh`, which in self-signed mode try-restarts halos-proxy only when an
  address isn't covered (Caddy now waits for `network-online.target`, but Tailscale and new leases
  come later: code review found IP clients without SNI failed after a reboot); its API-over-Caddy and dashboard checks use the mode's scheme
  with `-k`; login-status and `halos dashboard` show `https://`. GUIDE.md advises trusting the
  authority per app, not system-wide (it isn't name-constrained). The VM test turns self-signed on,
  curls with the authority (Caddy's 503 note, Halogen being down), checks the 308, the selftest
  lines, and `off`. Not done, for the owner to agree (security audit): a name-constrained root kept
  by root with Caddy holding only an intermediate, and the selftest comparing the served
  certificate in custom mode.
  Let's Encrypt (#102 step 4): `HALOS_HTTPS=letsencrypt` with `HALOS_ACME_DNS` (cloudflare, duckdns,
  porkbun, namecheap), `HALOS_HTTPS_NAMES` (public names only: two labels or more, no address,
  no `.local`/`.lan`/`.home`/`.internal`), `HALOS_ACME_EMAIL`, `HALOS_ACME_STAGING`. Config
  `Caddyfile.letsencrypt`: global `acme_ca`, `cert_issuer acme` and `import acme/dns-<provider>.caddy`
  plus `acme/email-<yes|no>.caddy` (one policy for both ports: two `tls` blocks for the same name on
  8731 and 8732 are refused as ambiguous); the public names' sites get ACME, the local names
  (`names` minus the public ones) keep `tls internal`, so IP clients, the selftest and `proxy_up`
  still work. Credentials: `https dns-stage <provider>` reads `field=value` lines from stdin only
  (4 KiB, one printable word each, a Cloudflare token in the shape caddy-dns/cloudflare accepts,
  since its refusal prints the token; DuckDNS 36 characters; Namecheap's `client_ip` an IPv4), into
  `/etc/halos/https/dns/.pending` (root, 0700/0600); `dns-commit` keeps `.prev`, `dns-restore`; `env`
  checks them and fails closed without them. Caddy gets them as systemd credentials
  (`LoadCredential=dns:/etc/halos/https/dns`: a folder loads each regular file as `dns_<name>`,
  skipping dot entries (`.pending`, `.prev`) and links; the folder must exist: Fedora 45's systemd 262 fails the start
  with 243/CREDENTIALS "No such file or directory" without it, `SetCredential=dns:` as a fallback
  or not (VM test), so tmpfiles makes it at boot and `dns-forget` only empties it) and reads them through
  `{file.{$CREDENTIALS_DIRECTORY}/dns_<field>}`; they're loaded in every mode until `forget-dns`, which also try-restarts halos-proxy, since a running Caddy keeps what it loaded; `env` checks what Caddy's `{file.…}` passes on (the file less one trailing newline; `$(...)` alone drops them all).
  The build stops if caddy-dns/cloudflare's two token regexes change (`dns_value_ok` copies them). halOS's DuckDNS and Namecheap modules check the values after
  replacement in `Provision` and wrap the four record methods to replace the secret (raw and
  URL-encoded) with `REDACTED` in errors (`go test ./dnsproviders/` runs in the caddy stage).
  `halos https letsencrypt <provider> <name>... [--email] [--staging]` prompts (hidden) on a
  terminal or reads stdin with `--yes`, offers to reuse the saved credential, waits up to
  `HALOS_ACME_WAIT` (300 s) for each name to answer by SNI (`curl --resolve`, no `--retry`),
  and otherwise prints Caddy's last errors and restores the mode and credentials. The selftest
  checks the name against the system trust store (WARN staging or within 10 days, FAIL none or
  ended). Namecheap's API replaces a domain's whole record list (libdns/namecheap `SetHosts`):
  GUIDE.md warns. Review and audit fixes: `dns_value_ok` (provider shapes) runs in `dns-stage` and
  again in `env` (a hand-edited token never reaches Caddy); `dns-stage` never echoes a line without
  `field=`; `halos` runs `https set --check` (names, email) before asking for any secret, puts
  back the credentials if `set` refuses, traps INT/TERM/HUP during the wait to revert, reads
  Caddy's errors with `jq` (escaped quotes), and drops `.prev` once the new credentials work
  (`https forget-dns` removes them all, refused while in use); `set self-signed` alone doesn't keep
  the Let's Encrypt names. A new credential is first used at Caddy's next renewal when the name
  already has a valid certificate (GUIDE.md says so). Real issuance can't run in CI; first checked
  on freyja.

- udisks2 (kept for fwupd's EFI partition lookup, #106; disabled, D-Bus activated) is root's alone
  (security audit, owner agreed): `/usr/share/polkit-1/rules.d/10-halos-udisks2.rules` returns NO for
  every `org.freedesktop.udisks2.*` action to a non-root subject (polkit allows uid 0 before rules,
  so fwupd works), and `/usr/share/dbus-1/system.d/halos-udisks2.conf` denies the `halogen` user
  any send to `org.freedesktop.UDisks2` (no call, no properties; dbus-broker still activates the
  service for the message, then refuses it at delivery). The VM test checks the admin gets polkit's
  `Error.NotAuthorized:` from `udisksctl loop-setup -r` (without `-r` udisksctl opens the file
  read-write itself and fails before asking), halogen's `busctl call` (through `runuser -u halogen`: `systemd-run --pipe` with its output in a file in /tmp fails under SELinux, since PID 1 may not write user_tmp_t) gets "Access denied" (busctl's words; dbus-broker logs "A security policy denied … to send")
  while the admin's same call answers (`a{sv}`), besides fwupd's ESPRC.

- Request records (#107 part A): Halogen's own feature (`HALOGEN_RECORD_*`, configuration.md
  "Request records"). `halos records on|off` writes or removes root's Quadlet drop-in
  `/etc/containers/systemd/users/970/halogen.container.d/20-records.conf` (`Volume=/srv/logs/halogen:/records`),
  reloads halogen's manager (as halogen with `setpriv` and `systemctl --user` on its private socket,
  as login-status does; through `--machine=halogen@.host` the VM test's reload and `is-active` failed
  with "Transport endpoint is not connected", cause not established; its output then went to a file
  in /tmp, now a pipe), treats any `is-active` answer but running or stopped as an error (never as
  "stopped", which would skip the restart), checks the generated `halogen.service` gained or lost the
  mount, and restarts Halogen if running; a Quadlet volume can't be conditional
  otherwise, and off means nothing is mounted. `render-config` sets `HALOGEN_RECORD_DIR=/records` only
  while that drop-in exists (`HALOGEN_RECORD_DIR` stays in gen-options' BLOCKED), defaults
  `HALOGEN_RECORD_TEXT` to `none` (owner's decision; Halogen's own default is `all`), checks TEXT
  (Halogen refuses to start on an unknown field), GIB and DAYS, and drops all three while off.
  `prepare` makes `/srv/logs` (halogen, 0750, `container_file_t`) and `logs/halogen` (0700, as
  halogen); `halogen-prepare.service` may write there. `records stats|prune` run Halogen's
  `request_records.py <cmd> /records` through `halogen_run` (the output carries client names):
  `podman exec` while on and running (one writer), else a one-off `podman run --rm --network=none
  --read-only --cap-drop=all` of the pinned image with only the folder (so records kept before
  `off` can still be pruned); prune only with `--days/--gib/--session/--unit/--all` and plain
  values, after asking; on/off/prune need root; `off` restarts Halogen when its `/health` still
  shows `request_records` (an off cut short); the drop-in folder is `install -d -m 0755` (no-NPU
  doesn't ship it). The selftest's `folder-logs` (own volume or /var) and `records`
  (INFO off; PASS with `/health`'s `request_records`; WARN when on but /health has none or
  halogen's generated unit lacks the mount, and when off but /health still has them). The selftest
  reads the generated unit with `setpriv` over halogen's own socket too: `systemctl cat` refuses any
  remote transport, `--machine` included ("Cannot remotely cat units"), so the first version always
  warned about a mount that was there (freyja); the VM test runs the selftest with
  records on (`RECST`). Earlier
  installs keep `/srv/logs` on `/var`: the guided install leaves no free extents (models `--grow`,
  XFS can't shrink). The VM test checks the volume, the folder, on/off, the mount in the generated
  unit and the rendered settings; recording itself needs Halogen running, so freyja checks it.

- Records hardening (owner agreed): the records drop-in mounts `/srv/logs/halogen:/records:noexec,nosuid,nodev`;
  the guided install's `logs` LV has `--fsoptions=nodev,nosuid,noexec` (custom partitioning's
  Anaconda defaults can't set options). `halogen.container` has `ReadOnly=true` with anonymous
  volumes (on disk, removed with the container) for `/tmp`, `/var/tmp` (the entrypoint's only write
  places: the tuning-plan copy, NPU output, `HALOGEN_CACHE_FILE`'s default snapshot, up to 26.6 GiB)
  and `/root` (the image runs as root, HOME unset; ROCm may cache there), never tmpfs, so memory use
  stays as before. `ReadOnlyTmpfs=false`: podman's `addReadWriteTmpfsMounts` skips only binds and
  tmpfs already at a destination, not volumes, so it mounted a tmpfs beside the volume on /tmp and
  /var/tmp and the winner varied per start (code review: about half in memory over 30 runs);
  `Tmpfs=/run` and `Volume=/dev/shm:/dev/shm` (`--read-only` alone remounts the host's shm
  read-only, even with `--ipc=host`) replace it. `ExecStartPre=-podman rm -v -f -i halogen`: the
  generated `--replace` drops a leftover container (hard reboot) without its anonymous volumes.
  Checked with Fedora 45's podman 6.1.3 and its quadlet (rootful harness, busybox, no SELinux):
  35 of 35 starts had all three on disk, `/run` a writable tmpfs with the API key readable,
  `/dev/shm` the host's and writable, device nodes writable though `/dev` is mounted read-only, and
  no dangling volumes after a leftover container. The selftest's `scratch` line asks the running
  container (`podman exec halogen stat -f`) and FAILs on tmpfs. Checked in the VM only as the
  generated unit's `--read-only`; Halogen's start and speed under it need freyja.

- Prompt cache on disk (owner asked; Halogen's `HALOGEN_CACHE_DIR`, configuration.md "Prompt cache
  on disk"): `halogen.container` always mounts `/srv/models/.prompt-cache:/models/.prompt-cache:noexec,nosuid,nodev` (over its own place: at a second path such as `/cache` the read-only `/models` mount shows the same folder without `noexec`, security audit)
  (the one writable folder under the read-only models; `prepare` makes it as halogen, 0700, at every
  boot, so an upgrade has it before Halogen starts; a missing source folder would fail the start).
  `render-config` sets `HALOGEN_CACHE_DIR=/models/.prompt-cache` and `HALOGEN_CACHE_PRUNE_OLD=1` (halOS's default:
  each build/checkpoint/setting keeps its own subtree and never reads another's, so an upgrade would
  leave them; `0` in `halogen.env` keeps them for a rollback) unless `/srv/configs/prompt-cache`
  says `off` (`halos cache off`; the mount stays, Halogen just isn't told) or the folder is
  missing; `HALOGEN_CACHE_DISK_GIB` (whole number, Halogen's 64) and `_PRUNE_OLD` are now in
  `options.allowed`, `CACHE_DIR`/`CACHE_FILE` stay blocked. `halos cache [status|on|off|clear]`:
  all need root (without it runuser fails quietly and the state would always read "on"); on/off
  ask `is-active` over halogen's own socket (setpriv, as records) before writing the choice as
  halogen, then restart only a running Halogen; clear refuses a link in place of the folder, stops
  Halogen (a `deactivating` one counts as running: it flushes its last turn), opens up and empties
  the folder as halogen, and an EXIT trap starts Halogen again whatever happened (halos runs
  under `set -e`, so a bare failing command would have left it stopped); an `is-active` answer that
  is neither running nor stopped is an error before anything changes. `PRUNE_OLD=1` also empties
  the cache when `flash use` switches checkpoint (each checkpoint has its own subtree). The
  fetch's and login-status's `du` of `/srv/models` exclude the folder. Selftest `prompt-cache` (INFO off, WARN folder missing or on tmpfs/overlay, which
  Halogen refuses). About 27 KiB per token; writes happen behind the request. The VM checks the
  folder, the mount and the rendered settings; that Halogen accepts the folder (direct I/O), the
  restore after a restart and the speed need freyja.
- Logs (#107 part B): `audit` and `audit-rules` are installed, auditd and audit-rules.service
  enabled. Fedora's `/etc/audit/rules.d/audit.rules` (`-a task,never`: no syscall auditing, so no
  file watches) is deleted; `files/etc/audit/rules.d/50-halos.rules` (`-D -i -b 8192
  --backlog_wait_time 60000 -f 1`, `-a task,never -F uid=970` so Halogen's processes carry no audit
  cost, then `-w` watches with keys halos-config, halogen-config, signature-policy, sshd-config,
  sudoers, accounts, and exit rules `-F path=… -F perm=x -F auid!=unset` with keys luks-tpm, os-update, halos (that one also `-F euid=0`)
  (only runs from a login: `halos-status.timer` runs `halos version` and so `bootc` every 10 minutes; `auditctl -l` prints these as `-a always,exit … -F key=`); logins/sudo come from PAM) is
  compiled by `augenrules` at build (it says "You must be root" without CAP_AUDIT_CONTROL and still
  writes `audit.rules`, exit 0). `auditd.conf` (sed + checked at build): 50 MB × 20 (1 GB: 100 MB × 20 plus `admin_space_left` wouldn't fit the 2 GiB a custom install may give `/var/log/audit`, and SUSPEND lasts until a restart with more room), ROTATE,
  `space_left` 500 SYSLOG, `admin_space_left` 200 / disk full / disk error SUSPEND; never HALT or
  SINGLE (the build refuses them). journald stays on the audit socket (the selftest's
  selinux-denials reads `_TRANSPORT=audit`), so audit lines also go to the journal, which
  `journald.conf.d/60-halos.conf` caps at 4G, 1G kept free, 128M files, 90 days. logrotate (base
  image) handles btmp/wtmp. The selftest's `audit` (PASS with ≥15 watches; WARN on Fedora's rule,
  few watches, `auditctl -s` saying `enabled 0`, a second `never` rule, the uid 970 rule missing (`-i` makes `auditctl -R` return 0 past a refused rule), under 250 MB free on the audit volume, or auditd down) and `logs` (journal size; WARN under 512 MB free on /var/log, below `SystemKeepFree`). Task rules are checked at fork against the parent, so everything halogen's user manager starts is exempt (its writes in /srv/configs aren't recorded), while `runuser`/`setpriv` from root stay audited; Caddy and the dashboard (DynamicUser) are audited. In the Containerfile the rule checks are separate statements: `set -e` ignores `a && b` (but the last) and `! cmd`. The VM
  test checks auditd active with its watches, a touch in /etc/halos found by `ausearch -k
  halos-config`, a `halos version` found by `-k halos`, the uid 970 rule, and the journal cap. Speed under auditing, freyja, engine only (`bench` bypasses Caddy): unchanged, pp2048 1878 before and 1889 after #118, tg128 68.1 and 69.4 (2026-11-13); the cost on Caddy's path is unmeasured.

- Audit hardening (security audit of #118, owner agreed): the exemption is `-a task,never -F uid=970
  -F auid=970` (Halogen's own login session: `systemd-user`'s PAM stack has `pam_loginuid`, so
  `user@970` and what it starts carry login uid 970; root acting as uid 970 from an admin's login or
  a system service, `prepare` and the status timer included, is audited, so prepare's boot writes
  in `/srv/configs` appear under `halogen-config`). If the manager's login uid weren't 970 the rule
  would match nothing and Halogen would be audited: the selftest's `audit` WARNs on that, and the VM
  test prints it (`HLOGIN`) and proves both sides with the `/var/srv/configs` watch (`AUDITEX`: a
  `systemd-run --user` touch leaves no record, a `runuser` touch does). More `-w` watches (keys
  quadlet, containers, audit-config, systemd-config, pam, preload, modules, udev, firewall, sysctl;
  `/etc/ssh` whole; crypttab, gshadow, subuid/subgid), the specific signature-policy lines before
  the wider `/etc/containers`; `/usr/bin/kmod` as an exit rule with no auid filter (runs of
  modprobe/insmod/rmmod by any process; the kernel's own modprobe is a `kernel_execve` with no
  syscall and libkmod loads run no program, so neither is seen; a syscall rule on `finit_module`
  would be, at a cost on every audited syscall). A file that doesn't exist yet
  (`/etc/ld.so.preload`) is still watched through its folder (the VM loaded all 34 rules), so the
  selftest requires every shipped rule whose folder exists (read from `rules.d/50-halos.rules`).
  `auditctl -l` prints the kmod rule as `-w … -p x`. VM test lessons: `systemd-run --user --wait`
  uses the D-Bus user bus and takes `DBUS_SESSION_BUS_ADDRESS` (root's, from the login) before
  `XDG_RUNTIME_DIR`, so name halogen's bus; and root's `rm` of a probe file is itself recorded
  under the file's name, so count `nametype=CREATE` lines. `-e 2` last (the build checks): no rule change or
  `auditctl -e 0` until reboot, so no ad hoc `auditctl -w` probes, and selftest hints say reboot.
  Selftest: `audit` also WARNs on `enabled 1` (unlocked) and `lost` above 0 (since boot);
  `audit` also WARNs on any `exclude`-filter rule; `config-files` compares every file under
  `/usr/etc/audit` and `/usr/etc/containers/systemd` with `/etc`'s and WARNs on any file `/etc` has
  there that the image doesn't (auditd `plugins.d` included), excusing by full path only
  `users/970/halogen.container.d/20-records.conf`, which must hold exactly the mount `records on`
  writes (the audit proved a PASS with the same file name in another drop-in folder); `halogen-autostart` WARNs on anything in halogen's
  `.config/{systemd/user,containers/systemd,environment.d,autostart}`.

- Audit follow-up (#126, from the audit of #125, owner agreed): halos is `#!/bin/bash -p` (no `BASH_ENV`, no imported
  functions, which would run before any line of it) and runs the selftest with
  `/usr/bin/env -i PATH=/usr/sbin:/usr/bin LANG=C.UTF-8`; the selftest's curl calls take `-q` (no `/root/.curlrc`) (its `HALOS_*`/`HALOGEN_*` test hooks worked in
  production: `HALOS_USR_ETC=/etc` compared `/etc` with itself); watches on `/etc/environment`
  (key environment), `/etc/fstab` (mounts), `/etc/nsswitch.conf` (accounts), `/etc/sysctl.conf`
  (sysctl), `/etc/ld.so.conf`, `.d` and `ld.so.cache` (preload), `/etc/authselect` (accounts: `nsswitch.conf` and PAM's `system-auth` are links into it, and a watch on a link doesn't cover its target). Not done, to measure on freyja first: `audit=1`
  as a kernel argument (PID 1 has no audit context without it, so `systemctl enable|disable|mask`
  leaves no record under the `/etc/systemd` watch), program rules on `systemctl`/`systemd-run`/
  `runuser`/`setpriv` (noisy: halos runs them), and the cost of folder watches on Caddy's
  path (`bench` talks to 18731 and can't see it).

- Prompt cache hardening (#127, security audit of #124, owner agreed): the cache `Volume=` moved from
  `halogen.container` into the shipped drop-in `users/970/halogen.container.d/15-prompt-cache.conf`
  (a drop-in can add a mount but not change one, and podman refuses two at one place; a locally
  edited `halogen.container` that still has the line would fail to start). `cache off` writes
  root's same-named file in the all-users folder `users/halogen.container.d/` with `:ro,`: Quadlet
  takes the all-users folder's file over the uid folder's (checked with podman 6.1.3's generator
  `--user --dryrun`, both directions), so nothing shipped is edited and `cache on` just removes it.
  Invariant: Halogen is told `HALOGEN_CACHE_DIR` only while the mount is writable: `render-config`
  needs both the choice file not `off` and no off drop-in; both directions save `off` first (a stale choice file saying `on` beside the off drop-in must not survive a failed
  `on`) and `on` saves `on` last, after a daemon-reload and a check of the generated unit's mount;
  a failed reload or check is said out loud, leaves the cache off, and still restarts a running
  Halogen (it keeps the settings it started with); "already off/on" also needs the unit's mount
  to agree, so a half-done switch (or an `off` from before #127: choice file only) is finished
  by running the command again. Two cache mounts in the generated unit count as a wrong answer (the all-users-over-uid
  precedence is Quadlet behaviour, not a documented promise; the VM test counts exactly one).
  `cmount` ends in `|| true`: under `set -e` and pipefail a grep
  without a match killed the script before its own error message. The unit is read whole
  into a variable before matching: `cat | grep -q` under pipefail died of SIGPIPE and read as "not
  mounted" (that was records' wrong "isn't in Halogen's service after the reload" in the VM; fixed
  there too). The selftest's `config-files` excuses the off drop-in by exact path and content, and
  `prompt-cache` FAILs on a link or a foreign owner, WARNs on a mode other than 700 and on a half
  off. `preflight` refuses a link, a missing folder or a foreign owner (mode only warns: prepare
  resets it at boot only). Hidden from other containers: `--tmpfs
  /models/.prompt-cache:ro,size=4k,notmpcopyup` on every podman run that mounts all of
  `/srv/models` (the fetch's probe, download and verify, flash-checkpoint's `offline` and `ppl`),
  always: those scripts run as halogen and first refuse a link in the folder's place and make a
  missing folder (podman can't make the mount point on a read-only `/models`, and a folder that
  appeared during a long download would be seen by the networked container);
  without `notmpcopyup` podman copies the folder's files into the tmpfs (seen with 4.9.3; 6.1.3's
  podman-run(1) says the same); the convert sandbox gets `InaccessiblePaths`. Podman 6 can't run
  in this session's sandbox (cgroups v1), so those flags first run for real on freyja's next fetch.
  Not done yet: `noexec,nosuid,nodev` on the NPU edition's own-checkpoint folders, which needs a
  look at freyja first (whether Halogen maps anything executable from them).

- fail2ban (#92, #129; owner: on by default, private networks exempt, API lenient): Fedora's
  `fail2ban-server` + `fail2ban-firewalld` (1.1.0; the second sets `banaction =
  firewallcmd-rich-rules`, runtime rules only), enabled. `jail.d/50-halos.conf`: `backend = systemd`,
  `ignoreip` = localhost and the dashboard's private ranges, `[sshd]` with Fedora's 5 in 10 min /
  10 min (its filter matches `sshd-session` too), `[halos-api]` 10 in 10 min / 10 min on port 8731.
  `filter.d/halos-api.conf` reads halos-proxy's journal (Caddy's JSON access log): anchored at the
  line's start, the address is the first field of `request` (`"remote_ip":"<ADDR>"`), status 401
  (Halogen's answer to a missing or wrong key, api.md; Caddy passes it through). The pattern
  begins `^\S+ caddy\[\d+\]: \{`: fail2ban's systemd backend hands a filter `<host>
  <program>[<pid>]: <message>` (`formatJournalEntry`), not the bare message; the first version
  began `^\{` and matched every test fed from a file (`journalctl -o cat`, the build's sample
  lines) and nothing from the journal (security audit, which ran Caddy and a real journal file).
  The build's sample lines carry the prefix (a bare-JSON line must not match), and the VM test
  feeds `journalctl -o short-iso` less its date (with the date on, fail2ban-regex's own date
  handling leaves a leading space) and also runs `fail2ban-regex systemd-journal` (`F2BJ`).
  `usedns = no`, `maxmatches = 1`, `dbmaxmatches = 0`, `loglevel = NOTICE` (the audit measured
  about 5 KB per failing address and 17 KB per ban with the defaults, and one journal line per
  401), and `CPUQuota=50%`, `Nice=10`, `TasksMax=64` in the drop-in. Known limits, in GUIDE.md:
  rich rules sit after firewalld's established-accept, so an open connection survives a ban;
  bans are per address (IPv6 /64); shared addresses and proxies; `firewall-cmd --reload` drops
  the rules unnoticed; with hundreds of bans `off` can leave rules (halos counts them).
  Code review fixes: no `NoNewPrivileges` in the drop-in (selinux-policy 45.23 gives `init_t`
  no `nnp_transition` to `fail2ban_t`, unlike `sshd_t`/`firewalld_t`, so the daemon would stay in
  `init_t` and couldn't write its database; the VM prints its domain, `F2BDOM`); Caddy logs a
  status of 500 or more at level `error`, so the VM's 503 line starts `{"level":"error"`: the VM
  runs the shipped pattern with `info`/`401` swapped for `error`/`503` through the real journal
  backend (`fail2ban-regex -m … systemd-journal "<pattern>"`); the access log cuts the uri at 300
  characters (`multi_regexp`; a padded one made a line past journald's 48K `LineMax`, which split
  it and hid the 401); `halos fail2ban` survives a failing client (set -e) and `unban` needs
  dots or a colon (hex letters alone would be looked up as a name). Whether a wrong key (not only
  a missing one) gets 401 is not in Halogen's docs: to confirm on freyja.
  Done since in #132 (see above): the `nftables` action (cuts open connections, cheaper bans, needs
  `CAP_NET_ADMIN` and a bench), `LineMax`/`max_header_size` against 48K line splits, more sandbox. Client text (the
  uri) comes later with its quotes escaped, so it can't forge that field; the Containerfile runs
  `fail2ban-client -t`, checks both jails in `-d`'s output and runs `fail2ban-regex` on a 401 line
  and a forged one. `fail2ban.d/50-halos.conf`: `logtarget = SYSTEMD-JOURNAL`.
  `fail2ban.service.d/10-halos.conf`: `StateDirectory=fail2ban` (bootc adds nothing to `/var` on an
  installed machine, so the package's `/var/lib/fail2ban` wouldn't exist after an upgrade),
  `ProtectSystem=strict`, no home, `CapabilityBoundingSet=CAP_DAC_READ_SEARCH` (bans go to
  firewalld over D-Bus as uid 0), `MemoryMax=256M`. `halos fail2ban [on|off|unban <address>]`:
  the service only; `unban` passes nothing but an address; output is cut to printable text.
  Selftest `fail2ban` (both jails, a count of shut-out addresses, never the addresses). Audit watch
  `-w /etc/fail2ban -k fail2ban`. Users override in `jail.d/90-local.local`. The VM test bans and
  unbans an address (a rich rule appears and goes), and runs the filter on the front door's real
  log line with its status set to 401 (Halogen is down there, so the real status is 503). In the VM it runs in `fail2ban_t`, bans and unbans through a rich rule, and uses about 21 MB. Not
  covered: the initramfs SSH unlock; TLS handshake failures; a device on a private network.
- Link checks (#128, security audit of #127, owner agreed): `preflight` fails on a link, or on
  something not a folder of its own user, at `/srv/models/{npu,decider,LFM,custom}` (each is
  mounted into Halogen's container by `10-npu.conf`, three writable; the download container can
  write the top of `/srv/models`, and podman follows a link at a mount source, so `decider ->
  ../configs` would hand Halogen the keys; a missing folder passes, the edition may not use it).
  The selftest's `npu-folder` and `folder-*` FAIL on a link. `prepare` removes a link (as halogen)
  at each folder it makes before `install -d`, which followed it (changing the target's mode) and
  failed the unit on a dangling one; a deliberate link to another disk is therefore undone at boot (the
  target's contents stay): mount the disk there and chown/chcon it to halogen and `container_file_t`,
  since a fresh filesystem's top folder is root's, on which `install -d` as halogen fails and preflight's `-O` refuses. A plain file in a folder's place still fails prepare (it doesn't delete non-links); preflight names the remedy. The convert sandbox's `InaccessiblePaths` also takes `/srv/logs`. The
  selftest's `halogen-autostart` also looks in `/run/user/970/{containers/systemd,systemd/user,
  systemd/user.control}`, and `prompt-cache` reads the generated unit: two cache mounts FAIL, and
  an off drop-in the unit doesn't follow WARNs (halogen's own Quadlet folders override root's
  same-named drop-in, so the file alone isn't proof).

- Hardening round 3 (#130, security audit of #128 and the NPU-folder item, owner agreed):
  `DenyUsers halogen` in `sshd_config.d/00-halos.conf` (a key planted in `/var/lib/halogen/.ssh`
  could otherwise open a session for port forwarding despite `nologin`; not verified, the fix is
  free). `10-npu.conf` mounts `npu` (`ro`) and `decider`/`LFM`/`custom` with
  `noexec,nosuid,nodev`: freyja's `/proc/<pid>/maps` of every halogen process showed no executable
  mapping from them with OvisOCR3 and the NPU models loaded. The convert sandbox adds
  `PrivateUsers=yes`, `PrivateDevices=yes` and `-/dev/shm -/sysroot -/var/log` to
  `InaccessiblePaths` (the converter runs as host uid 970 in the `halogen` group, so it could open
  `/dev/kfd`, the NPU and the shm Halogen shares with the host); and it replaces
  `RestrictAddressFamilies=none` with `SystemCallFilter=~socket socketpair` +
  `SystemCallErrorNumber=EAFNOSUPPORT`: `systemd-run -p RestrictAddressFamilies=none` is refused
  with "Invalid argument" on systemd 262 (fine in a unit file), so since #97 every conversion would
  have failed at its first sandboxed step, after the download; `tests/flash.sh` fakes systemd-run
  and never saw it (code review of #130, which booted systemd in a container). The filter also refuses
  `io_uring_setup/enter/register` (the security audit made an `AF_UNIX` socket with
  `IORING_OP_SOCKET` past a socket/socketpair filter and connected out of a private network
  namespace to a socket file, which would reach the system D-Bus as halogen; bf16-to-hgn has no
  io_uring in its Cargo.lock or source at the pinned commit), with `SystemCallArchitectures=native`,
  `ProtectControlGroups` and `ProtectKernelTunables`. Left open: a hijacked converter can still
  signal same-uid processes (Halogen); `PrivatePIDs` is untested on 262. `flash-checkpoint
  sandbox-check` (halogen only, no links, `rmdir` not `rm -rf`) now runs the real `sandboxed()` call (unbound from the convert unit) with probes
  and the converter's `--help`, and the VM test runs it as halogen (`CONVSB`). The freyja maps
  check covered decider/LFM/custom; `npu` holds `.elf` NPU programs and weights, no libraries, and
  is to be confirmed with the same check before the PR merges. `halogen-autostart` also looks at `.ssh`, `mounts.conf`, `policy.json`, `storage.conf`,
  `registries.conf(.d)`, user-tmpfiles.d and D-Bus services.

- fail2ban follow-ups (#132, the audit of #129, owner agreed): bans go through fail2ban's
  `nftables` action (`banaction = nftables[type=multiport, blocktype="reject with tcp reset"]`;
  table `inet f2b-table`, chain at input priority -1, so before firewalld's
  `ct state established` accept: open connections are cut; one set per jail and family, made at
  the first ban, removed at stop; untouched by `firewall-cmd --reload`), no longer firewalld rich
  rules, and `fail2ban-firewalld` isn't installed (`nftables` is named in the Containerfile, which
  checks `nft`). The unit gets `CAP_NET_ADMIN` beside `CAP_DAC_READ_SEARCH`, plus
  `IPAddressDeny=any`, `ProtectProc=invisible`, `PrivateIPC`, `UMask=0077`,
  `SystemCallFilter=@system-service`. `halos fail2ban off` deletes a left-over table itself.
  Tried with fail2ban 1.1.0 and nft 1.1.6 in a Fedora 45 container (ban, unban, stop removes the
  table); under systemd and SELinux (`fail2ban_t` running nft) only the VM test shows it:
  `F2BBAN 1 2`, `F2BRELOAD 1`, `F2BUN 0`, with fail2ban's log and AVC lines printed. Caddy's
  `max_header_size 32KB` (all three Caddyfiles; Go adds 4 KB of slack, 431 above) with journald's
  `LineMax=256K`: with Caddy 2.11.9 a 36,000-character Host gave a 36.4K log line, a 40,000 one
  431 (HTTP/2: no slack, a protocol error above about 32.7K). Over HTTP/1.1 bytes that aren't
  text in Host or the method get Go's 400 before any log line; over HTTP/2 (custom-certificate
  mode) a Host of 31,000 such bytes is logged six characters each, one line of 186K, which is
  what `LineMax` is sized for. `ExecStartPre=-nft delete table inet f2b-table`: fail2ban removes
  only what it made in the same run, so after a kill an ended ban stayed (code review, run).
  The paragraph on #129 below describes the rich-rule method this replaced. Security audit of
  #132: the TLS server name isn't bounded by the header cap (60,000 bytes of 0xff in custom mode
  gave a 360K 401 line), so the log filter deletes `request>tls>server_name`; in self-signed and
  Let's Encrypt modes a request matching no site was logged by Caddy's default logger with
  headers and query in full (`x-api-key`, `?api_key=`), so both HTTPS Caddyfiles have
  `log default { exclude http.log.access }`; `banaction_allports` keeps the plain reject (a tcp
  reset rule fails for a udp/all jail). A reset reaches only the client: the server's end of an
  open connection lasts until keepalive or timeout. With SELinux, `fail2ban_t` has no
  `net_admin` itself: only `iptables_exec_t` programs (nft) get it; through nft a compromised
  fail2ban could add any table (drop everything, NAT, mirror), though not touch firewalld's
  owner-flagged one. Ideas left for the owner: hide the D-Bus socket, `~@privileged @resources`,
  firewalld `StrictForwardPorts=yes`, `resp_headers delete`, an IPv6 and an sshd ban in the VM test. Not
  measured: the extra netfilter hook's cost (bench on freyja), and a real ban cutting a real
  open connection.
- Download-path hardening (#131, security audit of #128, owner agreed): `fetch-models` first
  removes a leftover `halogen-fetch-download` container (`podman rm -f -i -t 0`; bash as PID 1
  ignores SIGTERM and the container sits outside the service's cgroup), refuses a link at
  `npu`/`decider`/`LFM`/`custom`/`flash`, and gives its download container (network, token,
  `/models` writable; `--name … --replace`) each existing one as a mount of its own (`npu`
  writable, the rest `:ro`): a mount point can't be renamed, removed or exchanged from inside
  (EBUSY, also from a nested namespace; podman 4.9.3, rootful). The top level and `npu/*` stay
  writable to it, so the host side never trusts names there: `write_new` (`rm -f`, then create
  under `set -C`) for `.fetch-stamp.new`, `.own-bases.new` and flash-checkpoint's `halos.info.new`
  (a planted `.fetch-stamp.new -> ../configs/api-key` used to replace the key with the stamp, a
  hash the container can compute); the old `npu/<version>` move deletes a link of that name;
  `fill_tokenizer` refuses a tokenizer folder holding links and copies with `cp -P`. `plain_dir`
  and `mk_plain` (a `mkdir -p` that looks at each step) in `model-pull` and `flash-checkpoint`
  refuse a bind source whose real path isn't its name under the real `/srv/models`. `flash pull`
  copies a shared official lookup table (`cp --reflink=auto`: no extra blocks on XFS, a full
  copy elsewhere) and removes a link or hard-linked table an older pull left, before its
  container gets the folder. None of this runs in the VM (no download there): freyja's next
  fetch and pull are the first real run.
- Download-path hardening, round 2 (#135, the rest of #131's audit, owner agreed):
  - When the official files (`qwen38-flash-next-v2.hgn`, `-ngram.hgn`, `-vision.hgn` when
    `HALOGEN_VISION_TOWER` is on, `tokenizer/tokenizer.json`: what `fetch-in-container` looks for)
    are all there, the download container gets `-v /srv/models:/models:ro`, with `npu` its own
    writable mount. hf with `--local-dir /models/npu/<id>` writes only under it (its `.cache` too;
    checked with podman 4.9.3 and a current huggingface_hub, not the image's pinned one). A link
    at one of those names or at `tokenizer` is removed first, so it is downloaded again.
  - When one is missing, the top stays writable for that download, and afterwards every official
    file (and each `tokenizer/*` file) is checked against `files/usr/share/halogen/weights.sha256`
    (from `scripts/weights-sums.sh`: HF's LFS sha256 at `HALOGEN_WEIGHTS_REVISION`; small files
    downloaded at that commit, checked against their git blob id, then hashed; `tests/static.sh`
    fails when the file's revision line differs from `versions.env`). A mismatch or link is
    removed (for `tokenizer/*`, `tokenizer.json` too, which is what the download looks for), the
    fetch fails without a stamp, and the next start downloads it again. About 118 GB is hashed
    then (about a minute, not measured on freyja); a fetch that downloaded only NPU programs
    hashes nothing. The check is driven by a marker, `/var/lib/halogen/weights-unchecked`, set
    before a download with the top writable and whenever there is no stamp (so the first fetch
    after the upgrade to #135 hashes everything once), removed only once every file matched: a
    fetch cut short after the files landed (an unknown NPU model is refused only after the
    weights) is checked by the next one (code review reproduced the skip). The "already match"
    exit also needs the official files there: the stamp lives on `/var`, the models on their own
    volume. A kept vision tower is hashed while the tower is off (turned on later it would be
    there, unchecked), and anything in `tokenizer/` that `weights.sha256` doesn't list is
    removed (security audit). Before the check it opens up `/srv/models` and `tokenizer/`
    (`chmod`, which doesn't follow links) and stops on any removal that fails: a download that
    planted `tokenizer -> /srv/configs` and made `/models` read-only (it owns the mount root, so
    a `--cap-drop=all` container can) had the cleanup `rm -rf` the API key through the link
    (security audit of round 3, reproduced; the test fakes the failing `rm`, since it may run as
    root). NPU programs are checked only inside the download container and by
    Halogen's own `HALOGEN_NPU_VERIFY=1` (locked) at its start, against the image's record.
    Round 3 (#136, the rest of #135's audit, owner agreed): `preflight` fails on a link at
    the official names or `tokenizer`, and on any link or non-file/non-folder under `tokenizer/`
    or `npu/` (one `find … -print -quit` each; halOS and hf make none: hf's `--local-dir`
    metadata in `npu/<id>/.cache/huggingface` is plain files), and on a folder its owner can't
    list or `find` failing (a folder made `0111` hid a link at a listed name: security audit).
    Before the download the fetch removes links at all three `.hgn` names (the tower too while
    it's off) and links or non-files in `tokenizer/` (then `tokenizer.json` too, so the same run
    downloads the tokenizer); `official_there` needs `tokenizer/` plain and no link at the tower's
    name (code review: a link there kept "already match" forever while preflight refused it).
    `top`/`weights-unchecked` depend on the official files alone; the fast path also needs
    `npu` plain and no `/var/lib/halogen/npu-unclean`, a marker set before the download and
    removed after the NPU cleanup, so a fetch cut short in between cleans next time. After every
    download fetch-models reads the pinned image's `/opt/halogen/npu/models.txt`
    (`--network=none --read-only --cap-drop=all … --entrypoint cat`) into `declare -A` sets
    (exact names: `grep -qxF` took a file name with a newline for two listed ones), opens `npu`
    up (`chmod -R u+rwX`, which doesn't follow links: the download owns its mount root and could
    make it `0555` so a planted `npu/<known id> -> /srv/configs` couldn't be removed, and the old
    `"$npu_dir"/*/` glob then walked the link and deleted the keys: security audit, reproduced),
    removes links and non-files under `npu` (any failure stops the fetch; a second `find` checks
    nothing is left), and walks each real `npu/<id>` folder the record knows (no trailing slash,
    links skipped), removing files it doesn't list (`.cache/huggingface` kept); folders of models
    it doesn't know (an older release's) stay for a rollback, since Halogen loads only known
    ones. The trade-off: a rollback re-downloads files a newer record dropped from a model both
    know (say 135 MB for `d3-nano`). The test fakes the failing `rm` (it may run as root). model-pull's
    `in_image` and flash-checkpoint's `online` are subshell functions that run the podman client
    in the background and `wait`, with their own TERM/HUP/INT traps removing the named container
    (bash holds a trap while a plain foreground command runs, and the client waits on a
    container that may ignore the signal: model-pull's `:fast` check, a plain `if in_image awk`,
    kept a stopped pull waiting; in a pipeline the main shell's trap did fire at once, which is
    why the test hangs both steps, the download and that check). `<&0` keeps their stdin (a background job's default is /dev/null).
    One `flock -n` per name (`$HALOGEN_STATE_DIR/pull-npu-<name>.lock`,
    `pull-flash-<name>.lock` for flash pull and both convert steps), taken before any container
    is removed or the EXIT trap may remove one; background progress loops close fd 9 (`9>&-`),
    or their `sleep` kept the lock for up to 10 minutes after the command ended (tests found it),
    and so does every podman call (`podman() { command podman "$@" 9>&-; }`: conmon inherited it,
    so after a hard kill a leftover container kept the name locked for as long as it ran; checked
    rootful with podman 4.9.3, rootless's pause process not checked). The lock file holds the
    holder's process group; a refused pull prints `sudo kill -- -<pgid>` when the number is above
    1, `ps -o pgid=` of it is itself (a live group leader) and `/proc/<pgid>` is still this
    user's (a pull stopped with Ctrl-C under `systemd-run --pipe` keeps running), else just
    "wait" (`1` would have printed `kill -- -1`, every process, run as root: re-review). flash
    pull refuses a `tokenizer/` that is a link before removing anything in it (the pull's
    container could leave one pointing at a folder of matching copies; the message gives the
    `sudo rm` that removes the link), and copies the official tokenizer into a checkpoint
    without one only when it holds no link. The tokenizer check's stray-file sweep (from #135)
    matches names in a `declare -A` set too (`tokenizer.json<newline>evil` passed `grep -qxF`).
    Re-review found four tests that passed without their change; each test now fails with its
    change reverted (a folder name with a newline, the listing step hung for the stop, a link
    in `npu` leaving the top read-only, the flash hint).
    `weights-sums.sh` stops on a `Link: … rel="next"` header and on `tokenizer/<sub>/…` files
    (`WEIGHTS_SUMS_OUT` for `tests/weights-sums.sh`).
  - The stamp and the checkpoint-base note are `/var/lib/halogen/fetch-stamp` and `own-bases`
    (`HALOGEN_STATE_DIR`), which no container mounts; the old `/srv/models/.fetch-stamp` and
    `.own-bases` are not migrated (a container could have forged them): an upgraded machine
    fetches (checks) once more, downloading nothing, then removes them. `prepare` still treats an
    old stamp as "not a new install", so an upgrade never waits for first-boot setup.
  - The pull containers are named: `halogen-pull-npu-<name>` (model-pull, every container) and
    `halogen-pull-flash-<name>` (flash pull's online ones), `halogen-convert-<name>` (convert-run's
    downloads), with `--replace`; a leftover is removed first and the last one by an EXIT trap
    (with INT/TERM/HUP traps that exit, so it runs). flash-checkpoint works the name out again
    in the trap (its containers run in pipelines and `$(...)`), and only a pull or a conversion
    (`ctr_owned`) names or removes one, so `verify`/`check` never touch a running pull's.

- Official files' folder (#259, owner asked, December 2026, reversing #194's layout choice): the
  official Flash-Next files (`qwen38-flash-next-v2.hgn`, `-ngram`, `-drafter-r2-ht4`, 0.20.6's
  `-drafter-r2` when kept, `-vision`, `tokenizer/`) live in `/srv/models/flash/qwen3.8-flash-next`,
  not at the top. Halogen's entrypoint reads every companion beside `dirname $HALOGEN_CHECKPOINT`
  (table, draft head, tower, `tokenizer/` when `/tokenizer` isn't mounted), so render-config only
  names `/models/flash/qwen3.8-flash-next/qwen38-flash-next-v2.hgn` (and that folder's draft heads
  for own checkpoints). `fetch-models` moves the old files once (`mv -T -n`, same volume; links at
  the old names removed; a name already in the folder leaves the old copy and names it), moves hf's
  `.cache/huggingface/download/<name>.metadata` records (the selftest's weights line) and removes
  the top `.cache`; the stamp and `weights-unchecked` name no path, so nothing is fetched or
  hashed again. The download container now always has `/models:ro`; the official folder is its
  own mount, writable only when an official file is missing (`fetch-in-container` writes there
  with `--local-dir`), and after such a download everything in it but the official names and
  hf's `.cache` is removed (a `<ckpt>.overlay.hgn` or `adapters/` there would change what Halogen
  serves). `qwen3.8-flash-next` is refused as a checkpoint name (`valid_name`), left out of
  `flash list`, the settings state and completion, mapped to `official` by `flash use`, and the
  selftest/`servedFlash` read its path as official. The fetch's and login-status's size counts
  add the folder (they exclude `flash`). A rollback to an older image finds no files at the top
  and downloads them again (GUIDE.md gives the `mv` back). Review and audit of #259: an own
  checkpoint already called `qwen3.8-flash-next` (valid before; a pull names the folder after
  its repository) is renamed aside to `qwen3.8-flash-next-own[N]` (has `halos.info`) until
  `/var/lib/halogen/flash-official` (written once the folder is halOS's) exists, or while official
  files still lie at the top; the choice file and its `flash-drafter` line (under
  `flash-drafter.lock`) follow the new name. Without that marker a folder there with no
  `halos.info` sets `weights-unchecked`, so it is hashed and swept before use (a linux-next
  machine that moved its files before the marker is hashed once; code review of
  linux-next); a move across filesystems (`flash` on its own disk: `mv` copies)
  sets `weights-unchecked`; a link at the new name is removed before the move; the official
  verify gets `-e HALOGEN_CHECKPOINT=` (the entrypoint's `--served` default was the old top
  path); the check opens the folder whole (`chmod -R`) and removes a non-file at an official
  name, links under `.cache` (the selftest reads a record there as halogen) and tokenizer
  entries by `find` (`..x` names); `fill_tokenizer` refuses links that came with its copy;
  bench, bench-tools and root-shell completion treat the folder as official. Left for the owner
  (audit): run the non-official sweep at every fetch, preflight refusing unexpected entries in
  the folder, a shared lock between the fetch's writable download and flash-checkpoint's reads
  of the folder. Not run on freyja yet.
- crun 1.31 (Fedora, Nov 2026; crun#2480, podman#30265 proposed) no longer creates a missing mount
  point under a read-only root (commit ef668b8, "do not defer the read-only remount of bind
  mounts"), so podman's `--read-only` with a file mounted at `/run/secrets/…` (Halogen's key; its
  image has no `/run/secrets`) fails every start: `crun: open …/merged/run/secrets/halogen-api-key:
  No such file or directory`, exit 127. freyja's edge image from #132's merge hit it; the rollback
  (crun 1.30.1) works. The base image `quay.io/fedora/fedora-bootc:45` is a moving tag (#121), so a
  base update changes podman/crun without any change here, and the VM test never starts Halogen
  (no models). `/usr/libexec/halogen/container-check` (as halogen) imports a tiny image (Fedora's
  static `ldconfig` and the folders Halogen's image has, not `/run/secrets`) as
  `localhost/halos-container-check:1` and runs it with Halogen's shape (`--read-only --tmpfs /run`,
  scratch volumes, a stand-in key at `/run/secrets/halogen-api-key`, no network or capabilities);
  the selftest's `container-start` runs it (FAIL on 1), so the VM test does too. The image holds
  crun at 1.30.1 (`CRUN_PIN_URL`/`CRUN_PIN_SHA256` in versions.env, Koji's RPM checked by sha256,
  `dnf downgrade` after the main install, the build checks the version); 1.31's two CVE fixes
  (CRIU restore keys; deferred read-only remount target resolution) are given up until then.
  Remove the hold once Fedora ships podman#30265 or a crun fix (versions.env lists the places;
  the build log prints the base's crun). Old code rebuilt from a tag has no hold: a promotion of
  a release from before #137 would ship crun 1.31. `refresh.yml` was disabled until then; v0.20.5
  and v0.20.6 carry the hold, so it is safe again. `container-check` names its container
  (`halos-container-check`, a leftover removed first with its volumes). Security audit of #137:
  the pinned RPM is Fedora's signed copy (Koji `data/signed/f577861e/`, same header and payload
  as the base's 1.30.1; the build runs `rpmkeys -K` against Fedora 45's key besides the sha256)
  and the downgrade changes only crun; CVE-2026-115520 (CRIU) is unreachable here and no
  practical path to 115521 was found (pinned image; every mount target a direct child of a
  read-only or pinned folder); the build warns once Fedora ships crun beyond 1.31. The selftest starts container-check through `run_alone` (#138: `setsid -w` before `timeout`): code run as halogen under root's selftest could
  otherwise open root's terminal (`/dev/tty`, `tcsetpgrp`: read keystrokes, fake a prompt;
  TIOCSTI is already off). The older halogen-run selftest lines (`podman exec`, `systemctl --user`)
  have the same pattern: left for the owner to agree. Alternatives that keep 1.31, unverified: mount
  a folder with the key on an empty folder the pinned image already has and point
  `HALOGEN_API_KEY_FILE` there; or drop `ReadOnly=true`. (#137)
- fail2ban hardening round 2 (#134, the audit of #132, owner agreed): fail2ban's unit adds
  `SystemCallFilter=~@privileged @resources` (default action: a refused call kills it, so it is
  audited and restarted; EPERM would hide it; strace of a file-backend run used none of them) and
  `InaccessiblePaths=/run/dbus` (the folder: a socket made again comes out from under a mask on
  the file; masking `/run/systemd/private` too made the unit fail with 226/NAMESPACE "Failed to set up mount namespacing: /run/systemd/private: Permission denied" in the VM, so SELinux alone guards it: `fail2ban_t` has no `service` class rights) (with nft it
  never needs firewalld; root fail2ban could otherwise drive firewalld over D-Bus, which the
  policy allows `fail2ban_t`); the access log deletes `resp_headers`; the Containerfile sets
  firewalld's `StrictForwardPorts=yes` (checks the line was `no` first), so ports DNAT'd by
  others (rootful `podman -p`, or a NAT rule a compromised `CAP_NET_ADMIN` process adds) aren't
  let through by firewalld's generic `ct status dnat accept`; Halogen is rootless on 127.0.0.1,
  so nothing of halOS's is affected. The VM test also bans 2001:db8::9 on the API and
  203.0.113.10 on SSH (`F2BV6 1 1`, `F2BSSH 1 1`, lifted by halos: `F2BUN2 0 0`); the selftest's `firewall-ports` reads the same chain (a locally changed firewalld.conf keeps its own value through updates); the VM test checks
  `FWSTRICT` (firewalld's running `filter_INPUT_dnat` chain rejects) and `F2BSEC 1 1` (seccomp on, no bus socket in its mount namespace).

- kernel-next (#142, owner asked): `KERNEL_TRACK=next` (`scripts/build.sh`, default `fedora`)
  swaps Fedora 45's kernel for the exact Fedora 46 build `versions.env` pins (`KERNEL_NEXT_NVR`,
  `_URL` (Koji's `data/signed/<key>/x86_64`), `_SHA256` for `kernel`, `-core`, `-modules`,
  `-modules-core`: the four the base has; the build refuses any other `kernel*` but kernel-tools).
  The Containerfile step (after crun's hold, before the initramfs) checks each sha256 and Fedora
  46's signature (the base ships `RPM-GPG-KEY-fedora-46-x86_64`), `rpm -U`s them (rpm's own
  dependency check passes against Fedora 45: offline `rpm -U --test`), removes the old modules
  folder, and fails unless one kernel is left with `vmlinuz`, `amdxdna` and `amdgpu`, none of
  `PROVE_LOCKING KASAN DEBUG_VM DEBUG_OBJECTS DEBUG_KMEMLEAK DEBUG_PAGEALLOC` (Rawhide's plain
  rcN build is the non-debug one; its git snapshots are debug builds) and "Fedora Secure Boot
  Signer" in `vmlinuz`. Tried on the real base in a container (podman 4.9.3, downloads stood in):
  swap, dracut and `bootc container lint` pass; a wrong sha256 stops it. `release.env` gets
  `HALOS_KERNEL`, the image label `io.github.n4berius.halos.kernel`, the release name
  `-kernel-next`, and the selftest a "Kernel track" line. `build.yml` builds both editions with
  both kernels; main pushes and signs the test-kernel ones as `kernel-next[-no-npu]` beside edge.
  Since December 2026 one job, `build and test`, builds the line's kernel (`kernel-next` on that
  branch and `kernel-next-update/*`, else Fedora's); main's required check is that job. Both workflows set `IMAGE_TAG=kernel-next`
  on the test-kernel jobs, so its installer follows `:kernel-next`, which exists (a version-named
  tag never would).
  `build.yml`'s install tests include an NPU edition with it (`HALOS_EXPECT_KERNEL`: the installed system's
  selftest must print that kernel). `halos switch kernel-next` (a channel; `npu on|off` keeps
  it); releases, `release.yml` and `refresh.yml` never use it. Why 7.4 (v7.3..v7.4-rc2, torvalds
  tree): about 25 `accel/amdxdna` fixes (BO races, mailbox, use-after-free, NPU busy time in
  fdinfo) and `iommu/amd: Enable PerfOpt automatically for integrated GPUs` (b32ecac779bb), which
  applies in identity mode, so to the NPU edition's `iommu=pt`. No fabric-clock (fclk) change was
  found; Halogen's NPU.md expects that fault's fix from a BIOS/SMU update
  (ROCm/TheRock#8709), so the clock hold stays. Not measured on freyja yet.
  Follow-ups (#146, owner agreed, from #142's security audit): `src/authenticode-check.py` (python3
  and openssl only: the base has no sbverify, pesign or objcopy) replaces the signer-name grep. It
  checks the PE's Authenticode SHA-256 hash against the signed one, the messageDigest (over the
  SpcIndirectDataContent's value, without its tag and length), the RSA signature over the signed
  attributes with the signer's certificate, the chain to the CA in the base's own shim (`.vendor_cert`
  of `/usr/lib/efi/shim/*/EFI/fedora/shimx64.efi`, `fedoraca`, sha256 A3:B3:84:81:…:EF:33:2E;
  `-no_check_time`), the code-signing EKU, and `.sbat`'s `kernel.fedora` generation against the base
  kernel's (copied before `rpm -U`). Checked against Fedora's real 7.3.3, 7.4-rc2 and rc3 kernels and on the
  base in podman; `tests/authenticode.sh` signs tiny PEs with throwaway keys
  (`tests/authenticode-fixture.py`) for each refusal. The Containerfile reaches it with `RUN
  --mount=type=bind` (nothing left in the image). The base's rpm keyring starts empty (rpm 6.1,
  `/usr/share/rpm/pubkeys`); crun's and the kernel's steps `rpmkeys --delete` Fedora 45's
  (`f577861e`) and 46's (`91211fce`) keys after use. `release.env` gets `HALOS_KERNEL_BUILT`
  (kernel-core's BUILDTIME, both tracks); the selftest's `kernel-next` line is INFO, or WARN past 21
  days. `scripts/kernel-next-update.sh` (`.github/workflows/kernel-next-update.yml`, Tuesdays
  06:23 UTC, like halogen-update.yml: a PR, then build.yml started on its branch) reads
  Koji's listings and takes the newest `0.rcN.M.<dist>` or `M.<dist>` at the pin's kernel line or
  newer, same dist tag (a new dist's key may not be in the base), with all four packages in one
  signed-key folder; `tests/kernel-next-update.sh` fakes Koji. Against the real Koji on 2026-11-17 it
  found `7.4.0-0.rc3.26.fc46`, now the pin: Koji had dropped rc2.19's signed copies (`data/signed/`
  empty, the unsigned ones kept) within about a week, so every kernel-next build failed at the
  download (code review of #146). `release.yml` refuses a hand-pushed `*-beta.*` tag. Security
  audit of #146: `-CAfile` adds to openssl's default trust (the system's public roots), so the
  verify call takes `-no-CApath -no-CAstore` (the audit had a stranger CA in `SSL_CERT_DIR`
  accepted); the code-signing check matches the exact `Code Signing` item, not a substring
  (`msCodeInd` passed); the update script's curl calls are `--proto =https --proto-redir =https`.
  `tests/authenticode.sh` covers both (each fails without its fix) and that a changed PE checksum
  field still passes; it runs the fixture with `-B` (no `src/__pycache__`). The patched checker
  passes Fedora's real rc2 kernel against the base's shim. Left for the owner: shim's own
  revocation lists (`vendor_dbx`, `.sbatlevel`), every package's name and NVR checked after
  `rpm -U`, the update workflow's write token only in the step that pushes, picking builds by
  Koji tag instead of folder listing.

- Selftest sessions (#138, the security audit of #137, owner agreed): whatever root runs as halogen
  through `setpriv` that reaches halogen-controlled programs (podman, `systemctl --user`) runs in a
  session of its own: halogen's own podman and systemd settings decide what those run, and a
  process sharing root's terminal could open `/dev/tty`, take the foreground (`tcsetpgrp`) and read
  keystrokes or fake a prompt (TIOCSTI is already off). In the selftest `run_alone` (`setsid -w
  timeout …`): setsid goes before timeout, since GNU timeout signals its own process group and a
  child that left it took its children out of the limit (code review: `timeout 2 setsid sh -c
  'sleep 8 & wait'` returned after 8 s). halos's `as_manager` (`daemon-reload`, not timed)
  ends in `setsid -w systemctl`. `tests/static.sh` checks both files. `runuser -u halogen`
  (`as_owner`) runs only plain programs (`test`, `cat`, `head`, `stat`, `sed`, `du`, `find`) whose
  behaviour halogen can't change, so it stays as it is.

- Checkpoint locks (#139, Codex #119, after the per-pull locks of #136): every command on a
  Flash checkpoint takes `/var/lib/halogen/pull-flash-<name>.lock` (`name_lock`: pull, both convert
  steps, `verify`, `check-prepare`, `check`, and the new `flash-checkpoint use|remove <name>`), and
  `model-pull` and the new `model-pull --remove <name>` take `pull-npu-<name>.lock` (`take_lock`);
  a held lock is a message and exit 75, never a wait. The locks are taken by the halogen-side
  helpers, not by halos: halos's helpers run through `systemd-run` in halogen's manager,
  outside root's process tree (a pull stopped with Ctrl-C goes on, still holding its lock), and
  root must not open files in halogen's folder. So halos asks first, then hands the final
  step to the helper, which checks again under the lock: `flash use` (the folder is still plain,
  `halos.info` there, `verified=pass`; the choice is written with `write_new` + `mv`), `flash
  remove` (still plain, not chosen meanwhile), `model remove` (still plain, not in
  `HALOGEN_NPU_MODELS`, read with `render-config --show`, refused if that fails; halos passes
  the kind it asked about, `model-pull --remove <kind> <name>`, its lookup skips links, and the
  helper checks only that folder: "changed while you were asked", never another folder of the same
  name, security audit A1). The choice is written with `mv -T -f`, so a folder at its name fails
  the switch (A2). The choice write now runs in halogen's manager (`flash-checkpoint use`), so the
  `halogen-config` audit watch no longer records it; the halos exec rule still records the
  command. The `.prompt-cache` check is skipped for `use|remove|sandbox-check` (no container), so
  `flash use official` works whatever stands there. The lock file gets the holder's process group
  only for pull and convert (`name_lock <name> owned`, `take_lock pull`); other commands leave it
  empty, so a command they block says "wait", not "kill". `fetch-models` says a busy re-verify (75)
  serves the checkpoint as checked by the older Halogen this time and checks it again at the next
  start, not "failed" (render-config unchanged). GPU: halos's `gpu_lock`
  (`/run/halos-locks/gpu.lock`, a folder only root writes, fd 8, held until exit), taken after the
  answer, so a question left open blocks nothing: by `flash check` before `check-prepare` (so a
  second check never arms the trap that stops the first's `halogen-flash-check` unit and starts
  Halogen), by `flash use` after `restart_now`, by `start|restart`, and by `model pull` before it
  edits `halogen.env` for its restart. Lock order: GPU, then the checkpoint's. Left for the owner
  to agree (audit B1–B4, review 8): close fd 8 for what runs as halogen (`8>&-`); name the real
  lock holder (`/proc/locks`) instead of the written group; timeouts and type checks on reads of
  the choice file (`head -c 256`); more tests; name and remove the ppl check's container. Tests:
  `tests/engine-commands.sh` runs the real helpers through the fake `systemd-run` with `FAKE_BEFORE`
  standing in for another terminal during the question.

- Release path (#150, code review): `release.yml`'s `image` job pushes only the exact tag
  (`podman push --digestfile`) and signs that digest (`sign-image.sh` takes `repo@sha256:…` as
  given), and hands it on as the artifact `digest-<edition>`: a stable release's tag (`0.20.6`) is
  also what `refresh.yml` pushes, so nothing after the push reads the tag (security audit). The
  `iso` job pulls that digest and tags it locally for `build-iso.sh`; the `channels` job
  (`needs: [info, iso]`, holds the `channel-tags-<edition>` concurrency group shared with
  `refresh.yml`, no credentials in its checkout) works the channels out then with main's
  `channels.sh` and copies the digest to the release's own tag and each channel tag with `skopeo
  copy --all --preserve-digests`, checking each digest and the signatures after; `publish` needs it
  and uploads only the `iso` (the NPU edition's, the only ISO since #234) and `info-*` (build record, #121) artifacts. A run whose `publish` fails after `channels` has moved them
  leaves a tag with no release (and `next-tag.sh` won't promote it). So a release whose install
  test fails moves no channel. The `info` job stops a release `channels.sh` gives no channel for
  (an alpha or rc of a version with a stable release: `next-tag.sh alpha` gives one until the next
  Halogen pin). `refresh.yml` rebuilds the newest *published* stable release (`gh release list
  --exclude-pre-releases`, `sort -V`), not the newest tag; it still has no VM test. Also from that
  review: `halogen-enroll-tpm` says the disk isn't encrypted when crypttab names no volume
  (`HALOS_CRYPTTAB` test hook; sudo resets the environment), the selftest WARNs about SSH unlock
  keys on the ESP of an unencrypted machine, and `halos npu` maps a pinned `X.Y.Z-rN` to the
  plain `X.Y.Z` tag (`release-info.sh` publishes -rN builds under it), which it then follows like a
  plain stable pin (later `-rN` and weekly rebuilds), not that exact build.

- Outbound network (#120): `halogen.container` has `Network=halogen-internal.network`
  (`Internal=true`, `DisableDNS=true`, netavark): the container gets only a link route on its
  bridge (inside halogen's rootless network namespace, so no clash with a LAN 10.x), so any new
  connection out fails at once with ENETUNREACH; without capabilities it can't add a route. The
  published `127.0.0.1:18731` still works: rootlessport connects into the bridge from the rootless
  namespace (checked with rootless podman 4.9.3, netavark 1.4, slirp4netns: port answered, 200 MB at
  the same speed as the default network, outbound, DNS and the gateway refused). Halogen's docs:
  no outbound connections with `HALOGEN_DOWNLOAD` unset (blocked here), no image URL fetching. The
  fetch, pull, probe and bench containers keep their own networks. Quadlet's `network create
  --ignore` keeps an existing network of that name as it is (a changed `.network` file never
  reaches an upgraded machine until the network is removed), so the selftest's `network-config`
  reads, from the host, the container's networks and `podman network inspect` (internal, no DNS,
  IPv6, routes or gateway: podman 4.9.3 gives an internal network without DNS no gateway), and
  `network-out` asks the running container (`python3 -I`, since its `/root` is writable: connects to
  192.0.2.1 and 2001:db8::1, PASS only on no-route answers; an `AF_VSOCK` socket, which no network
  namespace limits, only WARNs: Podman's seccomp profile should refuse it). The build checks
  Quadlet's dry run, and the VM test the unit and the network (`HNET`). A published port on an
  internal network is something upstream treats as a bug for its pasta port forwarder (container-libs
  `firstIPsFromStatus`: "internal networks must not receive ports", podman#29792); the default
  forwarder, rootlessport, has no such check. So `container-check` (image `:2`, `:1` removed) also
  starts the tiny image on its own `halos-check-internal` network (`--internal --disable-dns`) with
  `127.0.0.1:18739` published and the machine's python3 (real path under `/usr`, `/usr` mounted
  read-only, `lib`/`lib64` links in the image) as a listener on `::`, which reports its own
  connections out; the host must get the answer, with ENETUNREACH for IPv4. Exit 3 is the
  selftest's FAIL `network-port`; the VM test needs PASS `network-port` (so Podman 6 on Fedora 45
  is checked on every ISO run). Checked with rootless podman 4.9.3: PASS, and exit 3 without
  `--internal`. Open (security audit): the
  container's `eth0` keeps an `fe80::` address, so anything listening on `::` in halogen's rootless
  network namespace is on-link (expected nothing: check `podman unshare --rootless-netns ss -tulpnH`
  on freyja); `Sysctl=net.ipv6.conf.eth0.disable_ipv6=1` would close it once Halogen's start with it
  is checked. Now set (owner agreed, merged only after a freyja try): `halogen.container` has
  `Sysctl=net.ipv6.conf.eth0.disable_ipv6=1` (eth0 only: Halogen listens on `::`). The Containerfile's Quadlet dry run checks the `--sysctl`. Halogen sees a bridge address as the client (in
  that check, the container's own: rootlessport connects from inside its namespace); Caddy logs the
  real one. On freyja still: Halogen's start, a bench (the path is
  rootlessport, not pasta's splice), and both editions.

- Web search (#184, owner asked: opt-in, bundled or your own): `halos web-search
  [status|bundled|external <url>|off|restart|edit]`. Two networks of halogen's (Quadlet,
  `files/etc/containers/systemd/users/970/`): `halos-search` (internal, no DNS, `Subnet=10.89.250.0/29`,
  no gateway in podman 4.9.3) and `halos-search-out` (ordinary, DNS, `isolate=strict`: cut from every other Podman network, the default one included; the selftest's `web-search` WARNs otherwise). The search
  container stands at 10.89.250.2:8080 on both and publishes `127.0.0.1:18730`: `halos-search.container`
  (SearXNG's own image by digest, `SEARXNG_IMAGE`/`_VERSION` in versions.env, `Pull=missing`, so it
  downloads at first start and after a pin change; `User=977:977` (a subuid, not halogen),
  `--cap-drop=all`, read-only, `GRANIAN_HOST=0.0.0.0` (its `::` default fails without IPv6),
  only `settings.yml` mounted read-only over the image's `/etc/searxng` volume, so the entrypoint's
  ownership warning stays quiet; `search-prepare` (as halogen) makes it from
  `/usr/share/halos/search/settings.yml` with a random secret, JSON on, limiter and image proxy off)
  or `halos-search-relay.container` (halOS's static Caddy in `localhost/halos-search-relay:1`, made by
  `search-relay-image` from the binary, `relay.caddy` and the trust store, remade when their sha256
  (and the script's) label differs; `/tmp` 1777 for Caddy's lock; GET/HEAD only to
  `HALOS_SEARCH_UPSTREAM` from root's `/etc/halos/web-search.env`, `header_up Host`). The two
  `Conflicts=`. Halogen joins only while root's drop-in `halogen.container.d/30-web-search.conf`
  exists (`Wants=`/`After=` the chosen unit, `Network=halos-search.network:ip=10.89.250.3`,
  `Sysctl=net.ipv6.conf.eth1.disable_ipv6=1`); podman 4.9.3's Quadlet ignores drop-ins, Fedora's 6
  reads them (records relies on that too). render-config sets `HALOGEN_WEB_SEARCH_URL=http://10.89.250.2:8080`
  (+ `HALOS_SEARCH_PATH` for external, re-checked) only with the drop-in; `search_conf` is a fixed
  path (tests sed it). `external` checks the URL's shape (no userinfo, query, `..`, `.local`,
  loopback, 10.89.250.x) and asks `<url>/search?format=json` as nobody (`as_nobody`, like
  tang-unlock) before writing anything. Caddy serves 8730 (`(search)` in sites.caddy: dashboard's
  private-ranges rule and `HALOS_DASHBOARD_ALLOW`, IPv4, no access log) in all three Caddyfiles
  (`HALOS_SEARCH_SITES`, `HALOS_ACME_SEARCH_SITES`); `SocketBindAllow=tcp:8730`; firewalld service
  `halos-search` open by default like the dashboard's. Selftest: `web-search` (unit, health from
  the host and from Halogen's container with urllib), `network-config` accepts `halos-search`
  only with the drop-in and checks it the same way, `config-files` excuses the drop-in's two exact
  forms. Checked here with rootless podman 4.9.3 and SearXNG's real image: JSON on the internal
  address from a Halogen-like container that has no route out, the relay to another SearXNG, 405
  for POST. Podman 6's Quadlet writes `--flag value` (4.9.3: `--flag=value`) and orders the network's
  flags differently, so every check of its output matches `[= ]`; the Containerfile also dry-runs
  Quadlet with the drop-in. IPv6 upstreams are refused (`halos-search-out` has no IPv6). `halos
  rollback` warns while the drop-in exists (an older image has no `halos-search.network`, and
  Quadlet then makes no halogen.service). The VM test's first boot has no network, so
  `iso-install.sh` copies SearXNG's index and amd64 image (`skopeo --all --preserve-digests`, other
  blobs deleted) onto the probe disk and the VM `skopeo copy`s it into halogen's storage (`WSIMG`).
  Not run on freyja yet (Podman 6, SELinux, a real search).
  Hardening (#186, security audit of #184, owner agreed all five): `bundled|external` refuse while root's
  `api-key-off` exists and `api-key off` refuses while the drop-in exists (the search container
  reaches Halogen's API at 10.89.250.3 past Caddy, fail2ban and the access log); render-config also
  keeps `HALOGEN_API_KEY_FILE` while the drop-in exists, whatever the off file says (its
  `search_dropin` is now a fixed path, like `api_key_off`: halogen can set its manager's
  environment; `tests/config.sh` seds it), and the selftest's `api-key` WARNs on both files (FAIL
  on a 200 then); `halos-search-out` is `isolate=strict` (`true` cuts only networks that also set
  it; halogen's other bridges are internal and the download containers use pasta, so it's
  future-proofing; the build checks Quadlet's `--opt`, the selftest's `web-search` WARNs on another
  value once the unit is active, since `--ignore` keeps an old network's options; netavark 1.4
  here refuses `strict`, Fedora 45's 2.1 takes it); both search containers
  `UserNS=auto:size=4096|2048` (no ID maps to halogen's 970; the auto ranges come from halogen's
  subuids, so they overlap low IDs of halogen's default-userns containers, nothing of halOS's runs
  as those; tried rootless with SearXNG's real image and the relay) and
  `Sysctl=net.ipv6.conf.default.disable_ipv6=1`: with a user namespace libpod makes the links after
  the runtime writes sysctls, so naming eth0/eth1 fails the start (`open sysctl … no such file`,
  security audit of #186, reproduced with runc; Halogen's own container has no userns and keeps
  eth0/eth1); links made later copy `default`, `lo` keeps its own. The build checks `--userns` and
  that sysctl; the selftest reads both links' `disable_ipv6` in the bundled container (the relay's
  image has no `cat`). The relay runs as 1000 (65534 would need a 65535-ID range) and passes only
  GET/HEAD to `$HALOS_SEARCH_PATH/search` and `/healthz`, 404 for the rest, 405 for other methods
  (`handle` blocks: a bare `respond @other` is ordered after `handle`, so a POST would have been
  proxied); each `handle` `rewrite`s to its literal path (`/search?{query}`), since Caddy matches
  the cleaned, decoded, case-folded path but forwards the raw one (code review: `stats/../search`
  and `preferences/..%2fsearch` went on as sent; tried with halOS's Caddy and a stand-in upstream).
  `scripts/searxng-update.sh`: Docker Hub's tag list with `last_updated`, the newest
  `YYYY.M.D-<commit>` by date (`sort -V`), then push time (a day has several releases and the hex
  orders nothing); on the pin's own date only a tag pushed later moves it, never back; a date after
  tomorrow UTC is refused; the raw index's sha256 is the pin, checked to be an index with
  linux/amd64 whose revision label is a full commit starting with the tag's, the same digest on
  `ghcr.io/searxng/searxng`, and the commit `behind`/`identical` to master in GitHub's anonymous
  compare API (this session's proxy refuses that API, so only the fakes ran it);
  `tests/searxng-update.sh` fakes curl and skopeo and checks each refusal's message. The workflow
  (`searxng-update.yml`, like kernel-next's) commits only `versions.env` and stops if anything else
  changed.
- Shown address (owner asked): `/usr/libexec/halogen/endpoint` prints where other machines reach
  Halogen: Let's Encrypt's public name, else the host name when it has a domain, else host name +
  DHCP's domain (nmcli on the default route's link: `DHCP4.OPTION` `domain_name`, else its first
  plain `IP4.DOMAIN`; never `IP6.DOMAIN`, which any LAN host sets by router advertisement;
  `.local`/`.localdomain` and malformed labels refused) only when `getent ahostsv4` gives one of
  `hostname -I`'s addresses (code review and audit: many routers give a domain but register no
  names, and an unchecked domain would send API keys elsewhere), else `hostname -f`, else the
  first IPv4. halos-status gained `AF_NETLINK` (ip route, hostname -I); the dashboard's step is
  `ExecStartPre=-+` (a label never stops it).
  login-status, halos's `addr` and the dashboard use it (`endpoint dashboard`, root
  `ExecStartPre=+`, writes `halogen-url` in its runtime folder; `dashboard-run` exports
  `HALOS_HALOGEN_URL_SHOWN`, which halOS's one-line `sed` patch of the collector's `Info` uses for
  the page's "Halogen URL"; the build stops if the line moves; `HALOS-CHANGES.txt` in its licences).
  The https helper's self-signed names and `uncovered` include `endpoint fqdn`, so the shown name
  has a certificate and refresh restarts Caddy once DHCP gives the domain. `halos https`
  try-restarts the dashboard after a switch (the scheme). Not run on freyja yet.
- UPS (owner asked: NUT client only, the UPS hangs off TrueNAS): Fedora's `nut-client` (2.8.5,
  upsmon/upsc only; the build refuses `nut`/`nut-server`, needs `nut-monitor.service` disabled by
  and `nut.target` disabled by preset, and `/sbin/shutdown`; the package's `nut` user keeps `tty`:
  Fedora's wall isn't setgid, and upsmon's nut half runs it for ONBATT/LOWBATT warnings, Fedora
  #1774591). `halos ups [on <ups>@<host>[:port]
  [--user upsmon] | off]` through `/usr/libexec/halogen/ups` (root): `check` (shapes), `probe`
  (password on stdin; as nobody under `setsid -w`, one NUT conversation in `python3 -I`: GET VAR
  ups.status, USERNAME, PASSWORD, LOGIN, LOGOUT; one line `ok <status>`/`err <step> <reason>`),
  `write` (whole `/etc/ups/upsmon.conf`, root:nut 0640 through `mktemp` + `mv -T`, refused at a
  link; `MONITOR … secondary`, the package's `SHUTDOWNCMD "/sbin/shutdown -h +0"` kept for
  SELinux's `nut_upsmon_t`, no `POWERDOWNFLAG`), `reset` (the `/usr/etc` copy back: off leaves no
  password), `target` (only a file with halOS's first line), `status` (upsc as nobody, printable
  only). Written directly into `/etc/ups`, not a generated `/run` file via `NUT_CONFPATH`: the
  file keeps `nut_conf_t`, which upsmon's SELinux domain reads. `ups on` saves only after the
  probe passes, asks unless `--yes` (password then from stdin), enables `nut-monitor.service` and
  `nut.target` (the unit is only `WantedBy=nut.target`, whose preset ships with NUT's server
  package: without the target upsmon was gone after a reboot, security audit), restarts, and puts
  the old file back (kept as a `mktemp` beside it, also on INT/TERM/HUP) if upsmon isn't active
  2 s later. Passwords refuse spaces, `=`, `#`, `"`, `\`: upsmon sends `PASSWORD %s` unquoted and
  upsd splits there, and upsmon.conf refuses `#` in quotes (the first probe quoted them and passed
  passwords upsmon couldn't use); the probe sends them as upsmon does. `nut.conf` stays `MODE=none`, so the package's
  `nutshutdown` hook exits at once (a secondary never kills UPS power). Drop-in
  `nut-monitor.service.d/10-halos.conf`: network-online, `ProtectSystem=strict` with only
  `/run/nut` writable, capabilities SETUID/SETGID/KILL (KILL: `upsmon -c reload` signals the half
  that runs as nut), no `NoNewPrivileges` (SELinux's move into `nut_upsmon_t`, as fail2ban), the build stops if Fedora's unit gains its
  commented `ExecCondition` on `MODE`,
  `TimeoutStopSec=30s` (the package's is infinity). Audit watch `-w /etc/ups -k ups-config`.
  Selftest `ups` (INFO off, PASS on mains, WARN OB/LB/FSD, no answer, down, or not enabled for
  boot). Hardening (the audit's ideas, owner agreed): the drop-in adds `SystemCallFilter=@system-service`
  (kill, not EPERM: a refused call is audited and `Restart=on-failure` brings it back; EPERM could
  leave it up but unable to shut down), `MemoryDenyWriteExecute`, `PrivateIPC`,
  `ProtectProc=invisible`, `UMask=0077`, `SocketBindDeny=any`, `IPAddressDeny=any` with the
  dashboard's private ranges allowed (localhost covers resolved's 127.0.0.53; a public server needs
  an owner's drop-in, GUIDE.md) and `IPAccounting=yes`. The selftest's `ups-login`: PASS when the
  helper's `clients` (`LIST CLIENT <ups>` as nobody, no login, addresses only) lists the local
  address of upsmon's established connection (`ss -Htnp`, `::ffff:` dropped); else WARN on
  `Login on UPS .* failed|Set (username|password) on .* failed` in its journal since
  `ActiveEnterTimestamp`, WARN with no connection, PASS when the server won't list logins (err),
  WARN when connected but not listed. `ups-filter` as `dashboard-filter` (`IPIngressBytes` above 0
  and `0.0.0.0/0` denied). VM test (`vm-login.py` `UPS`, `UPSOFF`, `UPSFSD`; `upsd.py` on the probe
  disk, a stand-in on 127.0.0.1:3493 that answers STARTTLS with an ERR): `ups on`, upsmon in
  `nut_upsmon_t`, `Seccomp: 2`, a LOGIN, no SECCOMP record or restart, the three selftest lines;
  the NPU run then `ups off`; at its fourth boot (tang unlock), the NPU run turns it on again and the stand-in says `OB LB`
  (`UPSFSD_TANG`; owner's choice, December 2026: no no-NPU VM install any more), and `iso-install.sh` waits for upsmon to power the VM off and needs upsmon's "Executing automatic
  power-fail shutdown" on the serial log (a real forced shutdown). Review and audit of #190: the
  probe runs as nobody outside the unit's filter, so `ups on` now waits up to 20 s for the helper's
  `login` (`in`, `none`, `connected nolist|notlisted|unknown`: ss for upsmon's local address, then
  `clients`, whose output ends `listed <n>`, so an empty list is "not listed", not "won't list");
  `none` puts the old settings back and names the server's addresses outside the allowed ranges
  (`reach`: getaddrinfo as nobody, Python's `ipaddress`; keep its list equal to `IPAddressAllow=`).
  The selftest uses the same `login`, never prints this machine's address, says INFO for
  `ups-filter` with no connection (no bytes is no proof either way), and WARNs `ups-restarts` on
  `NRestarts` above 0. No TLS set up (TrueNAS offers none; upsmon still tries STARTTLS and would
  use it unverified). `tests/ups.sh` runs a stand-in NUT server on 127.0.0.1. Not run on a real
  NUT server (whether TrueNAS's upsd answers `LIST CLIENT`, which address it records) or freyja
  yet; a name lookup under the sandbox isn't tested (the VM uses an address). The VM's journal
  shows `writepid: fopen /run/nut/upsmon.pid: Permission denied` and a failed `/run/nut/upssched`
  folder: root without `CAP_DAC_OVERRIDE` (neither the bounding set nor `nut_upsmon_t` has it) can't
  write the nut-owned `/run/nut`, so `upsmon -c` commands fail (stock Fedora too); start, login and
  the shutdown don't need it. Left for the owner:
  `DevicePolicy=closed` with pts/tty allowed (wall).
- Build record (#121): the base stays the moving tag `fedora-bootc:45` (Fedora's fixes, weekly
  rebuild). `scripts/build-helpers.sh` (run by `build.sh`, or once per CI run, #122) resolves it once with `skopeo inspect` (a pinned `repo@sha256:` is checked
  to answer with that digest; a tag+digest reference is asked for as `repo@digest`, since
  containers/image refuses both), builds every stage `FROM` that digest, and labels the image
  `io.github.n4berius.halos.base` and `org.opencontainers.image.revision`. release.env gains
  `HALOS_BASE_IMAGE`, `HALOS_BASE_VERSION` (the base's version label) and `HALOS_SOURCE_COMMIT`
  (`-modified` with a dirty tree); the image keeps `/usr/share/halogen/packages.txt` (`rpm -qa`,
  written after the kernel swap) and `toolchains.txt` (each build stage's compilers). The
  selftest prints a "Fedora base" line. `scripts/build-info.sh <image>` prints labels, release.env,
  toolchains and packages (rpm inside the image for older images); `build.sh` writes it to
  `output/build-info-<edition>-<kernel>.txt`, build.yml and refresh.yml keep it as an artifact
  (refresh also puts the base lines in the run summary), and release.yml's image job runs main's
  copy (`continue-on-error`: the tag is already pushed) and publishes
  `halos-flash-<tag>-<edition>-build-info.txt`. `build-iso.sh` builds the installer on the OS
  image's label, else the tag. Not reproducible: dnf still installs from Fedora's current repos.

## Lessons already learned

- Nothing in halOS reaches halogen's service manager through `--machine=halogen@.host` any more
  (`asUserManager` in `enginecmd.go`, `as_mgr` in the selftest): that route starts a PAM `login`
  session per call (journal noise, `pam_selinux` devpts lines) and, from halosd on freyja, failed
  every console save and restart with "Failed to start transient service unit: Connection reset
  by peer" / "Transport endpoint is not connected". `asUserManager` runs them as halogen
  (`setpriv … env -i … setsid -w`, a clean environment, its own session; `wait` passes
  INT/TERM/HUP on, since the terminal no longer does; `unit()`'s output comes through a pipe,
  `cleanText`ed): systemctl over `/run/user/970/systemd/private`, systemd-run over
  `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/970/bus` (it needs the bus for `--wait`/`--pipe`).
  A restart from halos is `stop`, a write of `1` to `/proc/sys/vm/compact_memory`
  (`HALOS_COMPACT_FILE` hook; Halogen's FLAGS.md, `HALOGEN_FRAG_WARN_BLOCKS`; a `start` compacts
  only while Halogen is stopped, the flash check's start too), then `restart`, with signals held
  until the restart is queued. fail2ban runs with `TZ=UTC` (1.1.0's `mktime`
  bug, see its drop-in). The bundled SearXNG gets `SEARXNG_CONTACT_URL` (the project page) from
  its Quadlet, so Wikipedia, Wikidata and OpenStreetMap load.
- `setpriv` and `runuser` keep the caller's working folder. Run as halogen from an admin's home
  (`sudo` from `/var/home/<admin>`, 0700), podman stopped with "cannot chdir … Permission denied"
  (selftest `scratch` on freyja) and `find` fails, so every `setpriv … env` and halos's
  `as_owner` start with `env -C /`. `podman exec` gives the command the container's
  `Ulimit=memlock=-1:-1`; outside halogen's manager (whose `user@970` drop-in already allows
  unlimited memlock) halogen can't raise its own limit, so the selftest runs it under root's
  `prlimit --memlock=unlimited:unlimited`.

- The initramfs must be built with `--no-hostonly` and the `crypt systemd-cryptsetup tpm2-tss
  lvm` modules, or LUKS fails at boot on real hardware. The Containerfile checks this.
- The root volume is mounted at `/sysroot`, not `/`.
- The Anaconda `.buildstamp` product name becomes the volume group name of automatic
  partitioning (custom entry only). Keep it short.
- Guided install (#42): the default boot entry has `inst.ks=file:/halos-guided.ks`, a path inside
  the initramfs (`dracut --include` in `Containerfile.installer`). Its `%pre` runs `plan-install`
  on tty8 (`chvt`; ttys 2 to 6 get Anaconda's root shell from logind), which writes `/tmp/halos-plan.ks` (mode 600) for `%include`: storage
  (`ignoredisk`, a 1 GiB EFI partition and a 2 GiB `/boot` with fixed sizes instead of `reqpart --add-boot`'s Anaconda defaults (#151; the VM test's `BOOTSZ` checks them and prints how full `/boot` is), VG `halos`, fixed LV names), users, hostname, reboot.
  Kickstart values are single-quoted for pykickstart's shlex; `tests/guided.sh` parses them with
  pykickstart when installed. The VM test answers from a volume labelled `HALOS_ANSWERS` (file
  `answers`, read as data, never sourced), used only from the third boot entry
  (`halos.unattended=1`; `tests/grub-pick.py` selects it within grub's 5 s by watching the serial log, where GRUB draws its menu too: OCR was once too slow), so a stick
  left plugged in never starts a wipe; there `lsblk` reports no transport, so fields are
  split on `\x1f`, since `read` merges empty tab-separated ones.
- Anaconda copies the installer's `console=` boot arguments to the installed system, so every
  install from before the serial-getty fix has `console=ttyS0 console=tty0`, and systemd's getty
  generator starts `serial-getty@ttyS0`. On freyja ttyS0 exists but has no working UART, and agetty
  respawned every 10 s with an EIO. `serial-getty@.service.d/10-halos.conf` adds an `ExecCondition` running
  `stty -F /dev/%I` with its output thrown away (a skipped condition isn't restarted; systemd gives
  the condition the tty, so stty's settings line would otherwise print before every login prompt), and only the VM test's boot entry passes
  `console=ttyS0`. The VM test checks ttyS0's getty is active with the check loaded. QEMU's ttyS1 does not fail
  like freyja's ttyS0 (the getty ran there), so the skip itself can only be checked on freyja.
- `halogen.service` has `StartLimitBurst=3` in 900 s against GPU crash loops. halos's
  `start_halogen` runs `reset-failed` first, so a start or restart you ask for (also `flash use`
  and `model pull`'s offer) is never refused; only automatic restarts count.
- `halogen-enroll-tpm` uses PCR 7 and `--wipe-slot=tpm2`, so re-enrolling replaces the old
  binding. Enrolling twice on the same boot is a no-op ("already enrolled").
- In the VM test, `systemd-pcrextend` needs `SYSTEMD_FORCE_MEASURE=1` on non-UKI boots.
- `vm-login.py` types through QEMU `sendkey`. Any new character in a typed command needs a
  key mapping, or it is silently dropped. Typing costs about 0.05 s a key: the 11,700-character
  report took about 10 minutes at each of the NPU test's three boots. So the long lines (report,
  selftest, HTTPS, SSH unlock) are `SCRIPTS` in `vm-login.py`, written by `vm-login.py --scripts`
  onto a read-only `HALOS_PROBE` disk that `iso-install.sh` attaches to every boot from the
  installed disk; after login only the mount and `bash /run/halos-probe/<name>.sh` are typed. Add
  new checks to a script, not to a typed line.
- Until 0.19.0 Halogen needed the host's XRT, which halOS took from Debian trixie-backports
  and mounted at three paths. From 0.19.1 its image carries XRT 2.25, so halOS mounts none (a
  host mount must be all three libraries or none). `tests/static.sh` keeps it that way.
- Halogen 0.18.x listened on IPv4 only, so we published `0.0.0.0:8731`. From 0.19.0 it listens
  on IPv6 too, and the port is published dual-stack.
- `HALOGEN_AGENT_GUARD=watch|hold` makes Halogen add `halogen-spotter-0.6b` at start, and `hold`
  also `decider-4b` (since 0.20.5; before, both modes added both). The server never downloads, so
  `fetch-models` adds them to the fetch, and `halos model list` marks them "agent guard".
- `hf` is noisy and shows no progress in the journal. `fetch-in-container` filters it, and
  `fetch-models` logs the size downloaded every minute.
- Own NPU checkpoints (`d1-2B`, `LFM3-*`) are named by path, need NPU programs fetched, and
  are converted at first start. `halogen-npu probe` links XRT (in Halogen's image since 0.19.1), but it
  needs no NPU device (so neither the fetch nor `model pull` passes one) and only the checkpoint's config and tokenizer (checked against 0.19.0's
  image). Some of Halogen's models have no download of their own and reuse others' programs
  (`lfm3-omni-2b`, the `-fast` VL and Audio): check the model is known, not that it has a repo.
- GitHub actions are pinned to full commit SHAs with the version in a comment (`tests/static.sh`
  checks it; Dependabot updates them). Look SHAs up with `git ls-remote --tags
  https://github.com/actions/<name>`, which the session's git proxy serves for public repos.
- `cmd | grep -q` under `set -o pipefail` fails at random on long output: `grep -q` stops reading,
  the writer dies of SIGPIPE, and the pipe fails. In tests, write to a file and grep that.
- ISO install tests take about 25 to 40 minutes, and a new push cancels the previous run.
  Don't push mid-run unless you mean to.
- GitHub's runners have no native overlay diff (their kernel has `CONFIG_OVERLAY_FS_REDIRECT_DIR`),
  so every committed build step walks the whole tree: about 8 s per step for the OS image, 3 s for
  the installer. The four workflows set `BUILDAH_LAYERS=false` (one commit per stage); local builds
  keep layers, which #161's Caddy caching relies on.
- The OS image is flattened (`FROM scratch` + `COPY --from=os / /`) after its `dnf remove`
  step, with `/sysroot/ostree` deleted first, as Fedora's rechunker does. Otherwise the removed
  files still ship in the base image's layers inside the ISO. File capabilities survive the copy.
- GitHub release assets must be under 2 GiB. Since the trimmed, flattened image (#22, #26) the
  ISO ships as a plain `.iso` of about 1370 MiB; `package-iso.sh` falls back to `.iso.xz` if not.

## Where the work stands

Open issues are the source of truth, prioritised with the `priority: high/medium/low` labels
and tracked on the owner's project board. [ROADMAP.md](ROADMAP.md) holds the order and
[CHANGELOG.md](CHANGELOG.md) what each release changed. `AGENTS.md` has the current state (branches,
pipeline, console); the notes below are the history per Halogen version. When this list was started (after
`v0.20.0`):

- Released: `v0.20.0` (2026-11-09), the first stable on Halogen 0.20.0, promoted from `rc.2`
  (built from main at #87; `rc.1` was beta.1 unchanged). It passed freyja's checks (selftest, bench,
  `flash check`, `npu off`/`on`, tab completion, restarts, OvisOCR3 `model pull`), and freyja was
  reinstalled with the guided installer (#42), which wiped `/srv`, so its settings were set again.
  On edge since: the tokenizer fill-in for checkpoints that ship none (#88). The issues for #14, #15,
  #40 and #56 are closed. Freyja serves the official checkpoint or its own (Signal-3.8-Flash-Next-HGN-v2),
  swapped as needed, at the `performance` profile.
- Next: tang unlock (#44) awaits a run on freyja; GGUF in `flash pull` (#61) too.
- **Halogen 0.20.0** (stable since `v0.20.0`): 0.20.0 (ROCm 10.1 in its image, OvisOCR3 document parsing on the NPU as your
  own checkpoint, faster prefill, a strict-tool-call crash fixed; the Flash checkpoints and weights
  revision unchanged) is pinned by #78. Between source commits 47ceb43 and 8242b15, FLAGS.md,
  `deploy/entrypoint.sh` and host-setup's requirements are unchanged (only image tags in examples),
  so `options.allowed`, `halogen.env.default`, the Quadlet and kernel arguments stay as they are.
  OvisOCR3 (`ATH-MaaS/OvisOCR3`, 1.7 GB safetensors) goes through `model pull` into `custom` (the
  probe's base is `ovisocr3`, confirmed on freyja, not LFM or decider; its NPU programs in `models.txt` have no pinned revision, like
  `halogen-spotter-0.6b`, so an upstream push to them breaks the fetch's hash check), served as
  `OvisOCR3` from `/models/custom/OvisOCR3`; GUIDE.md mentions `HALOGEN_WEIGHTS_LOCK=1` (already
  allowed) beside it.
- **Halogen 0.20.1** (#95, on edge, not yet released): reply-end prompt-cache entries by default
  (one more entry per slot, about 112 MiB each; `HALOGEN_CACHE_REPLY` is read by
  `deploy/entrypoint.sh` but isn't in FLAGS.md, so it isn't allowed here), `HALOGEN_FORK_MAP=auto`
  retired (accepted and ignored), `HALOGEN_FORK_AUTO_KEEPS`/`_AUTO_END_ONLY` no longer read (the
  first dropped from `options.allowed` and the templates; `render-config` drops it from an old
  `halogen.env`). Between source commits 8242b15 and d2f4286 only that entrypoint line, FLAGS.md's
  fork rows and image tags in examples changed: Quadlet, kernel arguments, host-setup, the Flash
  checkpoints and weights revision stay. The image's `/opt/halogen/npu/models.txt` is byte-identical
  to 0.20.0's (read from the layer, anonymously from ghcr.io), so no NPU program downloads again.
- **Halogen 0.20.2** (#100): a little faster with concurrent requests and on long conversations'
  first token, and `d3-lite` 14 to 18% faster on the NPU (whether its NPU programs changed, and so
  download again, wasn't checked: the image's `models.txt` wasn't compared with 0.20.1's; the
  fetch checks whatever it downloads against it). Between source commits d2f4286 and
  2e05e1f, FLAGS.md and host-setup's requirements are unchanged (only image tags in examples), so
  `options.allowed`, the templates, the Quadlet and kernel arguments stay. `deploy/entrypoint.sh`
  passes two more names through, `HALOGEN_RENDER_ONCE` and `HALOGEN_TOKENIZE_SPLIT`, which aren't
  in FLAGS.md, so they aren't allowed here (as `HALOGEN_CACHE_REPLY`). The Flash checkpoints and
  weights revision are unchanged.
- **Halogen 0.20.4** (#111, includes 0.20.3): `d3-nano` 7 to 9% faster on the NPU (0.20.3); short
  follow-up turns read 15 to 50% faster, 10 to 20% more throughput above 8 KV slots, and
  `tool_choice: "none"` no longer leaks `<tool_call>` markup (halogen-flash-server#253). Between
  source commits 2e05e1f and de6e7f8, FLAGS.md is unchanged and host-setup changes only image tags,
  so `options.allowed`, the templates, the Quadlet and kernel arguments stay. `deploy/entrypoint.sh`
  passes one more name through, `HALOGEN_TOOL_NONE_MASK`, not in FLAGS.md, so not allowed here (as
  `HALOGEN_CACHE_REPLY`). The Flash checkpoints and weights revision are unchanged. The image's
  `models.txt` differs from 0.20.2's only in `d3-nano`'s NPU programs (new revision, about 135 MB,
  fetched again only where `d3-nano` is in `HALOGEN_NPU_MODELS`; not in the default templates).
- **Halogen 0.20.5** (#140): faster decoding with several requests (a new decoding-state form;
  `HALOGEN_DN_STATE=fp32` restores 0.20.4's, and a prompt cache saved by 0.20.4 is rebuilt),
  Indic-script prompts tokenized by the checkpoint's own pattern (`HALOGEN_TOKENIZER_NATIVE`), LFM3
  on the NPU about twice as fast on long prompts, XRT 2.27 in the image (halOS mounts none), and
  `HALOGEN_NPU_KILL_S` (NPU edition: a stuck NPU job takes the NPU engine down after 1800 s and it
  restarts). All three are in FLAGS.md, so allowed and commented in the templates. Between source
  commits de6e7f8 and 1548d42, host-setup changes only image tags, so the Quadlet and kernel
  arguments stay. `deploy/entrypoint.sh` also passes `HALOGEN_TOKENIZER_NATIVE`, and
  `HALOGEN_FORK_UNMATCHED_RELEASE` and `HALOGEN_MODEL_NAME_CHECK` as front-end-only names not in
  FLAGS.md, so those two aren't allowed here (as `HALOGEN_CACHE_REPLY`); `watch` no longer loads
  `decider-4b`, so `fetch-models` and `model list` follow. The Flash checkpoints and weights
  revision are unchanged (upstream: "the Flash checkpoints and the GEMM tuning are 0.20.4's"). The
  image's `models.txt` differs from 0.20.4's only in `lfm3-1.7b` and `lfm3-1.7b-fast` (new
  revisions, about 440 MB each, fetched again only where an LFM3 checkpoint is in
  `HALOGEN_NPU_MODELS`; read from the layer, anonymously from ghcr.io).
- **Halogen 0.20.6** (#143, the update workflow's PR, finished by hand): a draft head
  `qwen38-flash-next-drafter-r2.hgn` (1.4 GiB) that the entrypoint uses when it lies beside the
  checkpoint (`dirname $HALOGEN_CHECKPOINT`) and `HALOGEN_CK_OVERLAY` is unset (blocked here, a
  path); upstream fetches it only with `HALOGEN_DOWNLOAD`, which halOS never sets, so it is an
  official file now: `fetch-in-container`'s list, `fetch-models`' `official` and link removal,
  `preflight`, `weights-sums.sh`. It was added to the weights repo in `bd9765d` (2026-11-16) with
  every other file's LFS oid and the tokenizer unchanged, so `HALOGEN_WEIGHTS_REVISION` moved there
  and `weights.sha256` gained one line. An upgraded machine finds it missing, downloads only it
  with the top writable, and hashes all official files once. Custom Flash checkpoints (folder
  `flash/<name>`) have no draft head beside them and keep their own (not copied: whether it suits a
  fine-tune isn't known). New in FLAGS.md and allowed: `HALOGEN_CONC_MODE`, `HALOGEN_NPU_STALL_S`
  (NPU). Host-setup changes only image tags. `models.txt` adds `lfm3-1.7b-qad` (441 MB) and pins
  revisions for `halogen-spotter-0.6b` and `ovisocr3` (same files). `:qad` (#144): an own LFM3
  path with `:qad` is probed with `halogen-npu probe <dir> --form qad`, as the entrypoint does, which
  answers `base=lfm3-1.7b-qad`; `own_parts` then fetches that model's programs, `own-bases` keeps
  `<path>:qad=lfm3-1.7b-qad` (`model list` maps it as is), `own_models` strips `:qad` and stats the
  folder's `*.gguf`, and `halos`/`model-pull`'s in-use checks strip `:qad` like `:fast`.
  `model pull --qad` (after the normal pull) reads the `<base>-qad` line's `source=<repo>@<40-hex>`
  from the image's `models.txt` (`LiquidAI/LFM3-1.7B-GGUF@cd0c74c…` for 0.20.6), downloads only
  `*-QAD-Q4_0.gguf` at that commit into the checkpoint's folder (same named container, the folder
  alone writable, no HF token: the repo is public; on a first pull while the folder is still
  `.pull/<name>`, which Halogen's container can't reach, security audit; a failed 4-bit step still
  moves the folder and prints `path=`, and halos offers the other forms, then exits 1), probes it `--form qad` offline and read-only, requires `base=<base>-qad`, and
  prints `qad=1`, after which halos offers the `:qad` entry; without `--qad` it only mentions
  the form when the image has one. Like the safetensors pull, the GGUF isn't hash-checked beyond
  hf's own transfer (no HF sha256 compare). `HALOGEN_CK_OVERLAY` left gen-options' BLOCKED (owner:
  yes); `render-config` passes only the value `none` (a path would reach files the fetch doesn't
  check), and the templates say so (code review of #144: upstream's `check_sidecar` runs a
  checkpoint with a quality sidecar (`<ckpt>.overlay.hgn`, which `flash pull` fetches) bare under
  `none`; the template's text says so). Code review of #143: `flash pull` skips
  the drafter as a checkpoint candidate (Peonist's layout now ships one beside the checkpoint);
  the selftest's weights line reads the drafter's download record first (an upgraded machine
  keeps v2's from the older pin) and says every file is hash-checked; `flash list` counts the
  drafter in the official size. With `HALOGEN_NPU_STALL_S` (60 s default) a long NPU job makes
  `/health` answer 503 `engine_stalled`: login-status shows "starting", the selftest's `api-ipv4`
  FAILs and `bench` refuses while it lasts; no restart follows (the Quadlet has no Health keys and
  the image no Healthcheck).
- **Halogen 0.20.7** (#148, the update workflow's PR, finished by hand in #149): the
  concurrency mode is the default (`HALOGEN_CONC_MODE` unset = on wherever it can run, `0` = the old
  mode; the entrypoint falls back with one startup line beside a GGUF, w4b or `HALOGEN_MTP=0`), and a
  new draft head `qwen38-flash-next-drafter-r2-ht4.hgn` (1.39 GiB, weights commit `5c72aef`; the pin
  moved to `05ec74b`, a README upload after it, with every other file's hash unchanged). The
  entrypoint reads `-ht4` beside the checkpoint, else 0.20.6's `drafter-r2` (`DRAFTER_PREV`). The
  `-ht4` file replaced `drafter-r2` in the official list (`fetch-in-container`, `fetch-models`,
  `weights-sums.sh`, the tests); `drafter-r2` is no longer fetched, but one kept on disk stays for a
  rollback, is hashed like a kept vision tower (`weights.sha256` still lists it) and a link at its
  name is removed and refused (`preflight`) as before. FLAGS.md changed only `HALOGEN_CONC_MODE`'s and
  `HALOGEN_CK_OVERLAY`'s text and a vision timing; host-setup only image tags; `models.txt` is
  byte-identical to 0.20.6's (read from the layer), so no NPU program downloads again.
- **Halogen 0.21.0** (#182; the update workflow stopped at `tests/run.sh` on the new option and
  opened nothing, so `halogen-update.yml` now opens a draft PR with the failing lines in its body
  and fails the run after): Flash-Next's engine is 0.20.7's. New: Qwen3.8-27B in the same image
  (the entrypoint's `engine_for_checkpoint` reads the HGN header's model id, bytes 40..103, and picks
  `flash_serve` or `flash_serve-dense27` when the image sets `HALOGEN_IMAGE_ENGINES`; it refuses an
  id it has no engine for, also in `verify`, so an own checkpoint with an unexpected id fails the
  re-verify and render-config serves the official one; bf16-to-hgn writes `qwen3.8-flash-next-v2`,
  what convert writes for a GGUF wasn't checked). The 27B as an own Flash checkpoint (#185, owner asked; the use case: a machine short of
  memory, so `flash pull 27b` is Peonist's `peonist-ai/halogen-qwen3.8-27b-ht4` as `qwen3.8-27b`,
  pinned (#187) by `HALOGEN_27B_REPO`/`_REVISION`/`_SHA256` in versions.env (path:sha256 of every top-level
  `.hgn` and `tokenizer/` file, written by `scripts/pin-27b.sh`, which `halogen-update.sh` runs, so every
  Halogen update PR moves it to the newest commit) and release.env: `pull 27b` refuses `--revision`,
  needs HF's commit to be the pin, sees only pinned files (others are dropped from the listing), refuses
  a differing LFS hash before the download and checks every file (small ones too) by the pinned sha256;
  `tests/flash.sh`'s `pin27` writes the fake pin; an already downloaded 27B keeps its commit (no re-pull);
  owner's follow-up: choose by memory: no choice file, or `auto`
  (`flash use auto`; `valid_name` refuses `auto`), with MemTotal under 100 GiB (the selftest's
  line; `HALOGEN_MEMINFO` test hook in render-config, fetch-models, halos) makes render-config
  serve `qwen3.8-27b` when its `halos.info` is there (else official, said), fetch-models run
  `flash-checkpoint pull 27b` when it isn't `verified=pass` (a failure only warns) and re-verify
  it like a chosen one; owner's choice: then, unless every official file is already there
  (`official_there`), `skip_flash`: the download gets `SKIP_FLASH=1` (fetch-in-container skips the
  Flash files and tokenizer) and the top `:ro`, no hash check (the `weights-unchecked` marker stays
  for the later download) or Flash verify, space 20 GiB, stamp `<want>-no-flash`, and exit 1 when
  the 27B still isn't `verified=pass` or `render-config --show` doesn't name it (a fallback would
  serve official files nobody downloaded or checked: security audit); the fetch's own settings
  render passes `HALOGEN_MEMINFO=/dev/null` too (official); preflight's 100 GiB check fails only
  when the rendered checkpoint's header isn't `qwen3.8-27b-*`; `flash pull` needs the official
  tokenizer only for a Flash-Next checkpoint (checked by name, again by header), and pull/remove
  refuse the checkpoint `render-config --show` serves (`served_name`), not only the saved choice
  (code review); `flash remove auto` still removes an old folder of that name; `flash use official` saves `official`, which memory never overrides;
  halos's `chosen_flash` works auto out (`flash_raw` is what's saved), status/list say
  "chosen by memory"; the selftest's memory line WARNs, not FAILs, under auto; and GUIDE.md has a memory table from the entrypoint's
  `kv_budget_note`: Flash 68 GiB weights + the 47.7 GiB table through the file cache, ~29 KiB per
  position; 27B ~13 GiB, ~73 KiB per position; the official Flash files are still fetched):
  `flash-checkpoint`'s `is_27b_file` follows the entrypoint: header id `qwen3.8-27b-*` of an HGN1
  file (only NULs dropped, case-sensitive); the entrypoint uses the name `qwen38-27b-*.hgn` only
  for a file that isn't there and refuses an existing one with no id, so the name is only the
  pull's guess before the download. Pull: guesses by name, then decides by the downloaded header
  (`companions` swaps the vision tower and drafter list when they disagree; the wrong tower goes
  with the sweep of unwanted `.hgn`; the space check counts both towers, the table and every
  drafter); a 27B gets `qwen38-27b-vision.hgn`, no drafters, no lookup table, no `--resident-gib`
  (Flash's binary), and a repository without `tokenizer/` is refused (the official one is
  Flash-Next's; verify doesn't fill one in for a 27B). `verify_dir` also fails a checkpoint whose
  header id is one of the entrypoint's companion ids (verify passes those, a start refuses them). `verify_dir` records
  `model=qwen3.8-27b|qwen3.8-flash-next` in `halos.info` (halos's `flash list`, `use`,
  `check`, `drafter` read it; the helper's `check`/`drafter` read the header again under the
  lock: `check` refuses a 27B, `drafter` takes only `official`, which drops a line).
  render-config reads `mid` (HGN1 only) before the vision check: for a 27B the tower is
  `qwen38-27b-vision.hgn`, the drafter block (including Peonist-layout `none`) is skipped,
  `HALOGEN_COMPOSABLE_CONTEXT=1` is ignored (the entrypoint exits 1 on it), and
  `HALOGEN_MODEL_ID` defaults to `halogen-qwen3.8-27b` (the entrypoint's own default, said so
  `config` and bench-tools name it). halos's settings state gains `flash-27b <name>` and the
  settings screen offers such a checkpoint no draft head; the selftest's `draft-head` says a 27B
  takes none. The entrypoint itself sets `HALOGEN_FORK_GIB=3`, skips
  `drafter_head` and the ngram check, and the concurrency mode falls back. LoRA `adapters/` stays
  refused by preflight (#183). Not checked: `bench` (halogen-bench.py's model name), the
  27B's speed and memory beside the NPU models, and the image's `HALOGEN_IMAGE_ENGINES` (blobs
  unreadable here): freyja.
  `HALOGEN_WEB_SEARCH_URL` (SearXNG for `/v1/messages`' `web_search` tool) stays in gen-options'
  BLOCKED: only `halos web-search` turns it on (see "Web search" above). Several API keys now split the prompt
  cache per key (halOS has one key). FLAGS.md otherwise changed only text; host-setup only image
  tags; the weights repo and revision are unchanged (Flash-Next unchanged). This session could
  read ghcr.io manifests but not blobs, so the image's `models.txt`, env and `halogen-bench.py`
  weren't compared with 0.20.7's (bench refuses a tool without `lead_line`/`ask`/`main`).
- **Halogen 0.22.0** (#192, the update workflow's PR) and model families (#194, owner asked):
  Qwen4-35B-A3B joins the image (engine `qwen4a3`, header id `qwen4-35b-a3b*`, model id
  `halogen-qwen4-35b-a3b`, text only until 0.22.2 (see below); its table
  `qwen4-35b-a3b-ht4-ngram.hgn` and draft head `qwen4-35b-a3b-drafter-v1.hgn` beside the checkpoint,
  the entrypoint's `drafter_head` picks the head itself after `halogen-tools head-file --base` says it
  fits; its own tokenizer, and the entrypoint refuses a Qwen 3 tokenizer with it and a Qwen4 one with
  the others). Owner's layout choice then: files stay where they are (official Flash-Next at the top,
  everything else in `flash/<name>`), grouped by family only in the commands (since #259 the
  official files are in `flash/qwen3.8-flash-next` too: see "Official files' folder"). `flash-checkpoint`'s
  `family_of_id/_file/_name` (`flash-next|27b|35b-a3b`), `model=` in halos.info gains
  `qwen4-35b-a3b`; `flash pull 35b-a3b` is pinned like the 27B (`HALOGEN_35B_REPO/_REVISION/_SHA256`,
  `scripts/pin-model.sh 27B|35B`, which replaced `pin-27b.sh`; `halogen-update.sh` moves both), needs
  the table and `tokenizer/` from the repository (a third party's identical table is reflink-copied
  from `flash/qwen4-35b-a3b` after re-hashing; one with Peonist's `tokenizer.json` and no
  `generation_config.json` gets Peonist's after the hash check: copied from `qwen4-35b-a3b`, or
  downloaded from `HALOGEN_35B_REPO` at the pin by a container that mounts only `.gen35/` and has
  no token; copied first, then checked against `HALOGEN_35B_SHA256`; `generation_config=peonist`
  in halos.info), takes only `drafter35` as drafter, and (0.22.2)
  `vision35` (`qwen4-35b-a3b-vision.hgn`) as its vision tower.
  verify gets `-e HALOGEN_CHECKPOINT=<this folder's checkpoint>` (0.22.0's verify passes `--served
  $HALOGEN_CHECKPOINT`; untested against the real image) and skips both tables. `valid_name` refuses
  `flash-next`, `27b`, `35b-a3b`; `halos flash use <family>` picks Peonist's (`official`,
  `qwen3.8-27b`, `qwen4-35b-a3b`), `flash list` prints a section per family with a BY column
  (Peonist when `repo=peonist-ai/*` and no `gguf=`/`converted_with=`). Model id (owner): render-config
  sets `HALOGEN_MODEL_ID` for every own checkpoint, Halogen's family name for Peonist's, the folder
  name for a third party's; none for the official one (Halogen's default is its name); halogen.env's
  wins. `status`, `flash list`, `flash use` and the selftest's `model-id` say it. `flash drafter`/`check`
  refuse 35b; render-config names no draft head for it; preflight lets it run under 100 GiB; the
  selftest's memory line WARNs (not FAILs) for a chosen 27B/35B. settings state `flash-35b <name>`.
  Not checked against the real 0.22.0 image or on freyja: the qwen4 checkpoint's exact header id,
  verify with `--served`, the 35B's start, memory and speed. Not done: 0.22.0's delta checkpoints
  (`delta_setup`: a fine-tune's changed tensors over a base file beside it), copying Peonist's 35B
  draft head to a third party's build, Flash-Next fine-tunes picking the official head by
  themselves now (`drafter_head` for `qwen3.8-flash-next-*` ids; render-config still names it).
- **Halogen 0.22.2** (#201, the update workflow's PR; #204): Qwen4-35B-A3B reads images with
  `qwen4-35b-a3b-vision.hgn` (893 MB) beside the checkpoint and `HALOGEN_VISION_TOWER=1` (the
  engine is 0.22.1's). The image's `/usr/local/bin/entrypoint.sh` differs from the public
  `deploy/entrypoint.sh` at 7640781, which is still 0.22.1's: the image drops `check_vision`'s
  `qwen4a3` refusal and adds the tower to `download_plan` (read from the image layer, anonymously
  from ghcr.io, whose blobs are readable now). Lesson: at a Halogen pin, compare the image's
  entrypoint, not only the repository's.
  `HALOGEN_35B_REVISION` moved to `468cccd`, which adds the tower to `HALOGEN_35B_SHA256` (every other
  file's hash unchanged). `flash-checkpoint`'s `companions` gives the 35B `vision35`, the space check
  counts it, and the pull says "text only" only when the repository has no tower; render-config
  picks the tower by family and drops the 0.22.0 rule that ignored `HALOGEN_VISION_TOWER` for the
  35B; GUIDE.md says to pull again for the tower (a re-pull of the same repo keeps the hashed files).
  Between source commits 49cb9d8 and 7640781 only docs, CHANGELOG, compose files and image tags
  changed: FLAGS.md and host-setup's requirements are unchanged (and the image's entrypoint only as
  above; `models.txt` is the same layer as 0.22.1's), so
  `options.allowed`, the templates, option-kinds, the Quadlet and kernel arguments stay. The weights
  revision and the 27B pin are unchanged. Not checked: the 35B's start with the tower, its memory
  and image speed (freyja).
- **Halogen 0.22.3** (#210, the update workflow's PR, finished by hand): `HALOGEN_THINK_PRESENCE_PENALTY`
  (35B only, -2 to 2) is new in FLAGS.md, so allowed, commented in the templates and given an
  option-kinds line (the workflow stopped at `tests/run.sh` without it). The image's entrypoint again
  differs from the public `deploy/entrypoint.sh` at e0e3eb0 (still 0.22.1's text): it adds
  `model_sampling_defaults` (the 35B gets temperature 1.0, top_p 0.95, top_k 20 when unset; the
  think penalty is dropped with a line on other models), `arena_fits_q4` (a 1M-context 35B keeps
  `HALOGEN_MAX_TOK` 32768 unless the KV pool and arena pass the GPU's `mem_info_gtt_total`) and
  exports `HALOGEN_HC_SN_DEC` (default 2; not in FLAGS.md, so not allowed here). New layers: the
  engine binaries, `qwen4a3-tune.plan`, `serve_api.py`, the entrypoint; `models.txt` and
  `halogen-bench.py` are 0.22.2's layers (read anonymously from ghcr.io). Host-setup changes only
  image tags; the weights revision and both pins are unchanged.
- **Halogen 0.22.4** (#227, the update workflow's PR, finished by hand): a new Qwen4-35B-A3B draft
  head, `qwen4-35b-a3b-drafter-v2.hgn` (510 MB). The image's entrypoint (again ahead of the public
  `deploy/entrypoint.sh` at 39e1a82, which still names `-v1`) sets `Q4_DRAFTER_NAME` to `-v2` and
  `Q4_DRAFTER_PREV` to `-v1`, so `drafter_head` uses `-v1` only when `-v2` isn't beside the
  checkpoint. Only two layers changed from 0.22.3's (the entrypoint and `/opt/halogen/bin/halogen`;
  `models.txt` unchanged). `HALOGEN_35B_REVISION` moved to `b49f2a5`, which adds `-v2` to
  `HALOGEN_35B_SHA256` (every other hash unchanged). `flash-checkpoint`'s `drafter35` is `-v2`,
  `drafter35_prev` `-v1`: a pull takes `-v2` when the repository has it, else `-v1`, and keeps (re-hashes,
  lists as `drafter=`) a plain `-v1` an older pull left beside `-v2`, for a rollback to 0.22.3
  (code review); the selftest's `draft-head` PASSes on `-v2` and says INFO on `-v1`. FLAGS.md
  added or removed no option and host-setup changed only image tags; the
  weights revision and the 27B pin are unchanged. The update workflow's run failed only because
  shellcheck 0.9.0 on GitHub's runners flagged #216's `A && B || C` lines (#228). Not checked: the
  `-v2` head's speed and start (freyja).
- **Halogen 0.23.1** (#272, the update workflow's PR, finished by hand; includes 0.23.0): FLAGS.md is
  byte-identical to 0.22.4's, so `options.allowed`, the templates and option-kinds' lines stay
  (`HALOGEN_KV_SLOTS`' hint now names the new default). The image's entrypoint at e4a152b now equals
  the public `deploy/entrypoint.sh`; against 0.22.4's image it adds: Qwen4-35B-A3B's default
  `ENG_SLOTS` 8 (others 4), more 35B engine defaults (`HALOGEN_HT_DN889` 3, `HALOGEN_WIDE_DRAFT`,
  `HALOGEN_WP_TM4_ROWS`, `HALOGEN_HT_W917`; not in FLAGS.md, so not allowed here), and Loom programs:
  when `HALOGEN_CHECKPOINT` is a folder with `model.json`, `flash_serve-loom` runs it
  (`HALOGEN_LOOM_PRESET`/`_MODE`/`_SAMPLER`, only in docs/loom.md, not FLAGS.md: not allowed), the
  model id comes from `model.json`, and the package's own `tokenizer.json` is used. halOS never names
  a folder as the checkpoint (render-config names an `.hgn` file), so a Loom program can't be served
  by accident; serving one is a separate feature (pull, checks, model id), not done. `models.txt`
  and `halogen-bench.py` are 0.22.4's layers (read anonymously from ghcr.io), so no NPU program
  downloads and bench needs nothing. `/metrics`' prompt counters now move during prefill and
  `llamacpp:prompt_tokens_seconds` is live (generated tokens since 0.23.0): the engine collector's
  exact seconds come from `dt / gauge` while tokens move, and a read with the gauge present but no new
  tokens now adds no time (before, it fell back to the seconds total, which, if it still jumps at a
  request's end, counted a prefill twice; `TestEngineLiveCounters`). The Engine screen's "Service"
  (engine seconds in 30 s over the requests that ended in it) reads low for long requests if
  `requests_total` still counts only at the end: to check with a `/metrics` capture on freyja; `/health` `busy` now means any request in flight (nothing in halOS reads it);
  new `halogen:schema_enums_degraded_total` and `/slots` fields aren't read. A thinking budget now
  ends one token earlier on Flash-Next and the 27B (upstream's fix; their kernels are unchanged). The 27B and 35B pins
  moved to README-only commits (every pinned file's hash unchanged). Not checked: the 35B with 8 slots
  beside the NPU models, its speed (freyja).
- Hardening after #182 (its security audit, owner agreed): `preflight` fails on anything at
  `/srv/models/adapters` or `/srv/models/flash/*/adapters` (0.21.0's `adapters_setup` runs
  `lora_to_hgn.py --scan` on the folder beside the checkpoint at every start, 27B only today;
  the download and pull containers can write there, halOS makes none). `halogen-update.yml` and
  `kernel-next-update.yml`: `permissions: {}` at the top, the write rights on the job, checkout
  with `persist-credentials: false`, and the token reaches git only in the step that opens the PR
  (`GIT_CONFIG_COUNT`/`_KEY_0`/`_VALUE_0` for `http.https://github.com/.extraheader`, the base64
  masked, `core.hooksPath=/dev/null`), so `tests/run.sh` and the update scripts can't leak it by
  accident (a hostile earlier step could still reach it through `$GITHUB_ENV`: a second job would
  be the wall). preflight skips `flash/<x>/adapters` when `<x>` isn't a name render-config serves,
  and prints the removal with `printf %q` through `runuser -u halogen`.
- The ISO install test also runs when `versions.env` changes (#78), so every Halogen update PR
  gets the LUKS + TPM install in a VM, about 15 to 20 minutes, NPU edition only.
- Known upstream: bootc 1.17.1 rewrites `/etc/fstab` at every boot on Anaconda installs
  (bootc-dev/bootc#2592); `bootc-fstab-edit.service.d/10-halos.conf` skips it. `bootc switch` to
  the ref a machine already follows does nothing; use `bootc upgrade`.

The owner's test machine is "freyja": an AMD Ryzen AI Halo Developer Platform (128 GB,
2 TB NVMe), NPU edition, Secure Boot on.

## Commits and pull requests

Use plain, specific messages that explain why. PR descriptions have a summary and a test plan
with checkboxes, and say whether real hardware was involved.

Every PR that changes what users get adds a plain-language line under **Unreleased** in
`CHANGELOG.md`, with its PR number. After the owner releases, the next PR moves those lines under
the new version's heading (the release workflow numbers releases, so the version isn't known
before). Keep `ROADMAP.md` in step when an issue is done, added or reordered.

Before asking the owner to merge a PR, run the `code-reviewer` subagent on it and fix or answer
what it finds. Run `security-auditor` too when the change touches services, permissions, the
firewall, containers, secrets, the installer or LUKS/TPM. Hardening it suggests goes in its own
PR, only once the owner agrees.
