package main

// fail2ban and ups, ported from halosctl (group 2 of the Go rewrite; oscmd.go has the frame).
// halosctl hands these to halos until it goes.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// asciiText keeps printable ASCII, tabs and line ends (fail2ban's and NUT's words come from the
// network), as `LC_ALL=C tr -cd '[:print:]\n\t'` did.
func asciiText(b []byte) string {
	return strings.Map(func(c rune) rune {
		if c == '\n' || c == '\t' || (c >= 0x20 && c < 0x7f) {
			return c
		}
		return -1
	}, string(b))
}

// within runs a command with a time limit, its output and error output together.
func within(d time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// unitState asks systemctl is-enabled or is-active.
func unitState(verb, unit string) string {
	out, _ := exec.Command("systemctl", verb, unit).Output()
	return strings.TrimSpace(string(out))
}

func (r *osRun) systemctl(args ...string) error {
	return r.run("systemctl", args...)
}

func quiet(name string, args ...string) error { return exec.Command(name, args...).Run() }

// --- fail2ban ---------------------------------------------------------------------------------

var (
	ipv4Re   = regexp.MustCompile(`^([0-9]{1,3}\.){3}[0-9]{1,3}$`)
	ipv6ish  = regexp.MustCompile(`^[0-9A-Fa-f:.]{2,45}$`)
	afterRes = map[string]*regexp.Regexp{}
)

func lineAfter(text, label string) string {
	re, ok := afterRes[label]
	if !ok {
		re = regexp.MustCompile(`(?m)` + regexp.QuoteMeta(label) + `[ \t]*(.*)$`)
		afterRes[label] = re
	}
	if m := re.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// fail2ban (#92) shuts out, through the firewall, addresses that keep failing SSH logins or
// sending a wrong API key. The service only: its settings are in /etc/fail2ban/jail.d.
func (r *osRun) fail2banCmd(words []string) {
	if r.reboot || r.yes || r.check || r.skip || r.to != "" {
		r.die("fail2ban takes no options")
	}
	const unit = "fail2ban.service"
	on := func() bool { return unitState("is-enabled", unit) == "enabled" }
	active := func() bool { return unitState("is-active", unit) == "active" }
	f2b := func(args ...string) (string, error) {
		out, err := within(20*time.Second, "fail2ban-client", args...)
		return asciiText(out), err
	}
	usage := "fail2ban on, off, unban <address>, or nothing for its state"
	arg := ""
	if len(words) > 0 {
		arg = words[0]
	}
	switch arg {
	case "":
		if !on() && !active() {
			r.say("fail2ban: off, so nobody is shut out for failed logins. On: sudo halos fail2ban on")
			return
		}
		r.say("fail2ban: %s. Off: sudo halos fail2ban off", unitState("is-active", unit))
		if !active() {
			r.say("  It is turned on but not running: sudo journalctl -u %s", unit)
			return
		}
		for _, j := range []string{"sshd", "halos-api"} {
			s, _ := f2b("status", j)
			if !strings.Contains(s, "Currently banned") {
				r.say("  %s: not loaded (changed in /etc/fail2ban/jail.d? sudo journalctl -u %s)", j, unit)
				continue
			}
			r.say("  %-9s %s failed now, %s shut out now (%s in all): %s", j, lineAfter(s, "Currently failed:"),
				lineAfter(s, "Currently banned:"), lineAfter(s, "Total banned:"), lineAfter(s, "Banned IP list:"))
		}
		r.say("sshd: SSH logins. halos-api: wrong or missing API keys on port 8731. This machine and private")
		r.say("networks are never shut out. Let an address back in: sudo halos fail2ban unban <address>")
	case "on":
		if len(words) != 1 {
			r.die("fail2ban on takes nothing more")
		}
		if on() && active() {
			r.say("fail2ban is already on.")
			return
		}
		if r.systemctl("enable", "--now", unit) != nil {
			r.die("fail2ban didn't start: sudo journalctl -u %s", unit)
		}
		r.record("fail2ban", "off", "on")
		r.say("fail2ban on: addresses that keep failing SSH logins or API keys are shut out for 10 minutes.")
	case "off":
		if len(words) != 1 {
			r.die("fail2ban off takes nothing more")
		}
		tableLeft := func() bool {
			_, err := within(20*time.Second, "nft", "list", "table", "inet", "f2b-table")
			return err == nil
		}
		dropTable := func() bool {
			_, err := within(20*time.Second, "nft", "delete", "table", "inet", "f2b-table")
			return err == nil
		}
		if !on() && !active() {
			// Off already, but a run that was killed may have left its table and bans.
			if tableLeft() && dropTable() {
				r.say("fail2ban is already off; the firewall table it had left behind is removed.")
			} else {
				r.say("fail2ban is already off.")
			}
			return
		}
		if r.systemctl("disable", "--now", unit) != nil {
			r.die("fail2ban didn't stop: sudo systemctl status %s", unit)
		}
		r.record("fail2ban", "on", "off")
		// fail2ban removes its nftables table (f2b-table) as it stops. If it was ended before it
		// got there, the table and its bans would stay: remove it here, so off means off.
		if tableLeft() && !dropTable() {
			r.say("fail2ban off, and it stays off after reboots. Its firewall table is still there; remove it with: sudo nft delete table inet f2b-table")
		} else {
			r.say("fail2ban off: everyone it had shut out is let back in, and it stays off after reboots.")
		}
	case "unban":
		if len(words) != 2 {
			r.die("fail2ban unban <address>")
		}
		// An IPv4 or IPv6 address, nothing else reaches fail2ban-client. (Hex letters alone, such
		// as "ab", would be looked up as a name.)
		a := words[1]
		if !ipv4Re.MatchString(a) && !(ipv6ish.MatchString(a) && strings.Contains(a, ":")) {
			r.die("that isn't an address: %s", keepPrintable(a))
		}
		if !active() {
			r.die("fail2ban isn't running, so nobody is shut out")
		}
		out, _ := f2b("unban", a)
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		n := lines[len(lines)-1]
		switch {
		case n == "0":
			r.say("%s wasn't shut out.", a)
		case n != "" && n[0] >= '1' && n[0] <= '9':
			r.say("%s is let back in.", a)
		default:
			r.die("fail2ban said: %s", or(n, "nothing"))
		}
	default:
		r.die("%s", usage)
	}
}

func keepPrintable(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 0x20 && c < 0x7f {
			return c
		}
		return -1
	}, s)
}

// --- ups --------------------------------------------------------------------------------------

// A UPS shared by a NUT server on the network (Network UPS Tools): upsmon watches it as a
// secondary and powers this machine off when the server says so. The password stays in
// /etc/ups/upsmon.conf (root and upsmon's own user only), never in a log or the history.
func (r *osRun) upsCmd(words []string) {
	if r.reboot || r.check || r.skip || r.to != "" {
		r.die("ups takes --user and --yes only")
	}
	const unit = "nut-monitor.service"
	helper := func(args ...string) (string, error) {
		out, err := exec.Command(r.upsHelper, args...).Output()
		return string(out), err
	}
	// nut-monitor's own [Install] is WantedBy=nut.target, which nothing starts unless it is
	// enabled too (its preset comes with NUT's server package): both, or upsmon is gone after a reboot.
	on := func() bool {
		return unitState("is-enabled", unit) == "enabled" && unitState("is-enabled", "nut.target") == "enabled"
	}
	active := func() bool { return unitState("is-active", unit) == "active" }
	target := func() string { t, _ := helper("target"); return strings.TrimRight(t, "\n") }
	show := func() {
		t := target()
		if !on() && !active() {
			r.say("UPS: off, so a power cut stops this machine without warning. On: sudo halos ups on <ups>@<server>")
			return
		}
		if t == "" {
			r.say("UPS: upsmon is on (%s), with settings halOS didn't write (/etc/ups/upsmon.conf). halOS's: sudo halos ups on <ups>@<server>", unitState("is-active", unit))
			return
		}
		r.say("UPS: watching %s, upsmon %s. Off: sudo halos ups off", t, unitState("is-active", unit))
		if !active() {
			r.say("  upsmon isn't running, so a power cut stops this machine without warning: sudo journalctl -u %s", unit)
		}
		facts, _ := helper("status", t)
		facts = strings.TrimRight(facts, "\n")
		if facts == "unreachable" || facts == "" {
			r.say("  The NUT server doesn't answer for that UPS now (upsmon keeps trying; sudo journalctl -u %s).", unit)
			return
		}
		get := func(k string) string {
			for _, l := range strings.Split(facts, "\n") {
				if v, ok := strings.CutPrefix(l, k+" "); ok {
					return v
				}
			}
			return ""
		}
		st, ch, rt := get("status"), get("charge"), get("runtime")
		line := "  Now: " + or(get("words"), st) + " (" + st + ")"
		if ch != "" {
			line += ", battery " + ch + "%"
		}
		if rt != "" {
			line += ", about " + rt + " min left"
		}
		r.say("%s", line)
	}
	arg := ""
	if len(words) > 0 {
		arg = words[0]
	}
	switch arg {
	case "":
		if len(words) > 1 {
			r.die("ups on <ups>@<server>, off, or nothing for its state")
		}
		show()
	case "on":
		if len(words) != 2 {
			r.die("ups on <ups>@<server>[:<port>] [--user <name>] (such as ups@truenas.lan)")
		}
		user := or(r.upsUser, "upsmon")
		cmd := exec.Command(r.upsHelper, "check", words[1], user)
		cmd.Stderr = r.err
		out, err := cmd.Output()
		if err != nil {
			panic(osExit{1})
		}
		t := strings.TrimRight(string(out), "\n")
		if _, err := exec.LookPath("upsmon"); err != nil {
			r.die("this image has no NUT client (upsmon); halos upgrade first")
		}
		// No core file of this process (it holds the password from here on) for systemd-coredump.
		unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
		var pw string
		if r.terminal() {
			fmt.Fprintf(r.err, "Password of %s on the NUT server (not shown): ", user)
			l, ok := r.readSecret()
			fmt.Fprintln(r.err)
			if !ok {
				r.die("no password given; nothing changed")
			}
			pw = l
		} else {
			if !r.yes {
				r.die("nothing changed: give the password on stdin with --yes, or run it on a terminal")
			}
			l, ok := r.readLine()
			if !ok {
				r.die("no password on stdin")
			}
			pw = l
		}
		r.say("Asking the NUT server...")
		probe := exec.Command(r.upsHelper, "probe", t, user)
		probe.Stdin, probe.Stderr = strings.NewReader(pw+"\n"), r.err
		resB, err := probe.Output()
		if err != nil {
			panic(osExit{1})
		}
		res := keepPrintable(strings.TrimRight(string(resB), "\n"))
		host, name := upsHost(t), upsName(t)
		afterWord := func(s string) string { // ${res#err * }
			s = strings.TrimPrefix(s, "err ")
			if i := strings.Index(s, " "); i >= 0 {
				return s[i+1:]
			}
			return s
		}
		switch {
		case strings.HasPrefix(res, "ok "):
		case strings.HasPrefix(res, "err connect"):
			r.die("couldn't reach %s (%s). On TrueNAS: UPS service running, with Remote Monitor on. Nothing changed.", host, strings.TrimPrefix(res, "err connect "))
		case strings.HasPrefix(res, "err ups") && strings.Contains(res, "UNKNOWN-UPS"):
			r.die("the server has no UPS called %s (TrueNAS calls the name its Identifier). Nothing changed.", name)
		case strings.HasPrefix(res, "err ups"):
			r.die("the server answered about %s: %s. Nothing changed.", name, strings.TrimPrefix(res, "err ups "))
		case strings.HasPrefix(res, "err password"), strings.HasPrefix(res, "err login") && strings.Contains(res, "ACCESS-DENIED"), strings.HasPrefix(res, "err user"):
			r.die("the server refused %s's login (%s): check the monitor user and password. Nothing changed.", user, afterWord(res))
		default:
			r.die("the server answered: %s. Nothing changed.", or(res, "nothing"))
		}
		r.say("  %s answers, now %s, and %s may watch it.", t, strings.TrimPrefix(res, "ok "), user)
		r.confirm("Power this machine off when that NUT server says the UPS is about to run out?")
		was := "off"
		if on() {
			was = "on"
		}
		r.upsSwitch(t, user, pw, was, on, active, helper)
		show()
	case "off":
		if len(words) != 1 {
			r.die("ups off takes nothing more")
		}
		if !on() && !active() && target() == "" {
			r.say("The UPS watch is already off.")
			return
		}
		if quiet("systemctl", "disable", "--now", unit, "nut.target") != nil {
			r.die("upsmon didn't stop: sudo systemctl status %s", unit)
		}
		reset := exec.Command(r.upsHelper, "reset")
		reset.Stderr = r.err
		if reset.Run() != nil {
			r.die("upsmon is off, but the settings with the password couldn't be removed from %s", r.upsConf)
		}
		r.record("ups", "on", "off")
		r.say("UPS off: a power cut stops this machine without warning. The password is removed from this machine.")
	default:
		r.die("ups on <ups>@<server>, off, or nothing for its state")
	}
}

// upsSwitch writes the new settings and starts upsmon; if it doesn't start or connect (or the run
// is stopped), the previous file and state come back. A signal (Ctrl-C, a dropped SSH session,
// halosd's time limit) is only noted while a step runs, as bash's trap waited for the running
// command; the next check between steps puts the old settings back and stops, on this goroutine.
func (r *osRun) upsSwitch(t, user, pw, was string, on, active func() bool, helper func(...string) (string, error)) {
	const unit = "nut-monitor.service"
	conf := r.upsConf
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	r.trapping = true
	defer func() { r.trapping = false }()
	// The previous file (it may hold a password) is kept beside it, root's only, until upsmon runs.
	old, err := os.CreateTemp(filepath.Dir(conf), ".upsmon.conf.prev.")
	if err != nil {
		r.die("couldn't keep the old settings: %v", err)
	}
	oldName := old.Name()
	defer os.Remove(oldName)
	had := false
	if fi, err := os.Lstat(conf); err == nil && fi.Mode().IsRegular() {
		b, err := os.ReadFile(conf)
		if err == nil {
			_, err = old.Write(b)
		}
		if err != nil {
			old.Close()
			r.die("couldn't keep the old settings, so nothing changed: %v", err)
		}
		had = true
	}
	if err := old.Close(); err != nil {
		r.die("couldn't keep the old settings, so nothing changed: %v", err)
	}
	// putBack restores the file and upsmon's state; false when the file couldn't be put back.
	putBack := func() bool {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		ok := true
		if had {
			var st unix.Stat_t
			if unix.Stat(conf, &st) == nil {
				os.Chown(oldName, int(st.Uid), int(st.Gid))
			}
			if os.Chmod(oldName, 0o640) != nil || os.Rename(oldName, conf) != nil {
				ok = false
			}
		} else {
			reset := exec.Command(r.upsHelper, "reset")
			reset.Stderr = r.err
			ok = reset.Run() == nil
		}
		if was == "on" {
			quiet("systemctl", "restart", unit)
		} else {
			quiet("systemctl", "disable", "--now", unit, "nut.target")
		}
		return ok
	}
	// fail puts the old settings back and stops with why, or says they couldn't be put back.
	fail := func(format string, a ...any) {
		if !putBack() {
			r.die("%s; and the settings from before couldn't be put back in %s: check it, or run sudo halos ups off", strings.TrimSuffix(fmt.Sprintf(format, a...), "."), conf)
		}
		r.die(format, a...)
	}
	stopped := func() {
		select {
		case <-sigs:
			fmt.Fprintln(r.err)
			fail("stopped: the settings from before are back")
		default:
		}
	}
	stopped()
	write := exec.Command(r.upsHelper, "write", t, user)
	write.Stdin, write.Stdout, write.Stderr = strings.NewReader(pw+"\n"), r.out, r.err
	werr := write.Run()
	stopped()
	if werr != nil {
		fail("couldn't write the settings, so the settings from before are back")
	}
	started := quiet("systemctl", "enable", unit, "nut.target") == nil
	stopped()
	started = started && r.systemctl("restart", unit) == nil
	stopped()
	if started {
		time.Sleep(2 * r.nap)
	}
	stopped()
	if !started || !active() {
		if was == "on" {
			if !putBack() {
				r.die("upsmon didn't start with the new settings, and the settings from before couldn't be put back in %s: check it, or run sudo halos ups off", conf)
			}
			if !active() {
				r.die("upsmon didn't start with the new settings; the old ones are back, but upsmon doesn't run with them either: sudo journalctl -u %s", unit)
			}
			r.die("upsmon didn't start, so the settings from before are back: sudo journalctl -u %s", unit)
		}
		fail("upsmon didn't start, so the settings from before are back: sudo journalctl -u %s", unit)
	}
	// The probe asked as nobody, outside upsmon's address filter: upsmon itself must connect and
	// log in. Up to 20 s; with no connection at all the settings from before come back.
	lg := "none"
	for i := 0; i < 20; i++ {
		out, err := helper("login", t)
		stopped()
		lg = strings.TrimRight(out, "\n")
		if err != nil {
			lg = "none"
		}
		if lg == "in" || lg == "connected nolist" {
			break
		}
		time.Sleep(r.nap)
		stopped()
	}
	if lg == "none" {
		reach, _ := helper("reach", t)
		stopped()
		var outside []string
		for _, l := range strings.Split(reach, "\n") {
			if v, ok := strings.CutPrefix(l, "outside "); ok {
				outside = append(outside, keepPrintable(v))
			}
		}
		if len(outside) > 0 {
			fail("upsmon may connect to addresses on your local network only, and %s is %s: give the server's private address, or allow that one (docs/GUIDE.md, \"UPS: power cuts\"). The settings from before are back.", upsHost(t), strings.Join(outside, " "))
		}
		fail("upsmon started, but didn't connect to the server within 20 s, so the settings from before are back: sudo journalctl -u %s", unit)
	}
	stopped()
	signal.Stop(sigs)
	switch lg {
	case "connected notlisted":
		r.say("Note: upsmon is connected, but the server doesn't list it as logged in yet. sudo halogenctl selftest checks again (ups-login).")
	case "connected unknown":
		r.say("Note: upsmon is connected; the server couldn't be asked whether it is logged in.")
	}
	r.record("ups", was, "on")
	r.say("UPS on: watching %s. When the server says the battery is about to run out, this machine", t)
	r.say("powers off cleanly (Halogen stops first). After the power is back it starts again only if")
	r.say("its firmware is set to power on after a power loss.")
}

// upsHost and upsName split <ups>@<host>:<port> (the helper's check always gives the @).
func upsHost(t string) string { _, h, _ := strings.Cut(t, "@"); return h }
func upsName(t string) string { n, _, _ := strings.Cut(t, "@"); return n }

// readSecret reads one line from the terminal without echoing it. Ctrl-C (or TERM, HUP) at the
// prompt turns echo back on before it stops, as bash's read -s did.
func (r *osRun) readSecret() (string, bool) {
	f, ok := r.inFile.(*os.File)
	if ok {
		if t, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS); err == nil {
			sigs := make(chan os.Signal, 1)
			signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
			done := make(chan struct{})
			restore := func() { unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, t) }
			go func() {
				select {
				case <-sigs:
					restore()
					fmt.Fprintln(r.err)
					os.Exit(130) // nothing has changed yet
				case <-done:
				}
			}()
			quietT := *t
			quietT.Lflag &^= unix.ECHO
			unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, &quietT)
			defer func() { signal.Stop(sigs); close(done); restore() }()
		}
	}
	return r.readLine()
}
