//go:build !halosclient

// halos: halOS's console. `sudo halos console` shows the machine, the journal and the selftest
// in one full-screen view. It reads the machine directly, so it needs root. Changes from its
// Settings screen go to halosd (daemon.go), which runs a fixed list of actions.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	tea "charm.land/bubbletea/v2"
)

const usage = `usage: sudo halos console | version | upgrade | switch | rollback | reboot | npu | power | history | ...

  version   which halOS release runs, its channel, what boots next and the rollback image
            (--json for scripts). upgrade, switch <channel>, rollback [--to <release>] and
            npu on|off stage another image for the next boot; reboot restarts into it; power
            sets the firmware's power profile; history lists every change. sudo halos version
            --help says more.
  status    Halogen: its services, the Flash checkpoint served, the model id (--json). Also
            start, stop, restart, logs, fetch-logs, doctor, config, options, selftest, api-key
            and hf-token. sudo halos status --help says more.
  setup     first-boot setup: disk unlock, Hugging Face token, models and settings, HTTPS.
            The machine's other settings: hostname, timezone, network, disk-passphrase,
            https, ssh-unlock, tang-unlock, ssh-passwords, fail2ban, ups. Halogen's: settings, flash, preview, model, records, cache, web-search,
            bench, and pulls (the background downloads). docs/CLI.md lists every command and option.

  console   a full-screen view of this machine: Halogen (live numbers, KV pool, prompt cache,
            NPU), the system, halOS's release, storage, the journal, the selftest, history
            and settings (a change asks first, then halosd makes it). Keys: 1-5 or Tab for
            the screens, q to quit.
            --kiosk: what halos-kiosk.service runs on the machine's display (tty1): no
            quitting, the journal hidden, and changes only after an admin signs in (L).
            --settings: open on the Settings screen (what sudo halos settings does).
  api       the same facts as JSON, read-only: sudo halos api status | engine | settings
            [<filter>] | history <1h|6h|24h|7d|30d> [<points>] | logs <source> [<lines>] | selftest
  mcp       a read-only MCP server on standard input and output (JSON-RPC), for coding agents:
            ssh -T <admin>@<machine> sudo halos mcp
  do        one of halosd's actions, as the console's Settings screen sends them, from a shell
            on the machine: sudo halos do list | <action> [<arg>...] [--yes], for example
            clients, client-remove <name>, remote on|off, lockdown on|off. To invite a
            laptop: sudo halos accounts invite <account> <device>.
  accounts  the accounts: sudo halos accounts [list] | add <name> admin|read | password <name> |
            read-only <name> | remove <name> | invite <account> <device> | devices. Admins sign
            in with a password; a read-only account's devices (a laptop, Grafana) only read.
  remote    on a laptop, as yourself: halos remote enroll <address> (it asks for the code), then
            halos remote <machine> list | <action> [<arg>...] (mTLS to port 8733).
  recovery  the recovery boot: sudo halos recovery status | password | off | next-boot. A boot
            menu password, and a menu entry only it opens that restarts into a root shell on
            the display. Lockdown (sudo halos do lockdown on) needs it.
  collect   what halos-history.service runs: the machine's numbers every 10 s, kept 30 days,
            for the console's Health screen. Not for running by hand.
  daemon    what halosd.service runs: carries out the console's changes, one at a time, for
            root only, on /run/halosd/api.sock. Not for running by hand.
`

func main() {
	if len(os.Args) >= 3 && len(os.Args) <= 4 && os.Args[1] == "_read" { // run as halogen by the console itself (native.go)
		limit := int64(readLimit)
		if len(os.Args) == 4 {
			n, err := strconv.ParseInt(os.Args[3], 10, 64)
			if err != nil || n < 1 {
				os.Exit(2)
			}
			limit = n
		}
		os.Exit(readStep(os.Args[2], limit, os.Stdout))
	}
	if len(os.Args) == 4 && os.Args[1] == "_write" { // run as halogen by halosd (daemon.go)
		os.Exit(writeStep(os.Args[2], os.Args[3], os.Stdin))
	}
	if len(os.Args) >= 4 && os.Args[1] == "_as-login" { // root, by halosd (audit.go)
		os.Exit(asLoginMain(os.Args[2:]))
	}
	if len(os.Args) == 3 && os.Args[1] == "_boot" { // root, under unshare (recovery.go)
		os.Exit(bootMain(os.Args[2], os.Stdin, os.Stderr))
	}
	if len(os.Args) >= 2 && osCommands[os.Args[1]] { // root: the OS commands (oscmd.go)
		e := osHooks()
		scrubHooks()
		os.Exit(osMain(e, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && engineCommands[os.Args[1]] { // root: the engine commands (enginecmd.go)
		e := osHooks()
		scrubHooks()
		os.Exit(engineMain(e, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && os.Args[1] == "disk-passphrase" { // root (diskpass.go)
		os.Exit(diskPassMain(defaultConfig(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && os.Args[1] == "recovery" { // root (recovery.go)
		os.Exit(recoveryMain(defaultConfig(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && os.Args[1] == "accounts" { // root, through halosd (accountcli.go)
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "halos: run it with sudo: sudo halos accounts")
			os.Exit(1)
		}
		os.Exit(accountsMain(defaultConfig(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && os.Args[1] == "remote" { // on a laptop, as yourself (remote.go)
		os.Exit(remoteMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 3 && os.Args[1] == "do" { // on the machine: one halosd action (daemon.go)
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "halos: run it with sudo: sudo halos do <action> [<arg>...]")
			os.Exit(1)
		}
		os.Exit(doMain(defaultConfig(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) >= 2 && (os.Args[1] == "api" || os.Args[1] == "mcp") {
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "halos: run it with sudo: sudo halos "+os.Args[1])
			os.Exit(1)
		}
		if os.Args[1] == "api" {
			os.Exit(apiMain(defaultConfig(), os.Args[2:], os.Stdout))
		}
		if len(os.Args) != 2 {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		if err := mcpServe(context.Background(), defaultConfig(), os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	kiosk := len(os.Args) == 3 && os.Args[1] == "console" && os.Args[2] == "--kiosk"
	// halos settings opens the console on its Settings screen.
	onSettings := len(os.Args) == 3 && os.Args[1] == "console" && os.Args[2] == "--settings"
	known := map[string]bool{"console": true, "collect": true, "collect-engine": true, "daemon": true, "-h": true, "--help": true, "help": true,
		"do": true, "api": true, "mcp": true, "remote": true, "accounts": true, "recovery": true} // these with the wrong arguments: the usage
	if len(os.Args) >= 2 && !known[os.Args[1]] {
		fmt.Fprintf(os.Stderr, "halos: unknown command %s (halos help lists every command)\n", termSafe(cut(os.Args[1], 60)))
		os.Exit(2)
	}
	if len(os.Args) != 2 && !kiosk && !onSettings {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "console":
	case "collect": // halos-history.service, as a user of its own
		os.Exit(collectMain(defaultConfig()))
	case "collect-engine": // halos-engine.service, as a user of its own: Halogen's one /metrics reader
		os.Exit(collectEngineMain())
	case "daemon": // halosd.service, root, started by halosd.socket
		os.Exit(daemonMain(defaultConfig()))
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "halos: run it with sudo: sudo halos console")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	m := newModel(ctx, defaultConfig())
	m.kiosk = kiosk
	if kiosk {
		m.failsPath = failsFile
		m.loadFails()
	}
	if onSettings {
		m.screen = screenSettings
	}
	p := tea.NewProgram(m, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "halos:", err)
		os.Exit(1)
	}
}
