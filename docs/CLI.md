# halOS command reference

halOS has two commands of its own. Run them with `sudo`. `halos help` gives the same
data in short form. If you give `halos` a command that it doesn't know, it prints that summary.

| Command | What it controls |
|---|---|
| [`halos`, the operating system](#halos-the-operating-system) | Updates, editions, power, SSH, HTTPS |
| [`halos`, Halogen](#halos-halogen-and-its-models) | The server, its settings, models and checkpoints, checks and benchmarks |
| [`halos console`](#halos-the-console) | A full-screen view of the machine, and the changes that halosd makes |
| [`halogen-enroll-tpm`](#halogen-enroll-tpm) | The TPM unlock of the encrypted disk |

Until this change, halOS had two older commands, `halosctl` (the operating system) and
`halogenctl` (Halogen). Their commands are now `halos` commands with the same names: for
example, `sudo halosctl upgrade` is now `sudo halos upgrade`, and `sudo halogenctl status` is now
`sudo halos status`.

[INSTALL.md](../INSTALL.md) tells how to install, and [Running halOS](GUIDE.md) tells the
reasons for each feature. This page tells what each command does. Halogen's
[FLAGS.md](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md) tells about
Halogen's own settings (`HALOGEN_*` in `/srv/configs/halogen.env`).

Common options:

- `--yes` gives the answer yes to the question that a command asks before it changes
  something. The tables show which commands have it. Without a terminal (a script,
  `ssh host cmd`), these commands refuse unless you give `--yes`. The commands without it
  (`start`, `stop`, `restart`, `power`, `records stats`) don't ask. `model remove`
  always asks, in a terminal.
- Press Tab to complete commands, options and names, also after `sudo`. For `halos`, Tab
  also completes the names of your checkpoints and models: `flash use`, `flash check`,
  `flash remove`, `flash verify`, `flash drafter` (and its draft head files), `flash convert-stop`,
  `model remove`, and `--as` of `flash pull` and `model pull` (to update a model that you have).
  These names come from `/run/halos/model-names`, which halOS updates every 30 seconds and after
  each pull or removal. Only members of the `wheel` group (the administrators) can read it.
- `--reboot` restarts the machine immediately after an OS change, not at your next reboot.
  A reboot stops Halogen until the machine is back. In two cases it does not restart, and waits
  for you: while models download, and when an upgrade stages an older build than the one that
  runs.

## halos: the operating system

### Updates

| Command | What it does |
|---|---|
| `halos version` | Shows the release that runs, its edition, the channel that it follows, what starts at the next boot, the rollback image, and if updates must have halOS's key signature. |
| `halos version --json` | Gives the same data as JSON, for scripts. |
| `halos upgrade [--check] [--reboot] [--yes]` | Downloads the newest release on your channel and stages it for the next boot. `--check` only tells if there is a newer release. |
| `halos switch alpha\|stable\|edge\|kernel-next [--reboot] [--yes]` | Follows a different channel. `stable` gets the stable releases (`release` is the same, the older name). `alpha` is the test releases. `beta` and `rc` still work and get the stable releases. There are no more beta or rc releases. `edge` is every change to `main`. `kernel-next` is `edge` with Fedora's newer test kernel in place of the Fedora 45 kernel. `linux-next` ended when its branch merged into `main`: it is refused, use `edge`. Each channel also gets the newer releases of the more stable channels. |
| `halos rollback [--to <release>] [--reboot] [--yes]` | Starts the previous image at the next boot. With `--to`, it starts an exact release, for example `0.20.7-1-stable` or an older name such as `0.20.0`. An exact release such as `0.20.7-1-stable` never changes, so it gets no weekly Fedora fixes. With a plain version such as `0.20.7`, the machine is not pinned: it follows the newest stable release of that Halogen version and its weekly rebuild. |
| `halos reboot [--yes]` | Restarts the machine into what starts at the next boot (a staged update or a rollback) and records it in `halos history`. Halogen stops for a few minutes. It does not restart while Halogen downloads its models or while a flash check, an HTTPS change or a network change runs: try again when it is done. Background downloads (`halos pulls`) stop. On the display, use Settings > Updates for update, restart and rollback. A laptop cannot restart the machine or roll it back. |
| `halos npu on\|off [--reboot] [--yes]` | Moves to the NPU edition (`on`) or to the no-NPU edition (`off`: the IOMMU is off for faster prefill). It keeps the channel and `/srv`. |
| `halos history` | Shows each change that `halos` (or the older `halosctl`) made: when, what, from what to what, and who. |

Changes to the OS apply at the next reboot. halOS checks each update against its signing key.
The `Signatures:` line of `version` shows this.

### First boot and the machine

| Command | What it does |
|---|---|
| `halos setup [--skip]` | Asks the first-boot questions: TPM unlock, unlock from a tang server, SSH unlock, SSH logins with keys only, your Hugging Face token, the settings screen and HTTPS. On a new install, Enter turns on `https self-signed`. An upgraded machine keeps plain HTTP unless you answer yes. On a new install, Halogen waits for setup (up to 30 minutes). `--skip` starts Halogen with the defaults. |
| `halos disk-passphrase [status\|set]` | The recovery passphrase of the encrypted disk. The guided install encrypts the disk with a key that only the TPM holds. `set` adds the passphrase that the boot asks for when the TPM cannot unlock the disk. It asks for it two times (or reads one line on standard input) and refuses your own login password. When Secure Boot is on, it then binds the TPM to Secure Boot (PCR 7), as `halogen-enroll-tpm` does. It works only while the disk has no passphrase: to change one, use `cryptsetup luksChangeKey`. `status` (the default) says `needed`, `set`, `none` (no encrypted disk) or `unknown`. |
| `halos power [low-power\|balanced\|performance]` | Sets the firmware's power profile, now and at each boot. `performance` (the default) serves fastest. The other profiles use less power, and the machine is cooler and slower. Without a profile name, it shows the current profile. |
| `halos ups` | Shows the [UPS](GUIDE.md#ups-power-cuts) that this machine watches: on mains or on battery, the charge and the time left. |
| `halos ups on <ups>@<server>[:<port>] [--user <name>] [--yes]` | Watches a UPS that a NUT server on your network shares (for example TrueNAS). When the server says that the battery is about to run out, this machine powers off cleanly. It asks for the password of the server's monitor user (`upsmon` if you give no `--user`), and does not show it. With `--yes`, it reads the password on standard input. It checks the UPS and the login before it saves something. |
| `halos ups off` | Stops the UPS watch and removes the password from this machine. |
| `halos hostname [<name>]` | Sets the name of this machine on the network: a-z, 0-9 and dashes, with dots between the parts of a full name (for example `ai.example.lan`), 63 characters at most. Without a name, it shows the current name. The login screen, the address that halOS shows for Halogen and the HTTPS self-signed names change within one minute. Not accepted: the name of the UPS's NUT server, a tang server or your own SearXNG (also their first part), and `wpad` or `isatap`. |
| `halos timezone [<Area/City>]` | Sets the time zone that the screen and the logs use (for example `Europe/Berlin` or `UTC`). The clock does not change. Without a name, it shows the current zone and if the clock is synchronized. |
| `halos timezone list [<start>]` | Shows the names of the time zones, optionally only the names that start with `<start>` (for example `europe`). |
| `halos network [--device <name>]` | Shows the wired port: how it gets its IPv4 address (DHCP or fixed), the address, the gateway and the name servers. |
| `halos network dhcp [--device <name>] [--yes]` | The router gives the IPv4 address (DHCP). |
| `halos network static <address>/<prefix> <gateway> [<dns>,...] [--device <name>] [--yes]` | Gives the wired port a fixed IPv4 address, for example `static 192.168.1.20/24 192.168.1.1 192.168.1.1,9.9.9.9`. The name servers are IPv4 addresses (up to 3). Without name servers, it keeps the IPv4 name servers that the port uses now. Network connections (SSH, laptops, apps) can stop for a short time. NetworkManager first checks for 3 seconds that no other device uses the address, and does not use an address that another device has. If the gateway does not answer in 30 seconds after the change, the settings from before come back. halOS saves the new settings only after the gateway answers. IPv6 stays automatic. It changes only a wired connection, one change at a time. `--device` selects the port when there is no default route and more than one wired port. |

### SSH

| Command | What it does |
|---|---|
| `halos ssh-unlock` | Shows if you can unlock the encrypted disk over SSH at boot, and with which keys. |
| `halos ssh-unlock on --github <user>` (or `--gitlab`, `--codeberg`, `--key '<public key>'`, several allowed) `[--yes]` | Lets these keys unlock the disk over SSH at boot, when the TPM can't. It prints the lines that your SSH client needs. |
| `halos ssh-unlock off [--yes]` | Turns off the SSH unlock. |
| `halos ssh-unlock record [--yes]` | Records the fingerprints of the unlock keys, so that the selftest finds a change. |
| `halos tang-unlock` | Shows if a tang server on your network unlocks the encrypted disk at boot, which servers, and if the TPM must agree too. |
| `halos tang-unlock on <server>... [--tpm and\|or\|off] [--thp <key>]... [--yes]` | Lets these tang servers (`http://<address>[:port]`) unlock the disk at boot. It shows the key of each server to compare with `tang-show-keys` on the server, or takes it from `--thp` (one for each server, in the same order; the SHA-256 key of 43 characters that `tang-show-keys` prints). `--tpm and` (the default with a TPM): the TPM must agree too. `off`: the server alone. `or`: the TPM alone also unlocks. `and` and `or` need Secure Boot on. It asks for the disk passphrase. It replaces all servers from before. |
| `halos tang-unlock renew [--thp <key>]... [--yes]` | Binds again to the same servers, in the same way, with the keys they were bound to. It stops if a server now signs with a different key: then use `tang-unlock on` with the same `--tpm` mode and compare the new key. `--thp` gives one key for each server, in the order that `sudo halos tang-unlock` shows them. Use it after a BIOS or Secure Boot change (with `--tpm and`). |
| `halos tang-unlock off [--yes]` | Removes the tang unlock. Then `halogen-enroll-tpm` can add the TPM unlock again. |
| `halos ssh-passwords [on\|off] [--yes]` | `off`: SSH logins with keys only (first, your account needs a key). `on`: passwords are possible again. Without `on` or `off`, it shows the current state. The console always accepts the password. |

### Network: fail2ban and HTTPS

| Command | What it does |
|---|---|
| `halos fail2ban` | Shows if [fail2ban](GUIDE.md#fail2ban) is on, and which addresses it blocks now because of failed SSH logins (`sshd`) or API keys (`halos-api`). |
| `halos fail2ban on\|off` | Turns fail2ban on (the default) or off. `off` also removes all blocks. |
| `halos fail2ban unban <address>` | Removes the block on one address immediately. |
| `halos https` | Shows if HTTPS is on, and what apps use. |
| `halos https self-signed [<name>...] [--yes]` | Turns on HTTPS on the two ports (8731 and 8730) with halOS's own certificate authority. The certificates are for the names and addresses of this machine, and for other names that you give. Apps must trust the authority one time. |
| `halos https custom <certificate> <key> [--yes]` | Turns on HTTPS with your own certificate and key (PEM files, the key without a passphrase). It shows whose certificate it is, and asks before it changes something. |
| `halos https letsencrypt <cloudflare\|duckdns\|porkbun\|namecheap> <name>... [--email <address>] [--staging] [--yes]` | Turns on HTTPS with Let's Encrypt certificates for public names that you own, through the API of your DNS provider. It opens no port to the internet. It asks for the provider's credential, and does not show it while you type. With `--yes`, it reads the credential as `field=value` lines on standard input. Then it waits for the certificate. If no certificate comes in five minutes, it puts back the previous setting. `--staging` uses the Let's Encrypt test service first. The addresses of this machine keep halOS's authority. |
| `halos https forget-dns [--yes]` | Deletes the saved credential of the DNS provider, when you no longer use Let's Encrypt. It restarts the front door for a short time, so that Caddy also removes its copy. Also revoke the credential at the provider. |
| `halos https ca` | Prints halOS's authority (PEM) for your apps: `sudo halos https ca > halos-ca.crt`. See [trusting it](CLIENTS.md#trust-it-per-app-or-on-the-whole-computer). |
| `halos https off [--yes]` | Goes back to plain HTTP. |

When HTTPS is on, each port redirects `http://` requests to `https://`. If Caddy doesn't answer
after a change, halOS puts back the previous setting automatically.

## halos: Halogen and its models

### The server

| Command | What it does |
|---|---|
| `halos status` | Shows the state of the download-and-check step and of the server, which Flash checkpoint Halogen serves, and the model name that apps must use. |
| `sudo halos status --json` | Gives the same data as JSON, for scripts. It contains no secret. |
| `halos start`, `stop`, `restart` | Starts, stops or restarts Halogen. Before a restart, it downloads only what is missing or changed. |
| `halos logs [lines]` | Shows the logs of Halogen and of the download step together (100 lines by default). On a terminal, it shows new lines as they come. |
| `halos fetch-logs [lines]` | Shows only the log of the download-and-check step. |
| `halos api-key` | Prints the API key that apps need (`/srv/configs/api-key`). |
| `halos api-key status` | Shows if Halogen requires the [API key](GUIDE.md#the-api-key) (on, the default) or not (off). |
| `halos api-key on\|off [--yes]` | Requires the API key again, or stops requiring it. `off` asks first, and refuses while web search is on. If Halogen runs, both restart it. The key itself does not change. |
| `halos cache [status]` | Shows if Halogen's [prompt cache on disk](GUIDE.md#prompt-cache-on-disk) is on, and the space that it uses. |
| `halos cache on\|off [--yes]` | Turns the cache on (the default) or off. If Halogen runs, it restarts Halogen. `off` keeps the saved data, and then Halogen can only read the folder. |
| `halos cache clear [--yes]` | Asks, then deletes all saved conversation states. It stops Halogen for a short time and starts it again. |
| `halos records [on\|off] [--yes]` | Controls Halogen's [request records](GUIDE.md#request-records): one line for each request in `/srv/logs/halogen`. They contain only counts, unless `HALOGEN_RECORD_TEXT` sets a different value. `on` and `off` restart Halogen. Without `on` or `off`, it shows the state and the space used. |
| `halos web-search` | Shows if [web search](GUIDE.md#web-search) is on, and if the search answers. |
| `halos web-search bundled [--yes]` | Turns on web search with SearXNG on this machine. Its page is on port 8730. Halogen restarts. Refused while the API key is off. |
| `halos web-search external <url> [--yes]` | Turns on web search with your own SearXNG server, through a relay that goes only to that server. It first checks that the server answers a search in JSON. Only searches pass through the relay. Halogen restarts. Refused while the API key is off. |
| `halos web-search off [--yes]` | Turns web search off. Halogen restarts. SearXNG's settings stay. |
| `halos web-search edit` | Opens SearXNG's settings (`/srv/configs/searxng/settings.yml`) in an editor, then restarts SearXNG. |
| `halos web-search restart` | Restarts the search, for example after you change its settings. |
| `halos records stats` | Shows counts by API, client and finish, the part that the cache supplied, and tool errors. It uses Halogen's own tool: inside Halogen's container while it runs, else in a short-lived copy of the pinned image with only the records folder. |
| `halos records prune --days <n>\|--gib <g>\|--session <hash>\|--unit <hash>\|--all [--yes]` | Asks, then deletes records. |
| `halos hf-token [--remove]` | Asks for your Hugging Face read token and saves it, for gated models. It does not show the token. `--remove` deletes it. |

### Settings

| Command | What it does |
|---|---|
| `halos settings [--editor]` | Opens the console on its Settings screen (`halos console --settings`): the Flash checkpoint, the draft heads, a checklist of NPU models, saved settings, downloads and Halogen's settings, each with its default. Enter on a checkpoint that is not on the disk downloads it in the background. The changes wait until `S` saves them together (and restarts Halogen one time, if you choose that). Press `?` on a line for help and examples. `--editor` opens `halogen.env` in an editor instead. `--state` and `--apply` are for the console and halosd only: they read the screen's data as JSON, and save the console's changes. `--check-kinds` checks `option-kinds` against the edition's options (the tests use it). See [the settings screen](GUIDE.md#the-settings-screen). Until December 2026 this was a screen of its own (`settings-tui`), with `--no-restart`. |
| `halos config` | Shows the settings that Halogen gets: your allowed settings from `/srv/configs/halogen.env`, then the settings that halOS locks. |
| `halos options [--new]` | Shows each option of this release, and if it is set, commented out or new in your file. `--new` shows only the options that your file doesn't mention. |
| `halos doctor` | Checks the settings and the machine before a start (halOS's own checks), and tells what to change. |

To change the settings, run `sudo halos settings`. You can also edit the file with `sudo nano /srv/configs/halogen.env`, then run `sudo halos restart`.

### Checks and speed

| Command | What it does |
|---|---|
| `halos selftest` | Runs the checklist of the hardware and the setup. It changes nothing. It shows PASS, WARN, FAIL, SKIP or INFO for each item, with what to do. |
| `sudo halos selftest --json` | Runs the same checklist and writes one JSON object on each line: a header, each item when it is done, and a summary. |
| `halos bench [--quick]` | Measures the server while it runs, with Halogen's own tool, and saves the report in `/srv/configs/bench/`. `--quick` takes less than a minute. |
| `halos bench tools [--quick]` | Measures how well the model calls tools, with [tool-eval-bench](https://github.com/SeraphimSerapis/tool-eval-bench), while the server runs. A full run is 69 scenarios, three times each, at the settings of the public leaderboard, and takes tens of minutes or more. `--quick` is 15 scenarios, one time. The report goes in `/srv/configs/bench/tools/`. |

### Your own NPU checkpoints (NPU edition)

| Command | What it does |
|---|---|
| `halos model pull <hf-repo> [--revision <rev>] [--as <name>] [--qad] [--detach]` | Downloads a checkpoint that Halogen's NPU runs (for example `LiquidAI/LFM3-1.7B`) into the correct folder. The download runs in the background (see `halos pulls`): Ctrl-C stops only the watching, and `--detach` returns at once. When you watch to the end, it offers to add the checkpoint to `HALOGEN_NPU_MODELS` and restart Halogen. `--qad` also downloads Liquid's own 4-bit file for an LFM3-1.7B, from the exact repository and commit that Halogen's image names. Halogen can then serve it as `<path>:qad`, the fastest form (since Halogen 0.20.6). The weights of this file are Liquid's, not those of a fine-tune. |
| `halos model list` | Shows your NPU checkpoints, and which of them are in use. |
| `halos model remove <name>` | Asks, then deletes one checkpoint. It refuses while the checkpoint is in `HALOGEN_NPU_MODELS`. |

### Your own Flash checkpoint

| Command | What it does |
|---|---|
| `halos flash pull <hf-repo>\|<listed name>\|27b\|35b-a3b [--revision <rev>] [--as <name>] [--file <checkpoint.hgn\|build.gguf>] [--keep-gguf] [--detach]` | Downloads a Flash checkpoint in Halogen's format, in the background while Halogen continues to serve (see `halos pulls`): Ctrl-C stops only the watching, and `--detach` returns at once. A name from `flash list --all` downloads that checkpoint from the repository, commit and file in halOS's list, into a folder of that name (it doesn't take `--revision`, `--as` or `--file`; see [Checkpoints that halOS knows](GUIDE.md#checkpoints-that-halos-knows)). It checks the checkpoint against the hashes from Hugging Face and with Halogen's `verify`. From a GGUF repository, it downloads one build, converts it one time into a `.hgn` with Halogen's `convert`, then deletes the GGUF (`--keep-gguf` keeps it). See [Pulling a GGUF](GUIDE.md#pulling-a-gguf). `--file <folder>/<checkpoint.hgn>` takes a checkpoint one folder down: that folder's `.hgn` files, its lookup table and `tokenizer/` (or `tokenizer-compat/`) are moved to where Halogen reads them. From a Loom repository (a `model.json` and no `.hgn`), it downloads the Loom program and the weights files that its `model.json.lock` pins, and checks each file against its hash (no `--file`; see [Loom programs](GUIDE.md#loom-programs)). `27b` in place of a repository downloads Peonist's Qwen3.8-27B (`peonist-ai/halogen-qwen3.8-27b-ht4`) as `qwen3.8-27b`, a smaller model for a machine short of memory (see [Qwen3.8-27B](GUIDE.md#qwen38-27b-when-memory-is-short)). `27b` downloads only the commit and the files that this release pins, and checks each file against the pinned sha256. It doesn't take `--revision`. `35b-a3b` does the same for Peonist's Qwen4-35B-A3B (`peonist-ai/halogen-qwen4-35b-a3b-ht4`) as `qwen4-35b-a3b`, with its lookup table and draft head (see [Qwen4-35B-A3B](GUIDE.md#qwen4-35b-a3b)). A checkpoint from another repository goes in the family that the model name in its file gives (see [Model families](GUIDE.md#model-families)). |
| `halos flash list [--all]` | Shows the checkpoints by model family (Qwen3.8-Flash-Next, Qwen4-35B-A3B, Qwen3.8-27B), and the Loom programs in a section of their own: Peonist's and third-party ones, who made each one, which one Halogen serves, and the model name that apps must use. Peonist's checkpoints that are not on disk are shown with the command that downloads them. `--all` also shows the third-party checkpoints in halOS's list that are not on disk. |
| `halos flash use <name>\|flash-next\|35b-a3b\|27b\|official\|auto --later` | Saves the choice for Halogen's next start, and does not restart Halogen or ask. A checkpoint from halOS's list can be chosen before it is downloaded (also after a download that stopped or failed): the next start downloads it first, before the official files, so Halogen is down for that download (follow it with `sudo halos fetch-logs`). A Flash-Next checkpoint that is not Peonist's needs the official files first, so it comes with the start after them. A gated one needs a Hugging Face token first (`sudo halos hf-token`). Until the checkpoint has passed Halogen's verify, Halogen serves the official checkpoint. If the download fails, the start continues and the next start tries again. When Halogen's first download has already started, the choice counts from the next restart. First-boot setup's model step uses this command. |
| `halos flash use <name>\|flash-next\|35b-a3b\|27b\|official\|auto [--yes]` | Asks, then switches Halogen to that checkpoint and restarts Halogen immediately (`--yes` skips the question). A family name chooses Peonist's checkpoint of that family: `flash-next` (the same as `official` and `halogen-qwen3.8-flash-next`, the name lists show for it), `35b-a3b` (`qwen4-35b-a3b`) or `27b` (`qwen3.8-27b`), after `flash pull`. A checkpoint from halOS's list that is not on disk is downloaded first, while Halogen continues to serve (one question covers the download and the switch; if the download fails, nothing changes). The command tells you the model name that apps must then use (see [Model families](GUIDE.md#model-families)). halOS always keeps the official checkpoint. `auto` (also when you never chose) goes by memory: under 100 GiB, Qwen3.8-27B (`qwen3.8-27b`, which the next start downloads), else the official checkpoint. See [Qwen3.8-27B](GUIDE.md#qwen38-27b-when-memory-is-short). |
| `halos flash drafter [<name>] [official\|official-r2\|off\|<file>] [--yes]` | Sets the draft head that your checkpoint uses. Without `<name>`, it sets the checkpoint that Halogen serves. `official` (the default) is Halogen's official draft head (`qwen38-flash-next-drafter-r2-ht4.hgn`), which the official checkpoint always uses. `official-r2` is the draft head of Halogen 0.20.6 (`qwen38-flash-next-drafter-r2.hgn`), if it is still in `/srv/models/flash/qwen3.8-flash-next`. `off` is the draft head inside the checkpoint. `<file>` is a draft head file that the checkpoint's repository supplies: `flash pull` downloads it, checks it against the repository's hash and shows its name. You can also give the name of a draft head file as `ls /srv/models/flash/qwen3.8-flash-next` or `ls /srv/models/flash/<name>` shows it, or its full path. The command does not accept other files, because Halogen's container sees only `/srv/models` and halOS uses only draft heads whose hash it checked. If a name does not match, the command shows the choices. The answers do not change, because the model checks each token that a draft head proposes. Only the speed changes, so compare `halos bench` with each setting. A checkpoint with a quality sidecar (`<checkpoint>.overlay.hgn`) keeps the sidecar. If Halogen serves the checkpoint, the command asks, then restarts Halogen. Without a setting, it shows the setting and the choices. A Qwen3.8-27B checkpoint takes no draft head file, and Halogen finds a Qwen4-35B-A3B checkpoint's own draft head beside it, so the command refuses both. |
| `halos flash verify <name>` | Runs Halogen's `verify` on the checkpoint again. For a Loom program, it checks each file against the hashes that `flash pull` recorded. |
| `halos flash check <name> [--yes]` | Compares the quality of the checkpoint with the official one (perplexity on a standard text). It stops Halogen during the check, then starts it again. Not for a Qwen3.8-27B checkpoint, which is a different model. |
| `halos flash convert-stop [<name>] [--yes]` | Deletes what a failed GGUF pull (`flash pull`) left in `/srv/models/flash/.convert/<name>`, after it asks. Without a name, it shows what stays on the disk. |
| `halos flash remove <name> [--yes]` | Deletes one of your checkpoints (not the one in use). |
| `halos pulls [--json]` | Shows the downloads that run now and those of the last day (`flash pull`, `model pull`, and the Settings screen's): job, kind, what, state (`running` with the size so far, `done`, `failed`, `stopped`), when it started. Each download is a service of the `halogen` user (`halos-pull-<job>.service`), so it continues when the command or the console ends. A machine restart stops it: start it again, and it continues with the files on the disk. |
| `halos pulls follow <job>` | Shows a download's output from its start and while it runs. Ctrl-C stops only the watching. |
| `halos pulls stop <job> [--yes]` | Stops a download, after it asks. What it downloaded is kept for the next try of the same download. |

Only one command at a time can work on a checkpoint. While one of `pull`, `convert-stop`, `verify`,
`check`, `use`, `drafter` and `remove` works on a name, a second command on the same name refuses with "Another
… is running". The same applies to `model pull`/`model remove` of the same model. After you
answer, `use` and `remove` check again that nothing changed in the meantime.

While a `flash check` measures, these commands refuse after you answer: a second check,
`flash use`, `start`, `restart` and the restart that `model pull` offers. They tell you, and change
nothing. Run them again when the check is complete. Commands on different checkpoints can run at
the same time.

### Preview models

See [Preview models](GUIDE.md#preview-models).

| Command | What it does |
|---|---|
| `halos preview [list]` | Shows the preview models in halOS's list: model, author, size, if it is on the disk, and which one Halogen serves. |
| `halos preview pull <name> [--detach]` | Downloads a preview's weights into `/srv/models/preview/<name>`, in the background while Halogen continues to serve (see `halos pulls`). It downloads only the commit and files in halOS's list and checks each file against the list's hash. It also downloads the preview's image. |
| `halos preview use <name> [--yes]` | Asks, then switches Halogen to the preview's image and weights and restarts Halogen. The weights must be on the disk (`preview pull` first). |
| `halos preview off [--yes]` | Asks, then switches Halogen back to its regular image and models and restarts Halogen. |
| `halos preview remove <name> [--yes]` | Deletes a preview's weights, after it asks. Not the one that Halogen serves. |

## halogen-enroll-tpm

`sudo halogen-enroll-tpm [device]` binds the encrypted disk to the TPM of this machine. Then the
disk unlocks automatically at boot. Run the command again after one of these changes: a BIOS
update, a Secure Boot change, or a firmware update of the Secure Boot lists (the dbx). They
change what the TPM checks, so the next boot asks for the passphrase one time. Keep the
passphrase: it is your recovery key.

The command refuses when Secure Boot is off. The TPM checks the Secure Boot state (PCR 7), and
with Secure Boot off that check does not stop a changed boot loader from getting the key.

When a tang server unlocks the disk with `--tpm and` or `--tpm off` (`halos tang-unlock`), the
command refuses: a TPM-only unlock would let the machine unlock away from your network. After a
BIOS or Secure Boot change, use `sudo halos tang-unlock renew` instead.

## halos: the console

`sudo halos console` shows the machine in one full-screen view. On the Settings screen you can
also change many settings: the console asks first, then `halosd` makes the change (see below).
Press `1` to `5` (or Tab) to go to a screen, and `q` to stop.

| Screen | What it shows | Keys |
|---|---|---|
| 1 Overview | Halogen: the service, the checkpoint that it serves, the model id, and live speed and requests (from the engine collector). The system: CPU, memory, GPU, GTT, temperatures, power, the NPU and the power profile. halOS: the release, the channel, what starts at the next boot and if updates must have halOS's key signature. The slots and KV pool panel (see below). Each mounted disk, with its device and file system. The newest log lines | The arrows and PgUp/PgDn scroll in a small window, `r` reads the state again |
| 2 Engine | Halogen's engine in the terminal. Live values, each with its last 4 minutes: speeds, busy slots, queue, the age of the oldest request, KV pool use, prompt-cache hits, draft acceptance, requests per minute and service time. The slots and KV pool panel. The prompt cache: entries, memory, the disk tier, hits, tokens saved, evictions. The NPU: each NPU model, and which ones are loaded now. The events: restarts, outages and status changes | The arrows and PgUp/PgDn scroll in a small window, `r` reads the state again |
| 3 Logs | The journal: Halogen and its download step, the front door (Caddy), the warnings of all services, or all lines. New lines show when they come | `s` and `S` change the source, the arrows and PgUp/PgDn scroll, End follows the new lines again |
| 4 Health | The history over 1 hour, 6 hours, 24 hours, 7 days or 30 days. This machine: CPU, memory, swap, disk read and write, network in and out, GPU use and memory, temperatures, GPU power and load. Halogen: speeds, requests a minute, busy slots, queue, KV pool use, prompt-cache hits, draft acceptance and time per request. Each chart shows the value now, the average and the peak. `t` goes to the selftest (`halos selftest`), with each line when it is done, and the full text of the line that you select | History: the left and right arrows change the span, `r` reads it again. Selftest: `r` runs it, `f` shows only warnings and failures. `t` changes between the two |
| 5 Settings | halOS's switches (channel, edition, power profile, HTTPS, fail2ban, SSH, disk unlock, UPS), Halogen's switches (API key, records, prompt cache, web search), the model (the Flash checkpoint, the draft heads, the NPU models and saved settings, as in `halos settings`) and every Halogen option: its value now, where the value comes from, the default, what it takes and the command that changes it. The UPS password is never shown | Enter changes the selected line: a list of choices, or a value that you type, checked as `halos settings` checks it. `?` shows help and examples for the line. A halOS switch: the console tells what the change does and asks, and Enter or `y` applies it. The model and Halogen's options: the changes wait. `S` shows all of them, and Enter saves them together and restarts Halogen one time (`n` saves without a restart). `x` removes the changes that wait. `R` restarts Halogen (it asks first). `c` shows only what `halogen.env` sets and the changes |

The slots and KV pool panel shows one cell for each slot (green when busy), the KV pool as a
grid of cells (blue: used; yellow: reserved for the requests that run now; grey: free), the
regions of the pool (green: a request writes in it; purple: a conversation keeps it between
turns) and the entries of the prompt cache. Halogen gives totals, not the place of each
request in the pool, so the grid shows how full the pool is, not a map.

The live numbers and the history of Halogen come from `halos-engine.service`, halOS's engine
collector. It is the only reader of Halogen's metrics (some of Halogen's speed numbers reset at
each read, so a second reader would make both wrong). It writes a snapshot every second to
`/run/halos-engine/` and saves the numbers every 10 seconds in
`/var/lib/private/halos-engine/`: each 10-second value for 2 days, the average of each minute and
the events (restarts, outages, status changes) for 30 days. It can reach only this machine and
opens no port. If it stops, the console says so. The
history of the machine comes from `halos-history.service`. It saves the numbers every
10 seconds in `/var/lib/private/halos-history/`: each 10-second value for 2 days, and the
average of each minute for 30 days (less than 10 MB in total). The service has no network and
can write only in that folder. You can use the console
over SSH too: `ssh -t <admin>@<machine> sudo halos console`.

### Read-only API and MCP server

`sudo halos api <what>` prints the console's facts as JSON, for scripts. It changes nothing.

| Command | What it prints |
|---|---|
| `sudo halos api status` | The release, the channel and the next boot; Halogen's service, checkpoint and model id; CPU, memory, GPU, temperatures, the power profile, the NPU and each mounted disk |
| `sudo halos api engine` | Halogen's live numbers from the engine collector (as the Engine screen) |
| `sudo halos api settings [<filter>]` | Each setting: its value, where the value comes from, the default, what it takes and the command that changes it |
| `sudo halos api history <1h\|6h\|24h\|7d\|30d> [<points>]` | The machine's saved numbers over the span, as averages (10 to 500 points, 120 if not given) |
| `sudo halos api logs <halogen\|front-door\|warnings\|everything> [<lines>]` | The newest journal lines of one source (at most 500) |
| `sudo halos api selftest` | Runs the selftest and prints each check |

`sudo halos mcp` gives the same six things to a coding agent, as an MCP server on standard input
and output. It has no tool that changes the machine. For now an agent reaches it over SSH. For
example, in a Claude Code `.mcp.json`:

```json
{"mcpServers": {"halos": {"command": "ssh", "args": ["-T", "admin@freyja.lan", "sudo", "halos", "mcp"]}}}
```

This needs `sudo` without a password for that one command, or an agent that can answer the
password question. The API and the MCP server never show the API key or the Hugging Face token.
They show only the UPS's address (not its password) and only the tang servers' addresses.

### On the machine's display

When you connect a display to the machine, it shows the console. There is no login prompt
on the first screen (tty1), and `q` does nothing: there is nothing behind the console. All
screens show, except the journal: it can hold the names and addresses of your clients. To
change a setting, or to see the journal, sign in: press `L`, then type the name and password
of an admin (an account in the `wheel` group, as for `sudo`). After three wrong tries the
console makes you wait before the next one, longer each time (up to a minute); no account is
locked. The sign-in stops when you press `L` again, after 5 minutes with no key, or after
15 minutes in all. If a change was chosen before the sign-in, the console asks about it again
after it. The selftest also runs only after a sign-in. Changes go through `halosd`, and its
journal records the name that signed in.

For now, Ctrl-Alt-F2 (to F6) still gives a normal login prompt, as a way back in while the
console is new. `halos-kiosk.service` runs the console on tty1.

#### First-boot setup on the display

If the installer did not make an admin account, it leaves the file `/var/lib/halos/first-admin`.
While this file is there and no admin account exists (no account other than `root` in the
`wheel` group), the display shows the setup screens instead of the console:

1. **Admin account**: a name and a password (typed twice). You cannot skip this step. After
   it, the new admin is signed in on the display.
2. **Disk recovery passphrase**: only while the encrypted disk has no passphrase, after a guided
   install (`halos disk-passphrase set`). You cannot skip this step.
3. **Boot menu password**: only on an encrypted disk. The password of the recovery boot
   (`halos recovery password`). It must not be the disk passphrase. We recommend it: without it,
   a person at the keyboard can edit a boot entry into a root shell.
4. **Host name**, 5. **Time zone**, 6. **Network (IPv4)**: as in the console's Settings.
7. **Model**: the model that Halogen serves. Choose with the up and down arrows: chosen by
   memory (the default), Qwen3.8 Flash-Next, Qwen4-35B-A3B or Qwen3.8-27B (Peonist's
   checkpoint of each family). The first download starts after setup and gets the model that you
   chose (`halos flash use <family> --later`). The Settings screen can change it later, also to
   the other checkpoints in halOS's list.

The last screen shows what setup did, and how to connect from your own computer: first the
`halos` client (`halos remote enroll <address>`, with a code from Settings, Remote access, Invite
a device), then SSH while it is on.

Esc skips the other steps; an unchanged value is not sent. Setup does not yet set other ways to
unlock the disk (SSH, tang), the Hugging Face token or HTTPS: for these, use `sudo halos setup`
over SSH. Setup removes `/var/lib/halos/first-admin` when it makes the account, so nobody at the
keyboard can make an admin later, also not if you remove all admin accounts. Until the last step,
setup keeps `/var/lib/halos/setup-resume`: if the machine stops during setup, the display shows
the remaining steps at the next start, after the admin signs in. Enter on the last screen removes
it. The guided installer writes `first-admin`, because it makes no account.

#### Accounts

An account is a user of the machine. halOS has two types:

| Type | Password | Signs in | Its devices (laptops, dashboards) |
|---|---|---|---|
| `admin` | Yes | On the display, and over SSH while SSH is on | Read and change |
| `read` | No | Never | Read only |

A `read` account is for a person who only looks, or for a dashboard that is always on, such as
Grafana. Its devices use a client certificate (see "Remote access from your laptop").

On the console, go to Settings, "Accounts". From a shell on the machine:

```
sudo halos accounts                         # the accounts, their type and their devices
sudo halos accounts add <name> admin|read   # a new account
sudo halos accounts password <name>         # an admin's password (asked two times, not shown)
sudo halos accounts read-only <name>        # an admin becomes a read account
sudo halos accounts remove <name>           # the account and all its devices
sudo halos accounts invite <account> <device>   # a one-time code for a device of the account
sudo halos accounts devices                 # the enrolled devices (JSON)
```

A new admin cannot sign in until you set its password. halOS changes only the accounts that it
can manage: users with an id from 1000 to 59999 in the `wheel` group (admins) or in the
`halos-read` group (read accounts). It does not touch `root`, `halogen` or other system users.
When you remove an admin or make it read-only, another admin with a password must remain. When
you remove an account, its devices stop at once, and its home folder goes too. When you make an
admin read-only, halOS locks its password, expires the account (so SSH keys also stop), removes
its shell and ends its open sessions. An admin who is signed in on the display and is removed or
made read-only cannot make more changes. A read-only account cannot become an admin: add a new
admin account. If you choose an account change on the display before you sign in, the console
does not offer it after the sign-in: open it again and type it yourself.

### halosd: how the console makes changes

The console sends each change to `halosd`, a root service. systemd starts it when the console
connects to `/run/halosd/api.sock` (only root can connect), and it stops after 10 minutes with
nothing to do. It does one change at a time, and only the changes in this list:

| Change | What it runs |
|---|---|
| Update channel | `halos switch <channel> --yes`: downloads the image, which starts at the next boot |
| Edition | `halos npu on\|off --yes`: the same, for the other edition |
| Power profile, fail2ban | `halos power <profile>`, `halos fail2ban on\|off` |
| Host name, time zone | `halos hostname <name>` (only on the machine, never from a laptop: halOS shows a full name as the API's address), `halos timezone <Area/City>` |
| Admin account (first-boot setup) | Makes the first admin account with `useradd` and `chpasswd` (the password goes on standard input). Only while `/var/lib/halos/first-admin` is there and no admin exists, and only from the display. It is the one change that needs no sign-in |
| End of first-boot setup | Removes `/var/lib/halos/setup-resume` (the last Enter of setup on the display) |
| Accounts | `account-add <name> admin\|read` (`useradd`), `account-password <name>` (`chpasswd`, the password on standard input; the journal does not record it), `account-role <name> read` (`gpasswd`, `usermod --lock`), `account-remove <name>` (its devices first, then `userdel`), `device-invite <account> <device>`. Only on the machine, never from a laptop |
| Boot menu password | `halos recovery password`, with the password on standard input. Only on the machine. The journal does not record the password |
| Disk recovery passphrase | `halos disk-passphrase set`, with the passphrase on standard input. Only on the machine, and only while the disk has no passphrase. The journal does not record the passphrase |
| Network (IPv4) | `halos network dhcp --yes` or `halos network static <address>/<prefix> <gateway> [<dns>,...] --yes`. Only on the machine (the display or `sudo halos do`), never from a laptop: a laptop that changes the address can lose its connection |
| HTTPS | `halos https off\|self-signed --yes`. For your own certificate or Let's Encrypt, use `sudo halos https` |
| API key, request records, prompt cache, web search | `halos api-key\|records\|cache on\|off --yes`, `halos web-search off\|bundled --yes`: each restarts a running Halogen. For your own SearXNG, use `sudo halos web-search external <url>` |
| The model and Halogen's options (`S` on the Settings screen) | `halos settings --apply`, with the changes on standard input: it writes `halogen.env` as the `halogen` user, only if the file did not change after the console read it, then sets the Flash checkpoint and the draft heads, writes or deletes saved settings, and restarts Halogen one time (if you chose that; a stopped Halogen starts). Only on the machine, never from a laptop. It sets only a checkpoint that is on the disk: the Settings screen downloads one first, in the background (the next line). The journal records the names of the changed settings, not their values |
| Downloads (the Settings screen's Flash checkpoint, NPU models and Downloads) | `halos flash pull <name\|repository> --detach` or `halos model pull <repository> --detach` (it only starts the download, which runs as a service of the `halogen` user: see `halos pulls`), and `halos pulls stop <job> --yes`. A laptop with the `read` role sees the list of downloads |
| One Halogen option | `set` and `unset` write one line in `halogen.env` in the same way (`sudo halos do set <option> <value>`). Halogen uses it after its next restart |
| Preview models | `halos preview use <name> --yes` (only weights that are on the disk and checked), `halos preview off --yes`, and `halos preview pull <name> --detach` (a download, as above). Each switch restarts Halogen |
| Restart Halogen | `halos restart` |

`halos do` and `halos remote` refuse the admin account, an account's password, the boot menu password and the disk
recovery passphrase: a password on a command line goes to the process list, sudo's journal line,
the shell history and the audit log. Use the display, or `sudo halos accounts password <name>`, `sudo halos recovery password` and
`sudo halos disk-passphrase set`.

SSH, the other disk unlocks and the UPS are not in the list: they need a key, a passphrase or a
password, so use their `halos` commands in a terminal. The journal records each change and who logged in to
ask for it: `sudo journalctl -u halosd`.

`halosd` makes a change only for a person who logged in: over SSH, at a login prompt, in the
recovery shell, or with the display's sign-in (`L`). This rule is for the record and against
mistakes. It does not stop a program that already runs as root: such a program can do the
change itself. The read actions do not need a login. The audit log also records each change, with
the name of the admin or the laptop: `sudo ausearch -m USER_CMD -i`. The commands that `halosd`
runs for an admin have that admin's audit login id, so `sudo ausearch -i -w -k halos` also
shows them under the admin's name.

`sudo halos do list` shows the list, and `sudo halos do <change> [<value>...]` sends one change
from a shell on the machine. It asks first, as the console does (`--yes` skips the question).
The read actions (`status`, `engine`, `settings`, `history <span>`, `logs <source>`,
`selftest`, `clients`, `accounts`) print JSON, as `halos api` does.

### Remote access from your laptop

A laptop that you enrol can read the machine and make the same changes as the console, over
the network, with no SSH. It connects to `halosd` on port 8733 with TLS, and both sides show a
certificate (mTLS). The machine makes its own certificate authority in `/var/lib/halos/api`
(only root can read it). Remote access is off until you invite the first laptop.

First put `halos` on the laptop. Get it from the
[releases page](https://github.com/n4berius/halos-flash/releases). Each release has `halos-client-<release>-linux-amd64.tar.gz`
(x86-64) and `halos-client-<release>-linux-arm64.tar.gz` (ARM64), with the file
`halos-client-<release>.sha256`. The program does not need root and has no other files. Do these
steps on the laptop:

```
sha256sum -c --ignore-missing halos-client-<release>.sha256
tar xzf halos-client-<release>-linux-amd64.tar.gz
install -D -m 0755 halos-client-<release>-linux-amd64/halos ~/.local/bin/halos
```

To check that the archive was built by halOS's release workflow from the commit that the
release's tag names (build provenance), use the GitHub CLI:

```
gh attestation verify halos-client-<release>-linux-amd64.tar.gz -R n4berius/halos-flash \
  --signer-workflow n4berius/halos-flash/.github/workflows/release.yml
```

Releases from before this change have no provenance.

On an ARM64 laptop, use the `arm64` files. Make sure that `~/.local/bin` is in your `PATH`. To
install it for all users of the laptop, use `sudo install -m 0755 <folder>/halos
/usr/local/bin/halos`. The download is a client-only build: it has `halos remote` and
`halos version` (the release it came from), but not the commands of the machine. The program is
for Linux only. Builds for macOS and Windows are not
available yet.

1. On the machine, invite the laptop for an account (see "Accounts"). On the console, go to
   Settings, "Remote access (devices)", "Invite a device", select the account and type a name
   for the laptop. From a shell: `sudo halos accounts invite <account> <name>`. The machine
   shows a one-time code. The code works once, for 15 minutes. Inviting turns remote access on.
2. On the laptop, run `halos remote enroll <machine's address>` and type the code when it asks
   (or give it on standard input: `printf '%s\n' <code> | halos remote enroll <address>`;
   `printf` is part of the shell, so `ps` does not show the code). The code is not
   an argument, so `ps` and the shell history do not show it. The laptop makes its
   own key, and the key does not leave the laptop. It keeps the certificate and the machine's
   authority in `~/.config/halos/hosts/<machine>`.
3. Use it: `halos remote <machine> status`, `halos remote <machine> list`,
   `halos remote <machine> power balanced`. A change asks first (`--yes` skips the question).

| Account | What the laptop can do |
|---|---|
| `admin` | Every read action and every change in the list above |
| `read` | The read actions only, but not `clients` and `accounts` |

The laptop does its changes as its account: the journal and the audit log show the account's
name. Its role follows the account at each request. When you make the admin read-only, its
laptops can only read; when you remove the account, its laptops stop. A laptop enrolled before
accounts (with `sudo halos do client-invite <name> admin|read`, which still works) belongs to no
account and keeps its own role.

Only the machine can invite a laptop, remove a laptop, or turn remote access on or off. To
remove a laptop: the console's "Remove a device", or `sudo halos do client-remove <name>`. Its
certificate stops at its next request. To turn remote access off: `sudo halos do remote off`.
The laptops stay enrolled, and `halosd` closes every connection on port 8733 before it reads
anything. A laptop's certificate lasts 397 days; then invite it again with a new code
(`halos remote enroll <address> --replace`).

Safety:

- `halosd` accepts connections only from private networks: 10/8, 172.16/12, 192.168/16,
  100.64/10 (Tailscale), link-local, fc00::/7 and localhost. The firewall service is
  `halos-api`.
- The code protects the enrolment from a device between the laptop and the machine. The laptop
  signs its request with the code, and the machine signs its answer with the code. A device
  that does not know the code cannot change either. Three wrong tries end the code.
- The code goes off the screen after 2 minutes, or when the display signs out. Do not let
  other persons see it. If you mistype it, `0`, `1` and `8` count as `O`, `I` and `B`.
- One selftest runs at a time, and at most 8 connections without a certificate.
- The laptop keeps its key in `~/.config/halos/hosts/<machine>/key.pem`. Anyone who copies
  this file can act as the laptop. Keep it out of backups that other persons can read.
- For now, `halos remote` runs on Linux. SSH (keys only) stays on until this works on your
  machine; then a later release turns SSH off.

### Recovery boot

The recovery boot is the way back in when nothing else works: you forgot the admin password,
lockdown is on and no laptop can connect, or the console does not start. It needs a person at
the machine's keyboard and screen.

```bash
sudo halos recovery              # status: is it set up?
sudo halos recovery password     # set the boot menu password and add the recovery entry
sudo halos recovery next-boot    # make the next boot a recovery boot, to try it
sudo halos recovery clear        # undo next-boot: the next boot is a normal one
sudo halos recovery off          # remove both (not while lockdown is on)
```

First-boot setup asks for the boot menu password on an encrypted disk. Use 8 to 64 letters, digits and the
symbols of a US keyboard, with no spaces: GRUB reads the keyboard as US English. The boot menu
password must be different from your other passwords: first-boot setup and `halos
recovery password` refuse the disk passphrase and the admin password.

To use it:

1. Restart the machine. The boot menu shows for 5 seconds. Press an arrow key to stop the
   countdown.
2. Select **halOS recovery: restart into a root shell on this screen**.
3. GRUB asks for a user name and a password. Type `root` and the boot menu password.
4. The machine restarts. The screen then shows a root shell, not the console. The shell stops
   after 15 minutes without a command, and the screen shows a new one (this clears the screen;
   it is not a lock). The audit log records what you do in it under the login id of root.
5. Repair what is necessary. For example, `halos do lockdown off`, `passwd <admin>` or
   `halos rollback`. Then `systemctl reboot`. The next boot is a normal boot.

A normal boot never asks for the password. GRUB asks for it only for the recovery entry, to
edit a boot entry, or for its command line. Older releases that are still on the disk also have
the recovery boot, if they have the `$halos_recovery` boot argument (releases from phase 5 on).

The password protects against a person at the keyboard. It does not protect against a person
who removes the disk, or who starts the machine from another drive: `/boot` is not encrypted.
Set a BIOS password and allow boot only from the internal disk too (INSTALL.md, section 8).

Nobody has used the boot menu entry on halOS hardware yet. The VM test makes a recovery boot
with `halos recovery next-boot`, which writes the same switch.

### Lockdown

Lockdown turns off SSH and the login prompts on the other screens (Ctrl-Alt-F2 to F6, and the
serial port). It also turns off the SSH sockets that systemd makes itself (a local socket and,
in a virtual machine, a VSOCK socket). Then the ways in are the console on the display (sign in with `L`), the enrolled
laptops and the recovery boot.

```bash
sudo halos do lockdown on
sudo halos do lockdown off
```

You can also use the console's Settings screen (group "Lockdown and recovery"). A laptop cannot
change lockdown: a stolen laptop certificate must not open SSH again.

- Lockdown needs the recovery boot. Without it, `lockdown on` stops with a message.
- Sessions that are open, over SSH or at a screen, stay open until they end. New logins are
  refused.
- Lockdown is off by default. It stays off until you have used remote access from a laptop on
  your machine. A later release makes it the default.
- The SSH unlock of the disk at boot (`halos ssh-unlock`) is not changed. It only asks for
  the disk passphrase.

## Files

| Path | What it holds |
|---|---|
| `/srv/configs/halogen.env` | Your Halogen settings |
| `/srv/configs/halogen.env.example` | The template of this release, with every option |
| `/srv/configs/api-key` | The API key |
| `/etc/halos/lockdown` | Present only while lockdown is on (`sudo halos do lockdown on`) |
| `/boot/grub2/user.cfg`, `/boot/grub2/custom.cfg` | The boot menu password (as a hash) and halOS's recovery entry (`sudo halos recovery password`) |
| `/etc/halos/api-key-off` | Present only while the API key is off (`sudo halos api-key off`) |
| `/etc/ups/upsmon.conf` | The UPS that this machine watches and the NUT server's monitor password (`halos ups on`). Only root and the NUT client can read it |
| `/srv/configs/bench/` | Benchmark reports (`tools/`: the tool-calling benchmark, with every conversation) |
| `/srv/models/.prompt-cache/` | Halogen's prompt cache on disk: conversation states, which only `halogen` can read |
| `/srv/configs/prompt-cache` | `off` after `halos cache off`. If not, the cache is on |
| `/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf` | `halos cache off` writes it, and `cache on` removes it. It mounts the cache folder read-only |
| `/srv/logs/halogen/` | Halogen's request records, when they are on |
| `/srv/configs/searxng/settings.yml` | SearXNG's settings, when web search uses SearXNG on this machine |
| `/etc/halos/web-search.env` | Which web search is on, and the address of your own SearXNG (root's, written by `halos web-search`) |
| `/srv/models/` | The models, and your own checkpoints |
| `/etc/pam.d/halos-console` | The password rules for the sign-in on the display (the system's own, through `system-auth`) |
| `/run/halosd/api.sock` | halosd's socket, for the console's changes (only root) |
| `/var/lib/private/halos-history/` | The history that the console shows: CPU, memory, disk, network and GPU numbers (`halos-history.service`) |
| `/etc/halos/https.env` | The HTTPS setting (only root can change it) |
| `/etc/halos/https/` | Your certificate and key, and the credential of the DNS provider for Let's Encrypt (only root) |
| `/srv/configs/hf-token` | Your Hugging Face token, if you saved one |
| `/run/halos/model-names` | The names of your checkpoints and models, for Tab completion (root writes it, the `wheel` group can read it) |
| `/srv/configs/flash-checkpoint` | The Flash checkpoint that `flash use` chose (`official`, `auto` or a name; no file is `auto`) |
| `/srv/configs/flash-drafter` | The draft head of each of your Flash checkpoints that does not use the official one (`flash drafter`), as `<name>=off`, `<name>=official-r2` or `<name>=<file>` |
| `/etc/halos/proxy.env` | Optional: more networks that can see the web search page (`HALOS_SEARCH_ALLOW`; the old name `HALOS_DASHBOARD_ALLOW` also works) |
| `/var/lib/halos/history` | What `halos history` shows |
| `/var/log/audit/` | The audit log (`sudo ausearch -i -k halos-config`; [the keys](GUIDE.md#logs-and-the-audit-trail)) |
