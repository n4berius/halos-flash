// halos https: HTTPS for the API (#102), ported line by line from halosctl. The https helper
// keeps the mode and checks every value; Caddy (halos-proxy.service) serves it. A switch that
// Caddy doesn't come up with is put back, so the API never stays down.
package main

import (
	"encoding/json"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const proxyUnit = "halos-proxy.service"

func (r *osRun) httpsConf() string { return r.httpsEtc + "/https.env" }

// mode is the helper's word for what is set (off when it can't say).
func (r *osRun) httpsMode() string {
	out, _ := exec.Command(r.u.https, "mode").Output()
	return strings.TrimRight(string(out), "\n")
}

// addr is the name or address other machines reach this one by (the endpoint helper: Let's
// Encrypt's name, else the full name, from DHCP's domain if need be, else the first IPv4).
func (r *osRun) addr() string {
	out, err := exec.Command(r.endpoint).Output()
	if err != nil {
		return "<this machine>"
	}
	return strings.TrimRight(string(out), "\n")
}

// facts holds the helper's describe lines ("<key> <value>").
type facts string

func (f facts) get(k string) string {
	var vals []string
	for _, l := range strings.Split(string(f), "\n") {
		if v, ok := strings.CutPrefix(l, k+" "); ok {
			vals = append(vals, v)
		}
	}
	return strings.Join(vals, "\n")
}

func (r *osRun) httpsShow() {
	out, code := r.output(nil, false, nil, r.u.https, "describe")
	must(code)
	f := facts(out)
	switch f.get("mode") {
	case "invalid":
		r.say("HTTPS: the setting in %s isn't off, self-signed, custom or letsencrypt, so Caddy doesn't start.", r.httpsConf())
		r.say("Fix: sudo halos https off, or sudo halos https self-signed")
	case "off":
		r.say("HTTPS: off. Apps use http://%s:8731/v1.", r.addr())
		r.say("On: sudo halos https self-signed, or sudo halos https custom <certificate> <key>")
	case "self-signed":
		r.say("HTTPS: on, with halOS's own authority (self-signed). Apps use https://%s:8731/v1.", r.addr())
		if f.get("ca") == "none" {
			r.say("  The authority isn't made yet: sudo systemctl status %s", proxyUnit)
		} else {
			r.say("  Authority's fingerprint (SHA-256): %s", f.get("ca"))
			r.say("  Valid until %s. Apps and browsers must trust it once:", f.get("ca_until"))
			r.say("  sudo halos https ca > halos-ca.crt, then add halos-ca.crt to each app (not to your")
			r.say("  computer's own trust store: docs/GUIDE.md, HTTPS).")
		}
		r.say("  Names and addresses covered: %s", f.get("names"))
		r.say("  Other names (they replace the earlier ones; alone it keeps them): sudo halos https self-signed <name>...")
		r.say("  A new address of this machine is added within a minute, by restarting Caddy.")
	case "custom":
		r.say("HTTPS: on, with your certificate for %s, valid until %s.", f.get("subject"), f.get("until"))
		switch f.get("expires") {
		case "soon":
			r.say("  It expires within 14 days: sudo halos https custom <new certificate> <key>")
		case "ended":
			r.say("  It has ended, so apps refuse it: sudo halos https custom <new certificate> <key>")
		}
		r.say("  Apps use https://<the name on the certificate>:8731/v1.")
	case "letsencrypt":
		first, _, _ := strings.Cut(f.get("public"), " ")
		r.say("HTTPS: on, with Let's Encrypt certificates for %s (DNS: %s).", f.get("public"), f.get("provider"))
		if f.get("staging") == "yes" {
			r.say("  From Let's Encrypt's staging (test) service: apps don't trust these. For real ones, run the")
			r.say("  same command again without --staging: sudo halos https letsencrypt %s %s", f.get("provider"), f.get("public"))
		}
		if f.get("until") == "none" {
			r.say("  No certificate yet: Caddy is still getting it, or can't. sudo journalctl -u %s", proxyUnit)
		} else {
			r.say("  Valid until %s, from %s. Caddy renews it by itself, well before the end.", f.get("until"), f.get("issuer"))
			switch f.get("expires") {
			case "soon":
				r.say("  It ends within 10 days, so renewing is failing: sudo journalctl -u %s", proxyUnit)
			case "ended":
				r.say("  It has ended, so apps refuse it: sudo journalctl -u %s", proxyUnit)
			}
		}
		r.say("  Apps use https://%s:8731/v1.", first)
		r.say("  This machine's own names and addresses keep halOS's authority (sudo halos https ca):")
		r.say("  %s", f.get("names"))
	}
}

// httpCode asks a URL with curl, as halosctl did (any answer counts; "" or 000 is none).
func httpCode(args ...string) string {
	// -q: no /root/.curlrc; no proxy from the environment for this machine's own port.
	out, _ := exec.Command("curl", append([]string{"-q", "-sS", "-k", "--noproxy", "*"}, args...)...).Output()
	return strings.TrimSpace(string(out))
}

// httpsWait is a pause between tries; stop says a signal came in (checked between steps).
type httpsWait struct {
	r       *osRun
	stopped func() bool
	sigs    chan os.Signal // a signal ends a pause at once (bash's Ctrl-C ended its sleep); nil: none
	virtual time.Duration  // with the test hook's zero pause, the time the pauses would have taken
}

func (w *httpsWait) nap(n int) {
	if w.r.httpsNap == 0 {
		w.virtual += time.Duration(n) * time.Second
		return
	}
	t := time.NewTimer(time.Duration(n) * w.r.httpsNap)
	defer t.Stop()
	select {
	case <-t.C:
	case s := <-w.sigs:
		w.sigs <- s // put back for stopped(): the channel holds one and was just emptied
	}
}

// proxyUp: Caddy answers on 8731 (any HTTP code: Halogen may be down), not only that it started:
// systemd counts a start as done before Caddy has bound its ports.
func (w *httpsWait) proxyUp() bool {
	s := "http"
	switch w.r.httpsMode() {
	case "self-signed", "custom", "letsencrypt":
		s = "https"
	}
	for i := 1; i <= 10; i++ {
		if w.stopped() {
			return false
		}
		if unitState("is-active", proxyUnit) == "active" {
			if c := httpCode("-m", "3", "-o", "/dev/null", "-w", "%{http_code}", s+"://127.0.0.1:8731/health"); c != "" && c != "000" {
				return true
			}
		}
		if i != 10 {
			w.nap(1)
		}
	}
	return false
}

// acmeUp: with Let's Encrypt, each public name is served a certificate. Caddy gets them after it
// starts, which takes from seconds to a few minutes. Asked once every few seconds, never with
// curl's retries (a 503 answer would make curl wait 30 s each time).
func (w *httpsWait) acmeUp(since string) bool {
	r := w.r
	if r.httpsMode() != "letsencrypt" {
		return true
	}
	public := strings.Fields(lastValue(r.httpsConf(), "HALOS_HTTPS_NAMES"))
	r.say("Getting certificates from Let's Encrypt (usually under a minute, at most %d minutes)...", int(r.acmeWait/time.Minute))
	start, told := time.Now(), time.Duration(0)
	for {
		if w.stopped() {
			return false
		}
		ok := true
		for _, n := range public {
			c := httpCode("-m", "5", "--resolve", n+":8731:127.0.0.1", "-o", "/dev/null", "-w", "%{http_code}", "https://"+n+":8731/health")
			if c == "" || c == "000" {
				ok = false
			}
		}
		if ok {
			return true
		}
		took := time.Since(start) + w.virtual
		if took >= r.acmeWait {
			break
		}
		if took >= told+30*time.Second {
			told = took.Truncate(time.Second)
			r.say("  still waiting (%d s)", int(told/time.Second))
		}
		w.nap(5)
	}
	// What Caddy said, the error text only (the providers' own credentials are kept out of it).
	fmt.Fprintf(r.err, "No certificate after %d s. Caddy's last errors:\n", int(r.acmeWait/time.Second))
	out, _ := exec.Command("journalctl", "-u", proxyUnit, "--since", since, "--no-pager", "-o", "cat").Output()
	for _, l := range caddyErrors(string(out)) {
		fmt.Fprintf(r.err, "  %s\n", l)
	}
	return false
}

// caddyErrors is what halosctl printed with jq -r 'select(.level=="error") | .error // empty' |
// tail -n 3 | cut -c1-300: the error field of Caddy's error lines, the last three output lines,
// each cut to 300 characters. The text comes partly from outside (ACME problem documents, DNS
// providers' answers), so each line goes through clean before it reaches root's terminal.
func caddyErrors(journal string) []string {
	var lines []string
	for _, l := range strings.Split(journal, "\n") {
		var e struct {
			Level string          `json:"level"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(l), &e) != nil || e.Level != "error" || len(e.Error) == 0 || string(e.Error) == "null" || string(e.Error) == "false" {
			continue
		}
		var s string
		if json.Unmarshal(e.Error, &s) != nil {
			s = string(e.Error) // jq -r prints a value that isn't a string as JSON
		}
		if s == "" {
			continue
		}
		lines = append(lines, strings.Split(s, "\n")...)
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	for i, l := range lines {
		l = clean(l)
		if rs := []rune(l); len(rs) > 300 {
			l = string(rs[:300])
		}
		lines[i] = l
	}
	return lines
}

// lastValue is a KEY=value file's last value of KEY (sed -n 's/^KEY=//p' | tail -n 1).
func lastValue(file, key string) string {
	b, _ := os.ReadFile(file)
	v := ""
	for _, l := range strings.Split(string(b), "\n") {
		if s, ok := strings.CutPrefix(l, key+"="); ok {
			v = s
		}
	}
	return v
}

// httpsApply switches, and goes back to what was there (the mode, and the certificate or DNS
// credentials it had) if Caddy doesn't come up with it. first is "commit" or "dns-commit" when
// staged files go in with it.
func (r *osRun) httpsApply(first string, set ...string) {
	conf := r.httpsConf()
	saved, hadSaved := "", false
	if b, err := os.ReadFile(conf); err == nil {
		saved, hadSaved = strings.TrimRight(string(b), "\n"), true
	}
	certs := ""
	revert := func() {
		if hadSaved {
			os.WriteFile(conf, []byte(saved+"\n"), 0o644)
		} else {
			os.Remove(conf)
		}
		if certs != "" {
			r.pass(r.u.https, certs)
		}
	}
	// Interrupted (Ctrl-C, a dropped SSH session) from the first change on: the previous setting
	// comes back. The signal is noted and acted on between steps, after the running command ends,
	// as bash's trap did.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	r.trapping = true
	interrupted := false
	stopped := func() bool {
		select {
		case <-sigs:
			interrupted = true
		default:
		}
		return interrupted
	}
	done := func() { signal.Stop(sigs); r.trapping = false }
	switch first {
	case "commit":
		if r.pass(r.u.https, "commit") != 0 {
			done()
			panic(osExit{1})
		}
		certs = "restore"
	case "dns-commit":
		if r.pass(r.u.https, "dns-commit") != 0 {
			done()
			panic(osExit{1})
		}
		certs = "dns-restore"
	}
	if stopped() { // Caddy hasn't restarted: putting the files back is enough
		revert()
		done()
		r.die("interrupted, so nothing changed")
	}
	// A refused setting puts back what commit replaced (it is checked earlier, but never trusted).
	if r.pass(r.u.https, append([]string{"set"}, set...)...) != 0 {
		if certs != "" {
			r.pass(r.u.https, certs)
		}
		done()
		r.die("nothing changed")
	}
	if stopped() {
		revert()
		done()
		r.die("interrupted, so nothing changed")
	}
	since := time.Now().Format("2006-01-02 15:04:05")
	w := &httpsWait{r: r, stopped: stopped, sigs: sigs}
	up := r.pass("systemctl", "restart", proxyUnit) == 0 && !stopped() && w.proxyUp() && w.acmeUp(since)
	if stopped() {
		revert()
		r.pass("systemctl", "restart", proxyUnit)
		done()
		r.die("interrupted, so the previous setting is back")
	}
	done()
	if !up {
		revert()
		w = &httpsWait{r: r, stopped: func() bool { return false }}
		if r.pass("systemctl", "restart", proxyUnit) == 0 && w.proxyUp() {
			r.die("Caddy didn't come up with it, so the previous setting is back: sudo journalctl -u %s", proxyUnit)
		}
		r.die("Caddy didn't come up with it, nor with the previous setting: sudo journalctl -u %s, then sudo halos https off", proxyUnit)
	}
}

// confirmOr asks as confirm does; when the answer is no (or there is no terminal), or Ctrl-C,
// TERM or HUP come while it waits, the helper's undo step (discard, dns-discard) runs before halos
// ends, so a staged key or token isn't left behind.
func (r *osRun) confirmOr(q, undo string) {
	g := guardRead(func() {
		exec.Command(r.u.https, undo).Run()
		fmt.Fprintln(r.err)
		fmt.Fprintln(r.err, "Nothing changed.")
	})
	defer func() {
		g.end()
		if p := recover(); p != nil {
			r.pass(r.u.https, undo)
			panic(p)
		}
	}()
	r.confirm(q)
}

// httpsLock: one HTTPS change at a time (this command, halosd's action, setup's step), since each
// saves https.env and may write it back. Root's folder under /run, as halogenctl's GPU lock; held
// until halos ends.
func (r *osRun) httpsLock() {
	if err := os.MkdirAll(r.lockDir, 0o700); err != nil {
		r.die("can't make %s: %v", r.lockDir, err)
	}
	f, err := os.OpenFile(r.lockDir+"/https.lock", os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		r.die("can't open the HTTPS lock: %v", err)
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		r.die("another HTTPS change is running; wait for it to end, then try again")
	}
	r.locks = append(r.locks, f) // kept open (and so locked) until halos ends
}

func (r *osRun) httpsCmd(words []string) {
	if r.reboot || r.check || r.skip || r.to != "" {
		r.die("https takes --yes only")
	}
	sub := ""
	if len(words) > 0 {
		sub = words[0]
	}
	switch sub {
	case "forget-dns", "off", "self-signed", "custom", "letsencrypt":
		r.httpsLock()
	}
	switch sub {
	case "":
		r.httpsShow()
	case "ca":
		must(r.pass(r.u.https, "ca"))
	case "forget-dns":
		dnsd := r.httpsEtc + "/https/dns"
		// The folder itself always exists (tmpfiles); saved means a provider or a kept older copy.
		_, perr := os.Stat(dnsd + "/provider")
		prev, _ := os.Stat(dnsd + "/.prev")
		if perr != nil && (prev == nil || !prev.IsDir()) {
			r.say("No DNS credentials are saved.")
			return
		}
		r.confirm("Delete the saved DNS provider credentials? (Revoke them at the provider too.) The front door restarts for a moment.")
		must(r.pass(r.u.https, "dns-forget"))
		// Caddy got them as systemd credentials when it started, and keeps them until it stops.
		must(r.pass("systemctl", "try-restart", proxyUnit))
		r.say("Deleted.")
	case "off":
		if r.httpsMode() == "off" {
			r.say("HTTPS is already off.")
			return
		}
		r.confirm("Go back to plain HTTP on 8731 and 8730? Apps set to https:// stop working until changed back.")
		old := r.httpsMode()
		r.httpsApply("", "off")
		r.record("https", old, "off")
		r.httpsShow()
	case "self-signed":
		old := r.httpsMode()
		r.say("Apps must then use https:// and trust halOS's authority once (sudo halos https ca prints it);")
		r.say("plain http:// gets a redirect.")
		r.confirm("Turn on HTTPS with halOS's own authority?")
		r.httpsApply("", append([]string{"self-signed"}, words[1:]...)...)
		// Caddy makes its authority at its first HTTPS start.
		for i := 0; i < 20; i++ {
			if exec.Command(r.u.https, "ca").Run() == nil {
				break
			}
			time.Sleep(r.httpsNap / 2)
		}
		r.record("https", old, "self-signed")
		r.httpsShow()
	case "custom":
		if len(words) != 3 {
			r.die("https custom <certificate> <key> (PEM files; the key without a passphrase)")
		}
		old := r.httpsMode()
		// Checked from a staged copy; nothing in use changes until you say yes. A copy an earlier,
		// interrupted run left goes first.
		must(r.pass(r.u.https, "discard"))
		must(r.pass(r.u.https, "stage", words[1], words[2]))
		staged := r.httpsEtc + "/https/.pending/cert.pem"
		// From here to the question, a signal discards the staged copy too.
		g := guardRead(func() { exec.Command(r.u.https, "discard").Run() })
		subj, _ := exec.Command("openssl", "x509", "-in", staged, "-noout", "-subject", "-nameopt", "RFC2253").Output()
		end, _ := exec.Command("openssl", "x509", "-in", staged, "-noout", "-enddate").Output()
		g.end()
		_, s, _ := strings.Cut(strings.TrimRight(string(subj), "\n"), "=")
		_, e, _ := strings.Cut(strings.TrimRight(string(end), "\n"), "=")
		e, _, _ = strings.Cut(e, "=")
		r.say("Certificate for %s, valid until %s.", s, e)
		r.confirmOr("Turn on HTTPS with this certificate?", "discard")
		r.httpsApply("commit", "custom")
		r.record("https", old, "custom")
		r.httpsShow()
	case "letsencrypt":
		r.httpsLetsEncrypt(words)
	default:
		r.die("https self-signed, custom <certificate> <key>, letsencrypt <provider> <name>..., off, ca, forget-dns, or nothing for its state")
	}
}

func (r *osRun) httpsLetsEncrypt(words []string) {
	// No core file of this process (it may hold the provider's token) for systemd-coredump.
	unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
	if len(words) < 3 {
		r.die("https letsencrypt <cloudflare|duckdns|porkbun|namecheap> <name>... [--email <address>] [--staging]")
	}
	p := words[1]
	var fields []string
	switch p {
	case "cloudflare", "duckdns":
		fields = []string{"api_token"}
	case "porkbun":
		fields = []string{"api_key", "api_secret_key"}
	case "namecheap":
		fields = []string{"api_key", "user", "client_ip"}
	default:
		r.die("the DNS provider must be cloudflare, duckdns, porkbun or namecheap (how to make each one's key: docs/GUIDE.md, HTTPS)")
	}
	old := r.httpsMode()
	set := []string{"letsencrypt", p}
	if r.email != "" {
		set = append(set, "--email", r.email)
	}
	if r.staging {
		set = append(set, "--staging")
	}
	set = append(set, words[2:]...)
	// Names, email and provider checked before any secret is asked for.
	if r.pass(r.u.https, append([]string{"set", "--check"}, set...)...) != 0 {
		panic(osExit{1})
	}
	names := strings.Join(words[2:], " ")
	r.say("Let's Encrypt certificates for %s, through %s's API (DNS-01: no port is opened to the", names, p)
	r.say("internet). Each name must be in a zone at %s, and point to this machine (a private address is", p)
	r.say("fine). Certificates are public: the names appear in Certificate Transparency logs.")
	if r.staging {
		r.say("Staging: Let's Encrypt's test service, whose certificates apps don't trust.")
	}
	// The provider's credentials: asked for here (secrets not shown), or field=value lines on stdin
	// with --yes; never as arguments, which sudo's log and shell history would keep.
	dnsconf := r.httpsEtc + "/https/dns"
	savedB, _ := os.ReadFile(dnsconf + "/provider")
	savedP := strings.TrimRight(string(savedB), "\n")
	must(r.pass(r.u.https, "dns-discard")) // nothing half-staged from an earlier, interrupted run
	creds := ""
	if r.terminal() {
		if savedP != p || !r.ask("Use the "+p+" credentials saved before? [Y/n]", "y") {
			var b strings.Builder
			for _, f := range fields {
				var v string
				switch f {
				case "user":
					v, _ = r.prompt(p + " API user name: ")
				case "client_ip":
					v, _ = r.prompt("This machine's public IPv4 address, as allowed in Namecheap's API settings: ")
				default:
					fmt.Fprintf(r.err, "%s %s (not shown): ", p, f)
					var ok bool
					v, ok = r.readSecret()
					fmt.Fprintln(r.err)
					if !ok {
						v = ""
					}
					v = strings.TrimSpace(v)
				}
				fmt.Fprintf(&b, "%s=%s\n", f, v)
			}
			creds = b.String()
		}
	} else {
		b, _ := io.ReadAll(io.LimitReader(r.in, 4096))
		creds = strings.TrimRight(string(b), "\n")
		if creds == "" && savedP != p {
			r.die("no %s credentials: give them as field=value lines on stdin (%s)", p, strings.Join(fields, " "))
		}
	}
	if creds != "" {
		must(exitCode(r.waitIn(creds, r.u.https, "dns-stage", p)))
	}
	creds = ""
	r.confirmOr("Turn on HTTPS with Let's Encrypt?", "dns-discard")
	if st, err := os.Stat(dnsconf + "/.pending"); err == nil && st.IsDir() {
		r.httpsApply("dns-commit", set...)
		// They work, so the replaced ones go (revoke those at the provider too).
		must(r.pass(r.u.https, "dns-forget-prev"))
	} else {
		r.httpsApply("", set...)
	}
	r.record("https", old, "letsencrypt")
	r.httpsShow()
}

// waitIn runs a helper with text on its stdin, its output to the terminal.
func (r *osRun) waitIn(in, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(in), r.out, r.err
	return r.wait(cmd)
}
