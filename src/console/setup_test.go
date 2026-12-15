package main

import (
	"charm.land/lipgloss/v2"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// fakeAccounts stands in for getent, useradd, chpasswd and userdel over a group and a passwd
// file in a folder of its own. CHPASSWD_FAILS makes chpasswd fail.
func fakeAccounts(t *testing.T, c *Config, wheel string) string {
	d := t.TempDir()
	c.Homes = d + "/home"
	write(t, c.VarLib+"/first-admin", "") // the installer's marker
	write(t, d+"/group", "root:x:0:\nwheel:x:10:"+wheel+"\n")
	write(t, d+"/passwd", "root:x:0:0:root:/root:/bin/bash\nhalogen:x:970:970::/var/lib/halogen:/sbin/nologin\n")
	script := func(name, body string) string {
		p := filepath.Join(d, name)
		write(t, p, "#!/bin/bash\nD="+d+"\n"+body)
		os.Chmod(p, 0o755)
		return p
	}
	c.Getent = script("getent", `case $1 in
group) grep "^$2:" $D/group || exit 2 ;;
passwd) if [ -n "$2" ]; then grep "^$2:" $D/passwd; else cat $D/passwd; fi ;;
esac
`)
	c.Useradd = script("useradd", `echo "useradd $*" >> $D/log
n=${@: -1}
echo "$n:x:1000:1000::/var/home/$n:/bin/bash" >> $D/passwd
[ -e $D/USERADD_FAILS ] && { echo "useradd: cannot create directory" >&2; exit 12; }
exit 0
`)
	c.Chpasswd = script("chpasswd", `cat >> $D/chpasswd.in
[ -e $D/CHPASSWD_FAILS ] && { echo "chpasswd: BAD PASSWORD: too simple" >&2; exit 1; }
exit 0
`)
	c.Usermod = script("usermod", `echo "usermod $*" >> $D/log
n=${@: -1}
sed -i "s/^wheel:x:10:\(.*\)/wheel:x:10:\1$n/" $D/group
[ -e $D/USERMOD_FAILS ] && { echo "usermod: failed" >&2; exit 1; }
exit 0
`)
	c.Userdel = script("userdel", `echo "userdel $*" >> $D/log
n=${@: -1}
sed -i "/^$n:/d" $D/passwd
sed -i "s/^wheel:x:10:$n\$/wheel:x:10:/" $D/group
`)
	return d
}

func TestAdminChecks(t *testing.T) {
	for n, ok := range map[string]bool{"halos-proxy": false, "ann": true, "_ops": true, "a-b_9": true, "root": false, "halogen": false,
		"systemd-x": false, "Ann": false, "9a": false, "": false, strings.Repeat("a", 33): false} {
		if (adminNameOK(n) == nil) != ok {
			t.Errorf("name %q", n)
		}
	}
	for pw, ok := range map[string]bool{"long enough": true, "short": false, "ann": false, "ANN-ann1": true,
		"has:colon1": false, "tab\there12": false, strings.Repeat("x", 257): false} {
		if (adminPasswordOK("ann", pw) == nil) != ok {
			t.Errorf("password %q", pw)
		}
	}
	if adminPasswordOK("annannann", "AnnAnnAnn") == nil {
		t.Error("the name as password")
	}
}

func TestAdmins(t *testing.T) {
	c := daemonConfig(t)
	d := fakeAccounts(t, &c, "root")
	ctx := context.Background()
	if a, err := admins(ctx, c); err != nil || len(a) != 0 || !need(ctx, c) {
		t.Fatalf("root only: %v %v", a, err)
	}
	// Without the installer's marker (an upgrade, or the admins removed later) no setup.
	os.Rename(c.VarLib+"/first-admin", c.VarLib+"/x")
	if need(ctx, c) {
		t.Fatal("setup without the marker")
	}
	os.Symlink(c.VarLib+"/x", c.VarLib+"/first-admin")
	if need(ctx, c) {
		t.Fatal("setup with a link as the marker")
	}
	os.Remove(c.VarLib + "/first-admin")
	os.Rename(c.VarLib+"/x", c.VarLib+"/first-admin")
	// An account whose own group is wheel counts too.
	write(t, d+"/passwd", "root:x:0:0::/root:/bin/bash\nops:x:1001:10::/var/home/ops:/bin/bash\n")
	if a, _ := admins(ctx, c); len(a) != 1 || a[0] != "ops" || need(ctx, c) {
		t.Fatalf("primary group: %v", a)
	}
	// An error reads as "an admin may exist".
	c.Getent = "/nonexistent"
	if need(ctx, c) {
		t.Fatal("setup offered when the accounts couldn't be read")
	}
}

// first-admin: with no sign-in from the display only, once, its password on chpasswd's input
// and never in halosd's log or audit record; a failed password step removes the account.
func TestFirstAdmin(t *testing.T) {
	c := daemonConfig(t)
	d := fakeAccounts(t, &c, "")
	var log, records []string
	kiosk := int32(0)
	dm := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) {
			log = append(log, strings.TrimSpace(strings.ReplaceAll(f, "%s", "")+" "+strings.Join(strs(a), " ")))
		},
		needLogin: true, fromKiosk: func(pid int32) bool { return pid == kiosk && pid != 0 },
		auditf: func(m string) { records = append(records, m) }}
	ctx := context.Background()
	req := Request{Action: "first-admin", Args: []string{"ann", "secret pass 1"}}

	if r := dm.handle(ctx, peer{text: "uid 0, pid 7", pid: 7}, req); r.OK || !strings.Contains(r.Error, "logged in") {
		t.Fatalf("from a service: %+v", r)
	}
	if r := dm.handle(ctx, peer{remote: true, role: "admin"}, req); r.OK || !strings.Contains(r.Error, "on the machine only") {
		t.Fatalf("from a laptop: %+v", r)
	}
	bad := Request{Action: "first-admin", Args: []string{"root", "secret pass 1"}}
	kiosk = 7
	if r := dm.handle(ctx, peer{pid: 7}, bad); r.OK || !strings.Contains(r.Error, "name the system uses") {
		t.Fatalf("root: %+v", r)
	}
	write(t, d+"/USERADD_FAILS", "")
	if r := dm.handle(ctx, peer{pid: 7}, req); r.OK || !strings.Contains(r.Error, "cannot create directory; the account was removed again") {
		t.Fatalf("useradd failing after it added the account: %+v", r)
	}
	os.Remove(d + "/USERADD_FAILS")
	os.MkdirAll(c.Homes+"/ann", 0o700)
	if r := dm.handle(ctx, peer{pid: 7}, req); r.OK || !strings.Contains(r.Error, "/home/ann exists already") {
		t.Fatalf("an old home folder: %+v", r)
	}
	os.Remove(c.Homes + "/ann")
	write(t, d+"/CHPASSWD_FAILS", "")
	if r := dm.handle(ctx, peer{pid: 7}, req); r.OK || !strings.Contains(r.Error, "too simple") || !strings.Contains(r.Error, "removed again") {
		t.Fatalf("chpasswd failing: %+v", r)
	}
	if b, _ := os.ReadFile(d + "/passwd"); strings.Contains(string(b), "ann:") {
		t.Fatal("the half-made account stayed")
	}
	os.Remove(d + "/CHPASSWD_FAILS")
	os.Remove(d + "/chpasswd.in")
	r := dm.handle(ctx, peer{pid: 7}, req)
	if !r.OK || !strings.Contains(r.Output, "Made the admin account ann") {
		t.Fatalf("from the display: %+v", r)
	}
	if b, _ := os.ReadFile(d + "/chpasswd.in"); string(b) != "ann:secret pass 1\n" {
		t.Errorf("chpasswd read %q", b)
	}
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "useradd --create-home --home-dir "+c.Homes+"/ann --shell /sbin/nologin --user-group --comment halOS admin -- ann") ||
		!strings.Contains(string(b), "usermod --append --groups wheel --shell /bin/bash -- ann") {
		t.Errorf("useradd: %q", b)
	}
	if armed(c) || !rootMarker(c.setupResumeMarker()) {
		t.Error("first-admin's marker stayed, or no resume marker: setup couldn't resume after a power cut")
	}
	// Admins removed later never reopen first-admin, though setup was left unfinished.
	if need, _ := setupStage(ctx, c); need {
		t.Error("setup offered first-admin again")
	}
	for _, l := range append(log, records...) {
		if strings.Contains(l, "secret") || strings.Contains(l, "7365637265") { // also hex, as audit records are
			t.Errorf("the password was logged: %q", l)
		}
	}
	// Once an admin exists: refused, also from the display (marker or not).
	write(t, c.VarLib+"/first-admin", "")
	req.Args[0] = "bob"
	if r := dm.handle(ctx, peer{pid: 7}, req); r.OK || !strings.Contains(r.Error, "an admin exists already (ann)") {
		t.Fatalf("second admin: %+v", r)
	}
}

func strs(a []any) []string {
	var out []string
	for _, v := range a {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestBootPasswordAction(t *testing.T) {
	c := daemonConfig(t)
	write(t, c.Halos, "#!/bin/sh\necho \"halos $* user=$SUDO_USER\"\nread -r p\necho \"stdin ${#p}\"\n")
	var log []string
	dm := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) { log = append(log, strings.Join(strs(a), " ")) }}
	ctx := context.Background()
	if r := dm.handle(ctx, peer{user: "ann"}, Request{Action: "boot-password", Args: []string{"short"}}); r.OK || !strings.Contains(r.Error, "8 to 64") {
		t.Fatalf("short: %+v", r)
	}
	r := dm.handle(ctx, peer{user: "ann"}, Request{Action: "boot-password", Args: []string{"Boot-pw-123"}})
	if !r.OK || r.Output != "halos recovery password user=ann\nstdin 11" {
		t.Fatalf("set: %+v", r)
	}
	if strings.Contains(strings.Join(log, "\n"), "Boot-pw") {
		t.Errorf("logged: %q", log)
	}
	if r := dm.handle(ctx, peer{remote: true, role: "admin"}, Request{Action: "boot-password", Args: []string{"Boot-pw-123"}}); r.OK {
		t.Error("from a laptop")
	}
	// halos do and halos remote refuse a password on the command line, before sending.
	var out, errw strings.Builder
	sent := false
	for _, args := range [][]string{{"boot-password", "Boot-pw-123", "--yes"}, {"first-admin", "ann", "pw-pw-pw-1"}} {
		code := runRequest(args, strings.NewReader("y\n"), &out, &errw, "this machine",
			func(context.Context, Request) (Response, error) { sent = true; return Response{OK: true}, nil })
		if code != 2 || sent || strings.Contains(out.String()+errw.String(), "pw-") || !strings.Contains(errw.String(), "must not go on a command line") {
			t.Errorf("%v: %d %v %q %q", args, code, sent, out.String(), errw.String())
		}
	}
	if d := describe(Request{Action: "first-admin", Args: []string{"ann", "pw-pw-pw-1"}}); d != "first-admin ann (password)" {
		t.Errorf("describe: %q", d)
	}
}

// The display walks through setup while no admin exists: the account, then the rest as that
// admin, skipping and keeping steps.
func TestSetupFlow(t *testing.T) {
	c := daemonConfig(t)
	d := fakeAccounts(t, &c, "")
	c.Auth = filepath.Join(t.TempDir(), "halos-auth")
	write(t, c.Auth, "#!/bin/bash\nIFS= read -r -d '' u; IFS= read -r -d '' p\n[ \"$u:$p\" = 'ann:pass word 1' ]\n")
	os.Chmod(c.Auth, 0o755)
	c.Socket = filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	dm := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) { log.WriteString(strings.Join(strs(a), " ") + "\n") }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go dm.serve(ctx, l, 0)

	m := newModel(context.Background(), c)
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	if m.checkSetup() != nil {
		t.Fatal("setup outside the kiosk")
	}
	m.kiosk = true
	m.host = "localhost"
	run(m, m.checkSetup())
	if m.setup == nil || m.setup.step != stepAdmin {
		t.Fatal("no setup with no admin")
	}
	m.setup.begin.encrypted = true // the fake disk is plain; the boot menu password step needs one
	out := ansi.Strip(m.render())
	if !strings.Contains(out, "Setup 1 of 6: Admin account") || !strings.Contains(out, "No admin account exists yet") {
		t.Fatalf("first screen:\n%s", out)
	}
	typ := func(s string) {
		for _, r := range s {
			if r == ' ' {
				m.key("space")
			} else {
				m.key(string(r))
			}
		}
	}
	m.key("esc")
	if m.setup.step != stepAdmin || !strings.Contains(m.setup.err, "can't be skipped") {
		t.Fatal("the account step was skipped")
	}
	if m.key("q") != nil || m.ctx.Err() != nil {
		t.Fatal("q quit")
	}
	m.key("backspace")
	typ("Ann") // kept in lower case
	m.key("enter")
	typ("pass word 1")
	m.key("enter")
	typ("pass word 2")
	m.key("enter")
	if !strings.Contains(m.setup.err, "differ") {
		t.Fatalf("different passwords: %q", m.setup.err)
	}
	if out := ansi.Strip(m.render()); strings.Contains(out, "pass word") {
		t.Fatalf("a password showed:\n%s", out)
	}
	m.key("ctrl+u")
	typ("pass word 1")
	cmd := m.key("enter")
	if out := ansi.Strip(m.render()); strings.Contains(out, "pass word") || !strings.Contains(out, "applying first-admin ann (password)") {
		t.Fatalf("while applying:\n%s", out)
	}
	run(m, cmd)
	if m.setup.step != stepBoot || m.signedIn != "ann" || !m.unlocked() {
		t.Fatalf("after the account: step %d, %q, %q", m.setup.step, m.signedIn, m.setup.err)
	}
	if b, _ := os.ReadFile(d + "/chpasswd.in"); string(b) != "ann:pass word 1\n" {
		t.Fatalf("chpasswd: %q", b)
	}
	// The sign-in ends while the boot menu password is typed: the sign-in box asks, without
	// showing the password, and the step waits for the answer to the question after it.
	now = now.Add(6 * time.Minute)
	typ("Boot-pw-123")
	m.key("enter")
	typ("Boot-pw-123")
	m.key("enter")
	if m.login == nil || m.setup.busy {
		t.Fatalf("no sign-in asked: %+v", m.setup)
	}
	if out := ansi.Strip(m.render()); strings.Contains(out, "Boot-pw") || !strings.Contains(out, "Then: boot-password (password)") {
		t.Fatalf("sign-in box:\n%s", out)
	}
	typ("ann")
	m.key("enter")
	typ("pass word 1")
	run(m, m.key("enter"))
	if out := ansi.Strip(m.render()); m.pending == nil || !strings.Contains(out, "Enter or y applies this step") || strings.Contains(out, "Boot-pw") {
		t.Fatalf("after the sign-in:\n%s", out)
	}
	m.key("n")
	if m.setup.step != stepBoot || !strings.Contains(m.setup.err, "Not applied") || strings.Contains(m.notice, "Boot-pw") {
		t.Fatalf("declined: %+v %q", m.setup, m.notice)
	}
	cmd = m.key("enter")
	if !m.setup.busy || m.key("esc") != nil || m.setup.step != stepBoot {
		t.Fatal("a running step could be skipped")
	}
	if out := ansi.Strip(m.render()); strings.Contains(out, "Boot-pw") {
		t.Fatalf("while applying:\n%s", out)
	}
	run(m, cmd)
	if m.setup.step != stepHost || !strings.Contains(log.String(), "boot-password") || strings.Contains(log.String(), "Boot-pw") {
		t.Fatalf("boot password: %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	// An answer for a step no longer showing moves nothing.
	m.setupApplied(applyMsg{name: "setup", req: Request{Action: "timezone", Args: []string{"UTC"}}, r: Response{OK: true}})
	if m.setup.step != stepHost {
		t.Fatal("a stale answer moved the step")
	}
	m.key("ctrl+u")
	typ("Freyja")
	run(m, m.key("enter"))
	if m.setup.step != stepZone || !strings.Contains(log.String(), "hostname freyja") {
		t.Fatalf("host name: step %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	if out := ansi.Strip(m.render()); strings.Contains(out, "Tab changes field") {
		t.Errorf("a one-field step mentions Tab:\n%s", out)
	}
	zones := t.TempDir()
	write(t, filepath.Join(zones, "UTC"), "TZif")
	old := zoneRoot
	zoneRoot = zones
	defer func() { zoneRoot = old }()
	m.key("ctrl+u")
	typ("utc")
	run(m, m.key("enter")) // the time zone unchanged (utc is UTC): kept, nothing sent
	if m.setup.step != stepNet || strings.Contains(log.String(), "timezone") {
		t.Fatalf("time zone: %d %q", m.setup.step, log.String())
	}
	m.key("ctrl+u")
	typ("static 10.0.0.9/24 10.0.0.0")
	m.key("enter")
	if m.setup.step != stepNet || m.setup.err == "" {
		t.Fatal("a bad gateway passed")
	}
	m.key("ctrl+u")
	typ("static 10.0.0.9/24 10.0.0.1")
	run(m, m.key("enter"))
	if m.setup.step != stepModel || !strings.Contains(log.String(), "network-static 10.0.0.9/24 10.0.0.1 -") {
		t.Fatalf("network: %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	// The model step: a list; letters type nothing, Up and Down choose, Enter sends the choice.
	out = ansi.Strip(m.render())
	if !strings.Contains(out, "Setup 6 of 6: Model") || !strings.Contains(out, "Qwen4-35B-A3B") || !strings.Contains(out, "Chosen by memory") {
		t.Fatalf("model step:\n%s", out)
	}
	m.key("x")
	m.key("down")
	m.key("down")
	m.key("up")
	m.key("down")
	if m.setup.pick != 2 {
		t.Fatalf("pick %d", m.setup.pick)
	}
	run(m, m.key("enter"))
	if m.setup.step != stepDone || !strings.Contains(log.String(), "flash-later 35b-a3b") {
		t.Fatalf("model: %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	out = ansi.Strip(m.render())
	for _, want := range []string{"Admin account: ann", "Boot menu password: set", "Host name: freyja",
		"Time zone: kept (UTC)", "Network (IPv4): static 10.0.0.9/24 10.0.0.1", "Model: Qwen4-35B-A3B", "halos remote enroll", "ssh ann@", "halos setup)"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	// A restart before the last Enter (a power cut): setup resumes after the admin step.
	m3 := newModel(context.Background(), c)
	m3.kiosk = true
	run(m3, m3.checkSetup())
	if m3.setup == nil || m3.setup.step == stepAdmin || !strings.Contains(strings.Join(m3.setup.done, " "), "made earlier") {
		t.Fatalf("setup didn't resume: %+v", m3.setup)
	}
	run(m, m.key("enter"))
	if m.setup != nil || armed(c) || !strings.Contains(log.String(), "setup-done") {
		t.Fatalf("setup didn't end: %+v armed %v", m.setup, armed(c))
	}
	// The kiosk's next start: an admin exists, so no setup.
	m2 := newModel(context.Background(), c)
	m2.kiosk = true
	run(m2, m2.checkSetup())
	if m2.setup != nil {
		t.Fatal("setup again with an admin")
	}
}

// An admin made another way while the display shows setup: setup closes and the sign-in opens,
// so the display never stays on a step that can only be refused.
func TestSetupClosed(t *testing.T) {
	m := newModel(context.Background(), fakeConfig(t))
	m.kiosk = true
	m.setupBegin(setupMsg{need: true})
	m.setup.busy = true
	m.setupApplied(applyMsg{name: "first-admin", req: Request{Action: "first-admin", Args: []string{"ann", "x"}},
		r: Response{Error: "an admin exists already (bob): sign in as one; more accounts come later"}})
	if m.setup != nil || m.login == nil || !strings.Contains(m.notice, "Setup is closed") {
		t.Fatalf("%+v %q", m.setup, m.notice)
	}
}

// Review H2: a word of wide characters longer than the width panicked.
func TestWrapTextWideWord(t *testing.T) {
	for _, w := range []int{1, 8, 9, 40} {
		for _, s := range []string{strings.Repeat("漢", 25), "ab" + strings.Repeat("漢", 30), strings.Repeat("x", 50)} {
			for _, l := range wrapText(s, w) {
				if lipgloss.Width(l) > max(8, w) {
					t.Fatalf("wrapText(%q, %d): line %q wider than the width", s, w, l)
				}
			}
		}
	}
}

// Review H3: ignored halogen.env lines reach read-only laptops, MCP and the kiosk: a value shows
// only for an allowed name that doesn't look like a secret.
func TestIgnoredValueHidesSecrets(t *testing.T) {
	for _, c := range []struct {
		name    string
		allowed bool
		shown   bool
	}{
		{"HALOGEN_API_KEY", false, false},
		{"HALOGEN_API_KEY", true, false},
		{"HF_TOKEN", false, false},
		{"MY_PASSWORD", true, false},
		{"HALOGEN_SOMETHING", false, false},
		{"HALOGEN_CONC_MODE", true, true},
	} {
		got := ignoredValue(c.name, "sk-secret", c.allowed)
		if (got == "sk-secret") != c.shown {
			t.Errorf("ignoredValue(%s, allowed=%v) = %q", c.name, c.allowed, got)
		}
	}
	if ignoredValue("HALOGEN_API_KEY", "", false) != "" {
		t.Error("an empty value should stay empty")
	}
}

func need(ctx context.Context, c Config) bool {
	n, _ := setupStage(ctx, c)
	return n
}

// The model step sends auto too (a choice saved before a power cut must not stay), and a choice
// made after the first download began says it counts from the next restart.
func TestSetupModelStep(t *testing.T) {
	m := newModel(context.Background(), fakeConfig(t))
	m.kiosk = true
	m.setupBegin(setupMsg{need: true, host: "halos", zone: "UTC"})
	m.signedIn, m.signedAt, m.lastKey = "ann", m.now(), m.now()
	m.setupStep(stepModel)
	cmd := m.key("enter")
	if cmd == nil || !m.setup.busy {
		t.Fatal("Enter on auto sent nothing")
	}
	m.setupApplied(applyMsg{name: "setup", req: Request{Action: "flash-later", Args: []string{"auto"}}, r: Response{OK: true}})
	if m.setup.step != stepDone || !strings.Contains(strings.Join(m.setup.done, "\n"), "Model: Chosen by memory") {
		t.Fatalf("auto: %d %q", m.setup.step, m.setup.done)
	}
	m.setupStep(stepModel)
	m.key("down")
	m.key("down")
	m.key("enter")
	m.setupApplied(applyMsg{name: "setup", req: Request{Action: "flash-later", Args: []string{"35b-a3b"}},
		r: Response{OK: true, Output: "Chose qwen4-35b-a3b. Halogen's next restart (sudo halos restart) downloads it first"}})
	if d := strings.Join(m.setup.done, "\n"); !strings.Contains(d, "Model: Qwen4-35B-A3B (the download has begun") {
		t.Fatalf("begun: %q", d)
	}
	if m.setupStep(stepModel); m.key("esc") != nil || m.setup.step != stepDone || !strings.HasSuffix(m.setup.done[len(m.setup.done)-1], "Model: skipped") {
		t.Fatalf("esc: %q", m.setup.done)
	}
}
