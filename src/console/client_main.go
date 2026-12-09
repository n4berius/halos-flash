//go:build halosclient

// halos, the laptop build (scripts/build-client.sh, -tags halosclient): only `halos remote ...`
// (remote.go), run as yourself. The machine's commands (the console, upgrade, status, settings,
// do, api, mcp, recovery), halosd and the helpers' entry points (_read, _write, _as-login,
// _boot) have no way in here, and Go's linker leaves out their entry points (build-client.sh
// checks the symbols). halosd's action table (actions(), which `remote <machine> list` reads for
// its descriptions) still links its closures in, unreachable from here.
package main

import (
	"fmt"
	"os"
)

// clientVersion is set at build time (-X main.clientVersion=<release tag or commit>).
var clientVersion = "unknown"

const clientUsage = `halos laptop client: talk to a halOS machine from this computer, as yourself.

` + remoteUsage + `       halos version                             this client's version

The machine's own commands (sudo halos console, upgrade, status, ...) are not in this build:
run them on the machine.
`

func main() {
	switch {
	case len(os.Args) >= 2 && os.Args[1] == "remote":
		os.Exit(remoteMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	case len(os.Args) == 2 && os.Args[1] == "version":
		fmt.Println("halos laptop client", clientVersion)
	case len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help"):
		fmt.Print(clientUsage)
	default:
		fmt.Fprint(os.Stderr, clientUsage)
		os.Exit(2)
	}
}
