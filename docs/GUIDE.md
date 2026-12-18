# Running halOS

This guide tells you how to use a halOS machine after the installation: settings, updates, and
each feature, with the reasons for it. [INSTALL.md](../INSTALL.md) tells how to install. The
[command reference](CLI.md) lists every command and option. Halogen's
[official documentation](https://github.com/peonist-ai/halogen-flash-server/tree/main/docs) is the
reference for Halogen itself. If it disagrees with this guide about Halogen, follow Halogen's
documentation for your version.

- [Everyday commands](#everyday-commands)
- [Settings](#settings)
- [Where things are](#where-things-are)
- [Updates and rollback](#updates-and-rollback)
- [Power profile](#power-profile)
- [Tools on the machine](#tools-on-the-machine)
- Network: [the front door](#the-front-door), [the API key](#the-api-key), [HTTPS](#https),
  [Halogen's numbers](#halogens-numbers), [fail2ban](#fail2ban), [SSH logins with keys only](#ssh-logins-with-keys-only)
- Halogen: [measuring speed](#measuring-speed), [measuring tool calls](#measuring-tool-calls),
  [prompt cache on disk](#prompt-cache-on-disk), [request records](#request-records), [logs and the audit trail](#logs-and-the-audit-trail)
- Models: [your own NPU checkpoints](#your-own-npu-checkpoints),
  [your own Flash checkpoint](#your-own-flash-checkpoint)
- [Design choices](#design-choices)

## Everyday commands

Run the commands with `sudo`. `halos` and `halogen-enroll-tpm` complete with
Tab: commands, options, channels and the names of your own checkpoints. These names come from
`/run/halos/model-names`, which halOS updates every 30 seconds and after each pull or removal.
Only members of the `wheel` group (the administrators) can read it.

```bash
sudo halos setup          # first-boot questions: TPM unlock, HF token, settings, HTTPS (again any time)
sudo halos status       # service state
sudo halos fetch-logs   # first-boot download progress
sudo halos logs         # server and fetch logs; add a number for more lines
sudo halos doctor       # BIOS, kernel, NPU, clock and memlock checks
sudo halos restart      # after editing /srv/configs/halogen.env
sudo halos config       # show the settings in effect, and any set twice
sudo halos api-key      # print the API key
sudo halos hf-token     # save a Hugging Face token for faster model downloads
sudo halos selftest     # the hardware checklist; prints nothing private
sudo halos bench        # measure speed (--quick: under a minute); reports in /srv/configs/bench
sudo halos bench tools  # measure tool calls (--quick: 15 scenarios); reports in /srv/configs/bench/tools
sudo halos model list   # your own NPU checkpoints (NPU edition)
sudo halos flash list   # the official Flash checkpoint and your own; flash use switches
```

In a terminal, `logs` and `fetch-logs` show new lines until you push Ctrl+C. If you send their
output to `tail`, `grep` or a file, they print and stop.

The screen of the machine shows Halogen's state above the login prompt: downloading, starting, or
`ready` with the address. The SSH login message also shows it, with the release, the channel and
any staged update. The first time that Halogen answers after a boot, logged-in users get a
notice.

Clients use `http://<host>:8731/v1`, on IPv4 and IPv6, with `Authorization: Bearer <api-key>`.
With [HTTPS](#https) on, they use `https://`. [Connecting apps](CLIENTS.md) tells how to connect
Claude Code, Codex, Pi and other agents.

## Settings

`sudo halos settings` opens [the settings screen](#the-settings-screen). You can also edit
`/srv/configs/halogen.env` yourself. The file lists each option that halOS lets Halogen use, as a
comment. To use an option, remove the comment mark, set the value and apply it:

```bash
sudo nano /srv/configs/halogen.env
sudo halos restart
sudo halos config    # what is in effect, and the locked settings
```

Only the listed options get to Halogen. halOS ignores typing errors and locked settings, and
writes them to the log. So they cannot change the server or stop it. halOS reads the file as
plain settings and never runs it as a script. The locked values are in
`/usr/share/halogen/locked.env`, on the read-only OS. Upgrades keep your file exactly as it is.
To see what a newer Halogen added:

```bash
sudo halos options --new   # options your halogen.env doesn't mention yet, with what they do
sudo halos options         # every option: set, commented, or new
```

`/srv/configs/halogen.env.example` always has the full list for the release that you run. halOS
writes it again at each boot. Copy a line from it into `halogen.env`. Each release on GitHub
also has the list for each edition attached (`halos-flash-<version>-<edition>-halogen.env.example`).

For what each option does, see
[`docs/FLAGS.md`](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md).
You don't set the Flash checkpoint (`HALOGEN_CHECKPOINT`) in this file:
`sudo halos flash use` chooses it.

To change what is allowed or locked:

1. Edit `files/usr/share/halogen/locked.env` or `BLOCKED` in `scripts/gen-options.py`.
2. Run that script on the new `docs/FLAGS.md`.
3. Build the image again.

### The settings screen

`sudo halos settings` opens the console (`sudo halos console`) on its Settings screen. The
machine's display shows the same screen. Use it instead of editing `/srv/configs/halogen.env`.
Each line shows its value and its default. Press `?` on a line to open a help box with all the
information about the line and examples. Press any other key to close it. Press `q` to leave the
console.

The group "Halogen: model" has these items. Press Enter on an item to open its list:

- **Flash checkpoint.** The model on the GPU, by family (Qwen3.8-Flash-Next, Qwen4-35B-A3B,
  Qwen3.8-27B). In each family, the checkpoints are put under who made them: Peonist, the third
  parties that halOS knows (see [Checkpoints that halOS knows](#checkpoints-that-halos-knows)) and
  your own. Each line shows the status (`on disk`, `download`, `pulling`, `failed`), the size in
  GiB, the access (`open`, or `gated`: you need access on Hugging Face), the licence and what the
  checkpoint is. Under the list, the screen tells more about the selected checkpoint. Press Enter
  to choose a checkpoint that is on the disk. A checkpoint that did not pass Halogen's verify is
  shown, but you cannot choose it.

  Press Enter on a checkpoint with the status `download` to download it. The screen asks first.
  The download runs in the background (see [Downloads](#downloads)): Halogen continues to serve,
  and you can use the screen, leave it or sign out. The line shows `pulling` and the size so far.
  Press `x` on the line to stop the download. When the download is complete and halOS checked
  each file, the screen tells you. Then choose the checkpoint and save.
- **Draft heads.** For each of your own checkpoints: `official` (the default), `off`, or a draft
  head file that came with the checkpoint.
- **NPU models** (NPU edition). A checklist of Halogen's NPU models and your own checkpoints. Press
  Space to tick or untick a model. `on disk` shows the models that are downloaded. Halogen downloads
  the other ticked models before its next start. Press `d` to go back to the default list.
  `halogen-spotter-0.6b` is not in the list: only the agent guard uses it, and
  `HALOGEN_AGENT_GUARD` (`watch` or `hold`) adds it. The last line,
  **+ Download your own NPU checkpoint**, downloads a checkpoint from Hugging Face in the
  background (type the repository as `owner/name`). When it is complete, tick it in the list.
- **Saved settings.** Keep the settings under a name, and go back to them later. Saved settings
  hold the Flash checkpoint, the NPU models and the settings of `halogen.env` (not the draft
  heads). Press Enter on a name to put its settings on the screen, Enter on the last line to save
  the settings under a name, and `D` to delete a name. Loading replaces all the settings: a setting
  that the saved file does not name goes back to its default. The files are
  `/srv/configs/profiles/<name>.env` (64 KiB each; the screen shows the first 50 names).
- **Downloads.** The downloads that run now, and the downloads of the last day: how far each one
  is, or how it ended, with its last lines. Press `x` to stop a download.

Each Halogen option has a line too. Press Enter to change it: a list of values for a setting that
is on or off or that has a fixed set of values, or a value that you type. The screen checks a value
before it takes it, with the limits in
[Halogen's FLAGS.md](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md).

A change to the model or to a Halogen option waits. Press `S` to see all the changes that wait.
Press Enter to save them together and restart Halogen one time, or `n` to save them without a
restart. Press `x` to remove the changes that wait. halOS changes only the lines of `halogen.env`
that you change, and keeps your comments. If somebody else changes `halogen.env` while the screen
is open, your changes are not saved: press `r` to read the file again. On the display, a change
needs an admin's sign-in (`L`).

`sudo halos settings --editor` opens `halogen.env` in an editor instead.

### Downloads

A checkpoint download (`halos flash pull`, `halos model pull`, or Enter on the Settings screen)
runs in the background, as a service of the `halogen` user. Halogen continues to serve while it
runs. The command line shows the progress. Press Ctrl-C to stop watching: the download continues.
To start a download and not watch it, add `--detach`.

```bash
sudo halos flash pull 27b --detach   # start it and return at once
sudo halos pulls                     # the downloads now and of the last day
sudo halos pulls follow <job>        # watch one again (Ctrl-C stops watching)
sudo halos pulls stop <job>          # stop one; what it downloaded is kept for the next try
```

halOS checks each file of a download as before. A checkpoint is not used until you choose it.
halOS keeps an ended download in the list for one day. A restart of the machine clears the list
and stops a download that runs. Start it again: it continues with the files that are on the disk. A download stops after one
day.

## Where things are

| Location | Contents | How to change it |
|---|---|---|
| OS image | Kernel arguments, services, firewall, Halogen digest | Rebuild, then `bootc upgrade` |
| `/srv/configs` | `halogen.env` (yours), `halogen.env.example` (every option, written again at each boot), `api-key`, `flash-checkpoint` (the Flash checkpoint that Halogen serves) | Edit `halogen.env`. For `flash-checkpoint`, use `sudo halos flash use` |
| `/usr/share/halogen` | Locked settings and the list of allowed options | Rebuild only (read-only) |
| `/srv/models` | Flash weights and NPU models, about 130 GB (about 120 GB without the NPU), on their own volume | The first boot downloads them |
| `/srv/logs/halogen` | Halogen's request records, when they are on: only counts, unless you choose text | `sudo halos records` ([how](#request-records)) |
| `/srv/models/flash/qwen3.8-flash-next` | The official Flash checkpoint: the checkpoint, its lookup table, its draft head, the vision tower and the tokenizer, about 118 GB | The download at each start |
| `/srv/models/flash` | Your own Flash checkpoints, about 60 to 110 GB each | `sudo halos flash pull` ([how](#your-own-flash-checkpoint)) |
| BIOS | UMA frame buffer at its explicit minimum, not Auto; the newest firmware | Set it by hand |

The [command reference](CLI.md#files) lists every file that the commands write.

## Updates and rollback

Automatic updates are off, because a reboot stops inference and Halogen must load the models
again. `halos` controls the OS and Halogen. OS changes apply at the next
reboot, or immediately with `--reboot`. Each command asks before it changes something.
On the display, Settings > Updates does the same: update, restart the machine, and undo the
last update. A restart and an undo work only on the machine itself, not from a laptop:

```bash
sudo halos version            # release, edition, channel, Halogen version, staged update, rollback image
sudo halos switch stable      # follow a channel: alpha, stable, edge or kernel-next
sudo halos upgrade            # stage the newest release on your channel (--check only looks)
sudo halos rollback           # back to the previous image (--to 0.20.5 for an older one)
sudo halos reboot             # restart into the staged update or the rollback
sudo halos history            # every change made with halos
sudo halos npu off            # the no-NPU edition (faster prefill, IOMMU off); npu on goes back
```

A machine that you install from a release stays on that exact build, so an upgrade finds nothing
new. To get new releases, select a channel one time (`sudo halos switch alpha`, for example)
and reboot. Then `sudo halos upgrade` stages the newest release on that channel.

- Each channel also gets newer releases of the more stable channels. For example, `alpha` gets a
  stable release when it is newer than the newest alpha.
- There are no more beta or RC releases. A machine that follows `beta` or `rc` gets the stable
  releases.
- `halos` keeps your edition, and adds `-no-npu` for you.
- `sudo bootc status` shows the same data from bootc itself.
- If the GHCR package is private, the machine needs a read-only token in `/etc/ostree/auth.json`.
- [RELEASING.md](../RELEASING.md) defines the channels and the release names.

If you use `bootc` directly: a `bootc switch` to the name that the machine already follows does
nothing ("Image specification is unchanged"), even when that tag now points to a newer build. To
get the newest build of the current name, use `sudo bootc upgrade` (or `sudo halos upgrade`).

Machines from before `halosctl` (`v0.19.0-alpha.1` and older, also those on the old image name
`ghcr.io/n4berius/halogen-flash-bootc`, which gets no new builds) must switch one time by hand.
Run `sudo bootc switch ghcr.io/n4berius/halos-flash:alpha` (or `stable`; on the no-NPU
edition, add `-no-npu`). Files, settings and models do not change. Then use `halos`.

halOS keeps the NPU models in one folder, `/srv/models/npu/<model>`. It checks each file against
the record of the new version, so a new version downloads only the NPU files that changed. A
rollback to a version that also uses one folder downloads only the files that are different. A
rollback to an image from before the single folder (the 0.18.23 releases and earlier) downloads
all its NPU models again, about 15 GB.

The official Flash files are in `/srv/models/flash/qwen3.8-flash-next`. Before, they were at the
top of `/srv/models`. The first start after the update moves them into that folder. halOS does
not download or copy them, and does not check them again. An image from before this change looks
for the files at the top of `/srv/models`. Thus a rollback to such an image downloads them again,
about 118 GB. To prevent this, move the files back before you restart on the old image:

```
sudo runuser -u halogen -- sh -c 'cd /srv/models/flash/qwen3.8-flash-next && mv -n qwen38-* tokenizer /srv/models/ && rm -rf .cache && cd .. && rmdir qwen3.8-flash-next'
```

### Signed images

halOS signs every halOS image with its key. A machine accepts an update only when that signature
is correct. So nobody can give you a different image as a halOS image. `sudo halos
selftest` shows this check as `image-signatures`. Machines that you install from `v0.20.0-alpha.4`
or later do the check from the start.

Older installs turn the check on at their next `sudo halosctl upgrade`, after a reboot into
`v0.20.0-alpha.4` or later. `halosctl` tells you about the check and asks. Then it stages the newest
image of the name that the machine follows, with the check on. So the first upgrade to such a
release installs without the check, and the next upgrade turns it on. Each upgrade needs a reboot.

- Releases before `0.19.1-alpha.3` don't have the key signature. So `halos rollback --to`
  can't go back to them. `halos rollback` to the previous image on the disk still works.
- The rules are in `/etc/containers/policy.json`. halOS images need the halOS signature. The
  machine accepts images from other registries (Halogen's own, or containers that you run with
  podman) as before. If somebody changes or removes that file, `halos` refuses to switch. It
  tells you how to put back the halOS copy
  (`sudo cp /usr/etc/containers/policy.json /etc/containers/policy.json`).
- `halos` also refuses to switch if `/etc/pki/containers/halos-flash.pub` isn't the copy from
  the image.
- If you use `bootc switch` manually, add `--enforce-container-sigpolicy`. If you don't, the
  machine stops the check. `halos` always adds it. `sudo halos version` tells you if the
  machine checks updates. When it doesn't check them, the SSH login message also tells you.
- The `signature-files` line of the selftest compares the policy, the registry setting and the
  halOS public key with the copies of the image in `/usr/etc`. It also warns about a policy file
  in the home folder of root, because that file replaces the system file.
- If the name that you follow ever points back to an older build, `halos upgrade` tells you.
  It then does not reboot automatically, so you can examine the build first. (The other channels
  and the other edition have different build times, so `switch` and `npu` don't compare them.)

## Power profile

```bash
sudo halos power performance  # firmware power profile: low-power, balanced or performance (the default)
```

`power` applies immediately and needs no reboot. halOS sets `performance` at each boot, unless
you choose a different profile. Some machines come at `balanced`, which gives the chip less power.
Halogen's
[troubleshooting guide](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/troubleshooting.md)
measured its own numbers at about 85 W. It reports one owner's machine at about 70 W at
`balanced` against about 127 W at `performance`. On freyja, `performance` read prompts about 22%
faster. `balanced` and `low-power` make the machine cooler and quieter.

## Name, time zone and network

```bash
sudo halos hostname ai.example.lan                                # the machine's name
sudo halos timezone Europe/Berlin                                 # the time zone of the screen and the logs
sudo halos network static 192.168.1.20/24 192.168.1.1 192.168.1.1 # a fixed IPv4 address
sudo halos network dhcp                                           # the router gives the address again
```

You can also change these three settings on the console's Settings screen, in the group "This
machine". A new name changes the [address that halOS shows](#the-address-that-halos-shows) and the
HTTPS self-signed names within one minute. Apps that use the old name or address need the new one.

A network change can stop the connections to the machine for a short time. Then halOS checks that
the gateway answers. If it does not answer in 30 seconds, halOS puts back the settings from before.
halOS saves the new settings only after the gateway answers. The gateway must be in the same network
as the address. The name servers are IPv4 addresses. Without name servers, halOS keeps the IPv4
name servers that the port uses now. You can change the name and the network only at the machine
(the display, an SSH session or `sudo halos do`), not from a laptop. A laptop that changes the
address can lose its connection, and halOS shows a full host name as the address of the API. IPv6
stays automatic.

Some names are not accepted:

- The name of a server that halOS uses: the NUT server of the UPS, a tang server, or your own
  SearXNG. The first part counts too (`nas` when the NUT server is `nas.lan`). The machine
  answers for its own name, so it would then connect to itself.
- `wpad` and `isatap` (also as the first part). Other computers look for these names
  automatically, for proxy settings and for IPv6 tunnels.

Before a fixed address is used, NetworkManager checks for 3 seconds that no other device uses
it. If one does, the address is not used, so the gateway check fails and the settings from before
come back (after up to 30 seconds). After a restart, an address that another device uses stays
unused: the port then has no IPv4 address until you fix the conflict. The gateway check counts
only an answer that comes after the change.

## UPS: power cuts

halOS can watch a UPS that a NUT server on your network shares. NUT is Network UPS Tools. TrueNAS
and many other NAS systems have a NUT server. When the server says that the UPS battery is about
to run out, this machine powers off cleanly. Halogen stops first, so a power cut doesn't stop it
halfway. The UPS watch is off until you turn it on.

On TrueNAS, open the UPS service and do these steps:

1. Connect the UPS to TrueNAS with its USB cable, and start the UPS service.
2. Turn on **Remote Monitor**. Without it, the server accepts no other machine.
3. Note the **Identifier** (the name of the UPS, `ups` by default), the **Monitor User** and the
   **Monitor Password**.

Then, on this machine:

```bash
sudo halos ups on ups@truenas.lan        # <Identifier>@<NAS address>; it asks for the password
sudo halos ups on ups@truenas.lan --user upsmon   # if the Monitor User isn't upsmon
sudo halos ups                           # the state of the UPS: on mains or battery, charge, time left
sudo halos ups off
```

`ups on` asks the server for the UPS and logs in with the password before it saves something.
If one of them is wrong, nothing changes. The password can't have a space or any of `= # " \`, because
NUT can't send them. The password stays only in `/etc/ups/upsmon.conf`, which only root and the
NUT client can read. `ups off` removes it from the system that runs now. An older image that you
can roll back to keeps its own copy of `/etc`, with the settings it had.

This machine is a secondary of the NUT server: the server decides when its machines power off.
TrueNAS sends the order when the UPS reports a low battery, or when its own **Shutdown Timer**
ends. For a shorter wait on battery, set a shorter timer there. halOS never turns off the UPS
itself. The NUT client opens no port on this machine. It connects to the server on port 3493.

The NUT client can connect only to addresses on your local network: `10.0.0.0/8`,
`172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` (Tailscale), `fc00::/7`, link-local addresses
and this machine. A global IPv6 address is not on this list. If the server's name gives only
addresses that are not on the list, `ups on` can't connect and keeps your earlier settings. It
then shows these addresses. Use the server's private address, or add the address with a drop-in
file:

```bash
sudo mkdir -p /etc/systemd/system/nut-monitor.service.d
printf '[Service]\nIPAddressAllow=203.0.113.7\n' | sudo tee /etc/systemd/system/nut-monitor.service.d/50-server.conf
sudo systemctl daemon-reload
sudo systemctl restart nut-monitor
```

**Note:** After the power comes back, the machine starts again only if its firmware does so after a
power loss. Look for a setting such as "Restore on AC power loss" in the BIOS, and set it to
"Power on". The disk unlock then works as at every boot (TPM, tang server or SSH).

**Note:** NUT sends the password and the UPS state as plain text, as TrueNAS does by default. Use
it on your local network only. A machine that controls the NUT server, or the network between,
can read the password and can power this machine off.

With `--yes`, `ups on` reads the password from standard input. Give it from a file
(`< password-file`), not with `echo`, which keeps it in your shell history.

`sudo halos selftest` shows the UPS on three lines:

- `ups`: the state of the UPS. WARN when the UPS is on battery or the server doesn't answer.
- `ups-login`: the NUT client is logged in on the server. Only a logged-in client gets the order to
  power off. WARN when the login fails (for example, a changed password) or the client has no
  connection. If a router or VPN changes the addresses between the two machines (NAT), the
  server shows a different address, and this line can WARN although the login is correct.
- `ups-filter`: the address limit above is active.
- `ups-restarts` (only when it occurs): the NUT client stopped and started again. Find the cause
  before a power cut does.
- `irqbalance`: the service that moves interrupts between the CPUs runs. The line gives the
  number of interrupts it moves and the number that the kernel places itself (irqbalance does
  not touch these). WARN when it stops, or when it cannot move an interrupt.

halOS doesn't set up TLS to the NUT server, because TrueNAS doesn't offer TLS for its NUT server.

## Tools on the machine

The OS is small, but it includes these tools for maintenance:

| Command | What it's for |
|---|---|
| `sudo halos console` | halOS's own view of the machine: Halogen, the system, the release, the disks, the journal and the selftest in one screen ([CLI.md](CLI.md#halos-the-console)) |
| `halos remote` (on your laptop) | Reads the machine and makes the console's changes over the network, with no SSH, after you enrol the laptop with a one-time code ([CLI.md](CLI.md#remote-access-from-your-laptop)) |
| `halos recovery`, `halos do lockdown` | The boot menu password and the recovery boot (a root shell at the screen when nothing else works), and lockdown: SSH and the other login prompts off ([CLI.md](CLI.md#recovery-boot)) |
| `lspci`, `lsusb` | Show the hardware |
| `nvme list`, `sudo nvme smart-log /dev/nvme0` | Disk health |
| `fwupdmgr` | Firmware updates from the vendor, if the board supports them |

Firmware updates use [fwupd](https://fwupd.org/). To find updates, run
`sudo fwupdmgr refresh && sudo fwupdmgr get-updates`. To apply them, run
`sudo fwupdmgr update`. A BIOS update reboots the machine. This stops Halogen until the machine
starts again.

fwupd can also update the Secure Boot revocation list (dbx), the list of start-up programs that
the firmware must refuse. The TPM unlock of the disk is tied to the Secure Boot settings. So after
a dbx update, the next boot asks for the disk passphrase (at the screen, or over SSH if you set
that up). Have the passphrase ready. When the machine is up, run `sudo halogen-enroll-tpm`, so
that the machine unlocks automatically again. Without TPM unlock, nothing changes at boot.

## The front door

[Caddy](https://caddyserver.com) (`halos-proxy.service`) answers the network on two ports:
**8731** for the API of Halogen and **8730** for the page of [web search](#web-search). Halogen
listens only on this machine (`127.0.0.1:18731`), and so does web search (`127.0.0.1:18730`). So every connection from another
computer goes through Caddy, over plain HTTP or [HTTPS](#https).

- Caddy sends replies on as Halogen sends them. It adds no buffer.
- While Halogen starts, downloads or is stopped, the API answers `503` with a short note (JSON, as
  Halogen's own errors are). It doesn't refuse the connection.
- Caddy writes one line for each API request to the journal (`sudo journalctl -u halos-proxy`):
  the time, the address of the client, the path and the status. It writes no request headers and
  no query string. So the API key never goes into the journal, however an app sends it.
- Caddy runs as its own user, with no access to your files and with no admin interface.
  `sudo halos selftest` checks that Caddy answers (`proxy`). Its other API checks and
  `halos bench` talk to Halogen directly, so their numbers are Halogen's own.
- Halogen's own [docs](https://github.com/peonist-ai/halogen-flash-server/tree/main/docs) show no
  setting that depends on the address of the client. So Halogen works the same behind Caddy.
- Halogen's container can't open connections out (#120).
- The front door refuses a request if its first line and headers together are larger than 32 KB
  (431 over HTTP/1.1, a protocol error over HTTP/2). No app comes near that limit. The limit keeps
  each request on a single log line, so no request gets past the [fail2ban](#fail2ban) count.

## The API key

By default, every request to Halogen's API on port 8731 must include the API key. halOS makes the
key at the first boot. Halogen's `/health` page stays open without the key.

If you trust every device that can reach port 8731, you can turn the key off:

```bash
sudo halos api-key status   # on or off
sudo halos api-key off      # asks first, then restarts Halogen
sudo halos api-key on       # the same key as before
```

**Warning:** Do not turn the key off on a network that you do not control. Without the key,
anybody who can reach port 8731 can use Halogen. They can send prompts, read the replies and fill
its memory, and HTTPS does not stop them.

The firewall lets every address reach port 8731. This includes global IPv6 addresses, Tailscale
and port forwards on your router. A home network with IPv6 can be reachable from the internet.

- The key stays in `/srv/configs/api-key`. When you turn it on again, apps use the same key.
- Apps that send the key are expected to work while it is off: Halogen's documentation says
  that without a key it checks no key. This is not confirmed on the test machine yet.
- The engine collector, `sudo halos bench` and the selftest work in both states.
- fail2ban gives no protection to the API while the key is off. It counts wrong keys, and no
  request has a wrong key.
- While the key is off, anybody can read Halogen's `/metrics`. Each read resets two values that
  the console shows (see [Halogen's numbers](#halogens-numbers)).
- You can't turn the key off while [web search](#web-search) is on, and you can't turn web search on
  while the key is off. The search container can reach Halogen's API directly, without the front
  door, so the key must stop it. If the file `/etc/halos/api-key-off` is there while web search is
  on, Halogen still asks for the key, and the selftest shows WARN.
- `sudo halos selftest` shows `api-key`. It sends a request without the key. While the key is
  on, it shows FAIL if Halogen answers the request, and WARN for an unexpected answer.
- The setting is the file `/etc/halos/api-key-off`, which only root can write. A rollback to a
  release from before this switch turns the key on again. The file stays, so the next upgrade
  turns the key off again. To keep the key on, run `sudo halos api-key on` after the upgrade.

The API key has 64 random characters, so nobody can guess it.

### Web pages that call the API (CORS)

A web page in a browser can call Halogen's API only when Halogen allows the page's address
(origin). By default Halogen allows no page. Since Halogen 0.23.3 you can set
`HALOGEN_CORS_ALLOW_ORIGINS` in the console's Settings to a list of origins, for example
`https://app.example.com,http://localhost:5173` ([Halogen's FLAGS.md](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md)).

- Give only the pages that you use. While the API key is on, a page must also send the key.
  While the key is off, every page on a listed origin can use Halogen in your browser.
- Use `https://` origins. Other computers on the network path can change an `http://` page,
  except on `localhost`.
- A browser does not let an `https://` page call `http://` addresses. For such a page, turn on
  [HTTPS](#https) first.
- `*` allows every web page. Halogen refuses `*` without an API key, so while the key is off halOS
  does not give `*` to Halogen, and the log shows `ignored HALOGEN_CORS_ALLOW_ORIGINS`.
- `HALOGEN_CORS_ALLOW_HEADERS` replaces Halogen's list of the request headers that a page can
  send. Usually you do not need it.

## HTTPS

Plain HTTP sends prompts, replies and the API key across your network without encryption. HTTPS
encrypts them. On a new install, `sudo halos setup` offers HTTPS with the halOS authority
(Enter: yes). Machines that upgrade stay on HTTP until you turn it on, so no app stops working
unexpectedly.

```bash
sudo halos https                        # the state, and what apps use
sudo halos https self-signed            # on, with halOS's own authority
sudo halos https custom cert.pem key.pem   # on, with your certificate (PEM, key without a passphrase)
sudo halos https letsencrypt cloudflare halos.example.com   # on, with Let's Encrypt (see below)
sudo halos https off                    # back to plain HTTP
```

With HTTPS on, both ports use it. Apps use `https://<address>:8731/v1`. On each port, Caddy redirects a plain `http://` request to `https://`.
Apps that send the key over `http://` still send it one time before they follow the redirect.
So change their address to `https://`.

If Caddy doesn't answer with a new setting, `halos` puts back the previous setting, including
the certificate. The halOS tools (`halos bench`, the API checks of the selftest, the check of
the login line) connect to Halogen directly on the machine, so they work the same in each mode.
halOS releases before `v0.20.1-alpha.3` have no HTTPS and no Caddy. After `sudo halos rollback`
to one of them, the API uses plain HTTP again.

### Self-signed

`self-signed` makes the halOS certificate authority (Caddy's, which the machine keeps). It also
makes a certificate for each name and address of this machine: `localhost`, its host name, the
`.local` name, the host name with the domain from DHCP (see [The address that halOS shows](#the-address-that-halos-shows)) and
every address that it has, including Tailscale's. Apps and browsers must trust
the authority one time:

```bash
sudo halos https ca > halos-ca.crt
```

Give `halos-ca.crt` to each app that connects to the machine. [Connecting apps](CLIENTS.md)
shows the CA setting of each coding agent. Do not add the file to the trusted certificates of
your whole computer. An authority that the full system trusts can vouch for any website. So
anyone who stole it from this machine could act as any site on that computer.

- For a browser (the web search page), it is sufficient to accept the warning one time for
  `https://<address>:8730`.
- `sudo halos https` shows the fingerprint of the authority. Compare it with the file that you
  copied.
- For other names (for example, a DNS name that you gave the machine), add them to the command:
  `sudo halos https self-signed freyja.example`.
- If the address of the machine changes, `sudo systemctl restart halos-proxy` adds it. Until then,
  the selftest warns.

### Your own certificate

Your certificate must name the address that apps use (usually a DNS name). halOS checks that the
key belongs to the certificate and that the certificate is not expired. It shows you whose
certificate it is, and asks before it uses it. It keeps both files in `/etc/halos/https/` (root
only, with the previous pair). `sudo halos selftest` warns 2 weeks before the certificate
ends. To renew, run `https custom` again with the new files.

### Let's Encrypt

Let's Encrypt gives certificates that every app and browser already trusts, and renews them
automatically. It needs a public DNS name that you own (for example `halos.example.com`). Caddy
opens nothing to the internet: it proves that the name is yours with a temporary TXT record. It
writes this record through the API of your DNS provider (the DNS-01 challenge). The only
requirement is that the name points to this machine. A private address such as `192.168.1.20` is
fine.

Some home routers block public names that point to private addresses ("DNS rebinding
protection"). If the name doesn't resolve on your network, allow the name in the router.

1. Make an API credential at your DNS provider. Let it change the zone of that name and nothing
   more. A credential that can change the DNS of your main domain is valuable to an attacker who
   gets into the machine. A domain (or a DuckDNS name) that you use only for halOS decreases that
   risk:

   | Provider | What `halos` asks for | Where |
   |---|---|---|
   | `cloudflare` | `api_token` | My Profile > API Tokens > Create Token, template "Edit zone DNS", for that zone only |
   | `duckdns` | `api_token` | The token at the top of duckdns.org after you sign in. The name is `<yours>.duckdns.org` |
   | `porkbun` | `api_key`, `api_secret_key` | Account > API Access. Then turn on "API Access" on the domain itself |
   | `namecheap` | `api_key`, `user`, `client_ip` | Profile > Tools > Business & Dev Tools > API Access. Add the public IPv4 address of this network to its allowed list. Give the same address as `client_ip` |

   **Warning:** For Namecheap, write down your records first, or use a domain (or a DuckDNS name)
   only for this. The Namecheap API can only replace the full list of records of a domain. So
   each certificate writes the list again.

2. Try it against the test service of Let's Encrypt. Its limits are generous. (Apps don't trust
   its certificates, so they will still warn.)

   ```bash
   sudo halos https letsencrypt cloudflare halos.example.com --staging
   ```

   `halos` asks for the credential (it doesn't show it while you type). Then it waits for the
   certificate, usually less than a minute. If no certificate comes in 5 minutes, it shows the
   answer from Let's Encrypt and puts back the previous setting.

3. Do it for real. `halos` offers to use the credential that you gave again:

   ```bash
   sudo halos https letsencrypt cloudflare halos.example.com --email you@example.com
   ```

   `--email` is optional. Let's Encrypt uses it only for important notices about your account.

Apps then use `https://halos.example.com:8731/v1`. The names and addresses of this machine keep the halOS authority
(as with self-signed). So apps that connect by address continue to work after they trust it.
Certificates are public: every name that you certify shows in the
[Certificate Transparency](https://certificate.transparency.dev/) logs, which anyone can search.
So don't use a name that you want to keep private.

halOS keeps the credential in `/etc/halos/https/dns/`, and only root can read it. Caddy gets it
from systemd each time it starts, read-only and in memory. Caddy loses it when it stops. The
credential never shows in a command line, the settings file or the journal. halOS removes it from
the error messages of DuckDNS and Namecheap. It also refuses a Cloudflare token with a shape that
Caddy's plugin would print back.

`sudo halos selftest` checks the certificate as an app would. It warns 10 days before the
certificate ends, because then the renewal has failed.

To give a new credential, run the same command, and answer no when it offers the old one. When the
new setting works, halOS deletes the old credential. Also revoke the old credential at the
provider. If the name already has a valid certificate, Caddy keeps it and first uses a new
credential at the next renewal (Caddy renews about a month before the end). The selftest warns if
that renewal fails. When you no longer use Let's Encrypt, `sudo halos https forget-dns` deletes
the saved credential and restarts Caddy.

Without a terminal, `--yes` reads the credential as `field=value` lines on standard input. Put the
lines in a file that only you can read. Never put them in the command itself, because the shell
history keeps the command. Delete the file after use:

```bash
sudo halos https letsencrypt cloudflare halos.example.com --yes < cloudflare.txt   # api_token=...
```

## Halogen's numbers

`sudo halos console` shows Halogen's live numbers (the Engine screen) and their history over
30 days (the Health screen). `sudo halos api engine` prints the same numbers as JSON. The numbers
are:

- If Halogen is up, and why it is slow when it is
- Generation and prefill speed
- Busy slots and queued requests
- The KV pool, the prompt cache and the NPU
- Restarts, outages and status changes

They come from `halos-engine.service`, halOS's engine collector. Before December 2026 they came
from a web page on port 8732 ([halogen-dashboard](https://github.com/Quat3rnion/halogen-dashboard)
by Quaternion). That page is gone, and port 8732 is closed. The collector uses the same rules as
that dashboard's collector (a port to Go). On a machine that had the dashboard, its old history
(up to about 430 MB) stays until you delete it:
`sudo rm -rf /var/lib/private/halos-dashboard /var/lib/halos-dashboard`.

- **No port.** The collector reads Halogen on this machine and opens no port. It can't reach other
  computers. `sudo halos selftest` checks that this address filter is really active.
- **Its own user.** It runs as its own user, with no access to Halogen's files, models or tokens.
  It gets only the API key, which it reads at its start.
- **The API key stays out of crash reports.** The collector blocks memory dumps. So if it
  crashes, the key doesn't go to the disk or into the system log. The selftest checks this too.
- **Small.** It reads Halogen one time each second and uses at most 64 MB of memory. It saves a
  row every 10 seconds in `/var/lib/private/halos-engine/` (kept 2 days), the average of each
  minute and the events for 30 days.
- **Only one reader of `/metrics`.** Each time something reads `/metrics`, Halogen resets two of
  its speed values. So the collector must be the only reader. Don't point Prometheus or a script
  at the `/metrics` of Halogen. A way to send these numbers to Grafana is planned.
- If you change the API key in `/srv/configs/api-key`, restart the collector:
  `sudo systemctl restart halos-engine`.

### The address that halOS shows

The address that halOS shows (in the SSH login message and in `halos`) is the first of these:

1. The Let's Encrypt name, when you use [Let's Encrypt](#lets-encrypt).
2. The host name, when it has a domain (`freyja.example.com`).
3. The host name and the domain that your DHCP server gives (`freyja.lan`).
4. The first IPv4 address of this machine.

halOS uses a name (2 or 3) only when your DNS server gives the address of this machine for it.
halOS asks only DNS. The answers of this machine itself and of other devices on the network do
not count.

halOS does not use LLMNR or mDNS to find other machines. Give the NUT server, the tang servers
and your own SearXNG by a name that your DNS knows (for example `nas.lan`), or by their address.
A one-part name (`nas`) that only Windows-style name lookup found before does not work any more.

## Web search

Halogen can search the web for a model that asks for it. Claude Code's WebSearch tool uses this
(the `web_search` tool of `/v1/messages`). Web search is off by default. You can turn it on in
two ways:

- **SearXNG on this machine.** halOS runs [SearXNG](https://github.com/searxng/searxng), a
  metasearch engine, in a container of its own. SearXNG sends the searches to public search
  engines and gives the results to Halogen.
- **Your own SearXNG.** Halogen uses a SearXNG server that you already have, for example on
  your NAS or in Kubernetes. Halogen's searches then go only to that server.

Halogen's container has no connection out of the machine (see [Design choices](#design-choices)),
and web search doesn't change that. Halogen gets one more private network, `halos-search`. Only
the search container is on that network with Halogen. With your own SearXNG, the search
container is a small relay: it sends Halogen's requests to your server's address, and to no
other address. So Halogen still can't connect to the internet or to your network.

The search container is also kept apart from the rest of the machine:

- Its network to the internet has no path to Podman's other networks.
- It has no IPv6 on its links.
- No user ID in the container is the `halogen` user's, which owns the API key and your Hugging Face
  token.
- Web search works only while the [API key](#the-api-key) is on, because the search container can
  reach Halogen's API directly.

halOS pins SearXNG's image by its digest. A weekly check proposes each new SearXNG release as an
update to halOS, so SearXNG's fixes come with halOS's updates. The check takes a release only when
both of SearXNG's registries (Docker Hub and ghcr.io) have the same image, and its commit is in
SearXNG's own code on GitHub.

**Note:** Halogen's model writes the search queries from the conversation. So text from the
conversation can leave the machine in a query: to public search engines with SearXNG on this
machine, or to your own server. Text in a document or a search result can also tell the model
what to search for. Turn on web search only if that is acceptable for what you send to Halogen.

To use SearXNG on this machine:

1. Run this command:

   ```bash
   sudo halos web-search bundled
   ```

   The first start downloads SearXNG's image (about 100 MB). Then Halogen restarts.
2. Look at the result:

   ```bash
   sudo halos web-search
   ```

To use your own SearXNG, give its address, with `http://` or `https://`:

```bash
sudo halos web-search external https://search.example.com
```

Before it changes something, halOS sends one search to that address and asks for JSON, as
Halogen will. If the server doesn't answer in JSON, halOS changes nothing. Then add `json` to
`search: formats:` in that server's `settings.yml`. If the server uses SearXNG's bot limiter,
let this machine's address through. The relay can't find `.local` names: give an IP address or
a DNS name. The relay uses IPv4 only, so give an IPv4 address or a name with an IPv4 address.

`sudo halos web-search off` turns web search off again. Halogen restarts.

**Warning:** Turn web search off before you go back to a halOS image from before web search
(`sudo halos rollback`). That image can't start Halogen while web search is on, and its
`halogenctl` can't turn it off. If you forgot, remove the file
`/etc/containers/systemd/users/970/halogen.container.d/30-web-search.conf` and run
`sudo halos restart`.

**SearXNG's page.** With SearXNG on this machine, its page is on port 8730:
`https://<this machine's address>:8730` (`http://` with [HTTPS](#https) off). Use it to try a
search and to set your own preferences, which your browser keeps. The page has no login, and
only this machine and private networks get an answer: 10.x, 172.16-31.x, 192.168.x, link-local,
and 100.64.0.0 to 100.127.255.255 (Tailscale, and also the shared addresses of some internet
providers), on IPv4. If your network uses other addresses, add your ranges to
`/etc/halos/proxy.env` as `HALOS_SEARCH_ALLOW=<range> <range>` (the old name
`HALOS_DASHBOARD_ALLOW` also works), run `sudo systemctl restart halos-proxy` and check it with
`sudo systemctl status halos-proxy`. A mistyped range stops Caddy, and with it the API, until you
correct it. When web search is off, port 8730 only says that it's off. With your own SearXNG, port 8730
passes only searches to it: open that server's page on the server itself. The front door keeps no log of
what you search on that port. SearXNG's own messages in halogen's journal can still show a query,
for example when a search engine fails.

**SearXNG's settings.** halOS makes `/srv/configs/searxng/settings.yml` at SearXNG's first start,
with a secret of its own, and never changes it after that. halOS's settings turn on the JSON
answers that Halogen needs, and turn off SearXNG's bot limiter and image proxy. To change the
settings:

1. Run `sudo halos web-search edit`. The file opens in an editor.
2. Save the file and close the editor. SearXNG restarts with the new settings.

All SearXNG settings are in [SearXNG's documentation](https://docs.searxng.org/admin/settings/).
If you change the file in another way, run `sudo halos web-search restart`.

Some facts about web search:

- SearXNG runs as its own user in its container, without capabilities, on a read-only image. It
  can use at most 768 MB of memory and two CPU cores, so it can't take much from Halogen.
- SearXNG's image comes from the SearXNG project, at the exact version that halOS names
  (`SEARXNG_IMAGE` in `/usr/share/halogen/release.env`). A halOS update can name a newer
  version. SearXNG then downloads again at its next start.
- What a web page says can try to give the model instructions. Treat search results as you treat
  any text from the internet.
- `sudo halos selftest` checks that the search answers, also from Halogen's container
  (the `web-search` line).

## fail2ban

halOS runs [fail2ban](https://github.com/fail2ban/fail2ban). It looks for an address that fails
again and again. Then it tells the firewall to shut out that address for some time:

| Watches | Shut out after | For |
|---|---|---|
| SSH logins | 5 failures within 10 minutes | 10 minutes |
| Halogen's API on port 8731: a missing or wrong API key | 10 within 10 minutes | 10 minutes |

```bash
sudo halos fail2ban                       # state, and who is shut out now
sudo halos fail2ban unban 203.0.113.9     # let an address back in at once
sudo halos fail2ban off                   # turn it off (on again: fail2ban on)
```

- **This machine and private networks are never shut out**: home and office address ranges, and
  Tailscale's. Without this rule, an app on your network with an old API key would lock out its
  full computer, and the server would look down. So fail2ban protects against the internet, when
  the internet can get to the machine. It doesn't stop a device on your own network that guesses
  keys.
- To change that list or the numbers, put your own lines in
  `/etc/fail2ban/jail.d/90-local.local`. Don't put them in the halOS file `50-halos.conf`, because
  updates replace that file. Then run `sudo systemctl reload fail2ban`. For example, to exempt
  only this machine:

  ```ini
  [DEFAULT]
  ignoreip = 127.0.0.0/8 ::1
  ```
- It can't protect the [SSH unlock at boot](../INSTALL.md#unlock-over-ssh-at-boot): fail2ban
  starts only after the disk is unlocked.
- Its own messages (who was shut out and let back in) are in the journal:
  `sudo journalctl -u fail2ban`.
- A ban is complete: it also cuts the connections that the address already had open. fail2ban
  keeps the bans in its own firewall table, next to the firewalld rules. After the first ban,
  `sudo nft list table inet f2b-table` shows this table. `sudo firewall-cmd --reload` doesn't
  change the bans.
- The halOS firewall lets through only the ports that firewalld opens itself. It blocks ports that
  a container started with `sudo podman run -p …` publishes. So such a container may refuse to
  start ("Port forwarding not possible as firewalld StrictForwardPorts enabled"). Run your own
  containers without `sudo` (rootless, as Halogen runs). If you need a rootful container, set
  `StrictForwardPorts=no` in `/etc/firewalld/firewalld.conf` and run
  `sudo systemctl restart firewalld`.

What it can't do:

- **Several people behind one address are shut out together.** In an office, on a mobile network
  or on a VPN, other people use the same public address. Any of them can get that address shut out
  for 10 minutes with a few wrong keys. SSH stays open when the API is shut (and the reverse). So
  `sudo halos fail2ban unban <address>` is always available.
- **A proxy or tunnel in front hides the real addresses.** With a reverse proxy on another
  machine, every client has the address of the proxy. Then one bad client shuts out all of them.
  With a tunnel that ends on this machine (cloudflared and similar tools), every client is this
  machine. This machine is never shut out, so fail2ban does nothing for the API.
- **fail2ban counts IPv6 per address,** and one network has many addresses. So fail2ban doesn't
  slow a determined sender.

Nobody can guess the API key, with or without fail2ban. For the API, fail2ban decreases the junk
requests that get to Halogen. For SSH, it decreases the noise.

## SSH logins with keys only

After your account can log in over SSH with a key, you can turn off passwords for SSH logins. Then
nobody on the network can try to guess a password:

```bash
sudo halos ssh-passwords off
```

The command refuses while your account has no key in `~/.ssh/authorized_keys` that sshd would
accept. (Add one from your computer with `ssh-copy-id`.) Before the command applies the setting, it
checks that sshd will really use it. The screen of the machine still accepts the password.
`sudo halos ssh-passwords on` allows passwords again. `sudo halos setup` also offers this,
with no as the default.

Root never logs in over SSH, with a password or a key, even if the installer allowed it. Log in as
your admin user and use `sudo`.

## Measuring speed

```bash
sudo halos bench            # a few minutes
sudo halos bench --quick    # under a minute: one prompt length, one pass
```

It measures the running server with Halogen's own
[`sweep` tool](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/performance.md#served-throughput-end-to-end-over-http).
Halogen's published numbers come from this tool, so you can compare your numbers with them. It
needs no restart, but other requests are slower while it runs. It measures:

- **Reading the prompt** (prefill, `pp` in Halogen's docs): how fast Halogen reads a prompt of
  512, 2,048, 8,192 and 32,768 tokens.
- **Writing the answer** (generation, `tg`): how fast Halogen writes 128 tokens, as the mean over
  the 10 prompt shapes of Halogen. Code is about two times as fast as prose, so compare means, not
  single prompts.

The report starts with a one-line summary and one table for each:

- **Speed**: tokens per second.
- **Spread**: the variation between passes. For writing, most of it comes from the prompt type.
- **Time**: how long that length takes, for example how long a 32K-token prompt takes before the
  answer starts.
- **Last run**: the change from your last run of the same kind (full or quick), with "faster",
  "slower" or "about the same". "About the same" means that the change is less than 2%, or for
  reading, less than the normal variation between passes. Below the tables, the report tells
  which items changed since that run: the halOS and Halogen versions, the edition, the kernel, the
  BIOS, the GTT size, the IOMMU, the fabric clock, the power profile, the Flash checkpoint or a
  setting.

halOS saves the report as text and JSON in `/srv/configs/bench/`, with the date in the name. The
saved text also has the details that the screen does not show: the board, the kernel arguments
and every setting. So you can compare a run after an upgrade, a BIOS change or `flash use` with
an earlier run.

Halogen's [measurements](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/performance.md)
used about 85 W of sustained power. A machine with a lower power limit shows lower numbers. The
run uses the prompt cache as your server does. So compare the reading speeds with Halogen's "cache on (a cold
request)" rows, not with the cache-off headline figures.

Halogen's tool sends the same prompts at each run. The prompt cache keeps them on disk, so it can
answer them again without reading them: then a 32K-token prompt seems to take 0.2 s. To prevent
this, halOS starts each prompt with a word that is new for each run. If the cache still answers
most of a prompt, the report shows a warning. Reports from before this change are not used for
"Last run", because their reading speeds can be too high.

The prompts of the run also go into the cache. Each full run adds about 3 GB that no later run
uses, and the cache keeps 64 GiB by default, so many runs can push out long conversations from
the cache. Those conversations then read their history again one time.

## Measuring tool calls

```bash
sudo halos bench tools            # 69 scenarios, three times each: tens of minutes or more
sudo halos bench tools --quick    # 15 scenarios, one time
```

It measures how well the model calls tools, with
[tool-eval-bench](https://github.com/SeraphimSerapis/tool-eval-bench) (MIT). Each scenario is a
conversation with fake tools, for example weather, email, files and a calculator. Nothing is
really sent or changed. The benchmark checks if the model picks the right tool, gives the right
values, chains calls, stops when no tool is necessary and recovers from tool errors. A right
answer gets 2 points and a partly right answer 1 point.

The report shows:

- **Score**: the points out of 100, with a short rating.
- **Reliable**: in a full run, the scenarios that were right in all three runs. "Right at least
  once" counts the scenarios that were right in one run or more.
- **Category**: the score for each kind of task.
- **Last run**: the change from your last run of the same kind.

A full run uses the settings of the public
[Qwen3.8 Flash Next tool-calling leaderboard](https://huggingface.co/spaces/johnlockejrr/qwen38-flash-next-hgn-leaderboard)
(temperature 1.0, seed 42, thinking on), so you can compare your score with that table. The
answers change from run to run, so a change of a few points can be chance.

halOS saves the report as text and JSON in `/srv/configs/bench/tools/`. The text also lists each
scenario that went wrong. tool-eval-bench keeps every conversation in `runs/` in the same folder.
It needs no restart, but other requests are slower while it runs. These records stay until you
delete them, on the small `/srv/configs` volume: a run needs 200 MB free there. To make space,
delete old folders in `/srv/configs/bench/tools/runs/` with `sudo rm -r`.

## Prompt cache on disk

Halogen keeps the state of each conversation, so the next turn doesn't read the full conversation
again. halOS also keeps that state on disk, in `/srv/models/.prompt-cache`. So a conversation
continues after a restart of Halogen: its next turn starts in seconds, and doesn't read everything
again (Halogen's [prompt cache on disk](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/configuration.md#prompt-cache-on-disk-resume-a-conversation-after-a-restart)).
Halogen writes the cache in the background, so answers don't wait for the disk.

```bash
sudo halos cache          # on or off, and the space used
sudo halos cache off      # keep the cache in memory only; Halogen can then only read the folder (restarts Halogen)
sudo halos cache clear    # delete everything saved
```

- It uses about 27 KiB per token of conversation: 0.9 GB at 32,000 tokens, 7.2 GB at 262,000.
  Halogen keeps 64 GiB at most, and first removes the conversations that it used longest ago. To
  change the limit, set `HALOGEN_CACHE_DISK_GIB` in `halogen.env`.
- A different Halogen version, checkpoint or setting never reads the files of another. halOS tells
  Halogen to delete those files at start (`HALOGEN_CACHE_PRUNE_OLD=1`), so nothing stays behind.
  So the cache starts empty after an upgrade to a new Halogen version, and after
  `halos flash use` switches checkpoint. It also starts empty after a change to a setting
  that changes what Halogen saves (for example, the context size). To keep the other files, set it
  to `0` in `halogen.env`. Then a rollback or a switch back finds its cache, but these files count
  in addition to the limit until you run `cache clear`.
- Halogen says that very long conversations (more than about 64,000 tokens) save fastest with
  `HALOGEN_KV_POOL_POSITIONS=262144`. The `halogen.env` of the NPU edition already sets it.
- The folder holds the state of your conversations, so protect it as you protect the
  conversations. Only the `halogen` user can read it. It has protection at rest only if you
  selected disk encryption at install. A backup of `/srv/models` also copies it. `cache off` keeps
  the saved data, and `cache clear` deletes it. Also use `cache clear` after you try a checkpoint
  that you don't trust.

## Request records

Halogen can keep one line for each request that it answers. Each line shows:

- The API and the client that sent the request
- Its size and settings
- How it finished
- The tokens generated and the tool calls
- The timings

The records show what your apps and agents really send. Recording is off until you turn it on.
halOS keeps **counts only**, with no message text, unless you change this. See Halogen's
[request records](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/configuration.md#request-records-a-log-of-what-your-clients-send-opt-in)
for the contents of each line.

```bash
sudo halos records on        # restarts Halogen
sudo halos records           # on or off, what text is kept, space used
sudo halos records stats     # counts by API, client, finish, cache share, tool errors
sudo halos records prune --days 7    # or --gib 1, --all
sudo halos records off       # what was kept stays until you prune it
```

`stats` and `prune` also work while recording is off or Halogen is stopped. They then run the
Halogen tool in a short-lived container that sees only the records folder.

The records go to `/srv/logs/halogen`, and only the `halogen` user can read them. Three settings in
`/srv/configs/halogen.env` control them. After a change, run `sudo halos restart`.

- `HALOGEN_RECORD_TEXT`: `none` on halOS (counts only), or `all`, or a list of `prompt`,
  `reply`, `reasoning`, `args` and `results`. **Before you keep text on a server that other
  people use:** Halogen writes to disk everything that they send. The API key keeps strangers out,
  but Halogen also records anyone who has the key. If you turn the key off, Halogen records
  anybody who can reach port 8731. The session fields show only what a client claims.
- `HALOGEN_RECORD_GIB`: the size limit of the folder, 2 GiB by default. Above this limit, Halogen
  drops new records and counts them. It never slows or refuses requests.
- `HALOGEN_RECORD_DAYS`: the number of days to keep records, 90 by default. While recording is on,
  Halogen deletes older records itself. After `records off`, use `records prune`.

The `/health` address of Halogen answers anyone who can get to port 8731. While recording is on,
it shows the counts (records written and dropped) and which text Halogen keeps. It never shows the
records.

New installs give `/srv/logs` its own 4 GiB volume, so records can never fill `/var`. Nothing
there can run as a program (`noexec`), on the volume and in Halogen's mount of the folder.
Machines installed earlier keep it as a folder on `/var` (60 GiB), where the 2 GiB limit keeps it
small. Its own volume there would need free space in the volume group (`sudo vgs`, column VFree).
The guided install leaves no free space: the models volume uses all the remaining space, and XFS
can't shrink.

## Logs and the audit trail

halOS keeps three types of log. Each type has its own size limit, so no log can fill the disk:

- **The system journal** (`sudo journalctl`): the messages of every service, including Halogen
  (`sudo halos logs`). halOS keeps 4 GB at most, for 90 days at most, and keeps 1 GB free.
  `sudo journalctl --disk-usage` shows its size.
- **The audit log** (`/var/log/audit/audit.log`, auditd). See below.
- **[Request records](#request-records)**, when you turn them on.

The audit log records these events:

- Logins, `sudo` and account changes
- Changes that an admin or root makes to the halOS settings, the update signature policy, and
  the SSH and sudo settings
- Each time a logged-in user runs the disk-encryption tools, the update tools or
  `halos`

auditd keeps 20 files of 50 MB (1 GB) and rotates them itself. If its disk becomes full, auditd
pauses. It does not stop the machine. To read the log by topic:

```bash
sudo ausearch -i -k halos-config     # changes in /etc/halos
sudo ausearch -i -k halogen-config   # changes in /srv/configs
sudo ausearch -i -k signature-policy # which images updates are taken from
sudo ausearch -i -k sshd-config      # also sudoers, accounts, pam, luks-tpm, os-update
sudo ausearch -i -w -k halos         # each sudo halos command (-w: only this key, not halos-config)
sudo ausearch -i -k quadlet          # how Halogen's container is started; also containers, systemd-config,
                                     # audit-config, modules, preload, udev, firewall, sysctl,
                                     # environment, mounts, fail2ban
sudo aureport --summary              # counts, and sudo aureport --login for logins
```

The rules are locked while the system runs. Nobody, including root, can turn auditing off or
change a rule without a reboot, and the audit log records each attempt. So a change to the rules
in `/etc/audit/rules.d` applies at the next boot.

halOS excludes Halogen's own login session from auditing, so auditing adds no work to the engine.
The audit log records root or an admin who acts as the `halogen` user (`sudo -u`, `runuser`), as
it records all other users. So it doesn't record files that Halogen's own services write in
`/srv/configs` (benchmark reports, for example), but it records your changes there. The cost on
the rest of the system (including the front door, Caddy) is probably small. Nobody has measured it
yet.

`sudo halos selftest` shows:

- If auditd runs with the halOS rules, locked (`audit`)
- If the audit rules and the container definition of Halogen are still the image's own
  (`config-files`)
- If the `halogen` user has new services of its own, which halOS never makes (`halogen-autostart`)
- How large the journal is (`logs`)

Fedora keeps some plain log files (failed and past logins, `btmp` and `wtmp`). `logrotate` rotates
them monthly, as on all Fedora systems.

## Your own NPU checkpoints

On the NPU edition, Halogen also runs checkpoints that you supply. Examples are LiquidAI's `d1-2B`,
the LFM3 family, or your own fine-tune of one of its NPU models. Halogen's
[NPU guide](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/NPU.md#your-own-model)
shows what runs. To download one from Hugging Face, use:

```bash
sudo halos model pull LiquidAI/LFM3-1.7B     # add --as <name> or --revision <commit> if you like
sudo halos model list
sudo halos model remove LFM3-1.7B
```

`model pull` uses your Hugging Face token if you saved one (gated repos need it). An interrupted
pull continues where it stopped. `model pull` puts the checkpoint in the correct folder:

| Folder | What goes there | Named in `HALOGEN_NPU_MODELS` as |
|---|---|---|
| `/srv/models/decider` | `d1-2B`, fine-tunes of `decider-0.8b` | `/models/decider/<name>` |
| `/srv/models/LFM` | LFM3-1.7B, LFM3-VL-2B, LFM3-Audio-2B, LFM3-Omni-2B | `/models/LFM/<name>` |
| `/srv/models/custom` | Fine-tunes of the embedding, reranking or guard models; OvisOCR3 | `/models/custom/<name>` |

`model pull` then shows the line to put in `/srv/configs/halogen.env`. It offers to make the change
and restart Halogen. Halogen serves the model under the name of its folder. At its first start,
Halogen converts the checkpoint for the NPU (about a minute) and keeps the result next to it. The
download step gets only the NPU programs that the checkpoint runs on, never Halogen's weights for
them.

Only these three folders are writable for the server, so the server can keep the conversion. Use
`model pull` to fill them. A folder that root copies in manually is read-only for the server. The
server then converts it again at every start.

**LFM3-1.7B's three forms.** With the name `/models/LFM/<name>`, it runs at full quality.
`/models/LFM/<name>:fast` is faster, with a small loss of quality. Since Halogen 0.20.6,
`/models/LFM/<name>:qad` runs Liquid's own 4-bit file, which is the fastest. It gives about 48
tokens a second, against 30 and 42 for the other forms (from Halogen's
[NPU guide](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/NPU.md#your-own-lfm3-17b)).

To get that 4-bit file, run `sudo halos model pull LiquidAI/LFM3-1.7B --qad`. It comes from
`LiquidAI/LFM3-1.7B-GGUF`, at the commit that Halogen's image uses. Its weights are Liquid's, so a
fine-tune of your own can use only the first two forms. You can name all three forms together.
Halogen serves each form under its own name (`LFM3-1.7B`, `LFM3-1.7B-fast`, `LFM3-1.7B-qad`).

**Document parsing (OvisOCR3).** Since Halogen 0.20, the NPU reads document pages into Markdown,
with tables as HTML and formulas as LaTeX. It uses your own
[OvisOCR3](https://huggingface.co/ATH-MaaS/OvisOCR3) checkpoint (Apache 2.0, about 1.7 GB). To get
it, run `sudo halos model pull ATH-MaaS/OvisOCR3 --revision
17f255e2c8ae6d18d5d5edb0a474bd4ed39aef90` (the version that Halogen 0.20.0 was tested with). Then
add `/models/custom/OvisOCR3` to `HALOGEN_NPU_MODELS`.

OvisOCR3 answers as `OvisOCR3`. It takes one or two page images for each request, and about 20
seconds for each page. Halogen's
[NPU page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/NPU.md#your-own-ovisocr3)
has the prompts and limits. When OvisOCR3 and several other NPU generation models start work at
the same time, the next Flash request can wait about 40 seconds. During that time, Halogen reads
the Flash weights back. To keep them in memory, set `HALOGEN_WEIGHTS_LOCK=1` in `halogen.env`.

## Your own Flash checkpoint

Both editions can serve a different build of the Flash model in place of the official one. This
can be a community conversion, or your own fine-tune or quantization in Halogen's `.hgn` format.
The official checkpoint always stays on disk. So one command goes back to it, and downloads
nothing.

### Model families

Since 0.22.0, one Halogen image serves three models. halOS calls them families. Each family has
Peonist's own checkpoint, and you can add builds from other people (third-party checkpoints):

| Family | Peonist's checkpoint | Get it | Choose it | Model name for apps |
|---|---|---|---|---|
| `flash-next` (Qwen3.8-Flash-Next) | the official files in `qwen3.8-flash-next`, always on disk | the download at each start | `flash use flash-next` | `halogen-qwen3.8-flash-next` |
| `35b-a3b` (Qwen4-35B-A3B) | `qwen4-35b-a3b` | `flash pull 35b-a3b` | `flash use 35b-a3b` | `halogen-qwen4-35b-a3b` |
| `27b` (Qwen3.8-27B) | `qwen3.8-27b` | `flash pull 27b` | `flash use 27b` | `halogen-qwen3.8-27b` |

`flash pull <repository>` adds a third-party checkpoint. halOS puts it in a family from the model
name inside its file, as Halogen does to choose its engine. `sudo halos flash list` shows the
checkpoints by family, and shows which ones are Peonist's. All of them stay in
`/srv/models/flash/<name>/`. The official files are in the same folder, in
`/srv/models/flash/qwen3.8-flash-next/`. halOS keeps that folder. `flash use <name>` chooses a
third-party checkpoint. A Loom program is not in these families: `flash list` shows it in its
own section, "Loom programs" (see [Loom programs](#loom-programs)).

**The model name follows the checkpoint.** Apps ask for a model by its name (`/v1/models` lists
it). halOS gives Halogen the name of the checkpoint that it serves:

- For Peonist's checkpoints, Halogen's own name (the table above).
- For a third-party checkpoint, the checkpoint's name in `flash list`, for example
  `Signal-3.8-Flash-Next-HGN-v2`. So an app sees which model answers.

So after `flash use`, apps must ask for the new name. `flash use` tells you the new name. A request
for the name of one of Halogen's own models that isn't served gets a 404 error. To keep one name
for all checkpoints, set it in `halogen.env`:

```bash
HALOGEN_MODEL_ID=my-model
```

Then the name doesn't change with `flash use`. `sudo halos status` and `halos config`
show the name that apps must use.

### Checkpoints that halOS knows

halOS has a list of checkpoints that it knows, in each family: Peonist's own checkpoints, and the
`.hgn` checkpoints that two Hugging Face authors publish,
[Quat3rnion](https://huggingface.co/Quat3rnion) and
[johnlockejrr](https://huggingface.co/johnlockejrr). `sudo halos flash list --all` shows
the full list. Each checkpoint has a name, for example `Signal-3.8-Flash-Next-HGN-v2`:

```bash
sudo halos flash pull Signal-3.8-Flash-Next-HGN-v2    # download it in the background, Halogen continues to serve
sudo halos flash use Signal-3.8-Flash-Next-HGN-v2     # or download it and switch, with one question
```

The settings screen shows the same list, and Enter on a line downloads it (see
[The settings screen](#the-settings-screen) and [Downloads](#downloads)).

- **Pinned.** For each checkpoint, the list gives one repository, one exact commit and one file.
  A pull by the name takes only that commit. If Hugging Face gives a different commit, the pull
  stops. halOS also keeps the hash of each file that the pull can take, and checks every
  downloaded file against it. A weekly workflow opens a pull request when an author publishes a newer commit, so a
  person looks at the change first. The same pull request adds a new checkpoint from the same
  authors when its repository has the file, the file's first bytes name a model family halOS
  knows, and its model card names a licence. An empty repository is not added. To get another commit, use the repository:
  `flash pull <repository> --revision <commit> --as <name>`.
- **Peonist's.** `official` (always on disk), `qwen3.8-flash-next-ht43` (Peonist's smaller
  Flash-Next checkpoint: about 8 GiB less memory, prompts are read 6 to 10% slower; see
  [precision.md](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/precision.md)),
  `qwen4-35b-a3b` and `qwen3.8-27b`.
- **Third parties.** Most of them are Qwen3.8-Flash-Next fine-tunes and conversions. For
  Qwen4-35B-A3B there are seven:
  - Quat3rnion's `Qwen4-35B-A3B-abliterated-Halogen` and
    `qwen4-35b-a3b-ht4-abliterated-mtp1207`. The second is the same model with Qwen's newer
    built-in draft layer: the author measured replies about 11% faster. Both have their own
    tokenizer and lookup table, and Peonist's vision tower. halOS takes the 19 GiB lookup table,
    not the author's smaller IQ4_NL table. Their `tokenizer/` has no `generation_config.json`, so
    halOS copies Peonist's into it. The author's own draft head is retired, and halOS does not
    download it.
  - Quat3rnion's `Swift-Qwen4-35B-A3B-abliterated` (ukisai's Swift with its refusals removed). Its
    Halogen files are in the `halogen/` folder of the repository, beside the full-precision
    weights. halOS downloads only that folder and `tokenizer-compat/`. It puts the author's IQ4_NL
    lookup table under the name that Halogen looks for, and `tokenizer-compat/` in `tokenizer/`.
  - johnlockejrr's `ThinkingCap-Qwen4-35B-A3B-ht4-HGN` (bottlecapai's ThinkingCap, which thinks in
    fewer words), `ThinkingCap-Qwen4-35B-A3B-Heretic-ht4-HGN` (the same with its refusals
    removed), `AtomicChat-Qwen4-35B-A3B-Uncensored-ht4-HGN` (AtomicChat's uncensored model) and
    `Swift-Qwen4-35B-A3B-ht4-HGN` (ukisai's Swift, which also thinks in fewer words). Each has its
    own lookup table and vision tower, and Peonist's draft head.

  Neither author has a Qwen3.8-27B checkpoint in `.hgn` format yet (their other repositories hold
  GGUF, loom, basalt, strata or HipFire files: halOS can convert GGUF, and does not load the others).
- **Loom programs.** Since 0.23.0, Halogen can also run a compiled Loom text program (a folder
  with a `model.json`, see Halogen's
  [Loom page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/loom.md)).
  halOS lists five of johnlockejrr's Loom programs: two Inkling-2-Mini programs, a
  Qwen3.8-27B program, a Qwen3.8-Flash-Next program and a Qwen4-35B-A3B program
  (`Qwen4-35B-A3B-loom`, Qwen's model without changes, MIT licence). See [Loom programs](#loom-programs).
- **Gated.** Most of johnlockejrr's checkpoints are gated (the list shows which): the author lets
  each Hugging Face account in.
  Ask for access on the checkpoint's page while you are signed in (Hugging Face shows the author
  your user name and email address). Then give halOS the token of that account:
  `sudo halos hf-token`. A Flash pull gives the token only to the download of a gated or
  private repository. Use a fine-grained token that can only read the public gated
  repositories you can access: a "read" token can also read your private repositories.
- **Licences.** Each checkpoint has its own licence, which the list shows (for example the Qwen
  community licence). The checkpoint comes from Hugging Face directly to your machine; halOS does
  not distribute it. Read the licence on the checkpoint's page before you use it.
- **Not a review of the answers.** halOS checks that the files are the listed ones and that they
  pass Halogen's verify. It cannot tell whether a fine-tune answers well, or whether it removes
  refusals ("abliterated", "heretic" in the name). `flash check` compares a checkpoint with the
  official one.

There are two ways to get one that is not in the list:

- [`flash pull`](#pulling-a-hgn-checkpoint) downloads a `.hgn` checkpoint.
- [`flash pull`](#pulling-a-gguf) also converts a llama.cpp GGUF one time.

Then, for each of them:

```bash
sudo halos flash list               # official and yours: size, which is active, verified
sudo halos flash check mine         # compare its quality with the official one (stops Halogen ~15 min, ~25 the first time)
sudo halos flash use mine           # switch; asks first, then restarts Halogen
sudo halos flash use official       # back to the official checkpoint
sudo halos flash verify mine        # check it again (done for you after a Halogen update)
sudo halos flash remove mine
```

Things to know for every checkpoint of your own:

- **Checked twice.** Every downloaded file must agree with the hash that Hugging Face shows for
  it. The checkpoint (not the lookup table or a draft head file) must also pass Halogen's own
  [`verify`](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/checkpoint-tools.md).
  `flash use` refuses a checkpoint that failed or that halOS didn't check. After a Halogen update,
  the next start checks the selected checkpoint again with the new Halogen.
- **The selftest and `flash list` show what Halogen serves.** If your choice is missing or failed
  a check, Halogen serves the official checkpoint without a message, so that it still starts. The
  selftest, `flash list` and `status` then tell you this, and why.
- **Halogen may refuse it at start,** for example if the thinking control of its chat template
  doesn't work ([`HALOGEN_TEMPLATE_UNCHECKED`](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md)),
  or if it needs more memory than is free. `sudo halos status` and the selftest then tell
  you. `sudo halos flash use official` brings back the official model.
- **Images.** With `HALOGEN_VISION_TOWER=1`, images work only if the checkpoint has a vision tower
  (`qwen38-flash-next-vision.hgn`, `qwen38-27b-vision.hgn` for Qwen3.8-27B, or
  `qwen4-35b-a3b-vision.hgn` for Qwen4-35B-A3B). Without one,
  images stay off, and `halos config` tells why.
- **Qwen3.8-27B.** Halogen can also serve a smaller model. See
  [Qwen3.8-27B, when memory is short](#qwen38-27b-when-memory-is-short).
- **Qwen4-35B-A3B.** See [Qwen4-35B-A3B](#qwen4-35b-a3b).
- **The model name in the file.** Since 0.21.0, Halogen reads the model name inside a checkpoint
  file and refuses a name that it doesn't know. Then the check after the update fails, and halOS
  serves the official checkpoint. `sudo halos status` tells you this.
- **Where things live.** Checkpoints are in `/srv/models/flash/<name>/`, and the official files
  are in `/srv/models/flash/qwen3.8-flash-next/`. The name `qwen3.8-flash-next` is for the
  official files only: `flash pull --as` refuses it. Lists show the official checkpoint as
  `halogen-qwen3.8-flash-next`, the name of its Hugging Face repository. `flash use` takes this
  name or `official`, and `flash pull --as` refuses it too. If you have an own checkpoint with
  this name, the next start of Halogen renames it to `halogen-qwen3.8-flash-next-own`. The choice is in
  `/srv/configs/flash-checkpoint`, which only `halos flash use` writes. You can't set
  `HALOGEN_CHECKPOINT` in `halogen.env`.
- **Disk activity.** Downloads and checks read from the disk while Halogen continues to serve.
  Until they finish, long prompts can be a little slower.
- **Use the checkpoints of people that you trust.** [SECURITY.md](../SECURITY.md#checkpoints-you-download)
  tells what halOS limits, and what `verify` can't see.

### Qwen3.8-27B, when memory is short

Since 0.21.0, Halogen can also serve Qwen3.8-27B, a smaller model than the Flash model. Use it
when you need memory for other work on the machine, or when the Flash model doesn't fit.

**Chosen by memory.** Until you choose a checkpoint with `flash use`, halOS chooses by the memory
that the OS sees. Under 100 GiB, the Flash model doesn't fit, so:

1. At the next start, Halogen's download step downloads the 27B (`flash pull 27b`), and not the
   Flash model (about 118 GB) when it isn't already on disk.
2. Halogen serves the 27B (`qwen3.8-27b`). If the 27B download fails and the Flash model isn't on
   disk, Halogen doesn't start. `sudo halos restart` tries again.

At 100 GiB or more, Halogen serves the official checkpoint. `sudo halos status` and
`flash list` show what memory chose and why.

A 128 GB machine that shows less than 100 GiB has the BIOS setting "UMA frame buffer" on Auto.
Set it to its minimum (see [Where things are](#where-things-are)), and Halogen serves the
Flash model again. `halos selftest` warns about this.

To choose yourself:

```bash
sudo halos flash pull 27b           # Peonist's own 27B, peonist-ai/halogen-qwen3.8-27b-ht4 (about 14 GiB)
sudo halos flash use qwen3.8-27b    # switch; asks first, then restarts Halogen
sudo halos flash use official       # the Flash model, whatever the memory
sudo halos flash use auto           # choose by memory again
```

How much memory each one needs. These are Halogen's own estimates before it starts:

| | Flash model (official) | Qwen3.8-27B |
|---|---|---|
| Weights in memory | about 68 GiB | about 13 GiB |
| Lookup table | 47.7 GiB, read through the file cache, so it also wants that much free memory | none |
| Each position of context | about 29 KiB | about 73 KiB |
| Context with halOS's default (`HALOGEN_KV_POOL_POSITIONS=262144`) | about 7 GiB | about 18 GiB |

So the 27B needs much less memory for its weights, but more for each position of context. To use
less, set a smaller `HALOGEN_KV_POOL_POSITIONS` in `halogen.env`. At each start Halogen writes its
budget to the log: `sudo halos logs 300 | grep 'KV budget'`.

For the 27B:

- Apps must ask for the model `halogen-qwen3.8-27b`, not `halogen-qwen3.8-flash-next` (unless
  you set `HALOGEN_MODEL_ID`). A 27B from another repository has its own name (see
  [Model families](#model-families)). `halos config` shows the name.
- It has its own vision tower (`qwen38-27b-vision.hgn`), which `flash pull 27b` downloads.
- Each halOS release pins the 27B to one commit of Peonist's repository, and to the sha256 of
  each of its files (`HALOGEN_27B_REVISION` and `HALOGEN_27B_SHA256` in `versions.env`). So every
  machine on the release gets the same files, and `flash pull 27b` stops if a file is different.
  A Halogen update moves the pin to the newest commit. A 27B that you downloaded before keeps its
  files. To get the files of the new pin, pull it again (first `sudo halos flash use official`
  if Halogen serves it). To get a different commit, give the repository and `--revision`:
  `sudo halos flash pull peonist-ai/halogen-qwen3.8-27b-ht4 --revision <commit> --as <name>`.
- It has no lookup table and takes no draft head file, so `flash drafter` doesn't apply.
- `flash check` doesn't apply, because it compares a checkpoint with the official Flash model.
- halOS ignores `HALOGEN_COMPOSABLE_CONTEXT=1`, because Halogen 0.21.0 refuses to start the 27B
  with it.
- A 27B from another repository must supply `tokenizer/`. The official tokenizer is for the Flash
  model.
- Halogen can load LoRA adapters for the 27B from an `adapters/` folder beside it. halOS doesn't
  support this yet, and doesn't start Halogen while such a folder is there.
- When you chose the 27B with `flash use`, the Flash model's files stay on disk (about 118 GB),
  and each start still downloads what is missing, so that `flash use official` works at once.
- When memory chose the 27B, halOS doesn't download the Flash model. `flash use official` then
  downloads it at the next start (about 118 GB), before Halogen starts.
- Its speed and its answers are those of a different model. halOS hasn't measured them yet.

### Qwen4-35B-A3B

Since 0.22.0, Halogen can also serve Qwen4-35B-A3B. It is a mixture-of-experts model: it has 35B
parameters, and uses about 3B for each token. Halogen's
[Qwen4-35B-A3B page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/qwen4-35b-a3b.md)
has its speed with many sessions at the same time.

```bash
sudo halos flash pull 35b-a3b       # Peonist's own, peonist-ai/halogen-qwen4-35b-a3b-ht4 (about 39 GB)
sudo halos flash use 35b-a3b        # switch; asks first, then restarts Halogen
sudo halos flash use flash-next     # back to the Flash model
```

For the 35B-A3B:

- Apps must ask for the model `halogen-qwen4-35b-a3b` (unless you set `HALOGEN_MODEL_ID`).
- Since Halogen 0.23.3 it serves 8 requests at the same time by default. Halogen 0.23.0 said
  this, but its images until 0.23.2 served 4. It uses the same memory as before. To set a
  different number, set `HALOGEN_KV_SLOTS` in the console's Settings. The other models still
  serve 4 by default.
- Since Halogen 0.23.2 it drafts for up to 64 requests at the same time (before, 8). To serve
  many sessions at the same time, set `HALOGEN_KV_SLOTS` to 16 or 32. All sessions use one
  memory pool.
- It reads images since Halogen 0.22.2. `flash pull 35b-a3b` downloads its vision tower
  (`qwen4-35b-a3b-vision.hgn`, 893 MB). Set `HALOGEN_VISION_TOWER=1` to turn images on, as for
  the other models ([Halogen's page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/qwen4-35b-a3b.md)).
  If you pulled it before, pull it again to get the tower: switch to another checkpoint first,
  then `sudo halos flash pull 35b-a3b`. The files you have are kept, and only the tower is
  downloaded. Without the tower, halOS keeps images off and `halos config` tells why.
- Its lookup table (`qwen4-35b-a3b-ht4-ngram.hgn`, 20.5 GB) and its draft head
  (`qwen4-35b-a3b-drafter-v2.hgn`, 510 MB, since Halogen 0.22.4) are beside the checkpoint.
  Halogen finds them there, and checks that the draft head fits. So `flash drafter` and
  `flash check` don't apply.
- If you pulled it before Halogen 0.22.4, you have the older draft head
  (`qwen4-35b-a3b-drafter-v1.hgn`). Halogen still drafts with it. To get the new one, which
  is about 4% faster, switch to another checkpoint, then run
  `sudo halos flash pull 35b-a3b`. Only the new draft head is downloaded. The older one
  stays, so that a rollback to an earlier halOS release still has its draft head.
- It has its own tokenizer. A 35B-A3B from another repository must supply `tokenizer/` and the
  lookup table. If the table is the same as Peonist's, halOS copies it from `qwen4-35b-a3b`, and
  doesn't download it again.
- Halogen reads `tokenizer/generation_config.json` for the model's second end-of-turn token
  (`<|endoftext|>`). A 35B-A3B from another repository that has Peonist's `tokenizer.json` but no
  `generation_config.json` gets Peonist's file: halOS copies it from `qwen4-35b-a3b`, or
  downloads it from Peonist's repository at the pinned commit, and checks its sha256 first. With
  another tokenizer halOS adds nothing. Then Halogen starts with a note, and only `<|im_end|>`
  ends a reply (see Halogen's
  [Qwen4-35B-A3B page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/qwen4-35b-a3b.md)).
  A checkpoint pulled before halOS did this gets the file when you pull it again.
- Memory, from Halogen's page: about 17 GiB for the weights, about 25 GiB for the context and
  working memory with the defaults, and up to 20.5 GB of file cache for the lookup table. So it
  also runs on a machine with less than 100 GiB, when you choose it.
- Each halOS release pins it to one commit and to the sha256 of each file, as for the 27B
  (`HALOGEN_35B_REVISION` and `HALOGEN_35B_SHA256` in `versions.env`).
- Its speed and its answers on halOS aren't measured yet.

### Pulling a `.hgn` checkpoint

```bash
sudo halos flash pull someone/Some-Flash-HGN --revision <commit> --as mine
```

- **One exact version.** It asks Hugging Face to which commit `--revision` points (a branch, tag
  or commit; `main` if you don't give it). It downloads that commit and records it. `flash list`
  shows it.
- **Only what Halogen loads.** This is the `.hgn` checkpoint, its quality sidecar (if it has
  one), the vision tower, and `tokenizer/`. It gets the lookup table
  (`qwen38-flash-next-ngram.hgn`, about 48 GB) only when the checkpoint doesn't have its own.
  Halogen's server tells which. If the table is the same file as the official one, the checkpoint
  shares the official file, with no extra disk space. (`flash list` still counts it in the size of
  the checkpoint.) If the repository has a draft head file (a name with `drafter` that ends in
  `.hgn`), it gets that file too. It downloads nothing else from the repository, so there's no
  Python pickle or script to run.
- **Several checkpoints.** If the repository has more than one `.hgn` checkpoint, select one with
  `--file <name>.hgn`.
- **No tokenizer.** If the repository has no tokenizer, `flash pull` copies in the official
  tokenizer. If its `tokenizer/` has a chat template and settings but no `tokenizer.json` (the
  vocabulary), it adds the official vocabulary and keeps the chat template of the checkpoint. If
  it has its own vocabulary but no `tokenizer.json`, halOS can't make one. The checkpoint then
  fails the check, and `flash use` refuses it. To correct a checkpoint that you pulled before
  halOS did this, run `sudo halos flash verify <name>`. If Halogen serves it, then run
  `sudo halos restart`.
- **Draft head.** Your checkpoint uses Halogen's official draft head
  (`qwen38-flash-next-drafter-r2-ht4.hgn`), the same as the official checkpoint. A draft head
  proposes tokens, and the model checks each one, so the answers do not change. Only the speed
  changes. To use the draft head file from the repository, run
  `sudo halos flash drafter <name> <file>`. To use the draft head inside the checkpoint, run
  `sudo halos flash drafter <name> off`. To use the draft head of Halogen 0.20.6
  (`qwen38-flash-next-drafter-r2.hgn`, if it is still in `/srv/models/flash/qwen3.8-flash-next`), run
  `sudo halos flash drafter <name> official-r2`. If you do not give `<name>`, the command
  sets the checkpoint that Halogen serves. Compare the speed with `sudo halos bench`. A
  checkpoint with a quality sidecar keeps its sidecar and its own draft head. halOS uses the
  official draft head only for a checkpoint that keeps its own precision. Halogen's server tells
  this during the check. For a checkpoint that you pulled before this change, run
  `sudo halos flash verify <name>` one time.
- **Room first.** It checks the free space before it downloads anything. A custom checkpoint
  usually needs 60 to 110 GB, in addition to the 110 GB of the official model.
- **Updates in place.** If you pull the same name again, `flash pull` moves the checkpoint to the
  new commit of the repository. It also removes files that the new commit doesn't have. It doesn't
  replace the checkpoint that Halogen serves: first switch to the official one.
- **Resumes.** If a download stops, run the same command again to continue it. A pull can take
  hours. If your SSH connection stops, the pull goes on by itself. Run the same command again: while
  the pull still runs, it says so; once it has stopped, it continues the download.
- **Your token.** Gated and private repositories need your Hugging Face token. The pull gives the
  token only to their downloads, and it tells you when it does. It downloads an open repository
  without the token.

### Pulling a GGUF

Many people publish Qwen3.8 Flash Next as a llama.cpp **GGUF**, not as a Halogen `.hgn`.
Halogen can read a GGUF, and its image can convert one into a `.hgn` one time
([Halogen's GGUF page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/gguf.md)).
`flash pull` does this for you:

```bash
sudo halos flash pull someone/Some-Flash-GGUF --file UD-IQ4_XS/Some-Flash-UD-IQ4_XS-00001-of-00003.gguf --as iq4
sudo halos flash check iq4          # then judge it, before serving it
```

- **Which build.** A GGUF repository often has many builds (quantizations), in folders or side
  by side. If it has more than one, `flash pull` lists them, and you pick one with `--file`. Give
  the name of the build, or the name of any of its files. A build in parts (`-00001-of-00003`)
  must have all its parts. halOS ignores projector files (`mmproj`), llama.cpp draft heads and
  importance matrices.
- **Builds that Halogen can't read.** Halogen refuses `Q4_1`, `Q2_K`, `Q3_K`, the `IQ1` and
  `IQ2` builds, a plain `Q5_0` build and a plain `Q6_K` build. Full-precision builds (`BF16`,
  `F16`, `F32`) are larger than the memory of the machine. `flash pull` refuses these names
  before it downloads.
- **Good choices** are `IQ4_XS` and `IQ4_NL` builds, for example unsloth's `UD-IQ4_XS`.
  Halogen's page compares some of them. K-quant builds (`Q4_K_M`, `UD-Q4_K_XL`) can give empty
  replies when two requests overlap (Halogen's "Known issue (0.18.4)").
- **What it downloads.** It downloads the parts of the build at an exact commit, and Halogen's
  draft head (`qwen38-flash-next-mtp.hgn`, 1.4 GiB) from the official weights repository. A GGUF
  has no draft head that Halogen can use. It checks each file against the hash from Hugging Face.
  If the download stops, run the same command again to continue it.
- **The conversion.** Halogen's own `convert` then writes `model.hgn`, with the lookup table and
  the draft head in it. It runs in the pinned Halogen image with no network, and it can write only
  to the new checkpoint's folder. Halogen's docs give about ten minutes on an NVMe disk. Then
  Halogen's `verify` checks the result, as for any `flash pull`.
- **Space.** During the conversion, the GGUF and the result are both on the disk. The result is
  a little larger than the GGUF (about 106 GB for a 91 GB `IQ4_XS`). `flash pull` checks the free
  space first.
- **Memory.** Halogen continues to serve during the conversion. If the memory isn't sufficient,
  the kernel stops the conversion, not Halogen. Then `flash pull` tells you to stop Halogen and
  pull again. Nobody has measured the memory that a conversion uses.
- **The GGUF is deleted** after the conversion. `--keep-gguf` keeps it in
  `/srv/models/flash/.convert/<name>/gguf`. If the conversion or the check fails, the GGUF stays,
  so the next pull doesn't download it again. `sudo halos flash convert-stop <name>` deletes
  it.
- **Text only.** The result has no vision tower, so images stay off with it. It has no tokenizer
  of its own, so it gets the official one.
- **Not tested on real hardware yet.** Halogen's docs describe each step, but halOS has not
  converted a real GGUF yet. Run `flash check` before you serve it.

### Loom programs

Since 0.23.0, Halogen can also run a **Loom program**: a compiled text program in a folder with a
`model.json` and its weights ([Halogen's Loom page](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/loom.md)).
halOS downloads a Loom program into `/srv/models/flash/<name>`, as a checkpoint:

```bash
sudo halos flash list --all                                  # the section "Loom programs"
sudo halos flash pull Qwen3.8-27B-QSA-loom                   # a name from the list
sudo halos flash pull someone/Some-Program-loom --as myloom  # or a repository
sudo halos flash use Qwen3.8-27B-QSA-loom
```

The console's Settings screen shows them in the group "Loom programs".

- **What it downloads.** A Loom repository has the program (`model.json`, `model.json.lock`,
  the `.loom` files, the tokenizer) and names the weights it needs. The weights are often in
  another repository (a GGUF). `flash pull` reads `model.json` and `model.json.lock`, and
  downloads each weights file from the repository and the exact commit that the lock gives.
  It checks each weights file against the sha256 in the lock, and each program file against
  the hash from Hugging Face. It does not download other files (README, scripts). If a
  weights file does not match, it deletes the file and stops. If the download stops, run the
  same command again to continue it: it downloads the program files again, and only the
  weights files that are not complete.
- **What it refuses.** Weights from another repository without a `model.json.lock`, a weights
  file that the lock gives no hash for, a weights repository without an exact commit, a web
  address as the source of weights, a package without its own `tokenizer.json`, and a path
  that goes out of the folder. `--file` does not apply to a Loom program.
- **A Loom program is code.** Halogen compiles the program and runs it in its container, with
  the GPU, the NPU and the API key. The hashes show that the files did not change after the
  author published them. They do not show that the author is honest. Pull only programs from
  authors that you trust.
- **The check.** halOS records the sha256 of each file in `halos.sums`. `sudo halos flash
  verify <name>` checks the files again. Halogen's `verify` does not apply to Loom programs.
  `flash check` (the quality check) and `flash drafter` do not apply either: the program
  decides how it drafts.
- **Model name.** The folder name (see [Model families](#model-families)), not the id in
  `model.json`. `HALOGEN_MODEL_ID` in `halogen.env` changes it.
- **Settings.** `HALOGEN_LOOM_PRESET` (a preset that `model.json` names), `HALOGEN_LOOM_MODE`
  (`native` or `token`) and `HALOGEN_LOOM_SAMPLER` (`1`, the default, or `0`), from Halogen's
  Loom page. halOS gives them to Halogen only when it serves a Loom program.
  `HALOGEN_KV_SLOTS` and `HALOGEN_CTX` also apply to a Loom program (its rows and its context
  length). When they are not set, the program uses its preset. If you set `HALOGEN_KV_SLOTS`
  for another model, remove it or check it when you change to a Loom program.
  `HALOGEN_VISION_TOWER` does not apply: a program that has a vision part reads images
  with it.
- **Licences.** Each program has its own licence, and so do its weights. `flash list --all`
  shows the program's licence.
- **Not tested on real hardware yet.** halOS has not served a real Loom program yet.

### Checking quality

`verify` proves that the file has a correct form, not that its answers are good. `flash check`
compares a checkpoint with the official one. It uses Halogen's
[`ppl`](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/checkpoint-tools.md#how-does-it-compare-to-the-shipped-checkpoint)
on the public wikitext-2 test text, the comparison that Halogen's docs use:

- **perplexity**: how surprised the model is by the text. Lower is better. A good conversion is
  close to the official one.
- **same next token**: how frequently both checkpoints would write the same word.
- **KL median**: how different their predictions are. A few hundredths is the normal difference
  between two quantizations of the same model. Much more means that it answers differently in
  some places. This is expected of a fine-tune, and a warning sign for a plain conversion.

The check needs the GPU, so Halogen stops while it runs. On the test machine, this takes about
15 minutes, and about 25 the first time on a Halogen version. Then Halogen starts again, even if
the check fails or stops, or if your SSH connection stops. If you stopped Halogen yourself, it
stays stopped. The check downloads the text (1.3 MB) one time, before Halogen stops, and checks
it against its known hash.

halOS keeps the result, and `flash list` shows it. The full output, with the 5 places where the
two checkpoints disagree most, is in `/srv/models/flash/<name>/check.json`. The check measures
one type of text, so also try your own prompts.

## Preview models

Peonist publishes "preview" images of Halogen beside the regular releases. Each one serves a
different model family. halOS supports two of them:

- **Inkling-2-Mini** (Thinking Machines Lab), in the image `0.20.7-inkling-preview`. It reads
  images. Peonist's checkpoint and four third-party versions from johnlockejrr.
- **Flint** (RecursiveSI, 40B with 2.5B active), in the image `0.21.0-flint-preview`. Two
  versions: Flint 1.1 and the first Flint.

A preview is a test of a new model, not a release. halOS pins each image by its digest, so the
image does not change under you. Halogen's own pages describe each preview:
[Inkling](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/inkling-preview.md) and
[Flint](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/flint-preview.md).

| Name | Model | By | Access | GiB |
|---|---|---|---|---|
| `inkling-2-mini` | Inkling-2-Mini | Peonist | open | 17.4 |
| `Inkling-2-Mini-Derisked-HGN` | Inkling-2-Mini | johnlockejrr | gated | 17.4 |
| `Inkling-2-Mini-abliterated-HGN` | Inkling-2-Mini | johnlockejrr | gated | 17.4 |
| `Inkling-2-Mini-Unbound-HGN` | Inkling-2-Mini | johnlockejrr | gated | 17.4 |
| `Caveling-2-Mini-HGN` | Inkling-2-Mini | johnlockejrr | gated | 17.4 |
| `flint-v1.1-int4` | Flint 1.1 | RecursiveSI | open | 23.3 |
| `flint-int4` | Flint | RecursiveSI | open | 21.0 |

To use a preview:

1. Download its weights. Halogen continues to serve while the download runs:

   ```
   sudo halos preview pull flint-v1.1-int4
   ```

   halOS downloads only the files and the commit in its list, and checks each file against the
   hash in the list. For a gated repository, first ask the author for access on Hugging Face, then
   give halOS your token (`sudo halos hf-token`).

2. Switch Halogen to the preview. Halogen restarts:

   ```
   sudo halos preview use flint-v1.1-int4
   ```

3. To go back to the regular models:

   ```
   sudo halos preview off
   ```

`sudo halos preview` shows the list, what is on the disk and what Halogen serves.
`sudo halos preview remove <name>` deletes the weights of a preview that Halogen does not serve.
`sudo halos do preview-use <name>` and `sudo halos do preview-off` send the same changes through `halosd`, as the console does.

In the console, open **Settings** and select the **Preview model** row. The list shows each
preview, its status and its size. Push Enter on a preview that is not on the disk to download it
(the **Downloads** row shows the progress). Push Enter on a downloaded preview to make Halogen serve
it. Push Enter on **off** to go back to the regular models. The console asks before each change.

While a preview serves:

- The NPU models, the agent guard and the prompt cache on disk are off.
- From `halogen.env`, Halogen gets only the settings of its API (sampling, thinking, tools,
  templates, the model name, records). The other settings (for example `HALOGEN_KV_SLOTS`) wait
  until `preview off`. The log of the next start names them.
- The API key, request records and web search continue to work.
- Inkling answers only `/v1/chat/completions` and `/v1/models`. Flint also answers
  `/v1/messages`.
- Apps name the model as `/v1/models` shows it. A third party's Inkling has its own name (for
  example `Inkling-2-Mini-Unbound-HGN`), unless `HALOGEN_MODEL_ID` sets another.

Inkling-2-Mini comes under Apache-2.0 and Thinking Machines Lab's
[Acceptable Use Policy](https://thinkingmachines.ai/model-acceptable-use-policy/). If other people
use it, tell them that they talk to an AI system. The third-party versions change what the model
refuses: read each one's model card before you use it.

An update of halOS can move a preview to a new image. If Halogen does not start after an update,
`sudo halos selftest` shows a `preview` line with the command to run.

## Design choices

- **halOS always keeps the official Flash checkpoint.** A [checkpoint of your
  own](#your-own-flash-checkpoint) is next to it, so a return to the official one never waits for
  a 110 GB download.
- **XRT comes with Halogen.** Since 0.19.1, Halogen's image contains AMD's XRT (2.27 since
  Halogen 0.20.5) with its NPU plugin, so halOS installs and mounts no XRT ([Halogen's NPU host
  notes](https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/NPU.md#host)). Only
  the NPU driver and firmware come from the OS.
- **The NPU edition keeps the IOMMU on,** because the NPU needs it. The cost is the prefill gain
  that the no-NPU edition gets.
- **`amd_iommu=off` is a real security trade-off.** It turns off DMA translation for the full
  machine. This is acceptable on a dedicated server. To keep the IOMMU on, change the edition's
  `kargs.d` file.
- **The build downloads Halogen's script and terms** and checks them by hash, so this
  repository redistributes none of them. Halogen's image and weights keep their own licenses.
- **Halogen never downloads.** halOS downloads and checks the models before Halogen starts, and
  Halogen's container has no route out.
