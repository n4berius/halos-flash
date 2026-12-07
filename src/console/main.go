// halos: halOS's console. `sudo halos console` shows the machine at a glance (Halogen, the
// system, halOS's release and storage), the journal and the selftest, in one full-screen view.
// It reads the machine itself (bootc, systemd, halOS's files, the dashboard, the journal, /proc
// and /sys), so it needs root; only the selftest still runs through halogenctl. Changes from its
// Settings screen go, after a question, to halosd (`halos daemon`, daemon.go), which runs a fixed
// list of them.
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

const usage = `usage: sudo halos console

  console   a full-screen view of this machine: Halogen (live numbers, KV pool, prompt cache,
            NPU), the system, halOS's release, storage, the journal, the selftest, history
            and settings (a change asks first, then halosd makes it). Keys: 1-5 or Tab for
            the screens, q to quit.
            --kiosk: what halos-kiosk.service runs on the machine's display (tty1): no
            quitting, the journal hidden, and changes only after an admin signs in (L).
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
	kiosk := len(os.Args) == 3 && os.Args[1] == "console" && os.Args[2] == "--kiosk"
	if len(os.Args) != 2 && !kiosk {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "console":
	case "collect": // halos-history.service, as a user of its own
		os.Exit(collectMain(defaultConfig()))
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
	p := tea.NewProgram(m, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "halos:", err)
		os.Exit(1)
	}
}
