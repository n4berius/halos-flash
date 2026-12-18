# Changelog

This file tells what changed in each halOS release, newest version first, in plain language. Dates
are UTC. The numbers link to the pull requests with the details. Halogen's own changes are in its
[changelog](https://github.com/peonist-ai/halogen-flash-server/blob/main/CHANGELOG.md).

Each pull request adds its lines under **Unreleased**. After a release, the lines move under the
release's version. A beta, RC or stable release that promotes an earlier release lists only what
it promotes.

## Unreleased

- Clearer `halos help` (#304): the commands are grouped (OS, machine, Halogen, models), and the
  service-only commands (`collect`, `collect-engine`, `daemon`) are no longer listed. The command
  reference now opens with `halos` as the one command. No command changed.
- A PII scrubber keeps personal data local (#302): `scripts/pii-scrub.py` redacts emails, SSNs,
  card numbers, API keys, secret assignments, phone numbers and MAC addresses from text, and
  reports only the categories and counts it found, never the values. It is the privacy backstop
  for an escalation gate that scores a task on the local model and hands a complex one to a
  frontier model only after its PII is stripped; the scoring and routing side is a follow-up.
- Project agents (#300): the nine helper agents (review, security audit, CI triage,
  install-test debugging, conflict merges, Halogen bumps, plus new `researcher`,
  `second-opinion` and `release-prep`) are now defined for OpenCode in `.opencode/agents/`,
  each pinned to a model on the subscriptions and the local server (no API tokens): Claude's
  for review and security judgment, the local Qwen4 for high-volume work, OpenAI's for
  cross-checks. Each agent's permission rules deny the writes and secrets it must not touch
  where OpenCode can enforce it; `AGENTS.md` says which limits are rules and which rest on the
  prompt. See the subagent table in `AGENTS.md`.
- Halogen 0.23.5 (#298): bug fixes and no new settings; Flash-Next, Qwen3.8-27B and Loom programs
  run the same engines as in 0.23.4. Qwen4-35B-A3B with `HALOGEN_KV_SLOTS` raised above 8 no longer
  stops some requests that use a JSON schema partway with an error while other requests run (0.23.2
  to 0.23.4 were affected; the default of 8 was not). When the disk prompt cache is full, removing
  its oldest entries no longer makes the next request wait. A request that names a different halogen
  GPU model than the one loaded now gets a 404 `model_not_found` instead of the loaded model
  answering it. A tool parameter that accepts a string or a list now receives a list as a list.
- Safer Flash downloads (#297): `flash pull` removes the checkpoint's record (`halos.info`) before
  the download starts and writes it again only when its own checks pass, so a download that stops
  never leaves a record that says "checked". The Hugging Face token goes only to downloads that
  need it (a gated or private repository); open ones are downloaded without it.
- Two more Qwen4-35B-A3B checkpoints in the Flash list (#295): johnlockejrr's `Cyber-Frost-35B-ht4-HGN` and `Dark-Frost-35B-ht4-HGN` (both open, Apache-2.0). Pull one with `sudo halos flash pull <name>` or pick it in the console's Settings.
- First-boot setup on the display asks which model Halogen serves (#294): chosen by memory (the
  default), Qwen3.8 Flash-Next, Qwen4-35B-A3B or Qwen3.8-27B. The first download then gets the
  model that you chose. `sudo halos flash use <name> --later` does the same from the command
  line: it saves the choice for the next start, and a listed checkpoint is downloaded then. The
  last setup screen tells how to connect from your own computer: the `halos` client, or SSH while
  it is on.
- Two more Qwen4-35B-A3B models in the Flash list (#291): Quat3rnion's
  `Swift-Qwen4-35B-A3B-abliterated` and johnlockejrr's `Qwen4-35B-A3B-loom` (a Loom program).
  `flash pull` can now take a checkpoint that a repository keeps one folder down
  (`--file halogen/<file>.hgn`).
- The console's Settings screen has a **Preview model** row (#290): it lists Inkling-2-Mini, its
  fine-tunes and Flint, downloads them in the background, switches Halogen to one and back to the
  regular models. Lists now show the official Qwen3.8-Flash-Next checkpoint by its Hugging Face
  name, `halogen-qwen3.8-flash-next`, instead of "official"; `sudo halos flash use
  halogen-qwen3.8-flash-next` chooses it (`official` still works). An own checkpoint you pulled under that name is renamed
  to `halogen-qwen3.8-flash-next-own` at the next start, with your choice (#292).
- Halogen's preview models (#288): `sudo halos preview pull|use|off` serves Inkling-2-Mini
  (Peonist's, and johnlockejrr's four versions) or Flint (1.1 and the first one) from Peonist's
  preview images, pinned by digest. halOS downloads the weights and checks each file against its
  own list. While a preview serves, the NPU models, agent guard and prompt cache are off, and only
  the API's settings from `halogen.env` apply. Not yet tried on the test machine.
- Loom programs (#287): `flash pull` now downloads a Loom program (Halogen 0.23's compiled text
  programs: a folder with `model.json`) and the weights files its `model.json.lock` pins, checks
  every file against its hash, and `flash use` or the console's Settings ("Loom programs") serve
  it. halOS lists johnlockejrr's four Loom programs. The three Loom settings
  (`HALOGEN_LOOM_PRESET`, `_MODE`, `_SAMPLER`) can be set in `halogen.env`. Not tried on real
  hardware yet.
- Three more Qwen4-35B-A3B checkpoints in the Flash list (#286): johnlockejrr's
  `ThinkingCap-Qwen4-35B-A3B-Heretic-ht4-HGN`, `AtomicChat-Qwen4-35B-A3B-Uncensored-ht4-HGN` and
  `Swift-Qwen4-35B-A3B-ht4-HGN` (all open, Apache-2.0). Pull one with `sudo halos flash pull <name>`
  or pick it in the console's Settings.
- Halogen 0.23.4 (#285, with 0.23.3): Qwen4-35B-A3B now really serves 8 requests at the same
  time (the images since 0.23.0 served 4), fits more requests when busy, reads prompts up to 10%
  faster and reaches the first token sooner in long conversations (when memory runs out, a long reply can
  now end early with `finish_reason` `length`). It calls tools that Claude
  Code's tool search loads. `/v1/responses` keeps earlier reasoning. New settings, all off: CORS
  for web pages in a browser (`HALOGEN_CORS_ALLOW_ORIGINS`; `*` is dropped while the API key is
  off, since Halogen refuses it), `HALOGEN_NGRAM_PREWARM` (read the lookup table into memory after
  a start), `HALOGEN_SCHEMA_LENIENT` and `HALOGEN_SCHEMA_INT_BOUNDS` (35B only) and
  `HALOGEN_TOOL_DEFER`. The console's Settings knows all of them.
- Halogen 0.23.2 (#282): Qwen4-35B-A3B drafts for up to 64 requests at the same time (before,
  8), so it serves many sessions at once faster (about 15 to 18% with 16), and decodes about 2 to
  10% faster. To use it, set `HALOGEN_KV_SLOTS` to 16 or 32 (the console's Settings now offers 32).
  The other models are unchanged.
- Installs from before December 2026 are no longer migrated (owner's choice, #283): old NPU
  version folders (`npu/0.18.x`) are no longer moved, the old download stamp in `/srv/models` no
  longer counts, and an old `flash convert` download no longer blocks a GGUF pull of that name (the
  pull deletes it). Reinstall such a machine, or delete those folders by hand.
- Clean-up (#279): every "run as halogen" in `halos` goes through one helper, so all of them start
  from `/` (setup's own checks did not); one helper takes root's locks, and a reboot (`halos reboot` or
  `--reboot`) now also refuses, to try again later, while a flash check, an HTTPS or a network
  change runs. `accounts remove` removes an
  admin's home in `/home` too. Tab completion offers `console --settings`, `api history` spans,
  `api logs` sources and every `do` action. `HALOS_SEARCH_ALLOW` is the new name for the web
  search page's extra networks (`HALOS_DASHBOARD_ALLOW` still works). The unused CI helper paths
  (`build-helpers.sh --part/--merge`, `ci-unpack-helpers.sh`) are gone.
- Updates from the console (#278): Settings has an "Updates" group that downloads the newest
  release, restarts the machine and goes back to the previous image, so the display needs no
  shell for updates. `sudo halos reboot` is new: it says what starts next, records the restart
  and refuses while models download. Restart and undo work only on the machine itself, not
  from a laptop; `upgrade` and `switch` wait while a rollback is queued.
- Console and installer polish (#277): `?` on every console screen lists what it shows and all
  its keys, and the footer keeps to the main keys on an 80-column display; a Settings row says
  whether Enter changes it here or which command does; the UPS row no longer opens a text field;
  first-boot setup states the name and password rules first, takes the admin name and the time
  zone in any case (europe/berlin), and one-field steps no longer mention Tab; `stable` is the
  channel's name everywhere (`release` still works); `halos foo` says the command is unknown;
  `flash list` shows `-` for a size not downloaded; the installer says why a passphrase is
  refused, asks yes/no one way, lists small disks once, tells you to remove the USB drive before
  the restart, and its third boot entry is labelled "test only".
- Hardening (#276): a removed or expired device is refused right after the TLS handshake, each
  device certificate holds at most 4 connections, and each address at most 4 without one (handshakes time out after
  3 s); the selftest through halosd (laptops, `halos do`) reuses a result for 10 minutes; the
  display's wait after wrong passwords survives a restart of the console; the display's console
  gets halosd's no-cost sandbox lines; INSTALL.md says plainly what a boot menu password doesn't
  stop and recommends TPM and tang against theft; the VM test checks a typed disk
  passphrase isn't left in Anaconda's saved kickstart or logs.
- Polish (#275): finishing first-boot setup on the display starts the model download at once
  (it waited up to 30 minutes); the console's Overview, `halos version`, the login message and
  the selftest warn when the running image is over 30 days old; `sudo halos logs` leaves out the
  engine collector's polls; `tang-unlock on` and `ssh-unlock on` say to add the disk passphrase
  first when it doesn't exist yet; the login screen's download percentage is right on a machine
  that downloads Qwen3.8-27B; the `linux-next` channel is gone (it merged into main): `halos
  switch linux-next` is refused, and a machine still on it is told to switch to edge.
- The console, `halos api status` and the MCP server show the right model id for a Peonist
  checkpoint saved under another name, and `halos upgrade` no longer says the machine is pinned
  right after a switch to a channel; texts that named old installer questions and commands are
  fixed (#274).
- Halogen 0.23.1 (#272): Qwen4-35B-A3B reads long prompts and writes replies faster, and serves
  8 requests at the same time by default (before, 4), with the same memory; set
  `HALOGEN_KV_SLOTS` for another number. The console's Engine screen now shows prompt reading
  while it happens (Halogen counted a prompt only when its request ended), and counts its time
  once. A JSON schema with an
  enum of more than 128 values no longer gets a 400, and Qwen4-35B-A3B tool calls with a small
  `max_tokens` no longer leak the thinking budget's text. Flash-Next and Qwen3.8-27B answer as
  before, but a thinking budget now ends one token earlier. Halogen can now also run Loom programs; halOS doesn't serve them yet. No NPU program
  and no model file downloads again.
- Saving a change in the console's Settings (such as another Flash model) and restarting Halogen
  from the console work again: they failed with "Failed to start transient service unit:
  Connection reset by peer". halOS now talks to Halogen's service manager directly instead of
  opening a login session for each step, which also removes the `pam_selinux` lines from the log (#267).
- A restart of Halogen now frees up large blocks of memory between stopping and starting it, as
  Halogen's documentation advises, so the "only N contiguous 2 MiB blocks" warning and slow starts
  after a model switch are less likely (#267).
- fail2ban no longer reports "a log entry 5h after the current time" after the time zone is set
  (a fail2ban 1.1.0 bug); in some zones it could miss failed logins (#267).
- Bundled web search: Wikipedia, Wikidata and OpenStreetMap results work (SearXNG needed a
  contact link, now halOS's project page) (#267).
- Your own Flash checkpoint saved under the name `qwen3.8-flash-next` is no longer deleted when
  the official files move into that folder (#262): it is renamed `qwen3.8-flash-next-own` with all
  its files, and your choice of checkpoint and its draft head go with it. A folder of unknown
  origin at that name is hash-checked before Halogen uses it.
- First-boot setup (#264): if the machine stops during setup (a power failure), setup continues
  at the next start after you sign in, so the recovery passphrase is never left unset. The
  installer asks "Encrypt the disk?" also without a TPM (then the disk asks for its passphrase
  at each boot). The boot menu password is now a recommended step that you can skip, and setup
  does not ask for it on a disk that isn't encrypted.
- Accounts (#265, linux-next): admins sign in with a password; read-only accounts have none and
  never sign in, and their devices (a laptop, or a dashboard such as Grafana) only read. Each
  device belongs to an account and follows it: remove the account, or make the admin read-only,
  and its devices change at once. Console Settings "Accounts", `sudo halos accounts`. Read-only
  devices no longer see the list of devices or accounts.
- One settings screen, and downloads that never hold it (#266): `sudo halos settings` now opens
  the console's Settings screen instead of the old screen of its own (`--editor` stays). There,
  Enter on a checkpoint that isn't downloaded yet downloads it, and NPU models can download your
  own NPU checkpoint by its Hugging Face repository. Every download (also `halos flash pull` and
  `halos model pull`) runs in the background as a service of the `halogen` user: Halogen keeps
  serving, Ctrl-C only stops watching, `--detach` returns at once, and the console and the
  command can be closed. `sudo halos pulls` lists the downloads, `pulls follow` watches one again
  and `pulls stop` stops one (what it downloaded is kept for the next try); the Settings screen
  shows them under Downloads, with the size so far, and `x` stops one.
- Console fixes from the linux-next review (#261): a long word of wide characters (such as
  Chinese) in a setting no longer crashes the console; values of `halogen.env` lines that halOS
  ignores are hidden, since they may hold a key; `r` on Overview no longer adds a background
  read each time; and a Settings save that fails part way no longer restarts Halogen, and says
  what was saved.
- The console's Settings screen can change the model again, as the old settings screen did
  (#258): the Flash checkpoint in a list by family (Qwen3.8-Flash-Next, Qwen4-35B-A3B,
  Qwen3.8-27B) and by who made it, the draft heads of your own checkpoints, the NPU model
  checklist and saved settings, with `?` for help and examples on every line. Changes to the
  model and to Halogen's options now wait until `S` shows them all and saves them together, with
  one Halogen restart (`n` saves without one). A checkpoint that isn't downloaded yet can't be
  chosen there; its line says how to download it.
- The official Flash checkpoint moved into the flash folder beside your own (#259): its files
  (checkpoint, lookup table, draft head, vision tower, tokenizer) are now in
  `/srv/models/flash/qwen3.8-flash-next`, not loose at the top of `/srv/models`. The first start
  after the update moves them there (a rename: nothing is downloaded, copied or checked again).
  The download can now write only that folder, and anything in it that isn't official is removed
  after a download. A rollback to an older image would download them again; docs/GUIDE.md shows
  how to move them back first.
- Two more Qwen4-35B-A3B checkpoints in the list (#257): Quat3rnion's
  `qwen4-35b-a3b-ht4-abliterated-mtp1207` (the abliterated model with Qwen's newer built-in draft
  layer, about 11% faster replies by the author's measurement) and johnlockejrr's
  `ThinkingCap-Qwen4-35B-A3B-ht4-HGN`. `Qwen4-35B-A3B-abliterated-Halogen` moves to the
  repository's newest commit, so a new pull also takes its vision tower. Get one with
  `sudo halos flash use <name>`.
- First-boot setup on the display is readable on real hardware (#256): kernel notices and
  systemd's "Starting …" lines no longer print over it (only critical kernel messages and failed
  units reach the display; everything is still in the journal), and the display redraws itself
  when a step changes and every 30 seconds. AMD USB controllers stay powered, which stops a
  "Refused to change power state from D0 to D3hot" message about once a second on Strix Halo.
  The host name and time zone steps work again where hostnamed or timedated refuse the change
  ("Not allowed to update /etc/hostname", "Access denied"): halos then writes `/etc/hostname` or
  the `/etc/localtime` link itself and says so. The selected tab and the gauges are readable on
  the machine's own display (reverse video, plain lines instead of a dot pattern). irqbalance stays,
  but no longer fills the warnings log with "Cannot change IRQ N affinity: Permission denied" at
  every boot: those are interrupts the kernel places itself (their setting is read-only), and
  irqbalance now skips them. A new selftest line `irqbalance` says how many it balances.
- Live-test fixes for the console and the laptop client (#256): `halos remote <host> api-key`
  with no `on`/`off` no longer crashes, and a word an action doesn't take (`api-key status`) is
  refused before anything is asked. The Logs screen no longer shows Halogen's `INFO:` lines and
  notes in red (its whole log reaches the journal as errors), and they leave the Warnings view.
  "Halogen is ready" is no longer broadcast with wall over every terminal: the console shows a box
  for 20 seconds. The Update channel list offers alpha, stable, edge, kernel-next and linux-next
  (no rc any more). The engine collector's own polls of Halogen (`GET /cache`, `/metrics`,
  `/health` with a 2xx answer, every few seconds) no longer fill the console's Halogen log or
  `halos api logs`; the journal still keeps them, and a failed poll still shows.
- The laptop client's downloads have build provenance (#251): `gh attestation verify <file>
  -R n4berius/halos-flash --signer-workflow n4berius/halos-flash/.github/workflows/release.yml`
  shows they were built by the release workflow from the commit the release's tag names.
- The laptop download is a client-only build (#250): it has `halos remote` and `halos version`
  and none of the machine's commands, and is about a quarter smaller.
- The laptop client is built for you (#247): each release has `halos` for Linux (x86-64 and
  ARM64) as a download. Copy it to `~/.local/bin` or `/usr/local/bin`; it needs no root.
  docs/CLI.md says how.
- `halos remote enroll <address>` now asks for the invitation code (or reads it from standard
  input) instead of taking it as an argument, so `ps` and the shell history never show it
  (#249).
- The guided installer asks only which disk to erase and, on a machine with a TPM 2.0, if it
  encrypts the disk (#252; Enter = yes, encryption is optional). An encrypted disk gets a key that
  only the TPM holds, so the machine boots without a passphrase; first-boot setup on the display
  then asks for a recovery passphrase. The admin
  account, boot menu password, name, time zone and network are set on the display at first boot.
  `sudo halos disk-passphrase set` adds the recovery passphrase from a terminal.
- First-boot setup on the machine's display: if the installer made no admin account, the display asks for
  one, then for the boot menu password, the host name, the time zone and the network, before it
  shows the console (#245).

- Set the machine's name, time zone and wired network from the console's Settings screen, or with
  `sudo halos hostname`, `sudo halos timezone` and `sudo halos network dhcp|static` (#244). If the
  gateway does not answer within 30 seconds after a network change, the old settings come back.
  The name and the network can be changed only at the machine, not from a laptop.
- Safer host settings (#248): `halos hostname` refuses the names of the UPS's, tang's and
  your SearXNG's servers, and `wpad` and `isatap`. A fixed address is checked for a conflict
  with another device first, and the gateway must answer after the change. The address that
  halOS shows uses a full name only when the network's DNS gives this machine for it. LLMNR is
  off: give the UPS's, tang's and SearXNG's servers by a name your DNS knows, or by address. The audit log records changes to the name, the time zone and the network settings.
- The image is about 120 MB smaller (#243): no package manager (bootc does updates), no kernel
  drivers for Wi-Fi, Bluetooth, sound, TV cards or other GPUs and no firmware for them, and a
  smaller start-up image (initramfs).
- `halosctl` and `halogenctl` are gone: `halos` is the only command (#241). Every command keeps
  its name, so `sudo halosctl upgrade` is now `sudo halos upgrade` and `sudo halogenctl status` is
  now `sudo halos status`. Tab completion covers all of `halos`. The audit log records each
  `sudo halos` command under the key `halos`, also the changes the console makes for you.
- Your own NPU checkpoints are managed by `halos` too: `sudo halos model pull|list|remove`
  (#240). They work as before.
- Your own Flash checkpoints are managed by `halos` too: `sudo halos flash list|pull|use|...`
  (#239). They work as before.
- The settings screen is part of `halos` too: `sudo halos settings` (#238). It works as before.
- Request records, the prompt cache, web search and the benchmarks are part of `halos` too:
  `sudo halos records`, `cache`, `web-search` and `bench` (#231). They work as before, but each one
  now needs `sudo`.
- Halogen's everyday commands are part of `halos` now, with the same names: `sudo halos status`,
  `start`, `stop`, `restart`, `logs`, `fetch-logs`, `doctor`, `config`, `options`, `selftest`,
  `api-key` and `hf-token` (#229). They work as before, but each one now needs `sudo` (as the guide
  always wrote them).
- `sudo halos https` is safer: one HTTPS change at a time, no crash dump while it holds a DNS
  token, and nothing stays staged after Ctrl-C at its question (#226).
- The audit log now records each `sudo halos` command run by someone logged in, under the key
  `halos` (#223).
- The release commands are part of `halos` now: `sudo halos version`, `upgrade`, `switch`,
  `rollback`, `npu`, `power` and `history` (#218). They work as before.
- `fail2ban` and the UPS watch are part of `halos` now too: `sudo halos fail2ban` and
  `sudo halos ups` (#220). They work as before.
- First-boot setup and the disk unlock and SSH commands are part of `halos` now: `sudo halos setup`,
  `ssh-unlock`, `tang-unlock` and `ssh-passwords` (#221). They work as before. Messages on the machine now name
  `sudo halos …` for them.
- HTTPS is part of `halos` now too: `sudo halos https` (#222). It works as before.
- The web dashboard on port 8732 (halogen-dashboard) is gone, and its on/off command with it.
  halOS's own engine collector (`halos-engine.service`) now reads Halogen's numbers and keeps 30 days
  of history; `sudo halos console` (Engine and Health screens) and `sudo halos api engine` show them.
  Only one program may read Halogen's metrics, so the two can't run side by side. Port 8732 closes.
  The dashboard's old history stays on upgraded machines until you delete it:
  `sudo rm -rf /var/lib/private/halos-dashboard /var/lib/halos-dashboard` (#215).
- `flash convert` is gone, and with it the bf16-to-hgn converter in the image (owner's
  choice; it was never used on a real machine). `flash pull` still converts a GGUF with Halogen's own
  tool, and `flash convert-stop <name>` still deletes what a failed GGUF pull left (#214).
- One installer ISO: each release now ships a single ISO, `halos-flash-<release>.iso`, which
  installs the NPU edition. For the edition without NPU, install with the same ISO and run
  `sudo halosctl npu off`. The boot menu no longer names an edition (#234).
- Halogen 0.22.4 (#227): Qwen4-35B-A3B drafts with a new draft head, `qwen4-35b-a3b-drafter-v2.hgn`
  (510 MB), about 4% faster at decoding, with the same replies. `flash pull 35b-a3b` now downloads
  it. A 35B-A3B pulled before keeps drafting with its older `-v1` head; pull it again (after
  switching to another checkpoint) to get the new one; the old head stays for a rollback. Flash-Next and the 27B are unchanged, and no
  NPU model downloads again.
- Halogen 0.22.3 (#210): Qwen4-35B-A3B now samples with Qwen's own settings (temperature 1.0,
  top_p 0.95, top_k 20) when an app sends none, which stops loops in long reasoning. An app that sends
  its own values keeps them; `HALOGEN_TEMPERATURE=0` in `halogen.env` brings back greedy decoding.
  New setting `HALOGEN_THINK_PRESENCE_PENALTY` (35B only, off by default; `1.5` is Qwen's value) for
  agent sessions that loop while thinking. Flash-Next and the 27B are unchanged, and no model
  downloads again.
- A smaller image: about 355 MB less on disk and 160 MB less to download. Gone: Qualcomm and
  Realtek Wi-Fi and Bluetooth firmware (the image has no Wi-Fi software; MediaTek's stays for
  freyja's card, whose driver asks for it at boot), programs nothing in halOS uses (among
  them `rpm-ostree`, NFS, crash-dump and cloud tools), the admin tools `btop`, `nvtop`, `htop`,
  `amd-smi`, `rocm-smi`, `tmux` and `vim` (the console shows the same data; `nano` stays), man
  pages, package documentation and translations. The AMD GPU and NPU drivers and firmware stay.
  The selftest now checks the GPU through its driver (`gpu-sysfs`) instead of `amd-smi`, and the
  idle `systemd-oomd` and RAID watchers are off (#213).
- Releases are now cut from `main`, alpha or stable, and never promoted: each release builds
  `main` under the next number. There are no more RC releases. A machine on `rc` (or `beta`) gets the
  stable releases. `halosctl switch` no longer offers `rc`, but still accepts it (#207).
- The `edge` and `kernel-next` images now move only after the new image has installed and booted
  in the VM test (when the change can affect it) and after its signatures are checked, as releases
  already do. The build pipeline is now one staged workflow: each helper program builds in its own
  job, and the install test uses the image the build made instead of building it again (#206).
- New channel `linux-next` (`sudo halosctl switch linux-next`): every change to the `linux-next`
  branch, where larger work such as the console lands before `main`. `kernel-next` now comes from
  its own `kernel-next` branch instead of every change to `main` (#206).
- New: `sudo halos console`, a full-screen view of the machine in the style of Talos's
  dashboard. It shows Halogen (service, checkpoint, model id and live speed), the system (CPU,
  memory, GPU, temperatures, power), the release and the next boot, every mounted disk, the
  journal and the selftest. Its Engine screen shows what halogen-dashboard's page shows: live
  numbers with their last minutes, a grid of the slots and the KV pool, the prompt cache, the
  NPU models loaded now and the event log. Its Settings screen lists halOS's switches and every
  Halogen option with its value, default and the command that changes it; Enter tries a new
  value and checks it, as a preview only. Its Health screen draws 1 hour to 30 days of history:
  CPU, memory, disk and network traffic, GPU, temperatures and power (from the new
  `halos-history.service`, which saves them every 10 seconds), and Halogen's speeds, requests,
  KV pool and cache hits (from the dashboard). It reads the machine itself, not through
  `halosctl` or `halogenctl` (only the selftest still runs through `halogenctl`). On the
  Settings screen it can also apply a change, after it asks: the new root service `halosd`
  (started on demand, root only) makes it with a fixed list of changes (#205).
- `sudo halosctl switch linux-next` follows the console's development line (#205).
- `sudo halos api` prints the console's facts as JSON, and `sudo halos mcp` is a read-only MCP
  server for coding agents: status, engine, settings, history, logs and the selftest (#205).
- Remote access from a laptop, with no SSH: invite the laptop on the console (Settings,
  "Remote access") to get a one-time code, then `halos remote enroll <address>` on the
  laptop (it asks for the code). The laptop then reads the machine and makes the console's changes over mTLS on port
  8733, from private networks only, as an admin or read-only. Remote access is off until the
  first invitation. `sudo halos do` sends the same changes from a shell on the machine (#205).
- A recovery boot, the way back in when nothing else works: the guided installer asks for a
  boot menu password (or `sudo halos recovery password` sets one), and the boot menu's "halOS
  recovery" entry then asks for user `root` and that password and restarts into a root shell
  on the screen. A normal boot never asks. Lockdown (`sudo halos do lockdown on` or the console's
  Settings) turns SSH and the other screens' login prompts off and needs the
  recovery boot; it is off by default for now (#209).
- Security hardening of the console (#211): `halosd` makes changes only for a person who
  logged in (for the record, not a wall against root), and the audit log names that admin or
  laptop. `halosd` runs in a tighter sandbox.
  A setting whose value opens a quote is refused. Only the machine itself can turn lockdown on
  or off, never a laptop. Lockdown also closes systemd's own SSH sockets. The recovery shell
  gets an audit login id and a new screen after 15 idle minutes. The boot menu password can not be the
  same as the disk passphrase or the admin password. The selftest checks GRUB's saved recovery
  switch and warns when systemd's debug shell is on.
- A display connected to the machine shows the console instead of a login prompt. Changes
  there need an admin's name and password (press `L`). Ctrl-Alt-F2 still gives a login prompt
  while lockdown is off (#205, #209).
- `halosctl version`, `halogenctl status` and `halogenctl selftest` take `--json`, which gives
  the same facts as JSON, for scripts (#205).
- `btop` is now on the machine: one screen with live CPU, memory, disk, network, process and
  GPU use. It reads the GPU through ROCm SMI (`rocm-smi`, also new). It doesn't show the NPU (#203).
- Halogen 0.22.2 (#201, #204): Qwen4-35B-A3B now reads images. `sudo halogenctl flash pull
  35b-a3b` also downloads its vision tower (893 MB), and `HALOGEN_VISION_TOWER=1` turns images on
  for it, as for the other models. If you pulled it before, pull it again to get the tower.
- The settings screen (`sudo halogenctl settings`) looks cleaner. The Flash checkpoint list puts
  the checkpoints of each family under who made them, in columns: status, size, access (open or
  gated), licence and what it is; the selected one is told in full below the list. The NPU and
  settings lists have columns too, and long values are cut with `~` and shown in full below.
  Press `?` on any line for a help box with all the information and examples. **Saved settings**
  keeps the screen's settings (checkpoint, NPU models, `halogen.env`) under a name, to load
  again later. A message such as "Halogen is ready" no longer leaves the screen garbled: it
  draws itself again (`Ctrl-L` at once) (#199).
- A Qwen4-35B-A3B checkpoint from another author that uses Peonist's tokenizer but has no
  `generation_config.json` now gets Peonist's file when you pull it, so replies also stop at the
  model's second end-of-turn token (#202).

- halOS knows a list of Flash checkpoints: Peonist's (now also its smaller Flash-Next checkpoint,
  `qwen3.8-flash-next-ht43`) and 23 Qwen3.8-Flash-Next checkpoints from the Hugging Face authors
  Quat3rnion and johnlockejrr. `sudo halogenctl flash pull <name>` downloads one at the exact
  commit in the list, `sudo halogenctl flash list --all` shows them all, and `flash use <name>`
  downloads one that isn't on disk before it switches. johnlockejrr's checkpoints are gated:
  ask for access on Hugging Face and set your token (`sudo halogenctl hf-token`). A weekly
  workflow proposes newer commits, and adds the same authors' new checkpoints once their
  repositories have the files (#196).
- The settings screen's Flash checkpoint list now works like its NPU list: it shows every
  checkpoint halOS knows by family, and whether each one is on disk. Choose one that isn't, and
  halOS downloads it when you save, while Halogen keeps serving, then switches to it (#196).
- halOS now keeps the hash of every file of each checkpoint in its list, and a pull by the
  checkpoint's name checks Hugging Face's answer and each downloaded file against them, instead
  of trusting the hashes Hugging Face gives on the day (#197).
- The list has its first third-party Qwen4-35B-A3B checkpoint: Quat3rnion's
  `Qwen4-35B-A3B-abliterated-Halogen` (text only, about 17 GiB plus its own 19 GiB lookup
  table). `sudo halogenctl flash use Qwen4-35B-A3B-abliterated-Halogen` downloads it and switches
  (#200).

- Flash checkpoints are grouped in three model families, as Halogen 0.22.0 serves three models
  from one image (#194): Qwen3.8-Flash-Next, Qwen4-35B-A3B and Qwen3.8-27B. Each family has
  Peonist's own checkpoint and the third-party ones you pulled. `sudo halogenctl flash list`
  shows them by family, and `sudo halogenctl flash use flash-next|35b-a3b|27b` chooses Peonist's
  checkpoint of a family. No files move.
- Qwen4-35B-A3B, Halogen 0.22.0's new model (#194). `sudo halogenctl flash pull 35b-a3b`
  downloads Peonist's checkpoint with its lookup table, draft head and tokenizer, at one commit
  that each halOS release pins, and checks each file against the pinned sha256. It fits on a machine with less than 100 GiB of memory.
- The model name that apps use now follows the checkpoint that Halogen serves (#194):
  Halogen's own name for Peonist's checkpoints (`halogen-qwen3.8-flash-next`,
  `halogen-qwen4-35b-a3b`, `halogen-qwen3.8-27b`), and the checkpoint's own name for a
  third-party one. **An app that asks for `halogen-qwen3.8-flash-next` while a third-party
  checkpoint is served must change its model name**, or you set `HALOGEN_MODEL_ID` in
  `halogen.env` to keep one name. `flash use` and `sudo halogenctl status` show the name.
- The dashboard's "Halogen URL" now shows the address apps use, such as
  `http://freyja.lan:8731`, not the internal `127.0.0.1:18731` (#193). halOS takes this machine's
  full name (its host name plus the domain your DHCP server gives, when your DNS knows this machine
  by it), else its first IPv4 address.
  The login screen's SSH message and `halosctl https`/`dashboard` use the same name, and with
  self-signed HTTPS its certificate covers that name too.
- halOS can watch a UPS through a NUT server on your network, such as TrueNAS's UPS service
  (#188). `sudo halosctl ups on ups@truenas.lan` asks for the server's monitor password, checks
  it, and then powers this machine off cleanly when the server says the UPS battery is about to
  run out. It is off until you turn it on, opens no port, and only the NUT client (`upsmon`) is
  in the image, not NUT's server or UPS drivers. `sudo halogenctl selftest` shows the UPS's state.
- The UPS watch is locked down further (#190): the NUT client may reach only addresses on your
  local network (GUIDE.md shows how to add a public one), and runs under a tighter sandbox. The
  selftest's new `ups-login` line says whether the NUT client is really logged in on the server,
  which it must be to get the order to power off.
- `sudo halogenctl flash pull 27b` now downloads Qwen3.8-27B at one commit that each halOS release
  pins, and checks each file against the sha256 that the release pins (#187). Before, it took
  the newest files in Peonist's repository. Each Halogen update moves the pin to the newest
  commit.
- Web search for Halogen, off until you turn it on (#184). `sudo halogenctl web-search bundled`
  runs SearXNG, a metasearch engine, in a container of its own on this machine, and
  `sudo halogenctl web-search external <url>` uses your own SearXNG server. Claude Code's
  WebSearch tool then works with Halogen. Halogen still has no connection out of the machine: it
  reaches only the search container, over a private network of its own, and with your own server
  a relay sends its searches to that server only. SearXNG's page is on port 8730, for this machine
  and private networks only, over HTTPS when that is on. `sudo halogenctl selftest` checks the
  search, also from Halogen's container.
- Web search is locked down further (#186). It works only while the API key is on, and the key
  can't go off while web search is on. The search container gets user IDs that aren't halogen's, no IPv6,
  and no path to halOS's other container networks. With your own SearXNG, only searches pass to your
  server. A weekly check proposes each new SearXNG release as a halOS update.
- Halogen no longer starts when there is an `adapters` folder beside its checkpoint (#183).
  Halogen 0.21.0 loads LoRA adapters from such a folder, and halOS doesn't make one, so only a
  download could have put it there. The start message tells you how to remove it. The two update
  workflows also keep their GitHub token out of every step except the one that opens the pull
  request.
- Halogen 0.21.0 (#182). Halogen keeps the same Flash model, with the same speed and answers. It
  fixes replies that could end with an invented `<|im_start|>user` turn, and a `seed` sent as text
  to `/v1/audio/speech`. Halogen 0.21.0 can also serve Qwen3.8-27B (see below) and send web
  searches to a SearXNG server. Web search has its own command (below); `HALOGEN_WEB_SEARCH_URL`
  isn't accepted in `halogen.env`, because Halogen's container has no outside network. While web
  search is off, Claude Code's WebSearch tool gets an error from Halogen in place of an answer from memory.
  Halogen 0.21.0 also refuses a checkpoint file that names a model it doesn't know. If your own
  Flash checkpoint is refused, it fails its check at the first start after the update, halOS
  serves the official checkpoint, and `sudo halogenctl status` tells you why.
- Halogen can now serve Qwen3.8-27B in place of the Flash model, for a machine short of memory
  (#185): `sudo halogenctl flash pull 27b`, then `sudo halogenctl flash use qwen3.8-27b`. Its
  weights take about 13 GiB of memory, against about 68 GiB and a 48 GiB lookup table for the
  Flash model. Apps ask for it as `halogen-qwen3.8-27b`. The guide shows the memory each needs.
  `flash check` and `flash drafter` don't apply to it. Until you choose a checkpoint, halOS
  chooses by memory: a machine that shows under 100 GiB downloads the 27B at its next start and
  serves it, and doesn't download the Flash model (about 118 GB). `flash use official` keeps the Flash model whatever the memory, and `flash use auto`
  goes back to choosing by memory.
- When a Halogen update needs work by hand, the Halogen update workflow now opens its pull
  request as a draft that names the failed checks, in place of stopping without one (#182).
- `sudo halogenctl bench` measures reading speed correctly again (#181). From the second run on,
  the prompt cache answered the benchmark's prompts from its earlier runs, so prompts seemed to read
  in 0.2 s at any length (165,000 tok/s at 32K). Each run now reads prompts that are new to the
  cache, and the report warns if the cache still answered one. Earlier reports are not compared.
- The settings screen is easier to use (#179). Settings that are on or off, or that have a fixed
  set of values, show a list to choose from, with what each value does. Numbers show a list of
  usual values, or you type your own. The screen shows which values each setting takes and an
  example, and refuses a value that Halogen would not accept (a word where a number goes, a number
  out of range). The values come from Halogen's own list of settings (FLAGS.md).
- The settings screen's NPU model checklist no longer lists `halogen-spotter-0.6b`. Only the
  agent guard uses it, and the `HALOGEN_AGENT_GUARD` setting (`watch` or `hold`) already adds it
  (#176).
- Tab completion of `halogenctl` now completes the names of your checkpoints and models after
  `sudo` too (before, it found them only in a root shell). It also completes the draft head files
  for `flash drafter <name>` and your existing names after `--as` of `flash pull` and
  `model pull`, to update one. The names come from a list that halOS keeps in
  `/run/halos/model-names` for administrators (#174).
- The documentation is shorter and easier to find your way in (#172). INSTALL.md now holds only
  the installation, the first boot and the disk unlock. Everything about using the machine
  (settings, updates, HTTPS, the dashboard, benchmarks, your own checkpoints, logs) moved to the
  new [docs/GUIDE.md](docs/GUIDE.md), without the text that was there twice. README.md is now a
  short overview. Version numbers and release names in the examples are up to date.
- `sudo halogenctl bench` is easier to read: a one-line summary, then a table for reading the
  prompt and one for writing the answer, with the speed, the spread, the time each length takes
  and the change since your last run (faster, slower or about the same). It also tells what
  changed in the setup since that run. The list of settings is now only in the saved report
  (#171).
- New: `sudo halogenctl bench tools` measures how well the model calls tools, with
  tool-eval-bench (MIT): 69 conversations with fake tools, three times each, at the settings of
  the public Qwen3.8 Flash Next tool-calling leaderboard, so the score compares with that table.
  `--quick` runs 15 of them once. The report gives the score, how many scenarios were right every
  time, a score for each kind of task and the change since your last run (#173).
- A settings screen, `sudo halogenctl settings` (#175): choose the Flash checkpoint, its draft
  head, the NPU models (a checklist) and Halogen's settings in one place, each shown with its
  default, instead of editing `halogen.env`. All changes are saved together, with one restart of
  Halogen at the end. `halosctl setup` opens it in step 3 (Enter on a new install).
  `halogenctl settings --editor` still opens the file in an editor.
- `halogenctl flash drafter` takes a draft head by the file name you see in `/srv/models`, or by
  its full path, as well as `official`, `off` and the checkpoint's own files. `official-r2` picks
  Halogen 0.20.6's draft head when it is still on disk. Without a checkpoint name it sets the one
  Halogen serves. When a name doesn't match, it lists what you can choose, and it says when a
  checkpoint needs `flash verify` before any draft head is used (#170).
- The login screen no longer lists `halos-tang-unlock.service` under "Failed Units". The early-boot
  check was stopped when the TPM unlocked the disk before it finished looking, and systemd
  counted that stop as a failure (#169).
- Hardening from the same review (#166):
  - Unlocking from a tang server: `halosctl tang-unlock on` with `--tpm and` or `--tpm or`, and
    `halogen-enroll-tpm`, refuse while Secure Boot is off, since the TPM's check then doesn't stop
    a changed boot loader. Only SHA-256 server keys are taken (the 43-character ones
    `tang-show-keys` prints). The keys bound are recorded, so `tang-unlock renew` reuses them
    without asking and stops if a server now signs with another key; the selftest warns about
    such a server. The server's answer is read as the unprivileged `nobody` user. A bind stopped
    with Ctrl-C undoes what it had made.
  - `halosctl` and `halogenctl` ignore their test settings (`HALOS_*`, `HALOGEN_*`) when run with
    `sudo`, and start without reading any startup file from the environment.
  - A GGUF conversion (`halogenctl flash pull`) and `halogenctl flash check` no longer use the GPU
    at the same time: the check refuses while a conversion runs, and a conversion waits for a check.
  - CI: builds of pull requests and other branches run without the right to push packages or to
    sign. Only main's build has it.
- More hardening from the whole-image review, tried on a real machine before release (#167):
  - The conversion of a GGUF download (`halogenctl flash pull`) sees only its own download, with
    the rest of the system read-only, not every model.
  - Halogen's container has no IPv6 on its network link (it keeps IPv6 inside, where it listens).
  - The boot jobs that prepare Halogen's folders, hold the GPU clock, and renew HTTPS certificates
    run with fewer rights.
  - Four kernel settings: no terminal modules loaded on demand, stricter rules for files in shared
    temporary folders, and no switching to another kernel without a reboot (kexec).

- New release names (#168): `v<Halogen version>-<halOS number>-<stage>`, such as `v0.20.7-1-stable`
  and `v0.20.7-2-alpha`. The halOS number counts halOS's own changes on one Halogen version, so a
  new halOS feature can go out as an alpha, RC and stable release without a new Halogen version.
  Before, an alpha after a stable release reached no machine. Machines need to do nothing: the
  channels (`alpha`, `rc`, `stable`) stay, and every new release counts as newer than the old
  names. `halosctl rollback --to` takes the new names. `rollback --to 0.20.7` (a plain version) now follows that version's stable releases and weekly rebuilds instead of pinning one build. Each stable release now also has its own
  exact image tag (`0.20.7-1-stable`) beside the plain version tag (`0.20.7`).
- The release checks no longer fail in the no-NPU build job: one check read the job's edition
  setting and looked for the wrong file, which stopped the `v0.20.7-r2` release (#168).
- Fixes from a review of the whole image (#165):
  - A USB disk is now really left out when the machine looks at boot for SSH unlock keys or a
    tang binding. The check read the disk type from the partition, which never has one, so a USB
    stick with keys on it could start the network and SSH before the disk unlocked. A disk that
    can't be asked now counts as USB. A machine installed on a USB disk therefore gets no SSH or
    tang unlock, and `halosctl tang-unlock on` says so.
  - `halosctl switch`, `rollback --to` and `npu on|off` refuse an image whose label says it has
    the other kernel (the test kernel on a normal channel, or the reverse), as they already do
    for the other edition.
  - `halosctl tang-unlock` (status, `on`, `off` and `renew`) now says so when the disk has a clevis
    binding halOS can't read, instead of stopping without a word, and changes nothing. `renew` refuses more `--thp` than servers.
  - `halosctl ssh-passwords off` could fail at random while checking sshd's settings; fixed.
  - Release and refresh builds no longer keep the GitHub token on disk while they build.
  - CI: changes only to tests skip the image builds (the checks still run), and a change to the
    VM test's boot-menu picker runs the install test.

- The encrypted disk can now unlock from a tang server on your own network (clevis):
  `sudo halosctl tang-unlock on http://<server>`, also offered by `halosctl setup`. By default the
  machine's TPM must agree too, so a copied disk or a machine taken away stays locked; `--tpm off`
  (the server alone) and `--tpm or` (the TPM alone still unlocks) are the other choices. It shows
  the server's key to compare first, and the passphrase always works. The network starts before
  the disk unlocks only on machines set up for it (or for SSH unlock). The VM install test unlocks
  through a real tang server and asks for the passphrase without it; not yet tried on the test
  machine. (#44)
- `flash pull` now takes GGUF repositories of Qwen3.8 Flash Next (llama.cpp's format). It
  downloads one build (pick it with `--file` when there are several), adds Halogen's draft head
  from the official weights, converts it one time into a `.hgn` with Halogen's own `convert`
  (offline), checks it with Halogen's `verify`, and deletes the GGUF (`--keep-gguf` keeps it).
  Builds that Halogen can't read are refused before the download. Not yet tried on the test
  machine. `flash convert-stop <name>` now waits its turn: it refuses while a pull or conversion
  of that name runs. (#61)
- Your own Flash checkpoints now draft with Halogen's official draft head
  (`qwen38-flash-next-drafter-r2-ht4.hgn`), as the official checkpoint does. Before, Halogen used
  it only beside the official checkpoint, so yours drafted with their built-in head. If a
  checkpoint's repository supplies its own draft head file, `flash pull` now downloads and checks
  it, and `sudo halogenctl flash drafter <name> <file>` uses it; `off` goes back to the built-in
  head. Answers stay the same, only the speed changes. The selftest's new `draft-head` line says
  which one Halogen loaded. (#158)
- Halogen's container can no longer open connections to the internet, your LAN or this machine.
  It is on its own Podman network with no route out and no DNS. Requests through Caddy, the
  dashboard and bench work as before, and the downloads still use the network. Three new
  selftest lines check it: `network-out`, `network-config` and `network-port`. (#120, #157)
- Each build now records which Fedora base image it used (by digest), every installed package
  and the compilers. The image keeps this in `/usr/share/halogen/` (`release.env`,
  `packages.txt`, `toolchains.txt`), the selftest shows the base, and each release attaches a
  `build-info.txt` file for each edition. The base still follows Fedora's `45` tag, so weekly
  rebuilds still get Fedora's fixes, but all build stages and the installer now use the same
  base. (#121)
- You can now turn the API key off, for a network that you trust: `sudo halogenctl api-key off`
  (asks first) and `sudo halogenctl api-key on`. The key stays on by default, and the selftest
  checks that Halogen refuses a request without the key while it is on. (#155)
- The documentation now matches the current state: the edition without NPU also runs on real
  hardware since `v0.20.0`, the roadmap starts from `v0.20.6`, the download is about 130 GB
  (about 120 GB without the NPU), and examples use published versions. Statements like "this
  release" now name the release. (#153, #154)
- The documentation now follows ASD-STE100 Simplified Technical English: shorter sentences, one
  instruction per step and plain words. Only the wording changed: every command, setting, link
  and number is the same. (#152)
- The guided installer now gives the boot partitions fixed sizes: a 1 GiB EFI partition and a
  2 GiB `/boot`. Before, Anaconda chose the sizes, and its defaults change between Fedora releases.
  `/boot` holds a kernel for the running system, its rollback and a staged upgrade, and the boot
  files of halOS are larger than Fedora's. This applies to new installs only. (#151)
- Releases: the `alpha`, `rc`, `stable` and `latest` tags now move only after the install tests of
  both editions pass. So a machine never upgrades to a release that failed them (before, the tags
  moved first). The weekly stable rebuild now uses the newest *published* stable release, not only
  the newest tag. Some alphas or RCs reach no machine, because a newer stable of the same version
  exists. Such a release now stops at once with an explanation. Before, it built for 40 minutes and
  reached nobody. (#150)
- On a machine without disk encryption, `halogen-enroll-tpm` now says that the disk isn't
  encrypted, not a confusing error. The selftest warns when SSH unlock keys stay on the EFI
  partition: every boot would start an SSH server for nothing (`sudo halosctl ssh-unlock off`
  removes them). `sudo halosctl npu on|off` now works on a machine pinned to a stable rebuild
  such as `0.20.6-r2`. (#150)
- Halogen 0.20.7: the concurrency mode is now Halogen's default. One request alone is at least as
  fast in it (upstream: 3 to 29% more total throughput with several requests, about 4 to 6% faster
  single replies). To go back to the previous mode, set `HALOGEN_CONC_MODE=0` in `halogen.env`.
  Halogen also has a faster draft head (`qwen38-flash-next-drafter-r2-ht4.hgn`, 1.39 GiB). The
  first start after the upgrade downloads only that file and checks every official file once.
  0.20.6's draft head stays on disk for a rollback, and halOS checks it too while it stays. A new
  install doesn't download it. The Flash checkpoints and the NPU models are unchanged. (#148, #149)
- `:qad`, LFM3-1.7B's fastest form on the NPU (Halogen 0.20.6): `sudo halogenctl model pull
  LiquidAI/LFM3-1.7B --qad` also fetches Liquid's own 4-bit file, from the exact source that
  Halogen's image names. Then `/models/LFM/LFM3-1.7B:qad` can go in `HALOGEN_NPU_MODELS`. Halogen
  serves it as `LFM3-1.7B-qad`, at about 48 tokens a second against 30 and 42. halOS now accepts
  `HALOGEN_CK_OVERLAY=none` (that value only), Halogen's way back to the checkpoint's own draft
  head. With an own Flash checkpoint that has a quality sidecar, `none` also leaves out the
  sidecar. (#144)
- `sudo halosctl setup` now offers HTTPS as its fourth question. On a new install, when you press
  Enter, setup turns HTTPS on with halOS's own authority (self-signed). Then apps that use
  `https://` no longer send prompts, replies and the API key in plain text. Each app trusts the
  authority once (`sudo halosctl
  https ca`). A machine upgraded from an earlier release keeps plain HTTP unless you say yes. An
  HTTPS setting that you already have stays as it is. (#145)
- kernel-next follow-ups: when Fedora has a newer plain build of the test kernel, a weekly check
  opens a pull request. The test kernel gets no security fixes until its pin moves. The selftest
  warns when the test kernel is more than three weeks old. The image build now checks the test
  kernel's Secure Boot signature as the boot loader does, not only the signer's name. It checks
  the signature itself, a code-signing certificate under Fedora's CA from the image's own shim, and
  its revocation level. The Fedora signing keys that the build uses no longer stay in the image.
  The release workflow refuses a beta tag pushed by hand, because there are no beta releases now.
  The test kernel moves to 7.4-rc3, because Fedora stopped serving the signed rc2 build. (#146)

- A new channel, `kernel-next`, to try a newer kernel. It is the same build as `edge`, but with
  Linux 7.4 (a release candidate: Fedora 46's build, signed for Secure Boot) instead of Fedora 45's
  7.3. It brings about 25 fixes to the NPU driver and an IOMMU speed-up for the built-in GPU, which
  applies to the NPU edition. To follow it, run `sudo halosctl switch kernel-next`. To go back, run
  `sudo halosctl switch edge`. Releases keep Fedora 45's kernel. (#142)
- Halogen 0.20.6: replies are about 4% faster with a new draft head. This is a 1.4 GiB file that
  halOS now downloads once and checks beside the official checkpoint. Images read about four times
  faster. It also fixes problems with long shared prompts and with busy multi-agent sessions
  (rarely, a reply could come from the context of another conversation). `halogen.env.example`
  has two new settings, commented: `HALOGEN_CONC_MODE` (for many requests at once; a single
  request is slower) and, on the NPU edition, `HALOGEN_NPU_STALL_S`. Your own Flash checkpoints
  keep their own draft head for now. halOS doesn't support LFM3's new `:qad` form yet. (#143)
- Releases now go alpha, then RC, then stable. There are no beta releases now, and an RC promotes
  the newest alpha. A machine that follows `beta` keeps working and gets every RC and stable
  release, the same as `rc`. `halosctl switch beta` still works, but halOS no longer offers it.
  (#141)

- Halogen 0.20.5: answers are faster when several requests run at once, and saved conversations
  use less memory. Halogen reads Hindi, Thai and other Indic-script prompts the way the model was
  trained. Your own LFM3 checkpoints read long prompts about twice as fast on the NPU (their NPU
  files, about 440 MB each, download again once). It fixes structured output, the answer guard,
  unknown model names, and problems when Claude Code adds tools during a session. A stuck NPU job
  no longer needs a restart. `halogen.env.example` has two new settings, commented:
  `HALOGEN_DN_STATE` and `HALOGEN_TOKENIZER_NATIVE` (and `HALOGEN_NPU_KILL_S` on the NPU edition).
  Halogen rebuilds a prompt cache saved by 0.20.4 when it first uses it. With
  `HALOGEN_AGENT_GUARD=watch`, halOS no longer downloads `decider-4b`, because Halogen now loads it
  only for `hold`. (#140)

- Two commands no longer get in each other's way on the same checkpoint (#139):
  - If another command is busy with a checkpoint (or model), a pull, check, switch or removal of
    it says so and stops.
  - After you answer, `flash use` and `flash remove` (and `model remove`) check again that nothing
    changed. So a removal can't remove the checkpoint that you just chose.
  - While a `flash check` runs, a second check, a `flash use`, a `restart` or `model pull`'s
    restart refuses and says so. It doesn't put a second job on the GPU.

- The selftest's checks that run as the halogen user (Halogen's scratch folders, its generated
  service) now run in a session of their own. So nothing that they start can reach the terminal
  where you run `sudo halogenctl selftest`. (#138)
- Downloads, a last round (#136):
  - Halogen refuses to start when a link (or a folder that it can't read) stands where it loads
    its model files from: the official files, the tokenizer, the NPU folder. The next fetch
    removes it.
  - After a download, the NPU folder keeps only the files that Halogen's own record lists for the
    models it knows. A rollback may download a few files again.
  - The clean-up never follows a link out of the models folder.
  - When you stop a `model pull`, `flash pull` or `flash convert`, it removes its download at once.
  - Two pulls of the same name can no longer run at once and break each other. The second pull
    says so, and tells you how to stop the first.
- The selftest (and the install test of every change) now starts a tiny container that has the
  same setup as Halogen's. A Fedora update to crun 1.31, the program that podman starts containers
  with, broke every start of Halogen. Nothing found the problem before it reached a machine. The
  image now holds crun at 1.30.1 until a fixed version is available. (#137)

- More hardening for fail2ban and the firewall (#134):
  - fail2ban can no longer reach the system's message bus (so it can't reach firewalld either),
    and it may use fewer system calls.
  - The access log no longer records Halogen's reply headers.
  - The firewall no longer lets through ports that a container started with `sudo` publishes.
    Such a container may now refuse to start. Rootless containers, such as Halogen, aren't
    affected. INSTALL tells how to allow it.
- More hardening of the downloads (#135):
  - When the official files are on the disk, a model download can no longer change them. It can
    write only to the NPU folder.
  - After a download that could change them, halOS checks every official file against the hashes
    in this release. If a file differs, halOS removes it and fetches it again.
  - The note that says "models already downloaded" is now out of reach of the downloads. An
    upgraded machine checks all its official files once. This takes a minute or two and downloads
    nothing.
  - If a `model pull`, `flash pull` or `flash convert` download stops before the end, halOS
    removes it when the command ends, or at the next pull of the same name.

- fail2ban now shuts out addresses through its own firewall table (nftables), not through firewalld
  rules. So it also cuts the connections that a shut-out address already had open, a ban costs
  much less under a flood, and `firewall-cmd --reload` no longer drops the bans. The front door
  refuses requests with more than 32 KB of headers. So a wrong key can't hide from the count in a
  log line that is too long. fail2ban's own sandbox is tighter. In the HTTPS modes, a request for a
  name or address that the certificate doesn't cover no longer leaves its headers in the journal,
  API key included. (#132)
- Hardening of the downloads (#131):
  - While the model download runs, it can no longer replace one of Halogen's folders with a link.
    If an interrupted fetch left such a link, the next fetch removes it.
  - The fetch and the `flash` commands no longer write, move or copy through a link that a
    download left. One such link could have replaced the API key.
  - `model pull`, `flash pull`, `flash check` and `flash convert` refuse a folder that they reach
    through a link.
  - A custom Flash checkpoint that shares the official lookup table gets its own copy, not a hard
    link to the official file. The copy is free on the disks that the installers make.

- Hardening: SSH refuses logins as the `halogen` service user. On the NPU edition, Halogen's
  container gets the model and own-checkpoint folders with no programs allowed. The weight
  converter runs with no devices, shared memory or system logs in reach. The selftest looks in more
  of the `halogen` user's settings folders. (#130)

- fail2ban: if an address fails too many SSH logins (5 in 10 minutes) or sends a wrong API key too
  often (10 in 10 minutes), the firewall shuts it out for 10 minutes. fail2ban is on by default. It
  never shuts out this machine or private networks. `sudo halosctl fail2ban` shows the state,
  `unban <address>` lets someone back in, and `off` turns fail2ban off. (#129)
- Hardening: if a link replaces one of the folders mounted into Halogen's container (`npu`,
  `decider`, `LFM`, `custom`), Halogen refuses to start, as it already did for the prompt cache.
  The boot-time setup removes such a link and makes the folder again. The weight converter can no
  longer read the request records. The selftest also looks at the `halogen` user's own container
  settings folders. If you made a link yourself at one of halogen's folders (`/srv/models/npu`,
  `decider`, `LFM`, `custom`, `flash`, `.prompt-cache`, or `/srv/logs/halogen`), the next boot
  removes it and makes an empty folder. The boot doesn't change what the link pointed to. To keep
  such a folder on another disk, mount the disk there. Then give the folder to halogen:
  `sudo chown halogen:halogen <folder>` and `sudo chcon -t container_file_t <folder>`. (#128)

- Prompt cache hardening: the containers that download and check models no longer see the cache
  folder. Halogen refuses to start if a link replaces the folder or if the folder belongs to
  someone else. `halogenctl cache off` now also makes the folder read-only for Halogen.
  `records on` no longer reports a missing mount that is there. If you turned the cache off before
  this version, run `sudo halogenctl cache off` once more to make the folder read-only (the
  selftest tells you). If the selftest's `config-files` line says that `halogen.container`
  changed, remove its `.prompt-cache` line. The mount now has its own file, and with two mounts
  Halogen can't start. (#127)

- Halogen now also keeps its prompt cache on disk (`/srv/models/.prompt-cache`). So a
  conversation survives a restart of Halogen, and Halogen doesn't read it again in full. The cache
  is on by default, at most 64 GiB (`HALOGEN_CACHE_DISK_GIB`). A new Halogen version or a switch of
  checkpoint starts with an empty cache. `sudo halogenctl cache` shows it. An upgrade turns this on.
  To keep nothing on disk, run `sudo halogenctl cache off` and then `sudo halogenctl cache clear`.
  (#124)
- Audit: halOS now also watches `/etc/environment`, `/etc/fstab`, `/etc/nsswitch.conf`,
  authselect's folder, `/etc/sysctl.conf` and the library search settings. `halogenctl selftest`
  now runs with a clean environment, so a variable set for root can't point its checks at other
  files. (#126)

- Audit hardening: the audit rules are locked until reboot, so root can't quietly turn auditing
  off. Auditing now leaves out only Halogen's own login session: it records root when root acts as
  the `halogen` user. halOS watches more: how Halogen's container starts, the audit rules
  themselves, system services, PAM, kernel modules, the firewall and `crypttab`. The selftest gets
  `config-files` and `halogen-autostart`, and its `audit` line reports dropped records. (#125)
- Logs: an audit trail (auditd) records logins and `sudo`. It also records changes that an admin
  or root makes to these: halOS's settings, update signatures, SSH settings and sudo settings. It
  also records runs of the disk-encryption and update tools. Read it with
  `sudo ausearch -i -k halos-config` and the other keys in the install guide. It keeps 1 GB. If its
  disk fills, it pauses and doesn't stop the machine. The system journal now keeps at most 4 GB for
  90 days. The selftest reports both. halOS doesn't audit Halogen's own processes, to keep the cost
  off inference (the cost is still to be measured on real hardware). (#118)
- Hardening: Halogen's container now runs read-only, except its scratch folders (`/tmp`,
  `/var/tmp`). These stay on disk as before, so memory use is unchanged. The request records
  folder, and on new installs the whole `/srv/logs` volume, can't hold or run programs. (#115)
- Request records: `sudo halogenctl records on` makes Halogen keep a line for each request that it
  answers, in `/srv/logs/halogen`: which app sent it, its size, how it finished, and timings. It
  keeps counts only, unless you choose to keep text. `records stats` adds them up and
  `records prune` removes them. New installs give `/srv/logs` a 4 GiB volume of its own. (#113)
- Let's Encrypt: your DNS provider's credential now gets to Caddy through systemd's credentials
  (read-only, in memory, removed when Caddy stops), not as a copy in Caddy's own folder. The build
  stops if the Cloudflare plugin changes which token shapes it accepts, because the plugin prints a
  token that it refuses. `sudo halosctl https forget-dns` now restarts the front door for a moment,
  so Caddy removes its copy at once. (#112)
- Halogen 0.20.4 (#111):
  - In a cached conversation, Halogen reads a short follow-up message 15 to 50% faster.
  - 10 to 20% more throughput when Halogen serves more than 8 requests at once
    (`HALOGEN_KV_SLOTS` above 8; the default is 4).
  - `d3-nano` is 7 to 9% faster on the NPU (0.20.3). Its NPU programs (about 135 MB) download
    again where it is in use.
  - In a conversation that already used tools, a tool call no longer arrives as raw text when the
    app asked for none (`tool_choice: "none"`).
  - The Flash checkpoints and your settings are unchanged.
- Only root may use the disk service udisks2, which halOS keeps for firmware updates. An admin uses
  `sudo`, and the `halogen` user that runs Halogen can't call it at all. Firmware updates with
  `sudo fwupdmgr` work as before. (#110)
- Halogen 0.20.2: a little faster with several requests at once (up to about 1%). The first token
  on long conversations comes sooner (up to about 4%). NPU decisions on long prompts start a little
  sooner, and `d3-lite` answers 14 to 18% faster on the NPU. The Flash checkpoints and your
  settings are unchanged. (#100)
- New guides: [the command reference](docs/CLI.md) lists every halOS command. [Connecting
  apps](docs/CLIENTS.md) shows how to connect Claude Code, Codex, Pi, oh-my-pi, opencode, Cline,
  aider and others to the machine, and how each one trusts halOS's certificate. (#109)
- Firmware updates: `sudo fwupdmgr update` can now also update the Secure Boot revocation list
  (dbx). Before, it said "UEFI ESP partition not detected". If the TPM unlocks the disk, such an
  update makes the next boot ask for the disk passphrase. Then run `sudo halogen-enroll-tpm` once.
  (#106)
- HTTPS with Let's Encrypt: `sudo halosctl https letsencrypt <provider> <name>` gets certificates
  that every app already trusts, for a public name that you own, and renews them. It uses the API
  of Cloudflare, DuckDNS, Porkbun or Namecheap. halOS opens no port to the internet. `--staging`
  tries Let's Encrypt's test service first. The machine's own addresses keep halOS's authority.
  (#108)
- The SSH login message and the "Halogen is ready" notice show an address that other machines can
  use: the Let's Encrypt name, the machine's full name (such as `freyja.home.example`), or its IPv4
  address. Before, they showed a bare host name, such as `freyja`. (#108)
- The dashboard moved from port 8790 to **8732**, next to the API on 8731: `http://<machine>:8732`.
  On upgrade, the firewall changes by itself. You only change a bookmark. (#103)
- [Caddy](https://caddyserver.com) now answers on ports 8731 (API) and 8732 (dashboard). It sends
  the requests on to Halogen and the dashboard, which listen on the machine only. This is the first
  step to HTTPS (#102). Nothing changes for apps: the address and key stay the same, and replies
  still stream. While Halogen starts, the API answers with a short note and doesn't refuse the
  connection. If you used `systemctl edit halos-dashboard` (`IPAddressAllow=`) to let other
  networks see the dashboard, put those ranges in `/etc/halos/proxy.env` as
  `HALOS_DASHBOARD_ALLOW=`. The old setting no longer lets them in. (#104)
- HTTPS for the API and the dashboard: `sudo halosctl https self-signed` turns it on with halOS's
  own certificate authority. Copy the authority to your apps once with `sudo halosctl https ca`.
  To use your own certificate and key, run `sudo
  halosctl https custom <certificate> <key>`. Then plain `http://` redirects. HTTPS stays off until
  you turn it on, even after an upgrade. (#105)

## v0.20.1-alpha.2 (2026-11-11)

- The dashboard can no longer leak the API key in a crash report, and it may listen only on its
  own port. The selftest checks that its private-networks rule is really on. (#101)

## v0.20.1-alpha.1 (2026-11-10)

- A live dashboard of Halogen at `http://<machine>:8790`. It shows if Halogen is up, speed, busy
  slots, queue, KV pool, prompt cache and NPU, with charts up to 30 days. It is
  [halogen-dashboard](https://github.com/Quat3rnion/halogen-dashboard) by Quaternion, built in
  unchanged. It uses about 12 MB of memory, and 430 MB of disk when it holds 30 days. It is on by
  default, even after an upgrade, with no login: anyone on your network can see it, but nobody can
  change anything. `sudo halosctl dashboard off` stops it, and `on` starts it again. (#98)
- The dashboard has more limits: it answers only this machine and private networks (home, office,
  Tailscale), uses at most one CPU core and writes no core files. The build doesn't run the
  install scripts of packages when it makes the dashboard's web page. (#99)
- Halogen 0.20.1: follow-up turns start faster. Halogen caches the end of each reply, on by default
  (about 0.4 GiB more RAM at 4 slots). A turn that ended inside its reasoning now gets its answer. A
  routine `kv pool` line no longer shows red in the logs. The Flash checkpoints and the NPU model
  files are unchanged, so nothing new downloads. Halogen no longer reads the setting
  `HALOGEN_FORK_AUTO_KEEPS`, and it ignores `HALOGEN_FORK_MAP=auto` with one line at start. A
  `halogen.env` that still has one of them keeps working. (#95)
- Hardening from the security reviews of #91, #93 and #94 (#96):
  - `halosctl version` says if halOS checks the signatures of updates. When it doesn't, the SSH
    login message warns. The selftest's new `signature-files` line warns if the policy, the
    registry setting or halOS's key differs from the image's copies, or if root has a policy of
    its own.
  - `halosctl upgrade` doesn't reboot by itself when the name it follows points to an older build.
    A switch refuses a changed halOS public key file.
  - SSH unlock keeps the fingerprints of the keys and of the early-boot host key on the encrypted
    disk. When the EFI partition's copies change, the selftest and `halosctl ssh-unlock` warn. If
    you then set up the keys again, halOS makes a new host key.
  - `sudo halosctl ssh-passwords off` allows SSH logins with keys only, when your account has a
    key. Setup offers it.
- `sudo halogenctl flash convert <repo>` converts full-precision Qwen3.8 Flash Next weights (BF16
  safetensors) into your own Flash checkpoint on the machine. It uses bf16-to-hgn, which is built
  into the image and uses only the CPU. It checks the model before the 360 GB download, and runs as
  its own service (many hours, probably a day or more). It checks the result twice and removes the
  downloaded weights (`--keep-source` keeps them). `convert-logs` follows it, and `convert-stop`
  stops it. (#97)
- The guided installer asks how an encrypted disk unlocks: TPM and SSH (recommended), TPM only,
  SSH only, or the passphrase at the keyboard. For SSH, it takes your public keys from GitHub,
  GitLab or Codeberg, or a key that you paste. The installer can also let the same keys log the
  admin user in (it asks; the default is no). First-boot setup then uses that choice as its
  default. (#13, #94)
- Unlock the disk over SSH at boot (#13): when the TPM can't unlock the disk, type the passphrase
  from another computer with `ssh root@<machine>`. To turn it on, run `sudo halosctl ssh-unlock on
  --github <user>` (or `--gitlab`, `--codeberg`, `--key`), or use `sudo halosctl setup`. The
  selftest shows it as `ssh-unlock`. (#93)
- Machines accept only images signed with halOS's key (#46). New installs check from the start.
  Older installs turn the check on with their next `sudo halosctl upgrade` after this release,
  which says so and asks. Releases before `0.19.1-alpha.3` aren't signed, so `rollback --to` can't
  reach them. halOS accepts images from other registries (Halogen's own, your own podman
  containers) as before. The selftest reports it as `image-signatures`. (#91)
- Image builds: the build downloads the signing tool before it pushes anything, and tries the
  download again for up to five minutes. A GitHub outage during the weekly stable refresh had left
  the `0.20.0` tag on an unsigned rebuild. (#90)
- `flash pull` and `flash verify` add the official tokenizer's vocabulary to a checkpoint whose
  `tokenizer/` folder has no `tokenizer.json`, and keep the checkpoint's own chat template.
  (Signal-3.8-Flash-Next-HGN-v2 ships only its chat template and settings.) Halogen couldn't start
  on such a checkpoint and restarted every 30 seconds. A checkpoint that still has no vocabulary,
  or has one of its own, now fails verify, so `flash use` refuses it. For a checkpoint pulled
  before this change, run `sudo halogenctl flash verify
  <name>`, then `sudo halogenctl restart` if Halogen serves it. (#88)

## v0.20.0 (2026-11-09)

The first stable release on Halogen 0.20.0, promoted from `v0.20.0-rc.2`. It has everything since
`v0.19.0-beta.1`, listed under the releases below. freyja was also reinstalled with the guided
installer, and it passed restarts, tab completion and a `model pull` of OvisOCR3.

## v0.20.0-rc.2 (2026-11-08)

Built from main, so it has one change in addition to the beta's notes (#86):

- `halogenctl model list` shows an NPU model as in use when one of your own checkpoints runs on it
  ("yes, for OvisOCR3") or the agent guard adds it. Before, it said "no". (#87)

## v0.20.0-rc.1 (2026-11-08)

Promoted from `v0.20.0-beta.1`, with no change.

## v0.20.0-beta.1 (2026-11-08)

Promoted from `v0.20.0-alpha.3`: the first beta on Halogen 0.20.0, with everything since
`v0.19.0-beta.1`. On freyja it passed the selftest. In `bench`, the power profile was at
`performance` and the fabric clock held. Earlier, it passed `bench`, `flash check` and
`halosctl npu off`/`on`.

## v0.20.0-alpha.3 (2026-11-08)

No change for users: the only change is the release notes for alpha.1 (#85). It has the same code
as alpha.2.

## v0.20.0-alpha.2 (2026-11-08)

- The power profile's boot service can now write only the one file that it sets, and it has no
  special rights, as the security review of #83 suggested. Nothing changes in use. (#84)

## v0.20.0-alpha.1 (2026-11-08)

- `halogenctl bench` reported that the GPU fabric clock was not held when it was. It now asks for
  the clock the same way as the selftest. `flash check` prints its numbers rounded, no longer shows
  a short download problem as an error, and gives the time it took on the test machine. (#81)
- **Halogen 0.20.0** ([its changelog](https://github.com/peonist-ai/halogen-flash-server/blob/8242b157ce78fd720f5b3da18d398d2fb8cebce5/CHANGELOG.md)):
  its image moves to ROCm 10.1 (less power when it generates, same speed). Halogen reads prompts a
  few percent faster, and it fixes a crash with strict tool calls under load. New: document
  parsing on the NPU with your own OvisOCR3 (`sudo halogenctl model pull ATH-MaaS/OvisOCR3`;
  INSTALL.md tells how to serve it). The Flash checkpoint and every setting stay the same. At
  temperature 0, replies can differ from 0.19.1's in the last bits. (#78)
- `halogenctl selftest` no longer reports a `chcon` SELinux denial. bootc causes that denial when
  it checks its own rights (it expects the refusal), each time halOS asks it for status. Other
  denials still fail. (#82)
- **Power profile:** halOS now sets the firmware's power profile to `performance` at every boot.
  Some machines, freyja among them, ship at `balanced`. On freyja, Halogen read prompts about 22%
  faster at `performance`. `sudo halosctl power balanced` (or `low-power`) selects a cooler,
  quieter profile, at once and for every boot. `sudo halosctl power` shows it, and the selftest
  warns when it isn't as chosen. (#83)

## v0.19.1-alpha.6 (2026-11-08)

No change for users: the project notes and roadmap are now up to date (#79).

## v0.19.1-alpha.5 (2026-11-08)

- **Hardening:** programs that run as the `halogen` user (Halogen's helpers, and anything that
  might break out of its container) can no longer type into an admin's root terminal or send it
  escape codes. `halogenctl` gives the scripts that it runs as `halogen` no access to your
  terminal. `status`, `selftest`, `api-key` and `model pull` remove control characters from
  anything that the `halogen` user could have written. The kernel's terminal-injection call
  (`TIOCSTI`) is already off in Fedora's kernel, and a setting keeps it off. (#76)
- Images now have a label that tells their edition (NPU or no-NPU). `halosctl` checks it before a
  switch. On a pinned machine, it also reads the label to find the edition of a build that waits
  for the next boot. Before, it asked you to reboot first. Images from before this change have no
  label, so for those it still asks. (#77)
- Tab completion for `halogenctl`, `halosctl` and `halogen-enroll-tpm`: commands, options,
  channels and LUKS devices. (#75)
- `sudo halogenctl flash check <name>` compares your own Flash checkpoint with the official one,
  with Halogen's `ppl`, on the same public text that Halogen's docs use. It measures perplexity, how
  often both pick the same next word, and how far apart their predictions are. Halogen stops while
  it runs and starts again after. `flash list` shows the result. (#74)
- `sudo halogenctl bench` measures how fast the server reads prompts and writes answers, with
  Halogen's own benchmark tool, without a restart. The report lists what the numbers depend on
  (versions, BIOS, kernel settings, power profile, checkpoint, settings). It is saved in
  `/srv/configs/bench/`, so you can compare later runs. `--quick` takes less than a minute. It uses
  the prompt cache as your server does, so its prompts can make the cache drop long cached
  conversations once. (#73)
- `sudo halosctl npu off` moves a machine to the no-NPU edition, and `npu on` moves it back. The
  machine keeps its channel (or exact release) and everything in `/srv`. It warns when you turn
  the NPU on for a machine that has none, and it says clearly what you lose when you turn the IOMMU
  off. A channel switch or `rollback --to` now keeps an edition change that waits for the next
  boot. When halosctl can't tell (a machine pinned to one release), it asks you to reboot first
  and doesn't guess. (#72)

## v0.19.1-alpha.4 (2026-11-07)

- halOS now tells you about a setting written twice in `halogen.env` (easy to do when you paste
  from the example file). `halogenctl status`, `config` and `options` name it, and Halogen's log
  says which line it uses (the last one). Nothing changes in what Halogen receives. (#71)
- When you restart Halogen yourself (`sudo halogenctl restart`, `flash use`, or after a settings
  change), the restart now always works. Before, a few restarts in a row hit Halogen's crash-loop
  guard ("start of the service was attempted too often"). Only automatic restarts should count
  towards that guard. (#70)
- **Security fixes from the full audit:**
  - halOS checks your own NPU checkpoints offline, with no access to your Hugging Face token,
    before the download step. The download step no longer reads them itself.
  - `model pull`'s download and check see only the folder of that checkpoint, and the check sees
    it read-only. `--revision` or `--as` with nothing after it no longer hangs.
  - `model list` prints no folder name that holds terminal control codes.
  - The docs no longer say that Halogen serves "offline": it never downloads, but its container
    can reach the network.
  - When your own checkpoints are counted in, the download log no longer claims more downloaded
    data than the estimate.
  - The build and release workflows use GitHub's actions pinned to exact commits. So a moved
    version tag can't change what runs beside the signing key. (#69)
- The installer, `halosctl setup` and the docs now say clearly what TPM unlock protects: a disk
  taken out of the machine, not the whole machine taken away. INSTALL.md section 8 tells how to
  protect the machine too (BIOS password, USB boot off, a boot menu password). (#68)
- The serial login prompt no longer restarts every 10 seconds on machines whose first serial port
  doesn't work (freyja logged "failed to get terminal attributes" from boot). A serial login
  prompt now starts only on a port that answers, and new installs get no serial console at all.
  (#67)
- **Guided installer.** The first boot menu entry asks only for the disk, the machine's name,
  encryption, root and the admin user, on a text screen. Then it installs by itself. It never
  offers USB drives. If a disk has data on it, or if there is a choice of disks, you must type the
  disk's name. Every machine gets the same volume names (`halos-root`, `halos-models` and more).
  The full graphical installer stays as "custom partitioning". (#66)

## v0.19.1-alpha.3 (2026-11-07)

- halOS also signs images with its own key, and every image has its public key at
  `/etc/pki/containers/halos-flash.pub`. A later release makes machines refuse images without
  that signature. (#65)
- This changelog, and [ROADMAP.md](ROADMAP.md): what comes next on the way to a stable release.
  (#62)
- **"API ready" at a glance.** The login screen shows Halogen's state: downloading with a
  percentage, checking, starting, or `ready` with the address. The SSH login message shows the
  same, with the release, channel and any staged update. When Halogen first answers after a boot,
  logged-in users get a one-time notice. (#63)
- **First-boot setup.** `sudo halosctl setup` asks how the disk unlocks (TPM or passphrase), for
  an optional Hugging Face token, and if you want to edit the settings. On a new install, the first
  download waits for setup, up to 30 minutes, so the token and settings apply from the start.
  `--skip` starts the download at once. Upgraded machines never wait. (#64)

## v0.19.1-alpha.2 (2026-11-06)

- **Your own Flash checkpoint.** `sudo halogenctl flash pull|list|use|verify|remove` runs a
  community or self-trained `.hgn` build of the Flash model in place of the official one. The
  official one always stays downloaded. A pull fetches only what Halogen loads, at an exact
  commit. It checks every file against the repository's hashes and with Halogen's `verify`, and
  halOS checks the checkpoint again after each Halogen update. See
  [docs/GUIDE.md](docs/GUIDE.md#your-own-flash-checkpoint). (#60)
- The model download and `model pull` no longer get the NPU device. (#60)

## v0.19.1-alpha.1 (2026-11-06)

- **Halogen 0.19.1.** Its image now has AMD's XRT, so halOS no longer ships or mounts its own.
  (#58, #59)
- **New Halogen options are easy to find.** `sudo halogenctl options --new` lists the options
  that your `halogen.env` doesn't name yet. `/srv/configs/halogen.env.example` holds every option,
  and halOS writes it again at each boot. Each release attaches the lists of both editions. halOS
  never changes `halogen.env` itself. (#57)
- **Security hardening** from a full audit:
  - Root never reads or writes in the `halogen` user's folders. (#51)
  - The root boot services run in a sandbox.
  - Halogen's checks run without network.
  - halOS tightens the kernel settings that cost nothing.
  - SSH X11 forwarding is off.
  - halOS pins the installer builder. (#52)
  - Halogen's container runs with no capabilities. (#53)
- `sudo halogenctl model list` is now easy to read. (#55)
- halOS rebuilds edge every week, so machines get Fedora fixes also in weeks with no halOS change.
  (#54)

## v0.19.0-beta.1 (2026-11-06)

Promoted from `v0.19.0-alpha.4`. Freyja passed the beta hardware checklist:
- TPM unlock
- `halosctl` switch, upgrade and rollback, each of which keeps `/srv`
- selftest 30 of 30

## v0.19.0-alpha.5 (2026-11-06)

- halOS signs every pushed image with cosign, keyless. Machines don't check the signature yet.
  (#50)

## v0.19.0-alpha.4 (2026-11-06)

- No more fstab warning at every boot. When there is nothing new, `halosctl upgrade` says
  "Already up to date" and doesn't ask. (#49)

## v0.19.0-alpha.3 (2026-11-05)

- To cut a release, you select alpha, beta, rc or stable. The workflow calculates the number, and
  beta, RC and stable promote the newest release one step below. (#48)
- Fixes the failed `v0.19.0-alpha.2` release run. That tag exists, but it has no release. (#47)

## v0.19.0-alpha.2 (2026-11-05, tag only)

- **`halosctl`**, one command for the OS: `version`, `switch <channel>`, `upgrade`, `rollback
  [--to]` and `history`. Channels follow newer, more stable releases. (#41)
- Root can never log in over SSH. (#45)
- When Halogen waits at boot, the selftest shows a warning. The image now has `wireless-regdb`.
  (#39)

## v0.19.0-alpha.1 (2026-11-05)

- **Renamed to halOS** (image `ghcr.io/n4berius/halos-flash`). (#37, #38)
- **Halogen 0.19.0.** (#32)
- `sudo halogenctl selftest`: the beta hardware checklist in one command. (#36)
- **NPU models:**
  - one folder for all NPU models
  - `sudo halogenctl model` for your own NPU checkpoints (#29, #35)
- The Flash weights are pinned to a commit. (#34)
- A smaller installer and OS image. (#22)
- A daily check opens a pull request for each new Halogen release. (#28, #30, #31)
- Review agents and CLAUDE.md for development. (#27, #33)

## v0.18.23-alpha.3 (2026-11-05)

- **Install fixes:**
  - single-file installer ISOs
  - download progress at first boot
  - docs from the first hardware install (#17)
- When you enroll the TPM again, it replaces the old binding. (#21)

## v0.18.23-alpha.2 (2026-11-05)

- **Boot and install fixes:**
  - LUKS boots on real hardware
  - better default partitioning
  - TPM unlock is tested (#12)

## v0.18.23-alpha.1 (2026-11-04)

- First release, with Halogen 0.18.23. (#6, #9, #10, #11)
