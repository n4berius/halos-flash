package main

// Accounts (end-state step 4, owner's ask: people with many devices, accounts for always-on
// dashboards, password management). An account is one of the machine's own users, so the
// console's sign-in (PAM), the audit records and SSH (while it is on) all see the same names:
//
//   - admin: in the wheel group, with a home folder and a password. Signs in on the display
//     (and over SSH while SSH is on), and its devices may read and change.
//   - read: in the halos-read group, no password (locked) and no shell. It never signs in
//     anywhere; its devices only read. For a person who only watches, and for always-on
//     dashboards such as Grafana (owner's choice, 2026-12-10: they sign in with a client
//     certificate, a device of a read account).
//
// A device (a laptop, a dashboard) is a client certificate of the remote API (pki.go) that
// belongs to an account. Its role follows the account's at every request: removing the
// account, or making an admin read-only, takes effect at once on all its devices.
//
// halOS touches only the accounts it can manage: regular users (uid 1000 to 59999) in wheel or
// halos-read. root, halogen and every system user stay out of reach.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	readGroup = "halos-read"
	expired   = "1970-01-02" // an account expiry date long past: no login of any kind
)

// Account is one account as the console and `accounts` show it.
type Account struct {
	Name     string   `json:"name"`
	Role     string   `json:"role"`     // admin or read
	Password bool     `json:"password"` // a password is set (an admin can sign in)
	Devices  []string `json:"devices"`  // its enrolled devices
}

type passwdEntry struct {
	uid, gid    int
	home, shell string
}

// groupOf reads a group's id and named members. A group that doesn't exist (an older image
// without halos-read) has none.
func groupOf(ctx context.Context, c Config, name string) (gid string, members []string, err error) {
	out, err := command(ctx, c.Getent, "group", name).Output()
	if err != nil {
		if ee, ok := err.(interface{ ExitCode() int }); ok && ee.ExitCode() == 2 { // getent: not found
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("couldn't read the %s group (getent group %s)", name, name)
	}
	f := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(f) != 4 {
		return "", nil, fmt.Errorf("the %s group's line isn't in the usual form", name)
	}
	for _, m := range strings.Split(f[3], ",") {
		if m = strings.TrimSpace(m); m != "" {
			members = append(members, m)
		}
	}
	return f[2], members, nil
}

func passwdEntries(ctx context.Context, c Config) (map[string]passwdEntry, error) {
	out, err := command(ctx, c.Getent, "passwd").Output()
	if err != nil {
		return nil, errors.New("couldn't read the accounts (getent passwd)")
	}
	m := map[string]passwdEntry{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) != 7 {
			continue
		}
		uid, e1 := strconv.Atoi(f[2])
		gid, e2 := strconv.Atoi(f[3])
		if e1 == nil && e2 == nil {
			m[f[0]] = passwdEntry{uid: uid, gid: gid, home: f[5], shell: f[6]}
		}
	}
	return m, nil
}

// managed: a regular user's uid, a name halOS takes.
func managed(name string, e passwdEntry) bool {
	return e.uid >= 1000 && e.uid < 60000 && adminNameOK(name) == nil
}

// accountRoles maps every account halOS manages to its role (admin wins over read), and
// returns the passwd entries read on the way.
func accountRoles(ctx context.Context, c Config) (map[string]string, map[string]passwdEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pw, err := passwdEntries(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	roles := map[string]string{}
	for _, g := range []struct{ group, role string }{{readGroup, "read"}, {"wheel", "admin"}} {
		gid, members, err := groupOf(ctx, c, g.group)
		if err != nil {
			return nil, nil, err
		}
		if gid == "" {
			continue
		}
		for _, n := range members {
			if e, ok := pw[n]; ok && managed(n, e) {
				roles[n] = g.role
			}
		}
		for n, e := range pw {
			if strconv.Itoa(e.gid) == gid && managed(n, e) {
				roles[n] = g.role
			}
		}
	}
	return roles, pw, nil
}

// accountRole is an account's role now, or "" (no such account, or one halOS doesn't manage).
func accountRole(ctx context.Context, c Config, name string) string {
	r, _, err := accountRoles(ctx, c)
	if err != nil {
		return ""
	}
	return r[name]
}

// hasPassword: the account's shadow entry holds a hash (not empty, locked or "*").
func hasPassword(ctx context.Context, c Config, name string) bool {
	out, err := command(ctx, c.Getent, "shadow", name).Output()
	if err != nil {
		return false
	}
	f := strings.Split(strings.TrimSpace(string(out)), ":")
	return len(f) >= 2 && f[1] != "" && !strings.HasPrefix(f[1], "!") && !strings.HasPrefix(f[1], "*")
}

func listAccounts(ctx context.Context, c Config) ([]Account, error) {
	roles, _, err := accountRoles(ctx, c)
	if err != nil {
		return nil, err
	}
	cs, _ := loadClients(c.apiDir())
	out := []Account{}
	for n, r := range roles {
		a := Account{Name: n, Role: r, Devices: []string{}}
		if r == "admin" {
			a.Password = hasPassword(ctx, c, n)
		}
		for _, cl := range cs {
			if cl.Account == n {
				a.Devices = append(a.Devices, cl.Name)
			}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return out[i].Role == "admin"
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func accountList(ctx context.Context, c Config, a []string) (any, error) { return listAccounts(ctx, c) }

// otherAdmin: an admin other than name that can sign in (has a password), so taking name's
// admin role away never leaves the machine with nobody to sign in on the display.
func otherAdmin(ctx context.Context, c Config, roles map[string]string, name string) bool {
	for n, r := range roles {
		if n != name && r == "admin" && hasPassword(ctx, c, n) {
			return true
		}
	}
	return false
}

// addAccount is account-add <name> admin|read.
func addAccount(ctx context.Context, c Config, a []string) (string, error) {
	name, role := a[0], a[1]
	if err := adminNameOK(name); err != nil {
		return "", err
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if command(tctx, c.Getent, "passwd", name).Run() == nil {
		return "", fmt.Errorf("an account named %s exists already; pick another name", name)
	}
	if role == "read" {
		if gid, _, err := groupOf(tctx, c, readGroup); err != nil || gid == "" {
			return "", errors.New("this image has no " + readGroup + " group yet; it comes with the next update")
		}
		// No home, no shell, no password: it never signs in; only its devices read.
		if err := runAccountTool(tctx, "", c.Useradd, "--no-create-home", "--home-dir", "/", "--shell", "/usr/sbin/nologin",
			"--expiredate", expired, "--gid", readGroup, "--comment", "halOS read-only", "--", name); err != nil {
			return "", err
		}
		return "Added the read-only account " + name + ". It has no password and never signs in: invite a device for it " +
			"(Settings, Invite a device), such as a laptop or a dashboard.", nil
	}
	home := filepath.Join(c.Homes, name)
	if _, err := os.Lstat(home); err == nil {
		return "", fmt.Errorf("%s exists already; pick another name, or remove it from the recovery shell", home)
	}
	if err := runAccountTool(tctx, "", c.Useradd, "--create-home", "--home-dir", home, "--shell", "/bin/bash", "--user-group",
		"--groups", "wheel", "--comment", "halOS admin", "--", name); err != nil {
		return "", err
	}
	return "Added the admin account " + name + ". It can't sign in until it has a password: set one now (Settings, " +
		"Set a password, or sudo halos accounts password " + name + ").", nil
}

// removeAccount is account-remove <name>: its devices first (they stop at once, even if the
// rest fails), then the account; an admin's home folder goes with it.
func removeAccount(ctx context.Context, c Config, a []string) (string, error) {
	name := a[0]
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	roles, pw, err := accountRoles(tctx, c)
	if err != nil {
		return "", err
	}
	role := roles[name]
	if role == "" {
		return "", fmt.Errorf("%s isn't an account halOS manages (an admin or a read-only account)", name)
	}
	if role == "admin" && !otherAdmin(tctx, c, roles, name) {
		return "", errors.New("no other admin has a password: add one (and set its password) first, so someone can still sign in")
	}
	gone, err := removeAccountDevices(c.apiDir(), name)
	if err != nil {
		return "", fmt.Errorf("couldn't remove its devices (%v); the account stays", err)
	}
	argv := []string{c.Userdel}
	if managedHome(c, pw[name].home, name) { // also an admin made read-only since
		argv = append(argv, "--remove")
	}
	argv = append(argv, "--", name)
	endSessions(tctx, c, name) // userdel refuses an account with processes
	if err := runAccountTool(tctx, "", argv...); err != nil {
		return "", fmt.Errorf("%v (its devices were removed)", err)
	}
	msg := "Removed the account " + name + "."
	if len(gone) > 0 {
		msg += " Its devices (" + strings.Join(gone, ", ") + ") no longer open anything."
	}
	return msg, nil
}

// setAccountRole is account-role <name> admin|read. Only admin to read: a read-only account
// has no home folder or password, so a new admin account is the way up.
func setAccountRole(ctx context.Context, c Config, a []string) (string, error) {
	name, want := a[0], a[1]
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	roles, pw, err := accountRoles(tctx, c)
	if err != nil {
		return "", err
	}
	role := roles[name]
	switch {
	case role == "":
		return "", fmt.Errorf("%s isn't an account halOS manages (an admin or a read-only account)", name)
	case role == want:
		return name + " is " + want + " already.", nil
	case want == "admin":
		return "", errors.New(name + " is read-only, with no home folder or password: add a new admin account instead")
	case !otherAdmin(tctx, c, roles, name):
		return "", errors.New("no other admin has a password: add one (and set its password) first, so someone can still sign in")
	}
	wgid, _, err := groupOf(tctx, c, "wheel")
	if err != nil {
		return "", err
	}
	if strconv.Itoa(pw[name].gid) == wgid {
		return "", errors.New(name + "'s own group is wheel, which can't be taken off here: use the recovery shell")
	}
	if gid, _, err := groupOf(tctx, c, readGroup); err != nil || gid == "" {
		return "", errors.New("this image has no " + readGroup + " group yet; it comes with the next update")
	}
	// Into halos-read first, so a failure in between leaves an admin, never an account with no role.
	if err := runAccountTool(tctx, "", c.Gpasswd, "-a", name, readGroup); err != nil {
		return "", err
	}
	if err := runAccountTool(tctx, "", c.Gpasswd, "-d", name, "wheel"); err != nil {
		return "", err
	}
	// Lock its password, take its shell and expire it, so it no longer signs in anywhere: sshd
	// with PAM lets a key in past a locked password, but never past an expired account.
	if err := runAccountTool(tctx, "", c.Usermod, "--lock", "--expiredate", expired, "--shell", "/usr/sbin/nologin", "--", name); err != nil {
		return "", fmt.Errorf("%v: %s is read-only now, but may still sign in over SSH while SSH is on", err, name)
	}
	// Its open sessions still hold wheel (sudo reads the groups a session started with).
	ended := endSessions(tctx, c, name)
	msg := name + " is read-only now: it no longer signs in, and its devices only read. Its home folder stays."
	if ended {
		msg += " Its open sessions were ended."
	}
	return msg, nil
}

// setAccountPassword is account-password <name> <password> (secret): admins only, the password
// through chpasswd's standard input.
func setAccountPassword(ctx context.Context, c Config, a []string) (string, error) {
	name, p := a[0], a[1]
	if err := adminPasswordOK(name, p); err != nil {
		return "", err
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch accountRole(tctx, c, name) {
	case "admin":
	case "read":
		return "", errors.New(name + " is read-only: it has no password, its devices sign in with certificates")
	default:
		return "", fmt.Errorf("%s isn't an account halOS manages", name)
	}
	if err := runAccountTool(tctx, name+":"+p+"\n", c.Chpasswd); err != nil {
		return "", err
	}
	return "Set " + name + "'s password. It signs in on this display (and over SSH while SSH is on).", nil
}

// deviceInvite is device-invite <account> <device>: a one-time code (as client-invite) for a
// device that belongs to the account, with the account's role.
func deviceInvite(ctx context.Context, c Config, a []string) (string, error) {
	account, device := a[0], a[1]
	role := accountRole(ctx, c, account)
	if role == "" {
		return "", fmt.Errorf("%s isn't an account halOS manages: add it first", account)
	}
	code, err := newInviteFor(c.apiDir(), device, role, "", account, time.Now())
	if err != nil {
		return "", err
	}
	return inviteText(ctx, c, device, account+"'s device, "+role, code)
}

// accountUID: the account's uid as text, for the audit records of what its devices do.
func accountUID(name string) string {
	if u, err := user.Lookup(name); err == nil {
		return u.Uid
	}
	return ""
}

// endSessions ends the account's logins (SSH, a console) and their processes, so groups a
// session started with stop counting. It says whether it ended any.
func endSessions(ctx context.Context, c Config, name string) bool {
	if c.Loginctl == "" {
		return false
	}
	return runAccountTool(ctx, "", c.Loginctl, "terminate-user", "--", name) == nil
}

// managedHome: the home folder goes only where admins' homes are, /var/home/<name> or, for an
// admin an installer made the Fedora way, /home/<name> (a link to /var/home on bootc). A read
// account's home is /.
func managedHome(c Config, home, name string) bool {
	return home == filepath.Join(c.Homes, name) ||
		(c.Homes == "/var/home" && home == filepath.Join("/home", name))
}
