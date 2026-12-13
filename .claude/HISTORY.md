# halOS history for agents

Moved out of CLAUDE.md (#280) so every session reads less. Nothing here describes how main works
today: CLAUDE.md does. Read a section when you need to know why something is the way it is.

## Go rewrite of halosctl and halogenctl, group by group (December 2026)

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

## The web dashboard (removed in December 2026)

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


## Notes per Halogen version, 0.20.0 to 0.23.2

From CLAUDE.md's "Where the work stands" (started after `v0.20.0`).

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
  by accident; serving one is a separate feature (pull, checks, model id), done later in #287 (CLAUDE.md, "Loom programs"). `models.txt`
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
- **Halogen 0.23.2** (#282, the update workflow's PR, checked by hand): FLAGS.md, docs/api.md and the
  Flash-Next, 27B and Loom files are the same as 0.23.1's; the 27B and 35B pins moved to new commits
  with every pinned file's hash unchanged. The image adds four layers on 0.23.1's (`halogen`,
  `entrypoint.sh`, `flash_serve-qwen4a3`); its entrypoint equals the public `deploy/entrypoint.sh` at
  2b01e08. Qwen4-35B-A3B now drafts for up to 64 requests at once (was 8): new entrypoint defaults
  `HALOGEN_WD_SERVE` 64 (clamped 8..64), `HALOGEN_HT_GU917` 1, `HALOGEN_DN_SWAP_SEGS` 8,
  `HALOGEN_WD_HEADS` 5632, and `HALOGEN_HT_W917` 79 (was 15); none is in FLAGS.md, so none is
  allowed here. The 35B's default `HALOGEN_KV_SLOTS` stays 8: more sessions at once need it set
  (16 or 32, upstream's advice), so option-kinds offers 32 too. `models.txt` and `halogen-bench.py`
  are unchanged layers. Not checked: the 35B with 16 or 32 slots beside the NPU models (memory),
  its speed (freyja).
