package main

// First-boot setup's accounts (owner's end state: the installer asks one question, and the
// admin account, passwords and host settings are set on the machine's own display). While no
// admin exists and the installer left root's marker /var/lib/halos/first-admin, the display's
// console shows the setup screens instead of the dashboard, and halosd takes one change from it
// with no sign-in: first-admin, which makes the first account in wheel and then swaps the
// marker for setup-resume. That one only resumes setup after a sign-in (a power cut before the
// last step) and is removed by setup-done; it never reopens first-admin.
// Without the marker (an upgraded machine, or one whose admins were all removed later) nothing
// is offered: a person at the keyboard must never become root just because no admin exists
// (security audit). Once any admin exists, first-admin is refused too.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// halos-*: DynamicUser services (halos-proxy, -engine, -history) would run as a static
	// account of their name.
	if reservedNames[n] || strings.HasPrefix(n, "systemd-") || strings.HasPrefix(n, "halos-") {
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

func (c Config) firstAdminMarker() string  { return filepath.Join(c.VarLib, "first-admin") }
func (c Config) setupResumeMarker() string { return filepath.Join(c.VarLib, "setup-resume") }

// armed: the installer's marker is a plain file of root's (in tests, the test user's).
func armed(c Config) bool { return rootMarker(c.firstAdminMarker()) }

func rootMarker(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular() && ownedByMe(fi)
}

// needsSetup: the marker, and no admin yet. An error counts as "an admin may exist": the
// display then asks for a sign-in as always, and halosd refuses first-admin.
func needsSetup(ctx context.Context, c Config) bool {
	need, _ := setupStage(ctx, c)
	return need
}

// setupStage: need (first-admin, no admin) or resume (setup-resume and an admin: setup was cut
// short after its first step, and goes on after a sign-in).
func setupStage(ctx context.Context, c Config) (need, resume bool) {
	first, again := armed(c), rootMarker(c.setupResumeMarker())
	if !first && !again {
		return false, false
	}
	a, err := admins(ctx, c)
	if err != nil {
		return false, false
	}
	return first && len(a) == 0, again && len(a) > 0
}

// setupDone is the setup-done action (signed in): setup's last step removes its markers.
func setupDone(ctx context.Context, c Config, a []string) (string, error) {
	for _, p := range []string{c.setupResumeMarker(), c.firstAdminMarker()} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("couldn't remove %s (%v)", p, err)
		}
	}
	// The first download waits for setup-pending (halogen's, up to 30 minutes): setup on the
	// display is done, so let it start now, as sudo halos setup --skip does.
	if c.HalogenUID >= 0 && c.Halos != "" {
		ctx, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		cmd := command(ctx, c.Halos, "setup", "--skip")
		cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}
		if out, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(cleanText(string(out)))
			if len(msg) > 200 {
				msg = msg[:200]
			}
			return fmt.Sprintf("First-boot setup is done. The model download starts within 30 minutes (halos setup --skip: %v %s).", err, msg), nil
		}
		return "First-boot setup is done. The model download starts now.", nil
	}
	return "First-boot setup is done.", nil
}

// runAccountTool runs useradd, chpasswd and the like with a plain environment, from /, with
// stdin given (a password goes there, never on a command line) and a short reason on failure.
func runAccountTool(ctx context.Context, stdin string, argv ...string) error {
	cmd := command(ctx, argv[0], argv[1:]...)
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
		return fmt.Errorf("%s: %s", filepath.Base(argv[0]), cut(why, 200))
	}
	return nil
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
	if !armed(c) {
		return "", errors.New("first-boot setup isn't open on this machine (no installer marker): an admin makes accounts")
	}
	list, err := admins(ctx, c)
	if err != nil {
		return "", err
	}
	if len(list) > 0 {
		return "", errors.New("an admin exists already (" + strings.Join(list, ", ") + "): sign in as one; it adds more accounts in Settings")
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := command(tctx, c.Getent, "passwd", name).Run(); err == nil {
		return "", fmt.Errorf("an account named %s exists already; pick another name", name)
	}
	// A home folder left from an earlier account is never taken over (its owner could hold the
	// new admin's dotfiles), nor removed if the password step fails.
	home := filepath.Join(c.Homes, name)
	if _, err := os.Lstat(home); err == nil {
		return "", fmt.Errorf("%s exists already; pick another name, or remove it from the recovery shell", home)
	}
	run := runAccountTool
	// undo removes a half-made account, on a context of its own (tctx may be what ran out), so
	// a password-less account in wheel never closes setup.
	undo := func(err error) error {
		uctx, ucancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ucancel()
		if command(uctx, c.Getent, "passwd", name).Run() != nil {
			return err
		}
		if uerr := run(uctx, "", c.Userdel, "--remove", "--", name); uerr != nil {
			return fmt.Errorf("%v; and the account couldn't be removed again (%v)", err, uerr)
		}
		return fmt.Errorf("%v; the account was removed again", err)
	}
	// Into wheel only once the password is set: a power cut in between leaves no admin that
	// can't sign in (which would close setup with nobody able to use the machine).
	// No login shell until it is in wheel: a cut in between leaves an account nobody can use.
	if err := run(tctx, "", c.Useradd, "--create-home", "--home-dir", home, "--shell", "/sbin/nologin", "--user-group",
		"--comment", "halOS admin", "--", name); err != nil {
		return "", undo(err)
	}
	if err := run(tctx, name+":"+pw+"\n", c.Chpasswd); err != nil {
		return "", undo(err)
	}
	// setup-resume before wheel: once an admin exists, first-admin must be closed for good.
	if err := os.WriteFile(c.setupResumeMarker(), nil, 0o600); err != nil {
		return "", undo(fmt.Errorf("couldn't write %s (%v)", c.setupResumeMarker(), err))
	}
	if err := run(tctx, "", c.Usermod, "--append", "--groups", "wheel", "--shell", "/bin/bash", "--", name); err != nil {
		os.Remove(c.setupResumeMarker())
		return "", undo(err)
	}
	if err := os.Remove(c.firstAdminMarker()); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("made %s, but couldn't remove %s (%v): remove it by hand", name, c.firstAdminMarker(), err)
	}
	return "Made the admin account " + name + " (in the wheel group). It signs in on this display, and over SSH while SSH is on.", nil
}
