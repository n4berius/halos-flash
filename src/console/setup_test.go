package main

import (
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
	write(t, d+"/group", "root:x:0:\nwheel:x:10:"+wheel+"\n")
	write(t, d+"/passwd", "root:x:0:0:root:/root:/bin/bash\nhalogen:x:970:970::/var/lib/halogen:/sbin/nologin\n")
	script := func(name, body string) string {
		p := filepath.Join(d, name)
		write(t, p, "#!/bin/bash\nD="+d+"\n"+body)
		os.Chmod(p, 0o755)
		return p
	}
	c.Getent = script("getent", `case $1 in
group) grep "^$2:" $D/group ;;
passwd) if [ -n "$2" ]; then grep "^$2:" $D/passwd; else cat $D/passwd; fi ;;
esac
`)
	c.Useradd = script("useradd", `echo "useradd $*" >> $D/log
n=${@: -1}
echo "$n:x:1000:1000::/var/home/$n:/bin/bash" >> $D/passwd
sed -i "s/^wheel:x:10:\(.*\)/wheel:x:10:\1$n/" $D/group
`)
	c.Chpasswd = script("chpasswd", `cat >> $D/chpasswd.in
[ -e $D/CHPASSWD_FAILS ] && { echo "chpasswd: BAD PASSWORD: too simple" >&2; exit 1; }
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
	for n, ok := range map[string]bool{"ann": true, "_ops": true, "a-b_9": true, "root": false, "halogen": false,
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
	if a, err := admins(ctx, c); err != nil || len(a) != 0 || !needsSetup(ctx, c) {
		t.Fatalf("root only: %v %v", a, err)
	}
	// An account whose own group is wheel counts too.
	write(t, d+"/passwd", "root:x:0:0::/root:/bin/bash\nops:x:1001:10::/var/home/ops:/bin/bash\n")
	if a, _ := admins(ctx, c); len(a) != 1 || a[0] != "ops" || needsSetup(ctx, c) {
		t.Fatalf("primary group: %v", a)
	}
	// An error reads as "an admin may exist".
	c.Getent = "/nonexistent"
	if needsSetup(ctx, c) {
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
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "useradd --create-home --user-group --groups wheel --comment halOS admin -- ann") {
		t.Errorf("useradd: %q", b)
	}
	for _, l := range append(log, records...) {
		if strings.Contains(l, "secret") || strings.Contains(l, "7365637265") { // also hex, as audit records are
			t.Errorf("the password was logged: %q", l)
		}
	}
	// Once an admin exists: refused, also from the display.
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
}

// The display walks through setup while no admin exists: the account, then the rest as that
// admin, skipping and keeping steps.
func TestSetupFlow(t *testing.T) {
	c := daemonConfig(t)
	d := fakeAccounts(t, &c, "")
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
	out := ansi.Strip(m.render())
	if !strings.Contains(out, "Setup 1 of 5: Admin account") || !strings.Contains(out, "No admin account exists yet") {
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
	typ("ann")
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
	run(m, m.key("enter"))
	if m.setup.step != stepBoot || m.signedIn != "ann" || !m.unlocked() {
		t.Fatalf("after the account: step %d, %q, %q", m.setup.step, m.signedIn, m.setup.err)
	}
	if b, _ := os.ReadFile(d + "/chpasswd.in"); string(b) != "ann:pass word 1\n" {
		t.Fatalf("chpasswd: %q", b)
	}
	m.key("esc") // no boot menu password now
	if m.setup.step != stepHost {
		t.Fatal("boot step not skipped")
	}
	m.key("ctrl+u")
	typ("Freyja")
	run(m, m.key("enter"))
	if m.setup.step != stepZone || !strings.Contains(log.String(), "hostname freyja") {
		t.Fatalf("host name: step %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	run(m, m.key("enter")) // the time zone unchanged: kept, nothing sent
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
	if m.setup.step != stepDone || !strings.Contains(log.String(), "network-static 10.0.0.9/24 10.0.0.1 -") {
		t.Fatalf("network: %d %q %q", m.setup.step, m.setup.err, log.String())
	}
	out = ansi.Strip(m.render())
	for _, want := range []string{"Admin account: ann", "Boot menu password: skipped", "Host name: freyja",
		"Time zone: kept (UTC)", "Network (IPv4): static 10.0.0.9/24 10.0.0.1", "halos setup)"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	m.key("enter")
	if m.setup != nil {
		t.Fatal("setup didn't end")
	}
	// The kiosk's next start: an admin exists, so no setup.
	m2 := newModel(context.Background(), c)
	m2.kiosk = true
	run(m2, m2.checkSetup())
	if m2.setup != nil {
		t.Fatal("setup again with an admin")
	}
}
