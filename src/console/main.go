// halos: halOS's console. `sudo halos console` shows the machine at a glance (Halogen, the
// system, halOS's release and storage), the journal and the selftest, in one full-screen view.
// It only reads: every change still goes through halosctl and halogenctl, whose checks and
// questions stay where they are. It reads the machine itself (bootc, systemd, halOS's files, the
// dashboard, the journal, /proc and /sys), so it needs root; only the selftest still runs
// through halogenctl.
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
            NPU), the system, halOS's release, storage, the journal and the selftest. It
            changes nothing. Keys: 1-5 or Tab for the screens, q to quit.
  collect   what halos-history.service runs: the machine's numbers every 10 s, kept 30 days,
            for the console's Health screen. Not for running by hand.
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
	if len(os.Args) != 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "console":
	case "collect": // halos-history.service, as a user of its own
		os.Exit(collectMain(defaultConfig()))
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
	p := tea.NewProgram(newModel(ctx, defaultConfig()), tea.WithContext(ctx))
	if _, err := p.Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "halos:", err)
		os.Exit(1)
	}
}
