// halos: halOS's console. `sudo halos console` shows the machine at a glance (Halogen, the
// system, halOS's release and storage), the journal and the selftest, in one full-screen view.
// It only reads: every change still goes through halosctl and halogenctl, whose checks and
// questions stay where they are. It asks those two (and the dashboard, the journal, /proc and
// /sys) for what it shows, so it needs root as they do.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
)

const usage = `usage: sudo halos console

  console   a full-screen view of this machine: Halogen (live numbers, KV pool, prompt cache,
            NPU), the system, halOS's release, storage, the journal and the selftest. It
            changes nothing. Keys: 1-4 or Tab for the screens, q to quit.
`

func main() {
	if len(os.Args) != 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "console":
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
