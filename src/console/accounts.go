package main

// First-boot setup's accounts (owner's end state: the installer asks one question, and the
// admin account, passwords and host settings are set on the machine's own display). While no
// admin exists, the display's console shows the setup screens instead of the dashboard, and
// halosd takes one change from it with no sign-in: first-admin, which makes the first account
// in wheel. Once any admin exists, first-admin is refused and the display asks for a sign-in
// as always.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Accounts that are never an admin's name: system users halOS or Fedora have, and names
// people may read as the system itself.
var reservedNames = map[string]bool{
	"root": true, "halogen": true, "nobody": true, "bin": true, "daemon": true,
	"adm": true, "lp": true, "sync": true, "shutdown": true, "halt": true, "mail": true,
	"operator": true, "games": true, "ftp": true, "sshd": true, "nut": true, "tss": true,
	"systemd-network": true, "systemd-resolve": true, "systemd-timesync": true,
	"systemd-oom": true, "systemd-coredump": true, "polkitd": true, "dbus": true, "chrony": true,
	"halos": true, "wheel": true, "users": true, "clevis": true, "fail2ban": true,
}

// adminNameOK: a login name halos-auth and halosd take (loginName), not reserved.
func adminNameOK(n string) error {
	if !loginName.MatchString(n) {
		return errors.New("use 1 to 32 of a-z, 0-9, dash and underscore, starting with a letter or underscore")
	}
	if reservedNames[n] || strings.HasPrefix(n, "systemd-") {
		return fmt.Errorf("%s is a name the system uses; pick another", n)
	}
	return nil
}

// adminPasswordOK: 8 to 256 characters, printable, not the name. The display's keyboard
// layout is the console's (US by default), like the sign-in box's.
func adminPasswordOK(name, pw string) error {
	if utf8.RuneCountInString(pw) < 8 || len(pw) > 256 {
		return errors.New("use 8 to 256 characters")
	}
	if clean(pw) != pw || strings.ContainsAny(pw, ":\n") {
		return errors.New("use letters, digits, symbols and spaces only (no colon)")
	}
	if strings.EqualFold(pw, name) {
		return errors.New("the password can't be the name")
	}
	return nil
}

// admins lists the accounts other than root in the wheel group (named in it, or with it as
// their own group), through getent, so accounts in /usr/lib (nss-altfiles) and /etc both count.
func admins(ctx context.Context, c Config) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	g, err := command(ctx, c.Getent, "group", "wheel").Output()
	if err != nil {
		return nil, errors.New("couldn't read the wheel group (getent group wheel)")
	}
	f := strings.Split(strings.TrimSpace(string(g)), ":")
	if len(f) != 4 {
		return nil, errors.New("the wheel group's line isn't in the usual form")
	}
	gid := f[2]
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n != "" && n != "root" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, n := range strings.Split(f[3], ",") {
		add(strings.TrimSpace(n))
	}
	p, err := command(ctx, c.Getent, "passwd").Output()
	if err != nil {
		return nil, errors.New("couldn't read the accounts (getent passwd)")
	}
	sc := bufio.NewScanner(strings.NewReader(string(p)))
	for sc.Scan() {
		if f := strings.Split(sc.Text(), ":"); len(f) == 7 && f[3] == gid {
			add(f[0])
		}
	}
	return out, nil
}

// needsSetup: no admin yet. An error counts as "an admin may exist": the display then asks
// for a sign-in as always, and halosd refuses first-admin.
func needsSetup(ctx context.Context, c Config) bool {
	a, err := admins(ctx, c)
	return err == nil && len(a) == 0
}

// firstAdmin is the first-admin action: only while no admin exists (checked again here, under
// halosd's lock), a new account in wheel with its own group and home, and its password set
// through chpasswd's standard input (never on a command line). If the password can't be set,
// the account goes again, so a half-made admin never blocks setup.
func firstAdmin(ctx context.Context, c Config, a []string) (string, error) {
	name, pw := a[0], a[1]
	if err := adminNameOK(name); err != nil {
		return "", err
	}
	if err := adminPasswordOK(name, pw); err != nil {
		return "", err
	}
	list, err := admins(ctx, c)
	if err != nil {
		return "", err
	}
	if len(list) > 0 {
		return "", errors.New("an admin exists already (" + strings.Join(list, ", ") + "): sign in as one; more accounts come later")
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := command(tctx, c.Getent, "passwd", name).Run(); err == nil {
		return "", fmt.Errorf("an account named %s exists already; pick another name", name)
	}
	run := func(stdin string, argv ...string) error {
		cmd := command(tctx, argv[0], argv[1:]...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}
		cmd.Stdin = strings.NewReader(stdin)
		var errb strings.Builder
		cmd.Stdout, cmd.Stderr = &limited{w: &errb, n: 4096}, &limited{w: &errb, n: 4096}
		if err := cmd.Run(); err != nil {
			why := strings.TrimSpace(clean(strings.ReplaceAll(errb.String(), "\n", " ")))
			if why == "" {
				why = err.Error()
			}
			return fmt.Errorf("%s: %s", argv[0], cut(why, 200))
		}
		return nil
	}
	if err := run("", c.Useradd, "--create-home", "--user-group", "--groups", "wheel", "--comment", "halOS admin", "--", name); err != nil {
		return "", err
	}
	if err := run(name+":"+pw+"\n", c.Chpasswd); err != nil {
		if uerr := run("", c.Userdel, "--remove", "--", name); uerr != nil {
			return "", fmt.Errorf("%v; and the account couldn't be removed again (%v)", err, uerr)
		}
		return "", fmt.Errorf("%v; the account was removed again", err)
	}
	return "Made the admin account " + name + " (in the wheel group). It signs in on this display, and over SSH while SSH is on.", nil
}
