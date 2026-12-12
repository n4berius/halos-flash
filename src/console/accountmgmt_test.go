package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeUsers stands in for getent, useradd, userdel, usermod, gpasswd and chpasswd over group,
// passwd and shadow files in a folder of their own. Each tool logs its arguments.
func fakeUsers(t *testing.T, c *Config, group, passwd, shadow string) string {
	d := t.TempDir()
	c.Homes = d + "/home"
	write(t, d+"/group", group)
	write(t, d+"/passwd", passwd)
	write(t, d+"/shadow", shadow)
	script := func(name, body string) string {
		p := filepath.Join(d, name)
		write(t, p, "#!/bin/bash\nD="+d+"\necho \""+name+" $*\" >> $D/log\n"+body)
		os.Chmod(p, 0o755)
		return p
	}
	c.Getent = script("getent", `f=$D/$1
[ -n "$2" ] && { grep "^$2:" $f || exit 2; exit 0; }
[ "$1" = passwd ] && exec cat $f
exit 2
`)
	c.Useradd = script("useradd", `n=${@: -1}
uid=$((1000 + $(wc -l < $D/passwd)))
case "$*" in
*"--gid halos-read"*) gid=$(grep ^halos-read: $D/group | cut -d: -f3) ;;
*) gid=$uid; echo "$n:x:$gid:" >> $D/group; sed -i "s/^wheel:x:10:\(.*\)/wheel:x:10:\1,$n/; s/^wheel:x:10:,/wheel:x:10:/" $D/group ;;
esac
echo "$n:x:$uid:$gid::/var/home/$n:/bin/bash" >> $D/passwd
echo "$n:!::0:99999:7:::" >> $D/shadow
`)
	c.Userdel = script("userdel", `n=${@: -1}
sed -i "/^$n:/d" $D/passwd $D/shadow
`)
	c.Usermod = script("usermod", `n=${@: -1}
[ -e $D/USERMOD_FAILS ] && { echo "usermod: no" >&2; exit 1; }
sed -i "s/^$n:\([^!]\)/$n:!\1/" $D/shadow
`)
	c.Gpasswd = script("gpasswd", `case $1 in
-a) sed -i "s/^$3:\([^:]*\):\([^:]*\):\(.*\)$/$3:\1:\2:\3,$2/; s/^$3:\([^:]*\):\([^:]*\):,/$3:\1:\2:/" $D/group ;;
-d) sed -i "/^$3:/{s/\([:,]\)$2\(,\|$\)/\1/; s/,$//}" $D/group ;;
esac
`)
	c.Loginctl = script("loginctl", "")
	c.Chpasswd = script("chpasswd", `IFS=: read -r n p
sed -i "s/^$n:[^:]*:/$n:\$6\$hash:/" $D/shadow
`)
	return d
}

const (
	usersGroup  = "root:x:0:\nwheel:x:10:ann\nhalos-read:x:980:\nann:x:1000:\n"
	usersPasswd = "root:x:0:0::/root:/bin/bash\nhalogen:x:970:970::/var/lib/halogen:/sbin/nologin\nann:x:1000:1000::/var/home/ann:/bin/bash\n"
	usersShadow = "root:!locked::::::\nann:$6$x::::::\n"
)

func TestAccounts(t *testing.T) {
	c := fakeConfig(t)
	d := fakeUsers(t, &c, usersGroup, usersPasswd, usersShadow)
	c.Endpoint = "/bin/true"
	ctx := context.Background()
	as, err := listAccounts(ctx, c)
	if err != nil || len(as) != 1 || as[0].Name != "ann" || as[0].Role != "admin" || !as[0].Password {
		t.Fatalf("list: %+v %v", as, err)
	}
	// halogen and root are never offered, nor taken.
	for _, n := range []string{"root", "halogen"} {
		if _, err := removeAccount(ctx, c, []string{n}); err == nil {
			t.Errorf("removed %s", n)
		}
	}
	// The only admin stays.
	if _, err := removeAccount(ctx, c, []string{"ann"}); err == nil || !strings.Contains(err.Error(), "no other admin") {
		t.Fatalf("last admin: %v", err)
	}
	// A new admin has no password until one is set; it doesn't count as a way in yet.
	if out, err := addAccount(ctx, c, []string{"bob", "admin"}); err != nil || !strings.Contains(out, "can't sign in until") {
		t.Fatalf("add admin: %q %v", out, err)
	}
	if accountRole(ctx, c, "bob") != "admin" || hasPassword(ctx, c, "bob") {
		t.Fatal("bob isn't a password-less admin")
	}
	if _, err := addAccount(ctx, c, []string{"bob", "read"}); err == nil {
		t.Error("added bob twice")
	}
	if _, err := setAccountRole(ctx, c, []string{"ann", "read"}); err == nil {
		t.Error("ann made read-only while bob has no password")
	}
	if _, err := setAccountPassword(ctx, c, []string{"bob", "bob"}); err == nil {
		t.Error("a short password taken")
	}
	if _, err := setAccountPassword(ctx, c, []string{"bob", "long enough pw"}); err != nil || !hasPassword(ctx, c, "bob") {
		t.Fatalf("password: %v", err)
	}
	if b, _ := os.ReadFile(d + "/log"); strings.Contains(string(b), "long enough pw") {
		t.Error("the password went on a command line")
	}
	// A read-only account: no home, no shell, the halos-read group; it has no password to set.
	if _, err := addAccount(ctx, c, []string{"grafana", "read"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "useradd --no-create-home --home-dir / --shell /usr/sbin/nologin --expiredate 1970-01-02 --gid halos-read") {
		t.Errorf("read account made as: %s", b)
	}
	if accountRole(ctx, c, "grafana") != "read" {
		t.Fatal("grafana isn't read-only")
	}
	if _, err := setAccountPassword(ctx, c, []string{"grafana", "long enough pw"}); err == nil {
		t.Error("a read account got a password")
	}
	if _, err := setAccountRole(ctx, c, []string{"grafana", "admin"}); err == nil {
		t.Error("read made admin")
	}
	// A device of grafana's: its role follows the account, and removing the account removes it.
	out, err := deviceInvite(ctx, c, []string{"grafana", "dash"})
	if err != nil || !strings.Contains(out, "Code for dash (grafana's device, read)") {
		t.Fatalf("invite: %q %v", out, err)
	}
	code := normCode(strings.Fields(out[strings.Index(out, "): ")+3:])[0])
	csr := csrFor(t)
	ans, err := enroll(c.apiDir(), code[:4], csr, enrollMAC(code[4:], enrollReqTag, csr), time.Now())
	if err != nil || ans.Role != "read" {
		t.Fatalf("enrol: %+v %v", ans, err)
	}
	if as, _ := listAccounts(ctx, c); len(as) != 3 || as[2].Name != "grafana" || len(as[2].Devices) != 1 || as[2].Devices[0] != "dash" {
		t.Fatalf("devices: %+v", as)
	}
	if _, err := deviceInvite(ctx, c, []string{"nobody", "x"}); err == nil {
		t.Error("invited a device for no account")
	}
	// Making ann read-only now works (bob signs in): the read group, then out of wheel, locked.
	if _, err := setAccountRole(ctx, c, []string{"ann", "read"}); err != nil {
		t.Fatal(err)
	}
	if accountRole(ctx, c, "ann") != "read" || hasPassword(ctx, c, "ann") {
		g, _ := os.ReadFile(d + "/group")
		t.Fatalf("ann after read-only: %s", g)
	}
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "usermod --lock --expiredate 1970-01-02 --shell /usr/sbin/nologin -- ann") ||
		!strings.Contains(string(b), "loginctl terminate-user -- ann") {
		t.Errorf("demotion: %s", b)
	}
	// Removing grafana removes its device; an admin's home goes, a read account's never.
	if out, err := removeAccount(ctx, c, []string{"grafana"}); err != nil || !strings.Contains(out, "(dash)") {
		t.Fatalf("remove: %q %v", out, err)
	}
	if cs, _ := loadClients(c.apiDir()); len(cs) != 0 {
		t.Errorf("devices left: %+v", cs)
	}
	b, _ := os.ReadFile(d + "/log")
	if !strings.Contains(string(b), "userdel -- grafana") {
		t.Errorf("userdel: %s", b)
	}
	os.WriteFile(d+"/log", nil, 0o644)
	write(t, d+"/passwd", strings.Replace(readFile(t, d+"/passwd"), "/var/home/bob", c.Homes+"/bob", 1))
	addAccount(ctx, c, []string{"cy", "admin"})
	setAccountPassword(ctx, c, []string{"cy", "another long pw"})
	if _, err := removeAccount(ctx, c, []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "userdel --remove -- bob") || !strings.Contains(string(b), "loginctl terminate-user -- bob") {
		t.Errorf("bob's home kept: %s", b)
	}
	// ann, an admin made read-only, keeps her home until removed; then it goes too.
	write(t, d+"/passwd", strings.Replace(readFile(t, d+"/passwd"), "/var/home/ann", c.Homes+"/ann", 1))
	if _, err := removeAccount(ctx, c, []string{"ann"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(d + "/log"); !strings.Contains(string(b), "userdel --remove -- ann") {
		t.Errorf("ann's home kept: %s", b)
	}
}

func readFile(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A device of an account follows the account at every request.
func TestRemoteRoleFollowsAccount(t *testing.T) {
	c := fakeConfig(t)
	fakeUsers(t, &c, usersGroup+"grp:x:1:\n", usersPasswd, usersShadow)
	ctx := context.Background()
	now := time.Now()
	code, err := newInviteFor(c.apiDir(), "lap", "admin", "", "ann", now)
	if err != nil {
		t.Fatal(err)
	}
	n := normCode(code)
	csr := csrFor(t)
	if _, err := enroll(c.apiDir(), n[:4], csr, enrollMAC(n[4:], enrollReqTag, csr), now); err != nil {
		t.Fatal(err)
	}
	cs, _ := loadClients(c.apiDir())
	d := &daemon{c: c}
	who := peer{remote: true, client: "lap", serial: cs[0].Serial, text: "laptop lap at 10.0.0.9:5"}
	who = d.remoteRole(ctx, who)
	if who.role != "admin" || who.user != "ann" || who.text != "device lap of ann at 10.0.0.9:5" {
		t.Fatalf("admin: %+v", who)
	}
	if who = d.remoteRole(ctx, who); who.text != "device lap of ann at 10.0.0.9:5" {
		t.Errorf("text grew: %q", who.text)
	}
	// ann made read-only by hand: the device only reads.
	c2 := c
	fakeUsers(t, &c2, "root:x:0:\nwheel:x:10:\nhalos-read:x:980:ann\nann:x:1000:\n", usersPasswd, usersShadow)
	d.c = c2
	if who = d.remoteRole(ctx, who); who.role != "read" {
		t.Fatalf("read: %+v", who)
	}
	if d.may(who, actions()["accounts"]) || d.may(who, actions()["clients"]) || !d.may(who, actions()["status"]) {
		t.Error("a read device's admin-only reads")
	}
	// ann gone: nothing.
	fakeUsers(t, &c2, "root:x:0:\nwheel:x:10:\nhalos-read:x:980:\n", "root:x:0:0::/root:/bin/bash\n", "")
	d.c = c2
	if who = d.remoteRole(ctx, who); who.role != "" {
		t.Fatalf("gone: %+v", who)
	}
}

// The Settings screen's "Set a password": an admin from a pick list, then the password typed
// twice, never shown or kept as a preview.
func TestPasswordRow(t *testing.T) {
	c := fakeConfig(t)
	fakeUsers(t, &c, usersGroup, usersPasswd, usersShadow)
	m := newModel(context.Background(), c)
	run(m, m.readOS())
	run(m, m.readHal())
	run(m, m.readSettings())
	m.screen = screenSettings
	m.setSel = -1
	for n, i := range m.shownSettings() {
		if m.settings[i].Name == "Set a password" {
			m.setSel = n
		}
	}
	if m.setSel < 0 {
		t.Fatal("no Set a password row")
	}
	m.key("enter")
	m.key("enter") // ann
	typeIn := func(s string) {
		for _, r := range s {
			k := string(r)
			if r == ' ' {
				k = "space"
			}
			m.key(k)
		}
		m.key("enter")
	}
	typeIn("short")
	if !strings.Contains(m.edit.err, "8 to 256") {
		t.Fatalf("short: %q", m.edit.err)
	}
	typeIn("secret pass 1")
	if !m.edit.holding || len(m.edit.input) != 0 {
		t.Fatalf("not asking again: %+v", m.edit)
	}
	typeIn("secret pass 2")
	if !strings.Contains(m.edit.err, "differ") || m.edit.holding {
		t.Fatalf("different: %+v", m.edit)
	}
	for _, k := range "secret pas" {
		m.key(string(k))
	}
	if v := m.viewSettings(40); strings.Contains(v, "secret") || !strings.Contains(v, "••••••") {
		t.Errorf("the password shows: %s", v)
	}
	m.key("s")
	m.key("enter")
	typeIn("secret pass")
	if m.edit.ask == nil || m.edit.ask.Action != "account-password" || strings.Join(m.edit.ask.Args, "|") != "ann|secret pass" {
		t.Fatalf("question: %+v", m.edit)
	}
	if v := m.viewSettings(40); strings.Contains(v, "secret pass") || !strings.Contains(v, "ann: (password)") {
		t.Errorf("the question shows the password: %s", v)
	}
	if len(m.preview) != 0 {
		t.Errorf("preview: %v", m.preview)
	}
}

// A password, an account change, a restart or a rollback chosen before the display's sign-in is never one key away
// after it: a passer-by may have typed it.
func TestNoQueuedAccountChange(t *testing.T) {
	c := fakeConfig(t)
	for _, req := range []Request{{Action: "account-password", Args: []string{"ann", "a passer-by pw"}},
		{Action: "account-add", Args: []string{"eve", "admin"}}, {Action: "device-invite", Args: []string{"ann", "x"}},
		{Action: "reboot"}, {Action: "rollback"}} {
		m := newModel(context.Background(), c)
		r := req
		m.openLogin(&r, "Set a password")
		m.loggedIn(loginMsg{code: 0, user: "ann"})
		if m.pending != nil || m.signedIn != "ann" || !strings.Contains(m.notice, "wasn't applied") {
			t.Errorf("%s: %+v %q", req.Action, m.pending, m.notice)
		}
	}
	m := newModel(context.Background(), c)
	m.openLogin(&Request{Action: "power", Args: []string{"balanced"}}, "Power profile")
	m.loggedIn(loginMsg{code: 0, user: "ann"})
	if m.pending == nil {
		t.Error("a plain change wasn't offered after the sign-in")
	}
}

// Read devices get the settings, but not the account and device lists in them.
func TestSettingsHideAccounts(t *testing.T) {
	c := fakeConfig(t)
	fakeUsers(t, &c, usersGroup, usersPasswd, usersShadow)
	list, err := apiSettings(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, s := range list {
		if s.Name == "Remove an account" || s.Name == "Remove a device" {
			seen++
			if s.Value != "" {
				t.Errorf("%s: %q", s.Name, s.Value)
			}
		}
	}
	if seen != 2 {
		t.Errorf("rows: %d", seen)
	}
}

func TestManagedHome(t *testing.T) {
	c := Config{Homes: "/var/home"}
	for home, want := range map[string]bool{"/var/home/ann": true, "/home/ann": true, "/": false,
		"/home/bob": false, "/srv/ann": false, "/var/home/ann/x": false} {
		if managedHome(c, home, "ann") != want {
			t.Errorf("%s: %v", home, !want)
		}
	}
	if managedHome(Config{Homes: "/tmp/x"}, "/home/ann", "ann") {
		t.Error("/home counts only beside /var/home")
	}
}
