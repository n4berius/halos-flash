package main

// The Settings screen: halOS's own switches and every Halogen option, as they are now, each
// with what it takes and the command that changes it today. Enter opens an editor that checks
// a new value the way the settings screen (halos settings) does, and keeps it as a preview:
// nothing is written. Saving comes later (a root service with a fixed list of actions); the
// editor and its checks are the part that stays.

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Kind is one line of /usr/share/halogen/option-kinds: what an option takes.
type Kind struct {
	Kind    string // onoff, choice, int, dec, form, text
	Choices []Choice
	Lo, Hi  string // int and dec: either may be empty
	Form    *regexp.Regexp
	Not     *regexp.Regexp // forms of the shape (?!.*(X)).{a,b}: X must not appear
	NotLen  [2]int
	MaxLen  int
	Presets []string
	Hint    string
	// Then: a second value asked after this one (an account, then a device name or a
	// password); the row's value is both, joined by a NUL. Secret: typed without echo, twice,
	// and checked as an account's password for the first value.
	Then   *Kind
	Secret bool
}

type Choice struct{ Value, Label string }

var (
	lookAhead = regexp.MustCompile(`^\(\?!\.\*(.+)\)\.\{([0-9]+),([0-9]+)\}$`)
	intRe     = regexp.MustCompile(`^-?[0-9]+$`)
	decRe     = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
)

const maxValue = 4096

func parseKinds(text string) map[string]*Kind {
	out := map[string]*Kind{}
	for _, l := range strings.Split(text, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) < 3 || !validName(f[0]) {
			continue
		}
		for len(f) < 5 {
			f = append(f, "")
		}
		k := &Kind{Kind: f[1], MaxLen: maxValue, Hint: cut(clean(f[4]), 200)}
		for _, p := range strings.Split(f[3], "|") {
			if p != "" {
				k.Presets = append(k.Presets, cut(clean(p), 80))
			}
		}
		switch f[1] {
		case "onoff", "choice":
			for _, part := range strings.Split(f[2], "|") {
				v, label, _ := strings.Cut(part, "=")
				if v != "" {
					k.Choices = append(k.Choices, Choice{cut(clean(v), 80), cut(clean(label), 120)})
				}
			}
		case "int", "dec":
			k.Lo, k.Hi, _ = strings.Cut(f[2], "..")
		case "form":
			// Python's re and Go's RE2 agree on the simple forms option-kinds uses. RE2 has no
			// look-ahead, so the one form that uses it, "(?!.*(X)).{a,b}" (no X, a to b
			// characters), is checked in two steps; any other form RE2 can't compile is checked
			// when it is saved.
			if re, err := regexp.Compile(`^(?:` + f[2] + `)$`); err == nil {
				k.Form = re
			} else if m := lookAhead.FindStringSubmatch(f[2]); m != nil {
				lo, _ := strconv.Atoi(m[2])
				hi, _ := strconv.Atoi(m[3])
				if re, err := regexp.Compile(m[1]); err == nil && lo <= hi {
					k.Not, k.NotLen = re, [2]int{lo, hi}
				}
			}
		case "text":
			if n, err := strconv.Atoi(f[2]); err == nil && n > 0 {
				k.MaxLen = n
			}
		default:
			continue
		}
		out[f[0]] = k
	}
	return out
}

// unmatchedQuote is render-config's rule: one pair of matching quotes around a value is
// taken off, and what is left must not start with a quote, so the env file Halogen's
// container reads never holds a line that begins an open quote.
func unmatchedQuote(v string) bool {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		v = v[1 : len(v)-1]
	}
	return strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'")
}

// check says why a value isn't accepted, or "" when it is (the settings screen's Kind.check).
func (k *Kind) check(v string) string {
	// The old settings screen's value_ok first: one printable line, no space at either end.
	if strings.ContainsAny(v, "\n\r") || clean(v) != v {
		return "has characters a setting can't hold"
	}
	if strings.TrimSpace(v) != v {
		return "starts or ends with a space"
	}
	if utf8.RuneCountInString(v) > maxValue {
		return fmt.Sprintf("is longer than %d characters", maxValue)
	}
	if unmatchedQuote(v) {
		return "starts with a quote that isn't closed (render-config would ignore it)"
	}
	if k == nil {
		return ""
	}
	switch {
	case len(k.Choices) > 0:
		var vs []string
		for _, c := range k.Choices {
			if c.Value == v {
				return ""
			}
			vs = append(vs, c.Value)
		}
		return "isn't one of: " + strings.Join(vs, ", ")
	case k.Kind == "int" || k.Kind == "dec":
		if k.Kind == "int" && !intRe.MatchString(v) {
			return "isn't a whole number"
		}
		if k.Kind == "dec" && !decRe.MatchString(v) {
			return "isn't a number (a dot for decimals, such as 0.7)"
		}
		n, _ := strconv.ParseFloat(v, 64)
		if lo, err := strconv.ParseFloat(k.Lo, 64); err == nil && (n < lo || lo >= 0 && strings.HasPrefix(v, "-")) {
			return "is below " + k.Lo
		}
		if hi, err := strconv.ParseFloat(k.Hi, 64); err == nil && n > hi {
			return "is above " + k.Hi
		}
	case k.Not != nil:
		if n := utf8.RuneCountInString(v); n < k.NotLen[0] || n > k.NotLen[1] || k.Not.MatchString(v) {
			return fmt.Sprintf("must be %d to %d characters without %s", k.NotLen[0], k.NotLen[1], k.Not.String())
		}
	case k.Kind == "form" && k.Form == nil:
		return "" // checked when it is saved
	case k.Form != nil:
		if !k.Form.MatchString(v) {
			if len(k.Presets) > 0 {
				return "doesn't have the right form, such as " + k.Presets[0]
			}
			return "doesn't have the right form"
		}
	case utf8.RuneCountInString(v) > k.MaxLen:
		return fmt.Sprintf("is longer than %d characters", k.MaxLen)
	}
	return ""
}

// takes is one line on what the option accepts.
func (k *Kind) takes() string {
	if k == nil {
		return "any one-line value"
	}
	switch {
	case len(k.Choices) > 0:
		var p []string
		for _, c := range k.Choices {
			if c.Label != "" {
				p = append(p, c.Value+" ("+c.Label+")")
			} else {
				p = append(p, c.Value)
			}
		}
		return strings.Join(p, ", ")
	case k.Kind == "int" || k.Kind == "dec":
		what := "a whole number"
		if k.Kind == "dec" {
			what = "a number"
		}
		switch {
		case k.Lo != "" && k.Hi != "":
			return what + " from " + k.Lo + " to " + k.Hi
		case k.Lo != "":
			return what + ", " + k.Lo + " or more"
		case k.Hi != "":
			return what + ", at most " + k.Hi
		}
		return what
	case k.Not != nil:
		return fmt.Sprintf("text of %d to %d characters", k.NotLen[0], k.NotLen[1])
	case k.Kind == "form":
		return "a value of the form shown below"
	}
	return fmt.Sprintf("text, up to %d characters", k.MaxLen)
}

// Setting is one line of the Settings screen.
type Setting struct {
	Group   string
	Name    string // HALOGEN_* for Halogen's options, a plain name for halOS's switches
	Value   string // now; "" = not set
	Source  string // halogen.env, halOS's template, Halogen's default, fixed by halOS, ignored, or a file of halOS's
	Default string
	About   string
	Command string // what changes it today
	Kind    *Kind
}

func (s Setting) option() bool { return strings.HasPrefix(s.Name, "HALOGEN_") }

// templateOption is one option of the edition's halogen.env.default, in its order.
type templateOption struct {
	Name, Section, About, Default, HalOS string
	HasHalOS                             bool
}

var defaultRe = regexp.MustCompile(`^# (.*?)\s*Default: (.*)$`)

func parseTemplate(text string) []templateOption {
	var out []templateOption
	seen := map[string]bool{}
	section, prev := "", ""
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			section, prev = strings.TrimSpace(line[3:]), ""
			continue
		}
		hash := strings.HasPrefix(line, "#")
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "#"), "=")
		if ok && validName(k) && strings.HasPrefix(k, "HALOGEN_") && !strings.HasPrefix(line, "# ") {
			o := templateOption{Name: k, Section: section}
			if d := defaultRe.FindStringSubmatch(prev); d != nil {
				o.About, o.Default = d[1], strings.TrimSpace(d[2])
			} else if strings.HasPrefix(prev, "# ") {
				o.About = prev[2:]
			}
			o.About = strings.TrimRight(o.About, ". ")
			if o.About != "" {
				o.About += "."
			}
			if !hash {
				o.HalOS, o.HasHalOS = v, true
			}
			if !seen[k] {
				seen[k] = true
				out = append(out, o)
			}
		}
		if strings.HasPrefix(line, "# ") {
			prev = line
		} else {
			prev = ""
		}
	}
	return out
}

// fileWord is the first line of a root-owned file of halOS's, cut to plain characters; "" when
// it isn't a plain file.
func fileWord(path string) string {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 4096)
	if !sc.Scan() {
		return ""
	}
	return cut(strings.TrimSpace(clean(sc.Text())), 120)
}

// envFile reads KEY=VALUE lines of one of root's small files under /etc/halos.
func envFile(path string) map[string]string {
	out := map[string]string{}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok && !strings.HasPrefix(k, "#") {
			out[k] = cut(clean(strings.Trim(v, `"'`)), 300)
		}
	}
	return out
}

var (
	hostFormRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
	netFormRe  = regexp.MustCompile(`^(dhcp|static [0-9./]{9,18} [0-9.]{7,15}( [0-9.,]{7,47})?)$`)
)

// hostNetwork: the default route's device and how its IPv4 is set, as NetworkManager says.
func hostNetwork(ctx context.Context, c Config) string {
	dev, gw := defaultRoute(filepath.Join(c.Proc, "net/route"), "")
	if dev == "" {
		return "no default route"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := command(ctx, "nmcli", "--terse", "-g", "IP4.ADDRESS", "device", "show", dev).Output()
	addr := cut(clean(strings.ReplaceAll(strings.TrimSpace(firstLine(string(out))), " | ", ",")), 60)
	method := ""
	if u, _ := command(ctx, "nmcli", "--terse", "-g", "GENERAL.CONNECTION", "device", "show", dev).Output(); len(strings.TrimSpace(string(u))) > 0 {
		m, _ := command(ctx, "nmcli", "--terse", "-g", "ipv4.method", "connection", "show", "id", unescapeNM(strings.TrimSpace(string(u)))).Output()
		switch strings.TrimSpace(string(m)) {
		case "auto":
			method = "dhcp"
		case "manual":
			method = "static"
		}
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s on %s via %s", or(method, "?"), or(addr, "no address"), dev, gw))
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

var (
	onOffKind = &Kind{Kind: "choice", Choices: []Choice{{"on", ""}, {"off", ""}}}
	nameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)
)

// halosSettings: halOS's own switches, read where the halos commands keep them.
func halosSettings(ctx context.Context, c Config, o OSInfo, h HalogenStatus) []Setting {
	const g = "halOS"
	var out []Setting
	add := func(group, name, value, source, def, about, command string, k *Kind) {
		out = append(out, Setting{Group: group, Name: name, Value: value, Source: source, Default: def, About: about, Command: command, Kind: k})
	}
	ch := "none (pinned to this release)"
	if o.Channel != nil {
		ch = *o.Channel
	}
	add(g, "Update channel", ch, "bootc", "", "Which releases upgrade follows. Releases are alpha or stable (no rc or beta any more); edge and kernel-next follow branches.",
		"sudo halos switch <channel>", &Kind{Kind: "choice", Choices: []Choice{{"alpha", "newest releases, least tested"},
			{"stable", "tested releases"}, {"edge", "every change on main"}, {"kernel-next", "edge with Fedora's test kernel"}}})
	// Updates: the display has no shell, so updating, restarting and undoing happen here.
	const ug = "Updates"
	staged := "nothing staged"
	if o.Staged != nil {
		staged = "staged: " + plainDep(o.Staged) + ", boots at the next restart"
	}
	add(ug, "Update", staged, "bootc", "", "Downloads the newest release of the channel and stages it; it boots at the next restart, and nothing stops before that.",
		"sudo halos upgrade", &Kind{Kind: "choice", Choices: []Choice{{"download", "download and stage the newest release"}}})
	next := "the same image"
	switch {
	case o.RollbackQueued && o.Rollback != nil:
		next = plainDep(o.Rollback) + " (rollback queued)"
	case o.Staged != nil:
		next = plainDep(o.Staged) + " (update staged)"
	}
	add(ug, "Restart the machine", "boots "+next, "bootc", "", "Restarts the machine into what boots next. Halogen stops until the machine is back, a few minutes, and background downloads end; it waits while Halogen downloads its models.",
		"sudo halos reboot", &Kind{Kind: "choice", Choices: []Choice{{"restart", "restart now"}}})
	undo := "nothing to go back to"
	switch {
	case o.RollbackQueued:
		undo = "queued: the previous image boots at the next restart"
	case o.Rollback != nil:
		undo = "the previous image: " + plainDep(o.Rollback)
	}
	add(ug, "Undo the last update", undo, "bootc", "", "Boots the previous image at the next restart. With an update staged, it drops that update and also goes back to the image before the one that runs now. Restart the machine afterwards to use it.",
		"sudo halos rollback", &Kind{Kind: "choice", Choices: []Choice{{"undo", "boot the previous image at the next restart"}}})
	add(g, "Edition", orDash(o.Edition), "the image", "", "npu uses the NPU (and keeps the IOMMU on); no-npu turns the IOMMU off for faster prefill, which lets plugged-in devices read memory.",
		"sudo halos npu on|off", &Kind{Kind: "choice", Choices: []Choice{{"npu", ""}, {"no-npu", ""}}})

	saved := fileWord(filepath.Join(c.Etc, "halos/platform-profile"))
	now := readWord(filepath.Join(c.Sys, "firmware/acpi/platform_profile"))
	pk := &Kind{Kind: "choice", MaxLen: maxValue}
	pc, _ := os.ReadFile(filepath.Join(c.Sys, "firmware/acpi/platform_profile_choices"))
	for _, p := range strings.Fields(cut(string(pc), 400)) {
		if p == "low-power" || p == "balanced" || p == "performance" {
			pk.Choices = append(pk.Choices, Choice{p, ""})
		}
	}
	src := "/etc/halos/platform-profile"
	if saved == "" {
		saved, src = "performance", "halOS's default"
	}
	val := saved
	if now != "" && now != saved {
		val += " (the firmware says " + now + ")"
	}
	if now == "" {
		val = "not offered by this firmware"
	}
	add(g, "Power profile", val, src, "performance", "The firmware's power profile, set at every boot. performance read prompts about 22% faster on freyja than balanced.",
		"sudo halos power <low-power|balanced|performance>", pk)

	hs := envFile(filepath.Join(c.Etc, "halos/https.env"))
	mode := hs["HALOS_HTTPS"]
	if mode == "" {
		mode = "off"
	}
	if n := hs["HALOS_HTTPS_NAMES"]; n != "" && mode != "off" {
		mode += " (" + n + ")"
	}
	add(g, "HTTPS", mode, "/etc/halos/https.env", "off", "HTTPS on ports 8731 and 8730: a self-signed authority, your own certificate, or Let's Encrypt.",
		"sudo halos https self-signed|custom <cert> <key>|letsencrypt <provider> <name>|off",
		&Kind{Kind: "choice", Choices: []Choice{{"off", ""}, {"self-signed", ""}, {"custom", ""}, {"letsencrypt", ""}}})

	add(g, "fail2ban", onOff(systemUnit(ctx, c, "is-enabled", "fail2ban.service") == "enabled"), "systemd", "on",
		"Shuts out addresses that fail SSH logins or the API key too often (private networks exempt).", "sudo halos fail2ban on|off", onOffKind)

	add(g, "SSH passwords", onOff(!exists(filepath.Join(c.Etc, "ssh/sshd_config.d/20-halos-keys-only.conf"))), "/etc/ssh/sshd_config.d", "on",
		"Whether SSH accepts passwords. Off means keys only (it needs a key of yours first).", "sudo halos ssh-passwords on|off", onOffKind)

	add(g, "SSH unlock", onOff(exists(filepath.Join(c.VarLib, "ssh-unlock.sums"))), "/var/lib/halos", "off",
		"Type the disk passphrase over SSH at boot (keys on the EFI partition).", "sudo halos ssh-unlock on --github <user>|off", onOffKind)

	tang := "off"
	if b, err := os.ReadFile(filepath.Join(c.VarLib, "tang-unlock.keys")); err == nil {
		var urls []string
		for _, l := range strings.Split(string(b), "\n") {
			if u, _, ok := strings.Cut(l, " "); ok && len(urls) < 8 {
				urls = append(urls, cut(clean(u), 80))
			}
		}
		if len(urls) > 0 {
			tang = "on (" + strings.Join(urls, ", ") + ")"
		}
	}
	add(g, "Tang unlock", tang, "/var/lib/halos", "off", "Unlock the disk at boot from a tang server on your network, with or without the TPM.",
		"sudo halos tang-unlock on <url>... [--tpm and|or|off]|off", onOffKind)

	ups := "off"
	if t := upsTarget(filepath.Join(c.Etc, "ups/upsmon.conf")); t != "" {
		ups = t
		if systemUnit(ctx, c, "is-enabled", "nut-monitor.service") != "enabled" {
			ups += " (not started at boot)"
		}
	}
	add(g, "UPS", ups, "/etc/ups/upsmon.conf", "off", "Shut down cleanly when the UPS that TrueNAS (or another NUT server) watches runs low.",
		"sudo halos ups on <ups>@<host>|off", nil)

	const mg = "This machine"
	host := ""
	if b, err := os.ReadFile(filepath.Join(c.Etc, "hostname")); err == nil {
		host = cut(clean(strings.TrimSpace(firstLine(string(b)))), 70)
	}
	if host == "" {
		host, _ = os.Hostname()
		host = cut(clean(host), 70)
	}
	add(mg, "Host name", host, "/etc/hostname", "", "This machine's name on the network: a-z, 0-9 and dashes, dots for a full name such as ai.example.lan. Only at the machine.",
		"sudo halos hostname <name>", &Kind{Kind: "form", Form: hostFormRe, MaxLen: 63, Hint: "a-z, 0-9 and dashes; dots between parts"})
	tz := "UTC"
	if l, err := os.Readlink(filepath.Join(c.Etc, "localtime")); err == nil {
		if _, z, ok := strings.Cut(l, "zoneinfo/"); ok && validTimeZone(z) {
			tz = z
		}
	}
	add(mg, "Time zone", tz, "/etc/localtime", "UTC", "The time zone the screen and logs show times in. The clock itself is kept in UTC.",
		"sudo halos timezone <Area/City>", &Kind{Kind: "form", Form: tzRe, MaxLen: 98,
			Presets: []string{"UTC", "Europe/London", "Europe/Berlin", "America/New_York", "America/Chicago", "America/Los_Angeles", "Asia/Tokyo", "Australia/Sydney"},
			Hint:    "Area/City, such as Europe/Berlin (sudo halos timezone list shows them)"})
	add(mg, "Network (IPv4)", hostNetwork(ctx, c), "NetworkManager", "dhcp",
		"The wired port's IPv4: dhcp, or static <address>/<prefix> <gateway> [<dns>,...] (IPv4 name servers). If the gateway doesn't answer within 30 seconds the old settings come back. Only at the machine.",
		"sudo halos network dhcp|static <address>/<prefix> <gateway> [<dns>,...]",
		&Kind{Kind: "form", Form: netFormRe, MaxLen: 120, Presets: []string{"dhcp"},
			Hint: "dhcp, or static 192.168.1.20/24 192.168.1.1 [192.168.1.1,9.9.9.9]"})

	const ag = "Accounts"
	accts, aerr := listAccounts(ctx, c)
	var summary []string
	all, adminsK, withDev := &Kind{Kind: "choice"}, &Kind{Kind: "choice"}, &Kind{Kind: "choice"}
	for _, a := range accts {
		if len(summary) >= 50 {
			break
		}
		what := a.Role
		if a.Role == "admin" && !a.Password {
			what += ", no password"
		}
		if n := len(a.Devices); n > 0 {
			what += fmt.Sprintf(", %d device", n) + map[bool]string{true: "s", false: ""}[n > 1]
		}
		summary = append(summary, a.Name+" ("+what+")")
		ch := Choice{a.Name, what}
		all.Choices = append(all.Choices, ch)
		withDev.Choices = append(withDev.Choices, ch)
		if a.Role == "admin" {
			adminsK.Choices = append(adminsK.Choices, ch)
		}
	}
	list := strings.Join(summary, ", ")
	if aerr != nil {
		list = "couldn't be read: " + cut(clean(aerr.Error()), 80)
	}
	acctName := func(hint string) *Kind {
		return &Kind{Kind: "form", Form: loginName, MaxLen: 32, Hint: hint}
	}
	add(ag, "Add an admin", "", "", "", "An admin signs in on this display (and over SSH while SSH is on) with a password, "+
		"and its devices may read and change. Set its password next.", "sudo halos accounts add <name> admin",
		acctName("a name: a-z, 0-9, - and _, starting with a letter"))
	add(ag, "Add a read-only account", "", "", "", "An account with no password: it never signs in, and its devices only read. "+
		"For a person who only watches, or an always-on dashboard such as Grafana (a device with a certificate).",
		"sudo halos accounts add <name> read", acctName("a name: a-z, 0-9, - and _, starting with a letter"))
	pwK := *adminsK
	pwK.Then = &Kind{Kind: "text", Secret: true}
	add(ag, "Set a password", "", "", "", "Sets an admin's password: typed twice, never shown.",
		"sudo halos accounts password <name>", &pwK)
	add(ag, "Make an admin read-only", "", "", "", "It no longer signs in, and its devices only read. Another admin with a password must remain.",
		"sudo halos accounts read-only <name>", adminsK)
	add(ag, "Remove an account", list, "accounts", "", "The accounts halOS manages. Removing one also removes its devices; "+
		"an admin's home folder goes too. Another admin with a password must remain.", "sudo halos accounts remove <name>", all)

	const rg = "Remote access (devices)"
	add(rg, "Remote access", remoteState(ctx, c), "/etc/halos/remote-access", "off",
		"Lets enrolled devices reach halosd over mTLS on port "+remotePort+", from private networks only (halos remote on a laptop).",
		"sudo halos do remote on|off", onOffKind)
	ik := *withDev
	ik.Then = &Kind{Kind: "form", Form: clientNameRe, MaxLen: 32, Hint: "a name for the device: a-z, 0-9, . _ -"}
	add(rg, "Invite a device", "", "", "", "Shows a one-time code (15 minutes) for a device of an account: a laptop, or a "+
		"dashboard such as Grafana. It reads (and changes, for an admin) as that account. On a laptop: halos remote enroll <address>, then type the code.",
		"sudo halos accounts invite <account> <device>", &ik)
	cs, _ := loadClients(c.apiDir())
	var names []string
	rk := &Kind{Kind: "choice"}
	for _, cl := range cs {
		if clientNameRe.MatchString(cl.Name) && len(names) < 50 {
			who := cut(clean(cl.Role), 8)
			if cl.Account != "" {
				who = cut(clean(cl.Account), 32)
			}
			names = append(names, cl.Name+" ("+who+")")
			rk.Choices = append(rk.Choices, Choice{cl.Name, who + ", until " + cl.NotAfter.Format("2006-01-02")})
		}
	}
	add(rg, "Remove a device", strings.Join(names, ", "), "/var/lib/halos/api/clients.json", "",
		"Enrolled devices and their accounts. Removing one stops its certificate at once.", "sudo halos do client-remove <name>", rk)

	const lg = "Lockdown and recovery"
	add(lg, "Lockdown", lockdownState(c), "/etc/halos/lockdown", "off",
		"No SSH and no login prompt on the other screens: the ways in are this console, enrolled laptops and the recovery boot. Needs the recovery boot.",
		"sudo halos do lockdown on|off", onOffKind)
	add(lg, "Recovery boot", recoveryState(c).String(), "/boot/grub2", "off",
		"A boot menu password, and a menu entry only it opens: it restarts into a root shell on the display. Set it at the machine, where the password is typed.",
		"sudo halos recovery password", nil)

	const modelG = modelGroup // values from halos settings --state (halsetup.go): the list draws them
	add(modelG, rowFlash, "", "/srv/configs/flash-checkpoint", "auto",
		"The model Halogen serves on the GPU: auto (by memory), Peonist's official Qwen3.8-Flash-Next, Qwen3.8-27B, Qwen4-35B-A3B or a fine-tune, by family and author.",
		"sudo halos flash use <name>", nil)
	add(modelG, rowDrafter, "", "/srv/configs/flash-drafter", "official",
		"The draft head of each of your own Qwen3.8-Flash-Next checkpoints: Peonist's official one, the checkpoint's own (off), or a file its repository ships.",
		"sudo halos flash drafter <checkpoint> official|off|<file>", nil)
	add(modelG, rowNPU, "", "halogen.env (HALOGEN_NPU_MODELS)", "",
		"The models that run on the NPU beside the Flash model: halOS's list of Halogen's models and your own NPU checkpoints.",
		"the Settings screen (sudo halos settings), or HALOGEN_NPU_MODELS in halogen.env", nil)
	add(modelG, rowProfiles, "", "/srv/configs/profiles", "",
		"Settings kept under a name (the Flash checkpoint, the NPU models and halogen.env's options) to go back to later.",
		"the Settings screen (sudo halos settings)", nil)
	add(modelG, rowPreview, "", "/etc/halos/preview", "off",
		"Peonist's preview images: Inkling-2-Mini (and johnlockejrr's fine-tunes of it) or Flint, served instead of the regular models. Download, switch and go back here.",
		"sudo halos preview list|pull|use|off", nil)
	add(modelG, rowPulls, "", "halos pulls", "",
		"Checkpoint downloads running in the background (Halogen keeps serving), and those of the last day: how far each is, how it ended.",
		"sudo halos pulls", nil)

	const hg = "Halogen switches"
	add(hg, "API key", h.APIKey, "/etc/halos/api-key-off", "on", "Whether the API asks for the key. Off lets anyone who reaches port 8731 use it.",
		"sudo halos api-key on|off", onOffKind)
	add(hg, "Request records", onOff(exists(filepath.Join(c.Etc, "containers/systemd/users/970/halogen.container.d/20-records.conf"))),
		"a Quadlet drop-in", "off", "Halogen's own record of each request in /srv/logs/halogen (text off unless HALOGEN_RECORD_TEXT says).",
		"sudo halos records on|off", onOffKind)
	cache := !exists(filepath.Join(c.Etc, "containers/systemd/users/halogen.container.d/15-prompt-cache.conf"))
	if cache {
		if t, err := readHalogenFile(ctx, c, filepath.Join(c.Configs, "prompt-cache")); err == nil && strings.TrimSpace(firstLine(t)) == "off" {
			cache = false
		}
	}
	add(hg, "Prompt cache on disk", onOff(cache), "/srv/configs/prompt-cache", "on",
		"Keeps prompts Halogen has read in /srv/models/.prompt-cache, so a repeat is answered without reading it again.",
		"sudo halos cache on|off|clear", onOffKind)
	ws := "off"
	if exists(filepath.Join(c.Etc, "containers/systemd/users/970/halogen.container.d/30-web-search.conf")) {
		e := envFile(filepath.Join(c.Etc, "halos/web-search.env"))
		switch e["HALOS_WEB_SEARCH"] {
		case "bundled":
			ws = "bundled (SearXNG on this machine)"
		case "external":
			ws = "external (" + e["HALOS_SEARCH_UPSTREAM"] + ")"
		default:
			ws = "unknown"
		}
	}
	add(hg, "Web search", ws, "/etc/halos/web-search.env", "off", "The web_search tool for /v1/messages, through SearXNG on this machine or your own.",
		"sudo halos web-search bundled|external <url>|off",
		&Kind{Kind: "choice", Choices: []Choice{{"off", ""}, {"bundled", ""}, {"external", "your SearXNG"}}})
	return out
}

// upsTarget is the <ups>@<host> halos ups on wrote, never the rest of the line (it holds the
// password). Only a file with halOS's first line counts, as the ups helper's target.
func upsTarget(path string) string {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(b), "\n")
	// The ups helper's first line; older releases wrote halosctl in it.
	if len(lines) == 0 || (lines[0] != "# halOS: written by sudo halos ups on (halOS)." && lines[0] != "# halOS: written by sudo halosctl ups on (halOS).") {
		return ""
	}
	for _, l := range lines {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MONITOR" {
			return keepOnly(cut(f[1], 120), letterDigits+"_.@:[]-")
		}
	}
	return ""
}

// halogenSettings: every option of the edition's template, with halogen.env's value (read as
// halogen), then halOS's fixed ones and lines halogen.env has that Halogen will ignore.
func halogenSettings(ctx context.Context, c Config) ([]Setting, error) {
	tb, err := os.ReadFile(filepath.Join(c.Usr, "halogen.env.default"))
	if err != nil {
		return nil, err
	}
	kb, _ := os.ReadFile(filepath.Join(c.Usr, "option-kinds"))
	kinds := parseKinds(string(kb))
	env, envErr := readHalogenFile(ctx, c, filepath.Join(c.Configs, "halogen.env"))
	set, _, _ := envLines(env)
	lb, _ := os.ReadFile(filepath.Join(c.Usr, "locked.env"))
	locked, _, _ := envLines(string(lb))
	allowed := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(c.Usr, "options.allowed")); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed[n] = true
		}
	}
	var out []Setting
	known := map[string]bool{}
	for _, o := range parseTemplate(string(tb)) {
		known[o.Name] = true
		s := Setting{Group: "Halogen: " + cut(clean(o.Section), 40), Name: o.Name, About: cut(clean(o.About), 600),
			Default: cut(clean(o.Default), 200), Kind: kinds[o.Name],
			Command: "sudo halos settings (or sudoedit /srv/configs/halogen.env), then restart Halogen"}
		if o.HasHalOS {
			s.Default = cut(clean(o.HalOS), 200) + " (halOS), Halogen's: " + orDash(s.Default)
		}
		switch v, ok := set[o.Name]; {
		case ok:
			s.Value, s.Source = v, "halogen.env"
		case o.HasHalOS:
			s.Value, s.Source = cut(clean(o.HalOS), 200), "halOS's template (halogen.env doesn't set it)"
		default:
			s.Source = "not set: Halogen's default"
		}
		out = append(out, s)
	}
	for _, k := range sortedKeys(locked) {
		known[k] = true
		out = append(out, Setting{Group: "Halogen: fixed by halOS", Name: k, Value: locked[k], Source: "/usr/share/halogen/locked.env",
			About: "Fixed by the OS image: halogen.env can't change it.", Command: "none: it changes only with the image"})
	}
	for _, k := range sortedKeys(set) {
		if known[k] {
			continue
		}
		why := "not an option this edition passes to Halogen, so it is ignored."
		if allowed[k] {
			why = "allowed, but not in this edition's template."
		}
		out = append(out, Setting{Group: "In halogen.env, ignored", Name: k, Value: ignoredValue(k, set[k], allowed[k]), Source: "halogen.env",
			About: "Set in halogen.env, but " + why, Command: "sudoedit /srv/configs/halogen.env"})
	}
	if envErr != nil && len(set) == 0 {
		return out, fmt.Errorf("couldn't read halogen.env as halogen")
	}
	return out, nil
}

// ignoredValue hides an ignored line's value unless the name is allowed and not secret-like:
// settings reach read-only laptops, MCP and the kiosk with no sign-in.
func ignoredValue(name, value string, allowed bool) string {
	if value == "" {
		return ""
	}
	if !allowed || secretName(name) {
		return "(hidden: may be a secret)"
	}
	return value
}

func secretName(name string) bool {
	u := strings.ToUpper(name)
	for _, w := range []string{"KEY", "TOKEN", "SECRET", "PASS", "AUTH", "CRED", "COOKIE", "PRIVATE"} {
		if strings.Contains(u, w) {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}

func readSettings(ctx context.Context, c Config, o OSInfo, h HalogenStatus) ([]Setting, error) {
	out := halosSettings(ctx, c, o, h)
	hs, err := halogenSettings(ctx, c)
	return append(out, hs...), err
}
