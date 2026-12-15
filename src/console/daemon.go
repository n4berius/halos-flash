package main

// halosd: `halos daemon`, root, socket-activated on /run/halosd/api.sock. It runs a fixed list
// of actions with checked arguments, so the console and laptops can change the machine without
// a shell. Most actions run halos's own commands with --yes, so their checks, locks and reverts
// stay in one place. Halogen's options are written here directly, as the halogen user.
//
// Protocol: one JSON object per line each way.
//   {"id":1,"action":"power","args":["balanced"]}
//   {"id":1,"ok":true,"exit":0,"output":"..."}
// {"action":"list"} answers with the actions. One action runs at a time; another gets "busy".

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

type Request struct {
	ID     int      `json:"id"`
	Action string   `json:"action"`
	Args   []string `json:"args"`
	For    string   `json:"for,omitempty"` // the admin signed in on the display (the console's kiosk)
}

type Response struct {
	ID      int             `json:"id"`
	OK      bool            `json:"ok"`
	Exit    int             `json:"exit"`
	Output  string          `json:"output,omitempty"`
	Error   string          `json:"error,omitempty"`
	Actions []ActionInfo    `json:"actions,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"` // what a read action found (JSON, as halos api prints it)
}

type ActionInfo struct {
	Name    string     `json:"name"`
	About   string     `json:"about"`
	Args    [][]string `json:"args"` // the choices of each argument; ["<name>"] etc. for a checked word
	Restart bool       `json:"restarts_halogen,omitempty"`
}

// An action: its arguments' choices (nil = a checked word) and what it runs.
type action struct {
	about   string
	args    [][]string
	restart bool
	argv    func(c Config, a []string) []string
	native  func(ctx context.Context, c Config, a []string) (string, error)
	check   func(ctx context.Context, c Config, a []string) error // before it runs, with the arguments checked
	limit   time.Duration
	data    func(ctx context.Context, c Config, a []string) (any, error) // a read action: no lock, no question
	local   bool                                                         // on the machine only, never from a laptop
	stdin   func(a []string) string                                      // what argv's command reads (a password), never on its command line
	secret  bool                                                         // the last argument is a password: never logged
	setup   bool                                                         // first-boot setup: from the display with no sign-in, while no admin exists
	admin   bool                                                         // a read action a read-only device may not run
}

var (
	onOffArgs  = []string{"on", "off"}
	selftestMu sync.Mutex
	// The last selftest halosd ran, kept selftestKeep (under selftestMu).
	selftestLast map[string]any
	selftestAt   time.Time
	selftestKeep = 10 * time.Minute
)

// halosArgv builds a halos command line. Only commands that ask get --yes: power and fail2ban
// refuse it.
func halosArgv(c Config, a ...string) []string {
	argv := append([]string{c.Halos}, a...)
	switch a[0] {
	case "switch", "npu", "upgrade", "rollback", "reboot", "https", "network":
		argv = append(argv, "--yes")
	}
	return argv
}

// flashOnDisk: halosd switches only to a downloaded checkpoint. A download (up to 68 GB) would
// pass halosd's time limit while holding its lock, so that stays a command to run by hand.
func flashOnDisk(ctx context.Context, c Config, a []string) error {
	name := a[0]
	switch name {
	case "official", "auto", "flash-next", officialName, officialShown:
		return nil
	case "27b":
		name = "qwen3.8-27b"
	case "35b-a3b":
		name = "qwen4-35b-a3b"
	}
	if _, err := readHalogenFile(ctx, c, filepath.Join(c.Models, "flash", name, "halos.info")); err != nil {
		return fmt.Errorf("%s isn't downloaded. To download it and switch: sudo halos flash use %s", name, a[0])
	}
	return nil
}

// previewOnDisk: halosd switches only to preview weights already downloaded and checked; the
// download stays a background job (pull preview <name>).
func previewOnDisk(ctx context.Context, c Config, a []string) error {
	info, err := readHalogenFile(ctx, c, filepath.Join(c.Models, "preview", a[0], "halos.info"))
	if err != nil || lastIn(info, "verified") != "pass" {
		return fmt.Errorf("%s isn't downloaded and checked. First: sudo halos preview pull %s", a[0], a[0])
	}
	return nil
}

// changesOK checks the settings-save payload as halos settings --apply will (which checks again).
func changesOK(ctx context.Context, c Config, a []string) error {
	_, err := readChanges(c, a[0])
	return err
}

func readChanges(c Config, raw string) (setupChanges, error) {
	allowed := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(c.Usr, "options.allowed")); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed[n] = true
		}
	}
	lb, _ := os.ReadFile(filepath.Join(c.Usr, "locked.env"))
	locked, _, _ := envLines(string(lb))
	kb, _ := os.ReadFile(filepath.Join(c.Usr, "option-kinds"))
	return parseChanges([]byte(raw), allowed, locked, parseKinds(string(kb)))
}

func changesSummary(c Config, raw string) string {
	ch, err := readChanges(c, raw)
	if err != nil {
		return "(unreadable)"
	}
	return ch.summary()
}

func actions() map[string]action {
	simple := func(about string, choices []string, run func(Config, string) []string) action {
		return action{about: about, args: [][]string{choices}, argv: func(c Config, a []string) []string { return run(c, a[0]) }}
	}
	m := map[string]action{
		"power": simple("Set the firmware's power profile (sudo halos power)", []string{"low-power", "balanced", "performance"},
			func(c Config, v string) []string { return halosArgv(c, "power", v) }),
		"fail2ban": simple("Turn fail2ban on or off (sudo halos fail2ban)", onOffArgs,
			func(c Config, v string) []string { return halosArgv(c, "fail2ban", v) }),
		"https": simple("HTTPS off or with a self-signed authority; your own certificate and Let's Encrypt need sudo halos https", []string{"off", "self-signed"},
			func(c Config, v string) []string { return halosArgv(c, "https", v) }),
		"switch": simple("Follow another release channel and stage its newest release (sudo halos switch); it boots at the next restart", []string{"alpha", "stable", "edge", "kernel-next"},
			func(c Config, v string) []string { return halosArgv(c, "switch", v) }),
		"npu": simple("Stage the NPU or no-NPU edition (sudo halos npu); it boots at the next restart", onOffArgs,
			func(c Config, v string) []string { return halosArgv(c, "npu", v) }),
		// Local only: a laptop's certificate must not take the machine back to an older image
		// or restart it over and over.
		"rollback": {about: "Boot the previous image at the next restart (sudo halos rollback); it drops a staged update", local: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "rollback") }},
		"reboot": {about: "Restart the machine into what boots next (sudo halos reboot); Halogen stops for a few minutes", local: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "reboot") }},
		"upgrade": {about: "Download and stage the newest release of this channel (sudo halos upgrade); it boots at the next restart",
			argv: func(c Config, a []string) []string { return halosArgv(c, "upgrade") }},
		"api-key": {about: "Turn the API key check on or off (sudo halos api-key); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "api-key", a[0], "--yes") }},
		"records": {about: "Turn Halogen's request records on or off (sudo halos records); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "records", a[0], "--yes") }},
		"cache": {about: "Turn the prompt cache on disk on or off (sudo halos cache); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "cache", a[0], "--yes") }},
		"web-search": {about: "Web search off or with SearXNG on this machine (sudo halos web-search); your own SearXNG needs sudo halos web-search external", args: [][]string{{"off", "bundled"}}, restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "web-search", a[0], "--yes") }},
		"flash-use": {about: "Serve another Flash checkpoint that is downloaded (sudo halos flash use); restarts Halogen", args: [][]string{nil}, restart: true, check: flashOnDisk,
			argv: func(c Config, a []string) []string { return halosArgv(c, "flash", "use", a[0], "--yes") }},
		"flash-later": {about: "Choose the Flash model Halogen serves from its next start, without a restart; a listed one not downloaded yet is downloaded then (sudo halos flash use --later; first-boot setup's model step)",
			args: [][]string{setupModels},
			argv: func(c Config, a []string) []string { return halosArgv(c, "flash", "use", a[0], "--later") }},
		"preview-use": {about: "Serve one of Halogen's preview models (Inkling-2-Mini or Flint) that is downloaded (sudo halos preview use); restarts Halogen", args: [][]string{nil}, restart: true, check: previewOnDisk,
			argv: func(c Config, a []string) []string { return halosArgv(c, "preview", "use", a[0], "--yes") }},
		"preview-off": {about: "Go back from a preview model to Halogen's regular models (sudo halos preview off); restarts Halogen", restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "preview", "off", "--yes") }},
		"settings-save": {about: "Save the Settings screen's changes together: Halogen's options, the checkpoint, draft heads and saved settings (as sudo halos settings saves them), then restart Halogen once if asked",
			args: [][]string{nil}, restart: true, local: true, check: changesOK,
			argv:  func(c Config, a []string) []string { return []string{c.Halos, "settings", "--apply"} },
			stdin: func(a []string) string { return a[0] }},
		// Downloads (pulljob.go): a job in halogen's service manager, so this action only starts
		// it and the 45-minute limit never meets a long download; Halogen keeps serving.
		"pull": {about: "Download a Flash checkpoint (halOS's list, or a Hugging Face repository), your own NPU checkpoint or a preview model's weights in the background (sudo halos flash pull / model pull / preview pull --detach)",
			args: [][]string{{"flash", "npu", "preview"}, nil}, limit: 2 * time.Minute,
			argv: func(c Config, a []string) []string {
				if a[0] == "npu" {
					return []string{c.Halos, "model", "pull", a[1], "--detach"}
				}
				if a[0] == "preview" {
					return []string{c.Halos, "preview", "pull", a[1], "--detach"}
				}
				return []string{c.Halos, "flash", "pull", a[1], "--detach"}
			}},
		"pull-stop": {about: "Stop a download running in the background (sudo halos pulls stop); what it downloaded is kept for the next try",
			args: [][]string{nil}, limit: 2 * time.Minute,
			argv: func(c Config, a []string) []string { return []string{c.Halos, "pulls", "stop", a[0], "--yes"} }},
		"halogen-restart": {about: "Restart Halogen, so saved settings take effect (sudo halos restart)", restart: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "restart") }},
		"set": {about: "Set one Halogen option in halogen.env (as the settings screen does); takes effect at Halogen's next restart",
			args: [][]string{nil, nil}, native: setOption},
		"unset": {about: "Comment out one Halogen option in halogen.env, so Halogen's default applies at its next restart",
			args: [][]string{nil}, native: setOption},

		// Host settings, local only. halOS shows a dotted name as the API's address, so a
		// laptop must not point apps (and their API key) elsewhere. A laptop that changes the
		// network could cut itself off, and the revert checks only the gateway.
		"hostname": {about: "Set this machine's name (sudo halos hostname)", args: [][]string{nil}, local: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "hostname", a[0]) }},
		"timezone": {about: "Set the time zone the screen and logs show (sudo halos timezone)", args: [][]string{nil},
			argv: func(c Config, a []string) []string { return halosArgv(c, "timezone", a[0]) }},
		"network-dhcp": {about: "Let the router give the wired port its IPv4 address (sudo halos network dhcp)", local: true,
			argv: func(c Config, a []string) []string { return halosArgv(c, "network", "dhcp") }},
		"network-static": {about: "Give the wired port a fixed IPv4 address: <address>/<prefix> <gateway> <dns,...|-> (sudo halos network static)",
			args: [][]string{nil, nil, nil}, local: true,
			argv: func(c Config, a []string) []string {
				if a[2] == "-" {
					return halosArgv(c, "network", "static", a[0], a[1])
				}
				return halosArgv(c, "network", "static", a[0], a[1], a[2])
			}},

		// First-boot setup (accounts.go): the display makes the first admin while none exists.
		"first-admin": {about: "Make the first admin account (only while none exists; first-boot setup on the display)",
			args: [][]string{nil, nil}, native: firstAdmin, local: true, secret: true, setup: true},
		"setup-done": {about: "End first-boot setup (its last step on the display)", native: setupDone, local: true},
		"boot-password": {about: "Set the boot menu password, which guards the recovery boot (sudo halos recovery password)",
			args: [][]string{nil}, local: true, secret: true, limit: 2 * time.Minute,
			argv:  func(c Config, a []string) []string { return []string{c.Halos, "recovery", "password"} },
			stdin: func(a []string) string { return a[0] + "\n" }},

		"disk-passphrase": {about: "Add the disk's recovery passphrase to a disk only the TPM unlocks, then bind the TPM to Secure Boot (sudo halos disk-passphrase set)",
			args: [][]string{nil}, local: true, secret: true, limit: 3 * time.Minute,
			argv:  func(c Config, a []string) []string { return []string{c.Halos, "disk-passphrase", "set"} },
			stdin: func(a []string) string { return a[0] + "\n" }},

		"lockdown": {about: "Lockdown on or off: no SSH and no login prompts; the display's console, laptops and the recovery boot stay (needs the recovery boot)",
			args: [][]string{onOffArgs}, native: lockdownOnOff, local: true}, // local: a laptop's certificate must not reopen SSH

		// Read actions: what halos api prints, for laptops (any role) and the machine.
		"status": {about: "Halogen, the system and halOS's release at a glance (halos api status)",
			data: func(ctx context.Context, c Config, a []string) (any, error) { return apiStatus(ctx, c), nil }},
		"engine": {about: "The engine's live numbers from halos-engine.service (halos api engine)",
			data: func(ctx context.Context, c Config, a []string) (any, error) { return apiEngine(ctx, c) }},
		"settings": {about: "Every setting, its value now and what it takes (halos api settings)",
			data: func(ctx context.Context, c Config, a []string) (any, error) { return apiSettings(ctx, c, "") }},
		"history": {about: "The machine's numbers over a span (halos api history)", args: [][]string{{"1h", "6h", "24h", "7d", "30d"}},
			data: func(ctx context.Context, c Config, a []string) (any, error) { return apiHistory(c, a[0], 120) }},
		"logs": {about: "The last 200 lines of a journal (halos api logs)", args: [][]string{{"halogen", "front-door", "warnings", "everything"}},
			data: func(ctx context.Context, c Config, a []string) (any, error) { return apiLogs(ctx, c, a[0], 200) }},
		"selftest": {about: "Run the selftest, read-only (halos api selftest); one at a time",
			data: func(ctx context.Context, c Config, a []string) (any, error) {
				// Parallel runs would load the machine and break each other (the container
				// check uses one fixed name).
				if !selftestMu.TryLock() {
					return nil, errors.New("busy: a selftest runs already; try again when it ends")
				}
				defer selftestMu.Unlock()
				// Through halosd (laptops, halos do) a result is reused for 10 minutes, so even a
				// read-only device can't keep root's checks and containers running back to back.
				if selftestLast != nil && time.Since(selftestAt) < selftestKeep {
					v := maps.Clone(selftestLast)
					v["cached_seconds"] = int(time.Since(selftestAt).Seconds())
					return v, nil
				}
				v := apiSelftest(ctx, c)
				if _, failed := v["error"]; ctx.Err() == nil && v["summary"] != nil && !failed { // a failed run isn't kept
					selftestLast, selftestAt = v, time.Now()
				}
				return maps.Clone(v), nil
			}},
		"pulls": {about: "The downloads running in the background, and those of the last day (halos pulls)",
			data: func(ctx context.Context, c Config, a []string) (any, error) {
				var v []pullStatus
				if err := runJSON(ctx, 20*time.Second, &v, c.Halos, "pulls", "--json"); err != nil {
					return nil, err
				}
				if v == nil {
					v = []pullStatus{}
				}
				return v, nil
			}},
		"clients": {about: "The devices enrolled for remote access",
			data: clientList, admin: true},
		"accounts": {about: "The accounts (admins and read-only accounts) and their devices",
			data: accountList, admin: true},

		// Accounts (accountmgmt.go): only on the machine, by a signed-in admin.
		"account-add": {about: "Add an account: admin (signs in with a password, set next) or read (no password; its devices only read)",
			args: [][]string{nil, {"admin", "read"}}, local: true, native: addAccount},
		"account-remove": {about: "Remove an account and all its devices (an admin's home folder too)", args: [][]string{nil},
			local: true, native: removeAccount},
		"account-role": {about: "Make an admin read-only: it no longer signs in, and its devices only read",
			args: [][]string{nil, {"admin", "read"}}, local: true, native: setAccountRole},
		"account-password": {about: "Set an admin's password (sudo halos accounts password <name>)", args: [][]string{nil, nil},
			local: true, secret: true, native: setAccountPassword},
		"device-invite": {about: "Make a one-time code (15 minutes) that enrols a device of an account (its role is the account's)",
			args: [][]string{nil, nil}, local: true, native: deviceInvite},

		// Remote access: only on the machine.
		"remote": {about: "Turn remote access for enrolled laptops on or off (port " + remotePort + ", private networks)", args: [][]string{onOffArgs},
			local: true, native: remoteOnOff},
		"client-invite": {about: "Make a one-time code (15 minutes) that enrols a laptop; turns remote access on", args: [][]string{nil, {"admin", "read"}},
			local: true, native: clientInvite},
		"client-remove": {about: "Remove an enrolled laptop: its certificate stops working at once", args: [][]string{nil},
			local: true, native: clientRemove},
	}
	return m
}

// checkArgs checks the count, each choice, and a plain word for free arguments (setOption
// checks an option's value).
func checkArgs(name string, a action, args []string) error {
	if len(args) != len(a.args) {
		return fmt.Errorf("%s takes %d argument(s)", name, len(a.args))
	}
	for i, choices := range a.args {
		v := args[i]
		if choices != nil {
			ok := false
			for _, ch := range choices {
				ok = ok || v == ch
			}
			if !ok {
				return fmt.Errorf("%s: %q isn't one of %s", name, cut(clean(v), 40), strings.Join(choices, ", "))
			}
			continue
		}
		switch {
		case name == "flash-use" && !(validCheckpoint(v) || v == "official" || v == "auto"):
			return fmt.Errorf("%q isn't a checkpoint name", cut(clean(v), 40))
		case name == "preview-use" && !(plainName.MatchString(v) && len(v) <= 96):
			return fmt.Errorf("%q isn't a preview name", cut(clean(v), 40))
		case name == "pull" && args[0] == "preview" && !(plainName.MatchString(v) && len(v) <= 96):
			return fmt.Errorf("%q isn't a listed preview", cut(clean(v), 60))
		case name == "pull" && args[0] != "preview" && (len(v) > 200 || !(hfRepoRe.MatchString(v) || args[0] == "flash" && plainName.MatchString(v) && len(v) <= 96)):
			return fmt.Errorf("%q isn't a Hugging Face repository (owner/name) or a listed checkpoint", cut(clean(v), 60))
		case name == "pull-stop" && !pullIDRe.MatchString(v):
			return fmt.Errorf("%q isn't a download job", cut(clean(v), 20))
		case (name == "set" || name == "unset") && i == 0 && !(validName(v) && strings.HasPrefix(v, "HALOGEN_")):
			return fmt.Errorf("%q isn't a Halogen option", cut(clean(v), 40))
		case name == "hostname" && !validHostName(strings.ToLower(v)):
			return fmt.Errorf("%q isn't a host name", cut(clean(v), 70))
		case name == "timezone" && !validTimeZone(v):
			return fmt.Errorf("%q isn't a time zone name", cut(clean(v), 70))
		case name == "network-static" && i == 2 && v != "-":
			if _, err := parseStatic([]string{"10.0.0.2/24", "10.0.0.1", v}); err != nil {
				return err
			}
		case name == "network-static" && i == 1:
			if _, err := parseStatic(args[:2]); err != nil {
				return err
			}
		case (name == "client-invite" || name == "client-remove") && !clientNameRe.MatchString(v):
			return fmt.Errorf("%q isn't a laptop name: 1 to 32 of a-z, 0-9, dot, dash, underscore", cut(clean(v), 40))
		case name == "account-add" && i == 0:
			if err := adminNameOK(v); err != nil {
				return fmt.Errorf("%q: %v", cut(clean(v), 40), err)
			}
		case (name == "account-remove" || name == "account-role" || name == "account-password" || name == "device-invite") && i == 0 &&
			!loginName.MatchString(v):
			return fmt.Errorf("%q isn't an account name", cut(clean(v), 40))
		case name == "account-password" && i == 1:
			if err := adminPasswordOK(args[0], v); err != nil {
				return fmt.Errorf("the password: %v", err)
			}
		case name == "device-invite" && i == 1 && !clientNameRe.MatchString(v):
			return fmt.Errorf("%q isn't a device name: 1 to 32 of a-z, 0-9, dot, dash, underscore", cut(clean(v), 40))
		case name == "first-admin" && i == 0:
			if err := adminNameOK(v); err != nil {
				return fmt.Errorf("%q: %v", cut(clean(v), 40), err)
			}
		case name == "first-admin" && i == 1:
			if err := adminPasswordOK(args[0], v); err != nil {
				return fmt.Errorf("the password: %v", err)
			}
		case name == "boot-password":
			if err := validBootPassword(v); err != nil {
				return fmt.Errorf("the boot menu password: %v", err)
			}
		case name == "disk-passphrase":
			if err := validDiskPassphrase(v); err != nil {
				return fmt.Errorf("the disk passphrase: %v", err)
			}
		}
	}
	return nil
}

// --- halogen.env, written as the settings screen writes it --------------------------------

// editEnv sets key=value (or comments the key out) as settings-tui's EnvFile does.
func editEnv(text, key, value string, remove bool) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	trim := func(l string) string { return strings.TrimLeftFunc(l, unicode.IsSpace) } // Python's \s and lstrip()
	isActive := func(l string) bool { return strings.HasPrefix(trim(l), key+"=") }
	isCommented := func(l string) bool { return strings.HasPrefix(l, "#") && strings.HasPrefix(trim(l[1:]), key+"=") }
	var active, commented []int
	for i, l := range lines {
		if isActive(l) {
			active = append(active, i)
		} else if isCommented(l) {
			commented = append(commented, i)
		}
	}
	if remove {
		for _, i := range active {
			lines[i] = "#" + trim(lines[i])
		}
		return strings.Join(lines, "\n") + "\n"
	}
	nl := key + "=" + value
	switch {
	case len(active) > 0:
		for _, i := range active[:len(active)-1] {
			lines[i] = "#" + trim(lines[i])
		}
		lines[active[len(active)-1]] = nl
	case len(commented) > 0:
		lines[commented[len(commented)-1]] = nl
	default:
		const marker = "# Set with sudo halos settings"
		has := false
		for _, l := range lines {
			has = has || l == marker || l == "# Set with sudo halogenctl settings" // older releases' wording
		}
		if !has {
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			lines = append(lines, marker)
		}
		lines = append(lines, nl)
	}
	return strings.Join(lines, "\n") + "\n"
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// setOption is the set and unset actions: an allowed option, and a value its kind accepts.
func setOption(ctx context.Context, c Config, a []string) (string, error) {
	key := a[0]
	allowed := false
	if b, err := os.ReadFile(filepath.Join(c.Usr, "options.allowed")); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed = allowed || n == key
		}
	}
	if !allowed {
		return "", fmt.Errorf("%s isn't an option this system passes to Halogen", key)
	}
	if _, ok := envFile(filepath.Join(c.Usr, "locked.env"))[key]; ok {
		return "", fmt.Errorf("%s is fixed by halOS (locked.env); halogen.env can't change it", key)
	}
	remove := len(a) == 1
	if !remove {
		kb, _ := os.ReadFile(filepath.Join(c.Usr, "option-kinds"))
		if why := parseKinds(string(kb))[key].check(a[1]); why != "" {
			return "", fmt.Errorf("the value %s", why)
		}
	}
	path := filepath.Join(c.Configs, "halogen.env")
	before, err := readHalogenExact(ctx, c, path)
	if err != nil {
		return "", err
	}
	value := ""
	if !remove {
		value = a[1]
	}
	after := editEnv(before, key, value, remove)
	if after == before {
		return "Nothing to change: halogen.env already says so.", nil
	}
	if err := writeHalogenFile(ctx, c, path, sum(before), after); err != nil {
		return "", err
	}
	if remove {
		return "Saved: " + key + " is commented out in halogen.env. It takes effect when Halogen restarts.", nil
	}
	return "Saved " + key + "=" + value + " in halogen.env. It takes effect when Halogen restarts.", nil
}

// readHalogenExact reads a whole file as halogen, refusing one over 1 MiB.
func readHalogenExact(ctx context.Context, c Config, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_read", path, strconv.Itoa(readLimit+1)) // _read allows one byte more, to tell
	var out strings.Builder
	cmd.Stdout = &limited{w: &out, n: readLimit + 1}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("couldn't read %s (not a plain file?)", path)
	}
	if out.Len() > readLimit {
		return "", fmt.Errorf("%s is larger than 1 MiB; edit it by hand", path)
	}
	return out.String(), nil
}

// writeHalogenFile replaces a file as halogen, only if it still holds what was read.
func writeHalogenFile(ctx context.Context, c Config, path, before, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_write", path, before)
	cmd.Stdin = strings.NewReader(text)
	var errb strings.Builder
	cmd.Stderr = &limited{w: &errb, n: 4096}
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(clean(errb.String())); msg != "" {
			return errors.New(cut(msg, 200))
		}
		return err
	}
	return nil
}

// writeStep is `halos _write <file> <sha256>`, run as halogen: if the file still has that
// hash, replace it with stdin (at most 1 MiB), mode 0640.
func writeStep(path, want string, in io.Reader) int {
	if !filepath.IsAbs(path) {
		return 2
	}
	dir := filepath.Dir(path)
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		fmt.Fprintln(os.Stderr, "the folder is a link")
		return 1
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "not a plain file")
		return 1
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		fmt.Fprintln(os.Stderr, "not a plain file")
		return 1
	}
	if st.Size() > readLimit {
		f.Close()
		fmt.Fprintln(os.Stderr, "it is larger than 1 MiB; edit it by hand")
		return 1
	}
	h := sha256.New()
	io.Copy(h, io.LimitReader(f, readLimit+1))
	f.Close()
	if hex.EncodeToString(h.Sum(nil)) != want {
		fmt.Fprintln(os.Stderr, "it changed meanwhile, so nothing was saved; try again")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(in, readLimit+1))
	if err != nil || len(data) > readLimit {
		return 1
	}
	syscall.Umask(0o027)
	t, err := os.CreateTemp(dir, filepath.Base(path)+".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "couldn't write beside it")
		return 1
	}
	ok := false
	defer func() {
		if !ok {
			os.Remove(t.Name())
		}
	}()
	if _, err := t.Write(data); err != nil || t.Chmod(0o640) != nil || t.Sync() != nil || t.Close() != nil {
		return 1
	}
	if err := os.Rename(t.Name(), path); err != nil {
		return 1
	}
	ok = true
	return 0
}

// --- the daemon -----------------------------------------------------------------------------

type daemon struct {
	c        Config
	acts     map[string]action
	mu       sync.Mutex // one action at a time
	running  string
	last     time.Time // when the daemon last had something to do
	lastMu   sync.Mutex
	conns    sync.WaitGroup
	allowed  func(uid uint32) bool
	idleTick time.Duration // how often the idle exit is looked at (10 s; tests shorten it)
	logf     func(format string, a ...any)

	// needLogin: a local change needs a login uid, or the display's sign-in from
	// halos-kiosk.service, so a root service with no login can't drive halosd. Off in tests.
	needLogin bool
	fromKiosk func(pid int32) bool
	// auditf writes one audit record naming the admin behind each change; nil in tests.
	auditf func(msg string)
}

func (d *daemon) touch() { d.lastMu.Lock(); d.last = time.Now(); d.lastMu.Unlock() }

func (d *daemon) idleFor() time.Duration {
	d.lastMu.Lock()
	defer d.lastMu.Unlock()
	return time.Since(d.last)
}

func (d *daemon) list(who peer) []ActionInfo {
	var out []ActionInfo
	for _, n := range sortedKeys(map[string]string(func() map[string]string {
		m := map[string]string{}
		for k := range d.acts {
			m[k] = ""
		}
		return m
	}())) {
		a := d.acts[n]
		if !d.may(who, a) {
			continue
		}
		info := ActionInfo{Name: n, About: a.about, Restart: a.restart}
		for _, ch := range a.args {
			if ch == nil {
				ch = []string{"<word>"}
			}
			info.Args = append(info.Args, ch)
		}
		out = append(out, info)
	}
	return out
}

func (d *daemon) handle(ctx context.Context, who peer, req Request) Response {
	r := Response{ID: req.ID}
	if req.Action == "enroll" {
		return d.enrollReq(who, req)
	}
	if who.remote && who.role == "" {
		r.Error = notEnrolled
		return r
	}
	if req.Action == "list" {
		r.OK, r.Actions = true, d.list(who)
		return r
	}
	a, ok := d.acts[req.Action]
	if !ok {
		r.Error = "no such action: " + cut(clean(req.Action), 40)
		return r
	}
	if !d.may(who, a) {
		r.Error = req.Action + " isn't allowed from a laptop with the " + who.role + " role"
		if a.local {
			r.Error = req.Action + " is done on the machine only (its console, or sudo halos do)"
		}
		return r
	}
	if err := checkArgs(req.Action, a, req.Args); err != nil {
		r.Error = err.Error()
		return r
	}
	if a.data != nil { // reads: no lock, so a long action doesn't block them
		dctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		v, err := a.data(dctx, d.c, req.Args)
		if err != nil {
			r.Error, r.Exit = cut(clean(err.Error()), 400), 1
			return r
		}
		r.OK, r.Data = true, mustJSON(v)
		return r
	}
	if !d.mu.TryLock() {
		d.lastMu.Lock()
		r.Error = "busy: another action runs (" + d.running + "); try again when it ends"
		if d.running == "" {
			r.Error = "busy: halosd is stopping after its idle time; try again"
		}
		d.lastMu.Unlock()
		return r
	}
	defer d.mu.Unlock()
	d.lastMu.Lock()
	d.running = req.Action
	d.lastMu.Unlock()
	defer func() { d.lastMu.Lock(); d.running = ""; d.lastMu.Unlock() }()
	shown := req.Action + " " + strings.Join(req.Args, " ")
	if req.Action == "set" {
		shown = "set " + req.Args[0] // a value could be private; the name is enough for the log
	}
	if req.Action == "settings-save" {
		shown = "settings-save " + changesSummary(d.c, req.Args[0]) // names only, never values
	}
	if a.secret {
		shown = strings.TrimSpace(req.Action + " " + strings.Join(req.Args[:len(req.Args)-1], " "))
	}
	if req.For != "" && userRe.MatchString(req.For) && !who.remote && who.user == "" &&
		(!d.needLogin || d.fromKiosk != nil && d.fromKiosk(who.pid)) {
		// Still an admin: one removed or made read-only meanwhile loses the display's sign-in
		// at once, as its devices do (the kiosk otherwise signs out only after 5 or 15 minutes).
		if accountRole(ctx, d.c, req.For) != "admin" {
			d.logf("%s asked for %s: refused, not an admin now", who.text, req.For)
			r.Error = req.For + " isn't an admin now: sign in again (L) as an admin"
			return r
		}
		who.text += ", signed in on the display as " + req.For
		who.user = req.For
		if u, err := user.Lookup(req.For); err == nil {
			who.loginUID = u.Uid
		}
	}
	setupNow := false
	if a.setup && !who.remote && (!d.needLogin || who.loginUID != "" || d.fromKiosk != nil && d.fromKiosk(who.pid)) {
		// First-boot setup: no admin exists yet. The action checks again under the lock.
		setupNow = true
	}
	if d.needLogin && !who.remote && who.user == "" && who.loginUID == "" && !setupNow {
		d.logf("%s asked: %s: refused, no login", who.text, shown)
		r.Error = "halosd makes changes only for someone who logged in (SSH, a console login, " +
			"or the display's sign-in); a service with no login can't"
		return r
	}
	d.logf("%s asked: %s", who.text, shown)
	if d.auditf != nil {
		d.auditf(auditText(who, shown))
	}
	if a.check != nil {
		if err := a.check(ctx, d.c, req.Args); err != nil {
			r.Error, r.Exit = cut(clean(err.Error()), 400), 1
			d.logf("%s: refused", shown)
			return r
		}
	}
	if a.native != nil {
		out, err := a.native(ctx, d.c, req.Args)
		if err != nil {
			r.Error, r.Exit = cut(clean(err.Error()), 400), 1
		} else {
			r.OK, r.Output = true, out
		}
	} else {
		limit := a.limit
		if limit == 0 {
			limit = 45 * time.Minute // switch and upgrade download a whole image
		}
		argv := a.argv(d.c, req.Args)
		if d.needLogin && who.loginUID != "" {
			// Run with the admin's login uid, so the audit rules name the admin.
			argv = append([]string{d.c.Self, "_as-login", who.loginUID}, argv...)
		}
		stdin := ""
		if a.stdin != nil {
			stdin = a.stdin(req.Args)
		}
		r.Output, r.Exit = runActionIn(ctx, limit, argv, who.user, stdin)
		r.OK = r.Exit == 0
	}
	d.logf("%s: exit %d", shown, r.Exit)
	return r
}

// runAction runs one command in its own session with a plain environment, a time limit and
// at most 256 KiB of cleaned output. At the limit the group gets SIGTERM, so the commands'
// own clean-ups can put things back, then SIGKILL 30 s later. user becomes SUDO_USER, which
// halos history records.
func runAction(ctx context.Context, limit time.Duration, argv []string, user string) (string, int) {
	return runActionIn(ctx, limit, argv, user, "")
}

// runActionIn is runAction with stdin as the command's standard input.
func runActionIn(ctx context.Context, limit time.Duration, argv []string, user, stdin string) (string, int) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", "HOME=/root"}
	if user != "" {
		cmd.Env = append(cmd.Env, "SUDO_USER="+user)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		pg := -cmd.Process.Pid
		syscall.Kill(pg, syscall.SIGTERM)
		go func() { time.Sleep(30 * time.Second); syscall.Kill(pg, syscall.SIGKILL) }()
		return nil
	}
	cmd.WaitDelay = 35 * time.Second
	cmd.Stdin = strings.NewReader(stdin)
	var out strings.Builder
	w := &limited{w: &out, n: 256 << 10}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	text := strings.TrimRight(cleanLines(out.String()), "\n")
	var ee *exec.ExitError
	switch {
	case err == nil:
		return text, 0
	case errors.As(err, &ee) && ee.ExitCode() > 0:
		return text, ee.ExitCode()
	case ctx.Err() != nil:
		return text + "\nStopped: it ran longer than " + limit.String() + ".", 124
	}
	return text + "\n" + cut(clean(err.Error()), 200), 1
}

// cleanLines keeps line breaks and cleans each line.
func cleanLines(s string) string {
	ls := strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
	for i, l := range ls {
		ls[i] = clean(l)
	}
	return strings.Join(ls, "\n")
}

// peer is who connected: for the journal, and the login name for halos history.
type peer struct {
	text string // uid, pid and login uid; or the laptop and its address
	user string // the login uid's name, if it is a plain name; remote-<laptop>

	pid      int32  // the caller's process (local socket)
	loginUID string // the caller's login uid, or the display's signed-in admin's uid

	remote         bool   // over the network (mTLS)
	client, serial string // the laptop's certificate, if it showed one
	role           string // its role, looked up again at each request
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// peerUID gives the caller's uid and login uid.
func peerUID(conn net.Conn) (uint32, peer, bool) {
	var p peer
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, p, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, p, false
	}
	var cred *syscall.Ucred
	var cerr error
	raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if cerr != nil || cred == nil {
		return 0, p, false
	}
	p.text = fmt.Sprintf("uid %d, pid %d", cred.Uid, cred.Pid)
	p.pid = cred.Pid
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/loginuid", cred.Pid)); err == nil {
		if l := strings.TrimSpace(string(b)); l != "4294967295" && l != "" {
			p.text += ", login uid " + cut(clean(l), 12)
			if _, err := strconv.ParseUint(l, 10, 32); err == nil {
				p.loginUID = l
			}
			if u, err := user.LookupId(l); err == nil && userRe.MatchString(u.Username) {
				p.user = u.Username
				p.text += " (" + u.Username + ")"
			}
		}
	}
	return cred.Uid, p, true
}

func (d *daemon) serveConn(ctx context.Context, conn net.Conn) {
	defer d.conns.Done()
	defer conn.Close()
	uid, who, ok := peerUID(conn)
	if !ok || !d.allowed(uid) {
		json.NewEncoder(conn).Encode(Response{Error: "not allowed"})
		return
	}
	d.loop(ctx, conn, who)
}

// remoteRole reads an enrolled device's role again. A device of an account takes the account's
// role now (never more than it was enrolled with), runs as that account (SUDO_USER, and the
// login uid the audit records), and stops when the account goes.
func (d *daemon) remoteRole(ctx context.Context, who peer) peer {
	cl, ok := clientFor(d.c.apiDir(), who.serial, who.client, time.Now())
	who.role = ""
	if !ok {
		return who
	}
	who.role = cl.Role
	if cl.Account == "" {
		return who
	}
	switch accountRole(ctx, d.c, cl.Account) {
	case "admin":
	case "read":
		who.role = "read"
	default:
		who.role = ""
		return who
	}
	who.user, who.loginUID = cl.Account, accountUID(cl.Account)
	if rest, ok := strings.CutPrefix(who.text, "laptop "+who.client); ok { // once: who goes round the loop
		who.text = "device " + who.client + " of " + cl.Account + rest
	}
	return who
}

const notEnrolled = "this computer isn't enrolled (or was removed): halos remote enroll <address>"

// loop reads requests and answers them until the client goes.
func (d *daemon) loop(ctx context.Context, conn net.Conn, who peer) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	enc := json.NewEncoder(conn)
	enc.SetEscapeHTML(false) // < > & stay one byte, so 256 KiB of output fits the client's line
	for {
		// Drop a client silent for a minute, so it can't block the idle exit.
		conn.SetReadDeadline(time.Now().Add(time.Minute))
		if !sc.Scan() {
			return
		}
		d.touch()
		var req Request
		var r Response
		if who.remote && !remoteOn(d.c) { // remote access turned off meanwhile
			return
		}
		if who.client != "" { // a laptop removed meanwhile, or past its date, stops here
			who = d.remoteRole(ctx, who)
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			r.Error = "not a request"
		} else {
			r = d.handle(ctx, who, req)
		}
		d.touch()
		conn.SetWriteDeadline(time.Now().Add(time.Minute)) // a client that stops reading is dropped
		if enc.Encode(r) != nil {
			return
		}
	}
}

// listeners are systemd's sockets by name: "local" and, while remote access is on, "remote".
func listeners() (local, remote net.Listener, err error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil, nil, errors.New("halos daemon runs from halosd.socket (systemd hands it the socket)")
	}
	n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	return namedListeners(n, os.Getenv("LISTEN_FDNAMES"), func(i int, name string) *os.File { return os.NewFile(uintptr(3+i), name) })
}

// namedListeners sorts systemd's sockets by name; one without a name counts as local.
func namedListeners(n int, fdnames string, fd func(int, string) *os.File) (local, remote net.Listener, err error) {
	names := strings.Split(fdnames, ":")
	for i := 0; i < n && i < 4; i++ {
		name := "local"
		if i < len(names) && names[i] != "" {
			name = names[i]
		}
		f := fd(i, name)
		l, err := net.FileListener(f)
		f.Close() // FileListener made its own copy
		if err != nil {
			return nil, nil, err
		}
		switch {
		case name == "remote" && remote == nil:
			remote = l
		case name == "local" && local == nil:
			local = l
		default:
			l.Close()
		}
	}
	if local == nil && remote == nil {
		return nil, nil, errors.New("halos daemon got no socket from systemd")
	}
	return local, remote, nil
}

// serve answers on both sockets until ctx ends or it has been idle that long.
func (d *daemon) serve(ctx context.Context, l net.Listener, idle time.Duration, remote ...net.Listener) error {
	d.touch()
	var ls []net.Listener
	if l != nil {
		ls = append(ls, l)
	}
	ls = append(ls, remote...)
	closeAll := func() {
		for _, x := range ls {
			x.Close()
		}
	}
	go func() {
		tick := d.idleTick
		if tick == 0 {
			tick = 10 * time.Second
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				closeAll()
				return
			case <-t.C:
				if idle > 0 && d.idleFor() > idle && d.mu.TryLock() {
					closeAll() // systemd starts it again at the next connection
					d.mu.Unlock()
					return
				}
			}
		}
	}()
	errs := make(chan error, len(ls))
	for i, x := range ls {
		isRemote := l == nil || i > 0
		go func(x net.Listener) {
			for {
				conn, err := x.Accept()
				if err != nil && isTemporary(err) {
					time.Sleep(100 * time.Millisecond) // out of file descriptors and the like: wait, don't stop
					continue
				}
				if err != nil {
					closeAll() // one failing ends both, so systemd starts it afresh
					if errors.Is(err, net.ErrClosed) {
						err = nil
					}
					errs <- err
					return
				}
				d.touch()
				d.conns.Add(1)
				if isRemote {
					go d.serveRemote(ctx, conn)
				} else {
					go d.serveConn(ctx, conn)
				}
			}
		}(x)
	}
	var first error
	for range ls {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	d.conns.Wait()
	return first
}

func daemonMain(c Config) int {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "halos daemon runs as root, from halosd.socket")
		return 2
	}
	l, remote, err := listeners()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	var rs []net.Listener
	if remote != nil {
		if err := ensurePKI(c.apiDir(), time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "halos daemon: remote access stays closed:", err)
			remote.Close()
		} else {
			rs = append(rs, remote)
		}
	}
	d := &daemon{c: c, acts: actions(), allowed: func(uid uint32) bool { return uid == 0 },
		logf:      func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) },
		needLogin: true, fromKiosk: func(pid int32) bool { return inUnit(pid, "halos-kiosk.service") },
		auditf: func(msg string) {
			if err := auditUser(msg); err != nil {
				fmt.Fprintln(os.Stderr, "halos daemon: no audit record:", cut(clean(err.Error()), 120))
			}
		}}
	if err := d.serve(context.Background(), l, 10*time.Minute, rs...); err != nil {
		fmt.Fprintln(os.Stderr, "halos daemon:", err)
		return 1
	}
	return 0
}

// --- the client side ------------------------------------------------------------------------

// call sends one request to halosd and waits for its answer.
func call(ctx context.Context, sock string, req Request) (Response, error) {
	var r Response
	var dl net.Dialer
	conn, err := dl.DialContext(ctx, "unix", sock)
	if err != nil {
		return r, fmt.Errorf("halosd doesn't answer (%s)", cut(clean(err.Error()), 120))
	}
	defer conn.Close()
	go func() { <-ctx.Done(); conn.Close() }()
	// halosd may refuse before reading, so a failed write counts only if no answer comes.
	werr := json.NewEncoder(conn).Encode(req)
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	if !sc.Scan() {
		if werr != nil {
			return r, werr
		}
		if err := sc.Err(); err != nil {
			return r, fmt.Errorf("halosd's answer couldn't be read (%s)", cut(clean(err.Error()), 120))
		}
		return r, errors.New("halosd closed the connection")
	}
	if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
		return r, err
	}
	r.Output, r.Error = cut(cleanLines(r.Output), 256<<10), cut(clean(r.Error), 400)
	return r, nil
}

// isTemporary: an accept error that passes (EMFILE, ENFILE, ECONNABORTED, ENOBUFS, ENOMEM).
func isTemporary(err error) bool {
	for _, e := range []syscall.Errno{syscall.EMFILE, syscall.ENFILE, syscall.ECONNABORTED, syscall.ENOBUFS, syscall.ENOMEM} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}
